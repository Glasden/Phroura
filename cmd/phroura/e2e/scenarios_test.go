package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// TestConnect is a whole run of the terminal: it connects, deploys, shows
// the session, takes keys, says on the status bar what the server runs, and
// leaves nothing behind as it closes but the session, and its data where it
// was told, not in the terminal in daily use's.
func TestConnect(t *testing.T) {
	r := newRig(t)
	w := r.connect(session)

	v := r.srv.helperVersion()
	w.Shown("the helper's version", drive.ByLabel("helper "+v))
	if out := r.srv.must(helper + " ping"); !strings.Contains(out, v) {
		t.Errorf("ping reached %q, want the terminal built with the helper %s", out, v)
	}

	mark := "e2e-typed-" + unique()
	w.typeLine(session, "echo "+mark)
	r.srv.until("the typed line's output", func() bool {
		return strings.Count(r.srv.screen(session), mark) >= 2
	})

	w.Close()
	r.srv.until("channel A's files going", func() bool {
		_, code, err := r.srv.run(`test ! -e "$HOME/.phroura/run/phroura.sock" && test ! -e "$HOME/.phroura/run/token"`)
		return err == nil && code == 0
	})
	r.srv.until("serve and the tmux client going", func() bool {
		_, code, err := r.srv.run(`pgrep -x -u "$(id -u)" phroura`)
		return err == nil && code != 0 && r.srv.clients(session) == 0
	})
	if !r.srv.hasSession(session) {
		t.Errorf("closing the window ended the session %s", session)
	}

	for _, name := range []string{"state.json", "window-state.json"} {
		if _, err := os.Stat(filepath.Join(r.data, name)); err != nil {
			t.Errorf("-data holds no %s: %v", name, err)
		}
	}
	checkDailyStateClean(t)
}

// checkDailyStateClean fails when the terminal in daily use's state knows the
// test host: a test build would have written it there.
func checkDailyStateClean(t *testing.T) {
	t.Helper()
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "Phroura", "state.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			t.Error(err)
		}
		return
	}
	if strings.Contains(string(b), `"`+*testHost+`"`) {
		t.Errorf("the state of the terminal in daily use names the test host %s: a test build wrote there", *testHost)
	}
}

// TestHelperDeploy checks protocol §3 against a real server: no helper, or
// one that is not this build's, is replaced; this build's stays.
func TestHelperDeploy(t *testing.T) {
	r := newRig(t)
	state := func(want string) {
		t.Helper()
		w := r.start("-host", *testHost, "-session", session)
		if line := w.WaitLog(0, "helper ready"); !strings.Contains(line, want) {
			t.Errorf("logged %q, want %s", line, want)
		}
		w.ready(0, session)
		v := r.srv.helperVersion()
		w.Shown("the helper's version", drive.ByLabel("helper "+v))
		if out := r.srv.must(helper + " ping"); !strings.Contains(out, v) {
			t.Errorf("ping reached %q, want %s", out, v)
		}
		w.Close()
		if left := r.srv.must(`ls -A "$HOME/.phroura/bin"`); strings.TrimSpace(left) != "phroura" {
			t.Errorf("the helper's directory holds %q", left)
		}
	}

	r.srv.must(`rm -rf "$HOME/.phroura/bin"`)
	state("uploaded")
	state("up to date")

	// Removed first: serve may still be going away, and a running binary
	// cannot be written over.
	r.srv.must(`rm -f "$HOME/.phroura/bin/phroura" && printf '#!/bin/sh\necho "{\\"version\\":\\"0.0.0-old\\",\\"protocol\\":1,\\"sha256\\":\\"0\\"}"\n' > "$HOME/.phroura/bin/phroura" && chmod +x "$HOME/.phroura/bin/phroura"`)
	if v := r.srv.helperVersion(); v != "0.0.0-old" {
		t.Fatalf("the stale helper says %q", v)
	}
	state("uploaded")
}

