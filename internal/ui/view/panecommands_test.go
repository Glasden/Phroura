package view

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

const ctrlAlt = ui.Ctrl | ui.Alt

// paletteOf is what the palette offers in a window w×h of m, as it is laid out:
// it builds the window, for the sizes the questions ask of.
func paletteOf(t *testing.T, w, h int, m *Model) []string {
	t.Helper()
	var names []string
	uitest.New(t, en, w, h, func(c *ui.Context, tok *theme.Tokens) {
		Window(c, m)
		names = paletteNames(paletteItems(c, tok, m))
	}).Frame()
	return names
}

// The palette lists what the stacks can do now and nothing else (§9.9): a stack
// of one tab has nothing to split or tile, what would not fit is left out, and
// there is no next pane with one.
func TestPalettePaneCommands(t *testing.T) {
	tx := locales.In("en")
	right, down, tile := tx.PaletteSplitRight(), tx.PaletteSplitDown(), tx.PaletteTile()
	next, prev := tx.ShortcutFocusNextPane(), tx.ShortcutFocusPrevPane()
	all := []string{right, down, tile, next, prev}
	tabs := func(names ...string) func(m *Model) {
		return func(m *Model) { m.Mounted, m.Shown = names, names[0] }
	}
	for _, tc := range []struct {
		name string
		w, h int
		l    *panes.Layout
		edit func(m *Model)
		want []string
	}{
		{"one stack of two", 2560, 1392, nil, tabs("aa", "bb"), []string{right, down, tile}},
		{"one stack of one", 2560, 1392, nil, tabs("aa"), nil},
		{"no tabs", 2560, 1392, nil, nil, nil},
		{"no tmux", 2560, 1392, nil, func(m *Model) { tabs("aa", "bb")(m); m.NoTmux = true }, nil},
		{"start page", 2560, 1392, nil, func(m *Model) { tabs("aa", "bb")(m); m.Start = true }, nil},
		{"focus stack of two", 2560, 1392, columns(), nil, all},
		{"focus stack of one", 2560, 1392, sideBySide("aa", "bb"), nil, []string{next, prev}},
		// The focus is on the stack of one: the other stack's two tabs do not count.
		{"another stack of two", 2560, 1392, func() *panes.Layout {
			p := columns()
			p.SetFocus("s2")
			return p
		}(), nil, []string{next, prev}},
		{"no room beside", 1100, 1392, columns(), nil, []string{down, next, prev}},
		{"no room below", 2560, 500, columns(), nil, []string{right, tile, next, prev}},
		{"no room at all", 1100, 500, columns(), nil, []string{next, prev}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Model{}
			m.Panes.RightHidden = true
			if tc.l != nil {
				m.RestoreTabs(tc.l, tc.l.Members(), tc.l.FocusStack().Active)
			}
			if tc.edit != nil {
				tc.edit(m)
			}
			names := paletteOf(t, tc.w, tc.h, m)
			var got []string
			for _, c := range all {
				if slices.Contains(names, c) {
					got = append(got, c)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("listed %q, want %q (area %+v)", got, tc.want, m.paneArea)
			}
		})
	}
}

// runCommand opens the palette, types query and runs the best match.
func (e *stacksEnv) runCommand(query string) {
	e.t.Helper()
	e.Key(ctrlShift, ui.KeyP)
	e.Frame()
	e.Frame()
	runPalette(e.t, e.Tester, query)
	e.Frame()
	e.Frame()
	if e.m.palette.open {
		e.t.Fatalf("%s left the palette open", query)
	}
}

// What the palette does comes out with the keyboard in the terminal of the stack
// it left the focus on, past the palette giving the focus back to where it was.
func TestPalettePaneCommandsMoveTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	settled := func(e *stacksEnv, what, stack, session string) {
		t.Helper()
		for range 3 {
			e.Frame()
		}
		if e.m.FocusStackID() != stack || e.m.Shown != session {
			t.Fatalf("%s: focus stack %q showing %q, want %q showing %q", what, e.m.FocusStackID(), e.m.Shown, stack, session)
		}
		if !e.Focused("term " + session) {
			t.Fatalf("%s: the keyboard is not in %s's terminal", what, session)
		}
	}
	t.Run("panes", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, sideBySide("aa", "bb", "cc"))
		e.runCommand(tx.ShortcutFocusNextPane())
		settled(e, "next", e.m.StackIDOf("bb"), "bb")
		e.runCommand(tx.ShortcutFocusPrevPane())
		settled(e, "previous", "s1", "aa")
		// Round the end.
		e.runCommand(tx.ShortcutFocusPrevPane())
		settled(e, "previous again", e.m.StackIDOf("cc"), "cc")
	})
	t.Run("split", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, nil, func(m *Model) { m.Mounted, m.Shown = []string{"aa", "bb"}, "bb" })
		e.runCommand(tx.PaletteSplitRight())
		if e.m.Layout == nil || !slices.Equal(e.m.Layout.Stack(e.m.FocusStackID()).Members, []string{"bb"}) {
			t.Fatalf("no stack of bb: %+v", e.m.Layout)
		}
		settled(e, "split right", e.m.StackIDOf("bb"), "bb")
		if r := e.body("bb"); r.X <= e.body("aa").X {
			t.Fatalf("bb is not to the right of aa: %+v, %+v", r, e.body("aa"))
		}
	})
	t.Run("split down", func(t *testing.T) {
		p := columns() // aa and bb beside cc
		e := stacksWindow(t, 2560, 1392, p)
		e.runCommand(tx.PaletteSplitDown())
		settled(e, "split down", e.m.StackIDOf("aa"), "aa")
		if r := e.body("aa"); r.Y <= e.m.Layout.Place(e.m.paneArea, e.m.paneMetrics)["s1"].Y {
			t.Fatalf("aa is not below its stack: %+v", r)
		}
	})
	t.Run("tile", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, nil, func(m *Model) { m.Mounted, m.Shown = []string{"aa", "bb", "cc"}, "bb" })
		e.runCommand(tx.PaletteTile())
		if e.m.Layout == nil || len(e.m.Layout.Stacks()) != 3 {
			t.Fatalf("not tiled: %+v", e.m.Layout)
		}
		settled(e, "tile", e.m.StackIDOf("bb"), "bb")
	})
}

