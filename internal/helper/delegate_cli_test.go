package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func delegateCLIFast(t *testing.T) {
	t.Helper()
	poll, batch := delegatePollInterval, delegateBatchWindow
	delegatePollInterval, delegateBatchWindow = 5*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { delegatePollInterval, delegateBatchWindow = poll, batch })
}
func delegateCLIEnv(t *testing.T) Env {
	t.Helper()
	e, root, meta, _ := spawnFixture(t)
	work := t.TempDir()
	e.Getwd = func() (string, error) { return work, nil }
	// Real delegations always record where they run; worktree rollbacks
	// treat an open one that does not as a possible user.
	meta.CWD = work
	if err := spawnWriteJSON(root, proto.SpawnMetaFile, meta); err != nil {
		t.Fatal(err)
	}
	return e
}
func delegateCLITerminalEnv(e Env, f *fakeTerminal) Env {
	old := e.Getenv
	e.Getenv = func(key string) string {
		if key == proto.SocketEnv {
			return f.sock
		}
		return old(key)
	}
	return e
}
func delegateCLIMeta(e Env, n int, name string) proto.SpawnMeta {
	caller := spawnCaller(e)
	return proto.SpawnMeta{ID: fmt.Sprintf("sp_%016x", n), Name: name, Round: 1, Kind: proto.AgentCodex, Preset: "impl", Mode: proto.SpawnModeExec, CWD: e.getwd(), Created: e.now().UTC().Format(time.RFC3339Nano), Parent: caller.id, ParentSocket: caller.socket, ServerPid: caller.server, Socket: caller.socket, TmuxID: fmt.Sprintf("$%d", n+5), Session: "ph-" + name, Resume: "agent-session", PresetFp: "1111111111111111", Model: "old-model", Effort: "low"}
}
func delegateCLIWriteMeta(t *testing.T, e Env, m proto.SpawnMeta, reply string) {
	t.Helper()
	base, err := spawnBase(e, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := base.Mkdir(m.ID, 0700); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	base.Close()
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := spawnWriteJSON(root, proto.SpawnMetaFile, m); err != nil {
		t.Fatal(err)
	}
	if reply != "" {
		if err := spawnAtomic(root, proto.SpawnResultFile, []byte(reply)); err != nil {
			t.Fatal(err)
		}
		if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: e.now().Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
}
func delegateCLIBrief(t *testing.T, e Env, name, text string) string {
	t.Helper()
	home, _ := e.homeDir()
	file := path.Join(home, name)
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}
func delegateCLIPresets() proto.AgentPresetsResult {
	return proto.AgentPresetsResult{Presets: []proto.AgentPreset{{Kind: proto.AgentCodex, Name: "impl", Mode: proto.SpawnModeExec, Level: "confirm"}}}
}
func delegateCLIResult(t *testing.T, out string) proto.DelegationResults {
	t.Helper()
	var r proto.DelegationResults
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("result JSON: %v %q", err, out)
	}
	return r
}

func TestDelegateCLIHeadersFlagsAndWait(t *testing.T) {
	delegateCLIFast(t)
	for _, waitMode := range []string{proto.WaitBackground, proto.WaitPoll} {
		t.Run(waitMode, func(t *testing.T) {
			e := delegateCLIEnv(t)
			var calls atomic.Int32
			terminal := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				if req.Method == proto.MethodAgentPresets {
					return delegateCLIPresets(), nil
				}
				if req.Method != proto.MethodAgentSpawn {
					t.Errorf("method=%s", req.Method)
				}
				var p proto.AgentSpawnParams
				if req.Decode(&p) != nil {
					t.Error("bad params")
				}
				calls.Add(1)
				if p.Wait != 600 || len(p.Children) != 1 {
					t.Errorf("params=%+v", p)
				}
				child := p.Children[0]
				if child.Name != "chosen" || child.Round != 1 || child.Preset != "impl" || child.Kind != proto.AgentCodex || child.CWD != e.getwd() || len(child.Writes) != 1 || child.Writes[0] != "src/**" || len(child.Checks) != 2 || child.Checks[0] != "true" || child.Checks[1] != "printf ok" || !strings.Contains(child.Prompt, "Delegation \"chosen\", round 1") || strings.Contains(child.Prompt, "preset:") {
					t.Errorf("child=%+v", child)
				}
				m := delegateCLIMeta(e, 101, child.Name)
				m.Model = ""
				m.Effort = ""
				m.Checks = child.Checks
				m.Writes = child.Writes
				reply := ""
				if waitMode == proto.WaitBackground {
					reply = "STATUS: done\nFinished.\n\nFull report."
				}
				delegateCLIWriteMeta(t, e, m, reply)
				return proto.AgentSpawnResult{Wait: waitMode, Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}}}, nil
			}})
			file := delegateCLIBrief(t, e, "brief.md", "preset: wrong\nname: wrong\nwrites: docs/\ncheck: false\ncwd: /wrong\n---\n# Body\nTask.")
			e = delegateCLITerminalEnv(e, terminal)
			code, out, stderr := runCLI(t, e, "delegate", file, "--preset", "impl", "--name", "chosen", "--cwd", e.getwd(), "--writes", "src/**", "--check", "true", "--check=printf ok", "--json")
			if code != 0 || calls.Load() != 1 || strings.Contains(stderr, "waiting for the user's approval") || !strings.Contains(stderr, "chosen started in ph-chosen; if this command is killed: phroura await chosen") {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			r := delegateCLIResult(t, out)
			if len(r.Results) != 1 || r.Results[0].Claim.Reply != "" {
				t.Fatal(r)
			}
			if waitMode == proto.WaitBackground {
				if r.Results[0].Verdict != proto.VerdictDone {
					t.Fatal(r)
				}
			} else if r.Results[0].Verdict != proto.VerdictWorking || strings.Join(r.Next, "\n") != "phroura await chosen" {
				t.Fatal(r)
			}
		})
	}
}

