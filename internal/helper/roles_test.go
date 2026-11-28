//go:build linux

package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestRoleStoreOrderFirstSeenAndLimit(t *testing.T) {
	s, launch := launchTestState(t)
	name := path.Join(path.Dir(launch), rolesFile)
	env := s.cli.env
	first := roleKey{proto.AgentClaude, "first"}
	s.roles.remember(env, []roleKey{first, first, {proto.AgentClaude, "invalid;id"}})
	before, err := os.Stat(name)
	if err != nil || before.Mode().Perm() != 0600 {
		t.Fatalf("roles file permissions: %v %v", before, err)
	}
	env.Now = func() time.Time { return time.Date(2026, 11, 18, 12, 0, 0, 345, time.FixedZone("offset", 3600)) }
	s.roles.remember(env, []roleKey{first})
	after, err := os.Stat(name)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("reobserving a role rewrote roles.json")
	}
	checkRecords := func() []roleConversation {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil || strings.Count(string(b), "\n") != 1 || !strings.HasSuffix(string(b), "\n") ||
			!strings.HasPrefix(string(b), `{"version":1,"conversations":[`) {
			t.Fatalf("invalid roles file: %v", err)
		}
		return readRoleRegistry(strings.NewReader(string(b))).conversations
	}
	second := roleKey{proto.AgentClaude, "second"}
	s.roles.remember(env, []roleKey{first, second})
	got := checkRecords()
	if len(got) != 2 || got[0] != (roleConversation{first.agent, first.id, proto.RoleCoordinator, "2026-11-17T09:00:00Z"}) ||
		got[1] != (roleConversation{second.agent, second.id, proto.RoleCoordinator, "2026-11-18T11:00:00Z"}) {
		t.Fatalf("roles first seen or order = %v", got)
	}
	var keys []roleKey
	for i := range maxRoleConversations - 1 {
		keys = append(keys, roleKey{proto.AgentClaude, fmt.Sprintf("new-%03d", i)})
	}
	s.roles.remember(env, keys)
	got = checkRecords()
	if len(got) != maxRoleConversations || got[0].ID != second.id || got[len(got)-1].ID != keys[len(keys)-1].id ||
		s.roles.current(env)[first] != "" {
		t.Fatal("roles.json did not evict the earliest conversation")
	}
}

func TestRoleStoreReadValidationAndMtimeCache(t *testing.T) {
	s, launch := launchTestState(t)
	name := path.Join(path.Dir(launch), rolesFile)
	env := s.cli.env
	first := roleKey{proto.AgentClaude, "first"}
	other := roleKey{proto.AgentClaude, "other"}
	body := `{"version":1,"conversations":[42,null,{"agent":"future","id":"first","role":"coordinator"},{"agent":"claude","id":"a;b","role":"coordinator"},{"agent":"claude","id":"first","role":"future"},{"agent":"claude","id":"first","role":"coordinator","at":"2026-11-17T09:00:00Z"},{"agent":"claude","id":"first","role":"coordinator","at":"2026-11-18T09:00:00Z"}]}`
	writeLaunchFixture(t, name, body)
	if got := s.roles.current(env); len(got) != 1 || got[first] != proto.RoleCoordinator ||
		s.roles.cached.conversations[0].At != "2026-11-17T09:00:00Z" {
		t.Fatalf("invalid or duplicate role records were accepted: %v", got)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	newBody := strings.ReplaceAll(body, "first", "other")
	writeLaunchFixture(t, name, newBody)
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := s.roles.current(env); got[first] != proto.RoleCoordinator || got[other] != "" {
		t.Fatal("identical mtime, size and inode bypassed cache")
	}
	later := info.ModTime().Add(time.Minute)
	if err := os.Chtimes(name, later, later); err != nil {
		t.Fatal(err)
	}
	if got := s.roles.current(env); got[other] != proto.RoleCoordinator || got[first] != "" {
		t.Fatal("mtime change did not invalidate cache")
	}
	replacement := path.Join(path.Dir(name), "replacement")
	writeLaunchFixture(t, replacement, body)
	if err := os.Chtimes(replacement, later, later); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, name); err != nil {
		t.Fatal(err)
	}
	if got := s.roles.current(env); got[first] != proto.RoleCoordinator || got[other] != "" {
		t.Fatal("atomic replacement with the same mtime did not invalidate cache")
	}
	for _, bad := range []string{"{", `{"version":2,"conversations":[]}`, `{"version":1,"conversations":42}`, body + strings.Repeat(" ", maxRolesFile)} {
		writeLaunchFixture(t, name, bad)
		if got := s.roles.current(env); len(got) != 0 {
			t.Fatalf("bad roles file was used: %v", got)
		}
	}
}

