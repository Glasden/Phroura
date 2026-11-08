package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// A stand-in for an agent's interface, so that tui mode needs no agent on the
// test host: it speaks Claude Code's hook inputs (protocol appendix B) to the real
// helper, and waits at a prompt of its own between turns.
const (
	tuiReply    = "the first reply"
	secondReply = "the second reply"
	fakeTUI     = `#!/bin/sh
id="fake-$$"
transcript="$HOME/e2e/$id.jsonl"
: > "$transcript"
hook() {
	printf '{"hook_event_name":"%s","session_id":"%s","transcript_path":"%s","cwd":"%s"%s}' \
		"$1" "$id" "$transcript" "$PWD" "$2" | "$HOME/.phroura/bin/phroura" hook claude
}
hook SessionStart
hook UserPromptSubmit ',"prompt_id":"p1","prompt":"task"'
case "$1 $2" in
"-- [phroura] "*) echo "got the task" ;;
*) echo "no task in: $*" ;;
esac
hook Stop ',"prompt_id":"p1","last_assistant_message":"` + tuiReply + `"'
read line
hook UserPromptSubmit ',"prompt_id":"p2","prompt":"more"'
hook Stop ',"prompt_id":"p2","last_assistant_message":"` + secondReply + `"'
read line
`
	// stuckTUI is an interface held up before its first prompt, as by a dialog.
	stuckTUI = `#!/bin/sh
echo "a startup dialog"
read line
`
)

// installTUIs puts the stand-ins where the presets of spawnPresets run them.
func (s *server) installTUIs() {
	s.t.Helper()
	s.must(`mkdir -p "$HOME/e2e" && printf '%s' ` + shellQuote(fakeTUI) + ` > "$HOME/e2e/fake-tui.sh" && printf '%s' ` + shellQuote(stuckTUI) + ` > "$HOME/e2e/stuck-tui.sh" && chmod +x "$HOME/e2e/fake-tui.sh" "$HOME/e2e/stuck-tui.sh"`)
}

// tuiCmd is the line that asks for one child of a tui preset.
func tuiCmd(preset, name, more string) string {
	return fmt.Sprintf(`%s spawn claude --preset %s --cwd . --name %s --prompt task %s`, helper, preset, name, more)
}

// TestSpawnTUI follows a child in the interface's own mode: its first turn reaches
// the parent while the interface stays open and takes no tab, the user opens it
// and types the next turn, and what it replied outlives it.
func TestSpawnTUI(t *testing.T) {
	r := newRig(t)
	r.spawnPresets()
	r.srv.installTUIs()
	w := r.connect(session)
	shown := w.checkedTab()
	w.FocusOn("the terminal", isTerm(session))

	joined := r.srv.inPane(session, tuiCmd("tui", "watched", "--join 2>/dev/null"))
	w.answerSpawn(1, tx.CardAllow())
	if out := joined.expect(0); out != tuiReply {
		t.Errorf("spawn --join printed %q", out)
	}
	w.Shown("the child's row", sessionRow("watched"))
	w.undisturbed(session, shown)

	child := spawnedIn(t, r.srv.inPane(session, helper+" children").expect(0), 1)[0]
	w.Gone("a tab for the child", tabOf(child.name))
	if !r.srv.hasSession(child.session) {
		t.Fatalf("the interface closed with its reply")
	}
	if screen := r.srv.screen(child.session); !strings.Contains(screen, "got the task") {
		t.Errorf("the prompt did not reach the interface as its argument:\n%s", screen)
	}
	// The second turn has not begun: join waits for it, and says so.
	if out := r.srv.inPane(session, helper+" join "+child.id+" --turn 2 --timeout 0").expect(5); !strings.Contains(out, "running") {
		t.Errorf("join of a turn to come said %q", out)
	}

	// The user opens it and types: a turn of its own, and the first stays the first.
	w.Click(sessionRow("watched"))
	w.Shown("the child's terminal", drive.ByKey(termKey(child.session)))
	w.typeLine(child.session, "more")
	if out := r.srv.inPane(session, helper+" join "+child.id+" --turn 2 2>/dev/null").expect(0); out != secondReply {
		t.Errorf("join --turn 2 printed %q", out)
	}
	if out := r.srv.inPane(session, helper+" join "+child.id+" 2>/dev/null").expect(0); out != tuiReply {
		t.Errorf("join printed %q", out)
	}

	// The interface exits: a turn that never came is not there, one that did still is.
	w.typeLine(child.session, "quit")
	r.srv.until("the child to exit", func() bool {
		return strings.Contains(r.srv.must(helper+" children --all"), " exited")
	})
	if out := r.srv.inPane(session, helper+" join "+child.id+" --turn 3").expect(6); !strings.Contains(out, "not found") {
		t.Errorf("join of a turn that never came said %q", out)
	}

	// Closed under its open tab, the tab stays and says so, its row with it.
	r.srv.inPane(session, helper+" close "+child.id).expect(0)
	w.Shown("the session's end", drive.ByLabel(tx.TerminalSessionEnded()))
	w.Shown("the closed child's row", sessionRow(child.name))
	tab := w.One(tabOf(child.name)).Bounds
	w.ClickAt(tab.X+tab.Width-tab.Height/2, tab.Y+tab.Height/2)
	w.Gone("the closed child's row", sessionRow(child.name))
	if out := r.srv.inPane(session, helper+" join "+child.id+" 2>/dev/null").expect(0); out != tuiReply {
		t.Errorf("join after close printed %q", out)
	}
}

