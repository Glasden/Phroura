package widget_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/uitest"
	"glaterm/internal/ui/widget"
)

// testSessions has a session in each state of §9.2. The waiting one's
// message carries a line break and a bidi override, as an agent may send.
var testSessions = []widget.Session{
	{Name: "api-server", Icon: icons.Bot, State: widget.SessionPending, Subtitle: "Waiting for approval · open tunnel", Trailing: "now"},
	{Name: "web", Icon: icons.Bot, State: widget.SessionRunning, Subtitle: "Running the test suite of the web package"},
	{Name: "docs", Icon: icons.CodeXml, State: widget.SessionWaiting, Subtitle: "Allow\nediting‮ src/main.go?"},
	{Name: "infra", Icon: icons.Bot, State: widget.SessionError, Subtitle: "exit status 1"},
	{Name: "scratch", Icon: icons.SquareTerminal, State: widget.SessionShell, Subtitle: "vim notes.md"},
	{Name: "notes", Icon: icons.Bot, State: widget.SessionIdle, Subtitle: "Claude Code · idle 4 min", Unread: 3},
	{Name: "old-chat", Icon: icons.Bot, State: widget.SessionResumable, Subtitle: "Claude Code · 2 days ago"},
	{Name: "gateway", Icon: icons.Bot, State: widget.SessionRunning, Subtitle: "Building", Offline: true},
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

// §3.2 rule 7: the agent's message shows on one line, without the
// controls it carried, quoted.
func TestSessionRowSubtitleSafe(t *testing.T) {
	l := &sessionList{sessions: testSessions}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 400, 480, l.view)
	if !tt.HasText("“Allow editing src/main.go?”") {
		t.Error("the waiting message is not shown made safe and quoted")
	}
}

// §7.3, §7.4: a pulsing dot and the band of light move as time goes, but
// not where motion is reduced, nor in an idle list. (The Tester does not
// count the repaints Draw callbacks ask for as frames pending; what moves
// shows in the picture.)
func TestSessionRowAmbient(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sessions []widget.Session
		animated bool // else the Reduced setting, as uitest runs views
		moves    bool
	}{
		{"running", testSessions[1:2], true, true},
		{"pending", testSessions[0:1], true, true},
		{"reduced", testSessions[0:2], false, false},
		{"idle", testSessions[3:6], true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &sessionList{sessions: tc.sessions}
			var opts []uitest.Option
			if tc.animated {
				opts = append(opts, uitest.Animated())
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

// Every state, in every mode and locale, the band of light a third of the
// way across. With GLATERM_SHOTS set it saves sessions-<env>.png.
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
