package view

import (
	"image/color"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// stacksEnv is a window of stacks for these tests: no sessions in a left column
// to share their names with the tabs, each terminal an element labeled for its
// session in a slot labeled for it, the right island hidden unless they ask.
type stacksEnv struct {
	// before runs once ahead of the next build: what comes between a click and that.
	before func()
	*ui.Tester
	t   *testing.T
	m   *Model
	tok *theme.Tokens
	tx  locales.Messages
	did []Action
	// born is what the local state of each session's terminal slot holds: which
	// of the slots ever built it is, so that a slot built anew shows.
	born  map[string]int
	slots int
	// opening holds the sessions with no PTY yet, and own whether a terminal element
	// itself has the keyboard: Tester.Focused also says so of the slot around it.
	opening map[string]bool
	own     map[string]bool
}

func stacksWindow(t *testing.T, w, h int, l *panes.Layout, edit ...func(m *Model)) *stacksEnv {
	t.Helper()
	e := &stacksEnv{t: t, tx: locales.In("en"), born: map[string]int{}, own: map[string]bool{}}
	e.m = &Model{Panes: widget.Panes{RightHidden: true}}
	e.m.Do = func(a Action) { e.did = append(e.did, a) }
	e.m.Terminal = e.terminal
	if l != nil {
		e.m.RestoreTabs(l, l.Members(), l.FocusStack().Active)
	}
	for _, f := range edit {
		f(e.m)
	}
	e.Tester = uitest.New(t, en, w, h, func(c *ui.Context, tok *theme.Tokens) {
		e.tok = tok
		if f := e.before; f != nil {
			e.before = nil
			f()
		}
		Window(c, e.m)
	})
	e.Frame()
	e.Frame()
	return e
}

func (e *stacksEnv) terminal(c *ui.Context, slot ui.Element, session string) ui.Element {
	e.born[session] = *ui.Local(slot, "born", func() int {
		e.slots++
		return e.slots
	})
	if e.opening[session] {
		return slot.Label("slot " + session)
	}
	var v ui.Element
	slot.Label("slot " + session).Children(func() {
		v = ui.Box(c).Fill().Label("term " + session).Focusable()
	})
	e.own[session] = v.Focused()
	return v
}

// serverRename is what the controller does with a rename in a snapshot (applyTmux).
func (e *stacksEnv) serverRename(old, name string) {
	e.m.KeepKeyboard = true
	e.m.RenameTab(old, name)
	delete(e.m.Ended, name)
}

// columns is aa and bb beside cc, with the focus on the left, in stacks s1 and
// s2.
func columns() *panes.Layout {
	p := panes.New([]string{"aa", "bb", "cc"}, "aa")
	p.Split("cc", "s1", panes.Right)
	p.SetFocus("s1")
	return p
}

// sideBySide is one session in each of a row of stacks: s1, s2, and so on.
func sideBySide(names ...string) *panes.Layout {
	p := panes.New(names, names[0])
	for i, n := range names[1:] {
		id := "s1"
		if i > 0 {
			id = p.StackOf(names[i]).ID
		}
		p.Split(n, id, panes.Right)
	}
	p.SetFocus("s1")
	return p
}

// where returns the box of what shows or is labeled s.
func (e *stacksEnv) where(s string) ui.Rect {
	e.t.Helper()
	r, ok := e.Find(s)
	if !ok {
		e.t.Fatalf("no %q in %q", s, e.Texts())
	}
	return r
}

func midOf(r ui.Rect) (x, y float32) { return r.X + r.W/2, r.Y + r.H/2 }

// body is where a session's terminal lies in its stack.
func (e *stacksEnv) body(session string) ui.Rect {
	e.t.Helper()
	return e.where("slot " + session)
}

// holds reports whether s shows in the stack showing session.
func (e *stacksEnv) holds(session, s string) bool {
	e.t.Helper()
	r, ok := e.Find(s)
	if !ok {
		return false
	}
	b := e.body(session)
	x, _ := midOf(r)
	return x >= b.X && x <= b.X+b.W
}

// count is how many elements show or are labeled s.
func (e *stacksEnv) count(s string) int {
	n := 0
	for _, x := range e.Texts() {
		if x == s {
			n++
		}
	}
	return n
}

// hold presses a tab and moves it along its bar, from where it returns.
func (e *stacksEnv) hold(session string) (x, y float32) {
	e.t.Helper()
	x, y = midOf(e.where(session))
	e.Move(x, y)
	e.Press(x, y)
	e.Move(x+10, y)
	return x, y
}

// hand drags a tab out of its bar, past where its value's drag starts.
func (e *stacksEnv) hand(session string) {
	e.t.Helper()
	x, y := e.hold(session)
	e.Move(x+10, y+200)
	if d := e.m.win().tabDrag; d == nil || d.Session != session {
		e.t.Fatalf("%s did not leave its bar: %+v", session, d)
	}
	e.Move(x+10, y+210)
}

// dropAt takes the pointer there and lets go.
func (e *stacksEnv) dropAt(x, y float32) {
	e.t.Helper()
	e.Move(x, y)
	e.Move(x+1, y)
	e.Release(x+1, y)
	e.Frame()
}

func (e *stacksEnv) members(id string) []string {
	if s := e.m.Layout.Stack(id); s != nil {
		return s.Members
	}
	return nil
}

// bornOf returns a copy of born, for comparing later.
func (e *stacksEnv) bornOf(names ...string) map[string]int {
	out := map[string]int{}
	for _, n := range names {
		if e.born[n] == 0 {
			e.t.Fatalf("no slot for %s yet", n)
		}
		out[n] = e.born[n]
	}
	return out
}

func (e *stacksEnv) sameBorn(what string, was map[string]int) {
	e.t.Helper()
	for n, born := range was {
		if e.born[n] != born {
			e.t.Errorf("%s built %s's terminal slot anew: %d, was %d", what, n, e.born[n], born)
		}
	}
}

// Moving along the bar stays the bar's: the tab follows, and no value's drag
// starts.
func TestTabReorderStaysInTheBar(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	home := e.where("aa")
	x, y := e.hold("aa")
	e.Move(x+30, y)
	e.Move(x+30, y+10) // down, not past the threshold
	if e.m.win().tabDrag != nil || e.HasText(e.tx.PaneDropJoin()) {
		t.Fatalf("handed over inside the bar: %+v", e.m.win().tabDrag)
	}
	if off := e.where("aa").X - home.X; off != 30 {
		t.Fatalf("the tab moved %v along the bar, want 30", off)
	}
	e.Release(x+30, y+10)
	e.Frame()
	// Past bb's middle, so the bar's own reorder, with aa still the one shown.
	if got := e.members("s1"); !slices.Equal(got, []string{"bb", "aa"}) || e.m.Shown != "aa" || e.m.Layout.Focus != "s1" {
		t.Fatalf("members %q, shown %s, focus %s", got, e.m.Shown, e.m.Layout.Focus)
	}
	if e.m.win().tabDrag != nil {
		t.Fatalf("a drag left behind: %+v", e.m.win().tabDrag)
	}
}

// Past the threshold the same press becomes a value's drag, with no new press,
// which lands on an edge of another stack's body as a stack of its own.
func TestTabHandoffToBody(t *testing.T) {
	e := stacksWindow(t, 2560, 1392, columns())
	was := e.bornOf("cc")
	x, y := e.hold("aa")
	if e.m.win().tabDrag != nil {
		t.Fatal("handed over at once")
	}
	home := e.where("aa")
	e.Move(x+10, y+100)
	if d := e.m.win().tabDrag; d == nil || d.Session != "aa" || d.From != "s1" {
		t.Fatalf("not handed over past the threshold: %+v", d)
	}
	if got := e.where("aa"); got.X != home.X-10 {
		t.Fatalf("the tab stays shifted after the hand-over: at %v, its place %v", got.X, home.X-10)
	}
	b := e.body("cc")
	e.dropAt(b.X+b.W*.9, b.Y+b.H/2)
	if slices.Contains(e.members("s1"), "aa") {
		t.Fatalf("aa still in s1: %q", e.members("s1"))
	}
	if s := e.m.Layout.FocusStack(); s == nil || s.ID == "s1" || s.ID == "s2" || !slices.Equal(s.Members, []string{"aa"}) {
		t.Fatalf("aa did not land in a new stack with the focus: %+v", s)
	}
	if e.m.Shown != "aa" {
		t.Fatalf("shown %q", e.m.Shown)
	}
	e.Frame()
	if e.m.win().tabDrag != nil || e.HasText(e.tx.PaneDropJoin()) {
		t.Fatalf("the drag did not end: %+v", e.m.win().tabDrag)
	}
	e.sameBorn("the drop", was)
	if !e.Focused("term aa") {
		t.Fatal("the keyboard did not come to where the tab landed")
	}
}

// Dropping on another bar joins that stack; the stack emptied goes, and the
// others keep their elements.
func TestTabHandoffToBarEmptiesStack(t *testing.T) {
	p := columns()
	p.Open("dd")
	p.Split("dd", "s2", panes.Bottom)
	p.SetFocus("s1")
	e := stacksWindow(t, 2560, 1392, p)
	was := e.bornOf("dd")
	e.hand("cc")
	a := e.where("aa")
	e.dropAt(a.X+a.W+200, a.Y+a.H/2)
	if !slices.Contains(e.members("s1"), "cc") {
		t.Fatalf("cc not in s1: %q", e.members("s1"))
	}
	if e.m.Layout.Stack("s2") != nil {
		t.Fatal("the emptied stack stayed")
	}
	e.Frame()
	e.sameBorn("the drop", was)
}

// Escape ends the value's drag with nothing dropped, while the button is down.
func TestTabHandoffEscape(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	before := e.m.Layout.Clone()
	e.hand("aa")
	if !e.HasText(e.tx.PaneDropJoin()) {
		t.Fatal("the zones are not up during the drag")
	}
	// Over a bar, which always takes the value: letting go here after Escape
	// must drop nothing.
	x, y := midOf(e.where("cc"))
	e.Move(x+100, y)
	e.KeyDown(ui.KeyEscape) // no key up: its frame would hide a missing one
	if e.m.win().tabDrag != nil {
		t.Fatal("Escape did not end the drag at once")
	}
	if e.HasText(e.tx.PaneDropJoin()) {
		t.Fatal("the zones stayed after Escape")
	}
	e.Release(x+100, y)
	e.Frame()
	if !panes.Equal(before, e.m.Layout) {
		t.Fatalf("dropped after Escape: %q %q", e.members("s1"), e.members("s2"))
	}
	if e.m.win().tabDrag != nil {
		t.Fatal("the drag came back")
	}
}

// The threshold is 24 DIPs past the bar, on every side.
func TestTabHandoffThreshold(t *testing.T) {
	const at, margin = 24, 2
	for _, side := range []string{"below", "above", "right", "left"} {
		t.Run(side, func(t *testing.T) {
			e := stacksWindow(t, 1440, 900, columns())
			b, last := e.body("aa"), e.where("bb")
			// The bar's box as the tabs make it: the last title, what follows
			// it in its tab, and the list's padding.
			sm := e.tok.Height.Control - 2*theme.Space(1.25)
			top, bottom := b.Y-e.tok.Height.TabBar, b.Y
			left, right := b.X, last.X+last.W+theme.Space(1.5)+sm+theme.Space(1)+theme.Space(1.5)
			midX, midY := (left+right)/2, (top+bottom)/2
			var in, past [2]float32
			switch side {
			case "below":
				in, past = [2]float32{midX, bottom + at - margin}, [2]float32{midX, bottom + at + margin}
			case "above":
				in, past = [2]float32{midX, top - at + margin}, [2]float32{midX, top - at - margin}
			case "right":
				in, past = [2]float32{right + at - margin, midY}, [2]float32{right + at + margin, midY}
			case "left":
				in, past = [2]float32{left - at + margin, midY}, [2]float32{left - at - margin, midY}
			}
			e.hold("aa")
			e.Move(in[0], in[1])
			if e.m.win().tabDrag != nil {
				t.Fatalf("handed over at %v, inside the threshold", in)
			}
			e.Move(past[0], past[1])
			if e.m.win().tabDrag == nil {
				t.Fatalf("not handed over at %v, past the threshold", past)
			}
			e.Key(0, ui.KeyEscape)
			e.Release(past[0], past[1])
			e.Frame()
		})
	}
}

// Two stacks side by side: a tab goes straight across into the other's bar.
func TestTabHandoffSideways(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	cx, _ := midOf(e.where("cc"))
	_, y := e.hold("aa")
	e.Move(cx+80, y) // into s2's bar, the same height all the way
	if e.m.win().tabDrag == nil {
		t.Fatal("not handed over going sideways")
	}
	e.Move(cx+90, y)
	e.dropAt(cx+95, y)
	if got := e.members("s2"); !slices.Equal(got, []string{"cc", "aa"}) {
		t.Fatalf("s2 has %q", got)
	}
	if e.m.Layout.Focus != "s2" || e.m.Shown != "aa" {
		t.Fatalf("focus %s, shown %s", e.m.Layout.Focus, e.m.Shown)
	}
}

// A stack built before the dragged tab's has its zones from the frame after the
// tab left, and loses them on Escape too. The focus stack is built last.
func TestTabHandoffEscapeZonesOfEarlierStacks(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	x, y := e.hold("aa")
	e.Move(x+10, y+200)
	// No further move: the frame after the hand-over has to build them.
	if !e.holds("cc", e.tx.PaneDropJoin()) {
		t.Fatal("the earlier stack has no zones after the hand-over")
	}
	e.Move(x+10, y+210)
	e.KeyDown(ui.KeyEscape) // no key up: its frame would hide a missing one
	if e.HasText(e.tx.PaneDropJoin()) {
		t.Fatal("the earlier stack's zones stayed after Escape")
	}
	e.Release(x+10, y+210)
	e.Frame()
	if !slices.Contains(e.members("s1"), "aa") {
		t.Fatalf("aa left s1: %q", e.members("s1"))
	}
}

// Splitting, closing and dropping keep what the elements of the other stacks
// hold: a terminal's selection and scroll live there (ADR-0015).
func TestStacksSurviveSplitCloseAndDrop(t *testing.T) {
	p := sideBySide("aa", "bb", "cc")
	p.Open("dd")
	p.Move("dd", p.StackOf("cc").ID, 0)
	p.Activate(p.StackOf("cc").ID, "cc")
	p.SetFocus(p.StackOf("cc").ID)
	e := stacksWindow(t, 2560, 1392, p)
	was := e.bornOf("aa", "bb", "cc")

	if !e.m.SplitShown(panes.Bottom) {
		t.Fatal("no split")
	}
	e.Frame()
	e.sameBorn("a split", map[string]int{"aa": was["aa"], "bb": was["bb"]})

	e.m.CloseTab("bb")
	e.Frame()
	e.sameBorn("a close", map[string]int{"aa": was["aa"]})

	// The tree is aa beside dd over cc: dd goes to aa's right edge.
	dd := e.bornOf("dd")
	e.hand("dd")
	b := e.body("aa")
	e.dropAt(b.X+b.W*.9, b.Y+b.H/2)
	if e.m.Layout.StackOf("dd") == e.m.Layout.StackOf("aa") {
		t.Fatal("dd did not land on an edge")
	}
	e.Frame()
	e.sameBorn("a drop", map[string]int{"aa": was["aa"]})
	// What makes these checks mean something: a slot built anew shows.
	if e.born["dd"] == dd["dd"] {
		t.Error("dd has a new stack, and born did not tell")
	}
}

// Stacks restored together: one terminal takes the focus, the focus stack's, and
// one appearing later in another stack takes none.
func TestOnlyTheFocusStackTakesTheKeyboard(t *testing.T) {
	for _, focus := range []string{"s1", "s2", "s3"} {
		t.Run(focus, func(t *testing.T) {
			p := sideBySide("aa", "bb", "cc")
			p.SetFocus(focus)
			e := stacksWindow(t, 2560, 1392, p)
			shown := e.m.Shown
			for _, s := range []string{"aa", "bb", "cc"} {
				if got := e.Focused("term " + s); got != (s == shown) {
					t.Errorf("term %s focused %v with %s the focus stack's", s, got, shown)
				}
			}
		})
	}

	p := columns()
	e := stacksWindow(t, 1440, 900, p, func(m *Model) { m.Ended = map[string]bool{"cc": true} })
	if _, ok := e.Find("term cc"); ok || !e.Focused("term aa") {
		t.Fatalf("before: focus on aa %v", e.Focused("term aa"))
	}
	e.m.Ended = nil
	e.Frame()
	e.where("term cc")
	if e.Focused("term cc") || !e.Focused("term aa") {
		t.Fatal("a terminal appearing beside the focus stack took the keyboard")
	}
}

// What the user does in or for a stack brings the focus and the keyboard there,
// and neither goes back to where it was.
func TestFocusFollowsTheUser(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	settled := func(what, stack, session string) {
		t.Helper()
		e.Frame()
		e.Frame()
		if e.m.Layout.Focus != stack || e.m.Shown != session || !e.Focused("term "+session) {
			t.Fatalf("%s: focus %s, shown %s, term %s focused %v; want %s", what, e.m.Layout.Focus, e.m.Shown, session, e.Focused("term "+session), stack)
		}
	}
	settled("as it opens", "s1", "aa")
	if err := e.Click("term cc"); err != nil {
		t.Fatal(err)
	}
	settled("a click in a terminal", "s2", "cc")
	// A row of the left column, with the keyboard in the terminal it leaves.
	e.m.ShowTab("aa")
	settled("showing a tab", "s1", "aa")
	// A tab of another stack.
	if err := e.Click("cc"); err != nil {
		t.Fatal(err)
	}
	settled("a click on a tab", "s2", "cc")
	if err := e.Click("bb"); err != nil {
		t.Fatal(err)
	}
	settled("a click on the other's tab", "s1", "bb")
	// Keys for the next block.
	e.m.FocusNextStack(1)
	settled("the next stack", "s2", "cc")
}

// The blank part of a stack's tab bar is part of the stack: clicking it brings the
// focus and the keyboard there, as a click on a tab does, and the keyboard back
// from where the press cleared it in the stack that has the focus already.
func TestBlankOfATabBarMovesTheFocus(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	blank := func(session string) (x, y float32) {
		b := e.body(session)
		return b.X + b.W - 180, b.Y - e.tok.Height.TabBar/2
	}
	settled := func(what, stack, session string) {
		t.Helper()
		e.Frame()
		e.Frame()
		if e.m.Layout.Focus != stack || e.m.Shown != session || !e.Focused("term "+session) {
			t.Fatalf("%s: focus %s, shown %s, term %s focused %v; want %s", what, e.m.Layout.Focus, e.m.Shown, session, e.Focused("term "+session), stack)
		}
	}
	settled("as it opens", "s1", "aa")
	x, y := blank("cc")
	e.ClickAt(x, y)
	settled("another stack's blank", "s2", "cc")
	e.ClickAt(x, y)
	settled("its own blank", "s2", "cc")
	x, y = blank("aa")
	e.Press(x, y)
	if e.m.Layout.Focus != "s2" {
		t.Fatal("a press moved the focus before it let go")
	}
	e.Release(x, y)
	settled("the first stack's blank", "s1", "aa")

	// On a tab, the tab decides: the bar must not take the click as its own too.
	e.Advance(time.Second)
	if err := e.Click("bb"); err != nil {
		t.Fatal(err)
	}
	settled("a tab of the stack", "s1", "bb")
}

// Closing the focus stack's last tab leaves the keyboard in the terminal that
// gets the focus.
func TestClosingAStackMovesTheKeyboard(t *testing.T) {
	e := stacksWindow(t, 2560, 1392, sideBySide("aa", "bb", "cc"))
	e.m.CloseTab("aa")
	e.Frame()
	e.Frame()
	if e.m.Layout == nil || e.m.Shown == "aa" || e.m.Shown == "" || !e.Focused("term "+e.m.Shown) {
		t.Fatalf("shown %q focused %v", e.m.Shown, e.Focused("term "+e.m.Shown))
	}
}

// An edge a tab would not fit on is not there: no zone says so, no part of the
// body lights up, and letting go there changes nothing. An edge it would fit on,
// in the same window, does all of that.
func TestDropEdgeThatDoesNotFit(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	b := e.body("cc")
	// In the half of the body the right edge would take, and in the part the
	// bottom edge would take.
	rx, ry := int(b.X+b.W*.6), int(b.Y+b.H*.1)
	lx, ly := int(b.X+b.W*.1), int(b.Y+b.H*.9)
	rest := func(x, y int) color.RGBA { return e.Image().RGBAAt(x, y) }
	restRight, restBottom := rest(rx, ry), rest(lx, ly)

	before := e.m.Layout.Clone()
	e.hand("aa")
	if e.HasText(e.tx.PaneDropRight()) || e.HasText(e.tx.PaneDropLeft()) {
		t.Fatalf("zones for a third column in %q", e.Texts())
	}
	if !e.HasText(e.tx.PaneDropBottom()) || !e.HasText(e.tx.PaneDropTop()) || !e.HasText(e.tx.PaneDropJoin()) {
		t.Fatalf("zones missing from %q", e.Texts())
	}
	x, y := b.X+b.W*.9, b.Y+b.H/2
	e.Move(x, y)
	e.Move(x+1, y)
	if got := rest(rx, ry); got != restRight {
		t.Errorf("the edge that does not fit painted %v over %v", got, restRight)
	}
	e.Release(x+1, y)
	e.Frame()
	if !panes.Equal(before, e.m.Layout) {
		t.Fatalf("the edge that does not fit took the tab: %q %q", e.members("s1"), e.members("s2"))
	}
	if e.m.win().tabDrag != nil {
		t.Fatal("the drag did not end")
	}

	// The same with room: the bottom part lights up.
	e.hand("aa")
	x, y = b.X+b.W/2, b.Y+b.H*.9
	e.Move(x, y)
	e.Move(x+1, y)
	if got := rest(lx, ly); got == restBottom {
		t.Errorf("the edge that fits painted nothing at %d,%d", lx, ly)
	}
	if got := rest(rx, ry); got != restRight {
		t.Errorf("the bottom edge painted the top right: %v over %v", got, restRight)
	}
	e.Release(x+1, y)
	e.Frame()
	if s := e.m.Layout.StackOf("aa"); s == nil || s.ID == "s1" || s.ID == "s2" {
		t.Fatalf("the edge that fits did not take the tab: %+v", s)
	}
}

// A tab dropped on the middle of another stack's body joins it, last, and shows.
func TestDropOnBodyMiddleJoins(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	e.hand("aa")
	x, y := midOf(e.body("cc"))
	e.dropAt(x, y)
	if got := e.members("s2"); !slices.Equal(got, []string{"cc", "aa"}) || e.m.Shown != "aa" || e.m.Layout.Focus != "s2" {
		t.Fatalf("s2 has %q, shown %s, focus %s", got, e.m.Shown, e.m.Layout.Focus)
	}
	e.Frame()
	if !e.Focused("term aa") {
		t.Fatal("the keyboard did not come with the tab")
	}
}

// The drop emptying one of two stacks ends the tree, in the middle of building
// the stacks: what is left is the one stack, its tabs in the order they fell.
func TestDropEndsTheTree(t *testing.T) {
	for _, tc := range []struct {
		name, from, to string
		focus          string
	}{
		{"from the focus stack", "aa", "bb", "s1"},
		{"to the focus stack", "aa", "bb", "s2"},
		{"from the stack built first", "bb", "aa", "s1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := sideBySide("aa", "bb")
			p.SetFocus(tc.focus)
			e := stacksWindow(t, 1440, 900, p)
			e.hand(tc.from)
			x, y := midOf(e.body(tc.to))
			e.dropAt(x, y)
			if e.m.Layout != nil {
				t.Fatalf("the tree stayed: %+v", e.m.Layout)
			}
			if !slices.Equal(e.m.Mounted, []string{tc.to, tc.from}) || e.m.Shown != tc.from {
				t.Fatalf("tabs %q, shown %s", e.m.Mounted, e.m.Shown)
			}
			e.Frame()
			if !e.Focused("term " + tc.from) {
				t.Fatal("the keyboard did not come with the tab")
			}
			if e.m.win().tabDrag != nil || e.HasText(e.tx.PaneDropTop()) {
				t.Fatalf("the drag stayed: %+v", e.m.win().tabDrag)
			}
		})
	}
}