// openTabMenu opens the menu of the tab of session.
func (e *stacksEnv) openTabMenu(session string) {
	e.t.Helper()
	if err := e.RightClick(session); err != nil {
		e.t.Fatal(err)
	}
	e.Frame()
}

// A center tab's menu (§9.12): what does not apply is not there, what does not
// fit is there and does nothing, and what it does comes out as from the keys.
func TestCenterTabMenu(t *testing.T) {
	tx := locales.In("en")
	parts := []string{tx.PaneMenuSplitRight(), tx.PaneMenuSplitDown(), tx.PaneMenuTile()}
	lists := func(e *stacksEnv, want bool) {
		t.Helper()
		if !e.HasText(tx.PaneMenuClose()) {
			t.Fatalf("no close in %q", e.Texts())
		}
		for _, p := range parts {
			if e.HasText(p) != want {
				t.Fatalf("%s listed: %v, want %v: %q", p, !want, want, e.Texts())
			}
		}
	}
	// item is the menu's entry of that label, for whether it is disabled: a tester
	// sees the text either way.
	item := func(m *Model, session, label string) *widget.MenuItem {
		s := m.Layout.StackOf(session)
		for _, it := range m.centerTabMenu(tx, stackPane{id: s.ID, members: s.Members}) {
			if it.Label == label {
				return &it
			}
		}
		return nil
	}

	t.Run("one tab alone", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, nil, func(m *Model) { m.Mounted, m.Shown = []string{"aa"}, "aa" })
		e.openTabMenu("aa")
		lists(e, false)
	})
	t.Run("one tab beside others", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, columns())
		e.openTabMenu("cc")
		lists(e, false)
	})
	t.Run("no tmux", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, nil, func(m *Model) { m.Mounted, m.Shown, m.NoTmux = []string{"aa", "bb"}, "aa", true })
		e.openTabMenu("aa")
		lists(e, false)
	})
	t.Run("two tabs", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, columns())
		e.openTabMenu("bb")
		lists(e, true)
		for _, p := range parts {
			if it := item(e.m, "bb", p); it == nil || it.Disabled {
				t.Fatalf("%s: %+v", p, it)
			}
		}
	})
	t.Run("what does not fit does nothing", func(t *testing.T) {
		e := stacksWindow(t, 1100, 500, columns())
		e.openTabMenu("aa")
		lists(e, true)
		before := e.m.Layout.Clone()
		for _, p := range parts {
			if it := item(e.m, "aa", p); it == nil || !it.Disabled {
				t.Fatalf("%s: %+v", p, it)
			}
			if err := e.Click(p); err != nil {
				t.Fatal(err)
			}
			e.Frame()
			if !panes.Equal(e.m.Layout, before) {
				t.Fatalf("%s changed the tree: %+v", p, e.m.Layout)
			}
		}
	})
	t.Run("only the edge that does not fit", func(t *testing.T) {
		e := stacksWindow(t, 1100, 1392, columns())
		if item(e.m, "aa", tx.PaneMenuSplitRight()).Disabled == false || item(e.m, "aa", tx.PaneMenuSplitDown()).Disabled == true {
			t.Fatalf("right %+v, down %+v", item(e.m, "aa", tx.PaneMenuSplitRight()), item(e.m, "aa", tx.PaneMenuSplitDown()))
		}
	})
	t.Run("split a tab not shown", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, nil, func(m *Model) { m.Mounted, m.Shown = []string{"aa", "bb"}, "aa" })
		e.openTabMenu("bb")
		if err := e.Click(tx.PaneMenuSplitRight()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.Frame()
		if e.m.Layout == nil || e.m.Shown != "bb" || !e.Focused("term bb") || e.body("bb").X <= e.body("aa").X {
			t.Fatalf("shown %q, focused %v, layout %+v", e.m.Shown, e.Focused("term bb"), e.m.Layout)
		}
	})
	t.Run("split down from another stack", func(t *testing.T) {
		p := columns()
		p.Open("dd")
		p.Move("dd", "s2", 1)
		p.Activate("s2", "cc")
		p.SetFocus("s1")
		e := stacksWindow(t, 2560, 1392, p)
		e.openTabMenu("dd")
		if err := e.Click(tx.PaneMenuSplitDown()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.Frame()
		if e.m.Layout == nil || e.m.Shown != "dd" || !e.Focused("term dd") || e.body("dd").Y <= e.body("cc").Y {
			t.Fatalf("shown %q, focused %v, layout %+v", e.m.Shown, e.Focused("term dd"), e.m.Layout)
		}
	})
	// Looking at another stack's menu is not going there: put away, it leaves the
	// focus and the keyboard where they were.
	t.Run("a menu put away in another stack", func(t *testing.T) {
		p := columns()
		p.Open("dd")
		p.Move("dd", "s2", 1)
		p.Activate("s2", "cc")
		p.SetFocus("s1")
		e := stacksWindow(t, 2560, 1392, p)
		e.openTabMenu("dd")
		e.Key(0, ui.KeyEscape)
		e.Frame()
		e.Frame()
		if e.m.Layout.Focus != "s1" || e.m.Shown != "bb" || !e.Focused("term bb") {
			t.Fatalf("focus %s, shown %q, in its terminal %v", e.m.Layout.Focus, e.m.Shown, e.Focused("term bb"))
		}
	})
	t.Run("tile", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, nil, func(m *Model) { m.Mounted, m.Shown = []string{"aa", "bb"}, "aa" })
		e.openTabMenu("bb")
		if err := e.Click(tx.PaneMenuTile()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.Frame()
		if e.m.Layout == nil || len(e.m.Layout.Stacks()) != 2 || !e.Focused("term "+e.m.Shown) {
			t.Fatalf("shown %q, layout %+v", e.m.Shown, e.m.Layout)
		}
	})
	t.Run("close", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, columns())
		e.openTabMenu("bb")
		if err := e.Click(tx.PaneMenuClose()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		if slices.Contains(e.m.Mounted, "bb") || len(e.did) != 1 || e.did[0].Kind != DoDetach || e.did[0].Session != "bb" {
			t.Fatalf("mounted %q, did %+v", e.m.Mounted, e.did)
		}
	})
}

