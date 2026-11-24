package view

import (
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// chatDelegationTask is the background task of the command that started both
// rounds of chatDelegationRows and waits for them.
const chatDelegationTask = "bq7x2m1kd"

// chatDelegationRows is a turn that handed two tasks to Codex with one command in
// the background, and ended while they ran (ADR-0045).
func chatDelegationRows(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	cmd := "phroura delegate /tmp/claude-1000/scratchpad/search-tags.md /tmp/claude-1000/scratchpad/seed-tags.md"
	return []proto.ChatRow{
		{Offset: 100, At: at(-14 * time.Minute), Kind: proto.ChatKindUser, Text: l.s(
			"服务端的标签过滤交给 Codex，种子数据也让它补上；界面我们自己来。",
			"Hand the server's tag filter to Codex, and have it fill in the seed data too; we'll do the interface ourselves.")},
		{Offset: 200, Kind: proto.ChatKindThinking, Text: l.s("两份简报，文件不重叠，一起派出去。", "Two briefs with no files in common: both go at once."), DurationMs: chatFloat(2000)},
		{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "t41", Tool: "Bash", Summary: l.s("把标签过滤和种子数据委派给 Codex", "Delegate the tag filter and the seed data to Codex"), Text: cmd},
		{Offset: 310, Kind: proto.ChatKindToolResult, ToolID: "t41", Ref: chatDelegationTask,
			Text: "Command running in background with ID: " + chatDelegationTask + ". Output is being written to: /tmp/claude-1000/tasks/" + chatDelegationTask + ".output"},
		{Offset: 400, Kind: proto.ChatKindText, Text: l.s(
			"两份都派出去了：`search-tags` 改接口，`seed-tags` 补种子数据。它们回来之前，我先把筛选栏的组件拆出来。",
			"Both are out: `search-tags` changes the endpoint, `seed-tags` fills in the seed data. Until they're back, I'll split the filter bar out into its own component.")},
		{Offset: 500, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(9000)},
	}
}

// chatDelegationReported is what follows once the command took both results back:
// its notice, and the agent's word on them.
func chatDelegationReported(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	return []proto.ChatRow{
		{Offset: 600, At: at(-40 * time.Second), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTask, ToolID: "t41", Ref: chatDelegationTask,
			Text: `Background command "Delegate the tag filter and the seed data to Codex" completed (exit code 0)`, Task: &proto.ChatTask{Status: "completed"}},
		{Offset: 700, Kind: proto.ChatKindText, Text: l.s(
			"`seed-tags` 验收通过。`search-tags` 自称完成，但 `go vet` 没过，还改了范围外的 `docs/api.md`。我让它修 vet，文档那处我自己看。",
			"`seed-tags` passed its checks. `search-tags` says it's done, but `go vet` failed, and it changed `docs/api.md`, outside its scope. I'll have it fix vet and look at the docs myself.")},
		{Offset: 800, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(12000)},
	}
}

func chatDelegationBrief(l lang) string {
	return l.s(`# search-tags

给 /search 接口加上按标签过滤：tags 参数可以出现多次，结果要同时带有全部标签。

- 解析放在 internal/search/query.go，沿用现有的 Filters。
- 标签不区分大小写，空值忽略。
- 补上表驱动测试，覆盖多标签、空标签和非法字符。
`, `# search-tags

Add a tag filter to the /search endpoint: the tags parameter may repeat, and results must carry every tag given.

- Parse it in internal/search/query.go, with the existing Filters.
- Tags are case-insensitive; empty ones are ignored.
- Add table-driven tests for several tags, empty tags and invalid characters.
`)
}

// chatDelegationsRunning is what the round directories say while both work: one at
// it, the other stopped on a dialog only the user can answer.
func chatDelegationsRunning(l lang, now time.Time) *proto.ChatDelegations {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	brief := chatDelegationBrief(l)
	return &proto.ChatDelegations{Rounds: []proto.ChatDelegation{
		{ID: "sp_3f9a1c0d2b4e6f70", Name: "search-tags", Round: 1, Task: chatDelegationTask, Verdict: proto.VerdictWorking,
			Kind: proto.AgentCodex, Preset: "impl", Model: "gpt-6.1-sol", Effort: "high", Mode: proto.SpawnModeTUI, Session: "ph-atlas-3", CWD: "/home/u/atlas/api",
			Writes: []string{"internal/search/**", "internal/api/search.go"}, Checks: []string{"go test ./internal/search", "go vet ./internal/..."},
			Brief: brief, BriefBytes: len(brief), StartedAt: at(-13*time.Minute - 12*time.Second)},
		{ID: "sp_8c21e7b04d9f3a65", Name: "seed-tags", Round: 1, Task: chatDelegationTask, Verdict: proto.VerdictNeedsUser,
			Kind: proto.AgentCodex, Preset: "impl", Model: "gpt-6.1-sol", Effort: "high", Mode: proto.SpawnModeTUI, Session: "ph-atlas-4", CWD: "/home/u/atlas/api",
			Writes: []string{"db/seed/**"}, Checks: []string{"make seed-check"},
			Brief:     l.s("# seed-tags\n\n给 db/seed/items.json 的每一项补上 tags，取自它的 category。\n", "# seed-tags\n\nGive every item of db/seed/items.json its tags, from its category.\n"),
			StartedAt: at(-13*time.Minute - 10*time.Second)},
	}}
}

// chatDelegationsSettled is the same once the command took both back: one whose
// child says it's done while a check failed and a file outside its scope changed,
// one that passed.
func chatDelegationsSettled(l lang, now time.Time) *proto.ChatDelegations {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	d := chatDelegationsRunning(l, now)
	n := func(i int) *int { return &i }
	tags := &d.Rounds[0]
	tags.Verdict, tags.Reported, tags.Seconds, tags.SettledAt = proto.VerdictUnmet, chatDelegationTask, 742, at(-50*time.Second)
	tags.Claim = &proto.ChatDelegationClaim{Status: "done", Summary: l.s(
		"/search 支持多个 tags 参数，解析在 query.go，测试覆盖多标签、空标签和非法字符。顺手在 API 文档里补了参数说明。",
		"/search takes repeated tags; parsing is in query.go, with tests for several tags, empty tags and invalid characters. Documented the parameter in the API docs as well.")}
	tags.CheckResults = []proto.CheckResult{
		{Cmd: "go test ./internal/search", Seconds: 4.2},
		{Cmd: "go vet ./internal/...", Exit: 1, Seconds: 2.6, Tail: "# atlas/internal/search\ninternal/search/query.go:48:2: fmt.Sprintf format %d has arg tag of wrong type string"},
	}
	tags.Changes = &proto.ChatDelegationChanges{Files: []proto.DelegationChange{
		{Path: "internal/search/query.go", Status: "M", Added: n(64), Deleted: n(8)},
		{Path: "internal/search/query_test.go", Status: "A", Added: n(112), Deleted: n(0)},
		{Path: "internal/api/search.go", Status: "M", Added: n(9), Deleted: n(3)},
		{Path: "docs/api.md", Status: "M", Added: n(6), Deleted: n(0)},
	}, Outside: []string{"docs/api.md"}}
	tags.ReplyPath = "/home/u/.phroura/spawn/sp_3f9a1c0d2b4e6f70/replies/1.md"
	seed := &d.Rounds[1]
	seed.Verdict, seed.Reported, seed.Seconds, seed.SettledAt = proto.VerdictDone, chatDelegationTask, 655, at(-2*time.Minute)
	seed.Claim = &proto.ChatDelegationClaim{Status: "done", Summary: l.s("48 项都补上了 tags，seed-check 通过。", "All 48 items have their tags; seed-check passes.")}
	seed.CheckResults = []proto.CheckResult{{Cmd: "make seed-check", Seconds: 1.8}}
	seed.Changes = &proto.ChatDelegationChanges{Files: []proto.DelegationChange{{Path: "db/seed/items.json", Status: "M", Added: n(96), Deleted: n(48)}}}
	return d
}

// chatDelegationGroups are the sessions of chatModel's with the two children's, as
// the left column shows them while they work.
func chatDelegationGroups(l lang) []Group {
	gs := groups(l, widget.SessionIdle)
	gs[0].Sessions = append(gs[0].Sessions,
		widget.Session{Name: "ph-atlas-3", Spawn: "sp_3f9a1c0d2b4e6f70", Icon: icons.OpenAI, State: widget.SessionRunning, Round: 1, Verdict: widget.SessionVerdictWorking,
			Title: "search-tags", Status: l.s("运行中 · go test ./internal/search", "Running · go test ./internal/search")},
		widget.Session{Name: "ph-atlas-4", Spawn: "sp_8c21e7b04d9f3a65", Icon: icons.OpenAI, State: widget.SessionWaiting, Round: 1, Verdict: widget.SessionVerdictNeedsUser,
			Title: "seed-tags", Status: l.s("要允许它运行 make seed-check 吗？", "Allow it to run make seed-check?")})
	return gs
}

// chatDelegationsModel is the main window on a Chat whose last turn delegated two
// tasks that still run behind it.
func chatDelegationsModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	m.Groups = chatDelegationGroups(l)
	p := m.Chats[m.Shown]
	p.Send, p.Images = ChatSendReady, nil
	p.Reset(chatDelegationRows(l, now))
	p.BarTurn = chatBarTurnOf(p.Rows())
	p.SetDelegations(chatDelegationsRunning(l, now))
	return m
}

