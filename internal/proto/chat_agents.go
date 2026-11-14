package proto

import (
	"regexp"
	"slices"
	"unicode/utf8"
)

// What an agent's own subagents and workflows are doing (§6.13 `agents`,
// ADR-0044). The states say what the agent's files settle, no more: done is an
// end, not a success.
const (
	ChatAgentRunning     = "running"
	ChatAgentDone        = "done"
	ChatAgentFailed      = "failed"
	ChatAgentStopped     = "stopped"
	ChatAgentInterrupted = "interrupted"

	MaxChatSubagents       = 200
	MaxChatWorkflows       = 20
	MaxChatWorkflowAgents  = 200
	MaxChatWorkflowPhases  = 50
	MaxChatAgentNameBytes  = 128
	MaxChatAgentLabelBytes = 256
	MaxChatAgentNoteBytes  = 1024
)

var chatAgentID = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)

// ValidChatAgentID reports whether s can name a subagent or a workflow run.
func ValidChatAgentID(s string) bool { return chatAgentID.MatchString(s) }

// ValidChatAgentState reports whether s is one of the states of §6.13.
func ValidChatAgentState(s string) bool {
	switch s {
	case ChatAgentRunning, ChatAgentDone, ChatAgentFailed, ChatAgentStopped, ChatAgentInterrupted:
		return true
	}
	return false
}

// ChatAgents is the whole of it at once: an event that carries one replaces
// what the terminal had.
type ChatAgents struct {
	Subagents []ChatSubagent `json:"subagents,omitempty"`
	Workflows []ChatWorkflow `json:"workflows,omitempty"`
}

// ChatSubagent is a subagent the agent started itself. ToolID is the call that
// started it, in the record of Parent when there is one. ScriptToolID is the
// Code Mode call whose code made that call: the record has the code's calls only
// once they end, and the code's own call from the start.
type ChatSubagent struct {
	ID           string `json:"id"`
	ToolID       string `json:"toolId,omitempty"`
	ScriptToolID string `json:"scriptToolId,omitempty"`
	Parent       string `json:"parent,omitempty"`
	Type         string `json:"type,omitempty"`
	Label        string `json:"label,omitempty"`
	Model        string `json:"model,omitempty"`
	State        string `json:"state"`
}

// ChatWorkflow is one run of a workflow. Run is the ref of the tool result that
// launched it. The totals and Summary come with its end, File (its summary file,
// for the user to open) with that file (ADR-0046).
type ChatWorkflow struct {
	Run        string              `json:"run"`
	Name       string              `json:"name,omitempty"`
	Summary    string              `json:"summary,omitempty"`
	State      string              `json:"state"`
	Error      string              `json:"error,omitempty"`
	Phases     []string            `json:"phases,omitempty"`
	Agents     []ChatWorkflowAgent `json:"agents,omitempty"`
	Tokens     int                 `json:"tokens,omitempty"`
	ToolCalls  int                 `json:"toolCalls,omitempty"`
	DurationMs int64               `json:"durationMs,omitempty"`
	File       string              `json:"file,omitempty"`
}

type ChatWorkflowAgent struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	Phase string `json:"phase,omitempty"`
	Model string `json:"model,omitempty"`
	State string `json:"state"`
}

// Empty reports that there is nothing to tell: such a value is left out of a
// reset.
func (a ChatAgents) Empty() bool { return len(a.Subagents) == 0 && len(a.Workflows) == 0 }