// A tab let go on its own bar, after leaving it, goes where the pointer is, with
// a tree or without.
func TestDropOnOwnBar(t *testing.T) {
	for _, tc := range []struct {
		name string
		l    func() *panes.Layout
		edit func(m *Model)
		got  func(e *stacksEnv) []string
	}{
		{"one stack", func() *panes.Layout { return nil },
			func(m *Model) { m.Mounted, m.Shown = []string{"aa", "bb", "dd"}, "aa" },
			func(e *stacksEnv) []string { return e.m.Mounted }},
		{"stacks", func() *panes.Layout {
			p := panes.New([]string{"aa", "bb", "dd", "cc"}, "aa")
			p.Split("cc", "s1", panes.Right)
			p.SetFocus("s1")
			return p
		}, func(m *Model) {}, func(e *stacksEnv) []string { return e.members("s1") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stacksWindow(t, 1440, 900, tc.l(), tc.edit)
			e.hand("aa")
			last := e.where("dd")
			e.dropAt(last.X+last.W+40, last.Y+last.H/2)
			if got := tc.got(e); !slices.Equal(got, []string{"bb", "dd", "aa"}) || e.m.Shown != "aa" {
				t.Fatalf("tabs %q, shown %s", got, e.m.Shown)
			}
		})
	}
}

