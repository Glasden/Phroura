package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const spawnTestHelperEnv = "PHROURA_SPAWN_TEST_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(spawnTestHelperEnv) == "1" {
		agentAdapters = append(agentAdapters, fakeTurnAgent{})
		proto.Agents = append(proto.Agents, proto.AgentSpec{Kind: "fakeagent", Spawn: true, Hooks: true})
		if len(os.Args) > 1 && os.Args[1] == "fake-tui" {
			os.Exit(spawnFakeTUI())
		}
		os.Exit(Main(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}
func spawnTestState(e Env, runner tmuxRunner) *serveState {
	return &serveState{cli: &cli{env: e, stdout: os.Stdout, stderr: &syncWriter{w: os.Stderr}}, tmux: runner, tmuxNudge: make(chan struct{}, 1)}
}
func spawnTestLaunch(t *testing.T, e Env, runner tmuxRunner, home, input string) (*serveState, proto.SpawnMeta) {
	t.Helper()
	parent := findSession(mustSnapshot(t, runner), "ph-parent")
	if parent == nil {
		t.Fatal("missing parent")
	}
	s := spawnTestState(e, runner)
	p := proto.AgentLaunchParams{ID: testSpawnID, Session: "ph-child", CWD: home, Kind: proto.AgentCodex, Preset: "exec", Mode: "exec", Input: input, Prompt: "private-prompt-sentinel", Parent: parent.ID, ParentName: parent.Name, ParentSocket: runner.socket, Name: "auth", Cols: 80, Rows: 24}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	_, err := s.launchSpawn(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := spawnDirectory(e, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	var meta proto.SpawnMeta
	if !spawnJSON(dir, proto.SpawnMetaFile, &meta) {
		t.Fatal("missing meta")
	}
	return s, meta
}
func TestSpawnRealShells(t *testing.T) {
	for _, name := range []string{"bash", "dash", "zsh", "fish"} {
		t.Run(name, func(t *testing.T) {
			shell, err := exec.LookPath(name)
			if err != nil {
				t.Skip(name + " is unavailable")
			}
			for _, scenario := range []string{"zero", "nonzero", "ctrl-c", "kill-session"} {
				t.Run(scenario, func(t *testing.T) {
					e, runner, home := privateTmux(t, shell)
					e.ProcRoot = "/proc"
					runner.env = e
					t.Setenv(spawnTestHelperEnv, "1")
					mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home, "-x", "80", "-y", "24")
					mustTmux(t, runner, "set-option", "-g", "default-shell", shell)
					command := `sh -c 'printf answer > "$PHROURA_RESULT_FILE"; exit 0'`
					want := "exited"
					if scenario == "nonzero" {
						command = `sh -c 'exit 7'`
					}
					if scenario == "ctrl-c" || scenario == "kill-session" {
						command = "sleep 60"
					}
					if scenario == "ctrl-c" {
						want = "interrupted"
					}
					if scenario == "kill-session" {
						want = "closed"
					}
					s, meta := spawnTestLaunch(t, e, runner, home, command)
					dir, err := spawnDirectory(e, meta.ID)
					if err != nil {
						t.Fatal(err)
					}
					defer dir.Close()
					deadline := time.Now().Add(8 * time.Second)
					var start proto.SpawnEvent
					for time.Now().Before(deadline) {
						for _, ev := range spawnEvents(dir) {
							if ev.Event == "started" {
								start = ev
							}
						}
						if start.Shell > 0 {
							break
						}
						time.Sleep(10 * time.Millisecond)
					}
					if start.Shell == 0 {
						out := mustTmux(t, runner, "capture-pane", "-p", "-t", meta.TmuxID+":")
						t.Fatalf("no started, pane=%s", out)
					}
					if scenario == "ctrl-c" || scenario == "kill-session" {
						// Wait for the long-lived fake agent, not the short __spawn process.
						for time.Now().Before(deadline) {
							b, _ := readFileLimit(path.Join("/proc", fmt.Sprint(start.Shell), "task", fmt.Sprint(start.Shell), "children"), 4096)
							ready := false
							for _, pid := range strings.Fields(string(b)) {
								comm, _, ok := readStat(path.Join("/proc", pid, "stat"))
								if ok && comm == "sleep" {
									ready = true
								}
							}
							if ready {
								break
							}
							time.Sleep(10 * time.Millisecond)
						}
						if scenario == "ctrl-c" {
							mustTmux(t, runner, "send-keys", "-t", meta.TmuxID+":", "C-c")
						} else {
							mustTmux(t, runner, "kill-session", "-t", meta.TmuxID)
						}
					}
					var out spawnOutcome
					probe := spawnProbe{}
					for time.Now().Before(deadline) {
						out = spawnEvaluate(e, dir, meta, probe)
						probe = out.Probe
						if out.State == want {
							break
						}
						time.Sleep(40 * time.Millisecond)
					}
					if out.State != want {
						t.Fatalf("want %s, got %+v", want, out)
					}
					if scenario == "zero" && (out.Reply != "answer" || spawnJoinCode(&out) != 0) {
						t.Fatal(out)
					}
					if scenario == "nonzero" && (out.Reason != "child_error" || spawnJoinCode(&out) != 1) {
						t.Fatal(out)
					}
					if scenario == "ctrl-c" || scenario == "kill-session" {
						// Serve must publish process-derived outcomes even when the killed
						// session no longer occurs in list-panes.
						now := time.Now()
						s.cli.env.Now = func() time.Time { return now }
						if _, err := s.spawnSnapshot(context.Background()); err != nil {
							t.Fatal(err)
						}
						now = now.Add(time.Second)
						if _, err := s.spawnSnapshot(context.Background()); err != nil {
							t.Fatal(err)
						}
						e.ProcRoot = "/missing-proc"
						r := spawnEvaluate(e, dir, meta, spawnProbe{})
						if r.State != want {
							t.Fatalf("sandbox state %+v", r)
						}
					}
					if scenario != "kill-session" {
						pane := mustTmux(t, runner, "capture-pane", "-p", "-t", meta.TmuxID+":")
						if strings.Contains(pane, "private-prompt-sentinel") {
							t.Fatal("prompt leaked into pane")
						}
					}
				})
			}
		})
	}
}

// asTmuxCaller is e as a command run in session id of runner's server: what
// a child's parent is to the CLI (§6.12).
func asTmuxCaller(t *testing.T, e Env, runner tmuxRunner, id string) Env {
	t.Helper()
	pid := mustTmux(t, runner, "display-message", "-p", "#{pid}")
	old := e.Getenv
	e.Getenv = func(key string) string {
		if key == "TMUX" {
			return runner.socket + "," + pid + "," + strings.TrimPrefix(id, "$")
		}
		if old == nil {
			return ""
		}
		return old(key)
	}
	return e
}

func TestSpawnTmuxSeparatorsAndShellValidation(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	e.ProcRoot = "/proc"
	runner.env = e
	t.Setenv(spawnTestHelperEnv, "1")
	// A cwd ending in ';' also tests an environment value ending in ';' via
	// the independent option sequence below. Values must stay literal.
	odd := path.Join(home, "directory;")
	if err := os.Mkdir(odd, 0700); err != nil {
		t.Fatal(err)
	}
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	args := []string{"new-session", "-d", "-s", "literal", "-c", tmuxArg(odd), "-e", tmuxArg("TEST_VALUE=literal;"), ";", "set-option", "-t", "=literal:", "status", "off", ";", "set-option", "-t", "=literal:", "@literal", tmuxArg("value;"), ";", "set-option", "-t", "=literal:", "@next", "safe"}
	if out, err := runner.runEscaped(context.Background(), args...); err != nil {
		t.Fatalf("literal semicolon: %s %v", out, err)
	}
	if got := mustTmux(t, runner, "show-options", "-v", "-t", "=literal:", "@literal"); got != "value;" {
		t.Fatal(got)
	}
	if got := mustTmux(t, runner, "show-options", "-v", "-t", "=literal:", "@next"); got != "safe" {
		t.Fatal(got)
	}
	if got := mustTmux(t, runner, "show-environment", "-t", "=literal:", "TEST_VALUE"); got != "TEST_VALUE=literal;" {
		t.Fatal(got)
	}
	for _, input := range []string{"echo 'private-unclosed", "sleep 1 &", "echo x |", "echo x \\", "exec sleep 1", "exec\tsleep 1", " ; "} {
		_, err := runner.spawnLine(context.Background(), proto.AgentLaunchParams{ID: testSpawnID, Mode: "exec", Input: input})
		e := requireCode(t, err, proto.CodeInvalidParams)
		if strings.Contains(e.Error(), "private-unclosed") {
			t.Fatal("syntax diagnostic leaked command")
		}
	}
	_, err := runner.spawnLine(context.Background(), proto.AgentLaunchParams{Mode: "tui"})
	requireCode(t, err, proto.CodeUnsupported)
	s, meta := spawnTestLaunch(t, e, runner, odd, "true ;  ")
	dir, err := spawnDirectory(e, meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	info, err := dir.Stat(proto.SpawnMetaFile)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	snap, err := s.spawnSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	child := findSession(snap, "ph-child")
	if child == nil || child.Spawn == nil || child.Spawn.ID != testSpawnID || child.Spawn.Parent != meta.Parent || child.Spawn.Name != "auth" {
		t.Fatal(child)
	}
	// Only its parent closes a child, by id too (§7.8).
	if code, _, _ := runCLI(t, e, "close", meta.ID); code != 6 {
		t.Fatalf("close from outside the parent = %d, want 6", code)
	}
	code, out, stderr := runCLI(t, asTmuxCaller(t, e, runner, meta.Parent), "close", meta.ID)
	// A child that is no delegation: what was closed, and no next.
	if code != 0 || out != "closed "+meta.ID+" (session "+meta.Session+")\n" || stderr != "" {
		t.Fatal(code, out, stderr)
	}
	if ok, _ := runner.exists(context.Background(), "ph-parent"); !ok {
		t.Fatal("close touched parent")
	}
}

func TestSpawnRollbackOnInputFailure(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	executable, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := path.Join(home, "tmux-wrapper")
	script := "#!/bin/sh\nfor arg do\n if [ \"$arg\" = send-keys ]; then printf '%s\\n' 'private diagnostic must not escape' >&2; exit 1; fi\ndone\nexec " + shellQuote(executable) + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	lookup := e.LookPath
	e.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return wrapper, nil
		}
		return lookup(name)
	}
	runner.env = e
	s := spawnTestState(e, runner)
	p := proto.AgentLaunchParams{ID: testSpawnID, Session: "ph-child", CWD: home, Kind: proto.AgentCodex, Preset: "exec", Mode: "exec", Input: "true", Prompt: "private prompt must not escape", Name: "child"}
	_, err = s.launchSpawn(context.Background(), p)
	rpc := requireCode(t, err, proto.CodeInternalError)
	if strings.Contains(rpc.Error(), "private") {
		t.Fatal("diagnostic leaked", rpc)
	}
	if yes, err := runner.exists(context.Background(), "ph-child"); err != nil || yes {
		t.Fatal("child survived rollback", yes, err)
	}
	location, _ := spawnPath(e, testSpawnID)
	if _, err := os.Stat(location); !os.IsNotExist(err) {
		t.Fatal("result directory survived rollback", err)
	}
	if yes, err := runner.exists(context.Background(), "ph-parent"); err != nil || !yes {
		t.Fatal("rollback touched parent", yes, err)
	}
}
func TestCloseRefusesReusedIdentity(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	session := mustSnapshot(t, runner).Sessions[0]
	base, err := spawnBase(e, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = base.Mkdir(testSpawnID, 0700); err != nil {
		t.Fatal(err)
	}
	base.Close()
	d, err := spawnDirectory(e, testSpawnID)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	meta := proto.SpawnMeta{ID: testSpawnID, TmuxID: session.ID, Socket: runner.socket, Created: "2000-01-01T00:00:00Z"}
	spawnWriteJSON(d, proto.SpawnMetaFile, meta)
	code, out, _ := runCLI(t, e, "close", testSpawnID)
	if code != 6 || out != "" {
		t.Fatal(code, out)
	}
	if yes, _ := runner.exists(context.Background(), "ph-parent"); !yes {
		t.Fatal("closed reused identity")
	}
}

// A new server numbers its sessions from $0 again on the same socket: the first
// session after a restart has the parent's $N and must not inherit its children.
func TestChildrenAfterTmuxServerRestart(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	e.ProcRoot = "/proc"
	runner.env = e
	t.Setenv(spawnTestHelperEnv, "1")
	// $TMUX as a real pane sees it, not assembled by the test.
	paneTMUX := func(session, file string) Env {
		t.Helper()
		out := path.Join(home, file)
		mustTmux(t, runner, "new-session", "-d", "-s", session, "-c", home, tmuxArg(`printf %s "$TMUX" > `+shellQuote(out)+`.tmp; mv `+shellQuote(out)+`.tmp `+shellQuote(out)+`; exec sleep 60`))
		value := waitFile(t, out)
		caller := e
		caller.Getenv = func(key string) string {
			if key == "TMUX" {
				return value
			}
			return e.Getenv(key)
		}
		return caller
	}
	first := paneTMUX("ph-parent", "first")
	_, meta := spawnTestLaunch(t, e, runner, home, "true")
	pid, err := strconv.Atoi(mustTmux(t, runner, "display-message", "-p", "#{pid}"))
	if err != nil {
		t.Fatal(err)
	}
	if meta.ServerPid != pid || meta.ServerStart == "" || meta.ServerStart != spawnServerStart(e, pid) {
		t.Fatalf("meta names server %d start %q; tmux says pid %d", meta.ServerPid, meta.ServerStart, pid)
	}
	if got := spawnListedChildren(t, first); got != 1 {
		t.Fatalf("parent lists %d children", got)
	}

	mustTmux(t, runner, "kill-server")
	// A new-session right after kill-server can reach the server on its way out.
	for deadline := time.Now().Add(6 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path.Join("/proc", strconv.Itoa(pid))); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the old server did not exit")
		}
	}
	next := paneTMUX("ph-next", "next")
	if id := findSession(mustSnapshot(t, runner), "ph-next").ID; id != meta.Parent {
		t.Fatalf("new session is %s, the parent was %s: the test needs them equal", id, meta.Parent)
	}
	if got := spawnListedChildren(t, next); got != 0 {
		t.Fatalf("new session after the restart lists %d children", got)
	}
	if code, _, _ := runCLI(t, next, "join", "--name", "auth", "--timeout", "0"); code != 6 {
		t.Fatalf("join --name exits %d", code)
	}
	if got := spawnListedChildren(t, next, "--all"); got != 1 {
		t.Fatalf("children --all lists %d", got)
	}
}