// The two keys go round the stacks, with the keyboard; a key changed is the key.
// None of it holds where they should not be in the way.
func TestPaneShortcuts(t *testing.T) {
	press := func(e *stacksEnv, k KeyCombo, session string) {
		t.Helper()
		e.Key(k.Mods, k.Key)
		e.Frame()
		if e.m.Shown != session || !e.Focused("term "+session) {
			t.Fatalf("after %s: shown %q, keyboard in its terminal %v, want %s", k, e.m.Shown, e.Focused("term "+e.m.Shown), session)
		}
	}
	next, prev := KeyCombo{ctrlAlt, ui.KeyRight}, KeyCombo{ctrlAlt, ui.KeyLeft}

	t.Run("round the stacks", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, sideBySide("aa", "bb", "cc"))
		for _, session := range []string{"bb", "cc", "aa"} {
			press(e, next, session)
		}
		for _, session := range []string{"cc", "bb", "aa"} {
			press(e, prev, session)
		}
	})
	t.Run("the key set", func(t *testing.T) {
		other := KeyCombo{ctrlAlt, ui.KeyN}
		e := stacksWindow(t, 2560, 1392, sideBySide("aa", "bb"), func(m *Model) {
			m.Settings.Shortcuts = with(DefaultShortcuts(), ActionFocusNextPane, other)
		})
		press(e, next, "aa")
		press(e, other, "bb")
	})
	t.Run("not on the settings page", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, sideBySide("aa", "bb"))
		e.m.Page = PageSettings
		e.Frame()
		e.Key(next.Mods, next.Key)
		e.Frame()
		if e.m.Layout.Focus != "s1" {
			t.Fatalf("focus %s", e.m.Layout.Focus)
		}
	})
	t.Run("not while recording", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, sideBySide("aa", "bb"))
		e.m.Settings.recording = ShortcutBrowse
		e.Frame()
		e.Key(next.Mods, next.Key)
		e.Frame()
		if e.m.Layout.Focus != "s1" {
			t.Fatalf("focus %s", e.m.Layout.Focus)
		}
	})
	// A stack with no terminal takes the keyboard all the same: left behind, it
	// would type into the terminal of the stack the focus left.
	t.Run("a stack with no terminal", func(t *testing.T) {
		tx := locales.In("en")
		for _, tc := range []struct {
			name, button string
			edit         func(m *Model)
		}{
			{"ended", tx.TerminalReopen(), func(m *Model) { m.Ended = map[string]bool{"bb": true} }},
			{"no slot", tx.TerminalNoSlotRetry(), func(m *Model) { m.NoSlot = map[string]bool{"bb": true} }},
		} {
			e := stacksWindow(t, 2560, 1392, sideBySide("aa", "bb"), tc.edit)
			if !e.Focused("term aa") {
				t.Fatalf("%s: the keyboard moved as the window opened", tc.name)
			}
			e.Key(next.Mods, next.Key)
			e.Frame()
			if e.m.Layout.Focus != "s2" || e.Focused("term aa") || !e.Focused(tc.button) {
				t.Fatalf("%s: focus %s, left in aa's terminal %v, on the button %v", tc.name, e.m.Layout.Focus, e.Focused("term aa"), e.Focused(tc.button))
			}
			e.Key(next.Mods, next.Key)
			e.Frame()
			if e.m.Layout.Focus != "s1" || !e.Focused("term aa") {
				t.Fatalf("%s: back, focus %s, in aa's terminal %v", tc.name, e.m.Layout.Focus, e.Focused("term aa"))
			}
		}
	})
	// With one stack they are nothing of the window's: the terminal gets them, as
	// it does not beside other stacks.
	for _, tc := range []struct {
		name   string
		l      *panes.Layout
		to     int
		forTab string
	}{
		{"one stack", nil, 1, "aa"},
		{"stacks", sideBySide("aa", "bb"), 0, "aa"},
	} {
		t.Run("the terminal's with "+tc.name, func(t *testing.T) {
			keys := 0
			e := stacksWindow(t, 2560, 1392, tc.l, func(m *Model) {
				if m.Layout == nil {
					m.Mounted, m.Shown = []string{"aa"}, "aa"
				}
				draw := m.Terminal
				m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
					return draw(c, slot, session).HandleInput(func(ev ui.InputEvent) bool {
						if ev.Kind == ui.InputKeyDown && ev.Mods == next.Mods && ev.Key == next.Key {
							keys++
							return true
						}
						return false
					})
				}
			})
			if !e.Focused("term " + tc.forTab) {
				t.Fatal("the terminal has not the keyboard")
			}
			e.Key(next.Mods, next.Key)
			e.Frame()
			if keys != tc.to {
				t.Fatalf("the terminal saw the key %d times, want %d", keys, tc.to)
			}
		})
	}
}

