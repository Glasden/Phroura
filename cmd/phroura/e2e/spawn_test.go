package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// The presets of the spawn scenarios. They run what the shell has, so that the
// scenarios need no agent on the test host and no model: what they check is the
// path from the helper through the terminal's card to the child's pane and back.
const (
	replyCommand = `printf 'the reply' > "$PHROURA_RESULT_FILE"`
	theReply     = "the reply"
	lateReply    = "the late reply"
)

// spawnPresets writes the presets into the settings of the terminal to start,
// with the right pane left to the activity as in quietRight, and what the setting
// for a stack of spawned agents says, if it is given.
func (r *rig) spawnPresets(autoSplit ...string) {
	r.t.Helper()
	type preset struct {
		Name        string `json:"name"`
		Kind        string `json:"kind"`
		Mode        string `json:"mode"`
		Command     string `json:"command"`
		Description string `json:"description"`
		Level       string `json:"level,omitempty"`
	}
	codex := func(name, description, command, level string) preset {
		return preset{name, "codex", "exec", command, description, level}
	}
	general := map[string]string{}
	for _, v := range autoSplit {
		general["autoSplit"] = v
	}
	settings, err := json.Marshal(map[string]any{
		"version": 1,
		"general": general,
		"preview": map[string]bool{"autoBrowse": false, "autoChanges": false},
		"presets": []preset{
			codex("reply", "answers at once", replyCommand, ""),
			codex("later", "answers after a while", `sleep 12; printf '`+lateReply+`' > "$PHROURA_RESULT_FILE"`, ""),
			codex("hangs", "does not answer", "sleep 600", ""),
			codex("quick", "needs no card inside the repository", replyCommand, "auto"),
			codex("off", "switched off", replyCommand, "disabled"),
			{"tui", "claude", "tui", `"$HOME/e2e/fake-tui.sh"`, "a stand-in for an interface", ""},
			{"stuck", "claude", "tui", `"$HOME/e2e/stuck-tui.sh"`, "held up before its first prompt", ""},
			{"gone", "claude", "tui", `"$HOME/e2e/gone.sh"`, "ends its session as it starts", ""},
		},
	})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.MkdirAll(r.data, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.data, "settings.json"), settings, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// spawnCmd is the line that asks for one child of a preset. Shell-expanded, so
// that cwd can start at $HOME; "" stays in the pane's directory.
func spawnCmd(preset, name, cwd, more string) string {
	if cwd == "" {
		cwd = "."
	}
	return fmt.Sprintf(`%s spawn codex --preset %s --cwd "%s" --name %s --prompt task %s`, helper, preset, cwd, name, more)
}

// spawned is one line of what spawn prints: id, name, session, mode.
type spawned struct{ id, name, session string }

// spawnedIn reads the children from a command's output, the stderr among it.
func spawnedIn(t *testing.T, out string, want int) []spawned {
	t.Helper()
	var children []spawned
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) == 4 && strings.HasPrefix(f[0], "sp_") {
			children = append(children, spawned{f[0], f[1], f[2]})
		}
	}
	if len(children) != want {
		t.Fatalf("%d children in %q, want %d", len(children), out, want)
	}
	return children
}

// answerSpawn answers the card on screen, once its controls take a click.
func (w *terminal) answerSpawn(count int, label string) {
	w.T.Helper()
	w.Shown("the card", drive.ByLabel(tx.CardSpawnCount(count)))
	time.Sleep(armDelay)
	w.Click(drive.ByLabel(label))
	w.Gone("the card", drive.ByLabel(tx.CardSpawnCount(count)))
}

// undisturbed checks that what the agent asked for moved nothing the user had:
// the focus and the terminal shown (AGENTS.md invariant 4).
func (w *terminal) undisturbed(session, shown string) {
	w.T.Helper()
	w.FocusOn("the terminal", isTerm(session))
	if now := w.checkedTab(); now != shown {
		w.T.Errorf("the terminal shown went from %q to %q", shown, now)
	}
}

