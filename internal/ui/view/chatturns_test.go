package view

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// chatPaneOf is a pane holding rows, laid out.
func chatPaneOf(rows ...proto.ChatRow) *ChatPane {
	p := &ChatPane{}
	p.Reset(rows)
	p.laidOut()
	return p
}

// chatEntryOffsets writes a pane's rows as the list shows them: an item's offset,
// "work" and the offset of the work's first item, or "started" and the offset of what
// started a turn with nothing else yet.
func chatEntryOffsets(p *ChatPane) []string {
	var out []string
	for i := range p.entries {
		k := p.entryKey(i)
		s := offsetText(k.Offset)
		switch {
		case k.Work:
			s = "work " + s
		case k.Started:
			s = "started " + s
		}
		out = append(out, s)
	}
	return out
}

func offsetText[T int | int64](n T) string { return strconv.FormatInt(int64(n), 10) }

// TestChatTurns: the fixture's two turns, as ADR-0026 lays them out: the message, the
// work and the reply of the ended one, the turnEnd shown nowhere, and the message and
// work of the one that runs.
func TestChatTurns(t *testing.T) {
	p := chatPaneOf(chatFixtureRows("en", time.Now())...)
	if got, want := strings.Join(chatEntryOffsets(p), ","), "100,work 200,900,1000,work 1050"; got != want {
		t.Fatalf("rows %s, want %s", got, want)
	}
	if len(p.turns) != 2 {
		t.Fatalf("%d turns", len(p.turns))
	}
	done, running := p.turns[0], p.turns[1]
	if done.state != chatTurnDone || !done.tookKnown || done.took != 94*time.Second {
		t.Errorf("first turn %+v", done)
	}
	if running.state != chatTurnRunning || running.tookKnown {
		t.Errorf("second turn %+v", running)
	}
	var parts []string
	for _, part := range p.workParts(&p.turns[0]) {
		s := offsetText(p.items[part.from].Offset)
		if part.segment {
			s = "seg " + s + "-" + offsetText(p.items[part.to-1].Offset)
		}
		parts = append(parts, s)
	}
	if got, want := strings.Join(parts, ","), "seg 200-400,500,seg 600-800"; got != want {
		t.Errorf("parts %s, want %s", got, want)
	}
}

// TestChatTurnStates: how the record says a turn went, and how long it took.
func TestChatTurnStates(t *testing.T) {
	user := func(o int64, at string) proto.ChatRow {
		return proto.ChatRow{Offset: o, At: at, Kind: proto.ChatKindUser, Text: "do it"}
	}
	call := func(o int64, at string) proto.ChatRow {
		return proto.ChatRow{Offset: o, At: at, Kind: proto.ChatKindToolUse, ToolID: "t" + offsetText(o), Tool: "Bash", Text: "ls"}
	}
	notice := func(o int64, n string) proto.ChatRow {
		return proto.ChatRow{Offset: o, Kind: proto.ChatKindNotice, Notice: n, Text: "x"}
	}
	reply := proto.ChatRow{Offset: 9, Kind: proto.ChatKindText, Text: "done"}
	const t0, t1 = "2026-11-07T10:00:00Z", "2026-11-07T10:00:41.5Z"
	for _, tc := range []struct {
		name  string
		rows  []proto.ChatRow
		state chatTurnState
		took  time.Duration // -1 for unknown
		shown string
	}{
		{"running", []proto.ChatRow{user(1, t0), call(2, t1)}, chatTurnRunning, -1, "1,work 2"},
		{"just started", []proto.ChatRow{user(1, t0)}, chatTurnRunning, -1, "1,started 1"},
		{"ended with nothing, by the next message", []proto.ChatRow{user(1, ""), user(2, "")}, chatTurnDone, -1, "1,2,started 2"},
		{"ended by the next message", []proto.ChatRow{user(1, t0), call(2, t1), user(3, "")}, chatTurnDone, 41500 * time.Millisecond, "1,work 2,3,started 3"},
		{"a reply with nothing before it", []proto.ChatRow{user(1, ""), reply}, chatTurnRunning, -1, "1,9"},
		{"interrupted", []proto.ChatRow{user(1, t0), call(2, t1), notice(3, proto.ChatNoticeInterrupted)}, chatTurnInterrupted, 41500 * time.Millisecond, "1,work 2"},
		{"failed", []proto.ChatRow{user(1, t0), call(2, t1), notice(3, proto.ChatNoticeAPIError)}, chatTurnFailed, 41500 * time.Millisecond, "1,work 2,3"},
		{"failed, then ended", []proto.ChatRow{user(1, ""), call(2, ""), notice(3, proto.ChatNoticeAPIError), {Offset: 4, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(2000)}}, chatTurnFailed, 2 * time.Second, "1,work 2,3"},
		{"an answer with no work", []proto.ChatRow{user(1, ""), reply, {Offset: 10, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd}}, chatTurnDone, -1, "1,9"},
		{"begun before what is loaded", []proto.ChatRow{call(2, ""), reply}, chatTurnRunning, -1, "work 2,9"},
		{"a task's notice starts one", []proto.ChatRow{notice(1, proto.ChatNoticeTask), call(2, "")}, chatTurnRunning, -1, "1,work 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := chatPaneOf(tc.rows...)
			if got := strings.Join(chatEntryOffsets(p), ","); got != tc.shown {
				t.Errorf("rows %s, want %s", got, tc.shown)
			}
			tr := p.turns[0]
			if tr.state != tc.state {
				t.Errorf("state %d, want %d", tr.state, tc.state)
			}
			if tc.took < 0 && tr.tookKnown || tc.took >= 0 && (!tr.tookKnown || tr.took != tc.took) {
				t.Errorf("took %v (%v), want %v", tr.took, tr.tookKnown, tc.took)
			}
		})
	}
}

