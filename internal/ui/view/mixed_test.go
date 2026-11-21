package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// mixedEnv is a window of two servers, a and b, sharing one tree (ADR-0089):
// the window builds the current one's model, as the Shell does, and a model's
// DoChooseServer makes it the current one.
type mixedEnv struct {
	*ui.Tester
	t    *testing.T
	tx   locales.Messages
	w    *Center
	a, b *Model
	cur  *Model
	did  map[*Model][]Action
	born map[string]int
	n    int
}

func mixedWindow(t *testing.T, l *panes.Layout, restore func(e *mixedEnv)) *mixedEnv {
	t.Helper()
	e := &mixedEnv{t: t, tx: locales.In("en"), w: NewCenter(), did: map[*Model][]Action{}, born: map[string]int{}}
	e.a = &Model{Panes: widget.Panes{RightHidden: true}}
	e.b = &Model{Panes: widget.Panes{RightHidden: true}}
	for _, m := range []*Model{e.a, e.b} {
		m.Host.Alias = map[*Model]string{e.a: "a", e.b: "b"}[m]
		m.Do = func(act Action) {
			e.did[m] = append(e.did[m], act)
			if act.Kind == DoChooseServer {
				e.cur = m
			}
		}
		m.Terminal = e.terminal(m)
	}
	e.w.Add(e.a, "a")
	e.w.Add(e.b, "b")
	e.w.Hold(l)
	if restore != nil {
		restore(e)
	}
	e.cur = e.a
	e.Tester = uitest.New(t, en, 1920, 1080, func(c *ui.Context, tok *theme.Tokens) { Window(c, e.cur) })
	e.Frame()
	e.Frame()
	return e
}

func (e *mixedEnv) terminal(m *Model) func(c *ui.Context, slot ui.Element, session string) ui.Element {
	return func(c *ui.Context, slot ui.Element, session string) ui.Element {
		label := m.Host.Alias + "/" + session
		e.born[label] = *ui.Local(slot, "born", func() int {
			e.n++
			return e.n
		})
		var v ui.Element
		// Taking the pointer as a terminal does, and no keys: Tab moves on.
		slot.Children(func() {
			v = ui.Box(c).Fill().Label("term " + label).Focusable().HandleInput(func(ev ui.InputEvent) bool {
				return ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputPointerUp || ev.Kind == ui.InputPointerMove
			})
		})
		return v
	}
}

func (e *mixedEnv) chose(m *Model) bool {
	return slices.ContainsFunc(e.did[m], func(a Action) bool { return a.Kind == DoChooseServer })
}

// twoStacks is a's a1 on the left, b's b1 on the right, the focus on the left.
func twoStacks() *panes.Layout {
	p := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1")}, MemberKey("a", "a1"))
	p.Split(MemberKey("b", "b1"), "s1", panes.Right)
	p.SetFocus("s1")
	return p
}

func restoreBoth(e *mixedEnv) {
	e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	e.b.RestoreTabs(nil, []string{"b1"}, "b1")
}

// TestMixedModelsSeeTheirOwn checks each server's model holds only its own
// part of the shared tree, by name (ADR-0089 §1), and two servers' sessions of
// one name are two members, each with its own terminal.
func TestMixedModelsSeeTheirOwn(t *testing.T) {
	grid := panes.New([]string{MemberKey("a", "shell"), MemberKey("b", "shell")}, MemberKey("a", "shell"))
	grid.SetView("s1", panes.ViewGrid)
	e := mixedWindow(t, grid, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"shell"}, "shell")
		e.b.RestoreTabs(nil, []string{"shell"}, "shell")
	})
	if !slices.Equal(e.a.Mounted, []string{"shell"}) || !slices.Equal(e.b.Mounted, []string{"shell"}) {
		t.Fatalf("a %v, b %v", e.a.Mounted, e.b.Mounted)
	}
	if _, ok := e.Find("term a/shell"); !ok {
		t.Fatal("a's shell has no terminal")
	}
	if _, ok := e.Find("term b/shell"); !ok {
		t.Fatal("b's shell has no terminal")
	}
	if !slices.Equal(e.a.VisibleSessions(), []string{"shell"}) || !slices.Equal(e.b.VisibleSessions(), []string{"shell"}) {
		t.Fatalf("visible: a %v, b %v", e.a.VisibleSessions(), e.b.VisibleSessions())
	}
	if e.a.Watched() != "shell" || e.b.Watched() != "" {
		t.Fatalf("watched: a %q, b %q", e.a.Watched(), e.b.Watched())
	}
	for _, s := range e.a.Layout.Stacks() {
		if !slices.Equal(s.Members, []string{"shell"}) {
			t.Fatalf("a's part of the tree: %v", s.Members)
		}
	}
}