// The new defaults obey what any shortcut does (§9.17), and what stands in their
// way goes by the same rules.
func TestPaneShortcutRules(t *testing.T) {
	def := DefaultShortcuts()
	next, prev := KeyCombo{ctrlAlt, ui.KeyRight}, KeyCombo{ctrlAlt, ui.KeyLeft}
	if def[ActionFocusNextPane] != next || def[ActionFocusPrevPane] != prev {
		t.Fatalf("defaults: %v, %v", def[ActionFocusNextPane], def[ActionFocusPrevPane])
	}
	seen := map[KeyCombo]string{}
	for _, a := range ShortcutActions {
		k, ok := def[a]
		if !ok {
			t.Fatalf("%s has no default", a)
		}
		if !k.usable() || k.reserved() != reservedNone {
			t.Errorf("%s: %s is refused", a, k)
		}
		if other, dup := seen[k]; dup {
			t.Errorf("%s has %s's key", a, other)
		}
		seen[k] = a
		if got, ok := ParseKeyCombo(k.String()); !ok || got != k {
			t.Errorf("%s: %s does not read back: %v", a, k, got)
		}
	}
	if !mapsEqual(NormalizeShortcuts(def), def) {
		t.Fatal("the defaults do not stand as they are")
	}
	if got := shortcutName(locales.In("en"), ActionFocusNextPane); got == ActionFocusNextPane {
		t.Fatal("the action has no name")
	}

	// A file from before they existed that gave the key to something else: the
	// user's key goes, as of any two actions with one key.
	if got := NormalizeShortcuts(map[string]KeyCombo{ShortcutBrowse: next}); !mapsEqual(got, def) {
		t.Fatalf("the user's key stayed: %v", got)
	}
	// Set apart or swapped, each is the user's.
	ca := KeyCombo{ctrlAlt, ui.KeyN}
	if got := NormalizeShortcuts(map[string]KeyCombo{ActionFocusNextPane: ca}); got[ActionFocusNextPane] != ca {
		t.Fatalf("a key of its own: %v", got)
	}
	if got := NormalizeShortcuts(map[string]KeyCombo{ActionFocusNextPane: prev, ActionFocusPrevPane: next}); got[ActionFocusNextPane] != prev || got[ActionFocusPrevPane] != next {
		t.Fatalf("swapped: %v", got)
	}
	for _, k := range []KeyCombo{{ui.Ctrl, ui.KeyRight}, {ui.Alt, ui.KeyRight}, {0, ui.KeyRight}} {
		if got := NormalizeShortcuts(map[string]KeyCombo{ActionFocusNextPane: k}); got[ActionFocusNextPane] != next {
			t.Errorf("%s stood: %v", k, got)
		}
	}

	s := &Settings{Shortcuts: DefaultShortcuts(), recording: ShortcutBrowse}
	record(s, ShortcutBrowse, next)
	if s.recordNote.reason != noteTaken || s.recordNote.other != ActionFocusNextPane || s.ShortcutFor(ShortcutBrowse) != def[ShortcutBrowse] {
		t.Fatalf("another action took the key: %+v", s.recordNote)
	}
	s = &Settings{Shortcuts: DefaultShortcuts(), recording: ActionFocusPrevPane}
	record(s, ActionFocusPrevPane, def[ShortcutPalette])
	if s.recordNote.reason != noteTaken || s.recordNote.other != ShortcutPalette || s.ShortcutFor(ActionFocusPrevPane) != prev {
		t.Fatalf("it took another's key: %+v", s.recordNote)
	}
	record(s, ActionFocusPrevPane, KeyCombo{ui.Ctrl, ui.KeyLeft})
	if s.recordNote.reason != noteUnusable {
		t.Fatalf("readline's key: %+v", s.recordNote)
	}
	record(s, ActionFocusPrevPane, ca)
	if s.ShortcutFor(ActionFocusPrevPane) != ca || s.recording != "" {
		t.Fatalf("not recorded: %v", s.ShortcutFor(ActionFocusPrevPane))
	}
}