func TestRoleStoreReadEvictsOldestByTimeWithoutWriting(t *testing.T) {
	s, launch := launchTestState(t)
	name := path.Join(path.Dir(launch), rolesFile)
	entry := func(id, at string) roleConversation {
		return roleConversation{proto.AgentClaude, id, proto.RoleCoordinator, at}
	}
	const sameTime = "2026-11-18T09:00:00Z"
	conversations := []roleConversation{entry("earliest-tie", sameTime)}
	for i := range maxRoleConversations {
		conversations = append(conversations, entry(fmt.Sprintf("kept-%03d", i), sameTime))
	}
	conversations = append(conversations, entry("earliest-time", "2026-11-17T09:00:00Z"))
	b, err := json.Marshal(struct {
		Version       int                `json:"version"`
		Conversations []roleConversation `json:"conversations"`
	}{1, conversations})
	if err != nil || len(b) > maxRolesFile {
		t.Fatalf("invalid fixture size %d: %v", len(b), err)
	}
	writeLaunchFixture(t, name, string(b))
	before, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	roles := s.roles.current(s.cli.env)
	if len(roles) != maxRoleConversations || roles[roleKey{proto.AgentClaude, "earliest-time"}] != "" ||
		roles[roleKey{proto.AgentClaude, "earliest-tie"}] != "" {
		t.Errorf("roles contains %d records, oldest time or first tie survived", len(roles))
	}
	for i, got := range s.roles.cached.conversations {
		if want := fmt.Sprintf("kept-%03d", i); got.ID != want {
			t.Errorf("retained order at %d = %s, want %s", i, got.ID, want)
			break
		}
	}
	resume := proto.LaunchStartParams{Agent: proto.AgentClaude, CWD: "~", Resume: "earliest-time", Role: proto.RoleCoordinator}
	_, err = s.launchStart(t.Context(), resume)
	requireCode(t, err, proto.CodeInvalidParams)
	after, err := os.Stat(name)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("reading the registry rewrote roles.json")
	}
	if data, err := os.ReadFile(name); err != nil || !bytes.Equal(data, b) {
		t.Fatal("reading the registry changed its contents", err)
	}
}

func TestRoleStoreUnsafeFilesAndRetry(t *testing.T) {
	for _, kind := range []string{"directory link", "file link", "directory owner", "file owner", "nonregular"} {
		t.Run(kind, func(t *testing.T) {
			s, launch := launchTestState(t)
			env := s.cli.env
			dir := path.Dir(launch)
			name := path.Join(dir, rolesFile)
			outside := path.Join(t.TempDir(), rolesFile)
			body := `{"version":1,"conversations":[{"agent":"claude","id":"first","role":"coordinator","at":"2026-11-17T09:00:00Z"}]}`
			writeLaunchFixture(t, outside, body)
			obstruction := name
			switch kind {
			case "directory link":
				obstruction = dir
				if err := os.Symlink(path.Dir(outside), dir); err != nil {
					t.Fatal(err)
				}
			case "file link":
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, name); err != nil {
					t.Fatal(err)
				}
			case "directory owner":
				writeLaunchFixture(t, name, body)
				env.Getuid = func() int { return os.Getuid() + 1 }
			case "file owner":
				if os.Getuid() != 0 {
					t.Skip("file ownership fixture requires root")
				}
				writeLaunchFixture(t, name, body)
				if err := os.Chown(name, 12345, -1); err != nil {
					t.Fatal(err)
				}
			case "nonregular":
				if err := os.MkdirAll(name, 0700); err != nil {
					t.Fatal(err)
				}
			}
			second := roleKey{proto.AgentClaude, "second"}
			if got := s.roles.current(env); len(got) != 0 {
				t.Fatal("unsafe roles file was read")
			}
			s.roles.remember(env, []roleKey{second})
			if got := s.roles.current(s.cli.env); got[second] != "" {
				t.Fatal("unsafe roles file was written")
			}
			if data, err := os.ReadFile(outside); err != nil || string(data) != body {
				t.Fatal("symlink target was changed")
			}
			if err := os.Remove(obstruction); err != nil {
				t.Fatal(err)
			}
			s.roles.remember(s.cli.env, []roleKey{second})
			if got := s.roles.current(s.cli.env); got[second] != proto.RoleCoordinator {
				t.Fatal("role wasn't saved when the next attempt was possible")
			}
		})
	}
}