// TestChatStartedTurnShowsItsLine: a message just sent, nothing of its turn in the
// record yet, has the turn's line under it while the agent is at it, which the work's
// line takes the place of as the work comes; with the agent not at work, nothing.
func TestChatStartedTurnShowsItsLine(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name  string
		state widget.SessionState
		shows bool
	}{
		{"running", widget.SessionRunning, true},
		{"idle", widget.SessionIdle, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, m, _ := chatRunWith(t, func(m *Model) {
				m.Groups = groups("en", tc.state)
				m.Chats[m.Shown].Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindUser, Text: "hello"}})
			})
			if n := chatCount(tt, tx.ChatTurnWorking()); n != chatB2I(tc.shows) {
				t.Fatalf("%d of %q in %q", n, tx.ChatTurnWorking(), tt.Texts())
			}
			if !tc.shows {
				return
			}
			m.Chats[m.Shown].Append([]proto.ChatRow{{Offset: 2, Kind: proto.ChatKindToolUse, ToolID: "t2", Tool: "Bash", Text: "ls"}})
			tt.Frame()
			tt.Frame()
			p := m.Chats[m.Shown]
			if got := strings.Join(chatEntryOffsets(p), ","); got != "1,work 2" || !tt.HasText(tx.ChatTurnWorking()) {
				t.Fatalf("with the work: rows %s, texts %q", got, tt.Texts())
			}
		})
	}
}

func chatB2I(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestChatSegmentLine: a segment's line counts its calls by kind in the order they
// came, files once each, the fourth kind on as a count, and its failures apart.
func TestChatSegmentLine(t *testing.T) {
	tx := locales.In("en")
	n := 0
	call := func(tool, summary string, failed bool) []proto.ChatRow {
		n++
		id := "t" + offsetText(n)
		return []proto.ChatRow{
			{Offset: int64(n * 10), Kind: proto.ChatKindToolUse, ToolID: id, Tool: tool, Summary: summary, Text: summary},
			{Offset: int64(n*10 + 1), Kind: proto.ChatKindToolResult, ToolID: id, Error: failed, Text: "ok"},
		}
	}
	rows := []proto.ChatRow{{Offset: 1, Kind: proto.ChatKindThinking, Text: "hm", DurationMs: chatFloat(2000)}}
	for _, c := range [][]proto.ChatRow{
		call("Read", "a.go", false), call("Read", "a.go", false), call("Read", "b.go", false),
		call("Edit", "a.go", false), call("Bash", "go test", true), call("Bash", "go vet", false),
		call("Grep", "foo", false), call("mcp__github__create_issue", "x", false),
	} {
		rows = append(rows, c...)
	}
	p := chatPaneOf(rows...)
	s := p.segmentSum(0, len(p.items))
	if got, want := chatSegmentLine(tx, s), "Read 2 files · Edited 1 file · Ran 2 commands · 2 more"; got != want {
		t.Errorf("line %q, want %q", got, want)
	}
	if s.failed != 1 || !s.thinking || !s.thoughtKnown || s.thought != 2*time.Second {
		t.Errorf("sum %+v", s)
	}
	think := chatPaneOf(rows[0])
	if got, want := chatSegmentLine(tx, think.segmentSum(0, 1)), tx.ChatThoughtFor(chatSpan(tx, 2*time.Second)); got != want {
		t.Errorf("thinking alone %q, want %q", got, want)
	}
	if server, name := chatMCPName("mcp__github__create_issue"); server != "github" || name != "create_issue" {
		t.Errorf("mcp name %q %q", server, name)
	}
}

func TestChatShortPath(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/home/u/atlas/web/src/a.ts", "src/a.ts"},
		{"/home/u/atlas/api/main.go", "~/atlas/api/main.go"},
		{"/home/u", "~"},
		{"/etc/hosts", "/etc/hosts"},
		{"src/a.ts", "src/a.ts"},
		{"/home/u/atlas/web2/a.ts", "~/atlas/web2/a.ts"},
	} {
		if got := chatShortPath(tc.in, "/home/u/atlas/web", "/home/u"); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.in, got, tc.want)
		}
	}
}

// chatRunWith is chatRun with options for the tester: animations, for one.
func chatRunWith(t *testing.T, edit func(m *Model), opts ...uitest.Option) (*ui.Tester, *Model, *theme.Tokens) {
	t.Helper()
	var m *Model
	var tok *theme.Tokens
	tt := uitest.New(t, en, 1440, 900, func(c *ui.Context, tk *theme.Tokens) {
		if m == nil {
			m = labelTerminal(chatModel(t, "en", c.Now()))
			m.Do = func(Action) {}
			if edit != nil {
				edit(m)
			}
		}
		tok = tk
		Window(c, m)
	}, opts...)
	tt.Frame()
	tt.Frame()
	return tt, m, tok
}

// chatScrollTo scrolls the list until it shows the text s whole and clear of the
// button back to the latest, for a click on it to land on it: down when s is in the
// list's lower half, up otherwise.
func chatScrollTo(t *testing.T, tt *ui.Tester, s string) {
	t.Helper()
	list, ok := tt.Find(locales.In("en").ChatList())
	if !ok {
		t.Fatal("no list")
	}
	for range 30 {
		// What the list clips shows as no height.
		r, ok := tt.Find(s)
		if ok && r.H > 0 && r.Y >= list.Y && r.Y+r.H <= list.Y+list.H && chatClear(tt, r) {
			return
		}
		dy := float32(-100)
		if ok && r.Y > list.Y+list.H/2 {
			dy = 100
		}
		tt.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, dy)
		chatSettle(tt)
	}
	t.Fatalf("the list doesn't come to %q", s)
}

// chatClear reports whether r is clear of the button back to the latest, which floats
// over the list's foot while it is scrolled up.
func chatClear(tt *ui.Tester, r ui.Rect) bool {
	b, ok := tt.Find(locales.In("en").ChatToLatest())
	return !ok || b.H <= 0 || r.Y+r.H <= b.Y || r.Y >= b.Y+b.H || r.X+r.W <= b.X || r.X >= b.X+b.W
}

