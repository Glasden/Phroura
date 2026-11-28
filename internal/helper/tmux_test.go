package helper

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// testSep separates the fields of the snapshots the tests write.
const testSep = "|0123456789abcdef0123456789abcdef|"

// paneRecord is a pane's record as paneFormat(testSep) has tmux write it.
func paneRecord(fields ...string) string { return strings.Join(fields, testSep) + testSep + "\n" }

// snapshotCommand is sh writing the snapshot file holds as a fake tmux
// would: testSep in it replaced with the separator its -F asks for.
func snapshotCommand(file string) string {
	return "sep=$(printf '%s\\n' \"$@\" | grep -o '|[0-9a-f]\\{32\\}\\$p|' | head -n 1)\n" +
		"sed -e \"s/" + testSep + "/$sep/g\" -e \"s/" + snapshotRolePrefix(testSep) + "/|role-${sep#|}/g\" " + shellQuote(file) + "\n"
}

// TestParsePanesOddPaths checks records whose paths hold tabs, newlines
// and "|", as tmux writes them, and what tmux wrote on stderr before one.
func TestParsePanesOddPaths(t *testing.T) {
	odd := "/srv/a\tb\nc|d"
	output := "tmux: a warning\n" +
		paneRecord("ph-odd-1", "$1", odd, "1793448000", "0", "@1", "sh", "1", "%1", "101", odd+"/x\ty", "sh", "1", "/tmp/s") +
		paneRecord("ph-odd-2", "$2", "/srv/plain", "1793448000", "0", "@2", "sh", "1", "%2", "102", "/srv/plain", "sh", "1", "/tmp/s")
	snapshot := parsePanes(output, testSep)
	if len(snapshot.Sessions) != 2 {
		t.Fatalf("sessions = %+v", snapshot.Sessions)
	}
	s := snapshot.Sessions[0]
	if s.Name != "ph-odd-1" || s.Path != odd || s.Windows[0].Panes[0].CWD != odd+"/x\ty" || snapshot.Sessions[1].Path != "/srv/plain" {
		t.Fatalf("odd paths = %+v", snapshot.Sessions)
	}
}

// TestSnapshotOddPaths checks a real tmux's snapshot of a session whose
// directory holds a tab, a newline and a "|": tmux passes them through as
// they are, and the snapshot reads them.
func TestSnapshotOddPaths(t *testing.T) {
	_, runner, home := privateTmux(t, "/bin/sh")
	odd := path.Join(home, "a\tb\nc|d")
	if err := os.Mkdir(odd, 0o700); err != nil {
		t.Fatal(err)
	}
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-odd-1", "-c", odd, "-x", "80", "-y", "24")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-plain-1", "-c", home, "-x", "80", "-y", "24")
	deadline := time.Now().Add(5 * time.Second)
	for {
		snap, err := runner.snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.Sessions) == 2 && snap.Sessions[0].Path == odd && len(snap.Sessions[0].Windows) == 1 &&
			snap.Sessions[0].Windows[0].Panes[0].CWD == odd && snap.Sessions[1].Path == home {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot = %+v", snap.Sessions)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestParsePanes(t *testing.T) {
	row := func(name, window, pane, pid string) string {
		return paneRecord(name, "$1", "/srv/项目", "1793448000", "2", window, "窗口", "1", pane, pid, "/srv/项目/src", "bash", "1", "/tmp/tmux-1000/default")
	}
	output := row("项目", "@8", "%5", "101") + "bad" + testSep + "row" + testSep + "\n" + row("a", "@3", "%1", "102") +
		row("项目", "@8", "%4", "103") + row("项目", "@2", "%6", "104") + row("broken", "@0", "%0", "not-pid")
	snapshot := parsePanes(output, testSep)
	if len(snapshot.Sessions) != 2 || snapshot.Sessions[0].Name != "a" {
		t.Fatalf("sessions = %+v", snapshot.Sessions)
	}
	session := snapshot.Sessions[1]
	if snapshot.Socket != "/tmp/tmux-1000/default" {
		t.Fatalf("socket = %q", snapshot.Socket)
	}
	if session.Name != "项目" || session.Path != "/srv/项目" || session.Attached != 2 || session.Created != "2026-10-31T12:00:00Z" {
		t.Fatalf("session = %+v", session)
	}
	if len(session.Windows) != 2 || session.Windows[0].ID != "@8" || session.Windows[1].ID != "@2" {
		t.Fatalf("window order = %+v", session.Windows)
	}
	if got := session.Windows[0].Panes; len(got) != 2 || got[0].ID != "%5" || got[1].ID != "%4" || got[0].PID != 101 || got[0].CWD != "/srv/项目/src" || got[0].Agent != nil || !got[0].Active {
		t.Fatalf("panes = %+v", got)
	}
	b, _ := json.Marshal(parsePanes("malformed\n", testSep))
	if string(b) != `{"sessions":[]}` {
		t.Fatalf("empty = %s", b)
	}
	b, _ = json.Marshal(snapshot)
	if strings.Contains(string(b), `"windows":null`) || strings.Contains(string(b), `"panes":null`) {
		t.Fatalf("nil arrays: %s", b)
	}
}

