package view

import (
	"fmt"
	"net"
	"slices"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

func paneModel() *Model {
	m := &Model{Mounted: []string{"a", "b", "c", "d"}, Shown: "b"}
	m.win().paneArea = panes.Rect{W: 2000, H: 1000}
	m.win().paneMetrics = panes.Metrics{CellW: 8, CellH: 21, Scale: 1, Bar: 32, Gap: 8}
	return m
}

func TestPaneLegacyTabs(t *testing.T) {
	m := paneModel()
	m.ShowTab("a")
	m.ShowTab("new")
	if m.Shown != "new" || !slices.Equal(m.Mounted, []string{"a", "b", "c", "d", "new"}) {
		t.Fatal(m)
	}
	m.ActivateTab("", "b")
	m.ReorderTab("", 0, len(m.Mounted))
	if m.Shown != "b" || !slices.Equal(m.Mounted, []string{"b", "c", "d", "new", "a"}) {
		t.Fatal(m)
	}
	m.CloseTab("b")
	if m.Shown != "new" {
		t.Fatal("close did not go back to the tab shown before it")
	}
	m.ActivateTab("", "a")
	m.CloseTab("a")
	if m.Shown != "new" {
		t.Fatal("last tab did not go back to the tab shown before it")
	}
	m.CloseTab("d")
	m.RenameTab("new", "renamed")
	if m.Layout != nil || m.Shown != "renamed" || !slices.Equal(m.AttachOrder(), []string{"renamed", "c"}) {
		t.Fatal(m)
	}
	m.CloseTab("c")
	m.CloseTab("renamed")
	if m.Shown != "" || m.VisibleSessions() != nil {
		t.Fatal("last tab stayed visible")
	}
}

func TestPaneModelMutations(t *testing.T) {
	m := paneModel()
	if !m.SplitTab("c", "", panes.Right) {
		t.Fatal("split failed")
	}
	right, left := m.StackIDOf("c"), m.StackIDOf("a")
	if right == left || m.Shown != "c" || !slices.Equal(m.Mounted, m.Layout.Members()) {
		t.Fatal(m)
	}
	m.ShowTab("a")
	if m.Layout.Focus != left || m.Shown != "a" {
		t.Fatal("show did not activate its own stack")
	}
	m.ShowTab("new")
	if m.StackIDOf("new") != left {
		t.Fatal("new tab missed the focused stack")
	}
	m.ActivateTab(right, "c")
	m.MoveTab("b", right, 0)
	m.ReorderTab(right, 0, 2)
	if !slices.Equal(m.Layout.Stack(right).Members, []string{"c", "b"}) || m.Shown != "b" {
		t.Fatal(m)
	}
	m.CloseTab("b")
	if m.Shown != "c" {
		t.Fatal("close chose a neighbour from another stack")
	}
	m.FocusStack(left)
	if m.Shown != "new" {
		t.Fatal("focus lost the stack's active tab")
	}
	m.CloseTab("c")
	if m.Layout != nil || m.Shown != "new" || !slices.Equal(m.Mounted, []string{"a", "d", "new"}) {
		t.Fatal("single stack did not collapse")
	}
}

func TestPaneSplitIsAtomic(t *testing.T) {
	m := paneModel()
	m.win().paneArea.W = 100
	before := slices.Clone(m.Mounted)
	if m.SplitTab("a", "", panes.Left) || m.Layout != nil || !slices.Equal(before, m.Mounted) || m.Shown != "b" {
		t.Fatal("failed operation changed the single stack")
	}
	m.win().paneArea.W = 2000
	if m.SplitTab("missing", "", panes.Left) || m.Layout != nil {
		t.Fatal("invalid split changed state")
	}
	if !m.SplitTab("a", "", panes.Left) {
		t.Fatal("no split")
	}
	saved := m.Layout.Clone()
	m.win().paneArea.W = 100
	if m.SplitTab("a", m.StackIDOf("b"), panes.Left) || !panes.Equal(saved, m.Layout) {
		t.Fatal("failed split changed the tree")
	}
	m.NoTmux = true
	if m.SetStackView(m.StackIDOf("a"), panes.ViewOverview) || m.SplitTab("a", m.StackIDOf("b"), panes.Right) {
		t.Fatal("plain shell split")
	}
}

func TestPaneRestoreAndAttachOrder(t *testing.T) {
	l := panes.New([]string{"a", "b", "c", "d"}, "b")
	l.Split("c", "s1", panes.Right)
	l.Activate("s1", "b")
	m := &Model{}
	m.RestoreTabs(l, []string{"a", "b", "c", "d"}, "b")
	if !slices.Equal(m.AttachOrder(), []string{"b", "c", "a", "d"}) {
		t.Fatal(m.AttachOrder())
	}
	m.RenameTab("b", "\x00rename:b")
	m.RenameTab("c", "b")
	m.RenameTab("\x00rename:b", "c")
	if m.Shown != "c" || !slices.Equal(m.VisibleSessions(), []string{"c", "b"}) || !slices.Equal(l.Members(), []string{"a", "b", "d", "c"}) {
		t.Fatal("rename changed snapshot or lost active members")
	}
	m.RestoreTabs(l, []string{"c"}, "c")
	if m.Layout != nil || !slices.Equal(m.Mounted, []string{"c"}) || m.Shown != "c" {
		t.Fatal("one surviving stack stayed split")
	}
}

// A real view in each stack of a tree measures what Metrics.Grid predicts from
// the stack's rectangle: this pins Frame and Bar as the stack's elements make
// them, and what a stack's terminal is told before it is drawn.
func TestStackGridMatchesTerminalView(t *testing.T) {
	for _, tc := range []struct {
		name        string
		w, h        int
		zoom, scale float32
		layout      func() *panes.Layout
	}{
		{"columns", 1920, 1080, 1, 1, func() *panes.Layout {
			l := panes.New([]string{"a", "b"}, "a")
			l.Split("b", "s1", panes.Right)
			return l
		}},
		{"grid", 1920, 1080, 1, 1, func() *panes.Layout {
			l := panes.New([]string{"a", "b", "c", "d"}, "a")
			l.Split("b", "s1", panes.Right)
			l.Split("c", "s1", panes.Bottom)
			l.Split("d", "s2", panes.Bottom)
			return l
		}},
		{"rows zoomed", 1600, 1200, 1.25, 1.25, func() *panes.Layout {
			l := panes.New([]string{"a", "b"}, "a")
			l.Split("b", "s1", panes.Bottom)
			return l
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tok := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
			font := TerminalFont{Family: theme.MonoFamily, Size: 13, LineHeight: 1.2}
			l := tc.layout()
			terms := map[string]*terminal.Terminal{}
			for _, name := range l.Members() {
				client, server := net.Pipe()
				defer client.Close()
				defer server.Close()
				term, err := terminal.New(terminal.Options{Conn: client, Font: terminal.Font{Family: font.Family, Size: font.Size, LineHeight: font.LineHeight}, Padding: tok.Terminal.Padding})
				if err != nil {
					t.Skipf("libghostty-vt unavailable: %v", err)
				}
				defer term.Close()
				terms[name] = term
			}
			m := &Model{TermFont: font}
			m.RestoreTabs(l, l.Members(), l.FocusStack().Active)
			m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
				var el ui.Element
				slot.Children(func() { el = terminal.View(c, terms[session]).Fill() })
				return el
			}
			tt := uitest.New(t, uitest.Env{Locale: "en"}, tc.w, tc.h, func(c *ui.Context, _ *theme.Tokens) { Window(c, m) })
			m.Settings.Zoom = int(tc.zoom*100 + .5) // the window's zoom is the model's (ADR-0026)
			tt.SetScale(tc.scale)
			tt.Image()
			tt.Frame()
			tt.Image()
			tt.Frame()
			tt.Image()
			places := m.Layout.Place(m.win().paneArea, m.win().paneMetrics)
			for name, term := range terms {
				cols, rows := m.win().paneMetrics.Grid(places[m.StackIDOf(name)])
				gotCols, gotRows := term.Size()
				if cols != gotCols || rows != gotRows {
					t.Errorf("%s: predicted %dx%d, plugin %dx%d; metrics %+v rect %+v", name, cols, rows, gotCols, gotRows, m.win().paneMetrics, places[m.StackIDOf(name)])
				}
				if c2, r2, ok := m.GridOf(name); !ok || c2 != cols || r2 != rows {
					t.Errorf("%s: GridOf %dx%d %v, want %dx%d", name, c2, r2, ok, cols, rows)
				}
			}
		})
	}
}