// TestRestoreTabs checks the terminal coming back as it was left: the tabs
// and the one shown on the host of a start with no -session, the last host
// on a start with no -host.
func TestRestoreTabs(t *testing.T) {
	r := newRig(t)
	const other = "ph-e2e-2"
	w := r.connect(session)
	r.srv.must("tmux new-session -d -s " + other)
	w.Shown("the new session's row", sessionRow(other))
	w.Click(sessionRow(other))
	w.Shown("its terminal", drive.ByKey(termKey(other)))
	r.srv.until("the terminal attaching", func() bool { return r.srv.clients(other) == 1 })
	w.Close()

	for _, args := range [][]string{{"-host", *testHost}, nil} {
		w := r.start(args...)
		w.ready(0, other)
		w.Shown("the first tab", tabOf(session))
		w.Shown("the second tab", tabOf(other))
		if tab := w.checkedTab(); !strings.HasPrefix(tab, other+" ") {
			t.Errorf("args %q: the tab shown is %q, want %s", args, tab, other)
		}
		w.Close()
	}
}

// TestSessionEnds checks a session ending under its tab: the tab stays,
// saying so, and opens it again.
func TestSessionEnds(t *testing.T) {
	r := newRig(t)
	w := r.connect(session)
	r.srv.must("tmux kill-session -t " + shellQuote("="+session))
	w.Shown("the session's end", drive.ByLabel(tx.TerminalSessionEnded()))
	w.Click(drive.ByLabel(tx.TerminalReopen()))
	w.Shown("the terminal again", drive.ByKey(termKey(session)))
	r.srv.until("the session again", func() bool { return r.srv.hasSession(session) })
	w.Gone("the session's end", drive.ByLabel(tx.TerminalSessionEnded()))
}

// TestSessionList checks the left column at both ends of a session's life
// (DESIGN §9.13). A window's first connection with no projects recorded
// imports the folders of its first full list as projects, all at once
// (ADR-0032), including a folder with no session whose only conversation is
// in an account switcher's slot that no hook told of (ADR-0006). Closing a
// session leaves every project in every frame, until and after the next
// snapshot, the one left with nothing included.
func TestSessionList(t *testing.T) {
	r := newRig(t)
	// The first connection here may upload the helper, for longer than the
	// list waits: the one that counts comes after it, with no projects
	// recorded, as the first one imported those of its own list.
	r.connect(session).Close()
	if err := os.Remove(filepath.Join(r.data, "state.json")); err != nil {
		t.Fatal(err)
	}

	const closing = "ph-list-closing"
	remove := `rm -rf "$HOME/.claude-profiles" "$HOME/e2e-list"`
	t.Cleanup(func() { _, _, _ = r.srv.run(remove) })
	r.srv.must(remove + ` && d="$HOME/.claude-profiles/slot/projects/list" && ` +
		`mkdir -p "$d" "$HOME/e2e-list/only-history" "$HOME/e2e-list/running" "$HOME/e2e-list/closing" && ` +
		`printf '{"type":"user","cwd":"%s","timestamp":"%s","message":{"role":"user","content":"hello"}}\n' ` +
		`"$HOME/e2e-list/only-history" "$(date -u +%FT%TZ)" > "$d/e2e-list-conversation.jsonl" && ` +
		`tmux new-session -d -s ph-list-running -c "$HOME/e2e-list/running" && ` +
		`tmux new-session -d -s ` + closing + ` -c "$HOME/e2e-list/closing"`)

	projects := []string{"only-history", "running", "closing"}
	header := func(name string) drive.Selector { return drive.ByLabel(tx.GroupCollapse(name)).Role("button") }
	shown := func(tree *drive.Tree) []string {
		var names []string
		for _, name := range projects {
			if len(tree.Find(header(name))) > 0 {
				names = append(names, name)
			}
		}
		return names
	}
	w := r.start("-host", *testHost, "-session", session)
	for deadline := time.Now().Add(waitLong); ; {
		tree, err := w.C.Tree()
		if err != nil {
			t.Fatal(err)
		}
		names := shown(tree)
		if len(names) == len(projects) {
			break
		}
		if len(names) > 0 {
			t.Fatalf("the list came in parts: first only %v", names)
		}
		if time.Now().After(deadline) {
			t.Fatal("no project in the list")
		}
	}
	w.ready(0, session)

	// Through the row's menu, as the user does: the snapshot alone does not
	// run what closing a session runs. The … button shows on the row the
	// pointer is on, at its end, and is part of the row in the element tree.
	if err := w.C.Hover(sessionRow(closing)); err != nil {
		t.Fatal(err)
	}
	row := w.One(sessionRow(closing))
	_, y, ok := row.Center()
	if !ok {
		t.Fatalf("the row of %s has no place", closing)
	}
	w.ClickAt(row.Bounds.X+row.Bounds.Width-row.Bounds.Height/2, y)
	w.Click(drive.ByLabel(tx.SessionMenuClose()))
	w.Shown("the confirmation", drive.ByLabel(tx.SessionCloseBody()))
	w.Click(drive.ByLabel(tx.SessionMenuClose()))
	// Longer than two of tmux's snapshots: a project gone after the reply
	// came back with the next one. The project's are the user's: none goes
	// with its sessions.
	for start := time.Now(); time.Since(start) < 5*time.Second; {
		tree, err := w.C.Tree()
		if err != nil {
			t.Fatal(err)
		}
		names := shown(tree)
		for _, stays := range projects {
			if !slices.Contains(names, stays) {
				t.Fatalf("closing a session took the project %s away %v after the click, showing %v", stays, time.Since(start), names)
			}
		}
	}
	w.Gone("the row of the closed session", sessionRow(closing))
	w.Shown("the project left with nothing", header("closing"))
	if r.srv.hasSession(closing) {
		t.Errorf("%s is still on the server", closing)
	}
}

