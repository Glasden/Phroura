package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const testSpawnID = "sp_0123456789abcdef"

func spawnFixture(t *testing.T) (Env, *os.Root, proto.SpawnMeta, *time.Time) {
	t.Helper()
	home := t.TempDir()
	now := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	e := Env{Getenv: mapEnv(map[string]string{"HOME": home, "TMUX": "/tmp/private,10,3"}), ProcRoot: t.TempDir(), Now: func() time.Time { return now }, Getppid: func() int { return 42 }}
	base, err := spawnBase(e, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = base.Mkdir(testSpawnID, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := openCleanupRoot(base, testSpawnID)
	base.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	meta := proto.SpawnMeta{ID: testSpawnID, Kind: proto.AgentCodex, Preset: "exec", Mode: "exec", Name: "auth", Parent: "$3", ParentSocket: "/tmp/private", Session: "ph-auth-1", Socket: "/tmp/private", TmuxID: "$4", Created: now.Format(time.RFC3339)}
	if err := spawnWriteJSON(dir, proto.SpawnMetaFile, meta); err != nil {
		t.Fatal(err)
	}
	return e, dir, meta, &now
}
func spawnFakeStat(t *testing.T, e Env, pid, parent int, state, start string) {
	t.Helper()
	spawnFakeNamedStat(t, e, pid, "shell (odd)", parent, state, start)
}
func spawnFakeNamedStat(t *testing.T, e Env, pid int, comm string, parent int, state, start string) {
	t.Helper()
	fields := []string{state, strconv.Itoa(parent)}
	for len(fields) < 19 {
		fields = append(fields, "0")
	}
	fields = append(fields, start)
	dir := path.Join(e.ProcRoot, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(dir, "stat"), []byte(fmt.Sprintf("%d (%s) %s\n", pid, comm, strings.Join(fields, " "))), 0600); err != nil {
		t.Fatal(err)
	}
}
func spawnFakeChildren(t *testing.T, e Env, children string) {
	t.Helper()
	dir := path.Join(e.ProcRoot, "42/task/42")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(dir, "children"), []byte(children), 0600); err != nil {
		t.Fatal(err)
	}
}
func spawnStarted(t *testing.T, e Env, dir *os.Root) {
	t.Helper()
	ns := path.Join(e.ProcRoot, "self/ns")
	if err := os.MkdirAll(ns, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("pid:[17]", path.Join(ns, "pid")); err != nil {
		t.Fatal(err)
	}
	spawnFakeStat(t, e, 42, 1, "S", "100")
	spawnFakeChildren(t, e, "")
	if err := spawnAppend(dir, proto.SpawnEvent{At: e.now().Format(time.RFC3339), Via: "spawn", Event: "started", Shell: 42, ShellStart: "100", PidNS: "pid:[17]"}); err != nil {
		t.Fatal(err)
	}
}
func TestSpawnStateTable(t *testing.T) {
	cases := []struct {
		name          string
		started       bool
		code          *int
		setup         func(Env, *os.Root, *proto.SpawnMeta, *time.Time)
		probe         bool
		state, reason string
		exit          int
	}{
		{name: "not started", state: "starting", exit: 5},
		{name: "launch timeout", setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) { *n = n.Add(31 * time.Second) }, state: "failed", reason: "launch_failed", exit: 1},
		{name: "running", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			spawnFakeStat(t, e, 43, 42, "S", "101")
			spawnFakeChildren(t, e, "43")
		}, state: "running", exit: 5},
		{name: "suspended", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			spawnFakeStat(t, e, 43, 42, "T", "101")
			spawnFakeChildren(t, e, "43")
		}, state: "running", reason: "suspended", exit: 5},
		{name: "zero reply", started: true, code: intPointer(0), setup: writeSpawnReply("answer"), state: "exited", exit: 0},
		{name: "nonzero", started: true, code: intPointer(7), setup: writeSpawnReply("partial"), state: "exited", reason: "child_error", exit: 1},
		{name: "no reply", started: true, code: intPointer(0), state: "exited", exit: 1},
		{name: "sigint tail", started: true, code: intPointer(130), state: "interrupted", reason: "interrupted", exit: 4},
		{name: "sigterm dead shell", started: true, code: intPointer(143), setup: removeSpawnShell(t), state: "closed", reason: "session_closed", exit: 4},
		{name: "sighup live shell", started: true, code: intPointer(129), state: "exited", reason: "child_error", exit: 1},
		{name: "dead shell partial reply", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			removeSpawnShell(t)(e, d, m, n)
			writeSpawnReply("partial")(e, d, m, n)
		}, state: "closed", reason: "session_closed", exit: 4},
		{name: "zombie shell", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) { spawnFakeStat(t, e, 42, 1, "Z", "100") }, state: "closed", reason: "session_closed", exit: 4},
		{name: "pid reused", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) { spawnFakeStat(t, e, 42, 1, "S", "999") }, state: "closed", reason: "session_closed", exit: 4},
		{name: "empty twice", started: true, probe: true, state: "interrupted", reason: "interrupted", exit: 4},
		{name: "zombie child ignored", started: true, probe: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			spawnFakeStat(t, e, 43, 42, "Z", "101")
			spawnFakeChildren(t, e, "43")
		}, state: "interrupted", reason: "interrupted", exit: 4},
		{name: "fg unknown exit", started: true, probe: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			spawnAppend(d, proto.SpawnEvent{Via: "spawn", Event: "exited", Suspended: true})
			writeSpawnReply("done")(e, d, m, n)
		}, state: "exited", exit: 0},
		{name: "fg no reply", started: true, probe: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			spawnAppend(d, proto.SpawnEvent{Via: "spawn", Event: "exited", Suspended: true})
		}, state: "exited", exit: 1},
		{name: "children unreadable", started: true, probe: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			os.RemoveAll(path.Join(e.ProcRoot, "42/task"))
		}, state: "running", exit: 5},
		{name: "covered stat ENOENT", started: true, probe: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) { os.Remove(path.Join(e.ProcRoot, "42/stat")) }, state: "running", exit: 5},
		{name: "stat invalid not death", started: true, probe: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			os.WriteFile(path.Join(e.ProcRoot, "42/stat"), []byte("bad"), 0600)
		}, state: "running", exit: 5},
		{name: "different namespace", started: true, probe: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			os.Remove(path.Join(e.ProcRoot, "self/ns/pid"))
			os.Symlink("pid:[18]", path.Join(e.ProcRoot, "self/ns/pid"))
		}, state: "running", exit: 5},
		{name: "namespace missing", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			os.Remove(path.Join(e.ProcRoot, "self/ns/pid"))
		}, state: "running", exit: 5},
		{name: "sandbox serve closed", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			os.Remove(path.Join(e.ProcRoot, "self/ns/pid"))
			spawnAppend(d, proto.SpawnEvent{Via: "serve", Event: "state", State: "closed", Reason: "session_closed"})
		}, state: "closed", reason: "session_closed", exit: 4},
		{name: "trusted ignores serve", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			spawnAppend(d, proto.SpawnEvent{Via: "serve", Event: "state", State: "closed", Reason: "session_closed"})
		}, state: "running", exit: 5},
		{name: "claude interrupted", started: true, code: intPointer(0), setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			m.Kind = proto.AgentClaude
			writeSpawnReply(`{"type":"result","is_error":true,"terminal_reason":"aborted_tools"}`)(e, d, m, n)
		}, state: "interrupted", reason: "interrupted", exit: 4},
		{name: "claude error", started: true, code: intPointer(0), setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			m.Kind = proto.AgentClaude
			writeSpawnReply(`{"type":"result","is_error":true,"terminal_reason":"api_error"}`)(e, d, m, n)
		}, state: "exited", reason: "child_error", exit: 1},
		{name: "claude json success", started: true, code: intPointer(0), setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			m.Kind = proto.AgentClaude
			writeSpawnReply(`{"type":"result","is_error":false,"result":"done","session_id":"session"}`)(e, d, m, n)
		}, state: "exited", exit: 0},
		{name: "tui folding placeholder", started: true, setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
			m.Mode = proto.SpawnModeTUI
			spawnFakeStat(t, e, 43, 42, "S", "101")
			spawnFakeChildren(t, e, "43")
		}, state: "starting", exit: 5},
		{name: "tui process exit", started: true, code: intPointer(0), setup: func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) { m.Mode = proto.SpawnModeTUI }, state: "exited", reason: "child_exited", exit: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, d, m, now := spawnFixture(t)
			if tc.started {
				spawnStarted(t, e, d)
			}
			if tc.setup != nil {
				tc.setup(e, d, &m, now)
			}
			if tc.code != nil {
				spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: *tc.code, At: now.Format(time.RFC3339)})
			}
			prior := spawnProbe{}
			if tc.probe {
				prior = spawnProbe{EmptyAt: now.Add(-time.Second), ShellStart: "100"}
			}
			r := spawnEvaluate(e, d, m, prior)
			if r.State != tc.state || r.Reason != tc.reason {
				t.Fatalf("outcome=%+v", r)
			}
			if code := spawnJoinCode(&r); code != tc.exit {
				t.Fatalf("code %d, result %+v", code, r)
			}
		})
	}
}

