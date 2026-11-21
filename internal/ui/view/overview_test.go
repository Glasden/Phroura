package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// two is a window's one stack with two tabs, which has no tree.
func two() *panes.Layout { return panes.New([]string{"aa", "bb"}, "aa") }

// overviewOf is l with stack id showing its cards.
func overviewOf(l *panes.Layout, id string) *panes.Layout {
	l.SetView(id, panes.ViewOverview)
	return l
}

// card is the label of a member's card with no row in the left column.
func (e *stacksEnv) card(name string) string {
	return name + " · " + e.tx.SessionWordShell()
}

// The window's one stack gets a tree to hold its view, and goes back to none with
// its tabs (ADR-0017). The keyboard goes with the switch: to the selected member's
// card, then to its terminal.
func TestViewSwitchOnTheOneStack(t *testing.T) {
	e := stacksWindow(t, 1440, 900, two())
	if e.m.Layout != nil {
		t.Fatalf("no tree to begin with: %+v", e.m.Layout)
	}
	if err := e.Click(e.tx.PaneViewOverview()); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if !e.m.Layout.Single() || e.m.Layout.FocusStack().View != panes.ViewOverview {
		t.Fatalf("layout %+v", e.m.Layout)
	}
	if e.m.Shown != "aa" || !slices.Equal(e.m.Mounted, []string{"aa", "bb"}) {
		t.Errorf("shown %q mounted %v", e.m.Shown, e.m.Mounted)
	}
	if _, ok := e.Find("term aa"); ok {
		t.Error("a terminal is built under the cards")
	}
	if !e.Focused(e.card("aa")) {
		t.Errorf("the keyboard is not on the selected member's card: %v", e.Texts())
	}
	if err := e.Click(e.tx.PaneViewTabs()); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.m.Layout != nil {
		t.Errorf("the tree stayed with the tabs: %+v", e.m.Layout)
	}
	if !e.Focused("term aa") {
		t.Error("the keyboard did not come back to the terminal")
	}
}

// A card and a tab of an overview go back to the tabs showing that member, the
// member already selected too: no tab is chosen, so each is one to click.
func TestOverviewGoesBackToTheMember(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(e *stacksEnv) error
		want string
	}{
		{"card", func(e *stacksEnv) error { return e.Click(e.card("bb")) }, "bb"},
		{"the selected card", func(e *stacksEnv) error { return e.Click(e.card("aa")) }, "aa"},
		{"tab", func(e *stacksEnv) error { return e.clickTab("bb") }, "bb"},
		{"the selected tab", func(e *stacksEnv) error { return e.clickTab("aa") }, "aa"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stacksWindow(t, 1440, 900, overviewOf(two(), "s1"))
			if err := tc.do(e); err != nil {
				t.Fatal(err)
			}
			e.Frame()
			e.Frame()
			if e.m.Layout != nil || e.m.Shown != tc.want {
				t.Fatalf("layout %+v shown %q", e.m.Layout, e.m.Shown)
			}
			if !e.Focused("term " + tc.want) {
				t.Errorf("the keyboard is not in %s's terminal", tc.want)
			}
		})
	}
}

// clickTab clicks the tab of name, by its box.
func (e *stacksEnv) clickTab(name string) error {
	r := e.where(name)
	e.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	return nil
}

// Tab goes along the cards and Enter is a click on the one it reached.
func TestOverviewKeyboard(t *testing.T) {
	e := stacksWindow(t, 1440, 900, overviewOf(two(), "s1"))
	if !e.Focused(e.card("aa")) {
		t.Fatalf("not on the selected card as it opens: %v", e.Texts())
	}
	e.Key(0, ui.KeyTab)
	e.Frame()
	if !e.Focused(e.card("bb")) {
		t.Fatal("Tab did not reach the next card")
	}
	e.Key(0, ui.KeyEnter)
	e.Frame()
	e.Frame()
	e.Frame()
	if e.m.Shown != "bb" || e.m.Layout != nil {
		t.Fatalf("Enter on the card: shown %q layout %+v", e.m.Shown, e.m.Layout)
	}
}