// TestPreview checks an agent opening a preview of a port on the server,
// which takes no card: the page loads through the tunnel, the tab comes
// without taking the focus or the shown terminal (AGENTS.md invariant 4),
// and the agent gets its screenshot.
func TestPreview(t *testing.T) {
	r := newRig(t)
	w := r.connect(session)
	p := r.srv.servePage()
	w.FocusOn("the terminal", isTerm(session))
	shown := w.checkedTab()

	const title = "e2e-page"
	out := r.srv.inPane(session, fmt.Sprintf("%s preview %d --title %s", helper, p.port, title)).expect(0)
	if !strings.Contains(out, fmt.Sprintf("http://localhost:%d/", p.port)) {
		t.Errorf("preview said %q", out)
	}
	p.loaded(t)
	w.Shown("the preview's tab", tabOf(title))
	w.FocusOn("the terminal", isTerm(session))
	if now := w.checkedTab(); now != shown {
		t.Errorf("the preview changed the terminal shown from %q to %q", shown, now)
	}

	if out := r.srv.inPane(session, helper+" tunnel list").expect(0); !strings.Contains(out, fmt.Sprint(p.port)) {
		t.Errorf("tunnel list does not name the port %d: %q", p.port, out)
	}

	const shot = `"$HOME/e2e/shot.png"`
	r.srv.inPane(session, fmt.Sprintf("%s screenshot %d --out %s", helper, p.port, shot)).expect(0)
	if !r.srv.isPNG(shot) {
		t.Errorf("the screenshot is not a PNG")
	}
	w.FocusOn("the terminal", isTerm(session))
}

var requestID = regexp.MustCompile(`rq_[0-9a-f]+`)

