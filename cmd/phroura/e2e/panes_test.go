package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

const (
	// paneB and paneC are the sessions beside session in these scenarios.
	paneB = "ph-e2e-2"
	paneC = "ph-e2e-3"
	// handoffMoved is past the 24 a tab has to leave its bar by to go elsewhere
	// (DESIGN §9.12).
	handoffMoved = 48
)

// threeTabs connects with session, paneB and paneC as tabs of the one stack, the
// last shown, each attached, and room for two columns.
func (r *rig) threeTabs() *terminal {
	r.t.Helper()
	w := r.connect(session)
	for _, s := range []string{paneB, paneC} {
		r.srv.must("tmux new-session -d -s " + s)
		w.Shown("the row of "+s, sessionRow(s))
		w.Click(sessionRow(s))
		w.Shown("the terminal of "+s, drive.ByKey(termKey(s)))
		r.srv.until(s+" attaching", func() bool { return r.srv.clients(s) == 1 })
	}
	if box, ok := w.termBox(paneC); !ok || box.Width < 1000 {
		w.Key("Ctrl+Shift+J")
		w.WaitFor("room for two columns", func(t *drive.Tree) bool {
			box, ok := boxOf(t, paneC)
			return ok && box.Width >= 1000
		})
	}
	return w
}

// boxOf is where a session's terminal shows, if it does.
func boxOf(t *drive.Tree, session string) (drive.Rect, bool) {
	for _, n := range t.Find(drive.ByKey(termKey(session))) {
		if n.Bounds != nil && n.Bounds.Width > 0 && n.Bounds.Height > 0 {
			return *n.Bounds, true
		}
	}
	return drive.Rect{}, false
}

func (w *terminal) termBox(session string) (drive.Rect, bool) {
	w.T.Helper()
	tree, err := w.C.Tree()
	if err != nil {
		w.T.Fatal(err)
	}
	return boxOf(tree, session)
}

// sideBySide waits for left's terminal to show left of right's, and for those
// to be the two terminals in the window.
func (w *terminal) sideBySide(left, right string, hidden ...string) {
	w.T.Helper()
	w.WaitFor(left+" left of "+right, func(t *drive.Tree) bool {
		l, ok := boxOf(t, left)
		r, rok := boxOf(t, right)
		if !ok || !rok || l.X+l.Width > r.X {
			return false
		}
		for _, h := range hidden {
			if _, shows := boxOf(t, h); shows {
				return false
			}
		}
		return true
	})
}

// input sends an event and waits for it to be drawn: a drop lands on what the
// frame before it built (S6), and the next move has to find that frame there.
func (w *terminal) input(events ...drive.Event) {
	w.T.Helper()
	for _, e := range events {
		if err := w.C.Input(e); err != nil {
			w.T.Fatal(err)
		}
		if err := w.C.Idle(5 * time.Second); err != nil {
			w.T.Fatal(err)
		}
	}
}

// pick takes a tab up and out of its bar, as the hand does, and returns where
// the pointer is.
func (w *terminal) pick(name string) (x, y float64) {
	w.T.Helper()
	x, y, ok := w.One(tabOf(name)).Center()
	if !ok {
		w.T.Fatalf("the tab of %s has no place", name)
	}
	w.input(
		drive.PointerMove(x, y),
		drive.Event{Type: "pointerDown", X: x, Y: y},
		drive.PointerMove(x, y+12),
		drive.PointerMove(x, y+handoffMoved),
	)
	return x, y + handoffMoved
}

// carry moves the pointer to a point in two moves, the second over what the first
// lit.
func (w *terminal) carry(fromX, fromY, x, y float64) {
	w.T.Helper()
	w.input(drive.PointerMove((fromX+x)/2, (fromY+y)/2), drive.PointerMove(x, y), drive.PointerMove(x+1, y))
}

func (w *terminal) letGo(x, y float64) {
	w.T.Helper()
	w.input(drive.Event{Type: "pointerUp", X: x + 1, Y: y})
}

// dropAt drags a tab to a point of the window.
func (w *terminal) dropAt(name string, x, y float64) {
	w.T.Helper()
	fromX, fromY := w.pick(name)
	w.carry(fromX, fromY, x, y)
	w.letGo(x, y)
}

// rightEdge is the point of the stack showing session that makes a new stack on
// its right.
func (w *terminal) rightEdge(session string) (x, y float64) {
	w.T.Helper()
	box, ok := w.termBox(session)
	if !ok {
		w.T.Fatalf("%s does not show", session)
	}
	return box.X + box.Width*.9, box.Y + box.Height/2
}

