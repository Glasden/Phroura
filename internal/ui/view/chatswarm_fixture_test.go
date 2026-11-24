package view

import (
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// The swarm of ADR-0110, as S38 ran it: the conversation coordinates two workers that
// each document a file and a monitor, on a board of their own; a subagent of its own
// waits for the user's approval meanwhile.

const (
	swarmFixtureID    = "72cc4f01-c09a-4000-a02a-3f6e97ecec25"
	swarmFixtureAdd   = "d767f10e-a7d0-4de3-88f5-0a691ba39082"
	swarmFixtureMul   = "5b0e9a77-1c2d-4e3f-8a9b-0c1d2e3f4a5b"
	swarmFixtureWatch = "9e8d7c6b-5a49-4382-9716-a5b4c3d2e1f0"
	swarmFixtureSub   = "c0ffee00-0000-4000-8000-000000000001"
)

// swarmRows is the conversation: the user's /swarm, a reviewer started, the three
// members added, and the coordinator's word.
func swarmRows(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	review := l.s("复核两份说明是否和代码一致", "Check both docs against the code")
	return []proto.ChatRow{
		{Offset: 100, At: at(-6 * time.Minute), Kind: proto.ChatKindUser, Text: l.s(
			"/swarm 给 src/add.py 和 src/mul.py 各写一份一句话的说明，放到 docs/ 下，写完核对一遍。",
			"/swarm Write a one-sentence doc for each of src/add.py and src/mul.py under docs/, then check them.")},
		{Offset: 200, Kind: proto.ChatKindThinking, Text: l.s("两个文件互不相干，各派一个 worker；另起一个复核。", "The two files are independent: a worker each, and a reviewer."), DurationMs: chatFloat(2000)},
		{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "s3", Tool: "invoke_subagent", Title: review, Summary: review, Text: review},
		{Offset: 310, Kind: proto.ChatKindToolResult, ToolID: "s3", Text: "Subagent started."},
		{Offset: 400, Kind: proto.ChatKindToolUse, ToolID: "s5", Tool: "swarm", Title: "add adddoc", Text: "add adddoc"},
		{Offset: 410, Kind: proto.ChatKindToolResult, ToolID: "s5", Text: "Member adddoc added."},
		{Offset: 420, Kind: proto.ChatKindToolUse, ToolID: "s6", Tool: "swarm", Title: "add muldoc", Text: "add muldoc"},
		{Offset: 430, Kind: proto.ChatKindToolResult, ToolID: "s6", Text: "Member muldoc added."},
		{Offset: 440, Kind: proto.ChatKindToolUse, ToolID: "s7", Tool: "swarm", Title: "add monitor", Text: "add monitor"},
		{Offset: 450, Kind: proto.ChatKindToolResult, ToolID: "s7", Text: "Member monitor added."},
		{Offset: 600, Kind: proto.ChatKindText, Text: l.s(
			"swarm 开起来了：adddoc 和 muldoc 各写一份说明，monitor 盯着有没有卡住。两份都发了 [done] 之后，reviewer 会对着代码核对。",
			"The swarm is up: adddoc and muldoc write a doc each, and monitor watches for stalls. Once both post [done], the reviewer checks them against the code.")},
		{Offset: 700, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(14000)},
	}
}

// swarmAgents is what the files say a few minutes on: adddoc done and standing by,
// muldoc at work, the monitor standing by, the reviewer at work.
func swarmAgents(l lang, now time.Time) *proto.ChatAgents {
	at := func(d time.Duration) string { return proto.ChatAgentTime(now.Add(d)) }
	return &proto.ChatAgents{
		Subagents: []proto.ChatSubagent{{ID: swarmFixtureSub, ToolID: "s3", Type: "self", Label: "reviewer", Model: "gemini-4-carbon",
			State: proto.ChatAgentRunning, StartedAt: boardTimeAgo(now, -5*time.Minute-20*time.Second)}},
		Swarms: []proto.ChatSwarm{{ID: swarmFixtureID, ToolID: "s5", Title: l.s("给 add.py 和 mul.py 写说明", "Document add.py and mul.py"),
			Goal:  l.s("docs/ 下各一份一句话的说明，写完逐份核对", "One sentence each under docs/, checked one by one"),
			State: proto.ChatAgentRunning, Posts: 5, StartedAt: at(-5 * time.Minute),
			Last: &proto.SwarmPost{Seq: 5, Agent: "adddoc", Time: at(-40 * time.Second),
				Text: l.s("@coordinator [done] 写好了 docs/add.md：add(a, b) 返回 a + b。", "@coordinator [done] Wrote docs/add.md: add(a, b) returns a + b.")},
			Members: []proto.ChatSwarmMember{
				{Name: "adddoc", ID: swarmFixtureAdd, Role: "worker", Model: "gemini-4-carbon-medium", State: proto.ChatAgentIdle},
				{Name: "muldoc", ID: swarmFixtureMul, Role: "worker", Model: "gemini-4-carbon-medium", State: proto.ChatAgentRunning},
				{Name: "monitor", ID: swarmFixtureWatch, Role: "monitor", Model: "gemini-4-carbon-low", State: proto.ChatAgentIdle},
			}}},
	}
}

// swarmBlocked is the reviewer waiting for the user to approve a command.
func swarmBlocked() []proto.PaneBlocked {
	return []proto.PaneBlocked{{Type: "self", Role: "reviewer", Tool: "Bash", Detail: "python -m pytest tests/test_docs.py"}}
}

// swarmPosts are the board's posts as S38's ran, the coordinator's briefs first.
func swarmPosts(l lang, now time.Time) []proto.SwarmPost {
	at := func(d time.Duration) string { return proto.ChatAgentTime(now.Add(d)) }
	return []proto.SwarmPost{
		{Seq: 1, Agent: "coordinator", Kind: "brief", Time: at(-4*time.Minute - 50*time.Second), Text: l.s(
			"@adddoc 你负责 docs/add.md。读 src/add.py，在 docs/add.md 里写一句话说明它做什么。不要动别的文件。写完在留言板上发一条以 `@coordinator [done]` 开头的简短总结。",
			"@adddoc You own docs/add.md. Read src/add.py and write docs/add.md with a one-sentence description of it. Do not touch any other files. When finished, post to the board starting with `@coordinator [done]` and a brief summary.")},
		{Seq: 2, Agent: "coordinator", Kind: "brief", Time: at(-4*time.Minute - 49*time.Second), Text: l.s(
			"@muldoc 你负责 docs/mul.md。读 src/mul.py，在 docs/mul.md 里写一句话说明它做什么。不要动别的文件。",
			"@muldoc You own docs/mul.md. Read src/mul.py and write docs/mul.md with a one-sentence description of it. Do not touch any other files.")},
		{Seq: 3, Agent: "coordinator", Kind: "brief", Time: at(-4*time.Minute - 48*time.Second), Text: l.s(
			"@monitor 你是这个 swarm 的卡顿监控。加载 **swarm_monitor** 技能照着做，只在需要打破僵局时发帖。",
			"@monitor You are this swarm's stall monitor. Load the **swarm_monitor** skill and follow it. Post only to break a stall.")},
		{Seq: 4, Agent: "muldoc", Time: at(-2 * time.Minute), Text: l.s(
			"读完了 src/mul.py，正在写 docs/mul.md。",
			"Read src/mul.py, writing docs/mul.md now.")},
		{Seq: 5, Agent: "adddoc", Time: at(-40 * time.Second), Text: l.s(
			"@coordinator [done] 写好了 docs/add.md：`add(a, b)` 返回 `a + b`。",
			"@coordinator [done] Wrote docs/add.md: `add(a, b)` returns `a + b`.")},
	}
}

// swarmChatModel is the main window on the Chat of an agy conversation that
// coordinates the swarm, its turn ended, the reviewer waiting for approval: the
// swarm's card under the turn's line, the bar above the box.
func swarmChatModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	m.Groups = groups(l, widget.SessionWaiting)
	row := &m.Groups[0].Sessions[0]
	row.Icon = AgentInfoOf(proto.AgentAgy).Icon
	row.Status = locales.In(string(l)).SessionSubagentWaiting()
	p := m.Chats[m.Shown]
	p.Agent = proto.AgentAgy
	p.AgentModel = ChatModelState{ID: "gemini-4-carbon", Effort: "high"}
	p.Compaction, p.Context = ChatCompaction{}, ChatContext{Used: 61000, UsedKnown: true}
	p.Send, p.Images, p.BarStats = ChatSendReady, nil, nil
	p.Reset(swarmRows(l, now))
	p.BarTurn = chatBarTurnOf(p.Rows())
	p.SetAgents(swarmAgents(l, now))
	p.SetBlocked(swarmBlocked())
	return m
}