func TestParsePanesSpawnPreset(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options []string
		preset  string
	}{
		{"preset", []string{testSpawnID, "$3", "auth", "impl"}, "impl"},
		{"empty option", []string{testSpawnID, "$3", "auth", ""}, ""},
		{"old format", []string{testSpawnID, "$3", "auth"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := []string{"ph-auth-1", "$4", "/srv/work", "1793448000", "0", "@0", "sh", "1", "%4", "101", "/srv/work", "sh", "1", "/tmp/private"}
			snap := parsePanes(paneRecord(append(fields, tc.options...)...), testSep)
			if len(snap.Sessions) != 1 || snap.Sessions[0].Spawn == nil {
				t.Fatal(snap)
			}
			spawn := snap.Sessions[0].Spawn
			if spawn.ID != testSpawnID || spawn.Parent != "$3" || spawn.Name != "auth" || spawn.Preset != tc.preset {
				t.Fatal(spawn)
			}
		})
	}
}

func TestTmuxArg(t *testing.T) {
	for in, want := range map[string]string{
		"":            "",
		"plain":       "plain",
		";":           `\;`,
		"status;":     `status\;`,
		`a\;`:         `a\\;`,
		"x;y":         "x;y",
		"ph-项目-1;":    `ph-项目-1\;`,
		"echo a; b ;": `echo a; b \;`,
	} {
		if got := tmuxArg(in); got != want {
			t.Errorf("tmuxArg(%q) = %q, want %q", in, got, want)
		}
	}
}

// privateTmux isolates each real-tmux test from developer sessions and rc files.
func privateTmux(t *testing.T, shell string) (Env, tmuxRunner, string) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is unavailable")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", shell)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("XDG_CONFIG_HOME", home)
	// kill-server hangs up the shells, and bash then writes its history into
	// home while the TempDir cleanup is removing it.
	t.Setenv("HISTFILE", "")
	env := osEnv()
	env.ShmRoot = t.TempDir()
	env.ProcRoot = ""
	runner := tmuxRunner{env: env, socket: path.Join(home, "tmux.sock")}
	t.Cleanup(func() { runner.run(context.Background(), "kill-server") })
	t.Log("private tmux socket:", runner.socket)
	return env, runner, home
}