// closeTab closes a tab as the hand does: its middle button.
func (w *terminal) closeTab(tab drive.Selector) {
	w.T.Helper()
	// The tab closed before this one left a place the others slide into.
	if err := w.C.Idle(5 * time.Second); err != nil {
		w.T.Fatal(err)
	}
	x, y, ok := w.One(tab).Center()
	if !ok {
		w.T.Fatalf("the tab %v has no place", tab)
	}
	w.input(drive.PointerMove(x, y), drive.Event{Type: "click", X: x, Y: y, Button: "middle"})
	w.Gone("the closed tab", tab)
}

// snap leaves what the window shows, for a person to look at.
func (w *terminal) snap(name string) {
	w.T.Helper()
	if _, _, err := w.C.CaptureFile(outPath(w.T, "panes", name+".png")); err != nil {
		w.T.Errorf("capturing %s: %v", name, err)
	}
}

// typedIn types a line with the keyboard in session's terminal, and sees it reach
// that session and no other: typing into the wrong pane is the worst this can do.
func (w *terminal) typedIn(in string, others ...string) {
	w.T.Helper()
	mark := "e2e-typed-" + unique()
	w.typeLine(in, "echo "+mark)
	srv := w.r.srv
	srv.until("the line typed in "+in, func() bool { return strings.Count(srv.screen(in), mark) >= 2 })
	for _, o := range others {
		if strings.Contains(srv.screen(o), mark) {
			w.T.Errorf("what was typed for %s reached %s", in, o)
		}
	}
}

// grid is the size tmux has for a session's window.
func (s *server) grid(session string) (cols, rows int) {
	s.t.Helper()
	out := s.must("tmux display-message -p -t " + paneTarget(session) + " '#{window_width} #{window_height}'")
	if _, err := fmt.Sscan(out, &cols, &rows); err != nil {
		s.t.Fatalf("tmux says %q of %s: %v", out, session, err)
	}
	return cols, rows
}

