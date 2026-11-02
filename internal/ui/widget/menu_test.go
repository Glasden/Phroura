package widget_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

var sessionMenu = []widget.MenuItem{
	{Icon: icons.SquareTerminal, Label: "Open"},
	{Icon: icons.Pencil, Label: "Rename", Shortcut: "F2"},
	{Icon: icons.Copy, Label: "Copy name", Disabled: true},
	{Icon: icons.Pin, Label: "Pin"},
	{Separator: true},
	{Icon: icons.Trash2, Label: "Close session", Danger: true},
}

// menus holds a button opening a menu, a row with a context menu, and a
// select.
type menus struct {
	open     bool
	chosen   []int
	context  []int
	duration int
	changed  int
}

func (m *menus) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(16).Gap(12).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			more := widget.IconButton(c, icons.Ellipsis, "More")
			if more.Clicked() {
				m.open = !m.open
			}
			if i := widget.Menu(c, more, &m.open, sessionMenu); i >= 0 {
				m.chosen = append(m.chosen, i)
			}
			sel := widget.Select(c, &m.duration, []widget.Option[int]{
				{Value: 0, Label: "Only this time"}, {Value: 10, Label: "10 minutes"}, {Value: 60, Label: "1 hour"},
			}).Label("duration").Width(180)
			if sel.Changed() {
				m.changed++
			}
		})
		row := ui.Row(c).Label("row").Height(44).Padding(0, 12).Radius(tok.Radius.Md).Background(tok.Color.Raised).
			AlignItems(ui.Center).Focusable()
		row.Children(func() { ui.Text(c, "atlas-1").TextColor(tok.Color.Text) })
		if i := widget.ContextMenu(c, row, sessionMenu); i >= 0 {
			m.context = append(m.context, i)
		}
	})
}

// §9: the menu takes the focus as it opens, its keys skip separators and
// disabled items, Enter chooses, and the focus goes back to the button.
func TestMenuKeys(t *testing.T) {
	m := &menus{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 400, m.view)
	tt.Click("More")
	if !tt.HasText("Rename") {
		t.Fatal("menu not shown")
	}
	if tt.Focused("More") {
		t.Fatal("focus stayed on the button as the menu opened")
	}
	if !tt.Focused("Open") {
		t.Error("menu does not have the focus")
	}
	// Down: Open, Rename, (Copy name disabled) Pin, (separator) Close session.
	for range 3 {
		tt.Key(0, ui.KeyDown)
	}
	tt.Key(0, ui.KeyEnter)
	if len(m.chosen) != 1 || m.chosen[0] != 3 {
		t.Fatalf("chose %v, want [3] (Pin)", m.chosen)
	}
	if tt.HasText("Rename") {
		t.Error("menu still shown after choosing")
	}
	if !tt.Focused("More") {
		t.Error("focus not back on the button")
	}

	// Typing a first letter, and End.
	tt.Click("More")
	tt.Type("r")
	tt.Key(0, ui.KeyEnter)
	if len(m.chosen) != 2 || m.chosen[1] != 1 {
		t.Fatalf("chose %v, want Rename (1) by its letter", m.chosen)
	}
	tt.Click("More")
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeyEnter)
	if len(m.chosen) != 3 || m.chosen[2] != 5 {
		t.Fatalf("chose %v, want Close session (5) by End", m.chosen)
	}

	// Escape closes without choosing.
	tt.Click("More")
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("Rename") || len(m.chosen) != 3 {
		t.Errorf("Escape: shown %v, chose %v", tt.HasText("Rename"), m.chosen)
	}
	if !tt.Focused("More") {
		t.Error("focus not back on the button after Escape")
	}
}