func TestDelegateCLIBatchPartialFailure(t *testing.T) {
	delegateCLIFast(t)
	for _, allFail := range []bool{false, true} {
		t.Run(fmt.Sprint(allFail), func(t *testing.T) {
			e := delegateCLIEnv(t)
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				if req.Method == proto.MethodAgentPresets {
					return delegateCLIPresets(), nil
				}
				var p proto.AgentSpawnParams
				_ = req.Decode(&p)
				if len(p.Children) != 2 || p.Children[0].Name != "first" || p.Children[1].Name != "second" {
					t.Errorf("batch=%+v", p)
				}
				children := []proto.SpawnedChild{{Name: "first", Error: &proto.SpawnChildError{Reason: "failed"}}, {Name: "second", Error: &proto.SpawnChildError{Reason: "failed"}}}
				if !allFail {
					m := delegateCLIMeta(e, 102, "first")
					delegateCLIWriteMeta(t, e, m, "STATUS: done\nReady.")
					children[0] = proto.SpawnedChild{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}
				}
				return proto.AgentSpawnResult{Wait: proto.WaitBackground, Children: children}, nil
			}})
			a := delegateCLIBrief(t, e, "a.md", "preset: impl\n---\n# first\nTask.")
			b := delegateCLIBrief(t, e, "b.md", "preset: impl\n---\n# second\nTask.")
			e = delegateCLITerminalEnv(e, term)
			code, out, stderr := runCLI(t, e, "delegate", a, b, "--json")
			want := 0
			if allFail {
				want = 1
			}
			r := delegateCLIResult(t, out)
			if code != want || len(r.Results) != 2 || !strings.Contains(stderr, "second: child failed to launch") {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			if !allFail {
				statuses := map[string]string{}
				for _, row := range r.Results {
					statuses[row.Name] = row.Verdict
				}
				if statuses["first"] != proto.VerdictClaimed || statuses["second"] != proto.VerdictCrashed {
					t.Fatal(r)
				}
			}
		})
	}
}

func TestDelegateCLINameConflicts(t *testing.T) {
	delegateCLIFast(t)
	for _, closed := range []bool{false, true} {
		t.Run(fmt.Sprint(closed), func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 103, "task")
			m.Round = 4
			reply := ""
			if closed {
				reply = "STATUS: done\nOld."
			}
			delegateCLIWriteMeta(t, e, m, reply)
			var calls atomic.Int32
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				if req.Method == proto.MethodAgentPresets {
					return delegateCLIPresets(), nil
				}
				calls.Add(1)
				var p proto.AgentSpawnParams
				_ = req.Decode(&p)
				if p.Children[0].Round != 1 {
					t.Error("round did not restart")
				}
				return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: "sp_0000000000000068", Name: "task", Session: "ph-new", Mode: "exec"}}}, nil
			}})
			file := delegateCLIBrief(t, e, "task.md", "preset: impl\n---\n# task\nNew.")
			e = delegateCLITerminalEnv(e, term)
			code, out, stderr := runCLI(t, e, "delegate", file)
			if !closed {
				if code != 1 || calls.Load() != 0 || !strings.Contains(out, "next: phroura send task <brief>") {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
			} else if code != 0 || calls.Load() != 1 || !strings.Contains(stderr, "replacing closed delegation task") {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
		})
	}
}