// tmux runs "#(cmd)" where it reads a format, and new-session's -s and -c and
// rename-session's new name are read as formats. A directory or a session called
// that must run nothing, and a directory must be the one the session starts in.
func TestSessionNamesAndDirectoriesAreNotFormats(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	e.ProcRoot = "/proc"
	runner.env = e
	t.Setenv(spawnTestHelperEnv, "1")
	dir := func(name string) string {
		t.Helper()
		full := path.Join(home, name)
		if err := os.Mkdir(full, 0700); err != nil {
			t.Fatal(err)
		}
		return full
	}
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	// What this is about: tmux does run it. It runs the job for the client that
	// asked, and SIGTERMs it as that client goes, which tmux new-session does at
	// once: on a loaded machine the shell can go before it has written anything.
	// So the control asks again, a second apart, till the job has written.
	deadline := time.Now().Add(15 * time.Second)
	for i := 0; ; i++ {
		if i%20 == 0 {
			mustTmux(t, runner, "new-session", "-d", "-s", fmt.Sprintf("control-%d", i/20), "-c", path.Join(home, "#(cd;>control)"))
		}
		if _, err := os.Stat(path.Join(home, "control")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tmux did not run the control's job")
		}
		time.Sleep(50 * time.Millisecond)
	}

	first := dir("#(cd;>cwd)")
	_, meta := spawnTestLaunch(t, e, runner, first, "true")
	if s := findSession(mustSnapshot(t, runner), meta.Session); s == nil || s.Path != first {
		t.Fatalf("spawned session %+v, want the path %q", s, first)
	}
	second := dir("#[x]")
	name := "ph-#(cd;>name)-1"
	if _, err := runner.newSession(context.Background(), proto.TmuxNewSessionParams{Name: name, CWD: second}); err != nil {
		t.Fatal(err)
	}
	s := findSession(mustSnapshot(t, runner), name)
	if s == nil || s.Path != second {
		t.Fatalf("session %+v, want the path %q", s, second)
	}
	if _, err := runner.renameSession(context.Background(), proto.TmuxRenameParams{Name: name, NewName: "ph-#(cd;>renamed)-1"}); err != nil {
		t.Fatal(err)
	}
	// Each name comes back as it was asked for: what comes after looks it up by it.
	ctx := context.Background()
	for _, name := range []string{"ph-#[x]-1", "ph-##[x]-2", "ph-a#b-3", "ph-#[#(cd;>bracket)-4", "ph-#{session_id}-5"} {
		if _, err := runner.newSession(ctx, proto.TmuxNewSessionParams{Name: name, CWD: home}); err != nil {
			t.Fatal(err)
		}
		if findSession(mustSnapshot(t, runner), name) == nil {
			t.Errorf("no session called %q", name)
		}
		if exists, err := runner.exists(ctx, name); err != nil || !exists {
			t.Errorf("%q exists: %v, %v", name, exists, err)
		}
	}
	if _, err := runner.renameSession(ctx, proto.TmuxRenameParams{Name: "ph-#[x]-1", NewName: "ph-#[y]-1"}); err != nil {
		t.Fatal(err)
	}
	if findSession(mustSnapshot(t, runner), "ph-#[y]-1") == nil {
		t.Error("the renamed session is not called what it was renamed to")
	}
	time.Sleep(time.Second)
	for _, marker := range []string{"cwd", "name", "renamed", "bracket"} {
		if _, err := os.Stat(path.Join(home, marker)); err == nil {
			t.Errorf("tmux ran the job in %s", marker)
		}
	}
}