// The plugin measures during paint, so compare the predicted grid with a real
// view after Image, including font changes, device DPI and content zoom.
// Use the terminal slot's bounds: the current island's one-DIP outline is
// outside the plugin's rectangle, whereas paneArea describes the whole island.
func TestPaneGridMatchesTerminalView(t *testing.T) {
	for _, tc := range []struct {
		w, h        int
		zoom, scale float32
		font        TerminalFont
	}{
		{1440, 880, 1, 1, TerminalFont{Family: theme.MonoFamily, Size: 13, LineHeight: 1.2}},
		{1920, 1080, 1.25, 1, TerminalFont{Family: theme.MonoFamily, Size: 13, LineHeight: 1.2}},
		{1200, 800, 1, 1.25, TerminalFont{Family: theme.MonoFamily, Size: 15, Weight: 500, LineHeight: 1.4}},
		{1600, 900, 1.25, 1.25, TerminalFont{}},
	} {
		t.Run(fmt.Sprintf("%dx%d-zoom%g-scale%g", tc.w, tc.h, tc.zoom, tc.scale), func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			tok := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
			term, err := terminal.New(terminal.Options{Conn: client, Font: terminal.Font{Family: tc.font.Family, Size: tc.font.Size, Weight: tc.font.Weight, LineHeight: tc.font.LineHeight}, Padding: tok.Terminal.Padding})
			if err != nil {
				t.Skipf("libghostty-vt unavailable: %v", err)
			}
			defer term.Close()
			m := &Model{Mounted: []string{"a"}, Shown: "a", TermFont: tc.font}
			var box ui.Rect
			m.Terminal = func(c *ui.Context, slot ui.Element, _ string) ui.Element {
				box = slot.Bounds()
				var el ui.Element
				slot.Children(func() { el = terminal.View(c, term).Fill() })
				return el
			}
			tt := uitest.New(t, uitest.Env{Locale: "en"}, tc.w, tc.h, func(c *ui.Context, _ *theme.Tokens) { Window(c, m) })
			m.Settings.Zoom = int(tc.zoom*100 + .5) // the window's zoom is the model's (ADR-0026)
			tt.SetScale(tc.scale)
			tt.Image()
			tt.Frame()
			tt.Image()
			tt.Frame()
			tt.Image()
			f := m.win().paneMetrics.Frame
			cols, rows := m.win().paneMetrics.Grid(panes.Rect{W: box.W + 2*f, H: box.H + m.win().paneMetrics.Bar + 2*f})
			actualCols, actualRows := term.Size()
			if cols != actualCols || rows != actualRows {
				t.Fatalf("predicted %dx%d, plugin %dx%d; metrics %+v slot %+v", cols, rows, actualCols, actualRows, m.win().paneMetrics, box)
			}
		})
	}
}