// The user asking to see a member from elsewhere ends the overview; moving the focus
// and restoring the layout are not that (ADR-0017).
func TestWhatLeavesTheOverview(t *testing.T) {
	stacks := func() *panes.Layout {
		p := panes.New([]string{"aa", "bb", "cc"}, "aa")
		p.Split("cc", "s1", panes.Right)
		p.SetFocus("s1")
		return overviewOf(p, "s1")
	}
	view := func(e *stacksEnv) panes.View { return e.m.Layout.Stack("s1").Shows() }
	t.Run("the left column", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, stacks())
		show(e.m, "bb")
		e.Frame()
		if view(e) != panes.ViewTabs || e.m.Shown != "bb" {
			t.Errorf("view %q shown %q", view(e), e.m.Shown)
		}
	})
	t.Run("a stack's own member from the left column, the focus elsewhere", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, stacks())
		e.m.FocusStack("s2")
		show(e.m, "aa")
		e.Frame()
		if view(e) != panes.ViewTabs || e.m.Layout.Focus != "s1" {
			t.Errorf("view %q focus %q", view(e), e.m.Layout.Focus)
		}
	})
	t.Run("the other stack's member", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, stacks())
		show(e.m, "cc")
		e.Frame()
		if view(e) != panes.ViewOverview || e.m.Layout.Focus != "s2" {
			t.Errorf("view %q focus %q", view(e), e.m.Layout.Focus)
		}
	})
	t.Run("a session made", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, stacks())
		e.m.ShowTab("new")
		e.m.ForUser("new")
		if view(e) != panes.ViewTabs || e.m.StackIDOf("new") != "s1" {
			t.Errorf("view %q stack %q", view(e), e.m.StackIDOf("new"))
		}
	})
	t.Run("the pane keys", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, stacks())
		e.m.FocusNextStack(1)
		e.Frame()
		e.Frame()
		e.m.FocusNextStack(1)
		e.Frame()
		e.Frame()
		if view(e) != panes.ViewOverview || e.m.Layout.Focus != "s1" {
			t.Errorf("view %q focus %q", view(e), e.m.Layout.Focus)
		}
		if !e.Focused(e.card("aa")) {
			t.Error("the keyboard did not come to the card")
		}
	})
	t.Run("restoring", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, stacks())
		p := stacks()
		e.m.RestoreTabs(p, p.Members(), "aa")
		e.m.ShowTab("aa")
		if view(e) != panes.ViewOverview {
			t.Errorf("view %q", view(e))
		}
	})
	t.Run("a tab dropped in", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, stacks())
		e.m.MoveTab("cc", "s1", 0)
		e.Frame()
		if view(e) != panes.ViewOverview {
			t.Errorf("view %q", view(e))
		}
	})
}

// One member has nothing to lay out, and without tmux nothing splits: no control,
// and the tabs show. The view waits for a second member (ADR-0017).
func TestViewSwitchWhere(t *testing.T) {
	has := func(e *stacksEnv) bool {
		_, ok := e.Find(e.tx.PaneView())
		return ok
	}
	e := stacksWindow(t, 1440, 900, two())
	if !has(e) {
		t.Fatal("two members and no control")
	}
	e.m.CloseTab("bb")
	e.Frame()
	if has(e) {
		t.Error("one member and a control")
	}
	if e := stacksWindow(t, 1440, 900, two(), func(m *Model) { m.NoTmux = true }); has(e) {
		t.Error("no tmux and a control")
	}

	e = stacksWindow(t, 1440, 900, overviewOf(two(), "s1"))
	e.m.CloseTab("bb")
	e.Frame()
	e.Frame()
	if e.m.Layout == nil || e.m.Layout.FocusStack().View != panes.ViewOverview {
		t.Fatalf("the view went with the second member: %+v", e.m.Layout)
	}
	if _, ok := e.Find("term aa"); !ok || has(e) {
		t.Errorf("one member shows its terminal alone, with no control: %v", e.Texts())
	}
	e.m.ShowTab("cc")
	e.Frame()
	e.Frame()
	if _, ok := e.Find(e.card("aa")); !ok {
		t.Errorf("the view did not come back with a second member: %v", e.Texts())
	}
}