// With no tree the one stack takes a drag as any other does, and its edges make
// the tree.
func TestSingleStackSplitsByDrag(t *testing.T) {
	e := stacksWindow(t, 1440, 900, nil, func(m *Model) { m.Mounted, m.Shown = []string{"aa", "bb"}, "aa" })
	if e.m.Layout != nil {
		t.Fatal("a tree from the start")
	}
	e.hand("aa")
	// A tab's own stack has no middle to join.
	if e.HasText(e.tx.PaneDropJoin()) || !e.HasText(e.tx.PaneDropRight()) {
		t.Fatalf("zones in %q", e.Texts())
	}
	b := e.body("aa")
	e.dropAt(b.X+b.W*.9, b.Y+b.H/2)
	if e.m.Layout == nil || len(e.m.Layout.Stacks()) != 2 {
		t.Fatalf("no tree: %+v", e.m.Layout)
	}
	if s := e.m.Layout.FocusStack(); !slices.Equal(s.Members, []string{"aa"}) || e.m.Shown != "aa" {
		t.Fatalf("focus stack %+v, shown %s", s, e.m.Shown)
	}
	e.Frame()
	if !e.Focused("term aa") {
		t.Fatal("the keyboard did not follow the tab")
	}
	if b := e.body("aa"); b.X < e.body("bb").X {
		t.Fatal("the right edge made a stack on the left")
	}
}