// TestPaneGroups runs ADR-0015 against a real tmux: a tab dragged out makes a
// stack, the keys go to the terminal the user chose and to that session alone,
// each stack's terminal has its own size, a member hidden until now takes the
// size as it shows, keys move between stacks, Esc takes a drag back without
// reaching the terminal, the layout comes back with the window, and closing the
// tabs leaves one stack again.
func TestPaneGroups(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	w := r.threeTabs()
	srv := r.srv
	fullCols, fullRows := srv.grid(paneC)

	// A tab dragged to the right edge of its stack.
	x, y := w.rightEdge(paneC)
	fromX, fromY := w.pick(paneC)
	w.carry(fromX, fromY, x, y)
	w.snap("1-over-the-edge")
	w.letGo(x, y)
	w.sideBySide(paneB, paneC, session)
	w.FocusOn("the terminal of the dropped tab", isTerm(paneC))
	w.typedIn(paneC, session, paneB)
	w.snap("2-split")

	// Each column's terminal has half the width, and the height it had.
	srv.until("both columns' sizes", func() bool {
		lc, lr := srv.grid(paneB)
		rc, rr := srv.grid(paneC)
		return lc < fullCols && rc < fullCols && lr == fullRows && rr == fullRows && lc-rc >= -1 && lc-rc <= 1
	})

	// A click in the other stack's terminal: the keys go with it.
	w.Click(drive.ByKey(termKey(paneB)))
	w.FocusOn("the terminal clicked", isTerm(paneB))
	w.typedIn(paneB, session, paneC)

	// The member hidden through the split takes the column's size as it shows, and
	// the keys. Its size until then is what S6 says it may keep.
	if c, _ := srv.grid(session); c != fullCols {
		t.Logf("the hidden member has %d columns, the window had %d", c, fullCols)
	}
	w.Click(tabOf(session))
	w.sideBySide(session, paneC, paneB)
	w.FocusOn("the terminal of the tab clicked", isTerm(session))
	srv.until("the shown member's size", func() bool {
		c, _ := srv.grid(session)
		l, _ := srv.grid(paneC)
		return c >= l-1 && c <= l+1
	})
	w.typedIn(session, paneB, paneC)
	w.snap("3-hidden-member-shown")

	// The keys for the next pane, both ways.
	w.Key("Ctrl+Alt+Right")
	w.FocusOn("the next pane's terminal", isTerm(paneC))
	w.typedIn(paneC, session, paneB)
	w.Key("Ctrl+Alt+Left")
	w.FocusOn("the pane before's terminal", isTerm(session))

	// Esc takes a drag back, and neither terminal sees it.
	w.typeLine(session, "cat -v")
	w.Key("Ctrl+Alt+Right")
	w.FocusOn("the next pane's terminal", isTerm(paneC))
	w.typeLine(paneC, "cat -v")
	before, _ := w.termBox(session)
	x, y = w.rightEdge(session)
	fromX, fromY = w.pick(paneB)
	w.carry(fromX, fromY, x, y)
	w.Key("Escape")
	w.letGo(x, y)
	w.sideBySide(session, paneC, paneB)
	if now, _ := w.termBox(session); now != before {
		t.Errorf("after Esc the column is at %+v, was at %+v", now, before)
	}
	time.Sleep(time.Second)
	for _, s := range []string{session, paneC} {
		if strings.Contains(srv.screen(s), "^[") {
			t.Errorf("Esc in a drag reached %s", s)
		}
		w.Click(drive.ByKey(termKey(s)))
		w.FocusOn("the terminal of "+s, isTerm(s))
		w.Key("Ctrl+C")
	}

	// A tab onto another stack's bar joins it, and the keys go along.
	bar := w.One(tabOf(paneC))
	x, y = bar.Bounds.X+bar.Bounds.Width+60, bar.Bounds.Y+bar.Bounds.Height/2
	w.dropAt(paneB, x, y)
	w.sideBySide(session, paneB, paneC)
	w.FocusOn("the terminal of the tab that joined", isTerm(paneB))
	w.typedIn(paneB, session, paneC)
	w.Shown("the stack it left", drive.ByKey(termKey(session)))

	// The layout comes back with the window: the same columns, the keys in the same
	// one, one client each.
	w.Close()
	w = r.start("-host", *testHost)
	w.ready(0, paneB)
	w.sideBySide(session, paneB, paneC)
	w.FocusOn("the focus stack's terminal", isTerm(paneB))
	for _, s := range []string{session, paneB, paneC} {
		srv.until("one client of "+s, func() bool { return srv.clients(s) == 1 })
	}
	w.typedIn(paneB, session, paneC)
	w.snap("4-restored")

	// The member restored hidden, shown for the first time: at its column's size,
	// what tmux drew there, which a person checks in the picture.
	mark := "e2e-before-shown-" + unique()
	srv.must("tmux send-keys -t " + paneTarget(paneC) + " -l " + shellQuote("echo "+mark))
	srv.must("tmux send-keys -t " + paneTarget(paneC) + " Enter")
	srv.until("the line sent", func() bool { return strings.Count(srv.screen(paneC), mark) >= 2 })
	w.Click(tabOf(paneC))
	w.sideBySide(session, paneC, paneB)
	w.FocusOn("the member shown", isTerm(paneC))
	srv.until("its size", func() bool {
		c, _ := srv.grid(paneC)
		l, _ := srv.grid(session)
		return c >= l-1 && c <= l+1
	})
	w.snap("5-restored-hidden-member-shown")
	w.typedIn(paneC, session, paneB)

	// Closing tabs: the sessions go on, and the last tab of a stack takes it along.
	for _, s := range []string{paneC, paneB} {
		w.closeTab(tabOf(s))
	}
	w.FocusOn("the terminal left", isTerm(session))
	srv.until("the whole width again", func() bool {
		c, _ := srv.grid(session)
		return c == fullCols
	})
	w.typedIn(session)
	for _, s := range []string{paneB, paneC} {
		if !srv.hasSession(s) {
			t.Errorf("closing the tab of %s ended it", s)
		}
	}
	w.snap("6-closed")
}

// TestPanesThroughReconnect drops the connection under two stacks: both come back
// where they were, attached once each, the keys in the same one.
func TestPanesThroughReconnect(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	rl := r.throughRelay()
	w := r.threeTabs()
	x, y := w.rightEdge(paneC)
	w.dropAt(paneC, x, y)
	w.sideBySide(paneB, paneC, session)
	w.FocusOn("the terminal of the dropped tab", isTerm(paneC))
	left, _ := w.termBox(paneB)
	right, _ := w.termBox(paneC)

	mark := w.App.Mark()
	rl.cut()
	w.reconnecting()
	w.Shown("the terminal's banner", drive.ByLabel(tx.TerminalOffline()))
	rl.restore()
	w.WaitLog(mark, "connection state connected")
	w.ready(mark, paneC)
	w.Gone("the terminal's banner", drive.ByLabel(tx.TerminalOffline()))
	w.sideBySide(paneB, paneC, session)
	if now, _ := w.termBox(paneB); now != left {
		t.Errorf("the left column is at %+v, was at %+v", now, left)
	}
	if now, _ := w.termBox(paneC); now != right {
		t.Errorf("the right column is at %+v, was at %+v", now, right)
	}
	w.FocusOn("the same terminal", isTerm(paneC))
	for _, s := range []string{session, paneB, paneC} {
		r.srv.until("one client of "+s, func() bool { return r.srv.clients(s) == 1 })
	}
	w.typedIn(paneC, session, paneB)
}