// chatSettle lets what moves come to rest.
func chatSettle(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
}

// TestChatWorkOpens: the ended turn's line opens on its segments, a segment's on its
// calls, a call's on what it holds, and each closes again.
func TestChatWorkOpens(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRunWith(t, nil)
	p := m.Chats[m.Shown]
	turn := tx.ChatTurnDoneIn(chatSpan(tx, 94*time.Second))
	seg := "Edited 1 file · Wrote 1 file · Ran 2 commands"
	call := tx.ChatItemRun() + " · Run the search tests"
	if tt.HasText(seg) || tt.HasText(call) {
		t.Fatal("the ended turn open to begin with")
	}
	if err := tt.Click(turn); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !p.work[ChatKey{Offset: 200}] || !tt.HasText(seg) || tt.HasText(call) {
		t.Fatalf("the turn didn't open on its segments: %v %q", p.work, tt.Texts())
	}
	if err := tt.Click(seg); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !p.segs[ChatKey{Offset: 600}] || !tt.HasText(call) {
		t.Fatalf("the segment didn't open: %v", p.segs)
	}
	if err := tt.Click(call); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !p.open[ChatKey{Offset: 700}] || !strings.Contains(strings.Join(tt.Texts(), "\n"), "expected 2 results, got 7") {
		t.Fatalf("the call didn't open: %v", p.open)
	}
	if err := tt.Click(call); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	chatScrollTo(t, tt, turn)
	if err := tt.Click(turn); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if len(p.open) != 0 || p.work[ChatKey{Offset: 200}] || tt.HasText(seg) {
		t.Fatalf("still open: %v %v", p.open, p.work)
	}
	// The segment stays as it was left, for the turn's next opening.
	if !p.segs[ChatKey{Offset: 600}] {
		t.Fatal("the segment forgot it was open")
	}
}

func TestCodexChatToolLabels(t *testing.T) {
	tx := locales.In("en")
	const script = `await tools.exec_command({cmd: "go test ./..."}); await tools.apply_patch(patch)`
	tt, _, _ := chatRunWith(t, func(m *Model) {
		chatIdle(m)
		session := &m.Groups[0].Sessions[0]
		session.Icon = AgentInfoOf(proto.AgentCodex).Icon
		session.Title = "Check the issue"
		p := m.Chats[m.Shown]
		p.Agent = proto.AgentCodex
		p.AgentModel = ChatModelState{ID: "gpt-6-astra", Effort: proto.ChatEffortHigh}
		p.Reset([]proto.ChatRow{
			{Offset: 10, Kind: proto.ChatKindUser, Text: "Run the tests and check the issue."},
			{Offset: 20, Kind: proto.ChatKindToolUse, Tool: "exec_command", Summary: "go test ./..."},
			{Offset: 30, Kind: proto.ChatKindToolUse, Tool: "mcp__github__get_issue"},
			{Offset: 40, Kind: proto.ChatKindToolUse, ToolID: "ptc", Tool: "exec", Summary: "exec_command, apply_patch", Text: script},
			{Offset: 50, Kind: proto.ChatKindToolResult, ToolID: "ptc", Text: "Patch applied."},
			{Offset: 60, Kind: proto.ChatKindText, Text: "Done."},
			{Offset: 70, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(2000)},
		})
	})
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		chatSettle(tt)
	}
	click(tx.ChatTurnDoneIn(chatSpan(tx, 2*time.Second)))
	click(strings.Join([]string{tx.ChatDidRun(1), tx.ChatDidMCP(1), tx.ChatDidOther(1)}, " · "))
	const mixed = "exec · exec_command, apply_patch"
	for _, label := range []string{tx.ChatItemRun() + " · go test ./...", "github · get_issue", mixed} {
		if !tt.HasText(label) {
			t.Errorf("missing tool label %q", label)
		}
	}
	click(mixed)
	text := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(text, script) || !strings.Contains(text, "Patch applied.") {
		t.Fatalf("wrapper input and output are missing: %q", text)
	}
	uitest.Save(t, tt, "codex-chat-tool-labels")
}

