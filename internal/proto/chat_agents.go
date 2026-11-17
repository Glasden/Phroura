package proto

import (
	"regexp"
	"slices"
	"time"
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
	// StartedAt and EndedAt are when it began and ended (ADR-0067), EndedAt only
	// for an end the files tell: done, failed, stopped.
	StartedAt string `json:"startedAt,omitempty"`
	EndedAt   string `json:"endedAt,omitempty"`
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
	// StartedAt and EndedAt as a subagent's (ADR-0067).
	StartedAt string `json:"startedAt,omitempty"`
	EndedAt   string `json:"endedAt,omitempty"`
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
			!validChatText(s.Label, MaxChatAgentLabelBytes) || !validChatText(s.Model, MaxChatAgentNameBytes) || !validChatAgentTimes(s.State, s.StartedAt, s.EndedAt) {
			return false
		}
	}
	for _, w := range a.Workflows {
		if !ValidChatAgentID(w.Run) || !ValidChatAgentState(w.State) || len(w.Phases) > MaxChatWorkflowPhases || len(w.Agents) > MaxChatWorkflowAgents ||
			!validChatText(w.Name, MaxChatAgentNameBytes) || !validChatText(w.Summary, MaxChatAgentNoteBytes) || !validChatText(w.Error, MaxChatAgentNoteBytes) ||
			w.Tokens < 0 || w.ToolCalls < 0 || w.DurationMs < 0 || w.File != "" && !validChatDelegationPath(w.File) || !validChatAgentTimes(w.State, w.StartedAt, w.EndedAt) {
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
		s.StartedAt, s.EndedAt = chatAgentTimes(s.State, s.StartedAt, s.EndedAt)
		out.Subagents = append(out.Subagents, s)
	}
	out.Subagents = chatAgentsLast(out.Subagents, MaxChatSubagents)
	for _, w := range a.Workflows {
		if !ValidChatAgentID(w.Run) || !ValidChatAgentState(w.State) {
			continue
		}
		w.Name, w.Summary, w.Error = chatAgentText(w.Name, MaxChatAgentNameBytes), chatAgentText(w.Summary, MaxChatAgentNoteBytes), chatAgentText(w.Error, MaxChatAgentNoteBytes)
		w.Tokens, w.ToolCalls, w.DurationMs = max(w.Tokens, 0), max(w.ToolCalls, 0), max(w.DurationMs, 0)
		w.StartedAt, w.EndedAt = chatAgentTimes(w.State, w.StartedAt, w.EndedAt)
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

// ChatAgentTimeLayout is how startedAt and endedAt are written (§6.13): UTC, to
// the second.
const ChatAgentTimeLayout = "2006-01-02T15:04:05Z"

// ChatAgentTime writes t as startedAt and endedAt are; the zero time is "".
func ChatAgentTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(ChatAgentTimeLayout)
}

// ParseChatAgentTime reads a startedAt or endedAt; false for one not written so.
func ParseChatAgentTime(s string) (time.Time, bool) {
	t, err := time.Parse(ChatAgentTimeLayout, s)
	return t, err == nil && t.Format(ChatAgentTimeLayout) == s
}

// chatAgentEnded says that state is an end the files tell, which has a time.
func chatAgentEnded(state string) bool {
	return state == ChatAgentDone || state == ChatAgentFailed || state == ChatAgentStopped
}

// validChatAgentTimes: each time, if any, as §6.13 writes it; an end only for
// an ended state, and not before the start.
func validChatAgentTimes(state, started, ended string) bool {
	s, okS := ParseChatAgentTime(started)
	e, okE := ParseChatAgentTime(ended)
	if started != "" && !okS || ended != "" && (!okE || !chatAgentEnded(state)) {
		return false
	}
	return !okS || !okE || !e.Before(s)
}

// chatAgentTimes keeps of a start and an end what §6.13 allows: one that
// doesn't fit goes, and of an end before the start, the end.
func chatAgentTimes(state, started, ended string) (string, string) {
	if _, ok := ParseChatAgentTime(started); !ok {
		started = ""
	}
	if _, ok := ParseChatAgentTime(ended); !ok || !chatAgentEnded(state) {
		ended = ""
	}
	if !validChatAgentTimes(state, started, ended) {
		ended = ""
	}
	return started, ended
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
