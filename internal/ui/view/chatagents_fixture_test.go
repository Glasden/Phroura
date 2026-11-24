package view

import (
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// chatAgentsRows is a turn that started two subagents and a workflow and ended
// before they did, as Claude Code's own always do (ADR-0044).
func chatAgentsRows(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	callers := l.s("找出搜索页的调用方", "Find the callers of the search page")
	flow := l.s("梳理筛选条件的数据流", "Trace how the filters flow")
	return []proto.ChatRow{
		{Offset: 100, At: at(-4 * time.Minute), Kind: proto.ChatKindUser, Text: l.s(
			"合并前把这个分支审一遍：正确性和性能分开看，找到的问题逐条核实。",
			"Review this branch before the merge: correctness and performance apart, each finding verified.")},
		{Offset: 200, Kind: proto.ChatKindThinking, Text: l.s("先摸清调用关系，审查交给工作流。", "The call graph first; the review goes to a workflow."), DurationMs: chatFloat(3000)},
		{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "t31", Tool: "Agent", Title: callers, Summary: callers, Text: callers},
		{Offset: 310, Kind: proto.ChatKindToolResult, ToolID: "t31", Text: "Async agent launched successfully."},
		{Offset: 400, Kind: proto.ChatKindToolUse, ToolID: "t32", Tool: "Agent", Title: flow, Summary: flow, Text: flow},
		{Offset: 410, Kind: proto.ChatKindToolResult, ToolID: "t32", Text: "Async agent launched successfully."},
		{Offset: 500, Kind: proto.ChatKindToolUse, ToolID: "t33", Tool: "Workflow", Text: "export const meta = { name: 'review-changes' }"},
		{Offset: 510, Kind: proto.ChatKindToolResult, ToolID: "t33", Ref: "wf_912a8f4d-604", Text: "Workflow launched in background."},
		{Offset: 600, Kind: proto.ChatKindText, Text: l.s(
			"派了两个子代理去摸清调用关系，审查工作流在后台跑：正确性和性能各审各的，找到的问题逐条核实。都结束后我来汇总。",
			"Two subagents are mapping the call graph, and the review workflow runs in the background: correctness and performance apart, each finding verified. I'll sum up once they end.")},
		{Offset: 700, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(21000)},
	}
}

// chatAgentsRunning is what the agent's files say while all of it is at work: one
// subagent ended, one running with one of its own, and the workflow in its
// second phase.
func chatAgentsRunning(l lang) *proto.ChatAgents {
	return &proto.ChatAgents{
		Subagents: []proto.ChatSubagent{
			{ID: "a1", ToolID: "t31", Type: "Explore", Label: l.s("找出搜索页的调用方", "Find the callers of the search page"), Model: "haiku", State: proto.ChatAgentDone},
			{ID: "a2", ToolID: "t32", Type: "general-purpose", Label: l.s("梳理筛选条件的数据流", "Trace how the filters flow"), State: proto.ChatAgentRunning},
			{ID: "a3", ToolID: "t90", Parent: "a2", Type: "Explore", Label: l.s("找 URL 参数的读写处", "Find where the URL's parameters are read and written"), Model: "haiku", State: proto.ChatAgentRunning},
		},
		Workflows: []proto.ChatWorkflow{{Run: "wf_912a8f4d-604", Name: "review-changes", State: proto.ChatAgentRunning, Phases: []string{"Review", "Verify"},
			Agents: []proto.ChatWorkflowAgent{
				{ID: "b1", Label: "review:bugs", Phase: "Review", Model: "sonnet", State: proto.ChatAgentDone},
				{ID: "b2", Label: "review:perf", Phase: "Review", Model: "sonnet", State: proto.ChatAgentRunning},
				{ID: "b3", Label: "verify:SearchPage.tsx", Phase: "Verify", Model: "sonnet", State: proto.ChatAgentRunning},
			}}},
	}
}

// chatAgentsOver is the same once it is over, none of it as hoped: a subagent
// stopped on an error and the one under it was stopped, and the workflow ended
// with an agent that failed, more agents than its card first shows, and a phase
// none of whose agents started.
func chatAgentsOver(l lang) *proto.ChatAgents {
	a := chatAgentsRunning(l)
	a.Subagents[1].State, a.Subagents[2].State = proto.ChatAgentFailed, proto.ChatAgentStopped
	w := &a.Workflows[0]
	w.State, w.Summary = proto.ChatAgentDone, l.s("按维度审查改动，逐条核实发现的问题", "Review the changes by dimension, verify each finding")
	w.Phases = []string{"Review", "Verify", "Report"}
	w.Agents = []proto.ChatWorkflowAgent{
		{ID: "b1", Label: "review:bugs", Phase: "Review", Model: "sonnet", State: proto.ChatAgentDone},
		{ID: "b2", Label: "review:perf", Phase: "Review", Model: "sonnet", State: proto.ChatAgentDone},
		{ID: "b3", Label: "verify:SearchPage.tsx", Phase: "Verify", Model: "sonnet", State: proto.ChatAgentDone},
		{ID: "b4", Label: "verify:useFilters.ts", Phase: "Verify", Model: "sonnet", State: proto.ChatAgentFailed},
		{ID: "b5", Label: "verify:EmptyState.tsx", Phase: "Verify", Model: "sonnet", State: proto.ChatAgentDone},
		{ID: "b6", Label: "verify:url.ts", Phase: "Verify", Model: "sonnet", State: proto.ChatAgentDone},
		{ID: "b7", Label: "verify:SearchPage.test.tsx", Phase: "Verify", Model: "sonnet", State: proto.ChatAgentDone},
		{ID: "b8", Label: "verify:filters.css", Phase: "Verify", Model: "sonnet", State: proto.ChatAgentDone},
	}
	w.Tokens, w.ToolCalls, w.DurationMs = 184300, 47, 154000
	return a
}

// chatAgentsModel is the main window on a Chat whose last turn started subagents
// and a workflow that go on behind it, the agent idle: its row says how many of
// them still run, as its hook told at the turn's end.
func chatAgentsModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	m.Groups = groups(l, widget.SessionIdle)
	m.Groups[0].Sessions[0].Background = widget.SessionBackground{Subagents: 2, Workflows: 1}
	p := m.Chats[m.Shown]
	p.Send, p.Images = ChatSendReady, nil
	p.Reset(chatAgentsRows(l, now))
	p.BarTurn = chatBarTurnOf(p.Rows())
	p.SetAgents(chatAgentsRunning(l))
	return m
}