func TestCodexChatCommandsStayCompact(t *testing.T) {
	tx := locales.In("zh-Hans")
	const (
		vet    = "go vet ./internal/helper"
		diff   = "git diff --numstat -- internal/helper"
		status = "git status --short"
		format = "gofmt -l internal/helper"
		output = "5\t4\tinternal/helper/files_cli.go\n9\t0\tinternal/helper/files_cli_test.go\n74\t16\tinternal/helper/git_methods.go\n2\t1\tinternal/helper/git_refs.go\n3\t0\tinternal/helper/git_refs_test.go\n"
	)
	var m *Model
	tt := uitest.New(t, uitest.Env{Locale: "zh-Hans"}, 1180, 820, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			m = chatModel(t, "zh-Hans", c.Now())
			m.Panes.RightHidden = true
			m.Groups = groups("zh-Hans", widget.SessionIdle)
			m.Do = func(Action) {}
			session := &m.Groups[0].Sessions[0]
			session.Icon = AgentInfoOf(proto.AgentCodex).Icon
			session.Title = "检查 Git 日志改动"
			p := m.Chats[m.Shown]
			p.Agent, p.Send = proto.AgentCodex, ChatSendReady
			p.AgentModel = ChatModelState{ID: "gpt-6-astra", Effort: proto.ChatEffortHigh}
			p.Reset([]proto.ChatRow{
				{Offset: 10, Kind: proto.ChatKindUser, Text: "看一下 Git 日志的改动，然后跑检查。"},
				{Offset: 20, Kind: proto.ChatKindToolUse, ToolID: "raw", Tool: "exec", Script: true, Text: "await Promise.all(tasks)"},
				{Offset: 30, Kind: proto.ChatKindToolUse, ToolID: "vet", Tool: "exec_command", Command: true, Summary: vet, Text: vet},
				{Offset: 30, Index: 1, Kind: proto.ChatKindToolResult, ToolID: "vet"},
				{Offset: 40, Kind: proto.ChatKindToolUse, ToolID: "diff", Tool: "exec_command", Command: true, Summary: diff, Text: diff + "\n" + status + "\n" + format},
				{Offset: 40, Index: 1, Kind: proto.ChatKindToolResult, ToolID: "diff", Text: output},
				{Offset: 50, Kind: proto.ChatKindToolResult, ToolID: "raw", Text: "Script completed\naggregate output"},
				{Offset: 60, Kind: proto.ChatKindText, Text: "检查通过，改动集中在 Git 日志查询。"},
				{Offset: 70, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(2000)},
			})
		}
		Window(c, m)
	})
	chatSettle(tt)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		chatSettle(tt)
	}
	click(tx.ChatTurnDoneIn(chatSpan(tx, 2*time.Second)))
	click(tx.ChatDidRun(2))
	label := tx.ChatItemRun() + " · " + diff
	for _, want := range []string{tx.ChatItemRun() + " · " + vet, label} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %q", want, tt.Texts())
		}
	}
	assertCollapsed := func() {
		t.Helper()
		visible := strings.Join(tt.Texts(), "\n")
		for _, hidden := range []string{status, format, "internal/helper/files_cli.go", "原始脚本", "无输出", "aggregate output"} {
			if strings.Contains(visible, hidden) {
				t.Errorf("unexpected folded text %q in %q", hidden, visible)
			}
		}
		if tt.HasText(tx.ChatInput()) || tt.HasText(tx.ChatOutput()) || tt.HasText("exec") {
			t.Errorf("unexpected details or wrapper in %q", visible)
		}
	}
	assertCollapsed()
	uitest.Save(t, tt, "codex-chat-commands")
	click(label)
	details := strings.Join(tt.Texts(), "\n")
	if !tt.HasText(tx.ChatInput()) || !tt.HasText(tx.ChatOutput()) || !strings.Contains(details, "git_refs_test.go") || !strings.Contains(details, format) {
		t.Fatalf("missing expanded command or output: %q", tt.Texts())
	}
	click(label)
	assertCollapsed()
}

func TestCodexChatScriptsNeedCommandAndCompletion(t *testing.T) {
	p := chatPaneOf(
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "exec", ToolID: "completed", Script: true},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "completed", Text: "Script completed\nOutput:"},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "exec", ToolID: "yielded", Script: true},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "yielded", Text: "Script running with cell ID 1"},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "exec", ToolID: "failed", Script: true},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "failed", Text: "Script failed", Error: true},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "exec", ToolID: "pending", Script: true},
	)
	tx := locales.In("en")
	if sum := p.segmentSum(0, len(p.items)); sum.hideScripts || chatSegmentLine(tx, sum) != tx.ChatDidOther(4) {
		t.Fatalf("script-only segment changed: %+v", sum)
	}
	p.Append([]proto.ChatRow{{Kind: proto.ChatKindToolUse, Tool: "exec_command", Command: true, Summary: "git status"}})
	sum := p.segmentSum(0, len(p.items))
	if !sum.hideScripts || sum.failed != 1 || chatSegmentLine(tx, sum) != tx.ChatDidOther(3)+" · "+tx.ChatDidRun(1) {
		t.Fatalf("unexpected recorded-command segment: %+v", sum)
	}
	p.Append([]proto.ChatRow{
		{Kind: proto.ChatKindToolUse, Tool: "exec", ToolID: "late", Script: true},
		{Kind: proto.ChatKindToolResult, ToolID: "late", Text: "Script completed\nOutput:"},
	})
	if doing, about := chatDoing(tx, p, chatWorkPart{to: len(p.items)}, sum.hideScripts); doing != tx.ChatDoingRun() || about != "git status" {
		t.Fatalf("completed wrapper changed the live label: %q · %q", doing, about)
	}
}

// TestClaudeChatCodeModeScripts: Claude's code and its waiting show until the calls
// the code made are in the record, then only those do; code that failed shows.
func TestClaudeChatCodeModeScripts(t *testing.T) {
	tx := locales.In("en")
	p := chatPaneOf(
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "REPL", ToolID: "code", Script: true, Title: "Read the config and run the tests"},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "code", Text: "(dispatched #1)"},
	)
	sum := p.segmentSum(0, len(p.items))
	if sum.hideScripts || chatSegmentLine(tx, sum) != tx.ChatDidOther(1) {
		t.Fatalf("code alone: %+v", sum)
	}
	if doing, about := chatDoing(tx, p, chatWorkPart{to: len(p.items)}, sum.hideScripts); doing != "Read the config and run the tests" || about != "" {
		t.Fatalf("code alone isn't what the agent does: %q · %q", doing, about)
	}
	p.Append([]proto.ChatRow{
		{Kind: proto.ChatKindToolUse, Tool: "Read", ToolID: "repl_1", Nested: true, Summary: "/home/u/proj/conf.txt"},
		{Kind: proto.ChatKindToolResult, ToolID: "repl_1", Text: "retries = 3\n"},
		{Kind: proto.ChatKindToolUse, Tool: "Poll", ToolID: "poll", Script: true},
		{Kind: proto.ChatKindToolResult, ToolID: "poll", Text: "<system>…</system>"},
		{Kind: proto.ChatKindToolUse, Tool: "Bash", ToolID: "repl_2", Nested: true, Summary: "go test ./..."},
		{Kind: proto.ChatKindToolResult, ToolID: "repl_2", Text: "ok demo"},
	})
	sum = p.segmentSum(0, len(p.items))
	if !sum.hideScripts || sum.failed != 0 || chatSegmentLine(tx, sum) != tx.ChatDidRead(1)+" · "+tx.ChatDidRun(1) {
		t.Fatalf("with its calls: %+v %q", sum, chatSegmentLine(tx, sum))
	}
	if doing, about := chatDoing(tx, p, chatWorkPart{to: len(p.items)}, sum.hideScripts); doing != tx.ChatDoingRun() || about != "go test ./..." {
		t.Fatalf("a script is what the agent does: %q · %q", doing, about)
	}
	// Code that threw, and a wrapper that failed or has no result yet, stay.
	p.Append([]proto.ChatRow{
		{Kind: proto.ChatKindToolUse, Tool: "REPL", ToolID: "repl-error-1", Nested: true},
		{Kind: proto.ChatKindToolResult, ToolID: "repl-error-1", Text: "Error: boom", Error: true},
		{Kind: proto.ChatKindToolUse, Tool: "REPL", ToolID: "refused", Script: true},
		{Kind: proto.ChatKindToolResult, ToolID: "refused", Text: "denied", Error: true},
		{Kind: proto.ChatKindToolUse, Tool: "Poll", ToolID: "waiting", Script: true},
	})
	sum = p.segmentSum(0, len(p.items))
	if sum.failed != 2 || chatSegmentLine(tx, sum) != tx.ChatDidRead(1)+" · "+tx.ChatDidRun(1)+" · "+tx.ChatDidOther(3) {
		t.Fatalf("failures: %+v %q", sum, chatSegmentLine(tx, sum))
	}
}

