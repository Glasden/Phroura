package proto

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxChatModels = 64
const MaxLiveChatModels = 512

type ChatModelsParams struct {
	SubscriptionID string `json:"subscriptionId,omitempty"`
	Session        string `json:"session"`
	Agent          string `json:"agent,omitempty"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
	AgentSessionID string `json:"agentSessionId,omitempty"`
	AgentPID       int    `json:"agentPid,omitempty"`
	CurrentOnly    bool   `json:"currentOnly,omitempty"`
}

func (p *ChatModelsParams) Validate() *Error {
	if !validTarget(p.Session) {
		return Errorf(CodeInvalidParams, "invalid chat model catalog session")
	}
	if p.Agent != "" {
		if p.SubscriptionID != "" {
			return Errorf(CodeInvalidParams, "invalid live chat model target")
		}
		if spec, _ := LookupAgent(p.Agent); spec.ChatModelCatalog && !spec.ChatModelLive {
			// Codex before its first message has no record to subscribe to: its pane
			// is the target (ADR-0082).
			if p.TranscriptPath != "" || p.AgentSessionID != "" || p.AgentPID != 0 {
				return Errorf(CodeInvalidParams, "invalid chat model catalog pane target")
			}
		} else if !validLiveModelTarget(p.Agent, p.TranscriptPath, p.AgentSessionID, p.AgentPID) {
			return Errorf(CodeInvalidParams, "invalid live chat model target")
		}
	} else if !chatID.MatchString(p.SubscriptionID) || p.TranscriptPath != "" || p.AgentSessionID != "" || p.AgentPID != 0 || p.CurrentOnly {
		return Errorf(CodeInvalidParams, "invalid chat model catalog parameters")
	}
	return nil
}

type ChatModelsResult struct {
	Models  []ChatModelOption   `json:"models"`
	Current *ChatModelSelection `json:"current,omitempty"`
	Binding string              `json:"binding,omitempty"`
	Reason  string              `json:"reason,omitempty"`
	// Mode and Orchestrator come only from an agent with ChatModelRoles (agy, §6.16).
	Mode         string                `json:"mode,omitempty"`
	Orchestrator *ChatModelRoleOptions `json:"orchestrator,omitempty"`
}

func validLiveModelTarget(agent, file, id string, pid int) bool {
	spec, ok := LookupAgent(agent)
	if !ok || !spec.ChatModelLive {
		return false
	}
	if spec.ChatAPI {
		return file == "" && ((id == "" && pid > 0) || (ValidOpenCodeSessionID(id) && pid == 0))
	}
	if spec.ChatModelRoles {
		return validRolesTarget(file, id, pid)
	}
	return validAbsolutePath(file) && path.Clean(file) == file && id == "" && pid == 0
}

// ChatModelSelection is a complete snapshot from the live agent. An empty
// OpenCode effort selects the model default and clears any earlier variant.
type ChatModelSelection struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Effort string `json:"effort,omitempty"`
	Speed  string `json:"speed,omitempty"`
	// Planner and Executor are there exactly when ID is ChatModelOrchestrator (agy).
	Planner  *ChatModelRole `json:"planner,omitempty"`
	Executor *ChatModelRole `json:"executor,omitempty"`
}

func validModelToken(s string, limit int) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
}

func ValidLiveChatModelID(id string) bool {
	provider, model, ok := strings.Cut(id, "/")
	return ok && provider != "" && model != "" && validModelToken(id, 256)
}

func ValidLiveChatEffort(effort string) bool { return validModelToken(effort, 64) }

var chatModelBinding = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidChatModelBinding(s string) bool { return chatModelBinding.MatchString(s) }

func (m *ChatModelSelection) Valid() bool {
	return m != nil && m.Planner == nil && m.Executor == nil && m.Speed == "" && ValidLiveChatModelID(m.ID) && ValidChatModelName(m.Name) &&
		(m.Effort == "" || ValidLiveChatEffort(m.Effort))
}

// ValidCodex validates the model Codex's status line shows (ADR-0082): one of its
// catalog's IDs, maybe that one's name, the level, and optional speed.
func (m *ChatModelSelection) ValidCodex() bool {
	return m != nil && m.Planner == nil && m.Executor == nil && ValidCodexChatModelID(m.ID) && ValidChatModelName(m.Name) &&
		ValidCodexChatEffort(m.Effort) && (m.Speed == "" || ValidCodexChatSpeed(m.Speed))
}

// ValidFor validates a live selection from the agent spec describes: agy's
// (ChatModelRoles) has plain IDs, its own levels and the Orchestrator's roles.
func (m *ChatModelSelection) ValidFor(spec AgentSpec) bool {
	if spec.ChatModelRoles {
		return m.validRoles(spec)
	}
	return m.Valid()
}

func (m ChatModelOption) ValidLive() bool {
	if !ValidLiveChatModelID(m.ID) || !ValidChatModelName(m.Name) || len(m.Efforts) > 32 || len(m.Tiers) != 0 {
		return false
	}
	for i, effort := range m.Efforts {
		if !ValidLiveChatEffort(effort) || slices.Contains(m.Efforts[:i], effort) {
			return false
		}
	}
	return m.DefaultEffort == "" || slices.Contains(m.Efforts, m.DefaultEffort)
}

// ValidLiveFor validates a live catalog from the agent spec describes (§6.16).
func (r ChatModelsResult) ValidLiveFor(spec AgentSpec) bool {
	if spec.ChatModelRoles {
		return r.validRoles(spec)
	}
	return r.ValidLive()
}

func (r ChatModelsResult) ValidLive() bool {
	if r.Models == nil || len(r.Models) > MaxLiveChatModels || (r.Current != nil && !r.Current.Valid()) || r.Orchestrator != nil || r.Mode != "" {
		return false
	}
	if r.Reason == "" && (r.Current == nil || !ValidChatModelBinding(r.Binding)) {
		return false
	}
	seen := make(map[string]bool, len(r.Models))
	for _, m := range r.Models {
		if seen[m.ID] || !m.ValidLive() {
			return false
		}
		seen[m.ID] = true
	}
	return true
}

type ChatModelOption struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Efforts       []string `json:"efforts"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
	Tiers         []string `json:"tiers,omitempty"`
}

var codexChatModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)

// ValidCodexChatModelID reports whether id can be a single /model argument.
func ValidCodexChatModelID(id string) bool {
	return len(id) <= MaxChatModelIDBytes && codexChatModelID.MatchString(id)
}

// ValidChatModelName validates the optional display name in a model catalog.
func ValidChatModelName(name string) bool {
	return len(name) <= MaxChatModelNameBytes && !hasControl(name)
}

func (m ChatModelOption) Valid() bool {
	if !ValidCodexChatModelID(m.ID) || !ValidChatModelName(m.Name) || len(m.Efforts) == 0 || !validAgentModelTiers(m.Tiers) {
		return false
	}
	for i, effort := range m.Efforts {
		if !ValidCodexChatEffort(effort) || slices.Contains(m.Efforts[:i], effort) {
			return false
		}
	}
	return m.DefaultEffort == "" || slices.Contains(m.Efforts, m.DefaultEffort)
}

// Valid validates a Codex catalog: by subscription, or by pane before the first
// message, when it may tell the current model its status line shows (ADR-0082).
func (r ChatModelsResult) Valid() bool {
	if r.Models == nil || len(r.Models) > MaxChatModels || r.Binding != "" || r.Reason != "" || r.Orchestrator != nil || r.Mode != "" || r.Current != nil && !r.Current.ValidCodex() {
		return false
	}
	seen := make(map[string]bool, len(r.Models))
	for _, model := range r.Models {
		if !model.Valid() || seen[model.ID] {
			return false
		}
		seen[model.ID] = true
	}
	return true
}
