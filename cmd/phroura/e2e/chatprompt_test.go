package e2e

import (
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// chatPromptScript stands in for Claude Code at a permission prompt, as S10 measured it:
// the PermissionRequest hook, the prompt on the screen a moment after, a key read. A key
// answers it, and PostToolUse says the agent runs again; Esc takes it back with no hook,
// the agent waiting still. It writes what it read to answer.
const chatPromptScript = `set -u
rec=$1 answer=$2
hook() {
	printf '{"hook_event_name":"%s","session_id":"` + chatSession + `","transcript_path":"%s","cwd":"/tmp","tool_name":"Bash","tool_input":{"command":"echo hi"}}' "$1" "$rec" | "$HOME/.phroura/bin/phroura" hook claude
}
hook PermissionRequest
sleep 0.35
cols=$(stty size); cols=${cols#* }
printf '\033[?25l\033[2J\033[H'
printf '\342\227\217 Bash(echo hi)\n\n'
printf '\033[34m'; for i in $(seq "$cols"); do printf '\342\224\200'; done; printf '\033[0m\n'
printf ' Bash command\n\n   echo hi\n\n Do you want to proceed?\n \342\235\257 1. Yes\n   2. No\n\n Esc to cancel\n'
IFS= read -rsn1 k
printf '\033[2J\033[H\033[?25h'
if [ "$k" = "$(printf '\033')" ]; then
	echo esc > "$answer"
else
	echo "key $k" > "$answer"
	hook PostToolUse
fi
`

// chatPromptArmed is past the time a prompt takes no click or Enter in (DESIGN §3.2 rule 8).
const chatPromptArmed = 800 * time.Millisecond

// chatPrompt starts the stand-in in session's pane, at its terminal, as the agent runs.
func (s *server) chatPrompt(session, record string) (answer string) {
	s.t.Helper()
	home := strings.TrimSpace(s.must("printf %s \"$HOME\""))
	script, answer := home+"/e2e/prompt.sh", home+"/e2e/prompt.answer"
	s.must("mkdir -p " + shellQuote(home+"/e2e") + " && rm -f " + shellQuote(answer) +
		" && printf %s " + shellQuote(chatPromptScript) + " > " + shellQuote(script))
	line := "bash " + shellQuote(script) + " " + shellQuote(record) + " " + shellQuote(answer)
	s.must("tmux send-keys -t " + paneTarget(session) + " -l " + shellQuote(line))
	s.must("tmux send-keys -t " + paneTarget(session) + " Enter")
	return answer
}

// TestChatPrompt runs ADR-0023's prompt in the Chat against the real helper, tmux and
// SSH: the hook says the agent waits and the screen says where its prompt is; the rows
// show under the list with the keyboard where it was, and the pointer reaches nothing
// through them; Enter in the list or in the empty box, or a click, takes the user in, the
// keys reach the agent,
// and the keyboard comes back to the empty box as the prompt goes (ADR-0034), by the hook
// or, after Esc, by the screen alone. The pane's size stays as it was all along.
func TestChatPrompt(t *testing.T) {
	r := newRig(t)
	r.quietRight()
	w := r.connect(session)
	srv := r.srv
	file := srv.chatRecord()
	srv.must("rm -rf " + shellQuote(file[:strings.LastIndex(file, "/")]))
	srv.chatAppend(file, chatLines(t, 0, 3))
	srv.chatHook(session, file)
	// With the mouse on, as Phroura's tmux setup has it, the wheel scrolls into copy-mode.
	srv.must("tmux set-option -t " + paneTarget(session) + " mouse on")
	w.Click(drive.ByLabel(tx.ChatViewChat()))
	w.chatShows("answer 2")
	// The keyboard goes to the box with the choice; the list is where Enter goes in.
	w.FocusOn("the box", func(n drive.Node) bool { return n.Label == tx.ChatComposer() })
	if err := w.C.Focus(drive.ByLabel(tx.ChatList())); err != nil {
		t.Fatal(err)
	}
	list := func(n drive.Node) bool { return n.Label == tx.ChatList() }
	w.FocusOn("the list", list)
	cols, rows := srv.grid(session)
	inMode := func() string {
		return strings.TrimSpace(srv.must("tmux display-message -p -t " + paneTarget(session) + " '#{pane_in_mode}'"))
	}

	// It comes, and takes nothing.
	answer := srv.chatPrompt(session, file)
	w.Shown("the prompt", drive.ByLabel(tx.ChatPrompt()))
	w.Shown("the way in", drive.ByLabel(tx.ChatPromptEnter()))
	w.FocusOn("the list as the prompt came", list)
	w.snap("chat-prompt-1-came")

	// The wheel over it reaches no further: tmux scrolled into copy-mode would move
	// what shows from under the rows.
	band := w.One(drive.ByLabel(tx.ChatPrompt())).Bounds
	x, y := band.X+band.Width/2, band.Y+band.Height/2
	w.input(drive.PointerMove(x, y), drive.Event{Type: "wheel", X: x, Y: y, DY: -240}, drive.Event{Type: "wheel", X: x, Y: y, DY: 240})
	if m := inMode(); m != "0" {
		t.Errorf("the wheel over the prompt reached tmux: pane_in_mode %s", m)
	}

	// Enter in the list goes in, and a key answers.
	time.Sleep(chatPromptArmed)
	w.Key("Enter")
	w.FocusOn("the prompt's terminal", isTerm(session))
	w.snap("chat-prompt-2-in")
	if err := w.C.Type("1"); err != nil {
		t.Fatal(err)
	}
	srv.until("the key at the agent", func() bool {
		out, _, _ := srv.run("cat " + shellQuote(answer) + " 2>/dev/null")
		return strings.TrimSpace(out) == "key 1"
	})
	w.Gone("the prompt answered", drive.ByLabel(tx.ChatPrompt()))
	box := func(n drive.Node) bool { return n.Label == tx.ChatComposer() }
	w.FocusOn("the empty box after the answer", box)

	// Another, by a click; Esc takes it back with no hook, and the screen tells.
	answer = srv.chatPrompt(session, file)
	w.Shown("the second prompt", drive.ByLabel(tx.ChatPromptEnter()))
	time.Sleep(chatPromptArmed)
	// The rows, not their tooltip: the pointer left on them by the wheel shows it.
	w.Click(drive.ByLabel(tx.ChatPromptEnter()).Role("group"))
	w.FocusOn("the prompt's terminal by a click", isTerm(session))
	w.Key("Escape")
	srv.until("Esc at the agent", func() bool {
		out, _, _ := srv.run("cat " + shellQuote(answer) + " 2>/dev/null")
		return strings.TrimSpace(out) == "esc"
	})
	w.Gone("the prompt taken back", drive.ByLabel(tx.ChatPrompt()))
	w.FocusOn("the empty box after Esc", box)
	w.Shown("the agent waiting still", drive.ByLabel(tx.ChatWaiting()))
	w.snap("chat-prompt-3-esc")

	// A third, with the keyboard in the empty box it came back to: Enter there goes in,
	// as the box holds nothing it would send (ADR-0034).
	answer = srv.chatPrompt(session, file)
	w.Shown("the third prompt", drive.ByLabel(tx.ChatPromptEnter()))
	w.FocusOn("the box as the third prompt came", box)
	time.Sleep(chatPromptArmed)
	w.Key("Enter")
	w.FocusOn("the prompt's terminal from the empty box", isTerm(session))
	if err := w.C.Type("1"); err != nil {
		t.Fatal(err)
	}
	srv.until("the key from the box's way in at the agent", func() bool {
		out, _, _ := srv.run("cat " + shellQuote(answer) + " 2>/dev/null")
		return strings.TrimSpace(out) == "key 1"
	})
	w.Gone("the third prompt answered", drive.ByLabel(tx.ChatPrompt()))
	w.FocusOn("the empty box after the third answer", box)

	if c, rw := srv.grid(session); c != cols || rw != rows {
		t.Errorf("the pane went from %dx%d to %dx%d", cols, rows, c, rw)
	}
	if m := inMode(); m != "0" {
		t.Errorf("pane_in_mode %s at the end", m)
	}
	srv.must("rm -rf " + shellQuote(file[:strings.LastIndex(file, "/")]))
}