// Without tmux nothing splits, and one tab alone has nowhere to go: it only
// stays in its bar.
func TestTabsThatDoNotLeaveTheirBar(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(m *Model)
	}{
		{"no tmux", func(m *Model) { m.Mounted, m.Shown, m.NoTmux = []string{"aa", "bb"}, "aa", true }},
		{"one tab", func(m *Model) { m.Mounted, m.Shown = []string{"aa"}, "aa" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stacksWindow(t, 1440, 900, nil, tc.edit)
			x, y := e.hold("aa")
			e.Move(x+10, y+200)
			e.Move(x+10, y+210)
			if e.m.win().tabDrag != nil || e.HasText(e.tx.PaneDropRight()) {
				t.Fatalf("it left its bar: %+v", e.m.win().tabDrag)
			}
			b := e.body("aa")
			e.dropAt(b.X+b.W*.9, b.Y+b.H/2)
			if e.m.Layout != nil {
				t.Fatal("it made a tree")
			}
		})
	}
}

// A tab dropped on a bar goes between the tabs its middle falls between.
func TestDropOnBarGoesWhereThePointerIs(t *testing.T) {
	for _, tc := range []struct {
		name string
		x    func(bb, cc ui.Rect) float32
		want []string
	}{
		{"before the first", func(bb, cc ui.Rect) float32 { return bb.X + 1 }, []string{"aa", "bb", "cc"}},
		{"between", func(bb, cc ui.Rect) float32 { return cc.X + 1 }, []string{"bb", "aa", "cc"}},
		{"past the last", func(bb, cc ui.Rect) float32 { return cc.X + cc.W + 80 }, []string{"bb", "cc", "aa"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := panes.New([]string{"aa", "dd", "bb", "cc"}, "aa")
			p.Split("bb", "s1", panes.Right)
			p.Move("cc", p.StackOf("bb").ID, 1)
			p.SetFocus("s1")
			e := stacksWindow(t, 1440, 900, p)
			id := e.m.StackIDOf("bb")
			e.hand("aa")
			bb, cc := e.where("bb"), e.where("cc")
			x := tc.x(bb, cc)
			y := bb.Y + bb.H/2
			e.dropAt(x, y)
			if got := e.members(id); !slices.Equal(got, tc.want) {
				t.Fatalf("%s has %q, want %q", id, got, tc.want)
			}
		})
	}
}

// A tab going while it is dragged, closed by its agent, takes the drag along:
// its bar no longer tells of it, with or without its stack.
func TestDragEndsWithItsTab(t *testing.T) {
	for _, tc := range []struct {
		name   string
		layout func() *panes.Layout
	}{
		{"its stack stays", columns},
		{"its stack goes", func() *panes.Layout { return sideBySide("aa", "bb", "cc") }},
		{"the tree goes", func() *panes.Layout { return sideBySide("aa", "bb") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stacksWindow(t, 2560, 1392, tc.layout())
			e.hand("aa")
			e.m.CloseTab("aa")
			e.Frame()
			if e.m.win().tabDrag != nil || e.HasText(e.tx.PaneDropJoin()) || e.HasText(e.tx.PaneDropBottom()) {
				t.Fatalf("the drag stayed: %+v", e.m.win().tabDrag)
			}
			e.Release(10, 10)
			e.Frame()
			if e.m.win().tabDrag != nil {
				t.Fatal("the drag came back")
			}
		})
	}
}

