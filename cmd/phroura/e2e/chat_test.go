package e2e

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"phroura/internal/drive"
)

const chatSession = "8f3c2a10-aaaa-4bbb-8ccc-1234567890ab"

// chatLines are n exchanges of a record, numbered from first, as Claude Code writes them.
func chatLines(t *testing.T, first, n int) string {
	t.Helper()
	line := func(v map[string]any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data) + "\n"
	}
	var b strings.Builder
	for i := first; i < first+n; i++ {
		b.WriteString(line(map[string]any{"type": "user", "message": map[string]any{"content": fmt.Sprintf("question %d", i)}}))
		b.WriteString(line(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": fmt.Sprintf("tool-%d", i), "name": "Bash", "input": map[string]any{"command": fmt.Sprintf("echo %d", i)}},
		}}}))
		b.WriteString(line(map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": fmt.Sprintf("tool-%d", i), "content": fmt.Sprintf("output %d", i)},
		}}}))
		b.WriteString(line(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
			map[string]any{"type": "text", "text": fmt.Sprintf("answer %d", i)},
		}}}))
	}
	return b.String()
}

// chatRecord is where this account's agent keeps its record of the session.
func (s *server) chatRecord() string {
	home := strings.TrimSpace(s.must("printf %s \"$HOME\""))
	return home + "/.claude/projects/-e2e/" + chatSession + ".jsonl"
}

// chatAppend adds whole lines at once, as an agent does, in parts of what a command can
// hold: a line ending a part, the file never has half of one for long.
func (s *server) chatAppend(file, lines string) {
	s.must("mkdir -p " + shellQuote(file[:strings.LastIndex(file, "/")]))
	const most = 64 << 10
	for len(lines) > 0 {
		n := len(lines)
		if n > most {
			n = strings.LastIndex(lines[:most], "\n") + 1
		}
		s.must("printf %s " + base64.StdEncoding.EncodeToString([]byte(lines[:n])) + " | base64 -d >> " + shellQuote(file))
		lines = lines[n:]
	}
}

// chatHook reports a turn starting from a pane of the session, as the agent's hook does.
func (s *server) chatHook(session, file string) {
	input := fmt.Sprintf(`{"hook_event_name":"UserPromptSubmit","session_id":%q,"transcript_path":%q,"cwd":"/tmp","prompt_id":"p1","prompt":"task"}`, chatSession, file)
	s.inPane(session, "printf %s "+shellQuote(input)+" | "+helper+" hook claude").expect(0)
}

// chatShows waits for a row's text.
func (w *terminal) chatShows(text string) {
	w.T.Helper()
	w.Shown(text, drive.ByLabel(text))
}

// TestChat runs ADR-0023's read-only Chat against the real helper, tmux and SSH: a hook
// offers it and goes no further; the user's choice shows the record, its end first, new
// rows as they are written and old ones as the list comes to them; the terminal stays
// attached and at the pane's size under it, and takes the keys again a step away.
func TestChat(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	rl := r.throughRelay()
	w := r.connect(session)
	srv := r.srv
	file := srv.chatRecord()
	srv.must("rm -rf " + shellQuote(file[:strings.LastIndex(file, "/")]))
	srv.chatAppend(file, chatLines(t, 0, 300))

	// Offered, and that's all: the terminal keeps the window and the keyboard.
	w.FocusOn("the terminal", isTerm(session))
	srv.chatHook(session, file)
	w.Shown("the choice of a Chat", drive.ByLabel(tx.ChatViewChat()))
	w.showsAll(session)
	w.FocusOn("the terminal after the hook", isTerm(session))

	// The user's choice: the record's end, the keyboard in its box, the client still there.
	w.Click(drive.ByLabel(tx.ChatViewChat()))
	w.showsNone(session)
	w.chatShows("answer 299")
	w.FocusOn("the box", func(n drive.Node) bool { return n.Label == tx.ChatComposer() })
	if n := srv.clients(session); n != 1 {
		t.Errorf("%d clients behind the Chat", n)
	}
	w.snap("chat-1-end")

	// Rows as they are written.
	srv.chatAppend(file, chatLines(t, 300, 1))
	w.chatShows("answer 300")

	// A tool's line opens to its output, which came in a row of its own. It is in the
	// line of the segment the agent is at, which says so, in the running turn's work,
	// open (ADR-0026).
	segment := drive.ByLabel(tx.ChatDoingRun() + " · echo 300").Role("disclosure")
	w.Shown("the segment's line", segment)
	w.Click(segment)
	call := drive.ByLabel(tx.ChatItemRun() + " · echo 300").Role("disclosure")
	w.Shown("the tool's line", call)
	w.Click(call)
	w.chatShows("output 300")
	w.snap("chat-2-open")

	// The PTY follows the pane with no terminal view built to say so.
	cols, _ := srv.grid(session)
	w.Click(drive.ByLabel(tx.TitleToggleRight()))
	srv.until("the PTY at the new width", func() bool { c, _ := srv.grid(session); return c != cols })

	// Back through what the first page didn't hold, page by page, to the first row.
	if err := w.C.Focus(drive.ByLabel(tx.ChatList())); err != nil {
		t.Fatal(err)
	}
	first := drive.ByLabel("question 0")
	w.WaitFor("the first row of the record", func(tree *drive.Tree) bool {
		if len(tree.Find(first)) > 0 {
			return true
		}
		w.Key("Home")
		return false
	})
	w.Shown("the way back to the latest", drive.ByLabel(tx.ChatToLatest()))
	w.snap("chat-3-start")
	w.Click(drive.ByLabel(tx.ChatToLatest()))
	w.chatShows("answer 300")
	w.Gone("the way back to the latest", drive.ByLabel(tx.ChatToLatest()))

	// The connection going takes nothing, and what was written meanwhile comes once.
	mark := w.App.Mark()
	rl.cut()
	w.reconnecting()
	w.Shown("the Chat's banner", drive.ByLabel(tx.TerminalOffline()))
	srv.chatAppend(file, chatLines(t, 301, 2))
	rl.restore()
	w.WaitLog(mark, "connection state connected")
	w.connected()
	w.chatShows("answer 302")
	w.Gone("the Chat's banner", drive.ByLabel(tx.TerminalOffline()))
	if tree, err := w.C.Tree(); err != nil {
		t.Fatal(err)
	} else {
		// By the text: its row is a node too, and reads as more with the pointer on it.
		for _, text := range []string{"answer 300", "question 301", "answer 301", "answer 302"} {
			if n := len(tree.Find(drive.ByLabel(text).Role("text"))); n != 1 {
				t.Errorf("%s shows %d times", text, n)
			}
		}
	}
	srv.until("one client attached", func() bool { return srv.clients(session) == 1 })

	// It comes back with the window, before any hook tells of it.
	w.Close()
	w = r.start("-host", *testHost)
	w.connected()
	w.chatShows("answer 302")
	w.showsNone(session)
	srv.until("one client attached", func() bool { return srv.clients(session) == 1 })
	w.snap("chat-4-restored")

	// A record gone leaves the way back, to the terminal, with the keys.
	srv.must("rm -f " + shellQuote(file))
	w.Shown("the record's end", drive.ByLabel(tx.ChatGoneTitle()))
	w.snap("chat-5-gone")
	w.Click(drive.ByLabel(tx.ChatBackToTerminal()))
	w.showsAll(session)
	w.FocusOn("the terminal again", isTerm(session))
	w.typedIn(session)
	srv.must("rm -rf " + shellQuote(file[:strings.LastIndex(file, "/")]))
}
