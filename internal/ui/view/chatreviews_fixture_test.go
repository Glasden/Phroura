package view

import (
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// chatReviewTask is the background task of the command that delegated the two
// blocks of chatReviewDels with a review (ADR-0129), and waits for all three.
const chatReviewTask = "bq9r4v2ne"

// chatReviewRows is a turn that delegated two blocks with a review behind them, and
// ended while they ran.
func chatReviewRows(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	cmd := "phroura delegate /tmp/claude-1000/scratchpad/search-tags.md /tmp/claude-1000/scratchpad/seed-tags.md --review /tmp/claude-1000/scratchpad/tags-review.md"
	return []proto.ChatRow{
		{Offset: 100, At: at(-24 * time.Minute), Kind: proto.ChatKindUser, Text: l.s(
			"标签过滤和种子数据交给 Codex，做完让另一个复核一遍。",
			"Hand the tag filter and the seed data to Codex, and have another one review them once they're done.")},
		{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "t51", Tool: "Bash", Summary: l.s("委派两块并登记复核", "Delegate two blocks with a review"), Text: cmd},
		{Offset: 310, Kind: proto.ChatKindToolResult, ToolID: "t51", Ref: chatReviewTask,
			Text: "Command running in background with ID: " + chatReviewTask + ". Output is being written to: /tmp/claude-1000/tasks/" + chatReviewTask + ".output"},
		{Offset: 400, Kind: proto.ChatKindText, Text: l.s(
			"两块派出去了，`tags-review` 等它们都结束后再审。",
			"Both blocks are out; `tags-review` reviews them once both have ended.")},
		{Offset: 500, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(7000)},
	}
}

// chatReviewReported is what follows once the command took the review back: its
// notice, and the coordinator's word on it.
func chatReviewReported(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	return []proto.ChatRow{
		{Offset: 600, At: at(-30 * time.Second), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTask, ToolID: "t51", Ref: chatReviewTask,
			Text: `Background command "Delegate two blocks with a review" completed (exit code 0)`, Task: &proto.ChatTask{Status: "completed"}},
		{Offset: 700, Kind: proto.ChatKindText, Text: l.s(
			"`seed-tags` 复核通过。`search-tags` 有两条要修，我把发现原样转给它。",
			"`seed-tags` passed review. `search-tags` has two findings to fix; I'm sending them on as they are.")},
		{Offset: 800, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(5000)},
	}
}

// chatReviewBlocks are the two blocks once both ended, their checks passed, held for
// review.
func chatReviewBlocks(l lang, now time.Time) *proto.ChatDelegations {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	n := func(i int) *int { return &i }
	brief := chatDelegationBrief(l)
	return &proto.ChatDelegations{Rounds: []proto.ChatDelegation{
		{ID: "sp_5d1e0a7c3b9f2468", Name: "search-tags", Round: 1, Task: chatReviewTask, Verdict: proto.VerdictDone, ReviewedBy: "tags-review",
			Kind: proto.AgentCodex, Preset: "impl", Model: "gpt-6.1-sol", Effort: "high", Mode: proto.SpawnModeTUI, Session: "ph-atlas-3", CWD: "/home/u/atlas/.phroura/worktrees/search-tags",
			Writes: []string{"internal/search/**", "internal/api/search.go"}, Checks: []string{"go test ./internal/search", "go vet ./internal/..."},
			Brief: brief, BriefBytes: len(brief), StartedAt: at(-23 * time.Minute), SettledAt: at(-11 * time.Minute), Seconds: 712,
			Claim:        &proto.ChatDelegationClaim{Status: "done", Summary: l.s("/search 支持多个 tags 参数，测试覆盖多标签、空标签和非法字符。", "/search takes repeated tags, with tests for several tags, empty tags and invalid characters.")},
			CheckResults: []proto.CheckResult{{Cmd: "go test ./internal/search", Seconds: 4.2}, {Cmd: "go vet ./internal/...", Seconds: 2.6}},
			Changes: &proto.ChatDelegationChanges{Files: []proto.DelegationChange{
				{Path: "internal/search/query.go", Status: "M", Added: n(64), Deleted: n(8)},
				{Path: "internal/search/query_test.go", Status: "A", Added: n(112), Deleted: n(0)},
				{Path: "internal/api/search.go", Status: "M", Added: n(9), Deleted: n(3)},
			}}},
		{ID: "sp_9a2f6b1d0c8e4357", Name: "seed-tags", Round: 1, Task: chatReviewTask, Verdict: proto.VerdictDone, ReviewedBy: "tags-review",
			Kind: proto.AgentCodex, Preset: "impl", Model: "gpt-6.1-sol", Effort: "high", Mode: proto.SpawnModeTUI, Session: "ph-atlas-4", CWD: "/home/u/atlas/.phroura/worktrees/seed-tags",
			Writes: []string{"db/seed/**"}, Checks: []string{"make seed-check"},
			Brief:     l.s("# seed-tags\n\n给 db/seed/items.json 的每一项补上 tags，取自它的 category。\n", "# seed-tags\n\nGive every item of db/seed/items.json its tags, from its category.\n"),
			StartedAt: at(-23 * time.Minute), SettledAt: at(-14 * time.Minute), Seconds: 540,
			Claim:        &proto.ChatDelegationClaim{Status: "done", Summary: l.s("48 项都补上了 tags。", "All 48 items have their tags.")},
			CheckResults: []proto.CheckResult{{Cmd: "make seed-check", Seconds: 1.8}},
			Changes:      &proto.ChatDelegationChanges{Files: []proto.DelegationChange{{Path: "db/seed/items.json", Status: "M", Added: n(96), Deleted: n(48)}}}},
	}}
}

// chatReviewInReview is the same with the review at work on both.
func chatReviewInReview(l lang, now time.Time) *proto.ChatDelegations {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	d := chatReviewBlocks(l, now)
	d.Rounds = append(d.Rounds, proto.ChatDelegation{ID: "sp_7e3c9d0a1f5b2864", Name: "tags-review", Round: 1, Task: chatReviewTask, Verdict: proto.VerdictWorking,
		Reviews: []string{"search-tags", "seed-tags"}, Kind: proto.AgentCodex, Preset: "audit", Model: "gpt-6.1-sol", Effort: "xhigh", Mode: proto.SpawnModeTUI,
		Session: "ph-atlas-5", CWD: "/home/u/atlas/.phroura/worktrees/tags-review",
		Checks:    []string{"go test ./internal/search", "go vet ./internal/...", "make seed-check"},
		Brief:     l.s("# tags-review\n\n逐条证明下面的结论成立，或给出反例。\n", "# tags-review\n\nProve each claim below holds, or give a counterexample.\n"),
		StartedAt: at(-10 * time.Minute)})
	return d
}

// chatReviewDels is the same once the review reported: one block passed, the other
// has two findings to fix; the blocks applied together and the gates held.
func chatReviewDels(l lang, now time.Time) *proto.ChatDelegations {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	d := chatReviewInReview(l, now)
	for i := range d.Rounds {
		d.Rounds[i].Reported = chatReviewTask
	}
	rv := &d.Rounds[2]
	rv.Verdict, rv.Seconds, rv.SettledAt = proto.VerdictDone, 562, at(-40*time.Second)
	rv.Claim = &proto.ChatDelegationClaim{Status: "done", Summary: l.s("search-tags 两条要修，seed-tags 通过。", "Two fixes for search-tags; seed-tags passes.")}
	rv.CheckResults = []proto.CheckResult{{Cmd: "go test ./internal/search", Seconds: 4.4}, {Cmd: "go vet ./internal/...", Seconds: 2.7}, {Cmd: "make seed-check", Seconds: 1.9}}
	rv.ReplyPath = "/home/u/.phroura/spawn/sp_7e3c9d0a1f5b2864/replies/1.md"
	rv.Review = &proto.ChatDelegationReview{Verdict: proto.ReviewFix,
		Blocks:      []proto.ChatDelegationReviewBlock{{Name: "search-tags", Verdict: proto.ReviewFix, Findings: 2}, {Name: "seed-tags", Verdict: proto.ReviewPass}},
		Integration: &proto.ChatDelegationReviewIntegration{Applied: []string{"search-tags", "seed-tags"}},
		Gates:       []proto.ChatDelegationReviewGate{{Name: proto.ReviewGateVerdict, OK: true}, {Name: proto.ReviewGateTrees, OK: true}, {Name: proto.ReviewGateIntegration, OK: true}}}
	return d
}

// chatReviewGroups are chatModel's sessions with the blocks' and the reviewer's.
func chatReviewGroups(l lang) []Group {
	gs := groups(l, widget.SessionIdle)
	gs[0].Sessions = append(gs[0].Sessions,
		widget.Session{Name: "ph-atlas-3", Spawn: "sp_5d1e0a7c3b9f2468", Icon: icons.OpenAI, State: widget.SessionIdle, Round: 1, Verdict: widget.SessionVerdictDone, Title: "search-tags"},
		widget.Session{Name: "ph-atlas-4", Spawn: "sp_9a2f6b1d0c8e4357", Icon: icons.OpenAI, State: widget.SessionIdle, Round: 1, Verdict: widget.SessionVerdictDone, Title: "seed-tags"},
		widget.Session{Name: "ph-atlas-5", Spawn: "sp_7e3c9d0a1f5b2864", Icon: icons.OpenAI, State: widget.SessionRunning, Round: 1, Verdict: widget.SessionVerdictWorking, Title: "tags-review"})
	return gs
}

// chatReviewModel is the main window on a Chat whose review came back: the result
// cards of the blocks and the review where the notice is.
func chatReviewModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	m.Groups = chatReviewGroups(l)
	p := m.Chats[m.Shown]
	p.Send, p.Images = ChatSendReady, nil
	p.Reset(append(chatReviewRows(l, now), chatReviewReported(l, now)...))
	p.BarTurn = chatBarTurnOf(p.Rows())
	p.SetDelegations(chatReviewDels(l, now))
	// The coordinator's Chat says so under its box (ADR-0130 §8).
	m.SessionRoles = map[string]string{m.Shown: proto.RoleCoordinator}
	return m
}