func mustTmux(t *testing.T, runner tmuxRunner, args ...string) string {
	t.Helper()
	out, err := runner.run(context.Background(), args...)
	if err != nil {
		t.Fatalf("tmux %s: %v (%s)", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func waitFile(t *testing.T, name string) string {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(name)
		if err == nil && len(b) != 0 {
			return string(b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("file did not appear: %s", name)
	return ""
}

func mustSnapshot(t *testing.T, runner tmuxRunner) proto.TmuxSnapshot {
	t.Helper()
	snapshot, err := runner.snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func findSession(snapshot proto.TmuxSnapshot, name string) *proto.TmuxSession {
	for i := range snapshot.Sessions {
		if snapshot.Sessions[i].Name == name {
			return &snapshot.Sessions[i]
		}
	}
	return nil
}

func waitChange(t *testing.T, p *servePeer, name string, present bool) proto.TmuxSnapshot {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case snapshot := <-p.changes:
			if (findSession(snapshot, name) != nil) == present {
				return snapshot
			}
		case <-timer.C:
			t.Fatalf("no tmux.changed with %s present=%v", name, present)
		}
	}
}

// TestNewSessionSizeAndSnapshot checks that a new session has the size asked
// for, not tmux's 80x24, and reaches the terminal without waiting for the
// next tick: a slow interval would otherwise fail the wait.
func TestNewSessionSizeAndSnapshot(t *testing.T) {
	env, runner, _ := privateTmux(t, "/bin/sh")
	p := newServePeer(t, env, "--tmux-socket", runner.socket)
	p.hello(t)
	var initial proto.TmuxSnapshot
	if err := p.call(proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{IntervalMs: proto.MaxTmuxIntervalMs}, &initial); err != nil {
		t.Fatal(err)
	}
	if err := p.call(proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ph-size-1", CWD: "~", Cols: 123, Rows: 45}, nil); err != nil {
		t.Fatal(err)
	}
	waitChange(t, p, "ph-size-1", true)
	if size := mustTmux(t, runner, "display-message", "-p", "-t", "=ph-size-1:", "#{window_width}x#{window_height}"); size != "123x45" {
		t.Errorf("window size = %s, want 123x45", size)
	}
	// Without a size it stays tmux's default.
	if err := p.call(proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ph-size-2", CWD: "~"}, nil); err != nil {
		t.Fatal(err)
	}
	waitChange(t, p, "ph-size-2", true)
	if size := mustTmux(t, runner, "display-message", "-p", "-t", "=ph-size-2:", "#{window_width}x#{window_height}"); size != "80x24" {
		t.Errorf("default window size = %s, want 80x24", size)
	}
}

func TestServeRealTmux(t *testing.T) {
	env, runner, home := privateTmux(t, "/bin/sh")
	p := newServePeer(t, env, "--tmux-socket", runner.socket)
	hello := p.hello(t)
	if !hello.Tmux.Available || hello.Tmux.Version == "" {
		t.Fatalf("tmux hello = %+v", hello.Tmux)
	}
	t.Log("tmux version:", hello.Tmux.Version)
	var initial proto.TmuxSnapshot
	if err := p.call(proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{IntervalMs: 500}, &initial); err != nil {
		t.Fatal(err)
	}
	if initial.Sessions == nil || len(initial.Sessions) != 0 {
		t.Fatalf("initial snapshot = %+v", initial)
	}
	select {
	case change := <-p.changes:
		t.Fatalf("notification before subscription response: %+v", change)
	default:
	}
	newSession := func(params proto.TmuxNewSessionParams) {
		t.Helper()
		var result proto.TmuxNewSessionResult
		if err := p.call(proto.MethodTmuxNewSession, params, &result); err != nil {
			t.Fatal(err)
		}
		if result.Name != params.Name {
			t.Fatalf("result = %+v", result)
		}
	}
	newSession(proto.TmuxNewSessionParams{Name: "ph-a-10", CWD: "~"})
	marker := path.Join(home, "input-result")
	newSession(proto.TmuxNewSessionParams{
		Name: "ph-a-1", CWD: "~/", Input: "printf '%s' \"$TMUX_PANE\" > " + shellQuote(marker),
		Options: map[string]string{"status": "off", "@phroura": "v;"},
	})
	paneID := waitFile(t, marker)
	snapshot := waitChange(t, p, "ph-a-1", true)
	if snapshot.Socket != runner.socket {
		t.Fatalf("snapshot socket = %q, want %q", snapshot.Socket, runner.socket)
	}
	session := findSession(snapshot, "ph-a-1")
	if session.Path != home || session.Windows[0].Panes[0].CWD != home || session.Windows[0].Panes[0].ID != paneID {
		t.Fatalf("session = %+v; input pane = %q", session, paneID)
	}
	if paneID == mustTmux(t, runner, "display-message", "-p", "-t", "=ph-a-10:", "#{pane_id}") {
		t.Fatal("input hit the prefix sibling")
	}
	if got := mustTmux(t, runner, "show-options", "-t", "=ph-a-1:", "status"); got != "status off" {
		t.Fatalf("status = %q", got)
	}
	// A trailing ";" stays in its argument instead of ending the tmux command.
	if got := mustTmux(t, runner, "show-options", "-v", "-t", "=ph-a-1:", "@phroura"); got != "v;" {
		t.Fatalf("@phroura = %q", got)
	}
	semi := path.Join(home, "semi-result")
	newSession(proto.TmuxNewSessionParams{Name: "ph-semi-1", CWD: home, Input: "> " + shellQuote(semi) + ` printf '%s' tail\;`})
	if got := waitFile(t, semi); got != "tail;" {
		t.Fatalf("input ending in ';' = %q", got)
	}
	// Names and option keys that tmux would read as another command or target.
	requireCode(t, p.call(proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ph-opt-1", CWD: home, Options: map[string]string{"status;": "x"}}, nil), proto.CodeInvalidParams)
	if findSession(mustSnapshot(t, runner), "ph-opt-1") != nil {
		t.Fatal("rejected options still created a session")
	}
	for _, name := range []string{"ph-a-10:", "ph-a-10.0", ""} {
		requireCode(t, p.call(proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: name}, nil), proto.CodeInvalidParams)
	}
	// A trailing ";" is escaped, so it names the literal session "ph-a-10;".
	requireCode(t, p.call(proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: "ph-a-10;"}, nil), proto.CodeNotFound)
	mustTmux(t, runner, "has-session", "-t", "=ph-a-10")
	requireCode(t, p.call(proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ph-a-1", CWD: home}, nil), proto.CodeInvalidParams)
	requireCode(t, p.call(proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "missing-cwd", CWD: path.Join(home, "absent")}, nil), proto.CodeNotFound)
	file := path.Join(home, "not-directory")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	requireCode(t, p.call(proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "file-cwd", CWD: file}, nil), proto.CodeNotFound)
	newSession(proto.TmuxNewSessionParams{Name: "ph-项目-一", CWD: home})
	unicode := findSession(waitChange(t, p, "ph-项目-一", true), "ph-项目-一")
	if unicode.Name != "ph-项目-一" {
		t.Fatalf("unicode round trip = %+v", unicode)
	}
	if err := p.call(proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: "ph-a-1"}, nil); err != nil {
		t.Fatal(err)
	}
	afterKill := waitChange(t, p, "ph-a-1", false)
	if findSession(afterKill, "ph-a-10") == nil {
		t.Fatal("kill removed the prefix sibling")
	}
	requireCode(t, p.call(proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: "ph-a-1"}, nil), proto.CodeNotFound)
	mustTmux(t, runner, "has-session", "-t", "=ph-a-10")
	// By its identity, a session goes only if it is still the one that was seen: a
	// new one under the old name stays, and the identity works without the name.
	newSession(proto.TmuxNewSessionParams{Name: "ph-same-1", CWD: home})
	seen := findSession(waitChange(t, p, "ph-same-1", true), "ph-same-1")
	kill := func(name, id, created string) error {
		return p.call(proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: name, ID: id, Created: created}, nil)
	}
	requireCode(t, kill("ph-same-1", "$999", seen.Created), proto.CodeNotFound)
	requireCode(t, kill("ph-same-1", seen.ID, "2000-01-01T00:00:00Z"), proto.CodeNotFound)
	mustTmux(t, runner, "has-session", "-t", "=ph-same-1")
	// The step that closes compares for itself: what a server started after the
	// list would meet.
	at, err := time.Parse(time.RFC3339, seen.Created)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&serveState{tmux: runner}).killIfCreated(context.Background(), seen.ID, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	mustTmux(t, runner, "has-session", "-t", "=ph-same-1")
	if err := kill("ph-same-1", seen.ID, seen.Created); err != nil {
		t.Fatal(err)
	}
	waitChange(t, p, "ph-same-1", false)
	newSession(proto.TmuxNewSessionParams{Name: "ph-same-1", CWD: home})
	replaced := findSession(waitChange(t, p, "ph-same-1", true), "ph-same-1")
	if replaced.ID == seen.ID {
		t.Fatal("tmux reused the ID within a server's life")
	}
	requireCode(t, kill("ph-same-1", seen.ID, seen.Created), proto.CodeNotFound)
	mustTmux(t, runner, "has-session", "-t", "=ph-same-1")
	if err := kill("ph-same-1", "", ""); err != nil {
		t.Fatal(err)
	}
	// Renames: a name starting with "-" and ending in ";" arrives whole.
	rename := func(name, newName string) error {
		return p.call(proto.MethodTmuxRename, proto.TmuxRenameParams{Name: name, NewName: newName}, nil)
	}
	if err := rename("ph-a-10", "-x;"); err != nil {
		t.Fatal(err)
	}
	if findSession(waitChange(t, p, "-x;", true), "ph-a-10") != nil {
		t.Fatal("the old name stayed")
	}
	requireCode(t, rename("ph-a-10", "y"), proto.CodeNotFound)
	requireCode(t, rename("-x;", "ph-项目-一"), proto.CodeInvalidParams)
	requireCode(t, rename("-x;", "bad name"), proto.CodeInvalidParams)
	if err := rename("-x;", "-x;"); err != nil {
		t.Fatal(err)
	}
	if err := rename("-x;", "ph-a-10"); err != nil {
		t.Fatal(err)
	}
	mustTmux(t, runner, "has-session", "-t", "=ph-a-10")
	// Existing external names need not satisfy newSession's name rules.
	mustTmux(t, runner, "new-session", "-d", "-s", "external session", "-c", home)
	if err := p.call(proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: "external session"}, nil); err != nil {
		t.Fatal(err)
	}
	// The command is one shell-quoted argv string, including apostrophes and
	// shell metacharacters; environment values reach the pane unchanged.
	argvFile := path.Join(home, "argv-result")
	argument := "quotes ' and spaces; $(echo SHOULD_NOT_RUN)"
	newSession(proto.TmuxNewSessionParams{
		Name: "ph-argv-1", CWD: home,
		Command: []string{"/bin/sh", "-c", `printf '%s' "$1|$SERVE_TEST" > "$2"; exec /bin/sh`, "test", argument, argvFile},
		Env:     map[string]string{"SERVE_TEST": "env value ' $literal"},
	})
	if got := waitFile(t, argvFile); got != argument+"|env value ' $literal" {
		t.Fatalf("argv/env round trip = %q", got)
	}
	// Replacing a subscription changes its interval and retains one worker:
	// the new worker's first tick is a full interval after the call began.
	start := time.Now()
	var baseline proto.TmuxSnapshot
	if err := p.call(proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{IntervalMs: 1000}, &baseline); err != nil {
		t.Fatal(err)
	}
	for len(p.changes) > 0 {
		<-p.changes
	}
	// Made behind serve's back: tmux.newSession would not wait for a tick.
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-resub-1", "-c", home)
	waitChange(t, p, "ph-resub-1", true)
	if elapsed := time.Since(start); elapsed < 950*time.Millisecond {
		t.Fatalf("replacement used old polling interval: %s", elapsed)
	}
}