// In an overview nobody is being looked at, though Shown goes on naming the member
// selected for the right island and the left column (ADR-0017); another stack's
// terminal still counts.
func TestWatchedAndVisibleInAnOverview(t *testing.T) {
	p := panes.New([]string{"aa", "bb", "cc"}, "bb")
	p.Split("cc", "s1", panes.Right)
	p.SetFocus("s1")
	e := stacksWindow(t, 1440, 900, overviewOf(p, "s1"))
	if e.m.Shown != "bb" || e.m.Watched() != "" {
		t.Errorf("shown %q watched %q", e.m.Shown, e.m.Watched())
	}
	if got := e.m.VisibleSessions(); !slices.Equal(got, []string{"cc"}) {
		t.Errorf("visible %v", got)
	}
	e.m.FocusStack("s2")
	if e.m.Shown != "cc" || e.m.Watched() != "cc" {
		t.Errorf("shown %q watched %q", e.m.Shown, e.m.Watched())
	}
	var none Model
	none.ShowTab("x")
	if none.Watched() != "x" {
		t.Errorf("no tree: watched %q", none.Watched())
	}
}

// What needs a terminal to act on goes with it: its size, the search, and Esc,
// which goes to the terminal but not to a card.
func TestOverviewHasNoTerminal(t *testing.T) {
	e := stacksWindow(t, 1920, 1080, two(), func(m *Model) {
		m.Panes = widget.Panes{}
		m.TermSize.Cols, m.TermSize.Rows = 107, 59
		m.Right.Tabs = []RightTab{{ID: "page", Kind: TabPreview, Title: "Page"}}
		m.Right.Chosen = 0
		m.Drawer.Expanded = true
	})
	if !e.holdsText("107×59") {
		t.Fatalf("no size with a terminal: %q", e.Texts())
	}
	if !canSearch(e.m) {
		t.Fatal("cannot search a terminal")
	}
	e.m.Search.Open, e.m.Search.Session = true, "aa"
	e.Frame()
	e.Key(0, ui.KeyEscape) // the search bar's
	e.Frame()
	e.m.Search.Open = true
	e.m.SetFocusStackView(panes.ViewOverview)
	e.Frame()
	e.Frame()
	e.Frame()
	if e.holdsText("107×59") {
		t.Error("the size stays on a stack with no terminal")
	}
	if canSearch(e.m) || e.m.Search.Open {
		t.Errorf("search over cards: can %v open %v", canSearch(e.m), e.m.Search.Open)
	}
	if !e.Focused(e.card("aa")) {
		t.Fatalf("the keyboard is not on the card: %q", e.Texts())
	}
	e.Key(0, ui.KeyEscape)
	e.Frame()
	if e.m.Drawer.Expanded {
		t.Error("Esc on a card left the drawer expanded")
	}
}

// The commands act on the focus stack and offer what it does not show.
func TestPaletteViews(t *testing.T) {
	e := stacksWindow(t, 1440, 900, two())
	e.Key(ctrlShift, ui.KeyP)
	e.Frame()
	e.Frame()
	if !e.m.palette.open {
		t.Fatal("the palette did not open")
	}
	runPalette(t, e.Tester, e.tx.PaletteViewOverview())
	if e.m.Layout.FocusStack().Shows() != panes.ViewOverview {
		t.Fatalf("layout %+v", e.m.Layout)
	}
	if !e.Focused(e.card("aa")) {
		t.Errorf("the keyboard is not on the card after the palette closed")
	}
	e.Key(ctrlShift, ui.KeyP)
	e.Frame()
	e.Frame()
	runPalette(t, e.Tester, e.tx.PaletteViewTabs())
	if e.m.Layout != nil {
		t.Fatalf("layout %+v", e.m.Layout)
	}
	if !e.Focused("term aa") {
		t.Errorf("the keyboard is not in the terminal after the palette closed")
	}
}