// chatDelegationsDoneModel is the same once the command reported both: the cards of
// what came back where its notice is, the failed check open on its output.
func chatDelegationsDoneModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	m.Groups = groups(l, widget.SessionIdle)
	m.Groups[0].Sessions = append(m.Groups[0].Sessions,
		widget.Session{Name: "ph-atlas-3", Spawn: "sp_3f9a1c0d2b4e6f70", Icon: icons.OpenAI, State: widget.SessionIdle, Round: 1, Verdict: widget.SessionVerdictUnmet, Title: "search-tags"})
	p := m.Chats[m.Shown]
	p.Send, p.Images = ChatSendReady, nil
	p.Reset(append(chatDelegationRows(l, now), chatDelegationReported(l, now)...))
	p.BarTurn = chatBarTurnOf(p.Rows())
	p.SetDelegations(chatDelegationsSettled(l, now))
	p.delsOpen = map[string]bool{"tail:sp_3f9a1c0d2b4e6f70:1": true}
	return m
}

// chatAgentResultFile is where the fixture's workflow left its summary.
const chatAgentResultFile = "/home/dev/.claude/projects/-home-dev-atlas-web/8f3c2a/workflows/wf_912a8f4d-604.json"

// chatAgentResultRows are chatAgentsRows with the notices that came as two of what
// they started ended: a subagent's, with what it reported in Markdown, and the
// workflow's, with what its script returned, cut short as Claude Code cuts it.
func chatAgentResultRows(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	flow := l.s(
		`{"confirmed":[{"file":"src/header/QuickSearch.tsx","line":42,"title":"快速搜索回车跳转时丢掉了筛选条件","severity":"high","verdict":{"real":true,"votes":3}},{"file":"src/search/url.ts","line":17,"title":"空标签会写进 URL","severity":"low","verdict":{"real":true,"votes":2}}],"refuted":[{"file":"src/search/EmptyState.tsx","title":"空状态缺少 aria-live"}],"summary":"2 个问题核实成立，1 个被否决；useFilters.ts 的核查出错，没有结论。"}`,
		`{"confirmed":[{"file":"src/header/QuickSearch.tsx","line":42,"title":"Quick search drops the filters as it navigates on Enter","severity":"high","verdict":{"real":true,"votes":3}},{"file":"src/search/url.ts","line":17,"title":"An empty tag is written into the URL","severity":"low","verdict":{"real":true,"votes":2}}],"refuted":[{"file":"src/search/EmptyState.tsx","title":"The empty state lacks aria-live"}],"summary":"2 findings hold, 1 was refuted; the check of useFilters.ts failed with no verdict."}`)
	return append(chatAgentsRows(l, now),
		proto.ChatRow{Offset: 800, At: at(-2 * time.Minute), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTask, ToolID: "t31", Ref: "a1",
			Text: `Agent "Find the callers of the search page" completed`,
			Task: &proto.ChatTask{Status: "completed", Tokens: 18400, ToolUses: 12, DurationMs: 41000, Result: l.s(
				"搜索页有两个入口：\n\n1. `src/app/routes.tsx` 的 `/search` 路由直接渲染 `SearchPage`。\n2. `src/header/QuickSearch.tsx` 在回车时跳到 `/search?q=…`，**不带筛选条件**。\n\n另外 `src/search/SearchPage.test.tsx` 挂载了它。没有别的调用方。",
				"The search page has two ways in:\n\n1. The `/search` route in `src/app/routes.tsx` renders `SearchPage` directly.\n2. `src/header/QuickSearch.tsx` navigates to `/search?q=…` on Enter, **without filters**.\n\n`src/search/SearchPage.test.tsx` mounts it too. No other callers.")}},
		proto.ChatRow{Offset: 900, Kind: proto.ChatKindText, Text: l.s("调用方清楚了：快速搜索不带筛选条件，这一点要在合并前确认。", "The callers are clear: quick search drops the filters, which needs confirming before the merge.")},
		proto.ChatRow{Offset: 1000, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(6000)},
		proto.ChatRow{Offset: 1100, At: at(-30 * time.Second), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTask, ToolID: "t33", Ref: "wf_912a8f4d-604",
			Text: `Dynamic workflow "review-changes" completed`, Task: &proto.ChatTask{Status: "completed", Tokens: 184300, ToolUses: 47, DurationMs: 154000, Result: flow}},
		proto.ChatRow{Offset: 1200, Kind: proto.ChatKindText, Text: l.s("两个问题成立，先修快速搜索丢筛选条件的那个；useFilters.ts 我自己再看一遍。", "Two findings hold; I'll fix quick search dropping the filters first, and look at useFilters.ts myself.")},
		proto.ChatRow{Offset: 1300, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(4000)},
	)
}