func TestDelegateCLIUsageAndExitCodes(t *testing.T) {
	delegateCLIFast(t)
	for _, args := range [][]string{{"delegate"}, {"delegate", "--help"}, {"send", "--help"}, {"await", "--help"}, {"show", "--help"}, {"delegate", "a", "b", "--name", "x"}, {"await", "--timeout", "-1"}, {"send", "sp_bad", "-"}, {"show", "--turn", "2"}, {"close"}} {
		code, out, _ := runCLI(t, testEnv(nil), args...)
		want := 2
		if len(args) == 2 && args[1] == "--help" {
			want = 0
			if !strings.Contains(out, "Exit codes: 0 result") {
				t.Error("missing exit table")
			}
		}
		if code != want {
			t.Errorf("%v code=%d want=%d", args, code, want)
		}
	}
	for _, tt := range []struct {
		name    string
		err     error
		pending bool
		want    int
	}{{"denied", proto.Errorf(proto.CodeDenied, "denied"), false, 4}, {"off", proto.Errorf(proto.CodePolicyDenied, "off").With("cause", "off"), false, 4}, {"expired", proto.Errorf(proto.CodeExpired, "expired"), false, 4}, {"missing preset", proto.Errorf(proto.CodeNotFound, "not found"), false, 1}, {"name race", proto.Errorf(proto.CodeInvalidParams, "duplicate name"), false, 1}, {"pending", nil, true, 5}} {
		t.Run(tt.name, func(t *testing.T) {
			e := delegateCLIEnv(t)
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				if req.Method == proto.MethodAgentPresets {
					return delegateCLIPresets(), nil
				}
				if tt.pending {
					return proto.PendingResult{Pending: true, RequestID: "rq_test"}, nil
				}
				return nil, tt.err
			}})
			file := delegateCLIBrief(t, e, "task.md", "preset: impl\n---\n# task")
			e = delegateCLITerminalEnv(e, term)
			code, out, stderr := runCLI(t, e, "delegate", file)
			if code != tt.want {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			if tt.pending && !strings.Contains(out, "next: phroura wait rq_test") {
				t.Fatal(out)
			}
		})
	}
	e := delegateCLIEnv(t)
	file := delegateCLIBrief(t, e, "offline.md", "preset: impl\n---\n# offline")
	if code, _, _ := runCLI(t, e, "delegate", file); code != 3 {
		t.Fatalf("offline=%d", code)
	}
	bad := delegateCLIBrief(t, e, "bad.md", "preset: impl\nchek: false\n---\nTask")
	if code, _, stderr := runCLI(t, e, "delegate", bad); code != 2 || !strings.Contains(stderr, bad+" line 2: unknown key") {
		t.Fatalf("bad brief: %d %s", code, stderr)
	}
}

// Every brief is checked before anything is sent: one run prints all the
// problems, each naming its brief and line, with sizes and limits.
func TestDelegateCLIReportsEveryBriefProblem(t *testing.T) {
	e := delegateCLIEnv(t)
	a := delegateCLIBrief(t, e, "a.md", "preset: impl\nwrites: "+strings.Repeat("a/x, ", 32)+"a/y\n---\nTask A")
	ok := delegateCLIBrief(t, e, "ok.md", "preset: impl\n---\nTask OK")
	b := delegateCLIBrief(t, e, "b.md", "preset: impl\ncheck: cd x && "+strings.Repeat("y", 1100)+"\ncheck: echo\tz\n---\nTask B")
	code, out, stderr := runCLI(t, e, "delegate", a, ok, b)
	want := "phroura: usage: " + a + " line 2: writes has 33 patterns, at most 32; cover a directory with dir/**\n" +
		"phroura: usage: " + b + " line 2: invalid check: 1108 bytes, at most 1024; split it into several checks\n" +
		"phroura: usage: " + b + " line 3: invalid check: has a tab, line break or other control character\n" +
		usageDelegate + "\n"
	if code != 2 || out != "" || stderr != want {
		t.Fatalf("code=%d out=%q stderr:\n%s\nwant:\n%s", code, out, stderr, want)
	}
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"--writes", "/abs, b//c", ok}, []string{
			`phroura: usage: --writes: invalid writes pattern "/abs": absolute; make it relative to cwd`,
			`phroura: usage: --writes: invalid writes pattern "b//c": has an empty segment`,
		}},
		{[]string{"--check", strings.Repeat("y", 2000), ok}, []string{"phroura: usage: invalid --check: 2000 bytes, at most 1024; split it into several checks"}},
		{[]string{"--name", "one", ok, ok}, []string{"phroura: usage: --name requires a single brief"}},
	} {
		code, _, stderr := runCLI(t, e, append([]string{"delegate"}, tt.args...)...)
		if code != 2 || stderr != strings.Join(tt.want, "\n")+"\n"+usageDelegate+"\n" {
			t.Errorf("%q: code=%d stderr:\n%s", tt.args, code, stderr)
		}
	}
	// send reports a brief's problems the same way.
	delegateCLIWriteMeta(t, e, delegateCLIMeta(e, 1, "task"), "")
	s := delegateCLIBrief(t, e, "s.md", "writes: a, /b\ncheck: \n---\nMore")
	code, _, stderr = runCLI(t, e, "send", "task", s)
	want = "phroura: usage: " + s + ` line 1: invalid writes pattern "/b": absolute; make it relative to cwd` + "\n" +
		"phroura: usage: " + s + ` line 2: empty value for "check"` + "\n" + usageSend + "\n"
	if code != 2 || stderr != want {
		t.Fatalf("send: code=%d stderr:\n%s\nwant:\n%s", code, stderr, want)
	}
}

func TestDelegateCLIPresetResolutionAndBusy(t *testing.T) {
	delegateCLIFast(t)
	for _, scenario := range []string{"ambiguous", "missing", "busy", "busy-again"} {
		t.Run(scenario, func(t *testing.T) {
			e := delegateCLIEnv(t)
			var attempts atomic.Int32
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				if req.Method == proto.MethodAgentPresets {
					p := delegateCLIPresets()
					if scenario == "ambiguous" {
						p.Presets = append(p.Presets, proto.AgentPreset{Kind: proto.AgentClaude, Name: "impl"})
					}
					if scenario == "missing" {
						p.Presets = nil
					}
					return p, nil
				}
				if req.Method == proto.MethodRequestWait {
					return map[string]bool{"done": true}, nil
				}
				n := attempts.Add(1)
				if n == 1 || scenario == "busy-again" {
					return nil, proto.Errorf(proto.CodeBusy, "busy").With("requestId", "rq_busy")
				}
				return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: testSpawnID, Name: "task", Session: "ph-task", Mode: "exec"}}}, nil
			}})
			file := delegateCLIBrief(t, e, "task.md", "preset: impl\n---\n# task")
			e = delegateCLITerminalEnv(e, term)
			code, out, stderr := runCLI(t, e, "delegate", file)
			switch scenario {
			case "ambiguous":
				if code != 2 {
					t.Fatalf("%d %s", code, stderr)
				}
			case "missing":
				if code != 1 || !strings.Contains(out, "next: phroura presets") {
					t.Fatalf("%d %s", code, out)
				}
			case "busy":
				if code != 0 || attempts.Load() != 2 {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
			case "busy-again":
				if code != 1 || attempts.Load() != 2 || !strings.Contains(stderr, "retry after it is answered") ||
					!strings.Contains(stderr, "do not fall back") || strings.Contains(stderr, "--batch") {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
			}
		})
	}
}

