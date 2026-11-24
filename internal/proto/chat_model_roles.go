package proto

import (
	"path"
	"regexp"
	"slices"
)

// ChatModelOrchestrator is agy's three Orchestrator presets as one catalog item:
// choosing it chooses a Planner and an Executor too (§6.16, ADR-0090).
const ChatModelOrchestrator = "orchestrator"

// MaxChatModelRoleOptions caps each role's candidates in chat.models (§6.16).
const MaxChatModelRoleOptions = 16

// ChatModelRole is one role of the Orchestrator. In a current selection its id is
// there only when the catalog has a model by its name; in chat.model params the id
// is required and the name is not sent.
type ChatModelRole struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// ChatModelRoleOptions are the Planner and Executor candidates (§6.16).
type ChatModelRoleOptions struct {
	Planners  []ChatModelOption `json:"planners"`
	Executors []ChatModelOption `json:"executors"`
}

var plainChatModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidPlainChatModelID reports whether id can follow /model as agy's argument:
// ASCII letters, digits and ._-, a letter or digit first, at most 128 bytes.
func ValidPlainChatModelID(id string) bool { return plainChatModelID.MatchString(id) }

func roleEffortOK(spec AgentSpec, effort string) bool {
	return effort == "" || slices.Contains(spec.ChatEfforts, effort)
}

// validRolesTarget: agy's live target is its record, or before the first message its
// process in the pane; never an agent session ID (§6.16).
func validRolesTarget(file, id string, pid int) bool {
	if id != "" {
		return false
	}
	if file == "" {
		return pid > 0
	}
	return pid == 0 && validAbsolutePath(file) && path.Clean(file) == file
}

func (r *ChatModelRole) valid(spec AgentSpec) bool {
	return r != nil && (r.ID == "" && r.Name != "" || ValidPlainChatModelID(r.ID) && r.ID != ChatModelOrchestrator) &&
		ValidChatModelName(r.Name) && roleEffortOK(spec, r.Effort)
}

func (m *ChatModelSelection) validRoles(spec AgentSpec) bool {
	if m == nil || m.Speed != "" || !ValidChatModelName(m.Name) {
		return false
	}
	if m.ID == ChatModelOrchestrator {
		return m.Effort == "" && m.Planner.valid(spec) && m.Executor.valid(spec)
	}
	return m.Planner == nil && m.Executor == nil && ValidPlainChatModelID(m.ID) && roleEffortOK(spec, m.Effort)
}

func (m ChatModelOption) validRoles(spec AgentSpec) bool {
	if !ValidPlainChatModelID(m.ID) || !ValidChatModelName(m.Name) || m.Efforts == nil || m.DefaultEffort != "" || len(m.Tiers) != 0 ||
		m.ID == ChatModelOrchestrator && len(m.Efforts) != 0 {
		return false
	}
	for i, effort := range m.Efforts {
		if !slices.Contains(spec.ChatEfforts, effort) || slices.Contains(m.Efforts[:i], effort) {
			return false
		}
	}
	return true
}

func validRoleOptions(spec AgentSpec, options []ChatModelOption) bool {
	if options == nil || len(options) > MaxChatModelRoleOptions {
		return false
	}
	seen := make(map[string]bool, len(options))
	for _, m := range options {
		if seen[m.ID] || m.ID == ChatModelOrchestrator || !m.validRoles(spec) {
			return false
		}
		seen[m.ID] = true
	}
	return true
}

// ValidMode: any short token; clients show only the modes they know (§6.16).
func ValidChatModelMode(mode string) bool { return mode == "" || validModelToken(mode, 32) }

func (r ChatModelsResult) validRoles(spec AgentSpec) bool {
	if r.Models == nil || len(r.Models) > MaxLiveChatModels || r.Current != nil && !r.Current.validRoles(spec) ||
		r.Binding != "" && !ValidChatModelBinding(r.Binding) || !ValidChatModelMode(r.Mode) {
		return false
	}
	if r.Reason == "" && (r.Current == nil || r.Binding == "") {
		return false
	}
	seen := make(map[string]bool, len(r.Models))
	for _, m := range r.Models {
		if seen[m.ID] || !m.validRoles(spec) {
			return false
		}
		seen[m.ID] = true
	}
	if o := r.Orchestrator; o != nil && (!seen[ChatModelOrchestrator] || !validRoleOptions(spec, o.Planners) || !validRoleOptions(spec, o.Executors)) {
		return false
	}
	return true
}

func (p *ChatModelParams) validateRoles(spec AgentSpec) *Error {
	if !validRolesTarget(p.TranscriptPath, p.AgentSessionID, p.AgentPID) || !ValidChatModelBinding(p.Binding) || p.Ultracode != nil || p.NativeMenu {
		return Errorf(CodeInvalidParams, "invalid live chat model target")
	}
	role := func(r *ChatModelRole) bool {
		return r != nil && r.Name == "" && ValidPlainChatModelID(r.ID) && r.ID != ChatModelOrchestrator && roleEffortOK(spec, r.Effort)
	}
	if p.Model == ChatModelOrchestrator {
		if p.Effort != "" || !role(p.Planner) || !role(p.Executor) {
			return Errorf(CodeInvalidParams, "invalid orchestrator selection")
		}
	} else if p.Planner != nil || p.Executor != nil || !ValidPlainChatModelID(p.Model) || !roleEffortOK(spec, p.Effort) {
		return Errorf(CodeInvalidParams, "invalid live chat model selection")
	}
	return nil
}