// The switch stands on the General page, off, and works.
func TestAutoCollapseSwitch(t *testing.T) {
	tx := locales.In("en")
	e := stacksWindow(t, 1440, 900, nil, func(m *Model) { m.Page, m.Settings.Group = PageSettings, setGeneral })
	if !e.HasText(tx.SettingsLayoutTitle()) || !e.HasText(tx.SettingsAutoCollapseRightNote(autoCollapseCols)) || e.m.Settings.AutoCollapseRight {
		t.Fatalf("on %v in %q", e.m.Settings.AutoCollapseRight, e.Texts())
	}
	// By the keys: the row's text comes first under this name, and takes no click.
	for i := 0; !e.Focused(tx.SettingsAutoCollapseRight()); i++ {
		if i == 60 {
			t.Fatal("Tab does not come to the switch")
		}
		e.Key(0, ui.KeyTab)
		e.Frame()
	}
	e.Key(0, ui.KeySpace)
	e.Frame()
	if !e.m.Settings.AutoCollapseRight {
		t.Fatal("the switch did not turn it on")
	}
}

// evenColumns is a row of stacks of one width with a session each, s1, s2 and so
// on: what tiling makes, and what splitting does not, as that halves a stack.
func evenColumns(names ...string) *panes.Layout {
	var row func(i int) *panes.Node
	row = func(i int) *panes.Node {
		leaf := &panes.Node{Stack: &panes.Stack{ID: "s" + string(rune('1'+i)), Members: []string{names[i]}, Active: names[i]}}
		if i == len(names)-1 {
			return leaf
		}
		return &panes.Node{Dir: panes.Row, Ratio: 1 / float32(len(names)-i), A: leaf, B: row(i + 1)}
	}
	return &panes.Layout{Root: row(0), Focus: "s1"}
}

// rightOpen is a stacks window with the right island showing and the setting on,
// as wide as ADR-0015's table is at zoom, with the terminal font it was measured
// in: at 125% the same window is smaller in the view's DIPs.
func rightOpen(t *testing.T, w int, zoom float32, on bool, tabs []string, l *panes.Layout) *stacksEnv {
	t.Helper()
	e := stacksWindow(t, w, 1392, l, func(m *Model) {
		if l == nil {
			m.Mounted, m.Shown = tabs, tabs[0]
		}
		m.Panes.RightHidden = false
		m.Settings.AutoCollapseRight = on
		m.TermFont = TerminalFont{Family: theme.MonoFamily, Size: 13, LineHeight: 1.2}
	})
	if zoom != 1 {
		e.SetZoom(zoom)
	}
	// The device scale comes from the painter, a paint later.
	e.Image()
	e.Frame()
	e.Image()
	e.Frame()
	return e
}

// cols is how wide a stack's terminal comes out, by the formula the terminal
// plugin is held to (TestStackGridMatchesTerminalView).
func (e *stacksEnv) cols(session string) int {
	e.t.Helper()
	cols, _, ok := e.m.GridOf(session)
	if !ok {
		e.t.Fatalf("no grid for %s", session)
	}
	return cols
}

// fromMenu chooses label on the menu of session's tab.
func (e *stacksEnv) fromMenu(session, label string) {
	e.t.Helper()
	e.openTabMenu(session)
	if err := e.Click(label); err != nil {
		e.t.Fatal(err)
	}
	e.Frame()
	e.Frame()
}

// dropRightOf drags session's tab to the right edge of of's terminal.
func (e *stacksEnv) dropRightOf(session, of string) {
	e.t.Helper()
	e.hand(session)
	b := e.body(of)
	e.dropAt(b.X+b.W*.9, b.Y+b.H/2)
	e.Frame()
	e.Frame()
}