var chatAgentScreens = []screen{
	// ADR-0044: the turn folded, as it is once it ended, and under its line what it
	// started: a row for each subagent, the nested one under its own, and the
	// workflow's card by phase.
	{name: "main-chat-agents", w: 1440, h: 900, model: chatAgentsModel,
		want: func(tx locales.Messages) []string {
			return []string{"review-changes", "Explore · haiku", tx.ChatAgentRunning(), tx.ChatAgentDone(), tx.ChatWorkflowPhaseProgress(1, 2), "verify:SearchPage.tsx",
				"· " + tx.SessionBackground(3)}
		}},
	// Over, and the work open: the same under the line of the segment that started
	// them, the calls' own lines ending in their states; the card with its totals,
	// the agents past the first folded away.
	{name: "main-chat-agents-over", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatAgentsModel(t, l, now)
			p := m.Chats[m.Shown]
			p.SetAgents(chatAgentsOver(l))
			// Nothing runs behind it any more.
			m.Groups[0].Sessions[0].Background = widget.SessionBackground{}
			p.work = map[ChatKey]bool{{Offset: 200}: true}
			p.segs = map[ChatKey]bool{{Offset: 200}: true}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatAgentFailed(), tx.ChatAgentStopped(), tx.ChatWorkflowPhaseAgents(2), tx.ChatAgentsMore(2), tx.ChatWorkflowCalls(47)}
		}},
}

// chatSubRows is the record of a subagent at work: what it was asked, as the
// conversation's agent wrote it, and what it said and did since.
func chatSubRows(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	return []proto.ChatRow{
		{Offset: 100, At: at(-3 * time.Minute), Kind: proto.ChatKindUser, Text: l.s(
			"梳理搜索页筛选条件的数据流：从 URL 参数到请求，再到列表。只读代码，不要改。列出每一步所在的文件和函数。",
			"Trace how the search page's filters flow: from the URL's parameters to the request, then to the list. Read only, change nothing. List the file and the function of each step.")},
		{Offset: 200, Kind: proto.ChatKindText, Text: l.s("先找筛选条件是在哪里读出来的。", "First, where the filters are read.")},
		{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "s1", Tool: "Grep", Summary: "useSearchParams", Text: "useSearchParams"},
		{Offset: 310, Kind: proto.ChatKindToolResult, ToolID: "s1", Text: "src/search/useFilters.ts\nsrc/search/SearchPage.tsx"},
		{Offset: 400, Kind: proto.ChatKindToolUse, ToolID: "s2", Tool: "Read", Summary: "/home/u/atlas/web/src/search/useFilters.ts", Text: "/home/u/atlas/web/src/search/useFilters.ts"},
		{Offset: 410, Kind: proto.ChatKindToolResult, ToolID: "s2", Text: "export function useFilters() {"},
		{Offset: 500, Kind: proto.ChatKindText, Text: l.s(
			"`useFilters` 把 URL 参数解析成 `Filters`，`SearchPage` 拿它去请求。URL 的读写散在几处，派一个子代理去找全。",
			"`useFilters` parses the URL's parameters into `Filters`, and `SearchPage` requests with it. The URL is read and written in several places; a subagent goes to find them all.")},
		{Offset: 600, At: at(-50 * time.Second), Kind: proto.ChatKindToolUse, ToolID: "t90", Tool: "Agent",
			Title: l.s("找 URL 参数的读写处", "Find where the URL's parameters are read and written"), Summary: l.s("找 URL 参数的读写处", "Find where the URL's parameters are read and written")},
	}
}

// chatSubModel is the main window on a Chat whose subagents tab shows the record of
// a subagent the user opened from its row, the subagent at work.
func chatSubModel(t testing.TB, l lang, now time.Time) *Model {
	m := withAgentsTab(chatAgentsModel(t, l, now))
	p := m.Chats[m.Shown]
	p.SetBoard(boardAgents(l, now), nil)
	sub := &ChatPane{Agent: p.Agent, On: true, Phase: ChatLive, Dir: p.Dir, Home: p.Home, InTab: agentsTabID}
	sub.Reset(chatSubRows(l, now))
	p.Sub = &ChatSub{Pane: sub, ID: "a2"}
	return m
}

var chatSubScreens = []screen{
	// ADR-0067: a subagent's own record in the subagents tab beside the
	// conversation, the way back to the list and whose it is over it, and no box:
	// it is only read.
	{name: "main-chat-subagent", w: 1440, h: 900, model: chatSubModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.AgentsBack(), "general-purpose", tx.ChatAgentRunning(), tx.ChatDidAgent(1), tx.ChatSend()}
		}},
}
