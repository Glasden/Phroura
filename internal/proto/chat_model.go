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
	ChatFastOn              = "/fast on"
	ChatFastOff             = "/fast off"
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
	AgentSessionID string `json:"agentSessionId,omitempty"`
	AgentPID       int    `json:"agentPid,omitempty"`
	Binding        string `json:"binding,omitempty"`
	NativeMenu     bool   `json:"nativeMenu,omitempty"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	Ultracode      *bool  `json:"ultracode,omitempty"`
	Speed          string `json:"speed,omitempty"`
	Fast           *bool  `json:"fast,omitempty"`
	// Planner and Executor go with Model ChatModelOrchestrator only (agy, §6.23).
	Planner  *ChatModelRole `json:"planner,omitempty"`
	Executor *ChatModelRole `json:"executor,omitempty"`
}

func (p *ChatModelParams) Validate() *Error {
	if !validTarget(p.Session) {
		return Errorf(CodeInvalidParams, "invalid chat model parameters")
	}
	if p.TranscriptPath != "" && (!validAbsolutePath(p.TranscriptPath) || path.Clean(p.TranscriptPath) != p.TranscriptPath) {
		return Errorf(CodeInvalidParams, "invalid chat transcript path")
	}
	spec, known := LookupAgent(p.Agent)
	if p.Fast != nil && !spec.ChatModelFast || p.Speed != "" && !spec.ChatModelSpeed {
		return Errorf(CodeInvalidParams, "unexpected chat model speed fields")
	}
	if spec.ChatModelLive && spec.ChatModelRoles {
		return p.validateRoles(spec)
	}
	if p.Planner != nil || p.Executor != nil {
		return Errorf(CodeInvalidParams, "unexpected orchestrator roles")
	}
	if spec.ChatModelLive {
		if !validLiveModelTarget(p.Agent, p.TranscriptPath, p.AgentSessionID, p.AgentPID) || !ValidChatModelBinding(p.Binding) || p.Ultracode != nil {
			return Errorf(CodeInvalidParams, "invalid live chat model target")
		}
		if p.NativeMenu {
			if !spec.ChatAPI || p.AgentPID <= 0 || p.Model != "" || p.Effort != "" {
				return Errorf(CodeInvalidParams, "invalid native model menu")
			}
		} else if !ValidLiveChatModelID(p.Model) || (p.Effort != "" && !ValidLiveChatEffort(p.Effort)) {
			return Errorf(CodeInvalidParams, "invalid live chat model selection")
		}
		return nil
	}
	if p.Binding != "" || p.NativeMenu || p.AgentSessionID != "" || p.AgentPID != 0 {
		return Errorf(CodeInvalidParams, "unexpected live chat model fields")
	}
	if known && spec.ChatModel {
		if _, valid := ChatModelCommand(spec, *p); !valid {
			return Errorf(CodeInvalidParams, "invalid chat model selection")
		}
	}
	return nil
}

type ChatModelResult struct {
	Sent    bool                `json:"sent"`
	Reason  string              `json:"reason,omitempty"`
	Pasted  bool                `json:"pasted,omitempty"`
	Command string              `json:"command,omitempty"`
	Current *ChatModelSelection `json:"current,omitempty"`
}

// ChatModelCommand builds only a protocol-defined model command. It validates
// the selection and capability; session and transcript belong to the caller.
func ChatModelCommand(spec AgentSpec, p ChatModelParams) (string, bool) {
	if !spec.ChatModel || spec.ChatModelLive {
		return "", false
	}
	if spec.ChatModelCatalog {
		if p.Ultracode != nil || p.Fast != nil || !ValidCodexChatModelID(p.Model) || !ValidCodexChatEffort(p.Effort) ||
			p.Speed != "" && !ValidCodexChatSpeed(p.Speed) {
			return "", false
		}
		command := ChatModelCommandPrefix + " " + p.Model + " --reasoning=" + p.Effort
		if p.Speed != "" {
			command += " --speed=" + p.Speed
		}
		return command, true
	}
	if p.Speed != "" {
		return "", false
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
	if p.Fast != nil {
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
	case p.Fast != nil:
		if *p.Fast {
			return ChatFastOn, true
		}
		return ChatFastOff, true
	}
	return "", false
}

// ChatModelCommandParams reads command back into the selection ChatModelCommand
// makes it of, ok only when command is exactly what that selection makes: the
// desktop's picker hands chat.model what it would once have pasted (ADR-0124 §5),
// and the round trip checks the aliases, levels and tiers.
func ChatModelCommandParams(spec AgentSpec, command string) (ChatModelParams, bool) {
	p := ChatModelParams{Agent: spec.Kind}
	if !spec.ChatModel || spec.ChatModelLive {
		return p, false
	}
	if spec.ChatModelCatalog {
		args, ok := strings.CutPrefix(command, ChatModelCommandPrefix+" ")
		if !ok {
			return p, false
		}
		model, settings, _ := strings.Cut(args, " --reasoning=")
		p.Model = model
		p.Effort, p.Speed, _ = strings.Cut(settings, " --speed=")
	} else {
		switch command {
		case ChatUltracodeOn, ChatUltracodeOff:
			p.Ultracode = new(command == ChatUltracodeOn)
		case ChatFastOn, ChatFastOff:
			p.Fast = new(command == ChatFastOn)
		default:
			prefix, arg, _ := strings.Cut(command, " ")
			switch prefix {
			case ChatModelCommandPrefix:
				p.Model = arg
			case ChatEffortCommandPrefix:
				p.Effort = arg
			}
		}
	}
	canonical, ok := ChatModelCommand(spec, p)
	return p, ok && command == canonical
}

// ChatModelCommandValid recognizes exactly the fixed Claude picker commands.
// Catalog commands are generated from validated structured selections instead.
func ChatModelCommandValid(text string) bool {
	switch text {
	case ChatUltracodeOn, ChatUltracodeOff, ChatFastOn, ChatFastOff:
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