// pendingCard asks in the pane for a preview of url, which takes a card
// (protocol §5.3), lets the command give up waiting, as an agent's Bash tool
// may, and returns the request, whose card shows.
func pendingCard(t *testing.T, r *rig, w *terminal, url string) string {
	t.Helper()
	out := r.srv.inPane(session, helper+" preview "+url+" --title ext --wait 1").expect(5)
	id := requestID.FindString(out)
	if id == "" {
		t.Fatalf("no request in %q", out)
	}
	w.Shown("the card", drive.ByKey(id))
	// Its controls take no click at first (DESIGN §8 rule 4).
	time.Sleep(armDelay)
	return id
}

// checkIconLit checks the window's icon against DESIGN §9.18: its own, the
// lit one, while a request waits, and otherwise its class's, the idle one.
func checkIconLit(t *testing.T, w *terminal, lit bool) {
	t.Helper()
	if got := w.App.WindowHasOwnIcon(); got != lit {
		t.Errorf("the window has an icon of its own: %v, with a request waiting: %v", got, lit)
	}
}

// TestPermissionCard checks the confirmation of a real helper's request:
// the card leaves the focus and the keys where they were (AGENTS.md
// invariant 4), lights the app's icon, and denying, allowing once and
// allowing for the session do what they say to the agent waiting.
func TestPermissionCard(t *testing.T) {
	const (
		url   = "https://example.com"
		other = "https://example.org"
	)
	r := newRig(t)
	// The activity fills the pane and tells what became of each request.
	// TestCardOverTheFolder is the card over a tab.
	r.quietRight()
	w := r.connect(session)
	shown := w.checkedTab()
	w.FocusOn("the terminal", isTerm(session))
	checkIconLit(t, w, false)

	id := pendingCard(t, r, w, url)
	checkIconLit(t, w, true)
	w.FocusOn("the terminal", isTerm(session))
	if now := w.checkedTab(); now != shown {
		t.Errorf("the card changed the terminal shown from %q to %q", shown, now)
	}
	// Keys still are the terminal's.
	mark := "e2e-after-card-" + unique()
	w.typeLine(session, "echo "+mark)
	r.srv.until("the typed line's output", func() bool {
		return strings.Count(r.srv.screen(session), mark) >= 2
	})
	w.Shown("the card still", drive.ByKey(id))

	// Denied, with the agent back to wait for it.
	waiting := r.srv.inPane(session, helper+" wait "+id)
	w.Click(drive.ByLabel(tx.CardDeny()))
	waiting.expect(4)
	w.Gone("the card", drive.ByKey(id))
	checkIconLit(t, w, false)
	w.Shown("what the activity says", drive.ByLabelPrefix(tx.ActivityDenied("")))
	w.Gone("a preview", tabOf("ext"))

	// Withdrawn by the agent.
	id = pendingCard(t, r, w, url)
	r.srv.inPane(session, helper+" cancel "+id).expect(0)
	w.Gone("the card", drive.ByKey(id))

	// Allowed once: the tab comes, and the next request asks again.
	id = pendingCard(t, r, w, url)
	waiting = r.srv.inPane(session, helper+" wait "+id)
	w.Click(drive.ByLabel(tx.CardAllow()))
	waiting.expect(0)
	w.Gone("the card", drive.ByKey(id))
	w.Shown("the preview's tab", tabOf("ext"))

	// Allowed for the session: the same site asks no more, another does.
	id = pendingCard(t, r, w, url)
	waiting = r.srv.inPane(session, helper+" wait "+id)
	w.Click(drive.ByLabel(tx.CardAllowAlways()))
	waiting.expect(0)
	w.Gone("the card", drive.ByKey(id))
	r.srv.inPane(session, helper+" preview "+url+"/again --title ext --wait 1").expect(0)
	id = pendingCard(t, r, w, other)
	r.srv.inPane(session, helper+" cancel "+id).expect(0)
	w.Gone("the card", drive.ByKey(id))
	w.FocusOn("the terminal", isTerm(session))
}