// Tabs of the right island carry no value for the center: dragged over it, they
// show no zones and land nowhere, with stacks or without.
func TestRightTabsDoNotHandOff(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name   string
		layout func() *panes.Layout
	}{
		{"one stack", func() *panes.Layout { return nil }},
		{"stacks", func() *panes.Layout {
			p := panes.New([]string{"ph-atlas-1", "ph-atlas-2"}, "ph-atlas-1")
			p.Split("ph-atlas-2", "s1", panes.Right)
			p.SetFocus("s1")
			return p
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var w float32 = 1920
			var before *panes.Layout
			var m *Model
			tt := uitest.New(t, en, int(w), 1080, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					m = labelTerminal(mainModel(t, "en", c.Now(), false))
					m.Panes.RightHidden = false
					if p := tc.layout(); p != nil {
						m.RestoreTabs(p, p.Members(), p.FocusStack().Active)
						before = p.Clone()
					}
				}
				Window(c, m)
			})
			tt.Frame()
			from, ok := tt.Find(tx.TabDiffTitle("atlas-web"))
			body, ok2 := tt.Find(slotLabel)
			if !ok || !ok2 {
				t.Fatalf("no right tab or terminal in %q", tt.Texts())
			}
			tabs := len(m.Right.Tabs)
			sx, sy := midOf(from)
			tx1, ty1 := midOf(body)
			tt.Move(sx, sy)
			tt.Press(sx, sy)
			for i := 1; i <= 8; i++ {
				f := float32(i) / 8
				tt.Move(sx+(tx1-sx)*f, sy+(ty1-sy)*f)
			}
			if m.win().tabDrag != nil {
				t.Fatalf("a right tab is on its way to the center: %+v", m.win().tabDrag)
			}
			for _, s := range []string{tx.PaneDropJoin(), tx.PaneDropLeft(), tx.PaneDropRight(), tx.PaneDropTop(), tx.PaneDropBottom()} {
				if tt.HasText(s) {
					t.Errorf("a zone %q for a right tab", s)
				}
			}
			tt.Release(tx1, ty1)
			tt.Frame()
			if !panes.Equal(before, m.Layout) || len(m.Right.Tabs) != tabs {
				t.Fatalf("the drop changed something: %+v, %d right tabs", m.Layout, len(m.Right.Tabs))
			}
		})
	}
}

// The gap between stacks sets its split's ratio as it is dragged, within what
// the stacks' least sizes leave, starting from the ratio as it shows, and a
// double click halves it. The keyboard stays in the terminal.
func TestStackGapDrags(t *testing.T) {
	e := stacksWindow(t, 1440, 900, sideBySide("aa", "bb"))
	gap := func() panes.Splitter {
		t.Helper()
		s := e.m.Layout.Splitters(e.m.win().paneArea, e.m.win().paneMetrics)
		if len(s) != 1 {
			t.Fatalf("%d splitters", len(s))
		}
		return s[0]
	}
	at := func() (x, y float32) {
		a, b := e.body("aa"), e.body("bb")
		return (a.X + a.W + b.X) / 2, a.Y + a.H/2
	}
	near := func(what string, got, want float32) {
		t.Helper()
		if d := got - want; d < -.002 || d > .002 {
			t.Fatalf("%s: ratio %v, want %v", what, got, want)
		}
	}
	x, y := at()
	span := gap().Span()
	e.Move(x, y)
	e.Press(x, y)
	e.Move(x+20, y)
	near("20 along", gap().Ratio(), .5+20/span)
	e.Move(x+60, y)
	near("60 along", gap().Ratio(), .5+60/span)
	if a := e.body("aa"); a.X+a.W < x+40 {
		t.Fatalf("the stack did not follow: %+v", a)
	}
	e.Move(x-2000, y)
	if got, lo := gap().Ratio(), gap().Lo; got != lo {
		t.Fatalf("not clamped: %v, least %v", got, lo)
	}
	e.Move(x+60, y)
	e.Release(x+60, y)
	e.Frame()
	if !e.Focused("term aa") {
		t.Fatal("the gap took the keyboard")
	}

	x, y = at()
	e.ClickAt(x, y)
	e.ClickAt(x, y)
	e.Frame()
	if got := gap().Ratio(); got != .5 {
		t.Fatalf("a double click left %v", got)
	}
	if !e.Focused("term aa") {
		t.Fatal("the double click took the keyboard")
	}

	// As it shows: past what the window leaves, the drag starts from the clamp,
	// with no dead stretch.
	e.m.Layout.Root.Ratio = .99
	e.Frame()
	hi := gap().Hi
	x, y = at()
	e.Move(x, y)
	e.Press(x, y)
	e.Move(x-40, y)
	near("from the clamp", gap().Ratio(), hi-40/span)
	e.Release(x-40, y)
	e.Frame()
}

