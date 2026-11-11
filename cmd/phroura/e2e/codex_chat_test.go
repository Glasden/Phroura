package e2e

import (
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// Codex can treat an immediate Enter as part of terminal typing (S7).
const codexTypedGap = 500 * time.Millisecond

func codexEchoPrompt(marker string) string { return "S7:echo " + marker }
func codexEchoReply(marker string) string  { return "reply " + marker }

// codexReplyWritten waits for the actual TUI to append a reply to its rollout.
// This also works through the control connection while the desktop is offline.
func (s *server) codexReplyWritten(home, marker string) {
	s.t.Helper()
	dir := shellQuote(path.Join(home, "sessions"))
	// The record is JSONL, including for a reply with a line break.
	reply := shellQuote(strconv.Quote(codexEchoReply(marker)))
	s.until("Codex to write "+marker, func() bool {
		_, code, err := s.run("grep -qrF --include='rollout-*.jsonl' -- " + reply + " " + dir + " 2>/dev/null")
		if err != nil {
			s.t.Fatal(err)
		}
		return code == 0
	})
}

// connectCodexChat opens the Chat of an already-running real Codex fixture.
func (r *rig) connectCodexChat(seed string) (*terminal, string) {
	r.t.Helper()
	r.quietRight()
	w := r.connect(session)
	home := r.srv.startCodexChatFixture(session)
	w.Close()
	r.writeSettings(map[string]any{
		"version": 1,
		"preview": map[string]any{"autoBrowse": false, "autoChanges": false},
		"agents":  map[string]any{"codex": map[string]any{"roots": []string{home}}},
	})
	w = r.connect(session)

	// Prime the new desktop connection with hooks from the already-running TUI.
	target := paneTarget(session)
	r.srv.must("tmux send-keys -t " + target + " -l " + shellQuote(codexEchoPrompt(seed)))
	time.Sleep(codexTypedGap)
	r.srv.must("tmux send-keys -t " + target + " Enter")
	r.srv.codexReplyWritten(home, seed)
	chat := drive.ByLabel(tx.ChatViewChat())
	w.Shown("the Codex Chat choice", chat)
	w.Click(chat)
	return w, home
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
	)
	write := func(marker string) {
		target := "tmux send-keys -t " + paneTarget(session)
		srv.must(target + " -l " + shellQuote(codexEchoPrompt(marker)))
		time.Sleep(codexTypedGap)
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
	time.Sleep(codexTypedGap)
	w.Key("Enter")
	srv.codexReplyWritten(home, history)
	chat := drive.ByLabel(tx.ChatViewChat())
	w.Shown("the Codex Chat choice", chat)
	w.showsAll(session)
	w.FocusOn("the terminal after the Codex hook", isTerm(session))
	w.Click(chat)
	w.showsNone(session)
	w.chatShows(codexEchoReply(history))
	w.FocusOn("the Chat composer", func(n drive.Node) bool { return n.Label == tx.ChatComposer() })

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
	// No hook has come since the reconnect. Sending does not wait for one: the server's
	// look at Codex's empty composer decides (ADR-0034).
	w.Gone("a wait for a Codex hook after reconnect", drive.ByLabel(tx.ChatSendUnknown()))

	write(after)
	w.chatShows(codexEchoReply(after))
	assertOnce(history, live, gap, after)
	srv.until("one client attached", func() bool { return srv.clients(session) == 1 })
	w.snap("codex-chat-2-reconnected")
}

// TestCodexChatSend sends multi-line text into a real Codex composer. It also checks
// that an idle model menu and a tool question in the same TUI take no keys from Chat.
func TestCodexChatSend(t *testing.T) {
	r := newRig(t)
	w, home := r.connectCodexChat("codex-e2e-send-seed")
	srv := r.srv

	target := paneTarget(session)
	screen := func() string { return srv.must("tmux capture-pane -p -J -t " + target) }
	chat := drive.ByLabel(tx.ChatViewChat())
	box := drive.ByLabel(tx.ChatComposer())
	send := drive.ByLabel(tx.ChatSend()).Role("button")
	writable := func() {
		w.WaitFor("the send button enabled", func(tree *drive.Tree) bool {
			nodes := tree.Find(send)
			return len(nodes) == 1 && !nodes[0].Has("disabled")
		})
	}
	submit := func() {
		defer func() {
			if !t.Failed() {
				return
			}
			out, code, err := srv.run("tmux display-message -p -t " + target +
				` '#{pane_width} #{pane_height} #{cursor_x} #{cursor_y} #{cursor_flag}' \; capture-pane -p -e -t ` + target)
			if err != nil || code != 0 {
				t.Logf("capturing the test composer's cursor failed (code %d, %v)", code, err)
				return
			}
			header, screen, _ := strings.Cut(out, "\n")
			fields := strings.Fields(header)
			lines := strings.Split(strings.TrimSuffix(screen, "\n"), "\n")
			if len(fields) != 5 {
				t.Logf("unexpected test pane metadata: %q", header)
				return
			}
			if y, err := strconv.Atoi(fields[3]); err == nil && y >= 0 && y < len(lines) {
				t.Logf("test pane %s (%d rows); cursor row %q", header, len(lines), lines[y])
			}
		}()
		writable()
		w.Click(send)
		var refused string
		w.WaitFor("the draft cleared or a refusal shown", func(tree *drive.Tree) bool {
			for _, label := range []string{tx.ChatSendComposer(), tx.ChatSendAway(), tx.ChatSendMode(), tx.ChatSendFailed(), tx.ChatSendHeld(), tx.ChatSendCommand()} {
				if len(tree.Find(drive.ByLabel(label))) != 0 {
					refused = label
					return true
				}
			}
			nodes := tree.Find(box)
			return len(nodes) == 1 && nodes[0].Value == ""
		})
		if refused != "" {
			t.Fatalf("Chat refused to send: %s", refused)
		}
	}
	typeText := func(text string) {
		if err := w.C.Type(text); err != nil {
			t.Fatal(err)
		}
	}

	w.FocusOn("the composer", func(n drive.Node) bool { return n.Label == tx.ChatComposer() })

	// The file exists so a bare final @README would open Codex's mention picker.
	srv.must("touch " + shellQuote(path.Join(path.Dir(home), "work", "README.md")))
	const first, second = "codex-e2e-multiline", "第二行 from Chat @README"
	typeText(codexEchoPrompt(first))
	w.Key("Shift+Enter")
	typeText(second)
	w.snap("codex-chat-send-before")
	submit()
	srv.codexReplyWritten(home, first+"\n"+second)

	// A slash command opened in the TUI needs no hook and leaves Chat thinking the
	// agent is idle. An unguarded Enter here selects a model.
	srv.must("tmux send-keys -t " + target + " -l /model")
	time.Sleep(codexTypedGap)
	srv.must("tmux send-keys -t " + target + " Enter")
	srv.until("the model chooser", func() bool { return strings.Contains(screen(), "Select Model and Effort") })
	const afterMenu = "codex-e2e-after-menu"
	typeText(codexEchoPrompt(afterMenu))
	writable()
	w.Click(send)
	w.Shown("the Terminal composer refusal", drive.ByLabel(tx.ChatSendComposer()))
	if got := w.One(box).Value; got != codexEchoPrompt(afterMenu) {
		t.Fatalf("the composer holds %q after refusal", got)
	}
	if !strings.Contains(screen(), "Select Model and Effort") {
		t.Fatal("Chat changed the model chooser")
	}
	srv.must("tmux send-keys -t " + target + " Escape")
	srv.until("the empty Codex composer restored", func() bool { return strings.Contains(screen(), "Ask Codex to do anything") })
	submit()
	srv.codexReplyWritten(home, afterMenu)
	w.chatShows(codexEchoReply(afterMenu))

	typeText("S7:askq")
	submit()
	srv.until("Codex's question", func() bool { return strings.Contains(screen(), "Which database should I use?") })
	w.Shown("waiting in the terminal", drive.ByLabel(tx.ChatWaiting()))
	const afterQuestion = "codex-e2e-after-question"
	typeText(codexEchoPrompt(afterQuestion))
	w.Key("Enter")
	if !w.One(send).Has("disabled") || w.One(box).Value != codexEchoPrompt(afterQuestion) {
		t.Fatal("Chat did not keep the draft while Codex was waiting")
	}
	if !strings.Contains(screen(), "Which database should I use?") {
		t.Fatal("Chat answered Codex's question")
	}
	w.Gone("the embedded prompt", drive.ByLabel(tx.ChatPrompt()))
	w.Click(drive.ByLabel(tx.ChatViewTerminal()))
	w.showsAll(session)
	srv.must("tmux send-keys -t " + target + " Enter")
	srv.codexReplyWritten(home, "question-answered")
	w.Click(chat)
	submit()
	srv.codexReplyWritten(home, afterQuestion)
	w.chatShows(codexEchoReply(afterQuestion))
	w.snap("codex-chat-send-passed")
}