// ADR-0015's numbers, on a window 2560 wide. The even three columns at 100% and
// the two at 125% are where the right island gives way; the table's other sizes
// stay where they are, as none or not all come to 80 by hiding it. The columns
// are the table's, but for the one its 75 being 76 here: the spike's center was
// a few DIPs narrower, and 76 is where this window's falls exactly.
func TestAutoCollapseNumbers(t *testing.T) {
	tx := locales.In("en")
	closeFirst := func(e *stacksEnv) { e.fromMenu("aa", tx.PaneMenuClose()) }
	tile := func(e *stacksEnv) { e.fromMenu("aa", tx.PaneMenuTile()) }
	drop := func(e *stacksEnv) { e.dropRightOf("bb", "aa") }
	for _, tc := range []struct {
		name      string
		zoom      float32
		tabs      []string
		l         *panes.Layout
		do        func(e *stacksEnv)
		reads     string
		open      [2]int // at least and at most, with the island showing
		hidden    [2]int // and with it hidden
		collapses bool
	}{
		{name: "three even columns at 100%, a stack closed", zoom: 1, l: evenColumns("aa", "bb", "cc", "dd"), do: closeFirst, reads: "bb",
			open: [2]int{70, 70}, hidden: [2]int{90, 91}, collapses: true},
		{name: "three even columns at 100%, tiled", zoom: 1, tabs: []string{"aa", "bb", "cc", "dd", "ee", "ff"}, do: tile, reads: "aa",
			open: [2]int{70, 70}, hidden: [2]int{90, 91}, collapses: true},
		{name: "two columns at 125%, a split landed", zoom: 1.25, tabs: []string{"aa", "bb"}, do: drop, reads: "aa",
			open: [2]int{75, 76}, hidden: [2]int{107, 107}, collapses: true},
		{name: "a grid of two by two at 125%, tiled", zoom: 1.25, tabs: []string{"aa", "bb", "cc", "dd"}, do: tile, reads: "aa",
			open: [2]int{75, 76}, hidden: [2]int{107, 107}, collapses: true},
		{name: "two columns at 100%, wide enough already", zoom: 1, tabs: []string{"aa", "bb"}, do: drop, reads: "aa",
			open: [2]int{107, 108}, hidden: [2]int{139, 139}},
		{name: "four even columns at 100%, not wide enough even so", zoom: 1, l: evenColumns("aa", "bb", "cc", "dd", "ee"), do: closeFirst, reads: "bb",
			open: [2]int{51, 51}, hidden: [2]int{67, 67}},
		{name: "three even columns at 125%, not wide enough even so", zoom: 1.25, l: evenColumns("aa", "bb", "cc", "dd"), do: closeFirst, reads: "bb",
			open: [2]int{48, 49}, hidden: [2]int{69, 70}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			within := func(what string, got int, r [2]int) {
				t.Helper()
				if got < r[0] || got > r[1] {
					t.Fatalf("%s: %d columns, want %d to %d", what, got, r[0], r[1])
				}
			}
			off := rightOpen(t, 2560, tc.zoom, false, tc.tabs, tc.l.Clone())
			tc.do(off)
			if off.m.Panes.RightHidden {
				t.Fatal("hidden with the setting off")
			}
			within("the island showing", off.cols(tc.reads), tc.open)

			on := rightOpen(t, 2560, tc.zoom, true, tc.tabs, tc.l.Clone())
			tc.do(on)
			if on.m.Panes.RightHidden != tc.collapses || on.m.autoCollapsed != tc.collapses {
				t.Fatalf("hidden %v, marked %v, want %v; %d columns", on.m.Panes.RightHidden, on.m.autoCollapsed, tc.collapses, on.cols(tc.reads))
			}
			on.m.Panes.RightHidden = true
			on.Frame()
			within("the island hidden", on.cols(tc.reads), tc.hidden)
		})
	}
}

// Rule 2: what does not fit with the island as it is, is refused, though hiding
// the island would make the room. ADR-0015's case: at 125%, four columns with the
// island showing would be 35 wide, and 51 with it hidden.
func TestAutoCollapseFloorComesFirst(t *testing.T) {
	tx := locales.In("en")
	p := evenColumns("aa", "bb", "cc")
	p.Open("dd") // into the first
	p.Activate("s1", "aa")
	e := rightOpen(t, 2560, 1.25, true, nil, p)
	before := e.m.Layout.Clone()
	e.openTabMenu("dd")
	if err := e.Click(tx.PaneMenuSplitRight()); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	if e.m.SplitShown(panes.Right) || e.m.userSplit("dd", "s1", panes.Right) {
		t.Fatal("it split")
	}
	e.Frame()
	e.Frame()
	if !panes.Equal(e.m.Layout, before) || e.m.Panes.RightHidden || e.m.autoCollapsed {
		t.Fatalf("hidden %v, marked %v, tree %+v", e.m.Panes.RightHidden, e.m.autoCollapsed, e.m.Layout)
	}
	// And with the island hidden it fits: this was the floor speaking.
	e.m.Panes.RightHidden = true
	e.Frame()
	if !e.m.CanSplitTab("dd", "s1", panes.Right) {
		t.Fatal("no room even with the island hidden")
	}
}