// TestSecret checks AGENTS.md invariant 3 on a whole round: the value the
// user gives reaches the agent's command, and nothing else: not the window's
// elements, its log or its data, the agent's output, the pane, or what the
// terminal and the helper leave on the server.
func TestSecret(t *testing.T) {
	r := newRig(t)
	r.quietRight() // the activity fills the pane, to tell the value was given
	w := r.connect(session)
	name := "E2E_TOKEN_" + strings.ToUpper(unique())
	value := "e2e-sentinel-" + unique()
	sum := sha256.Sum256([]byte(value))
	t.Cleanup(func() {
		r.srv.run(helper + " secret rm " + name + " --scope " + session)
	})

	asking := r.srv.inPane(session, helper+" secret request "+name+` --why "e2e scenario"`)
	w.Shown("the secret's field", drive.ByLabel(name))
	time.Sleep(armDelay)
	tree, err := w.C.Tree()
	if err != nil {
		t.Fatal(err)
	}
	var field drive.Node
	for _, n := range tree.Find(drive.ByLabel(name)) {
		if n.Can("setValue") {
			field = n
		}
	}
	if field.ID == "" {
		t.Fatalf("no field takes the value of %s", name)
	}
	if err := w.C.Act(field.ID, "setValue", map[string]any{"text": value}); err != nil {
		t.Fatal(err)
	}
	// The field is masked to the tree as it is on the screen.
	tree = w.WaitFor("a frame with the value", func(*drive.Tree) bool { return true })
	checkTreeClean(t, tree, value)
	w.Click(drive.ByLabel(tx.SecretSave()))
	saidAsking := asking.expect(0)
	w.Shown("what the activity says", drive.ByLabel(tx.ActivitySecret(1)))

	// The command hashes the value, so that no output can hold it.
	cmd := fmt.Sprintf(`%s secret run %s -- sh -c 'printf %%s "$%s" | sha256sum'`, helper, name, name)
	said := r.srv.inPane(session, cmd).expect(0)
	if want := hex.EncodeToString(sum[:]); !strings.Contains(said, want) {
		t.Errorf("the agent's command got another value: its hash is %q, want %s", said, want)
	}

	tree = w.WaitFor("a frame", func(*drive.Tree) bool { return true })
	checkTreeClean(t, tree, value)
	for what, text := range map[string]string{
		"the request's output": saidAsking,
		"the command's output": said,
		"the pane":             r.srv.screen(session),
	} {
		if strings.Contains(text, value) {
			t.Errorf("%s holds the value", what)
		}
	}
	if out, code, err := r.srv.run(`grep -rl -- ` + shellQuote(value) + ` "$HOME/.phroura" "$HOME/e2e"`); err != nil {
		t.Error(err)
	} else if code != 1 {
		t.Errorf("on the server, these hold the value (grep exited with %d): %q", code, out)
	}

	w.Close()
	for _, line := range w.App.Lines() {
		if strings.Contains(line, value) {
			t.Errorf("the window logged the value: %q", line)
		}
	}
	checkFilesClean(t, r.data, value)
}

// checkTreeClean fails when an element tells value.
func checkTreeClean(t *testing.T, tree *drive.Tree, value string) {
	t.Helper()
	for _, n := range tree.Nodes {
		if strings.Contains(n.Label, value) || strings.Contains(n.Value, value) || strings.Contains(n.Description, value) {
			t.Errorf("the element %s %q tells the value", n.Role, n.Label)
		}
	}
}