func writeSpawnReply(text string) func(Env, *os.Root, *proto.SpawnMeta, *time.Time) {
	return func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
		_ = spawnAtomic(d, proto.SpawnResultFile, []byte(text))
	}
}
func removeSpawnShell(t *testing.T) func(Env, *os.Root, *proto.SpawnMeta, *time.Time) {
	return func(e Env, d *os.Root, m *proto.SpawnMeta, n *time.Time) {
		t.Helper()
		if err := os.RemoveAll(path.Join(e.ProcRoot, "42")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSpawnTwoReadsAndNormalExit(t *testing.T) {
	e, d, m, now := spawnFixture(t)
	spawnStarted(t, e, d)
	first := spawnEvaluate(e, d, m, spawnProbe{})
	*now = now.Add(999 * time.Millisecond)
	second := spawnEvaluate(e, d, m, first.Probe)
	if second.State != "running" {
		t.Fatal(second)
	}
	*now = now.Add(time.Millisecond)
	spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: now.Format(time.RFC3339)})
	spawnAtomic(d, proto.SpawnResultFile, []byte("complete"))
	r := spawnEvaluate(e, d, m, second.Probe)
	if r.State != "exited" || r.Reply != "complete" {
		t.Fatal(r)
	}
}
func TestJoinStdoutAndOfflineCommands(t *testing.T) {
	e, d, _, _ := spawnFixture(t)
	spawnAtomic(d, proto.SpawnResultFile, []byte("reply\n"))
	spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
	code, out, stderr := runCLI(t, e, "join", testSpawnID)
	if code != 0 || out != "reply\n" || strings.Contains(out, "phroura") {
		t.Fatalf("%d %q %q", code, out, stderr)
	}
	code, out, _ = runCLI(t, e, "join", testSpawnID, "--turn", "2")
	if code != 2 || out != "" {
		t.Fatalf("exec turn 2: %d %q", code, out)
	}
	code, out, _ = runCLI(t, e, "children", "--json")
	var children proto.SpawnChildrenResult
	if json.Unmarshal([]byte(out), &children) != nil || code != 0 || len(children.Children) != 1 || children.Children[0].State != "exited" {
		t.Fatalf("children: %d %s", code, out)
	}
	code, out, _ = runCLI(t, e, "join", "--name", "auth", "--json")
	var joined proto.SpawnJoinResult
	if code != 0 || json.Unmarshal([]byte(out), &joined) != nil || joined.Reply != "reply\n" {
		t.Fatalf("name: %d %s", code, out)
	}
	for _, id := range []string{"../other", "sp_bad", "sp_0123456789abcdef/../outside"} {
		code, out, _ = runCLI(t, e, "join", id)
		if code != 2 || out != "" {
			t.Fatalf("bad id %q: %d %q", id, code, out)
		}
	}
	code, out, _ = runCLI(t, e, "join", "sp_1111111111111111")
	if code != 6 || out != "" {
		t.Fatal(code, out)
	}
}

// The caller's $TMUX is "/tmp/private,10,3" in the fixture. $N and pids both
// start over, so each part has to agree; a sandbox that cannot show the server
// must not hide the caller's own children.
func TestChildrenRecogniseTheirParent(t *testing.T) {
	const server, same, later = 10, "500", "900"
	for _, tc := range []struct {
		name string
		tmux string
		meta func(*proto.SpawnMeta)
		proc func(*testing.T, Env)
		mine bool
	}{
		{name: "same server", mine: true,
			meta: func(m *proto.SpawnMeta) { m.ServerPid, m.ServerStart = server, same },
			proc: func(t *testing.T, e Env) { spawnFakeNamedStat(t, e, server, "tmux: server", 1, "S", same) }},
		{name: "directory from before the field", mine: true},
		{name: "earlier server",
			meta: func(m *proto.SpawnMeta) { m.ServerPid, m.ServerStart = server+1, same },
			proc: func(t *testing.T, e Env) { spawnFakeNamedStat(t, e, server, "tmux: server", 1, "S", same) }},
		{name: "earlier server with the same pid",
			meta: func(m *proto.SpawnMeta) { m.ServerPid, m.ServerStart = server, same },
			proc: func(t *testing.T, e Env) { spawnFakeNamedStat(t, e, server, "tmux: server", 1, "S", later) }},
		{name: "sandbox shows no such pid", mine: true,
			meta: func(m *proto.SpawnMeta) { m.ServerPid, m.ServerStart = server, same }},
		{name: "sandbox shows another process at the pid", mine: true,
			meta: func(m *proto.SpawnMeta) { m.ServerPid, m.ServerStart = server, same },
			proc: func(t *testing.T, e Env) { spawnFakeNamedStat(t, e, server, "bwrap", 1, "S", later) }},
		{name: "serve could not read the start", mine: true,
			meta: func(m *proto.SpawnMeta) { m.ServerPid = server },
			proc: func(t *testing.T, e Env) { spawnFakeNamedStat(t, e, server, "tmux: server", 1, "S", later) }},
		{name: "$TMUX without a server", tmux: "/tmp/private,,3"},
		{name: "other session", meta: func(m *proto.SpawnMeta) { m.Parent, m.ServerPid = "$9", server }},
		{name: "other socket", meta: func(m *proto.SpawnMeta) { m.ParentSocket, m.ServerPid = "/tmp/other", server }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, d, meta, _ := spawnFixture(t)
			if tc.meta != nil {
				tc.meta(&meta)
			}
			if tc.proc != nil {
				tc.proc(t, e)
			}
			if tc.tmux != "" {
				home := e.getenv("HOME")
				e.Getenv = mapEnv(map[string]string{"HOME": home, "TMUX": tc.tmux})
			}
			if err := spawnWriteJSON(d, proto.SpawnMetaFile, meta); err != nil {
				t.Fatal(err)
			}
			spawnAtomic(d, proto.SpawnResultFile, []byte("reply\n"))
			spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
			wantChildren, wantJoin := 0, 6
			if tc.mine {
				wantChildren, wantJoin = 1, 0
			}
			if got := spawnListedChildren(t, e); got != wantChildren {
				t.Fatalf("children lists %d, want %d", got, wantChildren)
			}
			if code, _, _ := runCLI(t, e, "join", "--name", "auth"); code != wantJoin {
				t.Fatalf("join --name exits %d, want %d", code, wantJoin)
			}
			if got := spawnListedChildren(t, e, "--all"); got != 1 {
				t.Fatalf("children --all lists %d", got)
			}
			if code, _, _ := runCLI(t, e, "join", testSpawnID); code != 0 {
				t.Fatalf("join by id exits %d", code)
			}
		})
	}
}
func spawnListedChildren(t *testing.T, e Env, args ...string) int {
	t.Helper()
	code, out, stderr := runCLI(t, e, append([]string{"children", "--json"}, args...)...)
	var r proto.SpawnChildrenResult
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("children: %d %q %q", code, out, stderr)
	}
	return len(r.Children)
}
func TestJoinRunningPrefix(t *testing.T) {
	e, _, _, _ := spawnFixture(t)
	code, out, stderr := runCLI(t, e, "join", testSpawnID, "--timeout", "0")
	if code != 5 || out != "" || !strings.HasPrefix(stderr, "running "+testSpawnID+" (running)") {
		t.Fatalf("%d %q %q", code, out, stderr)
	}
}
func TestSpawnSignalsSilentAndSuspended(t *testing.T) {
	e, d, _, _ := spawnFixture(t)
	spawnStarted(t, e, d)
	spawnFakeStat(t, e, 43, 42, "T", "101")
	spawnFakeChildren(t, e, "43")
	code, out, stderr := runCLI(t, e, "__spawn", testSpawnID, "exited", "0")
	if code != 0 || out != "" || stderr != "" {
		t.Fatal(code, out, stderr)
	}
	if _, err := d.Stat(proto.SpawnExitFile); !os.IsNotExist(err) {
		t.Fatal("suspended exit wrote exit.json")
	}
	events := spawnEvents(d)
	if !events[len(events)-1].Suspended {
		t.Fatal(events)
	}
	spawnFakeChildren(t, e, "")
	code, out, stderr = runCLI(t, e, "__spawn", testSpawnID, "exited", "7")
	var exit proto.SpawnExit
	if code != 0 || out != "" || stderr != "" || !spawnJSON(d, proto.SpawnExitFile, &exit) || exit.Code != 7 {
		t.Fatal(code, out, stderr, exit)
	}
}

