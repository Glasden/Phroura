package e2e

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// chatSendScript stands in for Claude Code at its input box: it asks for bracketed
// pastes, as Claude Code does, and waits at a permission prompt till the file go is
// there; then, at the end of a turn, it reads n bytes as they come, its terminal raw, the
// user's prompt; then a turn runs and it reads one key, which Esc stops. It writes what
// it read. Run by a copy of bash named claude, the helper takes it for the agent. timeout
// reads in the foreground: on its own it puts the reader in a process group of its own,
// in the background, and the terminal stops it as it reads.
const chatSendScript = `set -u
rec=$1 dir=$2 n=$3
hook() {
	printf '{"hook_event_name":"%s","session_id":"` + chatSession + `","transcript_path":"%s","cwd":"/tmp","tool_name":"Bash","tool_input":{"command":"echo hi"},"prompt_id":"p2","prompt":"x"}' "$1" "$rec" | "$HOME/.phroura/bin/phroura" hook claude
}
printf '\033[?2004h'
hook PermissionRequest
printf ' Bash command\n\n   echo hi\n\n Do you want to proceed?\n \342\235\257 1. Yes\n   2. No\n'
while [ ! -e "$dir/go" ]; do sleep 0.1; done
printf '\033[2J\033[H> '
stty raw -echo
hook Stop
timeout --foreground 60 head -c "$n" > "$dir/prompt"
hook UserPromptSubmit
timeout --foreground 60 head -c 1 > "$dir/key"
hook Stop
stty sane
printf '\033[?2004l'
`

// chatSetup installs the agent's hooks in this account, as the settings page does, and
// puts back what was there as the test ends. The terminal reads them as it connects.
func (s *server) chatSetup() {
	s.t.Helper()
	const file, keep = `"$HOME/.claude/settings.json"`, `"$HOME/e2e/settings.json.kept"`
	s.must(`mkdir -p "$HOME/e2e" "$HOME/.claude" && rm -f ` + keep + ` && { [ ! -e ` + file + ` ] || cp -p ` + file + " " + keep + "; }")
	s.t.Cleanup(func() {
		s.run(`if [ -e ` + keep + ` ]; then mv -f ` + keep + " " + file + "; else rm -f " + file + "; fi")
	})
	s.must(helper + " setup --agent claude --no-docs")
}

// chatRead is a file the stand-in wrote, "" before it is there.
func (s *server) chatRead(file string) string {
	out, _, _ := s.run("base64 -w0 " + shellQuote(file) + " 2>/dev/null")
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
	if err != nil {
		return ""
	}
	return string(data)
}

// TestChatSend runs ADR-0023's sending against the real helper, tmux and SSH: the
// user's choice of the Chat puts the keyboard in its box; at a prompt Enter there sends
// nothing and the text stays; at the turn's end it reaches the agent as one paste, two
// lines and all, and Enter after it, the box empty and the keyboard where it was; as the
// agent runs, the interrupt is Esc at it.
func TestChatSend(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	w := r.connect(session)
	srv := r.srv
	// After the helper is there, and before the terminal checks its setup.
	srv.chatSetup()
	w.Close()
	w = r.start("-host", *testHost)
	// Channel A too: a hook before it listens reaches no one, and goes quietly.
	w.ready(0, session)

	file := srv.chatRecord()
	srv.must("rm -rf " + shellQuote(file[:strings.LastIndex(file, "/")]))
	srv.chatAppend(file, chatLines(t, 0, 3))
	home := strings.TrimSpace(srv.must("printf %s \"$HOME\""))
	dir := home + "/e2e/chat-send"
	text := "hello from the chat\nsecond line"
	want := "\x1b[200~" + text + "\x1b[201~\r"
	srv.must("rm -rf " + shellQuote(dir) + " && mkdir -p " + shellQuote(dir) +
		` && cp "$(command -v bash)" ` + shellQuote(dir+"/claude") +
		" && printf %s " + shellQuote(chatSendScript) + " > " + shellQuote(dir+"/agent.sh"))
	line := strings.Join([]string{shellQuote(dir + "/claude"), shellQuote(dir + "/agent.sh"), shellQuote(file), shellQuote(dir), strconv.Itoa(len(want))}, " ")
	srv.must("tmux send-keys -t " + paneTarget(session) + " -l " + shellQuote(line))
	srv.must("tmux send-keys -t " + paneTarget(session) + " Enter")

	// The user's choice: the keyboard in the box.
	w.Shown("the choice of a Chat", drive.ByLabel(tx.ChatViewChat()))
	w.Click(drive.ByLabel(tx.ChatViewChat()))
	w.chatShows("answer 2")
	box := func(n drive.Node) bool { return n.Label == tx.ChatComposer() }
	w.FocusOn("the box", box)

	// At the prompt Enter sends nothing, and the text stays.
	w.Shown("the agent waiting", drive.ByLabel(tx.ChatPromptEnter()))
	if err := w.C.Type("hello from the chat"); err != nil {
		t.Fatal(err)
	}
	w.Key("Shift+Enter")
	if err := w.C.Type("second line"); err != nil {
		t.Fatal(err)
	}
	w.Key("Enter")
	send := drive.ByLabel(tx.ChatSend()).Role("button")
	if !w.One(send).Has("disabled") {
		t.Error("send is open at a prompt")
	}
	if v := w.One(drive.ByLabel(tx.ChatComposer())).Value; v != text {
		t.Errorf("the box holds %q", v)
	}
	w.FocusOn("the box at the prompt", box)
	w.snap("chat-send-1-waiting")
	if got := srv.chatRead(dir + "/prompt"); got != "" {
		t.Fatalf("the agent read %q at its prompt", got)
	}

	// The turn's end: one paste, then Enter.
	srv.must("touch " + shellQuote(dir+"/go"))
	w.Gone("the prompt", drive.ByLabel(tx.ChatPrompt()))
	w.WaitFor("send open", func(tree *drive.Tree) bool {
		nodes := tree.Find(send)
		return len(nodes) == 1 && !nodes[0].Has("disabled")
	})
	w.Key("Enter")
	srv.until("the prompt at the agent", func() bool { return len(srv.chatRead(dir+"/prompt")) >= len(want) })
	if got := srv.chatRead(dir + "/prompt"); got != want {
		t.Errorf("the agent read %q, want %q", got, want)
	}
	w.WaitFor("the box empty", func(tree *drive.Tree) bool {
		nodes := tree.Find(drive.ByLabel(tx.ChatComposer()))
		return len(nodes) == 1 && nodes[0].Value == ""
	})
	w.FocusOn("the box after sending", box)

	// Running: the interrupt is Esc. The button turned under the pointer as the turn
	// began, and takes a click once it has been there as long as a prompt waits.
	time.Sleep(chatPromptArmed)
	w.Click(drive.ByLabel(tx.ChatInterrupt()).Role("button"))
	srv.until("Esc at the agent", func() bool { return srv.chatRead(dir+"/key") == "\x1b" })
	w.Gone("the interrupt", drive.ByLabel(tx.ChatInterrupt()).Role("button"))
	w.FocusOn("the box after the interrupt went", box)
	w.snap("chat-send-2-sent")
	srv.must("rm -rf " + shellQuote(file[:strings.LastIndex(file, "/")]) + " " + shellQuote(dir))
}
