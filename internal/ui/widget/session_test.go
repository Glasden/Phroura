package widget_test

import (
	"bytes"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// testSessions has a session in each state of §9.2. The waiting one's
// message carries a line break and a bidi override, as an agent may send.
var testSessions = []widget.Session{
	{Name: "api-server", Icon: icons.Claude, State: widget.SessionPending, Status: "Waiting for approval · open tunnel"},
	{Name: "web", Icon: icons.Claude, State: widget.SessionRunning, Status: "Running the test suite of the web package"},
	{Name: "docs", Icon: icons.OpenAI, State: widget.SessionWaiting, Status: "Allow\nediting\u202e src/main.go?"},
	{Name: "infra", Icon: icons.Claude, State: widget.SessionError, Status: "exit status 1"},
	{Name: "scratch", Icon: icons.SquareTerminal, State: widget.SessionShell, Status: "vim notes.md", External: true, Clients: 2},
	{Name: "notes", Title: "Fix the login redirect", Icon: icons.Claude, State: widget.SessionIdle,
		Status: "Claude Code · idle 4 min", Unread: 3},
	{Name: "old-chat", Icon: icons.Claude, State: widget.SessionResumable, Status: "Claude Code · 2 days ago"},
	{Name: "gateway", Icon: icons.Claude, State: widget.SessionRunning, Status: "Building", Offline: true},
}

var sessionMenu2 = []widget.MenuItem{
	{Icon: icons.Pencil, Label: "Rename"},
	{Separator: true},
	{Icon: icons.Trash2, Label: "Close session", Danger: true},
}

type sessionList struct {
	sessions []widget.Session
	selected string
	resumed  []string
	chosen   map[string]int
}

func (l *sessionList) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(tok.Layout.Gap).Children(func() {
		ui.Column(c).Width(tok.Layout.Sidebar.Default).Gap(2).Children(func() {
			for _, s := range l.sessions {
				r := widget.SessionRow(c.Key(s.Name), s, s.Name == l.selected, sessionMenu2)
				if r.Row.Clicked() {
					l.selected = s.Name
				}
				if r.Resume {
					l.resumed = append(l.resumed, s.Name)
				}
				if r.Menu >= 0 {
					if l.chosen == nil {
						l.chosen = map[string]int{}
					}
					l.chosen[s.Name] = r.Menu
				}
			}
		})
	})
}

// A click on a row chooses its session; one on its Resume button resumes
// it without choosing it.
func TestSessionRowClicks(t *testing.T) {
	l := &sessionList{sessions: testSessions}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 400, 480, l.view)
	tt.Click("infra")
	if l.selected != "infra" {
		t.Fatalf("selected %q, want infra", l.selected)
	}
	if err := tt.Click("Resume"); err != nil {
		t.Fatal(err)
	}
	if len(l.resumed) != 1 || l.resumed[0] != "old-chat" || l.selected != "infra" {
		t.Fatalf("resumed %v, selected %q; want [old-chat], infra", l.resumed, l.selected)
	}
}

// §9.16: the … button and a secondary click open the row's menu.
func TestSessionRowMenu(t *testing.T) {
	l := &sessionList{sessions: testSessions, selected: "web"}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 400, 480, l.view)
	r, _ := tt.Find("web")
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	if _, ok := tt.Find("More actions"); !ok {
		t.Fatal("no … button")
	}
	// The selected row's, at its right end: Find would give the first
	// row's, out of sight.
	tt.ClickAt(r.X+r.W-14, r.Y+r.H/2)
	if err := tt.Click("Rename"); err != nil {
		t.Fatal(err)
	}
	if l.chosen["web"] != 0 {
		t.Fatalf("chose %v, want web: 0", l.chosen)
	}

	d, _ := tt.Find("docs")
	tt.RightClickAt(d.X+20, d.Y+d.H/2)
	if err := tt.Click("Close session"); err != nil {
		t.Fatal(err)
	}
	if got, ok := l.chosen["docs"]; !ok || got != 2 {
		t.Fatalf("chose %v, want docs: 2", l.chosen)
	}
}

// §9.2: the marker and the … button share the row's end. The marker shows
// where the pointer is not, on the selected row too; the button, as the
// pointer comes or the keyboard reaches the row. Tab goes from a row to its
// … button, then on to the next row.
func TestSessionRowEnd(t *testing.T) {
	tok := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	l := &sessionList{sessions: testSessions[2:4], selected: "docs"}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 400, 200, l.view)
	r, ok := tt.Find("docs")
	if !ok {
		t.Fatal("no docs row")
	}
	// The middle of the end slot, where the waiting dot sits.
	end := func() color.RGBA {
		return tt.Image().RGBAAt(int(r.X+r.W-theme.Space(2)-tok.Button.Height/2), int(r.Y+r.H/2))
	}
	dot := func(want bool, when string) {
		t.Helper()
		if got := near(end(), tok.SessionRow.PendingDot); got != want {
			t.Errorf("%s: the dot shows: %v, want %v", when, got, want)
		}
	}
	dot(true, "selected, the pointer away")
	tt.Move(r.X+r.W/3, r.Y+r.H/2)
	tt.Advance(time.Second)
	dot(false, "hovered")
	tt.Move(1, 1)
	tt.Advance(time.Second)
	dot(true, "the pointer gone")

	tt.Key(0, ui.KeyTab)
	if !tt.Focused("docs") {
		t.Fatal("Tab does not reach the first row")
	}
	dot(false, "the row focused")
	tt.Key(0, ui.KeyTab)
	// Focused also holds for what a focused element contains: the button
	// has it alone when neither row does.
	if !tt.Focused("More actions") || tt.Focused("docs") || tt.Focused("infra") {
		t.Fatal("Tab does not go from the row to its … button")
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.HasText("Rename") {
		t.Fatal("Enter on the … button does not open the menu")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("infra") {
		t.Error("Tab does not go from the … button to the next row")
	}
	dot(true, "the focus gone")
}

// §9.2: a row shows its session's title, not the tmux session's name, and so
// does its tooltip, in full.
func TestSessionRowTitle(t *testing.T) {
	l := &sessionList{sessions: testSessions}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 400, 480, l.view)
	r, ok := tt.Find("Fix the login redirect")
	if !ok {
		t.Fatal("the title is not shown")
	}
	if _, ok := tt.Find("notes"); ok {
		t.Error("the tmux session's name shows in place of the title")
	}
	tt.Move(r.X+r.W/3, r.Y+r.H/2)
	tt.Advance(time.Second)
	if !tt.HasText("Fix the login redirect\n") || !tt.HasText("3 new items from the agent") {
		t.Errorf("the tooltip lacks the title or the unread count: %q", tt.Texts())
	}
	if tt.HasText("notes\n") {
		t.Errorf("the tooltip says the tmux session's name: %q", tt.Texts())
	}
}