// checkFilesClean fails when the terminal's data holds value. WebView2's
// profile is its own: no value goes into a page.
func checkFilesClean(t *testing.T, dir, value string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "WebView2" {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), value) {
			t.Errorf("%s holds the value", path)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

// TestReconnect drops the connection under the terminal, keeps it down and
// brings it back (ADR-0005): the status bar and the terminal say so, keys
// go nowhere meanwhile, the agent's commands fail at once, and afterwards
// the same shell is there, attached once, with channel A back.
func TestReconnect(t *testing.T) {
	r := newRig(t)
	rl := r.throughRelay()
	w := r.connect(session)
	w.FocusOn("the terminal", isTerm(session))
	shell := strings.TrimSpace(r.srv.inPane(session, "echo $$").expect(0))

	mark := w.App.Mark()
	rl.cut()
	w.reconnecting()
	w.Shown("the terminal's banner", drive.ByLabel(tx.TerminalOffline()))
	if out, code, err := r.srv.run(helper + " ping"); err != nil {
		t.Fatal(err)
	} else if code != 3 {
		t.Errorf("ping with the terminal away exited with %d, want 3: %q", code, out)
	}
	dropped := "e2e-dropped-" + unique()
	if err := w.C.Type(dropped); err != nil {
		t.Fatal(err)
	}
	// Long enough for a dial to fail: each one logs the state again.
	time.Sleep(3 * time.Second)
	if n := countLog(w, mark, "connection state reconnecting"); n < 2 {
		t.Errorf("the state reconnecting came %d times while down: no dial failed", n)
	}
	w.reconnecting()

	rl.restore()
	w.WaitLog(mark, "connection state connected")
	w.ready(mark, session)
	w.Gone("the terminal's banner", drive.ByLabel(tx.TerminalOffline()))
	w.FocusOn("the terminal", isTerm(session))
	r.srv.until("one client attached", func() bool { return r.srv.clients(session) == 1 })

	if now := strings.TrimSpace(r.srv.inPane(session, "echo $$").expect(0)); now != shell {
		t.Errorf("the shell was %s and is %s", shell, now)
	}
	if out := r.srv.inPane(session, helper+" ping").expect(0); !strings.Contains(out, "connected") {
		t.Errorf("ping from the pane said %q", out)
	}
	typed := "e2e-typed-" + unique()
	w.typeLine(session, "echo "+typed)
	r.srv.until("the typed line's output", func() bool {
		return strings.Count(r.srv.screen(session), typed) >= 2
	})
	if strings.Contains(r.srv.screen(session), dropped) {
		t.Errorf("keys typed while disconnected reached the session")
	}
}

// TestReconnectSessionGone ends the session while the connection is down:
// coming back, its tab says so and opens it again.
func TestReconnectSessionGone(t *testing.T) {
	r := newRig(t)
	rl := r.throughRelay()
	w := r.connect(session)

	rl.cut()
	w.reconnecting()
	r.srv.must("tmux kill-session -t " + shellQuote("="+session))
	rl.restore()
	w.connected()
	w.Shown("the session's end", drive.ByLabel(tx.TerminalSessionEnded()))
	w.Click(drive.ByLabel(tx.TerminalReopen()))
	r.srv.until("the session again", func() bool { return r.srv.hasSession(session) })
	w.Shown("the terminal again", drive.ByKey(termKey(session)))
}

// TestSilentDrop stops the connection's bytes without ending it, as a
// sleeping laptop or a changed network does: only the keepalive finds out,
// here within seconds by the host's ServerAliveInterval, and the terminal
// reconnects as from any drop.
func TestSilentDrop(t *testing.T) {
	r := newRig(t)
	rl := r.throughRelay("ServerAliveInterval 1", "ServerAliveCountMax 2")
	w := r.connect(session)

	mark := w.App.Mark()
	rl.silence()
	w.reconnecting()
	rl.restore()
	w.WaitLog(mark, "connection state connected")
	w.ready(mark, session)
	if out := r.srv.inPane(session, helper+" ping").expect(0); !strings.Contains(out, "connected") {
		t.Errorf("ping from the pane said %q", out)
	}
}

// countLog counts the window's log lines containing substr after mark.
func countLog(w *terminal, mark int, substr string) int {
	n := 0
	for _, line := range w.App.Lines()[mark:] {
		if strings.Contains(line, substr) {
			n++
		}
	}
	return n
}
