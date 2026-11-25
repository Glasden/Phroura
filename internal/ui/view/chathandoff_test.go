package view

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// chatHandoffReport and chatHandoffPlan are what agy Orchestrator's two models wrote
// for each other (ADR-0112).
const (
	chatHandoffReport = "Status report:\n\n1. **Done**: the worktree list and `phroura worktree add`.\n2. Remaining: the dialog."
	chatHandoffPlan   = "Execution is on track. Pick up at the dialog:\n\n1. Add it to `internal/ui/view`.\n2. Run the view tests."
)

// chatHandoffRows is a turn of agy's Orchestrator that runs: the execution model
// works and hands back, the planning model reads and hands a plan back, and the
// execution model goes on, at a review once more that agy wrote without its report.
func chatHandoffRows(now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	return []proto.ChatRow{
		{Offset: 100, At: at(-3 * time.Minute), Kind: proto.ChatKindUser, Text: "Add worktree support"},
		{Offset: 200, At: at(-170 * time.Second), Kind: proto.ChatKindToolUse, ToolID: "s3", Tool: "run_command", Summary: "go test ./internal/helper", Text: "CommandLine: go test ./internal/helper"},
		{Offset: 210, At: at(-160 * time.Second), Kind: proto.ChatKindToolResult, ToolID: "s3", Text: "ok"},
		{Offset: 300, At: at(-150 * time.Second), Kind: proto.ChatKindToolUse, ToolID: "s5", Tool: "enter_plan_mode", Text: "reason: " + chatHandoffReport},
		{Offset: 310, At: at(-150 * time.Second), Kind: proto.ChatKindToolResult, ToolID: "s5", Text: "Entered plan mode."},
		{Offset: 400, At: at(-140 * time.Second), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeToPlanner, Text: chatHandoffReport},
		{Offset: 500, At: at(-130 * time.Second), Kind: proto.ChatKindToolUse, ToolID: "s8", Tool: "read_file", Summary: "/home/u/atlas/web/internal/ui/view/worktrees.go", Text: "Path: /home/u/atlas/web/internal/ui/view/worktrees.go"},
		{Offset: 510, At: at(-120 * time.Second), Kind: proto.ChatKindToolResult, ToolID: "s8", Text: "package view"},
		{Offset: 600, At: at(-110 * time.Second), Kind: proto.ChatKindToolUse, ToolID: "s10", Tool: "exit_plan_mode", Text: "plan: " + chatHandoffPlan},
		{Offset: 610, At: at(-100 * time.Second), Kind: proto.ChatKindToolResult, ToolID: "s10", Text: "Exited plan mode."},
		{Offset: 700, At: at(-90 * time.Second), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeToExecutor, Text: chatHandoffPlan},
		{Offset: 800, At: at(-80 * time.Second), Kind: proto.ChatKindToolUse, ToolID: "s13", Tool: "write_file", Summary: "/home/u/atlas/web/internal/ui/view/worktreedialog.go", Text: "Path: /home/u/atlas/web/internal/ui/view/worktreedialog.go"},
		{Offset: 810, At: at(-70 * time.Second), Kind: proto.ChatKindToolResult, ToolID: "s13", Text: "Created file."},
		{Offset: 900, At: at(-10 * time.Second), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeToPlanner},
	}
}

func chatHandoffRun(t *testing.T) (*ui.Tester, *Model) {
	t.Helper()
	var m *Model
	tt := uitest.New(t, en, 1440, 900, func(c *ui.Context, tk *theme.Tokens) {
		if m == nil {
			m = labelTerminal(chatModel(t, "en", c.Now()))
			m.Do = func(Action) {}
			p := m.Chats[m.Shown]
			p.Agent, p.AgentModel = proto.AgentAgy, ChatModelState{ID: "orchestrator", Name: "Orchestrator"}
			p.BarStats, p.BarTurn = nil, nil
			p.Reset(chatHandoffRows(c.Now()))
		}
		Window(c, m)
	})
	tt.Frame()
	tt.Frame()
	return tt, m
}

// TestChatHandoffsStayInTheWork: a handoff starts no turn and is no reply, even last
// in a turn that runs, as the planning model reads (ADR-0112).
func TestChatHandoffsStayInTheWork(t *testing.T) {
	rows := chatHandoffRows(time.Now())
	if got := chatEntryOffsets(chatPaneOf(rows...)); !slices.Equal(got, []string{"100", "work 200"}) {
		t.Fatalf("entries %v", got)
	}
	if got := chatEntryOffsets(chatPaneOf(rows[:6]...)); !slices.Equal(got, []string{"100", "work 200"}) {
		t.Fatalf("ending in a handoff: entries %v", got)
	}
}

// TestChatHandoffs: each handoff is a divider in the work saying who takes over; one
// with words opens to them as Markdown and closes again, one without has nothing to
// open (ADR-0112).
func TestChatHandoffs(t *testing.T) {
	tx := locales.In("en")
	tt, m := chatHandoffRun(t)
	p := m.Chats[m.Shown]
	// A fold's line is named by its words too.
	if n := chatCount(tt, tx.ChatToPlanner()); n != 3 || !tt.HasText(tx.ChatToExecutor()) {
		t.Fatalf("%d of the dividers to the planner in %q", n, tt.Texts())
	}
	if tt.HasText("Remaining: the dialog.") || tt.HasText(tx.ChatReport()) {
		t.Fatal("the report shows folded")
	}
	if os.Getenv("PHROURA_SHOTS") != "" {
		tt.SetLocale("zh-Hans")
		tt.Frame()
		uitest.Save(t, tt, "agy-chat-handoff")
		tt.SetLocale("en")
		tt.Frame()
	}
	if err := tt.Click(tx.ChatToExecutor()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !tt.HasText(tx.ChatPlan()) || !tt.HasText("Run the view tests.") {
		t.Fatalf("the plan doesn't show open: %q", tt.Texts())
	}
	if !p.open[ChatKey{Offset: 700}] {
		t.Fatal("open not kept")
	}
	if os.Getenv("PHROURA_SHOTS") != "" {
		tt.SetLocale("zh-Hans")
		tt.Frame()
		uitest.Save(t, tt, "agy-chat-handoff-open")
		tt.SetLocale("en")
		tt.Frame()
	}
	if err := tt.Click(tx.ChatToExecutor()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if tt.HasText("Run the view tests.") || len(p.open) != 0 {
		t.Fatalf("the plan stays open: %v", p.open)
	}
	// The last, without its report, is no fold.
	if err := tt.Click(tx.ChatToPlanner()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !tt.HasText("Remaining: the dialog.") || len(p.open) != 1 || !p.open[ChatKey{Offset: 400}] {
		t.Fatalf("the first report: %v", p.open)
	}
}