// The directory approved is where the child starts or it does not start: one that
// resolves elsewhere now was swapped since it was checked.
func TestSpawnLaunchRefusesAMovedDirectory(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	e.ProcRoot = "/proc"
	runner.env = e
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	parent := findSession(mustSnapshot(t, runner), "ph-parent")
	if parent == nil {
		t.Fatal("missing parent")
	}
	elsewhere := path.Join(home, "elsewhere")
	if err := os.Mkdir(elsewhere, 0700); err != nil {
		t.Fatal(err)
	}
	checked := path.Join(home, "checked")
	if err := os.Symlink(elsewhere, checked); err != nil {
		t.Fatal(err)
	}
	s := spawnTestState(e, runner)
	p := proto.AgentLaunchParams{ID: testSpawnID, Session: "ph-child", CWD: checked, Kind: proto.AgentCodex, Preset: "exec", Mode: "exec", Input: "true", Prompt: "task", Parent: parent.ID, ParentName: parent.Name, ParentSocket: runner.socket, Name: "auth"}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	_, err := s.launchSpawn(context.Background(), p)
	if e, ok := proto.AsError(err); !ok || e.Code != proto.CodeNotFound {
		t.Fatalf("launch in a directory that moved: %v", err)
	}
	if findSession(mustSnapshot(t, runner), "ph-child") != nil {
		t.Fatal("a session started")
	}
	if dir, err := spawnDirectory(e, testSpawnID); err == nil {
		dir.Close()
		t.Fatal("the child's files were left")
	}
}