func TestRoleStoreConcurrentWriters(t *testing.T) {
	s, _ := launchTestState(t)
	env := s.cli.env
	var otherStore roleStore
	var wg sync.WaitGroup
	for i, store := range []*roleStore{&s.roles, &otherStore} {
		wg.Go(func() {
			for j := range 12 {
				store.remember(env, []roleKey{{proto.AgentClaude, fmt.Sprintf("%d-%d", i, j)}})
			}
		})
	}
	wg.Wait()
	if got := s.roles.current(env); len(got) != 24 {
		t.Fatalf("concurrent writers left %d entries, want 24", len(got))
	}
}

func TestTmuxSnapshotCoordinatorRole(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	rows := path.Join(t.TempDir(), "snapshot")
	runner := searchFakeRunner(t, snapshotCommand(rows))
	env.LookPath = runner.env.LookPath
	runner.env = env
	runner.selfStates = &agentStateCache{}
	runner.roles = &roleStore{}
	const cwd = "/workspace/app"
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	row := func(paneID, pid string) string {
		return paneRecord("ph-app-1", "$1", cwd, "1793448000", "1", "@0", "sh", "1",
			paneID, pid, cwd, "sh", "1", runner.socket, "", "", "", "", "0", "0")
	}
	const cleared = "24fdfbca-7f40-4646-8cb1-0d04b96288be"
	const ordinary = "9dbc78eb-e2ce-4a38-b7cb-17829f208504"
	for _, tc := range []struct {
		name, option, id, cmdline, want string
		recorded                        int
	}{
		{"option only", proto.RoleCoordinator, selfStateSessionID, "", "", 0},
		{"nonexact flag", proto.RoleCoordinator, selfStateSessionID, "bash\x00" + spec.CoordinatorFlag + "=text\x00", "", 0},
		{"argv without option", "", selfStateSessionID, "bash\x00" + spec.CoordinatorFlag + "\x00", "", 0},
		{"wrapper has arg", proto.RoleCoordinator, selfStateSessionID, "bash\x00" + spec.CoordinatorFlag + "\x00", proto.RoleCoordinator, 1},
		{"clear", proto.RoleCoordinator, cleared, "bash\x00" + spec.CoordinatorFlag + "\x00", proto.RoleCoordinator, 2},
		{"recorded without option or argv", "", cleared, "", proto.RoleCoordinator, 2},
		{"manual ordinary relaunch", proto.RoleCoordinator, ordinary, "", "", 2},
		{"flag on agent before first id", proto.RoleCoordinator, "", "", proto.RoleCoordinator, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Only the second pane contains an eligible agent.
			options := snapshotRolePrefix(testSep) + paneRecord("$1")
			if tc.option != "" {
				options += tc.option + "\n"
			}
			writeTestFile(t, rows, row("%0", "300")+row("%1", "100")+options)
			if tc.id == "" {
				if err := os.Remove(path.Join(config, "sessions/200.json")); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, path.Join(env.ProcRoot, "200/cmdline"), "claude\x00"+spec.CoordinatorFlag+"\x00")
			} else {
				writeClaudeSelfState(t, config, "waiting", tc.id, cwd)
			}
			writeTestFile(t, path.Join(env.ProcRoot, "100/cmdline"), tc.cmdline)
			got, err := runner.snapshotWithScreens(t.Context(), true)
			if err != nil || len(got.Sessions) != 1 || got.Sessions[0].Role != tc.want {
				t.Fatalf("snapshot = %+v %v, want role %q", got, err, tc.want)
			}
			pane := got.Sessions[0].Windows[0].Panes[1]
			if pane.Agent == nil || pane.Agent.SessionID != tc.id || pane.Agent.PID != 200 || pane.Agent.Kind != proto.AgentClaude {
				t.Fatalf("Claude pane = %+v", pane)
			}
			roles := runner.roles.current(env)
			if len(roles) != tc.recorded || tc.id != "" && roles[roleKey{proto.AgentClaude, tc.id}] != tc.want {
				t.Fatalf("stored roles = %v", roles)
			}
		})
	}
}