func TestServeSlowShellInput(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is unavailable")
	}
	env, runner, home := privateTmux(t, bash)
	// tmux starts a login shell, so explicitly source the slow interactive rc.
	rc := "printf starting > \"$HOME/starting\"\nsleep 3\nprintf ready > \"$HOME/ready\"\n"
	for file, content := range map[string]string{".bashrc": rc, ".bash_profile": ". \"$HOME/.bashrc\"\n"} {
		if err := os.WriteFile(path.Join(home, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := newServePeer(t, env, "--tmux-socket", runner.socket)
	p.hello(t)
	marker := path.Join(home, "slow-input")
	start := time.Now()
	params := proto.TmuxNewSessionParams{Name: "ph-slow-1", CWD: home, Input: "printf ok > " + shellQuote(marker)}
	if err := p.call(proto.MethodTmuxNewSession, params, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path.Join(home, "ready")); err == nil {
		t.Skip("the call outlasted the 3s rc; the slow-rc probe proves nothing on this machine")
	}
	waitFile(t, path.Join(home, "starting"))
	if got := waitFile(t, marker); got != "ok" {
		t.Fatalf("slow input = %q", got)
	}
	if got := waitFile(t, path.Join(home, "ready")); got != "ready" {
		t.Fatalf("rc marker = %q", got)
	}
	t.Logf("E-7: bash login + interactive rc slept 3s; input survived; elapsed %s", time.Since(start))
}

func TestTmuxCommandFailures(t *testing.T) {
	// Fake executables allow failure paths without touching any real server.
	dir := t.TempDir()
	executable := path.Join(dir, "tmux")
	env := Env{LookPath: func(string) (string, error) { return executable, nil }}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(executable, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	runner := tmuxRunner{env: env}
	write("echo 'no server running on private-test-socket' >&2; exit 1")
	snapshot, err := runner.snapshot(context.Background())
	if err != nil || !reflect.DeepEqual(snapshot, proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}) {
		t.Fatalf("no server = %+v, %v", snapshot, err)
	}
	for _, absent := range []string{"No such file or directory", "Connection refused"} {
		write("echo 'error connecting to private-test-socket (" + absent + ")' >&2; exit 1")
		snapshot, err = runner.snapshot(context.Background())
		if err != nil || !reflect.DeepEqual(snapshot, proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}) {
			t.Fatalf("%s = %+v, %v", absent, snapshot, err)
		}
	}
	// A server out of reach still has its sessions: an empty list would end them.
	for _, unreachable := range []string{"Permission denied", "Operation not permitted"} {
		write("echo 'error connecting to private-test-socket (" + unreachable + ")' >&2; exit 1")
		_, err = runner.snapshot(context.Background())
		requireCode(t, err, proto.CodeInternalError)
	}
	// A client that reached a server on its way out asks again and hears the rest.
	exiting := func() {
		t.Helper()
		asked := path.Join(dir, "asked")
		if err := os.RemoveAll(asked); err != nil {
			t.Fatal(err)
		}
		write("if [ ! -e '" + asked + "' ]; then : > '" + asked + "'; echo 'server exited unexpectedly' >&2; exit 1; fi; echo 'no server running on private-test-socket' >&2; exit 1")
	}
	exiting()
	snapshot, err = runner.snapshot(context.Background())
	if err != nil || !reflect.DeepEqual(snapshot, proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}) {
		t.Fatalf("exiting server = %+v, %v", snapshot, err)
	}
	exiting()
	if found, err := runner.exists(context.Background(), "x"); found || err != nil {
		t.Fatalf("exiting server has session = %v, %v", found, err)
	}
	write("echo 'no current target' >&2; exit 1")
	if found, err := runner.exists(context.Background(), "x"); found || err != nil {
		t.Fatalf("server without sessions has session = %v, %v", found, err)
	}
	// One that goes on saying so has told nothing: an empty list would end its sessions.
	write("echo 'server exited unexpectedly' >&2; exit 1")
	_, err = runner.snapshot(context.Background())
	requireCode(t, err, proto.CodeInternalError)
	_, err = runner.exists(context.Background(), "x")
	requireCode(t, err, proto.CodeInternalError)
	write("echo 'tmux failed' >&2; exit 1")
	_, err = runner.snapshot(context.Background())
	requireCode(t, err, proto.CodeInternalError)
	_, err = runner.exists(context.Background(), "x")
	requireCode(t, err, proto.CodeInternalError)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runner.snapshot(ctx); err == nil {
		t.Fatal("cancelled command succeeded")
	}
	write("exec sleep 10")
	deadlineCtx, deadlineCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer deadlineCancel()
	started := time.Now()
	if _, err := runner.snapshot(deadlineCtx); err == nil || time.Since(started) > time.Second {
		t.Fatalf("timed command did not fail promptly: %v", err)
	}
	// No command stderr, input, or environment value escapes into CLI logs or RPC.
	sentinel := "sentinel-secret-value"
	write("case \"$*\" in *has-session*) echo \"can't find session: x\" >&2; exit 1;; esac\necho " + sentinel + " >&2; exit 1")
	p := newServePeer(t, env)
	p.hello(t)
	err = p.call(proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "x", CWD: dir, Input: sentinel, Env: map[string]string{"VALUE": sentinel}}, nil)
	requireCode(t, err, proto.CodeInternalError)
	if strings.Contains(err.Error(), sentinel) || strings.Contains(p.logs.String(), sentinel) {
		t.Fatal("secret leaked through error")
	}
}