// Valid is what a receiver holds an event to. A sender gets there with
// Normalized.
func (a ChatAgents) Valid() bool {
	if len(a.Subagents) > MaxChatSubagents || len(a.Workflows) > MaxChatWorkflows {
		return false
	}
	for _, s := range a.Subagents {
		if !ValidChatAgentID(s.ID) || !ValidChatAgentState(s.State) || s.Parent != "" && !ValidChatAgentID(s.Parent) ||
			!validChatText(s.ToolID, MaxChatToolBytes) || !validChatText(s.ScriptToolID, MaxChatToolBytes) || !validChatText(s.Type, MaxChatAgentNameBytes) ||
			!validChatText(s.Label, MaxChatAgentLabelBytes) || !validChatText(s.Model, MaxChatAgentNameBytes) {
			return false
		}
	}
	for _, w := range a.Workflows {
		if !ValidChatAgentID(w.Run) || !ValidChatAgentState(w.State) || len(w.Phases) > MaxChatWorkflowPhases || len(w.Agents) > MaxChatWorkflowAgents ||
			!validChatText(w.Name, MaxChatAgentNameBytes) || !validChatText(w.Summary, MaxChatAgentNoteBytes) || !validChatText(w.Error, MaxChatAgentNoteBytes) ||
			w.Tokens < 0 || w.ToolCalls < 0 || w.DurationMs < 0 || w.File != "" && !validChatDelegationPath(w.File) {
			return false
		}
		for _, phase := range w.Phases {
			if phase == "" || !validChatText(phase, MaxChatAgentNameBytes) {
				return false
			}
		}
		for _, agent := range w.Agents {
			if !ValidChatAgentID(agent.ID) || !ValidChatAgentState(agent.State) || agent.Phase != "" && !slices.Contains(w.Phases, agent.Phase) ||
				!validChatText(agent.Label, MaxChatAgentLabelBytes) || !validChatText(agent.Model, MaxChatAgentNameBytes) {
				return false
			}
		}
	}
	return true
}

// Normalized makes what was read of an agent's files fit §6.13: an item without
// a usable ID or state goes, another field that does not fit is left out, a text
// too long is cut, and of too many items the ones that began first go. The lists
// are taken to be in the order the items began.
func (a ChatAgents) Normalized() ChatAgents {
	var out ChatAgents
	for _, s := range a.Subagents {
		if !ValidChatAgentID(s.ID) || !ValidChatAgentState(s.State) {
			continue
		}
		if !ValidChatAgentID(s.Parent) {
			s.Parent = ""
		}
		if !validChatText(s.ToolID, MaxChatToolBytes) {
			s.ToolID = ""
		}
		if !validChatText(s.ScriptToolID, MaxChatToolBytes) {
			s.ScriptToolID = ""
		}
		s.Type, s.Label, s.Model = chatAgentText(s.Type, MaxChatAgentNameBytes), chatAgentText(s.Label, MaxChatAgentLabelBytes), chatAgentText(s.Model, MaxChatAgentNameBytes)
		out.Subagents = append(out.Subagents, s)
	}
	out.Subagents = chatAgentsLast(out.Subagents, MaxChatSubagents)
	for _, w := range a.Workflows {
		if !ValidChatAgentID(w.Run) || !ValidChatAgentState(w.State) {
			continue
		}
		w.Name, w.Summary, w.Error = chatAgentText(w.Name, MaxChatAgentNameBytes), chatAgentText(w.Summary, MaxChatAgentNoteBytes), chatAgentText(w.Error, MaxChatAgentNoteBytes)
		w.Tokens, w.ToolCalls, w.DurationMs = max(w.Tokens, 0), max(w.ToolCalls, 0), max(w.DurationMs, 0)
		if !validChatDelegationPath(w.File) {
			w.File = ""
		}
		var phases []string
		for _, phase := range w.Phases {
			if phase = chatAgentText(phase, MaxChatAgentNameBytes); phase != "" && !slices.Contains(phases, phase) {
				phases = append(phases, phase)
			}
		}
		w.Phases = chatAgentsLast(phases, MaxChatWorkflowPhases)
		var agents []ChatWorkflowAgent
		for _, agent := range w.Agents {
			if !ValidChatAgentID(agent.ID) || !ValidChatAgentState(agent.State) {
				continue
			}
			agent.Label, agent.Model = chatAgentText(agent.Label, MaxChatAgentLabelBytes), chatAgentText(agent.Model, MaxChatAgentNameBytes)
			if agent.Phase = chatAgentText(agent.Phase, MaxChatAgentNameBytes); !slices.Contains(w.Phases, agent.Phase) {
				agent.Phase = ""
			}
			agents = append(agents, agent)
		}
		w.Agents = chatAgentsLast(agents, MaxChatWorkflowAgents)
		out.Workflows = append(out.Workflows, w)
	}
	out.Workflows = chatAgentsLast(out.Workflows, MaxChatWorkflows)
	return out
}

// chatAgentText cuts s to limit bytes at a rune's edge; a text that is not valid
// UTF-8 or holds a control character is not shown at all.
func chatAgentText(s string, limit int) string {
	if !validChatText(s, len(s)) {
		return ""
	}
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func chatAgentsLast[T any](items []T, limit int) []T {
	if len(items) > limit {
		return items[len(items)-limit:]
	}
	return items
}