func TestTmuxSnapshotCoordinatorRequiresSessionScopedOption(t *testing.T) {
	_, runner, home := privateTmux(t, "/bin/sh")
	const target = "=ph-scope-1:"
	first := mustTmux(t, runner, "new-session", "-d", "-s", "ph-scope-1", "-P", "-F", "#{pane_id}")
	mustTmux(t, runner, "rename-window", "-t", target, "role")
	pidText := mustTmux(t, runner, "split-window", "-d", "-t", target, "-P", "-F", "#{pane_pid}")
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	runner.env.ProcRoot = writeProcTree(t, fakeProc{pid: pid, ppid: 1, comm: "claude", cmdline: []string{"claude", spec.CoordinatorFlag, "synthetic prompt"}})
	config := path.Join(home, ".claude")
	proc := path.Join(runner.env.ProcRoot, pidText)
	writeTestFile(t, path.Join(proc, "environ"), "CLAUDE_CONFIG_DIR="+config+"\x00")
	body := sessionJSON(t, map[string]any{
		"pid": pid, "sessionId": selfStateSessionID, "cwd": home, "procStart": processStartTicks(runner.env, proc, pid),
		"kind": "interactive", "status": "idle",
	})
	writeTestFile(t, path.Join(config, "sessions", pidText+".json"), body)
	runner.roles = &roleStore{}
	queries := 0
	runner.env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			queries++
		}
		return exec.LookPath(name)
	}
	check := func(want string) {
		t.Helper()
		before := queries
		snap := mustSnapshot(t, runner)
		if queries-before != 1 {
			t.Fatalf("snapshot used %d tmux invocations, want one", queries-before)
		}
		if len(snap.Sessions) != 1 || len(snap.Sessions[0].Windows) != 1 {
			t.Fatalf("snapshot layout = %+v", snap.Sessions)
		}
		session := snap.Sessions[0]
		panes := session.Windows[0].Panes
		if len(panes) != 2 || panes[0].ID != first || panes[1].Agent == nil || panes[1].Agent.SessionID != selfStateSessionID {
			t.Fatalf("test expected Claude in the second pane: %+v", panes)
		}
		if session.Role != want {
			t.Errorf("snapshot role = %q, want %q", session.Role, want)
		}
		if got := runner.roles.current(runner.env)[roleKey{proto.AgentClaude, selfStateSessionID}]; got != want {
			t.Errorf("stored role = %q, want %q", got, want)
		}
	}
	mustTmux(t, runner, "set-option", "-p", "-t", first, roleOption, proto.RoleCoordinator)
	check("")
	mustTmux(t, runner, "set-option", "-pu", "-t", first, roleOption)
	mustTmux(t, runner, "set-option", "-w", "-t", target, roleOption, proto.RoleCoordinator)
	check("")
	mustTmux(t, runner, "set-option", "-wu", "-t", target, roleOption)
	mustTmux(t, runner, "set-option", "-t", target, roleOption, proto.RoleCoordinator+"\nextra")
	check("")
	mustTmux(t, runner, "set-option", "-t", target, roleOption, proto.RoleCoordinator)
	mustTmux(t, runner, "set-option", "-p", "-t", first, roleOption, "local")
	check(proto.RoleCoordinator)
}

