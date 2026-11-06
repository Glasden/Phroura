package e2e

import (
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// cardOf finds a member's card in an overview: its title and its state word.
func cardOf(session string) drive.Selector {
	return drive.ByLabelPrefix(session + " · ").Role("button")
}

// iconTab finds a member's tab where it is only an icon: its title is all it reads as.
func iconTab(session string) drive.Selector {
	return drive.ByLabel(session).Role("tab")
}

// showsAll waits for every session's terminal to show.
func (w *terminal) showsAll(sessions ...string) {
	w.T.Helper()
	w.WaitFor("the terminals of "+strings.Join(sessions, ", "), func(t *drive.Tree) bool {
		for _, s := range sessions {
			if _, ok := boxOf(t, s); !ok {
				return false
			}
		}
		return true
	})
}

// showsNone waits for no terminal of these to show.
func (w *terminal) showsNone(sessions ...string) {
	w.T.Helper()
	w.WaitFor("no terminal of "+strings.Join(sessions, ", "), func(t *drive.Tree) bool {
		for _, s := range sessions {
			if _, ok := boxOf(t, s); ok {
				return false
			}
		}
		return true
	})
}

// TestPaneViews runs ADR-0017's views against a real tmux: side by side, every
// member's terminal shows at a size of its own, the keys go to the one chosen and to
// that session alone; an overview draws none and keeps their clients, and a card goes
// back to that member's terminal; the view comes back with the window, and the tabs
// have the whole width again.
func TestPaneViews(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	w := r.threeTabs()
	srv := r.srv
	all := []string{session, paneB, paneC}
	fullCols, fullRows := srv.grid(paneC)

	// Side by side, the keys staying with the selected member.
	w.Click(drive.ByLabel(tx.PaneViewGrid()))
	w.showsAll(all...)
	w.FocusOn("the selected cell's terminal", isTerm(paneC))
	w.typedIn(paneC, session, paneB)
	srv.until("every cell's size", func() bool {
		for _, s := range all {
			// The last row of three is as wide as the tabs were, and lower.
			if c, r := srv.grid(s); c >= fullCols && r >= fullRows {
				return false
			}
		}
		return true
	})
	w.snap("views-1-grid")

	// A click in another cell's terminal: the keys go with it, once.
	w.Click(drive.ByKey(termKey(session)))
	w.FocusOn("the cell clicked", isTerm(session))
	w.typedIn(session, paneB, paneC)
	w.showsAll(all...)

	// Its tab, as the bar has it.
	w.Click(iconTab(paneB))
	w.FocusOn("the cell of the tab clicked", isTerm(paneB))
	w.typedIn(paneB, session, paneC)

	// An overview: no terminal, each client as it was.
	w.Click(drive.ByLabel(tx.PaneViewOverview()))
	w.showsNone(all...)
	for _, s := range all {
		w.Shown("the card of "+s, cardOf(s))
		if n := srv.clients(s); n != 1 {
			t.Errorf("%d clients of %s", n, s)
		}
	}
	w.snap("views-2-overview")

	// What a card opens has the keys, in tabs, and shows at the whole width.
	w.Click(cardOf(session))
	w.showsAll(session)
	w.showsNone(paneB, paneC)
	w.FocusOn("the member of the card", isTerm(session))
	w.typedIn(session, paneB, paneC)
	srv.until("the whole width", func() bool {
		c, _ := srv.grid(session)
		return c == fullCols
	})
	w.snap("views-3-tabs")

	// The view comes back with the window: every cell, attached once, the keys in the
	// one they were in.
	w.Click(drive.ByLabel(tx.PaneViewGrid()))
	w.showsAll(all...)
	w.Close()
	w = r.start("-host", *testHost)
	w.ready(0, session)
	w.showsAll(all...)
	w.FocusOn("the selected cell's terminal", isTerm(session))
	for _, s := range all {
		srv.until("one client of "+s, func() bool { return srv.clients(s) == 1 })
	}
	w.typedIn(session, paneB, paneC)
	w.snap("views-4-restored")

	// The tabs again.
	w.Click(drive.ByLabel(tx.PaneViewTabs()))
	w.showsNone(paneB, paneC)
	w.FocusOn("the selected member", isTerm(session))
	srv.until("the whole width", func() bool {
		c, _ := srv.grid(session)
		return c == fullCols
	})
}

// TestAutoSplitChildGone has a child end its session as it starts, with the batch still
// launching: what opens the stack attaches and makes nothing, so that the session does
// not come back as an empty shell, whichever came first.
func TestAutoSplitChildGone(t *testing.T) {
	r := newRig(t)
	r.spawnPresets("grid")
	r.srv.installTUIs()
	srv := r.srv
	srv.must(`printf '#!/bin/sh\ntmux kill-session\n' > "$HOME/e2e/gone.sh" && chmod +x "$HOME/e2e/gone.sh"`)
	w := r.connect(session)
	w.Shown("the left column", sessionRow(session))
	if box, ok := w.termBox(session); !ok || box.Width < 1000 {
		w.Key("Ctrl+Shift+J")
		w.WaitFor("room for two columns", func(t *drive.Tree) bool {
			box, ok := boxOf(t, session)
			return ok && box.Width >= 1000
		})
	}
	w.FocusOn("the terminal", isTerm(session))
	srv.must(`printf '%s' ` + shellQuote(`[
		{"kind":"claude","preset":"gone","cwd":".","name":"gone","prompt":"task"},
		{"kind":"claude","preset":"tui","cwd":".","name":"kept","prompt":"task"}]`) + ` > "$HOME/e2e/batch.json"`)
	batch := srv.inPane(session, helper+` spawn --batch "$HOME/e2e/batch.json"`)
	w.answerSpawn(2, tx.CardAllow())
	batch.wait()
	kept := func() bool {
		return strings.Contains(srv.must(`tmux list-sessions -F '#{session_name}'`), "ph-phroura-e2e-2")
	}
	srv.until("the second child", kept)
	w.showsAll(session, "ph-phroura-e2e-2")
	srv.until("the first child's end", func() bool { return !srv.hasSession("ph-phroura-e2e-1") })
	// Long enough for an attach on its way to have made one.
	time.Sleep(3 * time.Second)
	if srv.hasSession("ph-phroura-e2e-1") {
		t.Error("the child that ended came back")
	}
	w.FocusOn("the parent's terminal", isTerm(session))
	w.typedIn(session, "ph-phroura-e2e-2")
}

// TestAutoSplit runs ADR-0017's setting through a real helper and tmux: a batch opens
// one stack beside its parent, attached once each, and moves no key; a later child
// joins it; closing that stack is the end of it for the round.
func TestAutoSplit(t *testing.T) {
	r := newRig(t)
	r.spawnPresets("grid")
	r.srv.installTUIs()
	srv := r.srv
	w := r.connect(session)
	w.Shown("the left column", sessionRow(session))
	if box, ok := w.termBox(session); !ok || box.Width < 1000 {
		w.Key("Ctrl+Shift+J")
		w.WaitFor("room for two columns", func(t *drive.Tree) bool {
			box, ok := boxOf(t, session)
			return ok && box.Width >= 1000
		})
	}
	w.FocusOn("the terminal", isTerm(session))

	srv.must(`mkdir -p "$HOME/e2e" && printf '%s' ` + shellQuote(`[
		{"kind":"claude","preset":"tui","cwd":".","name":"first","prompt":"task"},
		{"kind":"claude","preset":"tui","cwd":".","name":"second","prompt":"task"}]`) + ` > "$HOME/e2e/batch.json"`)
	batch := srv.inPane(session, helper+` spawn --batch "$HOME/e2e/batch.json"`)
	w.answerSpawn(2, tx.CardAllow())
	children := spawnedIn(t, batch.expect(0), 2)
	first, second := children[0].session, children[1].session
	w.showsAll(session, first, second)
	w.sideBySide(session, first)
	w.FocusOn("the parent's terminal", isTerm(session))
	w.typedIn(session, first, second)
	for _, s := range []string{first, second} {
		srv.until("one client of "+s, func() bool { return srv.clients(s) == 1 })
	}
	w.snap("autosplit-1-batch")

	// A later child joins the stack, moving no key.
	single := srv.inPane(session, tuiCmd("tui", "third", ""))
	w.answerSpawn(1, tx.CardAllow())
	joined := spawnedIn(t, single.expect(0), 1)[0]
	third := joined.session
	w.Shown("its tab", iconTab(joined.name))
	w.FocusOn("the parent's terminal", isTerm(session))
	w.typedIn(session, first, second, third)
	w.snap("autosplit-2-joined")

	// The user closes the stack: the sessions go on, and no other opens this round.
	// The last one alone has its title back.
	for _, name := range []string{children[0].name, children[1].name, joined.name} {
		w.closeTab(drive.ByLabelPrefix(name).Role("tab"))
	}
	w.showsNone(first, second, third)
	w.FocusOn("the parent's terminal", isTerm(session))
	again := srv.inPane(session, tuiCmd("tui", "fourth", ""))
	w.answerSpawn(1, tx.CardAllow())
	fourth := spawnedIn(t, again.expect(0), 1)[0]
	w.Shown("its row", sessionRow(fourth.name))
	w.Gone("a tab for it", iconTab(fourth.name))
	w.Gone("a tab for it", tabOf(fourth.name))
	w.FocusOn("the parent's terminal", isTerm(session))
}

// TestEndedChildTabs runs ADR-0019 through a real helper and tmux: a child's tab goes
// as its session ends, the stack with the last of them, moving no key; the one with
// the keyboard stays for the user to close; and with the setting off they all stay.
func TestEndedChildTabs(t *testing.T) {
	batchOf3 := func(srv *server) {
		srv.must(`mkdir -p "$HOME/e2e" && printf '%s' ` + shellQuote(`[
			{"kind":"claude","preset":"tui","cwd":".","name":"first","prompt":"task"},
			{"kind":"claude","preset":"tui","cwd":".","name":"second","prompt":"task"},
			{"kind":"claude","preset":"tui","cwd":".","name":"third","prompt":"task"}]`) + ` > "$HOME/e2e/batch.json"`)
	}
	start := func(t *testing.T, r *rig, srv *server) (*terminal, []spawned) {
		t.Helper()
		w := r.connect(session)
		w.Shown("the left column", sessionRow(session))
		if box, ok := w.termBox(session); !ok || box.Width < 1000 {
			w.Key("Ctrl+Shift+J")
			w.WaitFor("room for two columns", func(t *drive.Tree) bool {
				box, ok := boxOf(t, session)
				return ok && box.Width >= 1000
			})
		}
		w.FocusOn("the terminal", isTerm(session))
		batchOf3(srv)
		batch := srv.inPane(session, helper+` spawn --batch "$HOME/e2e/batch.json"`)
		w.answerSpawn(3, tx.CardAllow())
		children := spawnedIn(t, batch.expect(0), 3)
		// Half a window has two cells: the third is on the tab strip until one goes.
		w.showsAll(session, children[0].session, children[1].session)
		w.Shown("the third child's tab", iconTab(children[2].name))
		w.FocusOn("the parent's terminal", isTerm(session))
		return w, children
	}
	kill := func(srv *server, c spawned) {
		srv.must("tmux kill-session -t " + shellQuote("="+c.session))
	}

	t.Run("on", func(t *testing.T) {
		r := newRig(t)
		r.spawnPresets("grid")
		r.srv.installTUIs()
		srv := r.srv
		w, c := start(t, r, srv)

		// With the keyboard elsewhere, the tab and the row go, and it stays there.
		kill(srv, c[0])
		w.showsNone(c[0].session)
		w.Gone("the first child's tab", iconTab(c[0].name))
		w.Gone("the first child's row", sessionRow(c[0].name))
		w.showsAll(session, c[1].session, c[2].session)
		w.FocusOn("the parent's terminal", isTerm(session))
		w.typedIn(session, c[1].session, c[2].session)
		w.snap("ended-1-one-gone")

		// In a cell of the stack: another cell goes round it.
		w.Click(drive.ByKey(termKey(c[1].session)))
		w.FocusOn("the second child's terminal", isTerm(c[1].session))
		kill(srv, c[2])
		w.showsNone(c[2].session)
		// What runs in a child is no shell to answer a line twice: once on its screen is
		// the keys having got there.
		mark := "e2e-typed-" + unique()
		w.typeLine(c[1].session, mark)
		srv.until("the line typed in the child", func() bool { return strings.Contains(srv.screen(c[1].session), mark) })
		if strings.Contains(srv.screen(session), mark) {
			t.Error("what was typed for the child reached the parent")
		}

		// In the tab whose session ends: it stays, and the user closes it, taking the
		// stack along and giving the keyboard back to the parent.
		kill(srv, c[1])
		w.Shown("the session's end", drive.ByLabel(tx.TerminalSessionEnded()))
		w.Shown("the tab left for the user", drive.ByLabelPrefix(c[1].name).Role("tab"))
		w.snap("ended-2-keyboard-there")
		w.closeTab(drive.ByLabelPrefix(c[1].name).Role("tab"))
		w.showsNone(c[1].session)
		w.showsAll(session)
		w.FocusOn("the parent's terminal", isTerm(session))
		w.typedIn(session)

		// A round over: the next batch opens a stack of its own, and the whole of it
		// ending takes it away, the parent's keys going on.
		batchOf3(srv)
		next := srv.inPane(session, helper+` spawn --batch "$HOME/e2e/batch.json"`)
		w.answerSpawn(3, tx.CardAllow())
		d := spawnedIn(t, next.expect(0), 3)
		w.showsAll(session, d[0].session, d[1].session)
		w.FocusOn("the parent's terminal", isTerm(session))
		srv.must("tmux kill-session -t " + shellQuote("="+d[0].session) + " ';' kill-session -t " + shellQuote("="+d[1].session) + " ';' kill-session -t " + shellQuote("="+d[2].session))
		w.showsNone(d[0].session, d[1].session, d[2].session)
		w.Gone("the last child's row", sessionRow(d[2].name))
		w.FocusOn("the parent's terminal", isTerm(session))
		w.typedIn(session)
		w.snap("ended-3-stack-gone")
	})

	t.Run("off", func(t *testing.T) {
		r := newRig(t)
		r.spawnPresets("grid")
		r.subagentSettings(map[string]any{"closeEndedTabs": false})
		r.srv.installTUIs()
		srv := r.srv
		w, c := start(t, r, srv)
		kill(srv, c[0])
		w.Shown("the session's end", drive.ByLabel(tx.TerminalSessionEnded()))
		w.Shown("the tab", iconTab(c[0].name))
		w.Shown("the row", sessionRow(c[0].name))
		w.FocusOn("the parent's terminal", isTerm(session))
		w.typedIn(session)
		w.snap("ended-4-setting-off")
	})
}