// TestClaudeChatCodeModeDoing: while code runs, the Poll waiting for it is the last
// call, and the calls the code makes come only after it returns: the line says what
// the code is for, not that the agent uses Poll.
func TestClaudeChatCodeModeDoing(t *testing.T) {
	tx := locales.In("en")
	p := chatPaneOf(
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "REPL", ToolID: "code1", Script: true, Title: "Read the config"},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "code1", Text: "(dispatched #1)"},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "Poll", ToolID: "poll1", Script: true},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "poll1", Text: "<system>…</system>"},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "Read", ToolID: "repl_1", Nested: true, Summary: "/home/u/proj/conf.txt"},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "repl_1", Text: "retries = 3\n"},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "REPL", ToolID: "code2", Script: true, Title: "Run the tests"},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "code2", Text: "(dispatched #2)"},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "Poll", ToolID: "poll2", Script: true},
	)
	sum := p.segmentSum(0, len(p.items))
	if doing, about := chatDoing(tx, p, chatWorkPart{to: len(p.items)}, sum.hideScripts); doing != "Run the tests" || about != "" {
		t.Fatalf("waiting for code: %q · %q", doing, about)
	}
	// A Poll waiting with no code that says what it is for stands for nothing.
	q := chatPaneOf(
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "Bash", ToolID: "b", Summary: "go vet ./..."},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "b", Text: ""},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "REPL", ToolID: "code", Script: true},
		proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "code", Text: "(dispatched #3)"},
		proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: "Poll", ToolID: "poll", Script: true},
	)
	sum = q.segmentSum(0, len(q.items))
	if doing, _ := chatDoing(tx, q, chatWorkPart{to: len(q.items)}, sum.hideScripts); doing == tx.ChatDoingTool("Poll") {
		t.Fatalf("waiting says Poll: %q", doing)
	}
}

// TestClaudeChatCodeModeShows: a turn of Code Mode reads as the calls the code made,
// the code itself left out once they are in.
func TestClaudeChatCodeModeShows(t *testing.T) {
	tx := locales.In("zh-Hans")
	const code = "const conf = await file('conf.txt').text();\nawait edit('conf.txt', 'retries = 3', 'retries = 5');\nawait $`go test ./...`"
	var m *Model
	tt := uitest.New(t, uitest.Env{Locale: "zh-Hans"}, 1180, 820, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			m = chatModel(t, "zh-Hans", c.Now())
			m.Panes.RightHidden = true
			m.Groups = groups("zh-Hans", widget.SessionIdle)
			m.Do = func(Action) {}
			session := &m.Groups[0].Sessions[0]
			session.Title = "调大重试次数"
			p := m.Chats[m.Shown]
			p.Agent, p.Send = proto.AgentClaude, ChatSendReady
			p.Reset([]proto.ChatRow{
				{Offset: 10, Kind: proto.ChatKindUser, Text: "把重试次数调到 5，然后跑测试。"},
				{Offset: 20, Kind: proto.ChatKindToolUse, ToolID: "toolu_1", Tool: "REPL", Script: true, Title: "Read the config, raise retries, run the tests", Text: code},
				{Offset: 30, Kind: proto.ChatKindToolResult, ToolID: "toolu_1", Text: "(dispatched #1)"},
				{Offset: 40, Kind: proto.ChatKindToolUse, ToolID: "repl_1", Tool: "Read", Nested: true, Summary: "/home/u/proj/conf.txt", Text: "file_path: /home/u/proj/conf.txt"},
				{Offset: 50, Kind: proto.ChatKindToolResult, ToolID: "repl_1", Text: "retries = 3\n"},
				{Offset: 60, Kind: proto.ChatKindToolUse, ToolID: "repl_2", Tool: "Edit", Nested: true, Summary: "/home/u/proj/conf.txt", Text: "file_path: /home/u/proj/conf.txt"},
				{Offset: 70, Kind: proto.ChatKindToolResult, ToolID: "repl_2", Added: chatInt(1), Removed: chatInt(1), Patch: "@@ -1,1 +1,1 @@\n-retries = 3\n+retries = 5"},
				{Offset: 80, Kind: proto.ChatKindToolUse, ToolID: "repl_3", Tool: "Bash", Nested: true, Summary: "go test ./...", Text: "go test ./..."},
				{Offset: 90, Kind: proto.ChatKindToolResult, ToolID: "repl_3", Text: "ok  \tdemo\t0.3s"},
				{Offset: 100, Kind: proto.ChatKindText, Text: "重试次数改成了 5，测试通过。"},
				{Offset: 110, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(9000)},
			})
		}
		Window(c, m)
	})
	chatSettle(tt)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		chatSettle(tt)
	}
	click(tx.ChatTurnDoneIn(chatSpan(tx, 9*time.Second)))
	click(tx.ChatDidRead(1) + " · " + tx.ChatDidEdit(1) + " · " + tx.ChatDidRun(1))
	for _, want := range []string{tx.ChatItemRun() + " · go test ./...", "conf.txt"} {
		if !strings.Contains(strings.Join(tt.Texts(), "\n"), want) {
			t.Errorf("missing %q in %q", want, tt.Texts())
		}
	}
	visible := strings.Join(tt.Texts(), "\n")
	for _, hidden := range []string{"REPL", "dispatched", "Read the config", "await"} {
		if strings.Contains(visible, hidden) {
			t.Errorf("the code shows: %q in %q", hidden, visible)
		}
	}
	uitest.Save(t, tt, "claude-chat-code-mode")
}