func TestDelegateCLISendPreconditionsAndChanges(t *testing.T) {
	delegateCLIFast(t)
	for _, scenario := range []string{"missing", "running", "no-session", "missing-end", "changes", "preset-change", "retry"} {
		t.Run(scenario, func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 105, "task")
			if scenario == "no-session" {
				m.Resume = ""
			}
			if scenario != "missing" {
				reply := "STATUS: done\nPrevious."
				if scenario == "running" {
					reply = ""
				}
				delegateCLIWriteMeta(t, e, m, reply)
			}
			var calls atomic.Int32
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				calls.Add(1)
				if req.Method != proto.MethodAgentSpawn {
					t.Errorf("method=%s", req.Method)
				}
				var p proto.AgentSpawnParams
				_ = req.Decode(&p)
				child := p.Children[0]
				if child.Round != 2 || child.Prev != m.ID || child.Resume != "agent-session" || child.Name != "task" || child.CWD != m.CWD || child.MsgKey == "" {
					t.Errorf("send=%+v", child)
				}
				if scenario == "changes" && !strings.Contains(child.Prompt, "A new.txt") {
					t.Errorf("changes prompt=%s", child.Prompt)
				}
				next := m
				next.ID = "sp_000000000000006a"
				next.Prev = m.ID
				next.Round = 2
				next.Created = e.now().Add(time.Second).Format(time.RFC3339Nano)
				next.Model = "new-model"
				next.Effort = "high"
				next.PresetFp = "2222222222222222"
				next.Session = "ph-next"
				delegateCLIWriteMeta(t, e, next, "")
				return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: next.ID, Name: next.Name, Session: next.Session, Mode: next.Mode, PresetFp: next.PresetFp, Model: next.Model, Effort: next.Effort}}}, nil
			}})
			file := delegateCLIBrief(t, e, "send.md", "Continue.")
			e = delegateCLITerminalEnv(e, term)
			if scenario == "changes" {
				e.LookPath = exec.LookPath
				delegationTestRepo(t, e.getwd())
				root, _ := spawnDirectory(e, m.ID)
				end := delegationGit(e).Snapshot(context.Background(), m.CWD, e.now())
				spawnWriteJSON(root, proto.SpawnEndFile, end)
				root.Close()
				if err := os.WriteFile(path.Join(m.CWD, "new.txt"), []byte("new\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "retry" {
				caller := spawnCaller(e)
				next := m
				next.ID = "sp_000000000000006b"
				next.Round = 2
				next.Prev = m.ID
				next.Created = e.now().Add(time.Second).Format(time.RFC3339Nano)
				next.MsgKey = delegation.MsgKey(caller.socket, caller.server, caller.id, m.Name, 1, "Continue.")
				delegateCLIWriteMeta(t, e, next, "STATUS: done\nAlready sent.")
			}
			args := []string{"send", "task", file, "--json"}
			if scenario == "changes" || scenario == "missing-end" {
				args = append(args, "--changes")
			}
			code, out, stderr := runCLI(t, e, args...)
			switch scenario {
			case "missing", "no-session", "missing-end":
				if code != 1 || calls.Load() != 0 {
					t.Fatalf("%d %s %s calls=%d", code, out, stderr, calls.Load())
				}
			case "running":
				if code != 5 || calls.Load() != 0 || !strings.Contains(out, "phroura await task") {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
			case "retry":
				if code != 0 || calls.Load() != 0 || !strings.Contains(stderr, "task started") {
					t.Fatalf("retry %d %s %s", code, out, stderr)
				}
			default:
				r := delegateCLIResult(t, out)
				if code != 0 || calls.Load() != 1 || len(r.Results) != 1 || len(r.Results[0].Delegate.PresetChanged) != 2 || !strings.Contains(stderr, "model old-model -> new-model") {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
			}
		})
	}
}