// Rule 4: shown again, the island stays until the tree changes form, and the
// marker goes.
func TestAutoCollapseOnlyOncePerShape(t *testing.T) {
	tx := locales.In("en")
	e := rightOpen(t, 2560, 1, true, nil, evenColumns("aa", "bb", "cc", "dd"))
	e.fromMenu("aa", tx.PaneMenuClose())
	shape := e.m.Layout.Shape()
	if !e.m.Panes.RightHidden || !e.m.autoCollapsed {
		t.Fatal("it did not hide")
	}
	// Hiding it was the window's doing; the user shows it again.
	e.Key(ctrlShift, ui.KeyJ)
	e.Frame()
	if e.m.Panes.RightHidden || e.m.autoCollapsed || e.m.keptShape != shape {
		t.Fatalf("hidden %v, marked %v, kept %q, want %q", e.m.Panes.RightHidden, e.m.autoCollapsed, e.m.keptShape, shape)
	}

	// dd to the right of its neighbor: its own stack goes, one comes in its place:
	// the same form, as narrow as before.
	e.dropRightOf("dd", "cc")
	if e.m.Layout.Shape() != shape || e.cols("bb") >= autoCollapseCols {
		t.Fatalf("form %q, %d columns", e.m.Layout.Shape(), e.cols("bb"))
	}
	if e.m.Panes.RightHidden || e.m.autoCollapsed {
		t.Fatal("it hid again in the same form")
	}

	// Another form lets it go again: bb's stack parts, top and bottom.
	e.m.ShowTab("ee")
	e.m.MoveTab("ee", e.m.StackIDOf("bb"), 1)
	e.Frame()
	if e.m.Panes.RightHidden {
		t.Fatal("a tab coming to a stack weighed the island")
	}
	e.fromMenu("ee", tx.PaneMenuSplitDown())
	if e.m.Layout.Shape() == shape || !e.m.Panes.RightHidden || !e.m.autoCollapsed || e.m.keptShape != "" {
		t.Fatalf("form %q, hidden %v, marked %v, kept %q", e.m.Layout.Shape(), e.m.Panes.RightHidden, e.m.autoCollapsed, e.m.keptShape)
	}
}

// What the marker goes by: the user hiding the island, or a form that changed
// behind the user's back, leave no memory to hold the next time up.
func TestAutoCollapseMarkers(t *testing.T) {
	tx := locales.In("en")
	t.Run("the user hid it", func(t *testing.T) {
		e := rightOpen(t, 2560, 1, true, nil, evenColumns("aa", "bb", "cc", "dd"))
		e.Key(ctrlShift, ui.KeyJ)
		e.Frame()
		e.fromMenu("aa", tx.PaneMenuClose())
		if !e.m.Panes.RightHidden || e.m.autoCollapsed {
			t.Fatalf("hidden %v, marked %v", e.m.Panes.RightHidden, e.m.autoCollapsed)
		}
		e.Key(ctrlShift, ui.KeyJ)
		e.Frame()
		if e.m.keptShape != "" {
			t.Fatalf("kept %q though nothing hid it by itself", e.m.keptShape)
		}
	})
	t.Run("back to one stack", func(t *testing.T) {
		e := rightOpen(t, 2560, 1, true, nil, evenColumns("aa", "bb", "cc", "dd"))
		e.fromMenu("aa", tx.PaneMenuClose())
		e.fromMenu("bb", tx.PaneMenuClose())
		e.fromMenu("cc", tx.PaneMenuClose())
		if e.m.Layout != nil || !e.m.autoCollapsed {
			t.Fatalf("layout %+v, marked %v", e.m.Layout, e.m.autoCollapsed)
		}
		e.Key(ctrlShift, ui.KeyJ)
		e.Frame()
		if e.m.autoCollapsed || e.m.keptShape != "" {
			t.Fatalf("marked %v, kept %q", e.m.autoCollapsed, e.m.keptShape)
		}
	})
}

// Rule 1: only the user's splits, tiles and stacks closed weigh the island. These
// would hide it if they did.
func TestAutoCollapseOnlyAfterThoseActions(t *testing.T) {
	tx := locales.In("en")
	stays := func(t *testing.T, e *stacksEnv, what string) {
		t.Helper()
		e.Frame()
		e.Frame()
		if e.m.Panes.RightHidden || e.m.autoCollapsed {
			t.Fatalf("%s hid the island", what)
		}
	}
	t.Run("the window getting smaller", func(t *testing.T) {
		e := rightOpen(t, 3360, 1, true, nil, evenColumns("aa", "bb", "cc"))
		if got := e.cols("aa"); got < autoCollapseCols {
			t.Fatalf("too narrow to start with: %d", got)
		}
		e.SetSize(2560, 1392)
		e.Frame()
		if got := e.cols("aa"); got >= autoCollapseCols {
			t.Fatalf("the test needs it under: %d", got)
		}
		stays(t, e, "a smaller window")
	})
	t.Run("a gap dragged", func(t *testing.T) {
		e := rightOpen(t, 3360, 1, true, nil, evenColumns("aa", "bb", "cc"))
		a, b := e.body("aa"), e.body("bb")
		x, y := (a.X+a.W+b.X)/2, a.Y+a.H/2
		e.Move(x, y)
		e.Press(x, y)
		e.Move(x-400, y)
		e.Release(x-400, y)
		e.Frame()
		if got := e.cols("aa"); got >= autoCollapseCols {
			t.Fatalf("the test needs it under: %d", got)
		}
		stays(t, e, "a gap dragged")
	})
	t.Run("a session going, as the app closes it", func(t *testing.T) {
		e := rightOpen(t, 2560, 1, true, nil, evenColumns("aa", "bb", "cc", "dd"))
		e.m.CloseTab("aa")
		stays(t, e, "a session going")
	})
	t.Run("the app's opening a session and restoring a tree", func(t *testing.T) {
		e := rightOpen(t, 2560, 1, true, nil, evenColumns("aa", "bb", "cc"))
		e.m.ShowTab("dd")
		stays(t, e, "a session coming")
		l := e.m.Layout.Clone()
		e.m.RestoreTabs(l, l.Members(), e.m.Shown)
		stays(t, e, "a restored tree")
	})
	t.Run("a tab closed, its stack staying", func(t *testing.T) {
		p := evenColumns("aa", "bb", "cc")
		p.Open("dd") // into the first
		e := rightOpen(t, 2560, 1, true, nil, p)
		e.fromMenu("dd", tx.PaneMenuClose())
		stays(t, e, "a tab closed")
	})
	t.Run("a tab moved, its stack staying", func(t *testing.T) {
		p := evenColumns("aa", "bb", "cc")
		p.Open("dd") // into the first
		e := rightOpen(t, 2560, 1, true, nil, p)
		e.hand("dd")
		b := e.body("bb")
		e.dropAt(b.X+b.W/2, b.Y+b.H/2)
		if e.m.StackIDOf("dd") != e.m.StackIDOf("bb") {
			t.Fatalf("dd is in %s", e.m.StackIDOf("dd"))
		}
		stays(t, e, "a tab moved")
	})
	t.Run("the setting off", func(t *testing.T) {
		e := rightOpen(t, 2560, 1, false, nil, evenColumns("aa", "bb", "cc", "dd"))
		e.fromMenu("aa", tx.PaneMenuClose())
		stays(t, e, "closing with the setting off")
	})
}

