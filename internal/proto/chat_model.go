package proto

import (
	"path"
	"slices"
	"strings"
)

const (
	ChatModelCommandPrefix  = "/model"
	ChatEffortCommandPrefix = "/effort"
	ChatUltracodeOn         = "/effort ultracode on"
	ChatUltracodeOff        = "/effort ultracode off"
)

var (
	claudeChatModelAliases = []string{"default", "opus", "fable", "sonnet", "haiku"}
	claudeChatModelEfforts = []string{ChatEffortAuto, ChatEffortLow, ChatEffortMedium, ChatEffortHigh, ChatEffortXHigh, ChatEffortMax}
)

// ClaudeChatModelAliases returns the fixed picker aliases, default first (§6.23).
func ClaudeChatModelAliases() []string { return slices.Clone(claudeChatModelAliases) }

// ClaudeChatModelEfforts returns the fixed picker levels, auto first (§6.23).
func ClaudeChatModelEfforts() []string { return slices.Clone(claudeChatModelEfforts) }

// ChatModelParams selects model settings without accepting command text (§6.23).
// Unsupported agent capabilities are left to the handler, as with chat.send.
type ChatModelParams struct {
	Session        string `json:"session"`
	Agent          string `json:"agent"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	Ultracode      *bool  `json:"ultracode,omitempty"`
}

func (p *ChatModelParams) Validate() *Error {
	if !validTarget(p.Session) {
		return Errorf(CodeInvalidParams, "invalid chat model parameters")
	}
	if p.TranscriptPath != "" && (!validAbsolutePath(p.TranscriptPath) || path.Clean(p.TranscriptPath) != p.TranscriptPath) {
		return Errorf(CodeInvalidParams, "invalid chat transcript path")
	}
	if spec, ok := LookupAgent(p.Agent); ok && spec.ChatModel {
		if _, valid := ChatModelCommand(spec, *p); !valid {
			return Errorf(CodeInvalidParams, "invalid chat model selection")
		}
	}
	return nil
}

type ChatModelResult struct {
	Sent    bool   `json:"sent"`
	Reason  string `json:"reason,omitempty"`
	Pasted  bool   `json:"pasted,omitempty"`
	Command string `json:"command,omitempty"`
}

// ChatModelCommand builds only a protocol-defined model command. It validates
// the selection and capability; session and transcript belong to the caller.
func ChatModelCommand(spec AgentSpec, p ChatModelParams) (string, bool) {
	if !spec.ChatModel {
		return "", false
	}
	if spec.ChatModelCatalog {
		if p.Ultracode != nil || !ValidCodexChatModelID(p.Model) || !ValidCodexChatEffort(p.Effort) {
			return "", false
		}
		return ChatModelCommandPrefix + " " + p.Model + " --reasoning=" + p.Effort, true
	}
	choices := 0
	if p.Model != "" {
		choices++
	}
	if p.Effort != "" {
		choices++
	}
	if p.Ultracode != nil {
		choices++
	}
	if choices != 1 {
		return "", false
	}
	switch {
	case slices.Contains(claudeChatModelAliases, p.Model):
		return ChatModelCommandPrefix + " " + p.Model, true
	case slices.Contains(claudeChatModelEfforts, p.Effort):
		return ChatEffortCommandPrefix + " " + p.Effort, true
	case p.Ultracode != nil:
		if *p.Ultracode {
			return ChatUltracodeOn, true
		}
		return ChatUltracodeOff, true
	}
	return "", false
}

// ChatModelCommandValid recognizes exactly the fixed Claude picker commands.
// Catalog commands are generated from validated structured selections instead.
func ChatModelCommandValid(text string) bool {
	if text == ChatUltracodeOn || text == ChatUltracodeOff {
		return true
	}
	if alias, ok := strings.CutPrefix(text, ChatModelCommandPrefix+" "); ok {
		return slices.Contains(claudeChatModelAliases, alias)
	}
	if effort, ok := strings.CutPrefix(text, ChatEffortCommandPrefix+" "); ok {
		return slices.Contains(claudeChatModelEfforts, effort)
	}
	return false
}