func TestTmuxSubscribeFallsBackForUnsupportedRoleQuery(t *testing.T) {
	env, _ := claudeSelfStateEnv(t)
	dir := t.TempDir()
	rows, diagnostic, calls := path.Join(dir, "snapshot"), path.Join(dir, "diagnostic"), path.Join(dir, "calls")
	options, replacement := path.Join(dir, "options"), path.Join(dir, "replacement")
	runner := searchFakeRunner(t, `
case "$4" in
-V) echo 'tmux 3.0'; exit 0;;
list-panes) ;;
*) exit 2;;
esac
`+snapshotCommand(rows)+`
case "$*" in
*'run-shell -C'*)
  echo combined >> `+shellQuote(calls)+`
  if [ -f `+shellQuote(diagnostic)+` ]; then
    cat `+shellQuote(diagnostic)+` >&2
    if [ -f `+shellQuote(replacement)+` ]; then
      mv `+shellQuote(replacement)+` `+shellQuote(rows)+`
      rm `+shellQuote(diagnostic)+`
    fi
    exit 1
  fi
`+snapshotCommand(options)+`
  ;;
*) echo panes >> `+shellQuote(calls)+`;;
esac
`)
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return runner.env.LookPath(name)
		}
		return "", exec.ErrNotFound
	}
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	writeTestFile(t, path.Join(env.ProcRoot, "200/cmdline"), "claude\x00"+spec.CoordinatorFlag+"\x00")
	cwd := "/workspace/app"
	fields := []string{"ph-app-1", "$1", cwd, "1793448000", "2", "@3", "code", "1", "%0", "100", cwd, "sh", "1", runner.socket, "", "", "", ""}
	writeRows := func(serverPID, roleOptions string) {
		t.Helper()
		writeTestFile(t, rows, paneRecord(append(fields, serverPID, "0", "0")...))
		writeTestFile(t, options, roleOptions)
	}
	writeRows("700", "")
	writeTestFile(t, diagnostic, "command run-shell: unknown flag -C\n")

	p := newServePeer(t, env, "--tmux-socket", runner.socket)
	p.hello(t)
	want := parsePanes(paneRecord(fields...), testSep)
	agent := selfStateAgent(env, nil)
	agent.Steer = proto.SteerSetup
	want.Sessions[0].Windows[0].Panes[0].Agent = &agent
	subscribe := func(role, wantCalls string) {
		t.Helper()
		writeTestFile(t, calls, "")
		var got proto.TmuxSnapshot
		if err := p.call(proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{IntervalMs: proto.MaxTmuxIntervalMs}, &got); err != nil {
			t.Fatal(err)
		}
		want.Sessions[0].Role = role
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("snapshot = %s, want %s", sessionJSON(t, got), sessionJSON(t, want))
		}
		if b, err := os.ReadFile(calls); err != nil || string(b) != wantCalls {
			t.Fatalf("tmux calls = %q, want %q (%v)", b, wantCalls, err)
		}
	}
	subscribe("", "combined\npanes\n")
	subscribe("", "panes\n")

	// A known conversation still has its role on the older server.
	var registry roleStore
	registry.remember(env, []roleKey{{proto.AgentClaude, selfStateSessionID}})
	subscribe(proto.RoleCoordinator, "panes\n")
	if err := os.Remove(path.Join(env.getenv("HOME"), ".phroura", rolesFile)); err != nil {
		t.Fatal(err)
	}

	// A server replacement on the same socket can support the role lookup.
	if err := os.Remove(diagnostic); err != nil {
		t.Fatal(err)
	}
	writeRows("701", snapshotRolePrefix(testSep)+paneRecord("$1")+proto.RoleCoordinator+"\n")
	subscribe(proto.RoleCoordinator, "panes\ncombined\n")
	subscribe(proto.RoleCoordinator, "combined\n")

	// A restart between the rejection and fallback must not cache the
	// replacement server as unsupported.
	if err := os.Remove(path.Join(env.getenv("HOME"), ".phroura", rolesFile)); err != nil {
		t.Fatal(err)
	}
	writeRows("702", "")
	writeTestFile(t, diagnostic, "command run-shell: unknown flag -C\n")
	writeTestFile(t, replacement, paneRecord(append(fields, "703", "0", "0")...))
	subscribe("", "combined\npanes\n")
	subscribe("", "combined\n")
}

func TestSessionsListCoordinatorRole(t *testing.T) {
	s, home := sessionTestState(t)
	claudeRoot, codexRoot := path.Join(home, ".claude"), path.Join(home, ".codex")
	const coord = "1b45b91a-848c-4daf-9e65-b0d44a2357ed"
	const ordinary = "7fd53cf5-6dd2-4aad-a2d0-ee67a561d0b9"
	for _, id := range []string{coord, ordinary} {
		sessionFile(t, path.Join(claudeRoot, "projects", "proj", id+".jsonl"), claudeFixture(t, "/srv/project", sessionTestTime), sessionTestTime)
	}
	sessionFile(t, path.Join(codexRoot, "sessions", "rollout-"+coord+".jsonl"), codexFixture(t, coord, nil), sessionTestTime)
	env := s.cli.env
	s.roles.remember(env, []roleKey{{proto.AgentClaude, coord}})
	p := proto.SessionsListParams{Agents: []string{proto.AgentClaude, proto.AgentCodex}, Limit: 10}
	check := func(role string) {
		t.Helper()
		found := false
		got := s.sessionsList(t.Context(), p).Sessions
		if len(got) != 3 {
			t.Fatalf("listed %d sessions, want 3", len(got))
		}
		for _, entry := range got {
			want := ""
			if entry.Agent == proto.AgentClaude && entry.ID == coord {
				want, found = role, true
			}
			if entry.Role != want {
				t.Fatalf("%s %s role = %q, want %q", entry.Agent, entry.ID, entry.Role, want)
			}
		}
		if !found {
			t.Fatal("Claude coordinator conversation missing")
		}
	}
	check(proto.RoleCoordinator)
	if err := os.Remove(path.Join(home, ".phroura", rolesFile)); err != nil {
		t.Fatal(err)
	}
	check("")
}
