package widget_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/uitest"
	"glaterm/internal/ui/widget"
)

// tabBars holds a right island's tab bar and a terminal island's.
type tabBars struct {
	right, center int
	tabs          []widget.Tab
	closed        []int
	changed       int
}

func newTabBars() *tabBars {
	return &tabBars{tabs: []widget.Tab{
		{Icon: icons.Globe, Title: "localhost:5173", Closable: true, Agent: true},
		{Icon: icons.FileCode, Title: "main.go", Closable: true, Pinned: true},
		{Icon: icons.GitCompare, Title: "变更 · atlas", Closable: true},
		{Icon: icons.Inbox, Title: "未归属"},
	}}
}

func (b *tabBars) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(8).Gap(8).Children(func() {
		tok.Elevation.Island.Apply(ui.Column(c).Background(tok.Color.Raised).Radius(tok.Radius.Lg).Height(120)).Children(func() {
			bar, closed := widget.TabBar(c, &b.right, b.tabs)
			if bar.Changed() {
				b.changed++
			}
			if closed >= 0 {
				b.closed = append(b.closed, closed)
			}
		})
		tok.Elevation.IslandFocus.Apply(ui.Column(c).Background(tok.Color.Stage).Radius(tok.Radius.Lg).Height(120)).Children(func() {
			widget.TabBar(c, &b.center, []widget.Tab{
				{Icon: icons.Bot, Title: "atlas-1", Closable: true, Pending: true},
				{Icon: icons.CodeXml, Title: "atlas-2", Closable: true},
				{Icon: icons.SquareTerminal, Title: "zsh", Closable: true},
			})
		})
	})
}

// Both islands' tab bars, in every mode and locale, a tab hovered. With
// GLATERM_SHOTS set it saves tabs-<env>.png.
func TestTabShots(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			b := newTabBars()
			b.right = 1
			tt := uitest.New(t, env, 640, 280, b.view)
			if r, ok := tt.Find("变更 · atlas"); ok {
				tt.Move(r.X+r.W/2, r.Y+r.H/2)
			}
			uitest.Save(t, tt, "tabs-"+env.String())
		})
	}
}

// A click chooses a tab; its × closes it, and shows only while the tab is
// hovered or chosen; a tab not closable has none.
func TestTabBar(t *testing.T) {
	b := newTabBars()
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 280, b.view)
	if err := tt.Click("main.go"); err != nil {
		t.Fatal(err)
	}
	if b.right != 1 || b.changed != 1 {
		t.Fatalf("chose %d, changed %d; want 1 and one change", b.right, b.changed)
	}

	// The × of the tab chosen, the first close button, closes it.
	closeLabel := locales.In("en").TabClose()
	r, ok := tt.Find("main.go")
	if !ok {
		t.Fatal("no tab")
	}
	tok := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	// The × sits right of the title, past the pin.
	x := r.X + r.W + theme.Space(1.5) + tok.Icon.Small + theme.Space(1.5) + 9
	tt.Move(x, r.Y+r.H/2)
	tt.ClickAt(x, r.Y+r.H/2)
	if len(b.closed) != 1 || b.closed[0] != 1 {
		t.Fatalf("closed %v, want [1]", b.closed)
	}
	if b.right != 1 {
		t.Errorf("closing changed the choice to %d", b.right)
	}

	// A hidden × takes no click: the press goes to its tab.
	r, _ = tt.Find("localhost:5173")
	tt.Move(0, 0)
	hidden := r.X + r.W + theme.Space(1.5) + 4 + theme.Space(1.5) + 9
	tt.ClickAt(hidden, r.Y+r.H/2)
	if b.right != 0 {
		t.Errorf("a click where the first tab's hidden × is chose %d, want the tab", b.right)
	}
	if len(b.closed) != 1 {
		t.Errorf("closed %v after a click on a hidden ×", b.closed)
	}
	if tt.HasText(closeLabel) {
		t.Logf("close label shows as text: %v", tt.Texts())
	}
}