// A request coming in changes no view and takes no keyboard (invariant 4).
func TestRequestLeavesTheOverview(t *testing.T) {
	e := stacksWindow(t, 1440, 900, overviewOf(two(), "s1"), func(m *Model) { m.Panes = widget.Panes{} })
	before := e.m.Layout.Clone()
	r := tunnelRequest("en", e.Now())
	r.Session = "bb"
	e.m.Pending = append(e.m.Pending, r)
	e.Frame()
	e.Frame()
	if !panes.Equal(before, e.m.Layout) {
		t.Errorf("layout %+v", e.m.Layout)
	}
	if !e.Focused(e.card("aa")) {
		t.Error("the keyboard left the card")
	}
}

// The bar's room counts the control, and an overview's tabs are icons whatever
// room they have.
func TestOverviewTabsAreIcons(t *testing.T) {
	e := stacksWindow(t, 1920, 1080, overviewOf(two(), "s1"))
	if r := e.where("bb"); r.W > e.tok.Height.Control {
		t.Errorf("a tab is %v wide", r.W)
	}
	track, ok := e.Find(e.tx.PaneView())
	if !ok {
		t.Fatal("no control")
	}
	if want := widget.IconSegmentedWidth(e.tok, len(viewChoices)); track.W != want {
		t.Errorf("control %v wide, want %v", track.W, want)
	}
}

func TestLayoutCards(t *testing.T) {
	sc := theme.SessionCard{MinWidth: 200, MaxWidth: 300, Height: 100, Gap: 10, Inset: 20}
	for _, tc := range []struct {
		name         string
		w, h         float32
		n            int
		cols         int
		width, x, y  float32
		height, last float32
	}{
		{"two in the middle", 1000, 600, 2, 2, 300, 195, 250, 600, 250},
		{"no more columns than cards", 2000, 600, 1, 1, 300, 850, 250, 600, 250},
		{"as many as fit", 660, 600, 4, 3, 200, 20, 195, 600, 305},
		{"too tall scrolls from the inset", 500, 200, 4, 2, 225, 20, 20, 250, 130},
		{"narrower than the least", 100, 200, 3, 1, 60, 20, 20, 360, 240},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutCards(sc, tc.w, tc.h, tc.n)
			if g.cols != tc.cols || g.w != tc.width || g.x != tc.x || g.y != tc.y || g.height != tc.height {
				t.Errorf("got %+v", g)
			}
			if _, y := g.at(sc, tc.n-1); y != tc.last {
				t.Errorf("the last card at %v, want %v", y, tc.last)
			}
		})
	}
}

// wide is a window where a grid has its room; font and scale come with the paint.
func wide(t *testing.T, l *panes.Layout, edit ...func(m *Model)) *stacksEnv {
	t.Helper()
	e := stacksWindow(t, 2560, 1392, l, edit...)
	e.Image()
	e.Frame()
	return e
}

// A grid builds every member's terminal in one frame and only the selected one
// takes the keyboard (ADR-0017), through the handle, which one control holds.
func TestGridOwnsOneFocus(t *testing.T) {
	p := panes.New([]string{"aa", "bb", "cc"}, "bb")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	for _, name := range []string{"aa", "bb", "cc"} {
		if _, ok := e.Find("term " + name); !ok {
			t.Fatalf("no terminal for %s: %q", name, e.Texts())
		}
	}
	if !e.Focused("term bb") || e.Focused("term aa") || e.Focused("term cc") {
		t.Errorf("focused aa %v bb %v cc %v", e.Focused("term aa"), e.Focused("term bb"), e.Focused("term cc"))
	}
	if got := e.m.VisibleSessions(); !slices.Equal(got, []string{"aa", "bb", "cc"}) {
		t.Errorf("visible %v", got)
	}
	if e.m.Watched() != "bb" {
		t.Errorf("watched %q: the selected cell alone counts", e.m.Watched())
	}
}

