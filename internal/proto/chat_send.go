package proto

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Additional refusal reasons and limits for the server-side chat actions.
const (
	ChatReasonBusy             = "busy"
	ChatReasonUnknown          = "unknown"
	ChatReasonConversation     = "conversation"
	ChatReasonCommand          = "command"
	ChatReasonTurn             = "turn" // Codex: a step holding a skill; send a turn (§6.20)
	ChatReasonPaste            = "paste"
	ChatReasonChanged          = "changed"
	ChatReasonNoInput          = "noInput"
	ChatReasonFocus            = "focus"
	ChatReasonUnconfirmed      = "unconfirmed"
	ChatReasonModelConflict    = "modelConflict"
	MaxChatAttachmentPathBytes = 4096
	MaxChatFillTextBytes       = 16 << 10
	// MaxChatKeys lets one call move across a whole form and confirm:
	// MaxChatFormOptions-1 arrow keys and Enter.
	MaxChatKeys = MaxChatFormOptions
)

// ChatSendParams sends text and attachment paths to the pane's agent (§6.20).
// Unknown agent kinds are capability failures for the handler, not invalid params.
type ChatSendParams struct {
	Session        string   `json:"session"`
	Agent          string   `json:"agent"`
	Text           string   `json:"text,omitempty"`
	Attachments    []string `json:"attachments,omitempty"`
	TranscriptPath string   `json:"transcriptPath,omitempty"`
	AgentSessionID string   `json:"agentSessionId,omitempty"`
	// AgentPID binds OpenCode's first message from its home screen to the TUI
	// whose self-report allowed it (ADR-0076); only then is it present.
	AgentPID int `json:"agentPid,omitempty"`
	// Running sends while the agent runs too, into its TUI's queue (ADR-0098):
	// ChatRunningStep or ChatRunningTurn. Absent, a running agent refuses.
	Running string `json:"running,omitempty"`
}

func (p *ChatSendParams) Validate() *Error {
	if !validTarget(p.Session) || !utf8.ValidString(p.Text) || len(p.Text) > MaxChatTextBytes || len(p.Attachments) > MaxChatAttachments {
		return Errorf(CodeInvalidParams, "invalid chat send parameters")
	}
	if AgentChatAPI(p.Agent) {
		// No session ID is the first message from the TUI's home screen, bound to
		// that TUI's process (ADR-0076).
		first := p.AgentSessionID == ""
		if !first && !ValidOpenCodeSessionID(p.AgentSessionID) || first != (p.AgentPID > 0) || p.AgentPID < 0 ||
			p.TranscriptPath != "" || len(p.Attachments) != 0 {
			return Errorf(CodeInvalidParams, "invalid OpenCode send parameters")
		}
	} else if p.AgentSessionID != "" || p.AgentPID != 0 {
		return Errorf(CodeInvalidParams, "unexpected chat agent session ID")
	}
	for _, attachment := range p.Attachments {
		if !path.IsAbs(attachment) || !validChatText(attachment, MaxChatAttachmentPathBytes) {
			return Errorf(CodeInvalidParams, "invalid chat attachment path")
		}
	}
	switch spec, _ := LookupAgent(p.Agent); p.Running {
	case "", ChatRunningStep:
	case ChatRunningTurn:
		// An agent without ChatSteer is the handler's unsupported.
		if spec.ChatSteer && !spec.ChatSteerTurn {
			return Errorf(CodeInvalidParams, "agent has no after-turn queue")
		}
	default:
		return Errorf(CodeInvalidParams, "invalid chat send timing")
	}
	if p.TranscriptPath != "" && !validChatTranscript(p.TranscriptPath) {
		return Errorf(CodeInvalidParams, "invalid chat transcript path")
	}
	if NormalizeChatText(p.Text) == "" && len(p.Attachments) == 0 {
		return Errorf(CodeInvalidParams, "chat send needs text or attachments")
	}
	return nil
}

type ChatSendResult struct {
	Sent bool `json:"sent"`
	// Queued: the text went into the TUI's send queue (ADR-0098).
	Queued bool   `json:"queued,omitempty"`
	Reason string `json:"reason,omitempty"`
	Pasted bool   `json:"pasted,omitempty"`
}