func TestSpawnExitedRemovesSystem(t *testing.T) {
	for _, present := range []bool{true, false} {
		t.Run(strconv.FormatBool(present), func(t *testing.T) {
			e, dir, _, _ := spawnFixture(t)
			spawnStarted(t, e, dir)
			if err := spawnAtomic(dir, proto.SpawnPromptFile, []byte("task")); err != nil {
				t.Fatal(err)
			}
			if present {
				if err := spawnAtomic(dir, proto.SpawnSystemFile, []byte("system")); err != nil {
					t.Fatal(err)
				}
			}
			code, out, stderr := runCLI(t, e, "__spawn", testSpawnID, "exited", "0")
			if code != 0 || out != "" || stderr != "" {
				t.Fatal(code, out, stderr)
			}
			for _, file := range []string{proto.SpawnPromptFile, proto.SpawnSystemFile} {
				if _, err := dir.Stat(file); !os.IsNotExist(err) {
					t.Fatal(file, err)
				}
			}
			var exit proto.SpawnExit
			if !spawnJSON(dir, proto.SpawnExitFile, &exit) || exit.Code != 0 {
				t.Fatal("missing exit")
			}
			events := spawnEvents(dir)
			if len(events) != 2 || events[1].Event != proto.SpawnEventExited {
				t.Fatal("missing exited event")
			}
		})
	}
}
func TestSpawnBoundedReadsAndSymlinks(t *testing.T) {
	e, d, m, _ := spawnFixture(t)
	b := bytes.Repeat([]byte{'x'}, proto.MaxSpawnReplyBytes+100)
	spawnAtomic(d, proto.SpawnResultFile, b)
	spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
	r := spawnEvaluate(e, d, m, spawnProbe{})
	if !r.ReplyTruncated || len(r.Reply) != proto.MaxSpawnReplyBytes {
		t.Fatal(len(r.Reply), r.ReplyTruncated)
	}
	location, _ := spawnPath(e, testSpawnID)
	sentinel := path.Join(t.TempDir(), "outside")
	os.WriteFile(sentinel, []byte("untouched"), 0600)
	d.Remove(proto.SpawnEventsFile)
	os.Symlink(sentinel, path.Join(location, proto.SpawnEventsFile))
	if spawnAppend(d, proto.SpawnEvent{Via: "spawn", Event: "started"}) == nil {
		t.Fatal("followed events symlink")
	}
	data, _ := os.ReadFile(sentinel)
	if string(data) != "untouched" {
		t.Fatal("outside modified")
	}
	d.Remove(proto.SpawnResultFile)
	os.Symlink(sentinel, path.Join(location, proto.SpawnResultFile))
	r = spawnEvaluate(e, d, m, spawnProbe{})
	if r.Reply != "" {
		t.Fatal("followed result symlink")
	}
}
func TestSpawnRequestAndBusyRetry(t *testing.T) {
	calls := 0
	waits := 0
	terminal := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		switch req.Method {
		case proto.MethodAgentSpawn:
			calls++
			var p proto.AgentSpawnParams
			if err := req.Decode(&p); err != nil || len(p.Children) != 1 || p.Children[0].Prompt != "task\n" {
				t.Errorf("spawn params %+v %v", p, err)
			}
			if calls == 1 {
				return nil, proto.Errorf(proto.CodeBusy, "pending card").With("requestId", "rq_first")
			}
			return proto.AgentSpawnResult{Children: []proto.SpawnedChild{{ID: testSpawnID, Name: "auth", Session: "ph-auth-1", Mode: "exec"}}}, nil
		case proto.MethodRequestWait:
			waits++
			return map[string]bool{"done": true}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected")
	}})
	e := terminal.env()
	e.Getwd = func() (string, error) { return "/tmp/project", nil }
	e.Stdin = strings.NewReader("task\n")
	code, out, stderr := runCLI(t, e, "spawn", "codex", "--preset", "exec", "-")
	if code != 0 || out != testSpawnID+" auth ph-auth-1 exec\n" || stderr != "" || calls != 2 || waits != 1 {
		t.Fatalf("%d %q %q %d %d", code, out, stderr, calls, waits)
	}
}
func TestSpawnPromptErrorsDoNotEcho(t *testing.T) {
	e := Env{Getwd: func() (string, error) { return "/tmp", nil }}
	for _, args := range [][]string{{"spawn", "codex"}, {"spawn", "codex", "--prompt", "private-secret", "-"}, {"spawn", "codex", "--prompt", "private-secret", "--bad"}, {"spawn", "--batch", "-", "--join"}} {
		code, out, stderr := runCLI(t, e, args...)
		if code != 2 || out != "" || strings.Contains(stderr, "private-secret") {
			t.Fatalf("%d %q %q", code, out, stderr)
		}
	}
}

