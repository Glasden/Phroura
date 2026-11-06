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
