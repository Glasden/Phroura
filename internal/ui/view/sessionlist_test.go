package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// §9, §9.17: the arrows move the keyboard's focus along the session list's
// rows, across the groups, the history's button and rows among them; not
// past the ends, and not into the group headers' buttons.
func TestSessionListArrows(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.history = map[string]bool{"/home/dev/atlas-api": true}
		return m
	})
	// Tab comes to the row, past the title bar and the groups' buttons.
	for range 40 {
		if tt.Focused("ph-atlas-2") {
			break
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	if !tt.Focused("ph-atlas-2") {
		t.Fatal("Tab does not come to the row")
	}
	focus := func(key ui.Key, want string) {
		t.Helper()
		tt.Key(0, key)
		tt.Frame()
		if !tt.Focused(want) {
			t.Fatalf("after %v the focus is not on %q", key, want)
		}
	}
	first := groups("en", widget.SessionRunning)[0].Sessions[0].Title
	focus(ui.KeyDown, tx.SidebarHistory(3))
	focus(ui.KeyDown, "Add tags to the seed data")
	focus(ui.KeyUp, tx.SidebarHistory(3))
	focus(ui.KeyUp, "ph-atlas-2")
	focus(ui.KeyUp, first)
	// The first row stays first.
	focus(ui.KeyUp, first)

	// Down through the atlas-api group, its open history's rows too.
	focus(ui.KeyDown, "ph-atlas-2")
	focus(ui.KeyDown, tx.SidebarHistory(3))
	for _, want := range []string{"Add tags to the seed data", "Tidy up the API's error codes", "Paginate /orders", tx.SidebarHistory(5)} {
		focus(ui.KeyDown, want)
	}
	focus(ui.KeyDown, tx.SidebarHistoryResume(apiHistory("en")[0].Title))
	if m.Shown != "ph-atlas-1" {
		t.Errorf("moving the focus showed %q: only a click or Enter shows a session", m.Shown)
	}
}

// §9: a session coming into the list unfolds, one going folds away, and
// the items below them follow over Motion.Base rather than jump.
func TestSessionListRowsComeAndGo(t *testing.T) {
	tx := locales.In("en")
	var m *Model
	tt := uitest.New(t, en, 1440, 900, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			m = mainModel(t, "en", c.Now(), false)
		}
		Window(c, m)
	}, uitest.Animated())
	tt.Advance(time.Second)
	below := func() float32 {
		t.Helper()
		r, ok := tt.Find(tx.SidebarHistory(3))
		if !ok {
			t.Fatal("no history button")
		}
		return r.Y
	}
	half := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{}).Motion.Base.Duration / 2
	check := func(what string, change func()) {
		t.Helper()
		from := below()
		change()
		tt.Frame()
		tt.Advance(half)
		mid := below()
		tt.Advance(time.Second)
		to := below()
		if from == to {
			t.Fatalf("%s: the history button stayed at %v", what, from)
		}
		lo, hi := min(from, to), max(from, to)
		if !(mid > lo+1 && mid < hi-1) {
			t.Errorf("%s: at half time the history button is at %v, want between %v and %v", what, mid, from, to)
		}
	}
	g := &m.Groups[0]
	check("a session added", func() {
		g.Sessions = append(g.Sessions, widget.Session{Name: "ph-atlas-3", Icon: icons.SquareTerminal, State: widget.SessionShell})
	})
	if !tt.HasText("ph-atlas-3") {
		t.Fatal("the new row does not show")
	}
	check("a session gone", func() {
		g.Sessions = slices.DeleteFunc(g.Sessions, func(s widget.Session) bool { return s.Name == "ph-atlas-2" })
	})
}