func TestSpawnRawResultKeepsOriginalBytes(t *testing.T) {
	e, d, m, _ := spawnFixture(t)
	raw := []byte{'a', 0xff, 'b'}
	if err := spawnAtomic(d, proto.SpawnResultFile, raw); err != nil {
		t.Fatal(err)
	}
	r := spawnEvaluate(e, d, m, spawnProbe{})
	if !bytes.Equal([]byte(r.Reply), raw) {
		t.Fatalf("raw reply %q", r.Reply)
	}
}
func TestSpawnConfirmedEmptyStateStaysStable(t *testing.T) {
	e, d, m, now := spawnFixture(t)
	spawnStarted(t, e, d)
	first := spawnEvaluate(e, d, m, spawnProbe{})
	*now = now.Add(time.Second)
	second := spawnEvaluate(e, d, m, first.Probe)
	*now = now.Add(time.Second)
	third := spawnEvaluate(e, d, m, second.Probe)
	if second.State != "interrupted" || third.State != "interrupted" {
		t.Fatal(second, third)
	}
}

func TestSpawnRechecksAfterSecondChildrenRead(t *testing.T) {
	for _, scenario := range []string{"normal exit", "shell dies"} {
		t.Run(scenario, func(t *testing.T) {
			e, d, m, now := spawnFixture(t)
			spawnStarted(t, e, d)
			first := spawnEvaluate(e, d, m, spawnProbe{})
			at := now.Add(time.Second)
			changed := false
			e.Now = func() time.Time {
				if !changed {
					changed = true
					if scenario == "normal exit" {
						spawnAtomic(d, proto.SpawnResultFile, []byte("finished between reads"))
						spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
					} else {
						os.RemoveAll(path.Join(e.ProcRoot, "42"))
					}
				}
				return at
			}
			r := spawnEvaluate(e, d, m, first.Probe)
			if scenario == "normal exit" {
				if r.State != "exited" || r.Reply != "finished between reads" || spawnJoinCode(&r) != 0 {
					t.Fatal(r)
				}
			} else if r.State != "closed" {
				t.Fatal(r)
			}
		})
	}
}

