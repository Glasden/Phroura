package widget_test

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// §9.2, ADR-0044: an idle agent that left tasks of its own running says how many
// after its title, and its tooltip which. Only while it is idle: the count is of
// the turn that last ended, and says nothing of one that runs or waits.
func TestSessionRowBackground(t *testing.T) {
	msgs := locales.In("en")
	behind := widget.SessionBackground{Subagents: 2, Workflows: 1}
	row := func(s widget.Session) *ui.Tester {
		s.Name, s.Title, s.Icon = "ph-web-1", "Review the branch", icons.Claude
		l := &sessionList{sessions: []widget.Session{s}}
		return uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 400, 200, l.view)
	}

	tt := row(widget.Session{State: widget.SessionIdle, Status: "Claude Code", Background: behind})
	mark := "· " + msgs.SessionBackground(3)
	// The row is named by its title: the count lies in it, with room to show whole.
	title, ok := tt.Find("Review the branch")
	count, found := tt.Find(mark)
	if !ok || !found || count.W <= 0 || count.X <= title.X || count.X+count.W > title.X+title.W {
		t.Fatalf("the count at %+v, the row at %+v, in %q", count, title, tt.Texts())
	}
	tt.Move(title.X+title.W/3, title.Y+title.H/2)
	tt.Advance(time.Second)
	tip := msgs.SessionBackgroundTip(msgs.SessionBackgroundSubagents(2) + msgs.ListSeparator() + msgs.SessionBackgroundWorkflows(1))
	if !tt.HasText("Review the branch\nClaude Code\n" + tip) {
		t.Fatalf("no %q in the tooltip: %q", tip, tt.Texts())
	}

	// Each kind alone, and what is neither.
	tt = row(widget.Session{State: widget.SessionIdle, Background: widget.SessionBackground{Other: 1}})
	r, _ := tt.Find("Review the branch")
	tt.Move(r.X+r.W/3, r.Y+r.H/2)
	tt.Advance(time.Second)
	if !tt.HasText("· "+msgs.SessionBackground(1)) || !tt.HasText("Review the branch\n"+msgs.SessionBackgroundTip(msgs.SessionBackgroundOther(1))) {
		t.Fatalf("one other task: %q", tt.Texts())
	}

	// None, and any state but idle: nothing of it, in the row or the tooltip.
	for _, s := range []widget.Session{
		{State: widget.SessionIdle},
		{State: widget.SessionIdle, Background: widget.SessionBackground{Subagents: -1}},
		{State: widget.SessionRunning, Background: behind},
		{State: widget.SessionWaiting, Background: behind, Status: "Allow?"},
		{State: widget.SessionError, Background: behind},
		{State: widget.SessionShell, Background: behind},
		{State: widget.SessionPending, Background: behind},
	} {
		tt = row(s)
		r, _ = tt.Find("Review the branch")
		tt.Move(r.X+r.W/3, r.Y+r.H/2)
		tt.Advance(time.Second)
		for _, got := range tt.Texts() {
			if got == mark || got == "· "+msgs.SessionBackground(-1) || len(got) >= len(tip) && got[len(got)-len(tip):] == tip {
				t.Fatalf("state %d with %+v says %q", s.State, s.Background, got)
			}
		}
	}
}