// A click on a cell's line, on its tab and in its terminal all send the typing
// there and select it; a tab of a member past what fits takes the last place.
func TestGridSelecting(t *testing.T) {
	grid := func() *panes.Layout {
		p := panes.New([]string{"aa", "bb", "cc"}, "aa")
		p.SetView("s1", panes.ViewGrid)
		return p
	}
	t.Run("the line", func(t *testing.T) {
		e := wide(t, grid())
		// The tab, on the bar, has the same name: the line is the lower.
		r := e.body("bb")
		e.ClickAt(r.X+r.W/2, r.Y-e.tok.Height.Compact/2)
		e.Frame()
		e.Frame()
		if e.m.Shown != "bb" || !e.Focused("term bb") {
			t.Errorf("shown %q focused %v", e.m.Shown, e.Focused("term bb"))
		}
	})
	t.Run("the tab", func(t *testing.T) {
		e := wide(t, grid())
		if err := e.clickTab("cc"); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.Frame()
		if e.m.Shown != "cc" || !e.Focused("term cc") || e.m.Layout.FocusStack().Shows() != panes.ViewGrid {
			t.Errorf("shown %q focused %v", e.m.Shown, e.Focused("term cc"))
		}
	})
	t.Run("the terminal", func(t *testing.T) {
		e := wide(t, grid())
		born := e.bornOf("aa", "bb", "cc")
		r := e.body("cc")
		e.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		e.Frame()
		e.Frame()
		if e.m.Shown != "cc" || !e.Focused("term cc") {
			t.Errorf("shown %q focused %v", e.m.Shown, e.Focused("term cc"))
		}
		e.sameBorn("selecting a cell", born)
	})
	t.Run("in another stack", func(t *testing.T) {
		l := panes.New([]string{"aa", "bb", "dd"}, "aa")
		l.Split("dd", "s1", panes.Right)
		l.SetView("s1", panes.ViewGrid)
		l.SetFocus("s2")
		e := wide(t, l)
		if !e.Focused("term dd") {
			t.Fatal("the focus stack's terminal has not the keyboard")
		}
		r := e.body("bb")
		e.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		e.Frame()
		e.Frame()
		if e.m.Layout.Focus != "s1" || e.m.Shown != "bb" || !e.Focused("term bb") {
			t.Errorf("focus %q shown %q focused %v", e.m.Layout.Focus, e.m.Shown, e.Focused("term bb"))
		}
	})
}

// A cell stands for itself: what stands for a terminal holds the handle only as
// the selected member's, and the search bar is its cell's.
func TestGridStandIns(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p, func(m *Model) { m.Ended = map[string]bool{"aa": true, "bb": true} })
	if !e.Focused(e.tx.TerminalReopen()) {
		t.Errorf("the selected cell's button has not the keyboard: %q", e.Texts())
	}
	if got := e.count(e.tx.TerminalSessionEnded()); got != 2 {
		t.Errorf("%d cells ended, want 2", got)
	}
}

