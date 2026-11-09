package e2e

import (
	"path"
	"testing"
	"time"

	"phroura/internal/drive"
)

func codexEchoPrompt(marker string) string { return "S7:echo " + marker }
func codexEchoReply(marker string) string  { return "reply " + marker }

// codexReplyWritten waits for the actual TUI to append a reply to its rollout.
// This also works through the control connection while the desktop is offline.
func (s *server) codexReplyWritten(home, marker string) {
	s.t.Helper()
	dir := shellQuote(path.Join(home, "sessions"))
	reply := shellQuote(codexEchoReply(marker))
	s.until("Codex to write "+marker, func() bool {
		_, code, err := s.run("grep -qrF --include='rollout-*.jsonl' -- " + reply + " " + dir + " 2>/dev/null")
		if err != nil {
			s.t.Fatal(err)
		}
		return code == 0
	})
}

// TestCodexChatReconnect exercises the Windows Chat and the same Codex TUI across a
// dropped SSH connection. Codex speaks to an isolated loopback mock and writes its
// own rollout, including the turns made while the Chat is showing or disconnected.
func TestCodexChatReconnect(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	relay := r.throughRelay()
	w := r.connect(session)
	srv := r.srv
	home := srv.startCodexChatFixture(session)

	const (
		history = "codex-e2e-history"
		live    = "codex-e2e-live"
		gap     = "codex-e2e-offline"
		after   = "codex-e2e-reconnected"
		// Codex can treat an immediate Enter as part of a paste (S7).
		pasteGap = 500 * time.Millisecond
	)
	write := func(marker string) {
		target := "tmux send-keys -t " + paneTarget(session)
		srv.must(target + " -l " + shellQuote(codexEchoPrompt(marker)))
		time.Sleep(pasteGap)
		srv.must(target + " Enter")
		srv.codexReplyWritten(home, marker)
	}
	assertOnce := func(markers ...string) {
		t.Helper()
		tree, err := w.C.Tree()
		if err != nil {
			t.Fatal(err)
		}
		for _, marker := range markers {
			for _, text := range []string{codexEchoPrompt(marker), codexEchoReply(marker)} {
				if n := len(tree.Find(drive.ByLabel(text).Role("text"))); n != 1 {
					t.Errorf("%q shows %d times", text, n)
				}
			}
		}
	}

	// The first turn is already on disk when the user opens the Chat. The hook offers
	// the choice without replacing the terminal or moving the keyboard.
	w.FocusOn("the terminal", isTerm(session))
	if err := w.C.Type(codexEchoPrompt(history)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(pasteGap)
	w.Key("Enter")
	srv.codexReplyWritten(home, history)
	chat := drive.ByLabel(tx.ChatViewChat())
	w.Shown("the Codex Chat choice", chat)
	w.showsAll(session)
	w.FocusOn("the terminal after the Codex hook", isTerm(session))
	w.Click(chat)
	w.showsNone(session)
	w.chatShows(tx.ChatReadOnly())
	w.chatShows(codexEchoReply(history))
	w.FocusOn("the Chat list", func(n drive.Node) bool { return n.Label == tx.ChatList() })
	w.Gone("the composer", drive.ByLabel(tx.ChatComposer()))

	write(live)
	w.chatShows(codexEchoReply(live))
	assertOnce(history, live)
	w.snap("codex-chat-1-live")

	mark := w.App.Mark()
	relay.cut()
	w.reconnecting()
	offline := drive.ByLabel(tx.TerminalOffline())
	w.Shown("the Chat's offline banner", offline)
	w.chatShows(codexEchoReply(live))
	write(gap)
	w.Gone("the reply written offline", drive.ByLabel(codexEchoReply(gap)))

	relay.restore()
	w.WaitLog(mark, "connection state connected")
	w.connected()
	w.chatShows(codexEchoReply(gap))
	w.Gone("the Chat's offline banner", offline)
	w.showsNone(session)
	assertOnce(history, live, gap)

	write(after)
	w.chatShows(codexEchoReply(after))
	assertOnce(history, live, gap, after)
	srv.until("one client attached", func() bool { return srv.clients(session) == 1 })
	w.snap("codex-chat-2-reconnected")
}
