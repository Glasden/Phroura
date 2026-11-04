package e2e

import (
	"fmt"
	"strings"
	"testing"

	"phroura/internal/drive"
)

// paletteField is the command palette's input, as the focus's target.
func paletteField(n drive.Node) bool { return n.Label == tx.PalettePlaceholder() }

// searchField is the search bar's input, on tmux's history.
func searchField(n drive.Node) bool { return n.Label == tx.SearchHistory() }

// TestCommandPalette opens the palette by its key and from the title bar,
// and runs a command and a session from it: Enter does what was typed, and
// each way out gives the terminal back the keys.
func TestCommandPalette(t *testing.T) {
	r := newRig(t)
	const other = "ph-e2e-2"
	w := r.connect(session)
	r.srv.must("tmux new-session -d -s " + other)
	w.Shown("the new session's row", sessionRow(other))
	w.FocusOn("the terminal", isTerm(session))

	field := drive.ByLabel(tx.PalettePlaceholder()).Role("textField")
	w.Key("Ctrl+Shift+P")
	w.FocusOn("the palette's field", paletteField)
	w.Key("Escape")
	w.Gone("the palette", field)
	w.FocusOn("the terminal", isTerm(session))

	// Its key closes it too, and the window's other shortcuts sleep behind it.
	w.Key("Ctrl+Shift+P")
	w.FocusOn("the palette's field", paletteField)
	bar := drive.ByLabel(tx.SearchHistory()).Role("textField")
	w.Key("Ctrl+Shift+F")
	w.Key("Ctrl+Shift+P")
	w.Gone("the palette", field)
	w.FocusOn("the terminal", isTerm(session))
	w.Gone("a search bar opened behind the palette", bar)

	// A command by typing: the search bar opens and has the keys.
	w.Key("Ctrl+Shift+P")
	w.FocusOn("the palette's field", paletteField)
	if err := w.C.Type(tx.ShortcutSearch()); err != nil {
		t.Fatal(err)
	}
	w.Key("Enter")
	w.Gone("the palette", field)
	w.FocusOn("the search bar's field", searchField)
	w.Key("Escape")
	w.FocusOn("the terminal", isTerm(session))

	// A session by its name, from the title bar's entry.
	w.Click(drive.ByLabel(tx.PaletteOpen()).Role("button"))
	w.FocusOn("the palette's field", paletteField)
	if err := w.C.Type(other); err != nil {
		t.Fatal(err)
	}
	w.Key("Enter")
	w.Gone("the palette", field)
	w.Shown("its terminal", drive.ByKey(termKey(other)))
	w.FocusOn("its terminal", isTerm(other))
	if tab := w.checkedTab(); !strings.HasPrefix(tab, other+" ") {
		t.Errorf("the tab shown is %q, want %s", tab, other)
	}
}

// printMatches prints hits lines holding what it returns, the older ones
// scrolled well out of the screen. The command line does not hold it: a match
// there would count too.
func printMatches(w *terminal, hits int) string {
	w.T.Helper()
	id := unique()
	w.typeLine(session, fmt.Sprintf(`for i in $(seq %d); do printf '%%s%%s\n' e2e-ne edle-%s; seq 80; done; printf '%%s\n' printed-%s`, hits, id, id))
	w.r.srv.until("the matches printed", func() bool {
		return strings.Contains(w.r.srv.screen(session), "\nprinted-"+id)
	})
	return "e2e-needle-" + id
}

// paneInMode says whether the session's pane is in a tmux mode, copy-mode here.
func (s *server) paneInMode(session string) bool {
	s.t.Helper()
	return strings.TrimSpace(s.must("tmux display-message -p -t "+paneTarget(session)+" '#{pane_in_mode}'")) == "1"
}

// scrolled is how many rows the session's pane is scrolled back, in copy-mode.
func (s *server) scrolled(session string) string {
	s.t.Helper()
	return strings.TrimSpace(s.must("tmux display-message -p -t " + paneTarget(session) + " '#{scroll_position}'"))
}