// The name a tab is renamed to may be that of a tab kept for a session that ended
// (§9.12): the name is the live session's now, and the kept tab gives way, or the
// tree would hold one member twice and be dropped from what is remembered.
func TestRenameOntoAKeptTab(t *testing.T) {
	for _, tc := range []struct {
		name    string
		layout  func() *panes.Layout
		mounted []string
		visible []string
		shown   string
	}{
		{"its own stack", func() *panes.Layout {
			l := panes.New([]string{"aa", "bb", "cc"}, "aa")
			l.Split("cc", "s1", panes.Right)
			return l
		}, []string{"bb", "cc"}, []string{"bb", "cc"}, "cc"},
		{"another stack", func() *panes.Layout {
			l := panes.New([]string{"aa", "dd", "bb"}, "aa")
			l.Split("bb", "s1", panes.Right)
			return l
		}, []string{"bb", "dd"}, []string{"bb"}, "bb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Model{}
			l := tc.layout()
			m.RestoreTabs(l, l.Members(), l.FocusStack().Active)
			m.RenameTab("aa", "bb")
			if !slices.Equal(m.Mounted, tc.mounted) {
				t.Fatalf("mounted %v, want %v", m.Mounted, tc.mounted)
			}
			if m.Shown != tc.shown {
				t.Errorf("shown %q, want %q", m.Shown, tc.shown)
			}
			if !slices.Equal(m.VisibleSessions(), tc.visible) {
				t.Errorf("visible %v, want %v", m.VisibleSessions(), tc.visible)
			}
			if m.Layout != nil && m.Layout.Clean(nil) == nil {
				t.Error("what remains is no valid tree")
			}
		})
	}
	t.Run("no tree", func(t *testing.T) {
		// As closing it would: the tab beside it shows.
		m := &Model{Mounted: []string{"aa", "bb", "cc"}, Shown: "bb"}
		m.RenameTab("aa", "bb")
		if !slices.Equal(m.Mounted, []string{"bb", "cc"}) || m.Shown != "cc" {
			t.Fatalf("mounted %v, shown %q", m.Mounted, m.Shown)
		}
	})
	t.Run("a session with no tab keeps the kept tab", func(t *testing.T) {
		m := &Model{Mounted: []string{"bb"}, Shown: "bb"}
		m.RenameTab("aa", "bb")
		if !slices.Equal(m.Mounted, []string{"bb"}) || m.Shown != "bb" {
			t.Fatalf("mounted %v, shown %q", m.Mounted, m.Shown)
		}
	})
}