// Opened from the keyboard, the menu highlights its first item: Enter on
// the focused button, then Enter, chooses it.
func TestMenuFromKeyboard(t *testing.T) {
	m := &menus{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 400, m.view)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("More") {
		t.Fatal("Tab did not focus the button")
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.HasText("Rename") {
		t.Fatal("Enter on the button did not open the menu")
	}
	tt.Key(0, ui.KeyEnter)
	if len(m.chosen) != 1 || m.chosen[0] != 0 {
		t.Fatalf("chose %v, want [0]: the first item highlighted", m.chosen)
	}
}

// A click chooses an item; a disabled one takes no click.
func TestMenuClick(t *testing.T) {
	m := &menus{}
	tt := uitest.New(t, uitest.Env{Dark: false, Locale: "en"}, 640, 400, m.view)
	tt.Click("More")
	tt.Click("Copy name")
	if len(m.chosen) != 0 {
		t.Fatalf("a disabled item was chosen: %v", m.chosen)
	}
	tt.Click("Rename")
	if len(m.chosen) != 1 || m.chosen[0] != 1 {
		t.Fatalf("chose %v, want [1]", m.chosen)
	}
}

// §9.16: a context menu opens where the secondary button clicks, and
// below its target for Shift+F10.
func TestContextMenu(t *testing.T) {
	m := &menus{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 400, m.view)
	r, ok := tt.Find("row")
	if !ok {
		t.Fatal("no row")
	}
	x, y := r.X+200, r.Y+20
	tt.RightClickAt(x, y)
	open, ok := tt.Find("Open")
	if !ok {
		t.Fatal("context menu not shown")
	}
	// The first row starts a little below and after the point clicked:
	// the panel's margin and padding.
	if open.X < x || open.X > x+16 || open.Y < y || open.Y > y+16 {
		t.Errorf("first item at %v, %v; want just after the click at %v, %v", open.X, open.Y, x, y)
	}
	tt.Click("Rename")
	if len(m.context) != 1 || m.context[0] != 1 {
		t.Fatalf("chose %v, want [1]", m.context)
	}

	// Elsewhere on the row while it shows: it opens again there.
	tt.RightClickAt(x, y)
	tt.RightClickAt(r.X+40, y)
	tt.Frame()
	open, ok = tt.Find("Open")
	if !ok || open.X > r.X+40+16 {
		t.Errorf("after a second secondary click: shown %v at %v, want at %v", ok, open.X, r.X+40)
	}
	tt.Key(0, ui.KeyEscape)

	tt.ClickAt(r.X+r.W-10, y) // focuses the row
	tt.Key(ui.Shift, ui.KeyF10)
	open, ok = tt.Find("Open")
	if !ok || open.Y < r.Y+r.H {
		t.Errorf("Shift+F10: shown %v at %v, want below the row's %v", ok, open.Y, r.Y+r.H)
	}
}

// The select chooses among its options and reports the change.
func TestSelect(t *testing.T) {
	m := &menus{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 640, 400, m.view)
	tt.Click("duration")
	if err := tt.Click("1 hour"); err != nil {
		t.Fatal(err)
	}
	if m.duration != 60 || m.changed == 0 {
		t.Fatalf("duration %d, changed %d; want 60 and a change", m.duration, m.changed)
	}
	if tt.HasText("10 minutes") {
		t.Error("list still shown after choosing")
	}
}

// The menu open, an item highlighted, and the select's list, in every
// mode and locale. With PHROURA_SHOTS set it saves menus-<env>.png and
// select-<env>.png.
func TestMenuShots(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			m := &menus{}
			tt := uitest.New(t, env, 520, 360, m.view)
			tt.Click("More")
			tt.Key(0, ui.KeyDown)
			if r, ok := tt.Find("Close session"); ok {
				tt.Move(r.X+r.W/2, r.Y+r.H/2)
			}
			tt.Frame()
			uitest.Save(t, tt, "menus-"+env.String())

			tt.Key(0, ui.KeyEscape)
			tt.Click("duration")
			uitest.Save(t, tt, "select-"+env.String())
		})
	}
}