// Shrinking takes cells away from the end, the selected one last; with one left it
// draws as the tabs do, the choice waiting for the room to come back (ADR-0017).
func TestGridShrinks(t *testing.T) {
	p := panes.New([]string{"aa", "bb", "cc", "dd"}, "dd")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	if !slices.Equal(e.m.VisibleSessions(), []string{"aa", "bb", "cc", "dd"}) {
		t.Fatalf("visible %v", e.m.VisibleSessions())
	}
	e.SetSize(900, 800)
	e.Frame()
	e.Frame()
	got := e.m.VisibleSessions()
	if len(got) < 2 || len(got) >= 4 || !slices.Contains(got, "dd") {
		t.Fatalf("a small window: visible %v", got)
	}
	e.SetSize(900, 480)
	e.Frame()
	e.Frame()
	if got := e.m.VisibleSessions(); !slices.Equal(got, []string{"dd"}) {
		t.Fatalf("no room for two: visible %v", got)
	}
	if e.m.Layout.FocusStack().View != panes.ViewGrid {
		t.Error("the choice went")
	}
	if !e.Focused("term dd") {
		t.Error("the keyboard left the last terminal")
	}
	if _, ok := e.Find(e.tx.PaneView()); !ok {
		t.Error("no control to leave the grid with")
	}
	e.SetSize(2560, 1392)
	e.Frame()
	e.Frame()
	if !slices.Equal(e.m.VisibleSessions(), []string{"aa", "bb", "cc", "dd"}) {
		t.Errorf("the room back: visible %v", e.m.VisibleSessions())
	}
}

// A size for a terminal about to attach is its cell's, and so is a new session's,
// which changes the grid: no second resize once it shows.
func TestGridOfACell(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	cols, rows, ok := e.m.GridOf("bb")
	full, _ := e.m.win().paneMetrics.Grid(e.m.win().paneArea)
	if !ok || cols >= full {
		t.Errorf("a cell of %d×%d in a stack of %d columns", cols, rows, full)
	}
	cols3, rows3, ok := e.m.GridOf("new")
	if !ok || (cols3 == cols && rows3 == rows) {
		t.Errorf("a third member: %d×%d, two members %d×%d", cols3, rows3, cols, rows)
	}
}

// A request coming in changes no view, no selection and no keyboard (invariant 4).
func TestRequestLeavesTheGrid(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	before := e.m.Layout.Clone()
	r := tunnelRequest("en", e.Now())
	r.Session = "bb"
	e.m.Pending = append(e.m.Pending, r)
	e.Frame()
	e.Frame()
	if !panes.Equal(before, e.m.Layout) || !e.Focused("term aa") {
		t.Errorf("layout %+v focused %v", e.m.Layout, e.Focused("term aa"))
	}
}

// A member joining a grid gets its cell in the same frame as its terminal, and takes
// the handle from the one it passes it on with: one control holds it at a time.
func TestGridTakesAMember(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	e.m.ShowTab("cc")
	e.Frame()
	e.Frame()
	if !slices.Contains(e.m.VisibleSessions(), "cc") || e.m.Shown != "cc" || e.m.Layout.FocusStack().Shows() != panes.ViewGrid {
		t.Fatalf("shown %q, visible %v", e.m.Shown, e.m.VisibleSessions())
	}
	if _, ok := e.Find("term cc"); !ok {
		t.Fatal("no terminal for the new member")
	}
	e.m.CloseTab("cc")
	e.Frame()
	e.Frame()
	if slices.Contains(e.m.VisibleSessions(), "cc") || len(e.m.VisibleSessions()) != 2 {
		t.Fatalf("visible %v", e.m.VisibleSessions())
	}
}

// The search bar lies in the cell it searches, under its line; the veil of a window
// offline lies once over the whole body.
func TestGridSearchAndOffline(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	e.Key(ctrlShift, ui.KeyF)
	e.Frame()
	e.Frame()
	if !e.m.Search.Open || e.m.Search.Session != "aa" {
		t.Fatalf("search %+v", e.m.Search)
	}
	bar, cell := e.where(e.tx.SearchHistory()), e.body("aa")
	if bar.X < cell.X || bar.X+bar.W > cell.X+cell.W || bar.Y < cell.Y || bar.Y+bar.H > cell.Y+cell.H {
		t.Errorf("the bar %+v is not in its cell %+v", bar, cell)
	}
	e.Key(0, ui.KeyEscape)
	e.Frame()
	e.Frame()
	e.m.Host.State = ConnDisconnected
	e.Frame()
	e.Frame()
	if got := e.count(e.tx.TerminalOffline()); got != 1 {
		t.Errorf("%d veils, want 1", got)
	}
}