// TestSpawn follows a parent agent's children through a real helper, sshd and
// tmux: each answer on the card, what the parent reads back, the children's rows
// that open no tab and take no focus, and closing one.
func TestSpawn(t *testing.T) {
	r := newRig(t)
	r.spawnPresets()
	w := r.connect(session)
	shown := w.checkedTab()
	w.FocusOn("the terminal", isTerm(session))

	// A card that takes too long to answer: the parent gets the request's ID.
	out := r.srv.inPane(session, spawnCmd("reply", "denied", "", "--wait 1")).expect(5)
	id := requestID.FindString(out)
	if id == "" {
		t.Fatalf("no request in %q", out)
	}
	w.Shown("the card", drive.ByKey(id))
	w.Shown("the card's title", drive.ByLabel(tx.CardSpawnCount(1)))
	w.Shown("the command to run", drive.ByLabel(replyCommand))
	w.undisturbed(session, shown)

	// Denied, with the parent back to wait for it.
	waiting := r.srv.inPane(session, helper+" wait "+id)
	w.answerSpawn(1, tx.CardDeny())
	waiting.expect(4)
	w.Shown("what the activity says", drive.ByLabelPrefix(tx.ActivityDenied("")))
	w.Gone("the denied child's row", sessionRow("denied"))

	// Allowed the same way: wait gives the child, and join its reply.
	out = r.srv.inPane(session, spawnCmd("reply", "waited", "", "--wait 1")).expect(5)
	id = requestID.FindString(out)
	waiting = r.srv.inPane(session, helper+" wait "+id)
	w.answerSpawn(1, tx.CardAllow())
	child := spawnedIn(t, waiting.expect(0), 1)[0]
	if out := r.srv.inPane(session, helper+" join "+child.id+" 2>/dev/null").expect(0); out != theReply {
		t.Errorf("join printed %q", out)
	}
	w.Shown("what the activity says", drive.ByLabel(tx.ActivitySpawned(1)))
	w.Shown("the child's row", sessionRow(child.name))

	// The usual way: one command, which ends with the reply on stdout alone.
	joined := r.srv.inPane(session, spawnCmd("reply", "joined", "", "--join 2>/dev/null"))
	w.answerSpawn(1, tx.CardAllow())
	if out := joined.expect(0); out != theReply {
		t.Errorf("spawn --join printed %q", out)
	}
	w.Shown("the child's row", sessionRow("joined"))
	w.undisturbed(session, shown)

	// A batch is one card, and each child's reply its own.
	r.srv.must(`mkdir -p "$HOME/e2e" && printf '%s' ` + shellQuote(`[
		{"kind":"codex","preset":"reply","cwd":".","name":"first","prompt":"task"},
		{"kind":"codex","preset":"reply","cwd":".","name":"second","prompt":"task"}]`) + ` > "$HOME/e2e/batch.json"`)
	batch := r.srv.inPane(session, helper+` spawn --batch "$HOME/e2e/batch.json"`)
	w.answerSpawn(2, tx.CardAllow())
	children := spawnedIn(t, batch.expect(0), 2)
	for _, c := range children {
		if out := r.srv.inPane(session, helper+" join "+c.id+" 2>/dev/null").expect(0); out != theReply {
			t.Errorf("join %s printed %q", c.name, out)
		}
		w.Shown("the child's row", sessionRow(c.name))
	}

	// None of them took a tab, which goes by the child's name, as its row does.
	for _, c := range spawnedIn(t, r.srv.inPane(session, helper+" children").expect(0), 4) {
		w.Gone("a tab for the child", tabOf(c.name))
	}
	w.undisturbed(session, shown)

	// A child has no children of its own, and asks no one for them.
	out = r.srv.inPane(child.session, spawnCmd("reply", "grandchild", "", "")).expect(4)
	if !strings.Contains(out, "recursion") {
		t.Errorf("a child spawning said %q", out)
	}
	w.Gone("the grandchild's row", sessionRow("grandchild"))

	// Closed: the row goes, the session with it, and the parent hears about it.
	started := r.srv.inPane(session, spawnCmd("hangs", "closed", "", ""))
	w.answerSpawn(1, tx.CardAllow())
	hanging := spawnedIn(t, started.expect(0), 1)[0]
	w.Shown("the child's row", sessionRow(hanging.name))
	joining := r.srv.inPane(session, helper+" join "+hanging.id)
	r.srv.asSession(session, helper+" close "+hanging.id)
	if out := joining.expect(4); !strings.Contains(out, "closed") {
		t.Errorf("join of a closed child said %q", out)
	}
	w.Gone("the closed child's row", sessionRow(hanging.name))
	if r.srv.hasSession(hanging.session) {
		t.Errorf("the session %s outlived close", hanging.session)
	}
	w.undisturbed(session, shown)
}