// TestPaneRequestStaysWithItsSession has an agent ask from the stack without the
// focus: nothing moves, the card is not over the terminal in use, and it is there
// when the user goes to that session (ADR-0015, invariant 4).
func TestPaneRequestStaysWithItsSession(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	w := r.threeTabs()
	x, y := w.rightEdge(paneC)
	w.dropAt(paneC, x, y)
	w.sideBySide(paneB, paneC, session)
	w.Click(drive.ByKey(termKey(paneB)))
	w.FocusOn("the left column's terminal", isTerm(paneB))
	left, _ := w.termBox(paneB)
	right, _ := w.termBox(paneC)

	out := r.srv.inPane(paneC, helper+" preview https://example.com --title ext --wait 1").expect(5)
	id := requestID.FindString(out)
	if id == "" {
		t.Fatalf("no request in %q", out)
	}
	// A card floating over a terminal, the right island hidden, goes by its button.
	deny := drive.ByLabel(tx.CardDeny())
	time.Sleep(armDelay)
	w.Gone("the card, over the terminal in use", deny)
	w.FocusOn("the terminal in use", isTerm(paneB))
	w.sideBySide(paneB, paneC, session)
	if now, _ := w.termBox(paneB); now != left {
		t.Errorf("the request moved the left column to %+v from %+v", now, left)
	}
	if now, _ := w.termBox(paneC); now != right {
		t.Errorf("the request moved the right column to %+v from %+v", now, right)
	}
	w.typedIn(paneB, session, paneC)

	// With the user there, the card is its session's, and the answer reaches it.
	w.Click(drive.ByKey(termKey(paneC)))
	w.FocusOn("the right column's terminal", isTerm(paneC))
	w.Shown("the card", deny)
	time.Sleep(armDelay)
	w.FocusOn("the terminal, with the card over it", isTerm(paneC))
	waiting := r.srv.inPane(paneC, helper+" wait "+id)
	w.Click(deny)
	waiting.expect(4)
	w.Gone("the card", deny)
	w.FocusOn("the terminal, the card answered", isTerm(paneC))
}

// TestRenameLeavesTheKeyboard: renaming a session on the server is what an agent can
// do at will, and it builds the session's terminal anew. A keyboard in that terminal
// stays in it under the new name. One half way through a secret stays in the field,
// where the rest of the value goes, and none of it lands in the agent's terminal
// (invariants 3, 4).
func TestRenameLeavesTheKeyboard(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	w := r.connect(session)
	const first, second = "ph-e2e-renamed", "ph-e2e-again"
	rename := func(from, to string) {
		t.Helper()
		r.srv.must("tmux rename-session -t " + shellQuote("="+from) + " " + to)
		w.Shown("the tab of "+to, tabOf(to))
		if err := w.C.Idle(5 * time.Second); err != nil {
			t.Fatal(err)
		}
	}

	w.FocusOn("the terminal", isTerm(session))
	rename(session, first)
	w.typedIn(first)

	name := "E2E_TOKEN_" + strings.ToUpper(unique())
	start, rest := "e2e-start-"+unique(), "e2e-rest-"+unique()
	t.Cleanup(func() { r.srv.run(helper + " secret rm " + name + " --scope " + second) })
	asking := r.srv.inPane(first, helper+" secret request "+name+` --why "e2e scenario"`)
	w.Shown("the secret's field", drive.ByLabel(name))
	time.Sleep(armDelay)
	tree, err := w.C.Tree()
	if err != nil {
		t.Fatal(err)
	}
	var field drive.Node
	for _, n := range tree.Find(drive.ByLabel(name)) {
		if n.Can("setValue") {
			field = n
		}
	}
	x, y, ok := field.Center()
	if field.ID == "" || !ok {
		t.Fatalf("no field takes the value of %s", name)
	}
	w.ClickAt(x, y)
	inField := func(n drive.Node) bool { return n.ID == field.ID }
	w.FocusOn("the secret's field", inField)
	if err := w.C.Type(start); err != nil {
		t.Fatal(err)
	}

	rename(first, second)
	w.FocusOn("the secret's field, after the rename", inField)
	if err := w.C.Type(rest); err != nil {
		t.Fatal(err)
	}
	if err := w.C.Idle(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if screen := r.srv.screen(second); strings.Contains(screen, rest) || strings.Contains(screen, start) {
		t.Errorf("the value reached the agent's terminal:\n%s", screen)
	}

	w.Click(drive.ByLabel(tx.SecretSave()))
	asking.expect(0)
	sum := sha256.Sum256([]byte(start + rest))
	// As the agent asks for it: saved under what its session is called by now.
	cmd := fmt.Sprintf(`%s secret run %s -- sh -c 'printf %%s "$%s" | sha256sum'`, helper, name, name)
	if said := r.srv.inPane(second, cmd).expect(0); !strings.Contains(said, hex.EncodeToString(sum[:])) {
		t.Errorf("the field got another value: its hash is %q", said)
	}
}