// TestMixedFocusTakesServer checks the user's click in another server's cell
// makes it the window's current one (ADR-0089 §3), and the cells of a server
// not current stay visible, though not watched (§4).
func TestMixedFocusTakesServer(t *testing.T) {
	e := mixedWindow(t, twoStacks(), restoreBoth)
	if e.chose(e.a) || e.chose(e.b) || e.b.Watched() != "" || !slices.Equal(e.b.VisibleSessions(), []string{"b1"}) {
		t.Fatalf("before: did %v, b watches %q, sees %v", e.did, e.b.Watched(), e.b.VisibleSessions())
	}
	if err := e.Click("term b/b1"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	if !e.chose(e.b) || e.cur != e.b {
		t.Fatalf("b is not the current one: %v", e.did)
	}
	if e.b.Watched() != "b1" || e.a.Watched() != "" || !slices.Equal(e.a.VisibleSessions(), []string{"a1"}) {
		t.Fatalf("after: a watches %q, b %q, a sees %v", e.a.Watched(), e.b.Watched(), e.a.VisibleSessions())
	}
}

// TestMixedAgentDoesNotTakeServer checks what the server behind does on its own,
// a subagent's stack beside its parent included (ADR-0089 §6), moves neither
// the keyboard nor the window's current server.
func TestMixedAgentDoesNotTakeServer(t *testing.T) {
	e := mixedWindow(t, twoStacks(), restoreBoth)
	if !e.Focused("term a/a1") {
		t.Fatal("the keyboard is not in a's terminal to start with")
	}
	id, ok := e.b.OpenBeside("b1", []string{"b2"}, panes.ViewTabs)
	if !ok {
		t.Fatal("b's subagent has no stack beside its parent")
	}
	e.Frame()
	e.Frame()
	if e.chose(e.b) || e.cur != e.a || !e.Focused("term a/a1") || e.a.Watched() != "a1" {
		t.Fatalf("the agent took over: did %v, a watches %q", e.did, e.a.Watched())
	}
	if e.b.StackIDOf("b2") != id || !slices.Contains(e.b.Mounted, "b2") || slices.Contains(e.a.Mounted, "b2") {
		t.Fatalf("b2 in %q, b %v, a %v", e.b.StackIDOf("b2"), e.b.Mounted, e.a.Mounted)
	}
	e.b.KeepKeyboard = true
	e.b.RenameTab("b1", "b9")
	e.Frame()
	e.Frame()
	if e.chose(e.b) || !e.Focused("term a/a1") {
		t.Fatal("a rename on b's server took the keyboard")
	}
}

// TestMixedRestoreJoinsFocusStack checks a server whose tabs come back while the
// window has another's puts them in the focus stack, which goes on showing what
// it did (ADR-0089 §5).
func TestMixedRestoreJoinsFocusStack(t *testing.T) {
	e := mixedWindow(t, nil, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.b.RestoreTabs(nil, []string{"b1", "b2"}, "b2")
	e.Frame()
	if e.a.Watched() != "a1" || e.b.Watched() != "" || !slices.Equal(e.b.Mounted, []string{"b1", "b2"}) {
		t.Fatalf("a watches %q, b %q, b has %v", e.a.Watched(), e.b.Watched(), e.b.Mounted)
	}
	if !e.Focused("term a/a1") || e.chose(e.b) {
		t.Fatal("b's tabs coming back moved the keyboard or the server")
	}
}

// TestMixedHeldUntilRestored checks a tree read back keeps its cells while a
// server has not opened its tabs (ADR-0089 §5): they say it is connecting, its
// model has none of them, and its tabs that went leave as it opens them.
func TestMixedHeldUntilRestored(t *testing.T) {
	l := twoStacks()
	l.Join([]string{MemberKey("b", "b2")}, "s2")
	e := mixedWindow(t, l, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	if len(e.b.Mounted) != 0 || len(e.w.layout().Stacks()) != 2 || !e.HasText(e.tx.ServerConnectingLine()) {
		t.Fatalf("held: b %v, stacks %d, texts %v", e.b.Mounted, len(e.w.layout().Stacks()), e.Texts())
	}
	e.b.RestoreTabs(nil, []string{"b1"}, "b1")
	e.Frame()
	if !slices.Equal(e.b.Mounted, []string{"b1"}) || len(e.w.layout().Stacks()) != 2 || e.HasText(e.tx.ServerConnectingLine()) {
		t.Fatalf("restored: b %v, stacks %d", e.b.Mounted, len(e.w.layout().Stacks()))
	}
	if _, ok := e.Find("term b/b1"); !ok {
		t.Fatal("b1 has no terminal")
	}
}

// TestMixedRemoveServer checks a server leaving the window takes only its own
// members with it, and the one left holds the tree in its fields again.
func TestMixedRemoveServer(t *testing.T) {
	e := mixedWindow(t, twoStacks(), restoreBoth)
	e.w.Remove(e.b)
	e.Frame()
	if e.w.solo != e.a || e.a.Layout != nil || !slices.Equal(e.a.Mounted, []string{"a1"}) || e.a.Shown != "a1" {
		t.Fatalf("left: solo %v, a %v %q %v", e.w.solo == e.a, e.a.Mounted, e.a.Shown, e.a.Layout)
	}
	if _, ok := e.Find("term a/a1"); !ok {
		t.Fatal("a1 has no terminal")
	}
}

// TestMixedPlusMakesOnItsServer checks the + of a stack showing another server's
// session makes one there (ADR-0089 §7): that server becomes the current one,
// and its popover opens, under the stack, now the focus stack.
func TestMixedPlusMakesOnItsServer(t *testing.T) {
	l := panes.New([]string{MemberKey("b", "b1"), MemberKey("a", "a1")}, MemberKey("b", "b1"))
	right, _ := l.Split(MemberKey("a", "a1"), "s1", panes.Right)
	l.SetFocus(right)
	e := mixedWindow(t, l, restoreBoth)
	if e.a.Watched() != "a1" {
		t.Fatalf("a watches %q", e.a.Watched())
	}
	if err := e.Click(e.tx.SidebarNewSession()); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.cur != e.b || e.b.Watched() != "b1" || !e.b.forms.newOpen[newFromTabBar] || e.a.forms.newOpen[newFromTabBar] {
		t.Fatalf("cur b %v, b watches %q, b's popover %v, a's %v", e.cur == e.b, e.b.Watched(), e.b.forms.newOpen, e.a.forms.newOpen)
	}
}

// TestMixedNoTmuxTabStays checks a server with no tmux keeps its tabs from
// splitting whatever stack they are in (ADR-0089 §7), while another server's
// tab there splits as ever.
func TestMixedNoTmuxTabStays(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1")}, MemberKey("a", "a1"))
	e := mixedWindow(t, l, func(e *mixedEnv) {
		e.b.NoTmux = true
		restoreBoth(e)
	})
	s := stackPane{members: e.w.mounted()}
	if e.w.layout() != nil || len(s.members) != 2 {
		t.Fatalf("one stack of both: %v, %v", e.w.layout(), s.members)
	}
	if got := e.a.centerTabMenu(e.tx, s, MemberKey("b", "b1")); len(got) != 1 {
		t.Fatalf("b1's menu %v", got)
	}
	if got := e.a.centerTabMenu(e.tx, s, MemberKey("a", "a1")); len(got) != 4 {
		t.Fatalf("a1's menu %v", got)
	}
	if e.b.SplitTab(MemberKey("b", "b1"), s.id, panes.Right) || !e.a.SplitTab(MemberKey("a", "a1"), s.id, panes.Right) {
		t.Fatal("split: b1 went, or a1 did not")
	}
}

// TestMixedSelectedRow checks only the focus cell's server draws its row
// chosen in the left column (ADR-0089 §7): the other server's shown session is
// visible, not looked at.
func TestMixedSelectedRow(t *testing.T) {
	e := mixedWindow(t, twoStacks(), restoreBoth)
	if !e.a.selected("a1") || e.b.selected("b1") {
		t.Fatalf("a1 chosen %v, b1 chosen %v", e.a.selected("a1"), e.b.selected("b1"))
	}
	e.b.ShowForUser("b1")
	e.Frame()
	e.Frame()
	if e.a.selected("a1") || !e.b.selected("b1") || e.cur != e.b {
		t.Fatalf("after: a1 chosen %v, b1 chosen %v, cur b %v", e.a.selected("a1"), e.b.selected("b1"), e.cur == e.b)
	}
}

// TestMixedLastTabCloses checks a window of two servers draws its empty center
// once its last tab closes, the current server's to make a session on.
func TestMixedLastTabCloses(t *testing.T) {
	e := mixedWindow(t, panes.New([]string{MemberKey("a", "a1")}, MemberKey("a", "a1")), func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.a.CloseTab("a1")
	e.Frame()
	e.Frame()
	if len(e.w.mounted()) != 0 || !e.HasText(e.tx.SidebarNewSession()) {
		t.Fatalf("mounted %v, texts %v", e.w.mounted(), e.Texts())
	}
}

// TestMixedRestoreMovesNothing checks a server opening its remembered tabs in a
// window another's are in shows none of them in place of what shows, and the
// keyboard stays (ADR-0089 §5, §8).
func TestMixedRestoreMovesNothing(t *testing.T) {
	e := mixedWindow(t, twoStacks(), func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	focus := e.w.layout().Focus
	e.b.RestoreTabs(nil, []string{"b1", "b2"}, "b2")
	e.b.ShowRestored("b2")
	e.b.ShowRestored("b1")
	e.Frame()
	e.Frame()
	l := e.w.layout()
	if l.Focus != focus || l.FocusStack().Active != MemberKey("a", "a1") || !e.Focused("term a/a1") || e.chose(e.b) {
		t.Fatalf("focus %s (was %s), active %s, did %v", l.Focus, focus, l.FocusStack().Active, e.did)
	}
	if got := slices.Sorted(slices.Values(e.b.Mounted)); !slices.Equal(got, []string{"b1", "b2"}) {
		t.Fatalf("b %v", e.b.Mounted)
	}
}

// TestMixedHeldRename checks a held member renamed on its server's word stays
// held: its server's tabs and attach order have none of it until it opens them.
func TestMixedHeldRename(t *testing.T) {
	e := mixedWindow(t, twoStacks(), func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.b.RenameTab("b1", "b9")
	if len(e.b.Mounted) != 0 || len(e.b.AttachOrder()) != 0 || !e.w.held[MemberKey("b", "b9")] {
		t.Fatalf("b %v, attach %v, held %v", e.b.Mounted, e.b.AttachOrder(), e.w.held)
	}
}

// TestMixedReleaseHeld checks a server that opens none of its remembered tabs
// lets go of its held cells.
func TestMixedReleaseHeld(t *testing.T) {
	e := mixedWindow(t, twoStacks(), func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.b.ReleaseHeld()
	e.Frame()
	if len(e.w.held) != 0 || slices.Contains(e.w.mounted(), MemberKey("b", "b1")) || e.HasText(e.tx.ServerConnectingLine()) {
		t.Fatalf("held %v, mounted %v", e.w.held, e.w.mounted())
	}
}

// TestMixedConnectingKeepsTree checks a current server not connected yet leaves
// the others' cells in the center: its start page is for a window with none.
func TestMixedConnectingKeepsTree(t *testing.T) {
	e := mixedWindow(t, nil, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
		e.b.Start = true
	})
	e.cur = e.b
	e.Frame()
	e.Frame()
	if _, ok := e.Find("term a/a1"); !ok {
		t.Fatal("a's terminal went under b's start page")
	}
}

// TestMixedChooseServerFocus checks choosing a server with a cell takes the focus
// to it (ADR-0089 §3), and one with none leaves the focus where it is.
func TestMixedChooseServerFocus(t *testing.T) {
	e := mixedWindow(t, twoStacks(), restoreBoth)
	e.b.FocusOwn()
	if e.w.shownOf(e.b) != "b1" {
		t.Fatalf("focus on %q", e.w.shown())
	}
	e.b.CloseTab("b1")
	shown := e.w.shown()
	e.b.FocusOwn()
	if e.w.shown() != shown {
		t.Fatalf("focus moved to %q with no cell of b's", e.w.shown())
	}
}

// TestMixedCloseFollows checks closing the tab of the focus cell, which shows
// another server's tab next, makes that server the current one.
func TestMixedCloseFollows(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1")}, MemberKey("a", "a1"))
	e := mixedWindow(t, l, restoreBoth)
	e.a.userClose(MemberKey("a", "a1"))
	e.Frame()
	e.Frame()
	if e.cur != e.b || e.b.Watched() != "b1" {
		t.Fatalf("cur b %v, b watches %q", e.cur == e.b, e.b.Watched())
	}
}

// TestMixedHeldParentNoSplit checks a subagent's stack does not open beside a
// parent still held: its terminal is not drawn.
func TestMixedHeldParentNoSplit(t *testing.T) {
	e := mixedWindow(t, twoStacks(), func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	if _, ok := e.b.OpenBeside("b1", []string{"b2"}, panes.ViewTabs); ok {
		t.Fatal("a stack opened beside a held parent")
	}
}

// TestMixedNoTmuxGathers checks a server found to have no tmux has its tabs put
// in one stack, the focus and what the others show staying (ADR-0089 §7).
func TestMixedNoTmuxGathers(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1"), MemberKey("b", "b2")}, MemberKey("a", "a1"))
	right, _ := l.Split(MemberKey("b", "b1"), "s1", panes.Right)
	l.Split(MemberKey("b", "b2"), right, panes.Bottom)
	l.SetFocus("s1")
	e := mixedWindow(t, l, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
		e.b.RestoreTabs(nil, []string{"b1", "b2"}, "b1")
	})
	if len(e.w.layout().Stacks()) != 3 {
		t.Fatalf("stacks %d", len(e.w.layout().Stacks()))
	}
	e.b.NoTmux = true
	e.b.RestoreTabs(nil, e.b.Mounted, e.b.Shown)
	got := e.w.layout()
	if len(got.Stacks()) != 2 || got.Focus != "s1" || got.FocusStack().Active != MemberKey("a", "a1") {
		t.Fatalf("stacks %d, focus %s, active %s", len(got.Stacks()), got.Focus, got.FocusStack().Active)
	}
	if s := got.StackOf(MemberKey("b", "b2")); s == nil || s != got.StackOf(MemberKey("b", "b1")) || s.Active != MemberKey("b", "b1") {
		t.Fatalf("b's tabs not in one stack showing b1: %+v", s)
	}
}

// TestMixedHeldFocusLeavesNoClaim checks a focus cell still held asks nothing of
// the keyboard: the user's click elsewhere keeps it as its server opens its tabs
// (ADR-0089 §5, §8 rule 6).
func TestMixedHeldFocusLeavesNoClaim(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1")}, MemberKey("a", "a1"))
	right, _ := l.Split(MemberKey("b", "b1"), "s1", panes.Right)
	l.SetFocus(right)
	e := mixedWindow(t, l, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	if err := e.Click("term a/a1"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.did = map[*Model][]Action{}
	e.cur = e.a
	e.b.RestoreTabs(nil, []string{"b1"}, "b1")
	e.b.ShowRestored("b1")
	e.Frame()
	e.Frame()
	if !e.Focused("term a/a1") || e.chose(e.b) || e.cur != e.a {
		t.Fatalf("b's terminal took the keyboard: did %v", e.did)
	}
}

// TestMixedFocusOwnTakesKeyboard checks the user choosing a server with a cell
// in the grid the keyboard is in has the keyboard go to its cell.
func TestMixedFocusOwnTakesKeyboard(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1")}, MemberKey("a", "a1"))
	l.SetView("s1", panes.ViewGrid)
	e := mixedWindow(t, l, restoreBoth)
	if !e.Focused("term a/a1") {
		t.Fatal("the keyboard is not in a1 to start with")
	}
	e.b.FocusOwn()
	e.cur = e.b
	e.Frame()
	e.Frame()
	if !e.Focused("term b/b1") || e.w.shownOf(e.b) != "b1" {
		t.Fatalf("keyboard in b1 %v, shown %q", e.Focused("term b/b1"), e.w.shown())
	}
}

// TestMixedReleaseKeepsKeyboard checks the window's tree changing form as a
// server lets go of its held cells moves the keyboard nowhere.
func TestMixedReleaseKeepsKeyboard(t *testing.T) {
	e := mixedWindow(t, twoStacks(), func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.Key(0, ui.KeyTab)
	e.Frame()
	if e.Focused("term a/a1") {
		t.Skip("Tab leaves the keyboard in the terminal here")
	}
	e.b.ReleaseHeld()
	e.Frame()
	e.Frame()
	if e.w.layout() != nil || e.Focused("term a/a1") {
		t.Fatalf("layout %v, keyboard came to a1 %v", e.w.layout(), e.Focused("term a/a1"))
	}
}

// TestMixedJoinKeepsWhatShows checks a tab joining a stack by its server's doing
// leaves what the stack shows: one stored as cards with one member shows its tabs
// still (ADR-0089 §5).
func TestMixedJoinKeepsWhatShows(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1")}, MemberKey("a", "a1"))
	l.SetView("s1", panes.ViewOverview)
	own := panes.New([]string{"a1"}, "a1")
	own.SetView("s1", panes.ViewOverview)
	e := mixedWindow(t, l, func(e *mixedEnv) {
		e.a.RestoreTabs(own, []string{"a1"}, "a1")
	})
	if e.w.layout() == nil {
		t.Fatal("the stack stored as cards came back as no tree")
	}
	e.b.RestoreTabs(nil, []string{"b1"}, "b1")
	e.Frame()
	e.Frame()
	// One stack in its tabs is what no tree says.
	if l := e.w.layout(); l != nil || e.w.shown() != MemberKey("a", "a1") || len(e.w.mounted()) != 2 || !e.Focused("term a/a1") {
		t.Fatalf("layout %v, shown %s, mounted %v", l, e.w.shown(), e.w.mounted())
	}
}

// TestMixedNoTmuxLeavesGrid checks a grid with a server found to have no tmux
// goes to its tabs, which the user can choose again.
func TestMixedNoTmuxLeavesGrid(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1"), MemberKey("b", "b2")}, MemberKey("a", "a1"))
	l.SetView("s1", panes.ViewGrid)
	e := mixedWindow(t, l, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
		e.b.RestoreTabs(nil, []string{"b1", "b2"}, "b1")
	})
	e.b.NoTmux = true
	e.b.RestoreTabs(nil, e.b.Mounted, e.b.Shown)
	if l := e.w.layout(); l != nil && l.FocusStack().Shows() != panes.ViewTabs || e.w.shown() != MemberKey("a", "a1") ||
		!e.a.CanStackView(e.a.FocusStackID(), panes.ViewTabs) {
		t.Fatalf("layout %v, shown %s", e.w.layout(), e.w.shown())
	}
}

// TestMixedChooseHiddenTab checks choosing a server whose only tab is hidden
// behind another's brings it forward, and closing a tab the focus cell does not
// show leaves the current server as it is.
func TestMixedChooseHiddenTab(t *testing.T) {
	e := mixedWindow(t, nil, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1", "a2"}, "a1")
	})
	e.b.RestoreTabs(nil, []string{"b1"}, "b1")
	if e.b.Shown != "" || e.w.shownOf(e.a) != "a1" {
		t.Fatalf("b shows %q, a %q", e.b.Shown, e.w.shownOf(e.a))
	}
	e.b.FocusOwn()
	if e.w.shownOf(e.b) != "b1" {
		t.Fatalf("shown %q", e.w.shown())
	}
	e.cur = e.b
	e.Frame()
	e.did = map[*Model][]Action{}
	e.a.userClose(MemberKey("a", "a2"))
	e.Frame()
	e.Frame()
	if e.chose(e.a) || e.cur != e.b {
		t.Fatalf("closing a hidden tab chose a: %v", e.did)
	}
}

// TestMixedClosedHeldStaysClosed checks a held tab the user closes does not come
// back as its server opens its remembered tabs.
func TestMixedClosedHeldStaysClosed(t *testing.T) {
	e := mixedWindow(t, twoStacks(), func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.a.userClose(MemberKey("b", "b1"))
	e.b.RestoreTabs(nil, []string{"b1", "b2"}, "b1")
	// As the remembered list asks to show it too.
	e.b.ShowRestored("b1")
	if !slices.Equal(e.b.Mounted, []string{"b2"}) {
		t.Fatalf("b %v", e.b.Mounted)
	}
	if !e.b.ClosedWhileHeld("b1") {
		t.Fatal("b1 is not known as closed")
	}
	// The user opening it again: it stays as the server opens its tabs again.
	e.b.ShowTab("b1")
	if e.b.ClosedWhileHeld("b1") {
		t.Fatal("b1 opened again is still known as closed")
	}
	e.b.RestoreTabs(nil, []string{"b2", "b1"}, "b2")
	if !slices.Contains(e.b.Mounted, "b1") {
		t.Fatalf("b %v", e.b.Mounted)
	}
}

// TestMixedUploadsEach checks two servers' uploads into one grid each show their
// card.
func TestMixedUploadsEach(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1")}, MemberKey("a", "a1"))
	l.SetView("s1", panes.ViewGrid)
	e := mixedWindow(t, l, func(e *mixedEnv) {
		restoreBoth(e)
		e.a.Upload = &UploadCard{Session: "a1", Files: []PickedFile{{Name: "alpha.png", Size: 10}}}
		e.b.Upload = &UploadCard{Session: "b1", Files: []PickedFile{{Name: "beta.png", Size: 10}}}
	})
	if !e.HasText("alpha.png") || !e.HasText("beta.png") {
		t.Fatalf("texts %v", e.Texts())
	}
}

// TestMixedCloseFrontDetached checks closing the tab the focus cell shows has
// the current server follow what shows next, though its server closes it at once
// as it detaches.
func TestMixedCloseFrontDetached(t *testing.T) {
	e := mixedWindow(t, nil, restoreBoth)
	do := e.a.Do
	e.a.Do = func(act Action) {
		do(act)
		if act.Kind == DoDetach {
			e.a.CloseTab(act.Session)
		}
	}
	if e.w.shown() != MemberKey("a", "a1") {
		t.Fatalf("shown %s", e.w.shown())
	}
	e.a.userClose(MemberKey("a", "a1"))
	e.Frame()
	e.Frame()
	if e.cur != e.b || e.w.shown() != MemberKey("b", "b1") {
		t.Fatalf("cur b %v, shown %s", e.cur == e.b, e.w.shown())
	}
}

// TestMixedRestoreLeavesKeyboard checks a server opening its tabs, which turns a
// stack stored as cards to its tabs and folds the tree, leaves the keyboard where
// the user put it.
func TestMixedRestoreLeavesKeyboard(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1")}, MemberKey("a", "a1"))
	l.SetView("s1", panes.ViewOverview)
	own := panes.New([]string{"a1"}, "a1")
	own.SetView("s1", panes.ViewOverview)
	e := mixedWindow(t, l, func(e *mixedEnv) {
		e.a.RestoreTabs(own, []string{"a1"}, "a1")
	})
	e.Key(0, ui.KeyTab)
	e.Frame()
	if !e.w.kbEver {
		t.Fatal("Tab took the keyboard out of the window")
	}
	e.b.RestoreTabs(nil, []string{"b1"}, "b1")
	e.b.ShowRestored("b1")
	e.Frame()
	e.Frame()
	if e.Focused("term a/a1") || e.Focused("term b/b1") {
		t.Fatalf("a terminal took the keyboard: a1 %v, b1 %v", e.Focused("term a/a1"), e.Focused("term b/b1"))
	}
}

// TestMixedHeldFocusOpensQuietly checks a held focus cell its server opens takes
// the keyboard as the window opens, and not once the user has had it elsewhere.
func TestMixedHeldFocusOpensQuietly(t *testing.T) {
	for _, touched := range []bool{false, true} {
		l := twoStacks()
		l.SetFocus(l.Stacks()[1].ID)
		e := mixedWindow(t, l, func(e *mixedEnv) {
			e.a.RestoreTabs(nil, []string{"a1"}, "a1")
		})
		if touched {
			e.Key(0, ui.KeyTab)
			e.Frame()
			if !e.w.kbEver || e.Focused("term b/b1") {
				t.Fatalf("Tab: in the window %v", e.w.kbEver)
			}
		}
		e.b.RestoreTabs(nil, []string{"b1"}, "b1")
		e.b.ShowRestored("b1")
		e.Frame()
		e.Frame()
		if e.Focused("term b/b1") == touched {
			t.Fatalf("touched %v: b1 has the keyboard %v", touched, e.Focused("term b/b1"))
		}
	}
}

// TestMixedRenameAfterMove checks the current server follows the user's move to a
// cell its server renames before the frame ends.
func TestMixedRenameAfterMove(t *testing.T) {
	e := mixedWindow(t, twoStacks(), restoreBoth)
	e.a.FocusNextStack(1)
	e.b.RenameTab("b1", "b9")
	e.Frame()
	e.Frame()
	if e.cur != e.b || e.w.shown() != MemberKey("b", "b9") {
		t.Fatalf("cur b %v, shown %s", e.cur == e.b, e.w.shown())
	}
}

// TestMixedPlusAlone checks the + of the one stack, showing another server's tab
// than the current one's, makes the session on that server.
func TestMixedPlusAlone(t *testing.T) {
	e := mixedWindow(t, nil, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.b.FocusOwn()
	e.cur = e.b
	e.Frame()
	if err := e.Click(e.tx.SidebarNewSession()); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.cur != e.a || !e.a.forms.newOpen[newFromTabBar] {
		t.Fatalf("cur a %v, a's popover %v", e.cur == e.a, e.a.forms.newOpen)
	}
}

// TestMixedReselectTab checks clicking another server's tab as it shows takes
// that server up.
func TestMixedReselectTab(t *testing.T) {
	e := mixedWindow(t, nil, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.b.FocusOwn()
	e.cur = e.b
	e.Frame()
	if err := e.Click("a1"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.cur != e.a || !e.Focused("term a/a1") {
		t.Fatalf("keyboard in a1 %v, did %v", e.Focused("term a/a1"), e.did)
	}
}

// TestMixedUploadsOverRequest checks a request in the stack's corner gathers the
// uploads there, one over the other, rather than lie over one in its cell.
func TestMixedUploadsOverRequest(t *testing.T) {
	l := panes.New([]string{MemberKey("a", "a1"), MemberKey("b", "b1")}, MemberKey("a", "a1"))
	l.SetView("s1", panes.ViewGrid)
	e := mixedWindow(t, l, func(e *mixedEnv) {
		restoreBoth(e)
		r := tunnelRequest("en", time.Now())
		r.Session, r.Expires = "a1", time.Now().Add(time.Hour)
		e.a.Pending = []Request{r}
		e.a.Upload = &UploadCard{Session: "a1", Files: []PickedFile{{Name: "alpha.png", Size: 10}}}
		e.b.Upload = &UploadCard{Session: "b1", Files: []PickedFile{{Name: "beta.png", Size: 10}}}
	})
	a, okA := e.Find("alpha.png")
	b, okB := e.Find("beta.png")
	q, okQ := e.Find("10.0.3.12:5432")
	if !okA || !okB || !okQ {
		t.Fatalf("texts %v", e.Texts())
	}
	if a.X != b.X || max(a.Y, b.Y) >= q.Y {
		t.Fatalf("alpha %v, beta %v, request %v", a, b, q)
	}
}

// TestMixedClosedShownStaysClosed checks the held tab the user closed, the one its
// server showed last, is not shown, nor so attached, as the server opens its tabs
// into a window with no other's.
func TestMixedClosedShownStaysClosed(t *testing.T) {
	l := panes.New([]string{MemberKey("b", "b1")}, MemberKey("b", "b1"))
	e := mixedWindow(t, l, nil)
	e.a.userClose(MemberKey("b", "b1"))
	e.b.RestoreTabs(nil, []string{"b1", "b2"}, "b1")
	if e.b.Shown != "b2" || !slices.Equal(e.b.Mounted, []string{"b2"}) {
		t.Fatalf("b shows %q of %v", e.b.Shown, e.b.Mounted)
	}
}

// TestMixedOnlyOwnLeavesKeyboard checks a server whose tabs are all the window
// has, opening its remembered split, leaves the keyboard where the user put it
// under another server.
func TestMixedOnlyOwnLeavesKeyboard(t *testing.T) {
	e := mixedWindow(t, nil, func(e *mixedEnv) {
		e.a.ShowTab("x1")
	})
	e.b.FocusOwn()
	e.cur = e.b
	e.Frame()
	e.Key(0, ui.KeyTab)
	e.Frame()
	if e.Focused("term a/x1") {
		t.Skip("Tab leaves the keyboard in the terminal here")
	}
	split := panes.New([]string{"x1", "x2"}, "x2")
	split.Split("x2", "s1", panes.Right)
	e.a.RestoreTabs(split, []string{"x1", "x2"}, "x2")
	e.Frame()
	e.Frame()
	if e.Focused("term a/x1") || e.Focused("term a/x2") || e.cur != e.b {
		t.Fatalf("x1 %v, x2 %v, cur b %v", e.Focused("term a/x1"), e.Focused("term a/x2"), e.cur == e.b)
	}
}

// TestMixedClosedOutlastsSharing checks a held tab closed stays closed after the
// other server goes, and a tab its server renames to a closed one's name is open.
func TestMixedClosedOutlastsSharing(t *testing.T) {
	e := mixedWindow(t, twoStacks(), func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	e.a.userClose(MemberKey("b", "b1"))
	e.w.Remove(e.a)
	e.b.RestoreTabs(nil, []string{"b1", "b2"}, "b1")
	if e.b.Shown != "b2" || !slices.Equal(e.b.Mounted, []string{"b2"}) {
		t.Fatalf("b shows %q of %v", e.b.Shown, e.b.Mounted)
	}
	e.b.RenameTab("b2", "b1")
	if e.b.ClosedWhileHeld("b1") {
		t.Fatal("the open b1 is taken as closed")
	}
}

// TestMixedPressTerminal checks pressing the terminal that has the keyboard, under
// another server chosen in the host list, takes its server up.
func TestMixedPressTerminal(t *testing.T) {
	e := mixedWindow(t, nil, func(e *mixedEnv) {
		e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	})
	if !e.Focused("term a/a1") {
		t.Fatal("the keyboard is not in a1")
	}
	e.b.FocusOwn()
	e.cur = e.b
	e.Frame()
	if !e.Focused("term a/a1") {
		t.Fatal("choosing b moved the keyboard")
	}
	if err := e.Click("term a/a1"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.cur != e.a || !e.Focused("term a/a1") {
		t.Fatalf("cur a %v, did %v", e.cur == e.a, e.did)
	}
}

// TestMixedOpeningAfterStartPage checks the focus cell its server opens takes the
// keyboard as the window opens, though the start page's field had it before the
// window's tree came back (ADR-0089, window opening).
func TestMixedOpeningAfterStartPage(t *testing.T) {
	e := mixedWindow(t, nil, func(e *mixedEnv) {
		e.a.Start, e.b.Start = true, true
	})
	e.cur = e.b
	e.Frame()
	e.Frame()
	l := twoStacks()
	l.SetFocus(l.Stacks()[1].ID)
	e.w.Hold(l)
	e.b.FocusOwn()
	e.Frame()
	e.Frame()
	e.a.RestoreTabs(nil, []string{"a1"}, "a1")
	e.a.ShowRestored("a1")
	e.Frame()
	e.b.RestoreTabs(nil, []string{"b1"}, "b1")
	e.b.ShowRestored("b1")
	e.Frame()
	e.Frame()
	if !e.Focused("term b/b1") {
		t.Fatalf("b1 has no keyboard: kbEver %v, quiet %q", e.w.kbEver, e.w.focus.quiet)
	}
}