// agentsReviewModel is the main window on a Chat whose review runs, its subagents tab
// open: the blocks under the review's row, in review.
func agentsReviewModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	m.Groups = chatReviewGroups(l)
	p := m.Chats[m.Shown]
	p.Send, p.Images = ChatSendReady, nil
	p.Reset(chatReviewRows(l, now))
	p.BarTurn = chatBarTurnOf(p.Rows())
	d := chatReviewInReview(l, now)
	p.SetDelegations(d)
	p.SetBoard(&proto.ChatAgents{}, d)
	return withAgentsTab(m)
}

var chatReviewScreens = []screen{
	// ADR-0129: where the notice is, each block's result says its verdict in the
	// review, and the review's card the verdict on each block, what Phroura measured
	// of it, and how the blocks applied together.
	{name: "main-chat-review", w: 1440, h: 1500, model: chatReviewModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatReviewTitle(), tx.ChatReviewFix(), tx.ChatReviewPassed(), tx.ChatReviewFindings(2), tx.ChatReviewApplied(2), tx.ChatReviewChecks(2, 2)}
		}},
	// The subagents tab while the review runs: the blocks under its row, in review.
	{name: "main-agents-review", w: 1440, h: 900, model: agentsReviewModel,
		want: func(tx locales.Messages) []string {
			return []string{"tags-review", "search-tags", "seed-tags", tx.ChatReviewRunning()}
		}},
}