// TestSpawnDirectoryIsNoFormat starts a child in a directory whose name tmux would
// run as a command if it took the name for a format (AGENTS.md pitfalls).
func TestSpawnDirectoryIsNoFormat(t *testing.T) {
	const (
		name   = `#(cd;>e2e-ran)`
		marker = `"$HOME/e2e-ran"`
	)
	r := newRig(t)
	r.spawnPresets()
	r.srv.must(`rm -f ` + marker + `; mkdir -p "$HOME/e2e-odd/` + name + `"`)
	w := r.connect(session)

	joined := r.srv.inPane(session, spawnCmd("reply", "odd", `$HOME/e2e-odd/`+name, "--join 2>/dev/null"))
	w.answerSpawn(1, tx.CardAllow())
	if out := joined.expect(0); out != theReply {
		t.Errorf("spawn --join printed %q", out)
	}
	child := spawnedIn(t, r.srv.inPane(session, helper+" children").expect(0), 1)[0]
	path := strings.TrimSpace(r.srv.must("tmux display-message -p -t " + paneTarget(child.session) + ` '#{session_path}'`))
	if !strings.HasSuffix(path, "/e2e-odd/"+name) {
		t.Errorf("the child's session is in %q", path)
	}
	// tmux runs a format's command in the background and shows its output later.
	time.Sleep(2 * time.Second)
	if _, code, err := r.srv.run("test -e " + marker); err != nil {
		t.Fatal(err)
	} else if code == 0 {
		t.Errorf("tmux ran the directory's name")
	}
}

// TestSpawnLevels checks a preset's level on a real repository: auto starts a
// child in it with no card and asks about anywhere else, and disabled is the
// agent's answer at once (protocol §5.3).
func TestSpawnLevels(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	r.spawnPresets()
	w := r.connect(projSession)

	// Nothing here answers a card, so this can only end if none came.
	if out := r.srv.inPane(projSession, spawnCmd("quick", "inside", "", "--join 2>/dev/null")).expect(0); out != theReply {
		t.Errorf("spawn --join printed %q", out)
	}
	w.Shown("the child's row", sessionRow("inside"))
	w.Gone("a card", drive.ByLabel(tx.CardSpawnCount(1)))

	outside := r.srv.inPane(projSession, spawnCmd("quick", "outside", "$HOME", ""))
	w.answerSpawn(1, tx.CardDeny())
	outside.expect(4)

	if out := r.srv.inPane(projSession, spawnCmd("off", "off", "", "")).expect(4); !strings.Contains(out, "policy_denied") {
		t.Errorf("a disabled preset said %q", out)
	}
	w.Gone("a card", drive.ByLabel(tx.CardSpawnCount(1)))
}

// TestSpawnOutlivesTheConnection drops the connection under a running child: it
// keeps running, its parent reads the reply without the terminal, a new child
// has to wait for the terminal to be back, and comes once it is.
func TestSpawnOutlivesTheConnection(t *testing.T) {
	r := newRig(t)
	r.spawnPresets()
	rl := r.throughRelay()
	w := r.connect(session)

	started := r.srv.inPane(session, spawnCmd("later", "late", "", ""))
	w.answerSpawn(1, tx.CardAllow())
	child := spawnedIn(t, started.expect(0), 1)[0]

	mark := w.App.Mark()
	rl.cut()
	w.reconnecting()
	r.srv.inPane(session, spawnCmd("reply", "away", "", "")).expect(3)
	if out := r.srv.inPane(session, helper+" join "+child.id+" 2>/dev/null").expect(0); out != lateReply {
		t.Errorf("join printed %q", out)
	}

	rl.restore()
	w.WaitLog(mark, "connection state connected")
	w.ready(mark, session)
	w.Shown("the child's row", sessionRow(child.name))
	w.Gone("the row of what was refused", sessionRow("away"))

	joined := r.srv.inPane(session, spawnCmd("reply", "back", "", "--join 2>/dev/null"))
	w.answerSpawn(1, tx.CardAllow())
	if out := joined.expect(0); out != theReply {
		t.Errorf("spawn --join printed %q", out)
	}
}