// chatAgentResultsModel is the main window on that Chat, the workflow over with one
// agent failed, its summary file there to open.
func chatAgentResultsModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatAgentsModel(t, l, now)
	p := m.Chats[m.Shown]
	p.Reset(chatAgentResultRows(l, now))
	p.BarTurn = chatBarTurnOf(p.Rows())
	over := chatAgentsOver(l)
	over.Workflows[0].File = chatAgentResultFile
	p.SetAgents(over)
	m.Groups[0].Sessions[0].Background = widget.SessionBackground{}
	return m
}

var chatDelegationScreens = []screen{
	// ADR-0045: under the folded turn that delegated, a card of each round: whom,
	// how it stands, the start of its brief, what it may write and what checks it.
	// One works; the other waits on the user, the one thing in kiln red.
	{name: "main-chat-delegations", w: 1440, h: 900, model: chatDelegationsModel,
		want: func(tx locales.Messages) []string {
			return []string{"search-tags", "seed-tags", "codex/impl · gpt-6.1-sol high · ph-atlas-3", tx.SessionWordNeedsYou(), tx.ChatDelegationWrites(),
				tx.ChatDelegationChecks(), "go vet ./internal/...", "internal/search/**", tx.ChatDelegationOpenSession()}
		}},
	// Once the command took them back: where its notice is, a card of what came
	// back of each, what the child says apart from what Phroura measured.
	{name: "main-chat-delegations-done", w: 1440, h: 1360, model: chatDelegationsDoneModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatDelegationClaimTitle(), tx.ChatDelegationFactsTitle(), "STATUS: done", tx.SessionVerdictUnmet(), tx.SessionVerdictDone(),
				tx.ChatDelegationOutside(1), "go vet ./internal/...", tx.ChatDelegationReport()}
		}},
	// ADR-0046: where a subagent's notice is, a card of what it reported, in
	// Markdown; where the workflow's is, its phases and what its script returned as
	// an outline, folded, with its summary file to open.
	{name: "main-chat-agent-results", w: 1440, h: 900, model: chatAgentResultsModel,
		want: func(tx locales.Messages) []string {
			return []string{"Explore · haiku · ", tx.ChatWorkflowCalls(12), tx.ChatResultFailedAgents(1), "Review 2", "Verify 6", "confirmed:",
				tx.ChatResultMore(), tx.ChatResultFull()}
		}},
}