// A reply longer than the limit still comes out of its envelope, cut on a
// character; a verdict survives the length, as does the session ID.
func TestSpawnLongClaudeResult(t *testing.T) {
	long := strings.Repeat("\u00e9", proto.MaxSpawnReplyBytes)
	envelope := func(fields map[string]any) []byte {
		fields["type"], fields["session_id"] = "result", "01234567-abcd"
		b, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	eval := func(t *testing.T, result []byte) spawnOutcome {
		t.Helper()
		e, d, m, _ := spawnFixture(t)
		m.Kind = proto.AgentClaude
		if err := spawnAtomic(d, proto.SpawnResultFile, result); err != nil {
			t.Fatal(err)
		}
		spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
		return spawnEvaluate(e, d, m, spawnProbe{})
	}
	r := eval(t, envelope(map[string]any{"is_error": false, "result": long}))
	if r.Reason != "" || !r.ReplyTruncated || len(r.Reply) > proto.MaxSpawnReplyBytes || !utf8.ValidString(r.Reply) || !strings.HasPrefix(r.Reply, "\u00e9") || r.AgentSessionID != "01234567-abcd" {
		t.Fatalf("reason %q truncated %v length %d session %q", r.Reason, r.ReplyTruncated, len(r.Reply), r.AgentSessionID)
	}
	r = eval(t, envelope(map[string]any{"is_error": true, "terminal_reason": "aborted_tools", "result": long}))
	if r.State != proto.SpawnStateInterrupted || r.Reply != "" {
		t.Fatalf("interrupted read as %q %q, reply length %d", r.State, r.Reason, len(r.Reply))
	}
	r = eval(t, envelope(map[string]any{"is_error": true, "terminal_reason": "api_error", "result": long}))
	if r.State != proto.SpawnStateExited || r.Reason != proto.SpawnReasonChildError || len(r.Error) > maxSpawnErrorBytes {
		t.Fatalf("failed read as %q %q, error length %d", r.State, r.Reason, len(r.Error))
	}
	// Too long to read at all: a verdict may be in there, so it is no success.
	r = eval(t, bytes.Repeat([]byte{'x'}, proto.MaxSpawnResultBytes+1))
	if r.Reason != proto.SpawnReasonChildError || r.Reply != "" {
		t.Fatalf("oversized read as %q, reply length %d", r.Reason, len(r.Reply))
	}
}

// Without --json, stderr says why: the exit code alone does not tell a failure
// from a reply that never came, or an interruption from a closed session.
func TestJoinSaysWhyOnStderr(t *testing.T) {
	for _, tc := range []struct {
		exit   int
		result string
		code   int
		want   string
	}{
		{exit: 3, code: 1, want: "child_error: "},
		{exit: 0, code: 1, want: "no_reply: "},
		{exit: 130, code: 4, want: "interrupted: "},
		{exit: 0, result: "fine", code: 0},
	} {
		e, d, _, _ := spawnFixture(t)
		if tc.result != "" {
			spawnAtomic(d, proto.SpawnResultFile, []byte(tc.result))
		}
		spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: tc.exit})
		code, out, stderr := runCLI(t, e, "join", testSpawnID)
		if code != tc.code || out != tc.result {
			t.Errorf("exit %d: code %d, stdout %q", tc.exit, code, out)
		}
		if tc.want != "" && !strings.Contains(stderr, tc.want) {
			t.Errorf("exit %d: stderr %q", tc.exit, stderr)
		}
		if tc.want == "" && strings.Contains(stderr, "the child") {
			t.Errorf("exit %d: stderr %q", tc.exit, stderr)
		}
	}
}