// This is a child of the tmux shell, and invokes the real hook command entry
// in another process. It never starts an installed agent or reads its files.
func spawnFakeTUI() int {
	if len(os.Args) != 4 || os.Args[2] != "--task-file" {
		return 2
	}
	prompt, err := os.ReadFile(os.Args[3])
	if err != nil || !strings.Contains(string(prompt), "fake TUI task") {
		return 3
	}
	transcript := path.Join(path.Dir(os.Args[3]), "fake-transcript.jsonl")
	if os.WriteFile(transcript, nil, 0600) != nil {
		return 4
	}
	for _, r := range []turnReport{
		{Event: "turn_open", Phase: proto.SpawnPhaseStart, TurnID: "native-turn", SessionID: "fake-session", Transcript: transcript},
		{Event: "turn_done", TurnID: "native-turn", SessionID: "fake-session", Transcript: transcript, Reply: "fake TUI reply", HasReply: true},
	} {
		b, _ := json.Marshal(r)
		command := exec.Command(os.Args[0], "hook", "fakeagent")
		command.Stdin = strings.NewReader(string(b))
		if err := command.Run(); err != nil {
			return 5
		}
	}
	fmt.Fprintln(os.Stdout, "fake TUI ready")
	// A real TUI stays in the pane after finishing its turn.
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}
func TestSpawnRealTUIJoinSurvivesClose(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, runner, home := privateTmux(t, "/bin/sh")
	e.ProcRoot = "/proc"
	runner.env = e
	t.Setenv(spawnTestHelperEnv, "1")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	parent := mustSnapshot(t, runner).Sessions[0]
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := spawnTestState(e, runner)
	p := proto.AgentLaunchParams{ID: testSpawnID, Session: "ph-fake-child", Kind: "fakeagent", Preset: "default", Mode: proto.SpawnModeTUI, Input: shellQuote(helper) + " fake-tui", CWD: home, Prompt: "fake TUI task", Parent: parent.ID, ParentName: parent.Name, ParentSocket: runner.socket, Name: "fake"}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	result, err := s.launchSpawn(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	launched := result.(proto.AgentLaunchResult)
	deadline := time.Now().Add(8 * time.Second)
	for {
		dir, err := spawnDirectory(e, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		f := foldSpawnTurns(spawnAllEvents(dir))
		dir.Close()
		if len(f.Turns) == 1 && !f.Turns[0].EndAt.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake TUI did not report: %s", mustTmux(t, runner, "capture-pane", "-p", "-t", launched.TmuxID+":"))
		}
		time.Sleep(20 * time.Millisecond)
	}
	now := time.Now().Add(2 * time.Second)
	e.Now = func() time.Time { return now }
	for _, closed := range []bool{false, true} {
		if closed {
			code, out, stderr := runCLI(t, asTmuxCaller(t, e, runner, parent.ID), "close", p.ID)
			if code != 0 || !strings.HasPrefix(out, "closed "+p.ID+" ") || stderr != "" {
				t.Fatal(code, out, stderr)
			}
		}
		code, out, stderr := runCLI(t, e, "join", p.ID, "--timeout", "0", "--json")
		var r proto.SpawnJoinResult
		if code != 0 || json.Unmarshal([]byte(out), &r) != nil || r.Reply != "fake TUI reply" || r.State != "idle" || r.AgentSessionID != "fake-session" {
			t.Fatalf("closed=%v %d %s %s", closed, code, out, stderr)
		}
	}
}
func TestSpawnTUIWordsAndFishVersion(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	_, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	mustTmux(t, runner, "set-option", "-g", "default-shell", "/bin/sh")
	p := proto.AgentLaunchParams{ID: testSpawnID, Kind: "fakeagent", Mode: proto.SpawnModeTUI, Input: "fake --flag"}
	line, err := runner.spawnLine(context.Background(), p)
	if err != nil || !strings.Contains(line, `fake --flag --task-file "$PHROURA_PROMPT_FILE";`) || strings.Contains(line, "$(cat") {
		t.Fatal(line, err)
	}
	for _, v := range []string{"fish, version 3.3.1", "fish, version 2.7.0", "fish, version 3.0.0"} {
		if !spawnOldFish(v) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"fish, version 3.4.0", "fish, version 4.1.0", "unknown", "fish version x.y"} {
		if spawnOldFish(v) {
			t.Fatal(v)
		}
	}
	// This shell is only a version probe. Existing exec mode still accepts it.
	shellDir := path.Join(home, "shell")
	os.Mkdir(shellDir, 0700)
	fish := path.Join(shellDir, "fish")
	os.WriteFile(fish, []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'fish, version 3.3.1'; fi\n"), 0700)
	mustTmux(t, runner, "set-option", "-g", "default-shell", fish)
	_, err = runner.spawnLine(context.Background(), p)
	requireCode(t, err, proto.CodeUnsupported)
	p.Mode = proto.SpawnModeExec
	if _, err = runner.spawnLine(context.Background(), p); err != nil {
		t.Fatal("exec affected by old fish", err)
	}
	p.System = "append these instructions"
	_, err = runner.spawnLine(context.Background(), p)
	requireCode(t, err, proto.CodeUnsupported)
}

func TestSpawnLineByteLimit(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	mustTmux(t, runner, "set-option", "-g", "default-shell", "/bin/sh")
	p := proto.AgentLaunchParams{ID: testSpawnID, Session: "ph-child", CWD: home, Mode: proto.SpawnModeExec, Input: "true"}
	base, err := runner.spawnLine(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []int{0, 1} {
		t.Run(fmt.Sprint(extra), func(t *testing.T) {
			params := p
			params.Input += " #" + strings.Repeat("字", (proto.MaxSpawnLineBytes-len(base)-2)/3)
			params.Input += strings.Repeat("x", proto.MaxSpawnLineBytes-len(base)-(len(params.Input)-len(p.Input))+extra)
			line, err := runner.spawnLine(context.Background(), params)
			if extra == 0 {
				if err != nil || len(line) != proto.MaxSpawnLineBytes {
					t.Fatalf("length %d: %v", len(line), err)
				}
				return
			}
			rpc := requireCode(t, err, proto.CodeInvalidParams)
			if rpc.Message != "launch line is too long" {
				t.Fatal(rpc)
			}
			_, err = spawnTestState(e, runner).launchSpawn(context.Background(), params)
			requireCode(t, err, proto.CodeInvalidParams)
			if exists, err := runner.exists(context.Background(), params.Session); err != nil || exists {
				t.Fatal("long line created a session", err)
			}
			if dir, err := spawnDirectory(e, params.ID); err == nil {
				dir.Close()
				t.Fatal("long line created files")
			}
		})
	}
}

func TestAgySpawnLine(t *testing.T) {
	_, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	line, err := runner.spawnLine(context.Background(), proto.AgentLaunchParams{
		ID: testSpawnID, Kind: proto.AgentAgy, Mode: proto.SpawnModeTUI, Input: "agy --model test",
	})
	if err != nil || !strings.Contains(line, `agy --model test -i "$(cat "$PHROURA_PROMPT_FILE")";`) {
		t.Fatal(line, err)
	}
}

func TestSpawnLaunchSystemFileAndOptions(t *testing.T) {
	for _, tc := range []struct{ name, kind, mode, resume string }{
		{"codex", proto.AgentCodex, proto.SpawnModeExec, ""},
		{"claude", proto.AgentClaude, proto.SpawnModeTUI, ""},
		{"agy tui first", proto.AgentAgy, proto.SpawnModeTUI, ""},
		{"agy tui resume", proto.AgentAgy, proto.SpawnModeTUI, agySpawnConversation},
		{"agy exec first", proto.AgentAgy, proto.SpawnModeExec, ""},
		{"agy exec resume", proto.AgentAgy, proto.SpawnModeExec, agySpawnConversation},
	} {
		for _, system := range []string{"", "First line.\n第二行。\n"} {
			t.Run(fmt.Sprintf("%s/system=%t", tc.name, system != ""), func(t *testing.T) {
				e, runner, home := privateTmux(t, "/bin/sh")
				mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
				executable, err := exec.LookPath("tmux")
				if err != nil {
					t.Fatal(err)
				}
				argsFile, wrapper := path.Join(home, "tmux-args"), path.Join(home, "tmux-wrapper")
				script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> " + shellQuote(argsFile) + "\nfor arg do\n if [ \"$arg\" = send-keys ]; then exit 0; fi\ndone\nexec " + shellQuote(executable) + " \"$@\"\n"
				if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				lookup := e.LookPath
				e.LookPath = func(name string) (string, error) {
					if name == "tmux" {
						return wrapper, nil
					}
					return lookup(name)
				}
				runner.env = e
				p := proto.AgentLaunchParams{ID: testSpawnID, Session: "ph-child", CWD: home, Kind: tc.kind, Preset: "impl", Mode: tc.mode, Resume: tc.resume, Input: "true", Prompt: "task", System: system, Parent: "$0", ParentName: "ph-parent", Name: "auth"}
				if _, err := spawnTestState(e, runner).launchSpawn(context.Background(), p); err != nil {
					t.Fatal(err)
				}
				dir, err := spawnDirectory(e, p.ID)
				if err != nil {
					t.Fatal(err)
				}
				defer dir.Close()
				wantPrompt := fmt.Sprintf(proto.SpawnPromptSource, p.ParentName) + "\n" + p.Prompt
				if tc.kind == proto.AgentAgy && system != "" && tc.resume == "" {
					wantPrompt = proto.SpawnPromptWithSystem(system, wantPrompt)
				}
				prompt, err := dir.ReadFile(proto.SpawnPromptFile)
				if err != nil || string(prompt) != wantPrompt {
					t.Fatalf("prompt = %q, %v; want %q", prompt, err, wantPrompt)
				}
				systemFile := system != "" && tc.kind != proto.AgentAgy
				content, readErr := dir.ReadFile(proto.SpawnSystemFile)
				if !systemFile {
					if !os.IsNotExist(readErr) {
						t.Fatal("unexpected system file", readErr)
					}
				} else {
					if readErr != nil || string(content) != system {
						t.Fatal("system file changed", readErr)
					}
					info, err := dir.Stat(proto.SpawnSystemFile)
					if err != nil || info.Mode().Perm() != 0600 {
						t.Fatal("system permissions", err)
					}
				}
				args, err := os.ReadFile(argsFile)
				if err != nil {
					t.Fatal(err)
				}
				location, err := spawnPath(e, p.ID)
				if err != nil {
					t.Fatal(err)
				}
				env := "\n-e\n" + proto.SpawnEnvSystemFile + "=" + path.Join(location, proto.SpawnSystemFile) + "\n"
				if strings.Contains(string(args), proto.SpawnEnvSystemFile) != systemFile || systemFile && !strings.Contains(string(args), env) {
					t.Fatal("system environment does not match file")
				}
				if !strings.Contains(string(args), "\n;\nset-option\n-t\n=ph-child:\n"+proto.SpawnOptionPreset+"\nimpl\n") {
					t.Fatal("preset missing from atomic tmux call")
				}
				child := findSession(mustSnapshot(t, runner), p.Session)
				if child == nil || child.Spawn == nil || child.Spawn.Preset != p.Preset {
					t.Fatal("snapshot lost preset")
				}
			})
		}
	}
}

func TestSpawnTUISnapshotStoresOnlyProcessState(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	_, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-child", "-c", home)
	real := mustSnapshot(t, runner).Sessions[0]
	m.TmuxID, m.Created, m.Socket, m.Session = real.ID, real.Created, runner.socket, real.Name
	spawnWriteJSON(d, proto.SpawnMetaFile, m)
	mustTmux(t, runner, "set-option", "-t", m.TmuxID, proto.SpawnOptionID, m.ID)
	mustTmux(t, runner, "set-option", "-t", m.TmuxID, proto.SpawnOptionParent, "$3")
	mustTmux(t, runner, "set-option", "-t", m.TmuxID, proto.SpawnOptionName, m.Name)
	appendTurnEvents(t, d, turnEvent("start", "t1"), turnReply("t1"))
	*now = now.Add(time.Second)
	s := spawnTestState(e, runner)
	snap, err := s.spawnSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if child := findSession(snap, m.Session); child == nil || child.Spawn == nil || child.Spawn.State != "idle" {
		t.Fatal(snap)
	}
	seen := 0
	for _, ev := range spawnAllEvents(d) {
		if ev.Via == "serve" {
			seen++
			if ev.State != "running" || ev.Reason != "" {
				t.Fatal("fold leaked to process evidence", ev)
			}
		}
	}
	if seen != 1 {
		t.Fatal(seen)
	}
	// A later turn leaves the same process verdict: no extra state row.
	appendTurnEvents(t, d, turnEvent("start", "t2"))
	if _, err = s.spawnSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ev := range spawnAllEvents(d) {
		if ev.Via == "serve" {
			count++
		}
	}
	if count != seen {
		t.Fatal("each turn appended process state", count)
	}
}

// TestSpawnSocketWithDollar: what a spawn records is compared with the snapshot's
// socket, and the caller's comes from $TMUX as it is.
func TestSpawnSocketWithDollar(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	e.ProcRoot = "/proc"
	socketDir := path.Join(home, "$s")
	if err := os.Mkdir(socketDir, 0o700); err != nil {
		t.Fatal(err)
	}
	runner.env, runner.socket = e, path.Join(socketDir, "t.sock")
	t.Cleanup(func() { runner.run(context.Background(), "kill-server") })
	t.Setenv(spawnTestHelperEnv, "1")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home, "-x", "80", "-y", "24")
	_, meta := spawnTestLaunch(t, e, runner, home, "sleep 60")
	if meta.Socket != runner.socket {
		t.Errorf("meta's socket %q, want %q", meta.Socket, runner.socket)
	}
	if got := mustSnapshot(t, runner).Socket; got != meta.Socket {
		t.Errorf("snapshot's socket %q, meta's %q", got, meta.Socket)
	}
}