// chatEnd is the fixture's running turn ending, as the record would append it.
func chatEnd(p *ChatPane) {
	p.Append([]proto.ChatRow{
		{Offset: 1200, Kind: proto.ChatKindText, Text: "Synced."},
		{Offset: 1300, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(15000)},
	})
}

// TestChatTurnFoldsAsItEnds: the work of the turn that ran folds as it ends, its line
// saying how long it took, the reply under it.
func TestChatTurnFoldsAsItEnds(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRunWith(t, nil)
	p := m.Chats[m.Shown]
	live := tx.ChatDoingRead()
	if !tt.HasText(live) {
		t.Fatalf("the running turn isn't open: %q", tt.Texts())
	}
	chatEnd(p)
	chatSettle(tt)
	if tt.HasText(live) || !tt.HasText(tx.ChatTurnDoneIn(chatSpan(tx, 15*time.Second))) || !tt.HasText("Synced.") {
		t.Fatalf("didn't fold: %q", tt.Texts())
	}
	if _, ok := p.work[ChatKey{Offset: 1050}]; ok {
		t.Fatalf("the fold kept as a choice: %v", p.work)
	}
}

// TestChatTurnStaysOpenWhenTouched: a turn the user opened or closed anything of stays
// as it is as it ends (ADR-0026).
func TestChatTurnStaysOpenWhenTouched(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRunWith(t, nil)
	p := m.Chats[m.Shown]
	if err := tt.Click(tx.ChatDoingRead() + " · src/search/SearchPage.tsx"); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	chatEnd(p)
	chatSettle(tt)
	if !p.work[ChatKey{Offset: 1050}] || !tt.HasText(tx.ChatItemRead()) {
		t.Fatalf("folded: %v %q", p.work, tt.Texts())
	}
}

// TestChatTurnStaysOpenWhenReadingElsewhere: one ending while the list shows something
// else stays open, for what the user reads not to go from under them (S14 case E).
func TestChatTurnStaysOpenWhenReadingElsewhere(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRunWith(t, func(m *Model) {
		// Open enough that the list scrolls.
		p := m.Chats[m.Shown]
		p.work = map[ChatKey]bool{{Offset: 200}: true}
		p.segs = map[ChatKey]bool{{Offset: 200}: true, {Offset: 600}: true}
		p.open = map[ChatKey]bool{{Offset: 650}: true, {Offset: 700}: true, {Offset: 200}: true}
	})
	p := m.Chats[m.Shown]
	r, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatal("no list")
	}
	tt.Scroll(r.X+r.W/2, r.Y+r.H/2, 0, -300)
	chatSettle(tt)
	if p.list.AtEnd() {
		t.Fatal("still at the end")
	}
	chatEnd(p)
	chatSettle(tt)
	if !p.work[ChatKey{Offset: 1050}] {
		t.Fatalf("folded while read elsewhere: %v", p.work)
	}
}

// TestChatFoldDoesNotTakeOverTheKeyboard: a fold that folds with the keyboard in it,
// as a turn's work folds as it ends, leaves the keyboard on its line, not on the box
// or nowhere: the agent ending a turn moves nothing of the user's (invariant 4).
func TestChatFoldDoesNotTakeOverTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRunWith(t, nil)
	p := m.Chats[m.Shown]
	label := tx.ChatDoingRead() + " · src/search/SearchPage.tsx"
	chatFocusList(t, tt)
	for range 40 {
		if tt.Focused(label) {
			break
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	if !tt.Focused(label) {
		t.Fatal("Tab didn't come to the live segment's line")
	}
	chatEnd(p)
	chatSettle(tt)
	if done := tx.ChatTurnDoneIn(chatSpan(tx, 15*time.Second)); !tt.Focused(done) {
		t.Fatalf("the keyboard isn't on the turn's line; the box has it: %v", tt.Focused(tx.ChatComposer()))
	}
}

// chatSpanOf is how far down the first text with bottom in it is from the text top,
// a fold's line and what comes under it: it grows with what opens between them.
func chatSpanOf(t *testing.T, tt *ui.Tester, top, bottom string) float32 {
	t.Helper()
	a, ok := tt.Find(top)
	if !ok {
		t.Fatalf("no %q in %q", top, tt.Texts())
	}
	for _, s := range tt.Texts() {
		if strings.Contains(s, bottom) {
			if b, ok := tt.Find(s); ok {
				return b.Y - a.Y
			}
		}
	}
	t.Fatalf("no %q in %q", bottom, tt.Texts())
	return 0
}

// TestChatFoldMoves: a fold grows into view over Motion.Base, and at once where motion
// is reduced, by the desktop or the setting (DESIGN §7.4).
func TestChatFoldMoves(t *testing.T) {
	tx := locales.In("en")
	turn := tx.ChatTurnDoneIn(chatSpan(tx, 94*time.Second))
	const reply = "Fixed: all 14 search tests pass."
	for _, tc := range []struct {
		name    string
		opts    []uitest.Option
		desktop bool
		moves   bool
	}{
		{"animated", []uitest.Option{uitest.Animated()}, false, true},
		{"setting", nil, false, false},
		{"desktop", []uitest.Option{uitest.Animated()}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, _, tok := chatRunWith(t, nil, tc.opts...)
			if tc.desktop {
				tt.SetPreferences(ui.Preferences{TextScale: 1, ReduceMotion: true})
				chatSettle(tt)
			}
			closed := chatSpanOf(t, tt, turn, reply)
			if err := tt.Click(turn); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(tok.Motion.Base.Duration / 2)
			tt.Frame()
			mid := chatSpanOf(t, tt, turn, reply)
			chatSettle(tt)
			open := chatSpanOf(t, tt, turn, reply)
			if open <= closed {
				t.Fatalf("didn't open: %v then %v", closed, open)
			}
			if moving := mid > closed && mid < open; moving != tc.moves {
				t.Fatalf("halfway %v between %v and %v; moves %v, want %v", mid, closed, open, moving, tc.moves)
			}
		})
	}
}