// swarmTabModel is the same with the session's subagents tab open: the swarm
// unfolded as it runs, its members, the board's row, the reviewer's in the kiln red.
func swarmTabModel(t testing.TB, l lang, now time.Time) *Model {
	m := swarmChatModel(t, l, now)
	m.Chats[m.Shown].SetBoard(swarmAgents(l, now), nil)
	return withAgentsTab(m)
}

// swarmBoardModel is the tab on the swarm's board, nothing waiting for approval.
func swarmBoardModel(t testing.TB, l lang, now time.Time) *Model {
	m := swarmTabModel(t, l, now)
	p := m.Chats[m.Shown]
	p.SetBlocked(nil)
	m.Groups = groups(l, widget.SessionIdle)
	m.Groups[0].Sessions[0].Icon = AgentInfoOf(proto.AgentAgy).Icon
	p.SwarmBoard = &SwarmBoard{Live: true}
	p.SwarmBoard.Reset(swarmPosts(l, now), 0)
	return m
}

var swarmScreens = []screen{
	// ADR-0110 §5, §7: the swarm's card with its members, the one standing by in
	// words alone, the board's latest post; the bar above the box in the kiln red.
	{name: "main-chat-swarm", w: 1440, h: 900, model: swarmChatModel,
		want: func(tx locales.Messages) []string {
			return []string{"adddoc", "muldoc", "monitor", tx.ChatAgentIdle(), tx.ChatSwarmPosts(5), tx.ChatSwarmBoardOpen(),
				tx.ChatApprovalTitle("self · reviewer", "Bash"), tx.ChatApprovalOpen()}
		}},
	// The tab: the swarm in the running group, its members and board, the reviewer
	// waiting for approval, the chip saying that one needs the user.
	{name: "main-agents-swarm", w: 1440, h: 900, model: swarmTabModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.AgentsChipNeeds(1), tx.AgentsRunning(2), tx.AgentsBoard(), tx.AgentsApproval("Bash"), "monitor"}
		}},
	// §6: the board in the tab, the coordinator marked, the posts as Markdown.
	{name: "main-swarm-board", w: 1440, h: 900, model: swarmBoardModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.AgentsBack(), tx.AgentsBoard(), tx.SwarmCoordinator(), "muldoc", tx.ChatSwarmPosts(5)}
		}},
}