// TestSpawnTUINoSignal holds a child up before its first prompt: the parent is
// told to send the user to it, nothing answers for the user, and Ctrl+C in the
// pane reads as the user's doing.
func TestSpawnTUINoSignal(t *testing.T) {
	r := newRig(t)
	r.spawnPresets()
	r.srv.installTUIs()
	w := r.connect(session)
	shown := w.checkedTab()
	w.FocusOn("the terminal", isTerm(session))

	started := r.srv.inPane(session, tuiCmd("stuck", "stuck", ""))
	w.answerSpawn(1, tx.CardAllow())
	child := spawnedIn(t, started.expect(0), 1)[0]
	w.Shown("the child's row", sessionRow(child.name))
	w.undisturbed(session, shown)

	// Starting and silent until the rule's 60 seconds, by the events' own clock.
	reasonNow := func() (state, reason string) {
		t.Helper()
		var children struct {
			Children []struct{ State, Reason string }
		}
		if err := json.Unmarshal([]byte(r.srv.must(helper+" children --all --json")), &children); err != nil {
			t.Fatal(err)
		}
		if len(children.Children) != 1 {
			t.Fatalf("children said %+v", children.Children)
		}
		return children.Children[0].State, children.Children[0].Reason
	}
	if state, reason := reasonNow(); state != "starting" || reason != "" {
		t.Errorf("at the start: %s, %q", state, reason)
	}
	for start := time.Now(); ; time.Sleep(time.Second) {
		state, reason := reasonNow()
		if state == "starting" && reason == "no_signal" {
			break
		}
		if time.Since(start) > 75*time.Second {
			t.Fatalf("after %v: %s, %q", time.Since(start), state, reason)
		}
	}
	if out := r.srv.inPane(session, helper+" join "+child.id+" --timeout 0").expect(5); !strings.Contains(out, "no_signal") {
		t.Errorf("join of a child that never began said %q", out)
	}
	if screen := r.srv.screen(child.session); !strings.Contains(screen, "a startup dialog") {
		t.Errorf("something answered the dialog:\n%s", screen)
	}
	w.undisturbed(session, shown)

	r.srv.must("tmux send-keys -t " + paneTarget(child.session) + " C-c")
	if out := r.srv.inPane(session, helper+" join "+child.id).expect(4); !strings.Contains(out, "interrupted") {
		t.Errorf("join of an interrupted child said %q", out)
	}
}