// chatManyTurns is a record of twelve ended turns, each of one command, the nth
// taking n seconds: more than the list shows.
func chatManyTurns(m *Model) {
	p := m.Chats[m.Shown]
	var rows []proto.ChatRow
	for i := range 12 {
		n, off, id := strconv.Itoa(i+1), int64(1000*(i+1)), "c"+strconv.Itoa(i)
		rows = append(rows,
			proto.ChatRow{Offset: off, Kind: proto.ChatKindUser, Text: "Question " + n},
			proto.ChatRow{Offset: off + 100, Kind: proto.ChatKindToolUse, ToolID: id, Tool: "Bash", Title: "Check " + n, Summary: "make check", Text: "make check"},
			proto.ChatRow{Offset: off + 200, Kind: proto.ChatKindToolResult, ToolID: id, Text: "ok"},
			proto.ChatRow{Offset: off + 300, Kind: proto.ChatKindText, Text: "Answer " + n + "."},
			proto.ChatRow{Offset: off + 400, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(float64(1000 * (i + 1)))})
	}
	p.Reset(rows)
}

// TestChatFoldComesIntoView: a fold the user opens at the bottom of the list grows
// into view, the list scrolling up with it as little as shows it, its line still
// showing (ADR-0028); where motion is reduced, at once.
func TestChatFoldComesIntoView(t *testing.T) {
	tx := locales.In("en")
	line := tx.ChatTurnDoneIn(chatSpan(tx, 6*time.Second))
	seg := tx.ChatDidRun(1)
	for _, tc := range []struct {
		name string
		opts []uitest.Option
	}{
		{"animated", []uitest.Option{uitest.Animated()}},
		{"reduced", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, _, tok := chatRunWith(t, chatManyTurns, tc.opts...)
			list, ok := tt.Find(tx.ChatList())
			if !ok {
				t.Fatal("no list")
			}
			chatScrollTo(t, tt, line)
			// The turn's line at the bottom of the list.
			at, _ := tt.Find(line)
			tt.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, at.Y+at.H-(list.Y+list.H-tok.Chat.Line/2))
			chatSettle(tt)
			at, ok = tt.Find(line)
			if !ok || at.Y+at.H > list.Y+list.H || at.Y+at.H < list.Y+list.H-tok.Chat.Line {
				t.Fatalf("the turn's line isn't at the bottom of the list: %v in %v", at, list)
			}
			// At its start: the button back to the latest lies over the middle.
			tt.ClickAt(at.X+tok.Chat.Line, at.Y+at.H/2)
			chatSettle(tt)
			r, ok := tt.Find(seg)
			if !ok || r.H == 0 || r.Y+r.H > list.Y+list.H {
				t.Fatalf("what opened is under the list's bottom: %v in %v", r, list)
			}
			now, ok := tt.Find(line)
			if !ok || now.Y < list.Y || now.Y >= at.Y || now.Y < at.Y-3*tok.Chat.Line {
				t.Fatalf("the turn's line went from %v to %v, in %v", at, now, list)
			}
		})
	}
}

// TestChatLastFoldKeepsFollowing: what the user opens in the last row of a list at
// its end grows up into view with the list still at its end, following what comes,
// and no button back to the latest over it (ADR-0028).
func TestChatLastFoldKeepsFollowing(t *testing.T) {
	tx := locales.In("en")
	line := tx.ChatDoingRead() + " · src/search/SearchPage.tsx"
	read := tx.ChatItemRead() + " · src/search/SearchPage.tsx"
	tt, m, tok := chatRunWith(t, chatOpenEnded, uitest.Animated())
	p := m.Chats[m.Shown]
	list, _ := tt.Find(tx.ChatList())
	at, ok := tt.Find(line)
	if !ok || !p.list.AtEnd() || at.Y+at.H < list.Y+list.H-2*tok.Chat.Line {
		t.Fatalf("the live segment isn't at the bottom of the list: %v in %v", at, list)
	}
	if err := tt.Click(line); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if r, ok := tt.Find(read); !ok || r.H == 0 || r.Y+r.H > list.Y+list.H {
		t.Fatalf("what opened is under the list's bottom: %v in %v", r, list)
	}
	if !p.list.AtEnd() || tt.HasText(tx.ChatToLatest()) {
		t.Fatalf("the list stopped short of its end: at the end %v, %q", p.list.AtEnd(), tt.Texts())
	}
	p.Append([]proto.ChatRow{{Offset: 1150, Kind: proto.ChatKindToolUse, ToolID: "t8", Tool: "Grep", Summary: "searchParams src/", Text: "searchParams src/"}})
	chatSettle(tt)
	if !p.list.AtEnd() {
		t.Fatal("the list didn't follow what came")
	}
}

// chatOpenEnded opens the fixture's ended turn, all of it, for the list to hold more
// than it shows: following its end, the running turn is at its bottom.
func chatOpenEnded(m *Model) {
	p := m.Chats[m.Shown]
	p.work = map[ChatKey]bool{{Offset: 200}: true}
	p.segs = map[ChatKey]bool{{Offset: 200}: true, {Offset: 600}: true}
	p.open = map[ChatKey]bool{{Offset: 650}: true, {Offset: 700}: true, {Offset: 200}: true}
}