// A cut-off envelope may have been a failure, so it is one. Anything else that is
// not the envelope is what a custom preset wrote, and stays its reply.
func TestSpawnCutClaudeResult(t *testing.T) {
	for result, reply := range map[string]string{
		`{"type":"result","is_error":true,"result":"boo`:   "",
		`{"type":"result","is_error":false,"result":"hal`:  "",
		`  {"type":"result","subtype":"succ`:               "",
		`{"type": "result","is_error":true,"result":"cut`:  "",
		"{\n  \"type\": \"result\",\n  \"result\": \"cut":  "",
		`{"subtype":"success","type":"result","result":"c`: "",
		`{"type":"res`:         "",
		`{"type":"other","a":`: `{"type":"other","a":`,
		`a plain reply`:        "a plain reply",
		`{"type":"other"}`:     `{"type":"other"}`,
		`{"a":1`:               `{"a":1`,
	} {
		e, d, m, _ := spawnFixture(t)
		m.Kind = proto.AgentClaude
		if err := spawnAtomic(d, proto.SpawnResultFile, []byte(result)); err != nil {
			t.Fatal(err)
		}
		spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
		r := spawnEvaluate(e, d, m, spawnProbe{})
		if r.Reply != reply {
			t.Errorf("%s: reply %q, want %q", result, r.Reply, reply)
		}
		if failed := r.Reason == proto.SpawnReasonChildError; failed != (reply == "") {
			t.Errorf("%s: reason %q", result, r.Reason)
		}
	}
}