// The user asks for a cell whose terminal stands already: the keys go where the header
// says they do.
func TestGridShowingAMemberTakesTheKeyboard(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	if !e.Focused("term aa") {
		t.Fatal("initial focus")
	}
	show(e.m, "bb")
	e.Frame()
	e.Frame()
	if e.m.Shown != "bb" || !e.Focused("term bb") {
		t.Errorf("shown=%q focused aa=%v bb=%v", e.m.Shown, e.Focused("term aa"), e.Focused("term bb"))
	}
}

// The same by the row of the left column, which had the click.
func TestGridRowTakesTheKeyboard(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p, func(m *Model) {
		m.Groups = []Group{{Project: "review", Sessions: []widget.Session{{Name: "aa", Title: "row aa", Icon: icons.SquareTerminal}, {Name: "bb", Title: "row bb", Icon: icons.SquareTerminal}}}}
	})
	if err := e.Click("row bb"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.m.Shown != "bb" || !e.Focused("term bb") {
		t.Errorf("shown=%q focused aa=%v bb=%v row=%v", e.m.Shown, e.Focused("term aa"), e.Focused("term bb"), e.Focused("row bb"))
	}
}

// An upload into a cell not selected keeps its card, and its way to cancel.
func TestGridUploadShowsInItsCell(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p, func(m *Model) { m.Upload = &UploadCard{Session: "bb"} })
	if !slices.Contains(e.m.VisibleSessions(), "bb") {
		t.Fatal("bb not visible")
	}
	button, ok := e.Find(e.tx.UploadCancel())
	if !ok {
		t.Fatal("visible grid cell's upload card missing")
	}
	if cell := e.body("bb"); button.X < cell.X || button.X+button.W > cell.X+cell.W || button.Y < cell.Y || button.Y+button.H > cell.Y+cell.H {
		t.Errorf("the card's button %+v is not in the cell %+v", button, cell)
	}
}

// A search closed goes back to its own cell, the selection having moved.
func TestGridSearchClosesToItsCell(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	e.Key(ctrlShift, ui.KeyF)
	e.Frame()
	e.Frame()
	if !e.m.Search.Open || e.m.Search.Session != "aa" {
		t.Fatal("no search for aa")
	}
	r := e.body("bb")
	e.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	e.Frame()
	e.Frame()
	if e.m.Shown != "bb" {
		t.Fatal("bb not selected")
	}
	if err := e.Click(e.tx.SearchClose()); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if !e.Focused("term aa") {
		t.Errorf("closing aa search sent keyboard to bb=%v; shown=%q", e.Focused("term bb"), e.m.Shown)
	}
}