// chatLongSegment is a record of one turn whose one segment ran 40 commands, open.
func chatLongSegment(m *Model) {
	p := m.Chats[m.Shown]
	rows := []proto.ChatRow{{Offset: 100, Kind: proto.ChatKindUser, Text: "Run every step."}}
	for i := range 40 {
		id, off := "s"+strconv.Itoa(i), int64(200+10*i)
		rows = append(rows,
			proto.ChatRow{Offset: off, Kind: proto.ChatKindToolUse, ToolID: id, Tool: "Bash", Title: "Step " + strconv.Itoa(i+1), Summary: "make step", Text: "make step"},
			proto.ChatRow{Offset: off + 5, Kind: proto.ChatKindToolResult, ToolID: id, Text: "ok"})
	}
	rows = append(rows,
		proto.ChatRow{Offset: 1000, Kind: proto.ChatKindText, Text: "All 40 steps ran."},
		proto.ChatRow{Offset: 1100, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(60000)})
	p.Reset(rows)
	p.work = map[ChatKey]bool{{Offset: 200}: true}
	p.segs = map[ChatKey]bool{{Offset: 200}: true}
}

// TestChatSegmentScrollsInPlace: an open segment takes a part of the list at most,
// its lines scrolling in their window, which the wheel scrolls and which keeps its
// place (ADR-0028).
func TestChatSegmentScrollsInPlace(t *testing.T) {
	tx := locales.In("en")
	seg := tx.ChatDidRun(40)
	const reply = "All 40 steps ran."
	tt, m, tok := chatRunWith(t, chatLongSegment)
	chatSettle(tt)
	p := m.Chats[m.Shown]
	if p.view <= 0 {
		t.Fatal("the list's height isn't known")
	}
	most := p.view * tok.Chat.SegmentMost
	if span := chatSpanOf(t, tt, seg, reply); span > most+3*tok.Chat.Line || span < 4*tok.Chat.Line {
		t.Fatalf("the segment takes %v, most %v of a list %v tall", span, most, p.view)
	}
	last := tx.ChatItemRun() + " · Step 40"
	first := tx.ChatItemRun() + " · Step 1"
	if r, ok := tt.Find(last); ok && r.H > 0 {
		t.Fatalf("the last step shows before the window scrolled: %v", r)
	}
	head, _ := tt.Find(seg)
	at, ok := tt.Find(first)
	if !ok {
		t.Fatal("no first step")
	}
	for range 20 {
		tt.Scroll(at.X+at.W/2, at.Y+at.H/2, 0, 200)
		chatSettle(tt)
		if r, ok := tt.Find(last); ok && r.H >= at.H-.5 {
			break
		}
	}
	if r, ok := tt.Find(last); !ok || r.H == 0 {
		t.Fatal("the window didn't scroll to its last step")
	}
	if now, _ := tt.Find(seg); now != head {
		t.Fatalf("the list moved with the window: the segment's line from %v to %v", head, now)
	}
	if st := p.segScroll[ChatKey{Offset: 200}]; st == nil || st.Y <= 0 || st.Y < st.MaxY-1 {
		t.Fatalf("the window keeps no place: %+v", st)
	}
}

func TestChatNativeToolKinds(t *testing.T) {
	for kind, tools := range map[chatToolKind][]string{
		chatToolRead:  {"read_file", "view_file"},
		chatToolWrite: {"write_file", "write_to_file"},
		chatToolEdit:  {"edit_file", "replace_file_content", "multi_replace_file_content"},
		chatToolRun:   {"run_command"},
	} {
		for _, tool := range tools {
			if got := chatToolKindOf(tool); got != kind {
				t.Errorf("%s: kind=%v want %v", tool, got, kind)
			}
		}
	}
}

func TestChatNativeToolLabels(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := chatRunWith(t, func(m *Model) {
		chatIdle(m)
		p := m.Chats[m.Shown]
		p.Reset([]proto.ChatRow{
			{Offset: 10, Kind: proto.ChatKindUser, Text: "Read, write, edit, and run a check."},
			{Offset: 20, Kind: proto.ChatKindToolUse, ToolID: "s2", Tool: "read_file", Summary: "/srv/a.txt", Title: "Read the input"},
			{Offset: 30, Kind: proto.ChatKindToolResult, ToolID: "s2", Text: "old\n"},
			{Offset: 40, Kind: proto.ChatKindToolUse, ToolID: "s3", Tool: "write_to_file", Summary: "/srv/b.txt", Title: "Write the output"},
			{Offset: 50, Kind: proto.ChatKindToolResult, ToolID: "s3", Text: "Saved"},
			{Offset: 60, Kind: proto.ChatKindToolUse, ToolID: "s4", Tool: "edit_file", Summary: "/srv/a.txt", Title: "Fix the input"},
			{Offset: 70, Kind: proto.ChatKindToolResult, ToolID: "s4", Text: "Saved (+1/-1 lines)"},
			{Offset: 80, Kind: proto.ChatKindToolUse, ToolID: "s5", Tool: "run_command", Summary: "echo checked", Title: "Check the result"},
			{Offset: 90, Kind: proto.ChatKindToolResult, ToolID: "s5", Text: "Command exited with code 0.\nchecked"},
			{Offset: 100, Kind: proto.ChatKindText, Text: "Checked."},
			{Offset: 110, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(2000)},
		})
	})
	for _, label := range []string{tx.ChatTurnDoneIn(chatSpan(tx, 2*time.Second)), tx.ChatDidRead(1) + " · " + tx.ChatDidWrite(1) + " · " + tx.ChatDidEdit(1) + " · " + tx.ChatDidMore(1)} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		chatSettle(tt)
	}
	for _, title := range []string{"a.txt", "b.txt", "Check the result"} {
		if !strings.Contains(strings.Join(tt.Texts(), "\n"), title) {
			t.Errorf("missing tool title %q", title)
		}
	}
	uitest.Save(t, tt, "chat-native-tool-labels")
}