func TestDelegateCLISendRetryAcknowledgement(t *testing.T) {
	delegateCLIFast(t)
	for _, scenario := range []string{"running-poll", "running-background", "ended-poll", "ended-background", "claimed-new-round"} {
		t.Run(scenario, func(t *testing.T) {
			e := delegateCLIEnv(t)
			previous := delegateCLIMeta(e, 301, "task")
			delegateCLIWriteMeta(t, e, previous, "STATUS: done\nFirst.")
			current := previous
			current.ID = "sp_000000000000012e"
			current.Round = 2
			current.Prev = previous.ID
			current.Created = e.now().Add(time.Second).Format(time.RFC3339Nano)
			current.Session = "ph-second"
			caller := spawnCaller(e)
			current.MsgKey = delegation.MsgKey(caller.socket, caller.server, caller.id, current.Name, 1, "continue")
			reply := "STATUS: done\nSecond."
			if strings.HasPrefix(scenario, "running-") {
				reply = ""
			}
			delegateCLIWriteMeta(t, e, current, reply)
			cli := &cli{env: e, stderr: &syncWriter{w: io.Discard}}
			wait := proto.WaitPoll
			if strings.HasSuffix(scenario, "-background") {
				wait = proto.WaitBackground
			}
			cli.saveDelegateReceipt(current, wait, cli.delegationCaller())
			dir, _ := spawnPath(e, current.ID)
			if scenario == "claimed-new-round" {
				if ok, err := delegation.Claim(dir); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			var calls atomic.Int32
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				calls.Add(1)
				if req.Method != proto.MethodAgentSpawn {
					t.Errorf("method=%s", req.Method)
				}
				var p proto.AgentSpawnParams
				_ = req.Decode(&p)
				if len(p.Children) != 1 || p.Children[0].Round != 3 || p.Children[0].Prev != current.ID || p.Children[0].MsgKey != delegation.MsgKey(caller.socket, caller.server, caller.id, current.Name, 2, "continue") {
					t.Errorf("new message=%+v", p)
				}
				return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: "sp_000000000000012f", Name: "task", Session: "ph-third", Mode: "exec"}}}, nil
			}})
			if scenario == "running-background" {
				done := make(chan struct{})
				go func(env Env) {
					defer close(done)
					time.Sleep(30 * time.Millisecond)
					root, err := spawnDirectory(env, current.ID)
					if err != nil {
						t.Error(err)
						return
					}
					defer root.Close()
					if err := spawnAtomic(root, proto.SpawnResultFile, []byte("STATUS: done\nSecond.")); err != nil {
						t.Error(err)
					}
					if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{Code: 0}); err != nil {
						t.Error(err)
					}
				}(e)
				defer func() { <-done }()
			}
			file := delegateCLIBrief(t, e, "same.md", "continue")
			e = delegateCLITerminalEnv(e, term)
			code, out, stderr := runCLI(t, e, "send", "task", file, "--json")
			if code != 0 {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			results := delegateCLIResult(t, out)
			if len(results.Results) != 1 {
				t.Fatalf("results=%+v", results)
			}
			if scenario == "claimed-new-round" {
				if calls.Load() != 1 || results.Results[0].Round != 3 {
					t.Fatalf("new round: calls=%d %s", calls.Load(), out)
				}
			} else {
				if calls.Load() != 0 || results.Results[0].Round != 2 || !strings.Contains(stderr, "task started in ph-second") {
					t.Fatalf("retry: calls=%d %s %s", calls.Load(), out, stderr)
				}
				if strings.HasSuffix(scenario, "-background") {
					if results.Results[0].Verdict != proto.VerdictClaimed || !delegation.Claimed(dir) {
						t.Fatalf("background retry did not report/claim: %s", out)
					}
				} else if results.Results[0].Verdict != proto.VerdictWorking || delegation.Claimed(dir) {
					t.Fatalf("poll retry was not a receipt: %s", out)
				}
			}
		})
	}
}