// The grid's segment does it where two cells fit, leaving the tree as it is, and
// says why it cannot where they do not.
func TestGridSegment(t *testing.T) {
	t.Run("room", func(t *testing.T) {
		e := stacksWindow(t, 2560, 1392, columns())
		shape := e.m.Layout.Stacks()
		if err := e.Click(e.tx.PaneViewGrid()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.Frame()
		if got := e.m.Layout.Stacks(); len(got) != len(shape) || e.m.Layout.Stack("s1").Shows() != panes.ViewGrid {
			t.Fatalf("stacks %+v", got)
		}
		if !e.Focused("term aa") {
			t.Error("the keyboard did not stay with the selected cell")
		}
	})
	t.Run("no room", func(t *testing.T) {
		e := stacksWindow(t, 900, 480, two())
		before := e.m.Layout.Clone()
		label := e.tx.PaneGridNoRoom(panes.MinCols, panes.MinRows)
		x, y := midOf(e.where(e.tx.PaneViewGrid()))
		// Its box says why: a disabled segment shows no tip. A click would hide it.
		e.Move(x, y)
		e.Advance(2 * time.Second)
		e.Frame()
		if !e.HasText(label) {
			t.Fatalf("no tip: %q", e.Texts())
		}
		e.ClickAt(x, y)
		e.Frame()
		e.Frame()
		if !panes.Equal(before, e.m.Layout) {
			t.Fatal("a grid with no room for it")
		}
	})
}

// The + of another stack moves the focus there first: one popover, under the
// focus stack's, and the keyboard goes to its first card.
func TestPlusOfAnotherStack(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	cc := e.where("cc")
	// Past cc's tab: its ×, the tab's padding, the list's padding, half the +.
	sm := e.tok.Height.Control - 2*theme.Space(1.25)
	x := cc.X + cc.W + theme.Space(1.5) + sm + theme.Space(1) + theme.Space(1.5) + e.tok.Button.Height/2
	e.ClickAt(x, cc.Y+cc.H/2)
	e.Frame()
	e.Frame()
	if e.m.Layout.Focus != "s2" {
		t.Fatalf("focus %s", e.m.Layout.Focus)
	}
	if got := e.count(e.tx.NewSessionOtherDir()); got != 1 {
		t.Fatalf("%d popovers", got)
	}
	if !e.Focused(e.tx.SidebarNewShellSession()) {
		t.Fatal("the popover's first card has not the keyboard")
	}
}

// The branch belongs to the focus stack's session, and shows only there,
// with how it stands to its upstream (ADR-0031).
func TestBranchOnlyInTheFocusStack(t *testing.T) {
	const branch = "feat/x"
	e := stacksWindow(t, 1440, 900, columns(), func(m *Model) {
		m.Branch, m.BranchSync = branch, GitSync{Upstream: "origin/feat/x", Ahead: 2, Behind: 1}
	})
	ahead, behind := e.tx.GitAhead(2, "origin/feat/x"), e.tx.GitBehind(1, "origin/feat/x")
	for _, s := range []string{branch, ahead, behind} {
		if e.count(s) != 1 || !e.holds("aa", s) {
			t.Fatalf("%q: %d, in aa's %v", s, e.count(s), e.holds("aa", s))
		}
	}
	if err := e.Click("term cc"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	for _, s := range []string{branch, ahead, behind} {
		if e.count(s) != 1 || !e.holds("cc", s) {
			t.Fatalf("%q: %d, in cc's %v", s, e.count(s), e.holds("cc", s))
		}
	}
	// Inside a button the arrows' words are its description.
	if r, ok := e.Find(e.tx.BranchOpenGit(branch)); !ok || r.W == 0 {
		t.Fatal("no button of the branch")
	}
	if got := gitSyncWords(e.tx, e.m.BranchSync); got != ahead+" · "+behind {
		t.Fatalf("words %q", got)
	}
	// It is the way to the session's Git tab.
	var got []Action
	e.m.Do = func(a Action) { got = append(got, a) }
	if err := e.Click(e.tx.BranchOpenGit(branch)); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	if len(got) != 1 || got[0].Kind != DoOpenChanges {
		t.Fatalf("the branch's click: %+v", got)
	}
	// Level: a check; no upstream, or not known: nothing.
	e.m.BranchSync = GitSync{Upstream: "origin/feat/x"}
	e.Frame()
	if e.count(e.tx.GitLevel("origin/feat/x")) != 1 || e.count(ahead) != 0 {
		t.Fatal("level: no check")
	}
	for _, sync := range []GitSync{{}, {Upstream: "origin/feat/x", Ahead: -1, Behind: -1}} {
		e.m.BranchSync = sync
		e.Frame()
		if e.count(e.tx.GitLevel("origin/feat/x")) != 0 || e.count(branch) != 1 {
			t.Fatalf("%+v: shows more than the branch", sync)
		}
	}
}

// A paste's progress shows with its session, wherever the focus is, and a
// request's card only in the focus stack: nothing else there is the user's now.
func TestFloatingCardsPerStack(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns(), func(m *Model) {
		m.Upload = &UploadCard{Session: "cc", Files: []PickedFile{{Name: "shot.png", Size: 10, Done: 1}}}
	})
	if e.count(e.tx.UploadTitle()) != 1 || !e.holds("cc", e.tx.UploadTitle()) {
		t.Fatalf("the upload's card: %d, in cc's %v", e.count(e.tx.UploadTitle()), e.holds("cc", e.tx.UploadTitle()))
	}
	r := tunnelRequest("en", e.Now())
	r.Session = "cc"
	e.m.Pending = []Request{r}
	e.Frame()
	if e.HasText(e.tx.CardAllow()) {
		t.Fatal("a request's card for the stack without the focus")
	}
	if e.m.Layout.Focus != "s1" || !e.Focused("term aa") {
		t.Fatal("the request moved the focus")
	}
	if err := e.Click("term cc"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	if e.count(e.tx.CardAllow()) != 1 || !e.holds("cc", e.tx.CardAllow()) {
		t.Fatalf("the card with the focus: %d, in cc's %v", e.count(e.tx.CardAllow()), e.holds("cc", e.tx.CardAllow()))
	}
	e.m.Upload.Session = "aa"
	e.Frame()
	if e.count(e.tx.UploadTitle()) != 1 || !e.holds("aa", e.tx.UploadTitle()) {
		t.Fatal("the upload's card did not go with its session")
	}
}

// Files dropped on a stack go up to the session it shows, not the focus stack's.
func TestFileDropPerStack(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	x, y := midOf(e.body("cc"))
	if !e.DropFiles(x, y, `C:\one.png`) {
		t.Fatal("nothing took the files")
	}
	e.Frame()
	e.Frame()
	var got *Action
	for i := range e.did {
		if e.did[i].Kind == DoUploadFiles {
			got = &e.did[i]
		}
	}
	if got == nil || got.Session != "cc" {
		t.Fatalf("did %+v", e.did)
	}
	if e.HasText(e.tx.UploadDrop()) {
		t.Fatal("the layer stayed after the drop")
	}
}

// Each stack's terminal goes dark with the connection.
func TestOfflinePerStack(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	if e.HasText(e.tx.TerminalOffline()) {
		t.Fatal("offline while connected")
	}
	e.m.Host.State = ConnDisconnected
	e.Frame()
	if got := e.count(e.tx.TerminalOffline()); got != 2 {
		t.Fatalf("%d banners, want one for each stack", got)
	}
}

// Beside other stacks, tabs whose titles do not fit show their icons, each named
// by its label, whichever is chosen or waiting; one stack alone scrolls instead.
func TestCompactTabs(t *testing.T) {
	names := []string{"session-one", "session-two", "session-three", "session-four", "session-five", "session-six"}
	const beside = "session-seven"
	p := panes.New(append(slices.Clone(names), beside), names[0])
	p.Split(beside, "s1", panes.Right)
	p.SetFocus("s1")
	e := stacksWindow(t, 1440, 900, p)
	control := e.tok.Height.Control
	for _, n := range names {
		if r := e.where(n); r.W > control {
			t.Fatalf("%s is %v wide, not an icon: %q", n, r.W, e.Texts())
		}
	}
	// Each bar for itself: the stack beside them has room for its title.
	if r := e.where(beside); r.W <= control {
		t.Fatalf("%s is %v wide: an icon", beside, r.W)
	}
	// Choosing another tab, in the weight of the chosen, and a status dot leave
	// that as it is.
	if err := e.Click(names[3]); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	if r := e.where(names[0]); r.W > control || e.m.Shown != names[3] {
		t.Fatalf("after a choice: %+v, shown %s", r, e.m.Shown)
	}

	one := stacksWindow(t, 1440, 900, nil, func(m *Model) { m.Mounted, m.Shown = names, names[0] })
	if r := one.where(names[1]); r.W <= control {
		t.Fatalf("one stack shows icons: %+v", r)
	}
}

// The search bar lies over the terminal it searches: it stays there as the focus
// moves away, goes with its session to another stack, and goes when another
// stack opens its own.
func TestSearchBarFollowsItsStack(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	field := e.tx.SearchHistory()
	e.Key(ctrlShift, ui.KeyF)
	e.Frame()
	e.Frame()
	if !e.m.Search.Open || e.m.Search.Session != "aa" || !e.holds("aa", field) || !e.Focused(field) {
		t.Fatalf("search %+v, in aa's %v, focused %v", e.m.Search, e.holds("aa", field), e.Focused(field))
	}
	ended := func() int {
		n := 0
		for _, a := range e.did {
			if a.Kind == DoSearchEnd {
				n++
			}
		}
		return n
	}

	if err := e.Click("term cc"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if !e.m.Search.Open || e.m.Layout.Focus != "s2" || !e.holds("aa", field) || ended() != 0 {
		t.Fatalf("the focus moving away: search %+v, focus %s, in aa's %v, ended %d", e.m.Search, e.m.Layout.Focus, e.holds("aa", field), ended())
	}
	if !e.Focused("term cc") {
		t.Fatal("the bar took the keyboard back")
	}

	// Clicking back in the bar brings the focus stack, and the keyboard stays
	// where the user put it.
	if err := e.Click(field); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.m.Layout.Focus != "s1" || !e.Focused(field) {
		t.Fatalf("a click in the bar: focus %s, field focused %v", e.m.Layout.Focus, e.Focused(field))
	}

	e.m.MoveTab("aa", "s2", 1)
	e.m.FocusStack("s1")
	e.Frame()
	e.Frame()
	if !e.m.Search.Open || !e.holds("aa", field) || e.m.StackIDOf("aa") != "s2" || ended() != 0 {
		t.Fatalf("its session moving: search %+v, in s2's %v, ended %d", e.m.Search, e.holds("aa", field), ended())
	}

	// The left stack now shows bb. Opening there ends the other: one at a time.
	e.Key(ctrlShift, ui.KeyF)
	e.Frame()
	e.Frame()
	if e.m.Search.Session != "bb" || !e.holds("bb", field) || ended() != 1 || e.count(field) != 1 {
		t.Fatalf("search %+v, ended %d, %d bars", e.m.Search, ended(), e.count(field))
	}
}

// A search ends as its session shows in no stack: another tab chosen in its
// stack. Only then.
func TestSearchEndsWhenItsSessionIsHidden(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	e.Key(ctrlShift, ui.KeyF)
	e.Frame()
	e.Frame()
	if !e.m.Search.Open {
		t.Fatal("no search")
	}
	if err := e.Click("bb"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.m.Search.Open || e.HasText(e.tx.SearchHistory()) {
		t.Fatalf("the search stayed: %+v", e.m.Search)
	}
	if !slices.Contains(e.did, Action{Kind: DoSearchEnd, Session: "aa"}) {
		t.Fatalf("did %+v", e.did)
	}
}

// Closing the bar gives the keyboard to the terminal it was over, also when the
// focus stack is another by then.
func TestSearchCloseReturnsToItsTerminal(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	e.Key(ctrlShift, ui.KeyF)
	e.Frame()
	e.Frame()
	if err := e.Click("term cc"); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	if err := e.Click(e.tx.SearchClose()); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	e.Frame()
	if e.m.Search.Open || !e.Focused("term aa") {
		t.Fatalf("search %+v, term aa focused %v", e.m.Search, e.Focused("term aa"))
	}
	if e.m.Layout.Focus != "s1" || e.m.Shown != "aa" {
		t.Fatalf("the focus stack stayed away from the keyboard: %s, shown %s", e.m.Layout.Focus, e.m.Shown)
	}
}

// The layer telling where files go lies over the stack they are over, alone.
func TestDropLayerIsTheStacks(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns())
	if e.HasText(e.tx.UploadDrop()) {
		t.Fatal("a drop layer at rest")
	}
	draw := e.m.Terminal
	e.m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
		if session == "cc" {
			*ui.Local(slot, "dropping", func() bool { return true }) = true
		}
		return draw(c, slot, session)
	}
	e.Frame()
	if e.count(e.tx.UploadDrop()) != 1 || !e.holds("cc", e.tx.UploadDrop()) {
		t.Fatalf("%d layers, in cc's %v", e.count(e.tx.UploadDrop()), e.holds("cc", e.tx.UploadDrop()))
	}
}

// What let a tab leave its bar can end while it is out: the tab beside it closes,
// or tmux goes. The drag ends there, with nothing moved.
func TestHandoffWithdrawnInTheDrag(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    func(m *Model)
		mounted []string
	}{
		{"the other tab closes", func(m *Model) { m.CloseTab("bb") }, []string{"aa"}},
		{"tmux goes", func(m *Model) { m.NoTmux = true }, []string{"aa", "bb"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stacksWindow(t, 1440, 900, nil, func(m *Model) { m.Mounted, m.Shown = []string{"aa", "bb"}, "aa" })
			e.hand("aa")
			tc.edit(e.m)
			e.Frame()
			e.Frame()
			if e.m.win().tabDrag != nil {
				t.Errorf("still dragging: %+v", e.m.win().tabDrag)
			}
			b := e.body("aa")
			e.dropAt(b.X+b.W*.9, b.Y+b.H/2)
			if e.m.Layout != nil || !slices.Equal(e.m.Mounted, tc.mounted) || e.m.Shown != "aa" {
				t.Errorf("let go: layout %+v, mounted %v, shown %s", e.m.Layout, e.m.Mounted, e.m.Shown)
			}
			// The next one is a drag like any other.
			e.Advance(time.Second)
			if err := e.Click("aa"); err != nil {
				t.Error(err)
			}
		})
	}
}

// A button in the place of the focus stack's terminal is no terminal: Esc there
// collapses the drawer, as it would with the keyboard on nothing (§8 rule 6). In a
// live terminal Esc stays the terminal's.
func TestEscOnAStandInCollapsesTheDrawer(t *testing.T) {
	e := stacksWindow(t, 1920, 1080, columns(), func(m *Model) {
		m.Panes = widget.Panes{}
		m.Right.Tabs = []RightTab{{ID: "page", Kind: TabPreview, Title: "Page"}}
		m.Right.Chosen = 0
		m.Drawer.Expanded = true
	})
	e.Key(0, ui.KeyEscape)
	e.Frame()
	if !e.m.Drawer.Expanded {
		t.Fatal("Esc in a live terminal collapsed the drawer")
	}
	e.m.Ended = map[string]bool{"cc": true}
	e.m.FocusNextStack(1)
	e.Frame()
	e.Frame()
	if !e.Focused(e.tx.TerminalReopen()) {
		t.Fatal("the keyboard is not on the button standing in for the terminal")
	}
	e.Key(0, ui.KeyEscape)
	e.Frame()
	if e.m.Drawer.Expanded {
		t.Error("Esc on the button left the drawer expanded")
	}
}

// The status bar tells the size of the terminal in the focus stack: with none
// there, what the other stack's measured is no size of anything here.
func TestStatusBarSizeNeedsATerminal(t *testing.T) {
	e := stacksWindow(t, 1440, 900, columns(), func(m *Model) { m.TermSize.Cols, m.TermSize.Rows = 107, 59 })
	if !e.holdsText("107×59") {
		t.Fatalf("no size with a terminal: %q", e.Texts())
	}
	e.m.Ended = map[string]bool{"cc": true}
	e.m.FocusNextStack(1)
	e.Frame()
	e.Frame()
	if e.holdsText("107×59") {
		t.Error("the other stack's size stays on a stack with no terminal")
	}
}

func (e *stacksEnv) holdsText(s string) bool { return slices.Contains(e.Texts(), s) }

// A rename on the server is nobody's doing here, and an agent can do it at will
// (invariant 4): the keyboard stays where the user left it. A terminal holding it
// keeps it under the new name, and nothing else gets it: not the terminal of the
// renamed session, not the one a kept tab leaves showing, not the next stack's.
func TestRenameOnTheServerLeavesTheKeyboard(t *testing.T) {
	const elsewhere = "elsewhere"
	for _, tc := range []struct {
		name     string
		layout   func() *panes.Layout
		ended    string // a kept tab, its stack's shown one
		from     string // where the keyboard is: a terminal, or elsewhere
		old, new string
		want     string // who has the keyboard after
		none     []string
	}{
		{name: "the shown session, the keyboard elsewhere", layout: columns,
			from: elsewhere, old: "aa", new: "xx", want: elsewhere, none: []string{"xx", "cc"}},
		{name: "the shown session, the keyboard in it", layout: columns,
			from: "aa", old: "aa", new: "xx", want: "xx", none: []string{"cc"}},
		{name: "a session beside it", layout: columns,
			from: "aa", old: "cc", new: "xx", want: "aa", none: []string{"xx"}},
		{name: "onto the focus stack's only tab, the keyboard elsewhere",
			layout: func() *panes.Layout {
				p := sideBySide("aa", "bb", "cc")
				p.SetFocus(p.StackOf("bb").ID)
				return p
			},
			ended: "bb", from: elsewhere, old: "aa", new: "bb", want: elsewhere, none: []string{"bb", "cc"}},
		{name: "onto the focus stack's only tab, the keyboard on it",
			layout: func() *panes.Layout {
				p := sideBySide("aa", "bb", "cc")
				p.SetFocus(p.StackOf("bb").ID)
				return p
			},
			ended: "bb", from: "stand-in", old: "aa", new: "bb", none: []string{"bb", "cc"}},
		{name: "onto a tab with another behind it, the keyboard elsewhere", layout: columns,
			ended: "aa", from: elsewhere, old: "cc", new: "aa", want: elsewhere, none: []string{"aa", "bb"}},
		{name: "no tree, the keyboard elsewhere", layout: func() *panes.Layout { return nil },
			from: elsewhere, old: "aa", new: "xx", want: elsewhere, none: []string{"xx"}},
		{name: "no tree, the keyboard in it", layout: func() *panes.Layout { return nil },
			from: "aa", old: "aa", new: "xx", want: "xx"},
		// The button is no terminal: what comes in its place is another session's.
		{name: "onto a tab with another behind it, the keyboard on it", layout: columns,
			ended: "aa", from: "stand-in", old: "cc", new: "aa", none: []string{"aa", "bb"}},
		{name: "the tab behind takes its name, the keyboard on it", layout: columns,
			ended: "aa", from: "stand-in", old: "bb", new: "aa", none: []string{"aa", "cc"}},
		// The other stack goes, the tree with it, and the terminal is built anew
		// alone in the window.
		{name: "the last other stack goes, the keyboard in it",
			layout: func() *panes.Layout { return sideBySide("aa", "cc") },
			ended:  "cc", from: "aa", old: "aa", new: "cc", want: "cc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := stacksWindow(t, 2560, 1392, tc.layout(), func(m *Model) {
				if m.Layout == nil {
					m.Mounted, m.Shown = []string{"aa", "bb"}, "aa"
				}
				if tc.ended != "" {
					m.Ended = map[string]bool{tc.ended: true}
				}
			})
			toggle := e.tx.TitleToggleSidebar()
			if tc.from == elsewhere {
				if err := e.Click(toggle); err != nil {
					t.Fatal(err)
				}
				e.Frame()
			}
			switch tc.from {
			case elsewhere:
				if !e.Focused(toggle) {
					t.Fatal("before: the control has no keyboard")
				}
			case "stand-in":
				if !e.Focused(e.tx.TerminalReopen()) {
					t.Fatal("before: the stand-in has no keyboard")
				}
			default:
				if !e.Focused("term " + tc.from) {
					t.Fatalf("before: term %s has no keyboard", tc.from)
				}
			}
			e.serverRename(tc.old, tc.new)
			e.Frame()
			e.Frame()
			e.Frame()
			switch tc.want {
			case "":
			case elsewhere:
				if !e.Focused(toggle) {
					t.Error("the control lost the keyboard")
				}
			default:
				if !e.Focused("term " + tc.want) {
					t.Errorf("term %s lost the keyboard", tc.want)
				}
			}
			for _, s := range tc.none {
				if e.Focused("term " + s) {
					t.Errorf("term %s took the keyboard", s)
				}
			}
		})
	}

	// A click has mygo build twice in its frame, and a terminal born in the first
	// still counts as born in the second.
	t.Run("as a click lets go", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, columns())
		toggle := e.tx.TitleToggleSidebar()
		r := e.where(toggle)
		x, y := r.X+r.W/2, r.Y+r.H/2
		e.Press(x, y)
		e.Frame()
		e.serverRename("aa", "xx")
		e.Release(x, y)
		e.Frame()
		e.Frame()
		if !e.Focused(toggle) || e.Focused("term xx") {
			t.Errorf("control %v, term xx %v", e.Focused(toggle), e.Focused("term xx"))
		}
	})
	// The user chooses another stack's session as a rename of a third comes in: that
	// is still theirs, and nothing shows the keyboard the way later.
	t.Run("the user's own move in the frame", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, columns())
		if err := e.Click(e.tx.TitleToggleSidebar()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.m.ShowTab("cc")
		e.serverRename("bb", "xx")
		e.Frame()
		e.Frame()
		if !e.Focused("term cc") {
			t.Error("the rename took the user's move with it")
		}
	})
	// Pressed on another stack before a build told of the rename: the keyboard is
	// where the press put it, which is no reason for the renamed one to take it.
	for _, ended := range []bool{false, true} {
		name := "a press on another stack's terminal"
		if ended {
			name = "a press on another stack's button"
		}
		t.Run(name, func(t *testing.T) {
			e := stacksWindow(t, 1440, 900, columns(), func(m *Model) {
				if ended {
					m.Ended = map[string]bool{"cc": true}
				}
			})
			target := "term cc"
			if ended {
				target = e.tx.TerminalReopen()
			}
			r := e.where(target)
			x, y := r.X+r.W/2, r.Y+r.H/2
			e.serverRename("aa", "xx")
			e.Press(x, y)
			e.Release(x, y)
			e.Frame()
			e.Frame()
			if e.Focused("term xx") || !e.Focused(target) || e.m.Layout.Focus != "s2" {
				t.Errorf("term xx %v, %s %v, focus %s", e.Focused("term xx"), target, e.Focused(target), e.m.Layout.Focus)
			}
		})
	}
	// The left column builds before the center: letting go of a row in the build
	// that tells of a rename is still the user's choosing a session.
	t.Run("a row let go as another session is renamed", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, columns(), func(m *Model) {
			m.Groups = []Group{{Project: "p", Sessions: []widget.Session{{Name: "bb", Title: "row bb", Icon: icons.SquareTerminal}}}}
		})
		r := e.where("row bb")
		x, y := r.X+r.W/2, r.Y+r.H/2
		e.Press(x, y)
		e.Frame()
		e.serverRename("cc", "xx")
		e.Release(x, y)
		e.Frame()
		e.Frame()
		if e.m.Shown != "bb" || !e.Focused("term bb") {
			t.Errorf("shown %q, term bb %v", e.m.Shown, e.Focused("term bb"))
		}
	})
	// A terminal renamed with no PTY yet appears later: it stays without the keyboard,
	// unless the user has sent it to the slot waiting for it since.
	t.Run("opening, the keyboard elsewhere", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, columns())
		toggle := e.tx.TitleToggleSidebar()
		if err := e.Click(toggle); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.opening = map[string]bool{"xx": true}
		e.serverRename("aa", "xx")
		e.Frame()
		e.Frame()
		e.opening = nil
		e.Frame()
		e.Frame()
		e.Frame()
		if !e.Focused(toggle) || e.own["xx"] {
			t.Errorf("control %v, term xx %v", e.Focused(toggle), e.own["xx"])
		}
	})
	t.Run("opening, the user comes back to it", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, columns())
		if err := e.Click(e.tx.TitleToggleSidebar()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.opening = map[string]bool{"xx": true}
		e.serverRename("aa", "xx")
		e.Frame()
		e.Frame()
		e.m.FocusNextStack(1)
		e.Frame()
		e.Frame()
		e.m.FocusNextStack(-1)
		e.Frame()
		e.Frame()
		e.opening = nil
		e.Frame()
		e.Frame()
		e.Frame()
		if !e.own["xx"] {
			t.Error("the keyboard stayed on the slot, where typing goes nowhere")
		}
	})
	// The user's own rename, from the dialog: not the server's, and a focus stack going
	// with the tab takes the keyboard to the next as closing it would.
	t.Run("the user's own", func(t *testing.T) {
		p := sideBySide("aa", "bb", "cc")
		p.SetFocus(p.StackOf("bb").ID)
		e := stacksWindow(t, 2560, 1392, p, func(m *Model) { m.Ended = map[string]bool{"bb": true} })
		e.m.RenameTab("aa", "bb")
		delete(e.m.Ended, "bb")
		e.Frame()
		e.Frame()
		if e.m.Shown == "" || !e.Focused("term "+e.m.Shown) {
			t.Errorf("shown %q has no keyboard", e.m.Shown)
		}
	})
	// It holds for what the rename changed: what the user does next moves the
	// keyboard as ever, and so does leaving the settings, where nothing was built.
	t.Run("then the user moves it", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, columns())
		if err := e.Click(e.tx.TitleToggleSidebar()); err != nil {
			t.Fatal(err)
		}
		e.Frame()
		e.serverRename("aa", "xx")
		e.Frame()
		e.Frame()
		e.m.FocusNextStack(1)
		e.Frame()
		e.Frame()
		if !e.Focused("term cc") {
			t.Error("the user's key did not bring the keyboard")
		}
	})
	t.Run("in the settings", func(t *testing.T) {
		e := stacksWindow(t, 1440, 900, columns())
		e.m.Page = PageSettings
		e.Frame()
		e.Frame()
		e.serverRename("aa", "xx")
		e.Frame()
		e.Frame()
		e.m.Page = PageMain
		e.Frame()
		e.Frame()
		if !e.Focused("term xx") {
			t.Error("leaving the settings did not bring the keyboard")
		}
	})
}