// §9.2, §3.2 rule 7: the tooltip says what the row leaves out; the agent's
// message shows on one line, without the controls it carried, quoted.
func TestSessionRowTooltip(t *testing.T) {
	for _, tc := range []struct {
		row  string
		want []string
	}{
		{"docs", []string{"docs\n“Allow editing src/main.go?”"}},
		{"api-server", []string{"Waiting for approval · open tunnel"}},
		{"scratch", []string{"vim notes.md", "External session", "2 clients attached"}},
	} {
		t.Run(tc.row, func(t *testing.T) {
			l := &sessionList{sessions: testSessions}
			tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 400, 480, l.view)
			r, _ := tt.Find(tc.row)
			tt.Move(r.X+r.W/3, r.Y+r.H/2)
			tt.Advance(time.Second)
			for _, w := range tc.want {
				if !tt.HasText(w) {
					t.Errorf("no %q in %q", w, tt.Texts())
				}
			}
		})
	}
}

// §7.3, §7.4: a pulsing dot and a spinner move as time goes, but not
// where motion is reduced, nor in a list with neither, nor offline, nor
// while the window is minimized, where they ask for no frames. (The Tester
// does not count the repaints Draw callbacks ask for as frames pending;
// what moves shows in the picture.)
func TestSessionRowAmbient(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sessions []widget.Session
		animated bool // else the Reduced setting, as uitest runs views
		paused   bool // the window minimized
		moves    bool
	}{
		{"running", testSessions[1:2], true, false, true},
		{"pending", testSessions[0:1], true, false, true},
		{"reduced", testSessions[0:2], false, false, false},
		{"still", testSessions[2:6], true, false, false},
		{"offline", testSessions[7:8], true, false, false},
		{"minimized", testSessions[0:2], true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &sessionList{sessions: tc.sessions}
			var opts []uitest.Option
			if tc.animated {
				opts = append(opts, uitest.Animated())
			}
			if tc.paused {
				opts = append(opts, uitest.Settings(theme.Settings{Paused: true}))
			}
			tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 400, 200, l.view, opts...)
			tt.Advance(time.Second) // past the colors' transitions
			before := bytes.Clone(tt.Image().Pix)
			tt.Advance(450 * time.Millisecond)
			if got := !bytes.Equal(before, tt.Image().Pix); got != tc.moves {
				t.Errorf("moves: %v, want %v", got, tc.moves)
			}
		})
	}
}

// Every state, in every mode and locale, the pointer on a row. With PHROURA_SHOTS set it saves sessions-<env>.png.
func TestSessionRowShots(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			l := &sessionList{sessions: testSessions, selected: "docs"}
			tt := uitest.New(t, env, 280, 400, l.view, uitest.Animated())
			r, _ := tt.Find("infra")
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			tt.Advance(700 * time.Millisecond)
			uitest.Save(t, tt, "sessions-"+env.String())
		})
	}
}

// SessionAttention is what the app icon takes from a row (§9.18, ADR-0070):
// its marker, with an agent waiting offline no longer counted, as it may be
// over, and what came unseen still counted.
func TestSessionAttention(t *testing.T) {
	for _, tc := range []struct {
		s    widget.Session
		want widget.Attention
	}{
		{widget.Session{State: widget.SessionPending}, widget.AttentionNeeded},
		{widget.Session{State: widget.SessionWaiting, Updated: true}, widget.AttentionNeeded},
		{widget.Session{State: widget.SessionRunning, Updated: true}, widget.AttentionNone},
		{widget.Session{State: widget.SessionError}, widget.AttentionNone},
		{widget.Session{State: widget.SessionIdle, Updated: true}, widget.AttentionUpdated},
		{widget.Session{State: widget.SessionShell, Unread: 2}, widget.AttentionUpdated},
		{widget.Session{State: widget.SessionIdle, Unclaimed: 1}, widget.AttentionUpdated},
		{widget.Session{State: widget.SessionResumable, Updated: true}, widget.AttentionNone},
		{widget.Session{State: widget.SessionIdle}, widget.AttentionNone},
		{widget.Session{State: widget.SessionWaiting, Offline: true}, widget.AttentionNone},
		{widget.Session{State: widget.SessionWaiting, Offline: true, Unread: 1}, widget.AttentionUpdated},
		{widget.Session{State: widget.SessionIdle, Offline: true, Updated: true}, widget.AttentionUpdated},
	} {
		if got := widget.SessionAttention(tc.s); got != tc.want {
			t.Errorf("%+v: %d, want %d", tc.s, got, tc.want)
		}
	}
}