// What shows at a small font has narrow cells: the upload's card stays in its own.
func TestGridUploadFitsItsCell(t *testing.T) {
	p := panes.New([]string{"aa", "bb", "cc"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := stacksWindow(t, 1024, 600, p, func(m *Model) {
		m.Panes.LeftHidden = true
		m.TermFont.Size = 10
		m.TermFont.Family = theme.MonoFamily
		m.Upload = &UploadCard{Session: "bb", Files: []PickedFile{{Name: "upload.txt", Size: 100, Done: 20}}}
	})
	if len(e.m.VisibleSessions()) != 3 {
		t.Fatalf("no grid: %v", e.m.VisibleSessions())
	}
	cell := e.body("bb")
	if card := e.where("upload.txt"); card.X < cell.X || card.X+card.W > cell.X+cell.W {
		t.Errorf("card %+v out of cell %+v", card, cell)
	}
}

// A cell asked for behind a dialog takes the keyboard as that closes, with nothing of
// the cell it had been in coming back.
func TestGridShowingAMemberBehindADialog(t *testing.T) {
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	e.m.Closing = true
	e.Frame()
	e.Frame()
	e.m.ShowForUser("bb")
	e.Frame()
	e.Frame()
	if e.Focused("term bb") || e.Focused("term aa") {
		t.Fatal("the keyboard left the dialog")
	}
	e.Key(0, ui.KeyEscape)
	e.Frame()
	e.Frame()
	e.Frame()
	if e.m.Shown != "bb" || !e.Focused("term bb") {
		t.Errorf("shown %q, aa %v, bb %v", e.m.Shown, e.Focused("term aa"), e.Focused("term bb"))
	}
}

// A click takes the keyboard from the search bar to a card's field, and a second member
// comes before the next build: the bar built anew goes by where the keyboard is by then.
func TestSearchBarBuiltAnewLeavesAFieldJustClicked(t *testing.T) {
	p := panes.New([]string{"aa"}, "aa")
	p.SetView("s1", panes.ViewGrid)
	e := wide(t, p)
	e.Key(ctrlShift, ui.KeyF)
	e.Frame()
	e.Frame()
	e.m.Pending = []Request{{ID: "field", Kind: ReqSecret, Session: "aa", Arrived: e.Now().Add(-time.Minute), Expires: e.Now().Add(time.Minute), Secret: &Secret{Names: []SecretName{{Name: "A_FIELD"}}}}}
	e.Frame()
	e.Advance(time.Second)
	e.Frame()
	if !e.Focused(e.tx.SearchHistory()) {
		t.Fatal("the bar has no keyboard")
	}
	eye := e.where(e.tx.SecretReveal())
	x, y := eye.X-40, eye.Y+eye.H/2
	e.before = func() {
		if !e.Focused("A_FIELD") {
			t.Fatal("the click has not moved the keyboard yet")
		}
		if !e.m.JoinStack("s1", []string{"bb"}) {
			t.Fatal("no join")
		}
	}
	e.Press(x, y)
	e.Release(x, y)
	e.Frame()
	e.Frame()
	if !e.Focused("A_FIELD") {
		t.Errorf("the field lost the keyboard: bar %v, terminal %v", e.Focused(e.tx.SearchHistory()), e.Focused("term aa"))
	}
}

// The session a move of the keyboard waited for goes on the server's word, behind a
// dialog: the session left showing does not take the keyboard for it. Under its new name
// it does.
func TestGridMoveBehindADialogGoesWithItsSession(t *testing.T) {
	three := func() *panes.Layout {
		l := panes.New([]string{"aa", "bb", "cc"}, "aa")
		l.Split("bb", "s1", panes.Right)
		l.Split("cc", "s2", panes.Right)
		l.SetFocus("s1")
		return l
	}
	t.Run("replaced", func(t *testing.T) {
		e := wide(t, three())
		e.m.Closing = true
		e.Frame()
		e.Frame()
		e.m.ShowForUser("bb")
		e.Frame()
		e.Frame()
		e.serverRename("aa", "bb")
		e.Frame()
		e.Frame()
		e.Key(0, ui.KeyEscape)
		e.Frame()
		e.Frame()
		e.Frame()
		if e.Focused("term cc") {
			t.Errorf("the keyboard went to the session left showing; shown %q", e.m.Shown)
		}
	})
	t.Run("renamed", func(t *testing.T) {
		e := wide(t, three())
		e.m.Closing = true
		e.Frame()
		e.Frame()
		e.m.ShowForUser("bb")
		e.Frame()
		e.Frame()
		e.serverRename("bb", "zz")
		e.Frame()
		e.Frame()
		e.Key(0, ui.KeyEscape)
		e.Frame()
		e.Frame()
		e.Frame()
		if e.m.Shown != "zz" || !e.Focused("term zz") {
			t.Errorf("shown %q, zz %v", e.m.Shown, e.Focused("term zz"))
		}
	})
}