// A stack ID from before this frame's changes is no name for the single stack that
// is left: the new tree's first stack only shares the ID.
func TestSplitOfAStackGone(t *testing.T) {
	e := stacksWindow(t, 1920, 1080, nil, func(m *Model) { m.Mounted, m.Shown = []string{"aa", "bb"}, "aa" })
	if e.m.SplitTab("bb", "s1", panes.Right) || e.m.Layout != nil {
		t.Error("split a stack that is not there")
	}
	if e.m.SetStackView("s1", panes.ViewOverview) || e.m.Layout != nil {
		t.Error("a view for a stack that is not there")
	}
	if !e.m.SplitTab("bb", "", panes.Right) || e.m.Layout == nil {
		t.Error("the single stack did not split")
	}
}

// TestPaneCloseGoesBack: closing the tab a stack shows goes back to the one it
// showed before, not on to its neighbour: with no tree, past the center's docs,
// under a new name, and as a second server comes and goes (DESIGN §2.3).
func TestPaneCloseGoesBack(t *testing.T) {
	m := paneModel()
	m.CloseTab("b")
	if m.Shown != "c" {
		t.Fatalf("none shown before: %q shown, want its neighbour c", m.Shown)
	}
	m = paneModel()
	m.ActivateTab("", "a")
	m.ActivateTab("", "c")
	m.CloseTab("c")
	if m.Shown != "a" {
		t.Fatalf("from a to c: %q shown, want a", m.Shown)
	}
	m.ActivateTab("", "d")
	m.RenameTab("a", "z")
	m.CloseTab("d")
	if m.Shown != "z" {
		t.Fatalf("renamed: %q shown, want z", m.Shown)
	}

	// Past docs: a session goes back to the doc shown before it, and a doc to
	// the session.
	m = paneModel()
	m.ActivateTab("", "b")
	m.Docs = RightPane{Chosen: -1, Tabs: []RightTab{
		{ID: "f1", Kind: TabFile, Title: "one.go", File: &File{Path: "/one.go"}},
		{ID: "f2", Kind: TabFile, Title: "two.go", File: &File{Path: "/two.go"}},
	}}
	m.OpenDoc("f1")
	m.OpenDoc("f2")
	stack := m.FocusStackID()
	m.showDoc(stack, docName("f1"))
	m.ActivateTab(stack, "d")
	m.CloseTab("d")
	if s := m.Layout.FocusStack(); s.Doc != docName("f1") || s.Active != "b" {
		t.Fatalf("a session closed: doc %q over %q, want f1 over b", s.Doc, s.Active)
	}
	m.ActivateTab(stack, "a")
	m.showDoc(stack, docName("f2"))
	m.closeDoc(docName("f2"))
	if s := m.Layout.FocusStack(); s.Doc != "" || m.Shown != "a" {
		t.Fatalf("a doc closed: doc %q, %q shown; want the session a", s.Doc, m.Shown)
	}

	// The window's servers sharing it, and one again.
	w := NewCenter()
	a, b := &Model{Mounted: []string{"a1", "a2", "a3"}, Shown: "a2"}, &Model{}
	w.Add(a, "a")
	a.ActivateTab("", "a1")
	a.ActivateTab("", "a3")
	w.Add(b, "b")
	a.CloseTab("a3")
	if a.Shown != "a1" {
		t.Fatalf("shared: %q shown, want a1", a.Shown)
	}
	a.ActivateTab("", MemberKey("a", "a2"))
	w.Remove(b)
	a.CloseTab("a2")
	if a.Shown != "a1" {
		t.Fatalf("alone again: %q shown, want a1", a.Shown)
	}
}