// TestTerminalSearch searches tmux's history from the bar (ADR-0013): what
// the bar says is what copy-mode does on the server, hops go both ways, and
// each way out, Esc or a key in the terminal, takes the pane out of copy-mode.
func TestTerminalSearch(t *testing.T) {
	r := newRig(t)
	w := r.connect(session)
	// The recommended config: a click reaches tmux as a mouse event, which in
	// copy-mode must not end the search.
	r.srv.must("tmux set -g mouse on")
	needle := printMatches(w, 5)

	w.Key("Ctrl+Shift+F")
	w.FocusOn("the search bar's field", searchField)
	if err := w.C.Type(needle); err != nil {
		t.Fatal(err)
	}
	w.Shown("the newest match", drive.ByLabel("1/5"))
	if !r.srv.paneInMode(session) {
		t.Fatal("the pane is not in copy-mode with a match shown")
	}
	first := r.srv.scrolled(session)

	w.Key("Enter")
	w.Shown("an older match", drive.ByLabel("2/5"))
	if now := r.srv.scrolled(session); now == first {
		t.Errorf("Enter left the pane scrolled back %s", now)
	}
	w.Key("Shift+Enter")
	w.Shown("the newer match again", drive.ByLabel("1/5"))
	w.Click(drive.ByLabel(tx.SearchNext()))
	w.Shown("the older match by the button", drive.ByLabel("2/5"))
	w.FocusOn("the search bar's field", searchField)
	w.Click(drive.ByLabel(tx.SearchPrevious()))
	w.Shown("the newer match by the button", drive.ByLabel("1/5"))
	// Past the newest it goes round.
	w.Key("Shift+Enter")
	w.Shown("round to the oldest", drive.ByLabel("5/5"))

	// Another text starts over, and none found is said as such.
	w.Key("Ctrl+A")
	if err := w.C.Type("e2e-absent-" + unique()); err != nil {
		t.Fatal(err)
	}
	w.Shown("no matches", drive.ByLabel(tx.SearchNoResults()))
	w.Key("Ctrl+A")
	if err := w.C.Type(needle); err != nil {
		t.Fatal(err)
	}
	w.Shown("the newest match again", drive.ByLabel("1/5"))

	w.Key("Escape")
	w.Gone("the search bar", drive.ByLabel(tx.SearchClose()))
	w.FocusOn("the terminal", isTerm(session))
	r.srv.until("the pane out of copy-mode", func() bool { return !r.srv.paneInMode(session) })

	// In the terminal, a key leaves the search and is not typed: copy-mode
	// would have taken it, and the user sees the bar go.
	w.Key("Ctrl+Shift+F")
	w.FocusOn("the search bar's field", searchField)
	if err := w.C.Type(needle); err != nil {
		t.Fatal(err)
	}
	w.Shown("the newest match", drive.ByLabel("1/5"))
	term := w.One(drive.ByKey(termKey(session)))
	x, y, _ := term.Center()
	w.ClickAt(x, y)
	w.FocusOn("the terminal", isTerm(session))
	if !r.srv.paneInMode(session) {
		t.Fatal("clicking the terminal left copy-mode")
	}
	w.Key("q")
	w.Gone("the search bar", drive.ByLabel(tx.SearchClose()))
	r.srv.until("the pane out of copy-mode", func() bool { return !r.srv.paneInMode(session) })
	typed := "e2e-after-" + unique()
	w.typeLine(session, "echo "+typed)
	r.srv.until("the typed line's output", func() bool {
		return strings.Contains(r.srv.screen(session), "\n"+typed)
	})
	if strings.Contains(r.srv.screen(session), "qecho "+typed) {
		t.Error("the key that left the search reached the shell")
	}
}

// TestTerminalSearchLeftByDrop drops the connection under a search: the bar
// goes with it, and the connection coming back takes the pane out of the
// copy-mode the drop left it in, or its keys would look stuck.
func TestTerminalSearchLeftByDrop(t *testing.T) {
	r := newRig(t)
	rl := r.throughRelay()
	w := r.connect(session)
	needle := printMatches(w, 3)

	w.Key("Ctrl+Shift+F")
	w.FocusOn("the search bar's field", searchField)
	if err := w.C.Type(needle); err != nil {
		t.Fatal(err)
	}
	w.Shown("the newest match", drive.ByLabel("1/3"))

	mark := w.App.Mark()
	rl.cut()
	w.reconnecting()
	w.Gone("the search bar", drive.ByLabel(tx.SearchClose()))
	if !r.srv.paneInMode(session) {
		t.Fatal("the pane left copy-mode with nobody to tell it")
	}
	rl.restore()
	w.WaitLog(mark, "connection state connected")
	w.ready(mark, session)
	r.srv.until("the pane out of copy-mode", func() bool { return !r.srv.paneInMode(session) })
	w.FocusOn("the terminal", isTerm(session))
}