func TestTmuxSnapshotRoleQueryPreservesConnectionErrors(t *testing.T) {
	for _, tc := range []struct {
		name, diagnostic string
		code             int
	}{
		{"absent", "error connecting to private-test-socket (No such file or directory)", 0},
		{"unreachable", "error connecting to private-test-socket (Permission denied)", proto.CodeInternalError},
		{"failed", "tmux failed", proto.CodeInternalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := path.Join(t.TempDir(), "calls")
			runner := searchFakeRunner(t, "printf '%s\\n' \"$*\" >> "+shellQuote(calls)+"\nprintf '%s\\n' "+shellQuote(tc.diagnostic)+" >&2\nexit 1")
			got, err := runner.snapshot(t.Context())
			if tc.code == 0 {
				if err != nil || !reflect.DeepEqual(got, proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}) {
					t.Fatalf("snapshot = %+v, err = %v", got, err)
				}
			} else {
				requireCode(t, err, tc.code)
			}
			if b, err := os.ReadFile(calls); err != nil || strings.Count(string(b), "\n") != 1 || !strings.Contains(string(b), "run-shell -C") {
				t.Fatalf("expected only the combined query, got %q (%v)", b, err)
			}
		})
	}
}

// Keep stream closure independent of tmux availability.
func TestServePollingStopsOnEOF(t *testing.T) {
	env, runner, _ := privateTmux(t, "/bin/sh")
	input, send := io.Pipe()
	receive, output := io.Pipe()
	env.Stdin = input
	done := make(chan int, 1)
	go func() {
		done <- Run(env, []string{"serve", "--stdio", "--tmux-socket", runner.socket}, output, io.Discard)
	}()
	client := proto.NewConn(stdioStream{receive, send}, proto.ConnOptions{})
	go client.Run()
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Call(ctx, proto.MethodHello, proto.ServeHelloParams{Protocol: proto.Version}, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.Call(ctx, proto.MethodTmuxSubscribe, nil, nil); err != nil {
		t.Fatal(err)
	}
	send.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit = %d", code)
		}
	case <-ctx.Done():
		t.Fatal("subscribed serve did not exit on EOF")
	}
}