// Moving a stack's only tab away closes the stack, and the same room comes of it
// as of closing the tab.
func TestAutoCollapseAsAStackEmpties(t *testing.T) {
	e := rightOpen(t, 2560, 1, true, nil, evenColumns("aa", "bb", "cc", "dd"))
	e.hand("aa")
	b := e.body("bb")
	e.dropAt(b.X+b.W/2, b.Y+b.H/2)
	e.Frame()
	e.Frame()
	if len(e.m.Layout.Stacks()) != 3 || !e.m.Panes.RightHidden || !e.m.autoCollapsed {
		t.Fatalf("%d stacks, hidden %v, marked %v", len(e.m.Layout.Stacks()), e.m.Panes.RightHidden, e.m.autoCollapsed)
	}
}

// Hiding the island comes with the change that asked for it: no frame builds the
// new tree with the island still there. A terminal laid out so would redraw twice
// (§2.2), for the tree and then for the island.
func TestAutoCollapseResizesOnce(t *testing.T) {
	tx := locales.In("en")
	e := rightOpen(t, 2560, 1, true, nil, evenColumns("aa", "bb", "cc", "dd"))
	var widths []float32
	draw := e.m.Terminal
	e.m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
		if session == "bb" {
			w := e.m.Layout.Place(e.m.paneArea, e.m.paneMetrics)[e.m.StackIDOf("bb")].W
			if len(widths) == 0 || widths[len(widths)-1] != w {
				widths = append(widths, w)
			}
		}
		return draw(c, slot, session)
	}
	e.fromMenu("aa", tx.PaneMenuClose())
	if !e.m.Panes.RightHidden || len(widths) != 2 {
		t.Fatalf("hidden %v, the stack built at the widths %v, want the old and the new", e.m.Panes.RightHidden, widths)
	}
}

// The first split, from a window with no tree: the right island gives way as the
// tree is made, and the palette's and the menu's splits do as the drop does.
func TestAutoCollapseFromEveryEntry(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name string
		do   func(e *stacksEnv)
	}{
		{"a drop", func(e *stacksEnv) { e.dropRightOf("bb", "aa") }},
		{"the menu", func(e *stacksEnv) { e.fromMenu("bb", tx.PaneMenuSplitRight()) }},
		{"the palette's split", func(e *stacksEnv) { e.runCommand(tx.PaletteSplitRight()) }},
		{"the palette's tile", func(e *stacksEnv) { e.runCommand(tx.PaletteTile()) }},
		{"the menu's tile", func(e *stacksEnv) { e.fromMenu("bb", tx.PaneMenuTile()) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := rightOpen(t, 2560, 1.25, true, []string{"aa", "bb"}, nil)
			tc.do(e)
			e.Frame()
			if e.m.Layout == nil || !e.m.Panes.RightHidden || !e.m.autoCollapsed {
				t.Fatalf("tree %+v, hidden %v, marked %v", e.m.Layout, e.m.Panes.RightHidden, e.m.autoCollapsed)
			}
			if !e.Focused("term " + e.m.Shown) {
				t.Fatalf("the keyboard is not in %s's terminal", e.m.Shown)
			}
		})
	}
	t.Run("the button on the bar", func(t *testing.T) {
		// aa and bb over cc: spread, aa and bb are half as wide as the window has
		// room for, as at the table's two columns.
		p := panes.New([]string{"aa", "bb", "cc"}, "aa")
		p.Split("cc", "s1", panes.Bottom)
		p.SetFocus("s1")
		e := rightOpen(t, 2560, 1.25, true, nil, p)
		if err := e.Click(tx.PaneTile()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.Frame()
		if len(e.m.Layout.Stacks()) != 3 || !e.m.Panes.RightHidden || !e.m.autoCollapsed {
			t.Fatalf("%d stacks, hidden %v, marked %v", len(e.m.Layout.Stacks()), e.m.Panes.RightHidden, e.m.autoCollapsed)
		}
	})
}
