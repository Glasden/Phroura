package view

import (
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// agentsTabID is the subagents tab's ID in the fixtures.
const agentsTabID = "s_1"

// boardTimeAgo is a time d from now as the snapshot writes it, to the second: half a
// second on, so that a running item's span, rounded to the second, is d whatever the
// clock's fraction. Ended ones' are floored to the minute and take the time as it is.
func boardTimeAgo(now time.Time, d time.Duration) string {
	return proto.ChatAgentTime(now.Add(d + time.Second/2))
}

// boardAgents is chatAgentsRunning as subagents.changed tells it, with the times of
// ADR-0067, and one subagent from an hour before that stopped on an error.
func boardAgents(l lang, now time.Time) *proto.ChatAgents {
	at := func(d time.Duration) string { return proto.ChatAgentTime(now.Add(d)) }
	run := func(d time.Duration) string { return boardTimeAgo(now, d) }
	a := chatAgentsRunning(l)
	a.Subagents[0].StartedAt, a.Subagents[0].EndedAt = at(-4*time.Minute), at(-2*time.Minute)
	a.Subagents[1].StartedAt = run(-3*time.Minute - 50*time.Second)
	a.Subagents[2].StartedAt = run(-50 * time.Second)
	a.Subagents = append(a.Subagents, proto.ChatSubagent{ID: "a0", ToolID: "t12", Type: "Explore",
		Label: l.s("找出用到旧筛选组件的测试", "Find the tests that use the old filter component"), Model: "haiku",
		State: proto.ChatAgentFailed, StartedAt: at(-74 * time.Minute), EndedAt: at(-71 * time.Minute)})
	a.Workflows[0].StartedAt = run(-3*time.Minute - 40*time.Second)
	return a
}

// boardAgentsOver is chatAgentsOver with its times: all of it ended.
func boardAgentsOver(l lang, now time.Time) *proto.ChatAgents {
	at := func(d time.Duration) string { return proto.ChatAgentTime(now.Add(d)) }
	a := chatAgentsOver(l)
	a.Subagents[0].StartedAt, a.Subagents[0].EndedAt = at(-40*time.Minute), at(-38*time.Minute)
	a.Subagents[1].StartedAt, a.Subagents[1].EndedAt = at(-40*time.Minute), at(-31*time.Minute)
	a.Subagents[2].StartedAt = at(-37 * time.Minute)
	a.Workflows[0].StartedAt, a.Workflows[0].EndedAt = at(-39*time.Minute), at(-36*time.Minute)
	return a
}

// withAgentsTab adds the shown session's subagents tab to the right island, chosen.
func withAgentsTab(m *Model) *Model {
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: agentsTabID, Kind: TabAgents, Agents: &AgentsTab{Session: m.Shown}})
	m.Right.Chosen, m.Right.Inbox, m.Panes.RightHidden = len(m.Right.Tabs)-1, false, false
	return m
}

// agentsBoardModel is the main window on the Chat of chatAgentsModel, whose last turn
// also delegated the two tasks of chatDelegationsRunning, its subagents tab open in
// the right island: the chip on the stack's bar, the tab's two groups, the workflow
// unfolded as it runs.
func agentsBoardModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatAgentsModel(t, l, now)
	m.Groups = chatDelegationGroups(l)
	p := m.Chats[m.Shown]
	p.SetBoard(boardAgents(l, now), chatDelegationsRunning(l, now))
	return withAgentsTab(m)
}

// agentsOverModel is the same on the terminal once all of it ended, the delegations
// taken back: the chip says how many ended, the workflow is folded.
func agentsOverModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatAgentsModel(t, l, now)
	m.Groups = chatDelegationGroups(l)
	p := m.Chats[m.Shown]
	p.On = false
	p.SetBoard(boardAgentsOver(l, now), chatDelegationsSettled(l, now))
	return withAgentsTab(m)
}

var agentsScreens = []screen{
	// ADR-0067: the chip before the branch, the tab with what runs and what ended,
	// the nested subagent under its own, the workflow's agents unfolded, the
	// delegation waiting on the user in the kiln red.
	{name: "main-agents", w: 1440, h: 900, model: agentsBoardModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.AgentsChipNeeds(1), tx.AgentsRunning(4), tx.AgentsEnded(2), "review-changes", "verify:SearchPage.tsx",
				"search-tags", tx.SessionWordNeedsYou(), tx.AgoMinutes(2), tx.AgoHours(1)}
		}},
	// The terminal: the chip is there too; all of it ended, the workflow folded.
	{name: "main-agents-over", w: 1440, h: 900, model: agentsOverModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.AgentsChipEnded(5), tx.AgentsRunning(0), tx.AgentsEnded(5), tx.ChatAgentFailed(), tx.ChatWorkflowPhaseAgents(8)}
		}},
}