// Polling errors retain the last baseline; recovery emits one complete change.
func TestServePollingRecovery(t *testing.T) {
	dir := t.TempDir()
	executable := path.Join(dir, "tmux")
	snapshotFile, failFile := path.Join(dir, "snapshot"), path.Join(dir, "fail")
	if err := os.WriteFile(snapshotFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$*\" in *-V*) echo 'tmux 3.4'; exit 0;; esac\n" +
		"if test -f " + shellQuote(failFile) + "; then echo sentinel-secret-value >&2; exit 1; fi\n" +
		snapshotCommand(snapshotFile)
	if err := os.WriteFile(executable, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	env := Env{LookPath: func(name string) (string, error) {
		if name == "tmux" {
			return executable, nil
		}
		return "", exec.ErrNotFound
	}}
	p := newServePeer(t, env)
	p.hello(t)
	if err := p.call(proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{IntervalMs: 500}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(failFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(p.logs.String(), "tmux snapshot failed") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if logs := p.logs.String(); !strings.Contains(logs, "tmux snapshot failed") || strings.Contains(logs, "sentinel-secret-value") {
		t.Fatalf("polling log = %q", logs)
	}
	select {
	case change := <-p.changes:
		t.Fatalf("failed poll emitted %+v", change)
	default:
	}
	row := paneRecord("ph-recovered-1", "$1", dir, "1793448000", "0", "@0", "sh", "1", "%0", "123", dir, "sh", "1", "/tmp/tmux-1000/default")
	if err := os.WriteFile(snapshotFile, []byte(row), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(failFile); err != nil {
		t.Fatal(err)
	}
	got := waitChange(t, p, "ph-recovered-1", true)
	if !reflect.DeepEqual(got, parsePanes(row, testSep)) {
		t.Fatalf("recovered snapshot = %+v", got)
	}
	select {
	case change := <-p.changes:
		t.Fatalf("unchanged snapshot emitted %+v", change)
	case <-time.After(650 * time.Millisecond):
	}
}

// TestDollarsThroughTmux reads back what holds a "$" from the tmux that is here,
// whichever way this version prints one (proto.TmuxPrinted): paths, the socket,
// which the terminal compares with $TMUX's (protocol §6.5), and a name.
func TestDollarsThroughTmux(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	socketDir := path.Join(home, "$s")
	if err := os.Mkdir(socketDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runner.socket = path.Join(socketDir, "t.sock")
	t.Cleanup(func() { runner.run(context.Background(), "kill-server") })
	ctx := context.Background()
	dirs := map[string]string{}
	for i, name := range []string{"$x", `\$x`, `\\$x`, `a$b`, "a$", "$1", "${y}", "$_z"} {
		dir := path.Join(home, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		session := "ph-" + strconv.Itoa(i)
		dirs[session] = dir
		writeTestFile(t, path.Join(dir, "file"), "x")
		if out, err := runner.runIn(ctx, dir, "new-session", "-d", "-s", session, "-x", "80", "-y", "24"); err != nil {
			t.Fatalf("%s: %v (%s)", name, err, out)
		}
	}
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-$n-1", "-c", home, "-x", "80", "-y", "24")
	deadline := time.Now().Add(5 * time.Second)
	var snap proto.TmuxSnapshot
	for {
		var err error
		if snap, err = runner.snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		settled := len(snap.Sessions) == len(dirs)+1
		for _, session := range snap.Sessions {
			if dir, ok := dirs[session.Name]; ok && (session.Path != dir || session.Windows[0].Panes[0].CWD != dir) {
				settled = false
			}
		}
		if settled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot = %+v", snap.Sessions)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if snap.Socket != runner.socket {
		t.Errorf("snapshot's socket %q, want %q", snap.Socket, runner.socket)
	}
	s := serveState{cli: &cli{env: e}, tmux: runner}
	for _, session := range snap.Sessions {
		dir, ok := dirs[session.Name]
		if !ok {
			// What tmux stores for "ph-$n-1" depends on its version, but the name
			// the snapshot gives has to find the session.
			if found, err := runner.exists(ctx, session.Name); err != nil || !found {
				t.Errorf("session %q: found %v, %v", session.Name, found, err)
			}
			continue
		}
		pane := session.Windows[0].Panes[0].ID
		r := s.resolvePath(ctx, proto.PathResolveParams{Text: "file", Pane: &pane})
		if r.Path == nil || *r.Path != path.Join(dir, "file") {
			t.Errorf("resolved in %q: %+v", dir, r)
		}
	}
	identities, known := s.spawnCleanupSessions(ctx)
	if !known || len(identities) != len(dirs)+1 {
		t.Fatalf("identities %+v, %v", identities, known)
	}
	for _, identity := range identities {
		if identity.Socket != runner.socket {
			t.Errorf("identity's socket %q, want %q", identity.Socket, runner.socket)
		}
	}
}