type ChatInterruptParams struct {
	Session        string `json:"session"`
	Agent          string `json:"agent"`
	AgentSessionID string `json:"agentSessionId,omitempty"`
}

func (p *ChatInterruptParams) Validate() *Error {
	if AgentChatAPI(p.Agent) != (p.AgentSessionID != "") || p.AgentSessionID != "" && !ValidOpenCodeSessionID(p.AgentSessionID) {
		return Errorf(CodeInvalidParams, "invalid interrupt agent session ID")
	}
	return (&ChatPromptParams{Session: p.Session, Agent: p.Agent}).Validate()
}

// ChatActionResult reports whether an interrupt or prompt-key action was sent
// (§6.20–6.21). Reason is present only when Sent is false.
type ChatActionResult struct {
	Sent   bool   `json:"sent"`
	Reason string `json:"reason,omitempty"`
}

type ChatKeysParams struct {
	Session string   `json:"session"`
	Agent   string   `json:"agent"`
	Token   string   `json:"token"`
	Keys    []string `json:"keys"`
}

func (p *ChatKeysParams) Validate() *Error {
	if !validTarget(p.Session) || !ValidChatToken(p.Token) || len(p.Keys) < 1 || len(p.Keys) > MaxChatKeys || !validChatKeys(p.Keys) {
		return Errorf(CodeInvalidParams, "invalid chat keys parameters")
	}
	return nil
}

// ChatFillParams fills the prompt's own text field on the identified screen (§6.29).
type ChatFillParams struct {
	Session string `json:"session"`
	Agent   string `json:"agent"`
	Token   string `json:"token"`
	Text    string `json:"text"`
}

func (p *ChatFillParams) Validate() *Error {
	if !validTarget(p.Session) || !ValidChatToken(p.Token) || !utf8.ValidString(p.Text) ||
		len(p.Text) > MaxChatFillTextBytes || NormalizeChatText(p.Text) == "" {
		return Errorf(CodeInvalidParams, "invalid chat fill parameters")
	}
	return nil
}

// ValidChatKey reports whether key is an allowed, case-sensitive tmux key name (§6.21).
func ValidChatKey(key string) bool {
	switch key {
	case "Enter", "Escape", "Tab", "BTab", "Up", "Down", "Left", "Right", "Space",
		"0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
		return true
	}
	return false
}

func validChatKeys(keys []string) bool {
	for _, key := range keys {
		if !ValidChatKey(key) {
			return false
		}
	}
	return true
}

// NormalizeChatText applies the agent-independent sending rules (§6.20): LF
// newlines, no C0/DEL/C1 controls except LF and Tab, and no trailing whitespace.
func NormalizeChatText(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	return strings.TrimRightFunc(text, unicode.IsSpace)
}

// PrepareChatText normalizes text, rejects a terminal-command prefix with
// ChatReasonCommand and empty text, and adds at most one space to dismiss
// completion or protect a final backslash when the agent requires it (§6.20).
func PrepareChatText(text string, spec AgentSpec) (prepared, reason string) {
	text = NormalizeChatText(text)
	words := strings.Fields(text)
	if len(words) == 0 {
		return "", ""
	}
	first, _ := utf8.DecodeRuneInString(words[0])
	if strings.ContainsRune(spec.ChatTerminalPrefixes, first) {
		return "", ChatReasonCommand
	}
	last, _ := utf8.DecodeRuneInString(words[len(words)-1])
	if strings.ContainsRune(spec.ChatCompletionPrefixes, last) || spec.ChatTrailingBackslashSpace && strings.HasSuffix(text, `\`) {
		text += " "
	}
	return text, ""
}

// ChatAttachmentInput formats one absolute server path as a single paste, with
// shell quoting when needed and a trailing space (§6.20, ADR-0025). It applies no
// byte limit; ChatSendParams separately bounds paths received over the protocol.
func ChatAttachmentInput(p string) (string, bool) {
	if !path.IsAbs(p) || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) {
		return "", false
	}
	if strings.ContainsFunc(p, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_-./+@%,=:", r)
	}) {
		p = "'" + strings.ReplaceAll(p, "'", "'\\''") + "'"
	}
	return p + " ", true
}