func TestDelegateCLIWorktreeSugar(t *testing.T) {
	delegateCLIFast(t)
	t.Run("header single and reuse", func(t *testing.T) {
		e := delegateCLIEnv(t)
		e.LookPath = exec.LookPath
		_, repo, _ := worktreeFixture(t)
		e.Getwd = func() (string, error) { return repo, nil }
		wantWT := path.Join(repo, ".phroura/worktrees/auth")
		term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentPresets {
				return delegateCLIPresets(), nil
			}
			var p proto.AgentSpawnParams
			_ = req.Decode(&p)
			if len(p.Children) != 1 || p.Children[0].CWD != wantWT {
				t.Fatalf("unexpected child cwd: %+v", p.Children)
			}
			m := delegateCLIMeta(e, 901, p.Children[0].Name)
			m.CWD = p.Children[0].CWD
			delegateCLIWriteMeta(t, e, m, "STATUS: done\nOk.")
			return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}}}, nil
		}})
		e = delegateCLITerminalEnv(e, term)
		file := delegateCLIBrief(t, e, "wt.md", "preset: impl\nworktree: auth\n---\n# auth-task\nDo work.")
		code, out, stderr := runCLI(t, e, "delegate", file, "--json")
		if code != 0 {
			t.Fatalf("delegate failed: %d %s %s", code, out, stderr)
		}
		if _, err := os.Stat(path.Join(wantWT, ".git")); err != nil {
			t.Fatalf("worktree was not created: %v", err)
		}
		if st := strings.TrimSpace(testGit(t, e, repo, "status", "--porcelain")); st != "" {
			t.Fatalf("main repo dirtied: %q", st)
		}
	})

	t.Run("batch auto and free branch", func(t *testing.T) {
		e := delegateCLIEnv(t)
		e.LookPath = exec.LookPath
		_, repo, _ := worktreeFixture(t)
		e.Getwd = func() (string, error) { return repo, nil }
		// Pre-create branch wt/alpha so PickFreeBranch must pick wt/alpha-2.
		testGit(t, e, repo, "branch", "wt/alpha")
		var gotCWDs []string
		term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentPresets {
				return delegateCLIPresets(), nil
			}
			var p proto.AgentSpawnParams
			_ = req.Decode(&p)
			spawned := make([]proto.SpawnedChild, len(p.Children))
			for i, ch := range p.Children {
				gotCWDs = append(gotCWDs, ch.CWD)
				m := delegateCLIMeta(e, 910+i, ch.Name)
				m.CWD = ch.CWD
				delegateCLIWriteMeta(t, e, m, "")
				spawned[i] = proto.SpawnedChild{ID: m.ID, Name: ch.Name, Session: m.Session, Mode: "exec"}
			}
			return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: spawned}, nil
		}})
		e = delegateCLITerminalEnv(e, term)
		a := delegateCLIBrief(t, e, "a.md", "preset: impl\n---\n# alpha\nTask A.")
		b := delegateCLIBrief(t, e, "b.md", "preset: impl\n---\n# beta\nTask B.")
		code, out, stderr := runCLI(t, e, "delegate", a, b, "--worktree", "auto", "--json")
		if code != 0 {
			t.Fatalf("batch failed: %d %s %s", code, out, stderr)
		}
		wantA := path.Join(repo, ".phroura/worktrees/alpha")
		wantB := path.Join(repo, ".phroura/worktrees/beta")
		if len(gotCWDs) == 0 || gotCWDs[0] != wantA {
			t.Fatalf("gotCWDs=%v", gotCWDs)
		}
		if _, err := os.Stat(wantB); err != nil {
			t.Fatalf("beta worktree missing: %v", err)
		}
		if br := strings.TrimSpace(testGit(t, e, wantA, "symbolic-ref", "--short", "HEAD")); br != "wt/alpha-2" {
			t.Fatalf("alpha branch=%q, want wt/alpha-2", br)
		}
	})

	t.Run("rollback on denied but keep on pending", func(t *testing.T) {
		for _, mode := range []string{"denied", "pending"} {
			t.Run(mode, func(t *testing.T) {
				e := delegateCLIEnv(t)
				e.LookPath = exec.LookPath
				_, repo, _ := worktreeFixture(t)
				e.Getwd = func() (string, error) { return repo, nil }
				term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
					if req.Method == proto.MethodAgentPresets {
						return delegateCLIPresets(), nil
					}
					if mode == "pending" {
						return proto.PendingResult{Pending: true, RequestID: "rq_wt"}, nil
					}
					return nil, proto.Errorf(proto.CodeDenied, "denied")
				}})
				e = delegateCLITerminalEnv(e, term)
				file := delegateCLIBrief(t, e, "wt.md", "preset: impl\nworktree: cleanme\n---\n# task\nWork.")
				code, _, _ := runCLI(t, e, "delegate", file)
				wtPath := path.Join(repo, ".phroura/worktrees/cleanme")
				if mode == "denied" {
					if code != 4 {
						t.Fatalf("denied code=%d", code)
					}
					if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
						t.Fatalf("denied worktree was not rolled back: %v", err)
					}
					if _, err := testGitErr(e, repo, "show-ref", "--verify", "--quiet", "refs/heads/wt/cleanme"); err == nil {
						t.Fatal("denied worktree branch was not rolled back")
					}
				} else {
					if code != 5 {
						t.Fatalf("pending code=%d", code)
					}
					if _, err := os.Stat(wtPath); err != nil {
						t.Fatalf("pending worktree should remain: %v", err)
					}
				}
			})
		}
	})

	t.Run("usage errors", func(t *testing.T) {
		e := delegateCLIEnv(t)
		file := delegateCLIBrief(t, e, "t.md", "preset: impl\n---\n# task\nBody.")
		if code, _, _ := runCLI(t, e, "delegate", file, "--cwd", ".", "--worktree", "auth"); code != 2 {
			t.Fatalf("--cwd and --worktree: code=%d", code)
		}
		b2 := delegateCLIBrief(t, e, "t2.md", "preset: impl\n---\n# task2\nBody.")
		if code, _, _ := runCLI(t, e, "delegate", file, b2, "--worktree", "single"); code != 2 {
			t.Fatalf("batch non-auto worktree: code=%d", code)
		}
		dup1 := delegateCLIBrief(t, e, "d1.md", "preset: impl\nworktree: same\n---\n# one\nBody.")
		dup2 := delegateCLIBrief(t, e, "d2.md", "preset: impl\nworktree: same\n---\n# two\nBody.")
		if code, _, _ := runCLI(t, e, "delegate", dup1, dup2); code != 2 {
			t.Fatalf("duplicate worktree in batch: code=%d", code)
		}
		m := delegateCLIMeta(e, 950, "task")
		delegateCLIWriteMeta(t, e, m, "STATUS: done\nOk.")
		sendWT := delegateCLIBrief(t, e, "sendwt.md", "worktree: auth\n---\nMore.")
		if code, _, _ := runCLI(t, e, "send", "task", sendWT); code != 2 {
			t.Fatalf("send with worktree: code=%d", code)
		}
		_, repo, _ := worktreeFixture(t)
		e.Getwd = func() (string, error) { return repo, nil }
		cwdBrief := delegateCLIBrief(t, e, "cwdbrief.md", "preset: impl\ncwd: "+repo+"\n---\n# task\nBody.")
		if code, _, _ := runCLI(t, e, "delegate", cwdBrief, "--worktree", "auth"); code != 2 {
			t.Fatalf("brief cwd + --worktree: code=%d", code)
		}
		wtBrief := delegateCLIBrief(t, e, "wtbrief.md", "preset: impl\nworktree: auth\n---\n# task\nBody.")
		if code, _, _ := runCLI(t, e, "delegate", wtBrief, "--cwd", repo); code != 2 {
			t.Fatalf("brief worktree + --cwd: code=%d", code)
		}
	})

	t.Run("same-field worktree override succeeds", func(t *testing.T) {
		e := delegateCLIEnv(t)
		e.LookPath = exec.LookPath
		_, repo, _ := worktreeFixture(t)
		e.Getwd = func() (string, error) { return repo, nil }
		wantWT := path.Join(repo, ".phroura/worktrees/second")
		term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentPresets {
				return delegateCLIPresets(), nil
			}
			var p proto.AgentSpawnParams
			_ = req.Decode(&p)
			if p.Children[0].CWD != wantWT {
				t.Fatalf("cwd=%q want %q", p.Children[0].CWD, wantWT)
			}
			m := delegateCLIMeta(e, 920, p.Children[0].Name)
			m.CWD = wantWT
			delegateCLIWriteMeta(t, e, m, "STATUS: done\nOk.")
			return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}}}, nil
		}})
		e = delegateCLITerminalEnv(e, term)
		file := delegateCLIBrief(t, e, "ov.md", "preset: impl\nworktree: first\n---\n# task\nBody.")
		if code, _, stderr := runCLI(t, e, "delegate", file, "--worktree", "second"); code != 0 {
			t.Fatalf("override failed: %d %s", code, stderr)
		}
	})

	t.Run("rollback preserves untracked files and skips drop or live child", func(t *testing.T) {
		// 1. Untracked file created during spawn approval keeps worktree even on denied.
		e := delegateCLIEnv(t)
		e.LookPath = exec.LookPath
		_, repo, _ := worktreeFixture(t)
		e.Getwd = func() (string, error) { return repo, nil }
		dirtyWT := path.Join(repo, ".phroura/worktrees/dirtyme")
		term1 := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentPresets {
				return delegateCLIPresets(), nil
			}
			writeTestFile(t, path.Join(dirtyWT, "notes.txt"), "important\n")
			return nil, proto.Errorf(proto.CodeDenied, "denied")
		}})
		e1 := delegateCLITerminalEnv(e, term1)
		f1 := delegateCLIBrief(t, e1, "dirty.md", "preset: impl\nworktree: dirtyme\n---\n# dirty\nWork.")
		_, _, _ = runCLI(t, e1, "delegate", f1)
		if got, err := os.ReadFile(path.Join(dirtyWT, "notes.txt")); err != nil || string(got) != "important\n" {
			t.Fatalf("rollback destroyed untracked file during approval: %q err=%v", got, err)
		}

		// 2. Transport drop (connection closed mid-reply) must NOT roll back.
		dropWT := path.Join(repo, ".phroura/worktrees/dropme")
		otherWT := path.Join(repo, ".phroura/worktrees/dropsecond")
		term2 := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, conn *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentPresets {
				return delegateCLIPresets(), nil
			}
			conn.Close()
			return nil, proto.Errorf(proto.CodeInternalError, "closed")
		}})
		e2 := delegateCLITerminalEnv(e, term2)
		f2 := delegateCLIBrief(t, e2, "drop.md", "preset: impl\nworktree: dropme\n---\n# drop\nWork.")
		f2b := delegateCLIBrief(t, e2, "dropsecond.md", "preset: impl\nworktree: dropsecond\n---\n# second\nWork.")
		reused, err := createManagedWorktree(t.Context(), e2, repo, worktreeCreateOptions{Name: "dropreuse"})
		if err != nil {
			t.Fatal(err)
		}
		f2c := delegateCLIBrief(t, e2, "dropreuse.md", "preset: impl\nworktree: dropreuse\n---\n# reuse\nWork.")
		code, stdout, stderr := runCLI(t, e2, "delegate", "--json", f2, f2b, f2c)
		if code != proto.ExitError || stdout != "" || !strings.Contains(stderr, "connection lost") {
			t.Fatalf("transport drop: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if strings.Contains(stderr, reused.Path) {
			t.Fatalf("reported a pre-existing worktree: %q", stderr)
		}
		for _, wt := range []string{dropWT, otherWT} {
			if _, err := os.Stat(wt); err != nil {
				t.Fatalf("worktree rolled back on transport drop: %v", err)
			}
			name := path.Base(wt)
			branch := "wt/" + name
			testGit(t, e2, wt, "show-ref", "--verify", "refs/heads/"+branch)
			if strings.Count(stderr, "kept worktree "+wt+" (created branch "+branch+")") != 1 ||
				!strings.Contains(stderr, "phroura worktree remove "+name+" --delete-branch") {
				t.Fatalf("missing or duplicate cleanup details for %s: %q", wt, stderr)
			}
		}

		// 3. Partial child error with non-empty Session must NOT roll back.
		sessWT := path.Join(repo, ".phroura/worktrees/sessme")
		term3 := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentPresets {
				return delegateCLIPresets(), nil
			}
			return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{
				Name:    "sess",
				Session: "ph-live-1",
				Error:   &proto.SpawnChildError{Reason: "crashed"},
			}}}, nil
		}})
		e3 := delegateCLITerminalEnv(e, term3)
		f3 := delegateCLIBrief(t, e3, "sess.md", "preset: impl\nworktree: sessme\n---\n# sess\nWork.")
		_, _, _ = runCLI(t, e3, "delegate", f3)
		if _, err := os.Stat(sessWT); err != nil {
			t.Fatalf("worktree rolled back when child already had a session: %v", err)
		}

		// 4. Clean worktree created on top of an ahead local branch IS rolled back on denial without losing local commits.
		bare := path.Join(t.TempDir(), "remote.git")
		eAhead := delegateCLIEnv(t)
		eAhead.LookPath = exec.LookPath
		_, aheadRepo, _ := worktreeFixture(t)
		testGit(t, eAhead, t.TempDir(), "init", "--bare", bare)
		testGit(t, eAhead, aheadRepo, "remote", "add", "origin", bare)
		testGit(t, eAhead, aheadRepo, "push", "-u", "origin", "main")
		testGit(t, eAhead, aheadRepo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		writeTestFile(t, path.Join(aheadRepo, "ahead.txt"), "unpushed local commit\n")
		testGit(t, eAhead, aheadRepo, "add", "--", "ahead.txt")
		testGit(t, eAhead, aheadRepo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "local ahead")
		aheadSHA := strings.TrimSpace(testGit(t, eAhead, aheadRepo, "rev-parse", "HEAD"))
		eAhead.Getwd = func() (string, error) { return aheadRepo, nil }
		term4 := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentPresets {
				return delegateCLIPresets(), nil
			}
			return nil, proto.Errorf(proto.CodeDenied, "denied")
		}})
		e4 := delegateCLITerminalEnv(eAhead, term4)
		f4 := delegateCLIBrief(t, e4, "ahead.md", "preset: impl\nworktree: cleanahead\n---\n# ahead\nWork.")
		if code, _, _ := runCLI(t, e4, "delegate", f4); code != 4 {
			t.Fatalf("denied ahead code=%d", code)
		}
		if _, err := os.Stat(path.Join(aheadRepo, ".phroura/worktrees/cleanahead")); !os.IsNotExist(err) {
			t.Fatalf("clean worktree on ahead local branch was not rolled back: %v", err)
		}
		if got := strings.TrimSpace(testGit(t, eAhead, aheadRepo, "rev-parse", "HEAD")); got != aheadSHA {
			t.Fatalf("local ahead commit altered: %q != %q", got, aheadSHA)
		}

		// 5. Shared worktree reused by a concurrent/pending delegate is NOT rolled back when creator is denied.
		eShared := delegateCLIEnv(t)
		eShared.LookPath = exec.LookPath
		_, sharedRepo, _ := worktreeFixture(t)
		eShared.Getwd = func() (string, error) { return sharedRepo, nil }
		sharedWT := path.Join(sharedRepo, ".phroura/worktrees/sharedwt")
		var spawnedSecond sync.WaitGroup
		spawnedSecond.Add(1)
		secondDone := make(chan int, 1)
		term5 := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentPresets {
				return delegateCLIPresets(), nil
			}
			var sp proto.AgentSpawnParams
			_ = req.Decode(&sp)
			if sp.Children[0].Name == "first" {
				go func() {
					defer spawnedSecond.Done()
					e5b := eShared
					e5b.Getwd = func() (string, error) { return sharedRepo, nil }
					term5b := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, r2 *proto.Request, _ *proto.Conn) (any, error) {
						if r2.Method == proto.MethodAgentPresets {
							return delegateCLIPresets(), nil
						}
						return proto.PendingResult{Pending: true, RequestID: "rq_second"}, nil
					}})
					e5b = delegateCLITerminalEnv(e5b, term5b)
					fb := delegateCLIBrief(t, e5b, "second.md", "preset: impl\nname: second\nworktree: sharedwt\n---\n# second\nWait.")
					c2, _, _ := runCLI(t, e5b, "delegate", fb)
					secondDone <- c2
				}()
				if code := <-secondDone; code != 5 {
					t.Errorf("second delegate code=%d", code)
				}
				return nil, proto.Errorf(proto.CodeDenied, "denied")
			}
			return nil, proto.Errorf(proto.CodeDenied, "unexpected")
		}})
		e5 := delegateCLITerminalEnv(eShared, term5)
		f5 := delegateCLIBrief(t, e5, "first.md", "preset: impl\nname: first\nworktree: sharedwt\n---\n# first\nWork.")
		_, _, _ = runCLI(t, e5, "delegate", f5)
		spawnedSecond.Wait()
		if _, err := os.Stat(sharedWT); err != nil {
			t.Fatalf("shared worktree with pending co-user was rolled back: %v", err)
		}
	})
}

func testGitErr(e Env, repo string, args ...string) ([]byte, error) {
	g, err := newGitRunner(e, repo)
	if err != nil {
		return nil, err
	}
	return g.run(context.Background(), args...)
}
