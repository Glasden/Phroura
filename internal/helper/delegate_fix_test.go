package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

type delegateFixResult struct {
	code        int
	out, stderr string
}

func delegateFixWaitFile(t *testing.T, file string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(file); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("check did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func delegateFixFinish(t *testing.T, done <-chan delegateFixResult) delegateFixResult {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("CLI did not finish")
		return delegateFixResult{}
	}
}

func TestDelegateFixClaimsAfterWholeBatch(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	a, b := delegateCLIMeta(e, 401, "a"), delegateCLIMeta(e, 402, "b")
	b.Checks = []string{"touch check-started; while [ ! -f check-release ]; do sleep 0.01; done"}
	delegateCLIWriteMeta(t, e, a, "STATUS: done\nA.")
	delegateCLIWriteMeta(t, e, b, "STATUS: done\nB.")
	done := make(chan delegateFixResult, 1)
	go func() {
		code, out, stderr := runCLI(t, e, "await", "--timeout", "0", "--json")
		done <- delegateFixResult{code, out, stderr}
	}()
	released := false
	defer func() {
		if !released {
			os.WriteFile(path.Join(e.getwd(), "check-release"), nil, 0600)
			delegateFixFinish(t, done)
		}
	}()
	delegateFixWaitFile(t, path.Join(e.getwd(), "check-started"))
	dirA, _ := spawnPath(e, a.ID)
	dirB, _ := spawnPath(e, b.ID)
	if delegation.Claimed(dirA) || delegation.Claimed(dirB) {
		t.Fatal("announced while another batch member was running checks")
	}
	if err := os.WriteFile(path.Join(e.getwd(), "check-release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	r := delegateFixFinish(t, done)
	released = true
	result := delegateCLIResult(t, r.out)
	if r.code != 0 || len(result.Results) != 2 || !delegation.Claimed(dirA) || !delegation.Claimed(dirB) {
		t.Fatalf("batch=%+v result=%+v", r, result)
	}
}

func TestDelegateFixIncidentalLeaseRecheckedAfterChecks(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	a, b := delegateCLIMeta(e, 403, "a"), delegateCLIMeta(e, 404, "b")
	b.Checks = []string{"touch check-started; while [ ! -f check-release ]; do sleep 0.01; done"}
	delegateCLIWriteMeta(t, e, a, "STATUS: done\nA.")
	delegateCLIWriteMeta(t, e, b, "STATUS: done\nB.")
	done := make(chan delegateFixResult, 1)
	go func() {
		code, out, stderr := runCLI(t, e, "await", "a", "--timeout", "0", "--json")
		done <- delegateFixResult{code, out, stderr}
	}()
	released := false
	defer func() {
		if !released {
			os.WriteFile(path.Join(e.getwd(), "check-release"), nil, 0600)
			delegateFixFinish(t, done)
		}
	}()
	delegateFixWaitFile(t, path.Join(e.getwd(), "check-started"))
	dirB, _ := spawnPath(e, b.ID)
	lease, ok := delegation.TryLease(path.Join(dirB, proto.SpawnMetaFile))
	if !ok {
		t.Fatal("owner could not lease while incidental checks ran")
	}
	defer lease.Release()
	if err := os.WriteFile(path.Join(e.getwd(), "check-release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	r := delegateFixFinish(t, done)
	released = true
	result := delegateCLIResult(t, r.out)
	if r.code != 0 || len(result.Results) != 1 || result.Results[0].Name != "a" || delegation.Claimed(dirB) {
		t.Fatalf("incidental delivery ignored new lease: code=%d result=%+v", r.code, result)
	}
}

func TestDelegateFixCloseRejectsReusedCreationTime(t *testing.T) {
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 405, "task")
	delegateCLIWriteMeta(t, e, m, "")
	dir := t.TempDir()
	tool := path.Join(dir, "tmux")
	called := path.Join(dir, "conditional")
	killed := path.Join(dir, "killed")
	epoch := e.now().Unix()
	state := path.Join(dir, "created")
	script := fmt.Sprintf(`#!/bin/sh
while [ "$#" -gt 0 ]; do
 case "$1" in
 list-sessions)
  shift; shift; fmt="$1"; sep=${fmt#*\}}; sep=${sep%%%%\#*}
  created=$(cat '%s' 2>/dev/null || printf %d)
  printf '$410%%s%%s%%s/tmp/private%%s\n' "$sep" "$created" "$sep" "$sep"
  printf '%d' > '%s'
  exit 0;;
 if-shell)
  shift; [ "$1" = '-F' ] || exit 1
  shift; [ "$1" = '-t' ] || exit 1
  shift; [ "$1" = '$410' ] || exit 1
  shift; [ "$1" = '#{==:#{session_created},%d}' ] || exit 1
  printf conditional > '%s'
  actual=$(cat '%s')
  if [ "$actual" = '%d' ]; then printf wrong > '%s'; fi
  exit 0;;
 kill-session) printf wrong > '%s'; exit 0;;
 esac
 shift
done
exit 1
`, state, epoch, epoch+1, state, epoch, called, state, epoch, killed, killed)
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	e.LookPath = func(string) (string, error) { return tool, nil }
	// The session listed first was replaced, under the same id, before the
	// kill: it is gone, and the one now holding the id stays.
	code, out, _ := runCLI(t, e, "close", "task")
	if code != 0 || out != "closed task (session ph-task)\nnext: phroura show\n" {
		t.Fatalf("conditional close: %d %q", code, out)
	}
	if _, err := os.Stat(called); err != nil {
		t.Fatal("conditional identity check was not used")
	}
	if _, err := os.Stat(killed); !os.IsNotExist(err) {
		t.Fatal("unconditional kill closed a reused session")
	}
}

func TestDelegateFixTokenSentinelEveryCommand(t *testing.T) {
	delegateCLIFast(t)
	for _, command := range []string{"delegate", "send", "await", "show", "join"} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-json=%v", command, asJSON), func(t *testing.T) {
				e := delegateCLIEnv(t)
				var m proto.SpawnMeta
				var reply string
				ready := make(chan struct{})
				terminal := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
					<-ready
					if req.Method == proto.MethodAgentPresets {
						return delegateCLIPresets(), nil
					}
					var p proto.AgentSpawnParams
					_ = req.Decode(&p)
					child := p.Children[0]
					next := m
					next.ID = "sp_0000000000000197"
					next.Round = child.Round
					next.Prev = child.Prev
					next.Created = e.now().Add(time.Second).Format(time.RFC3339Nano)
					delegateCLIWriteMeta(t, e, next, reply)
					return proto.AgentSpawnResult{Wait: proto.WaitBackground, Children: []proto.SpawnedChild{{ID: next.ID, Name: next.Name, Session: next.Session, Mode: next.Mode}}}, nil
				}})
				e = delegateCLITerminalEnv(e, terminal)
				token := terminal.token
				reply = "STATUS: done\nSummary " + token + ".\n\nFull report " + token + ".\n"
				m = delegateCLIMeta(e, 406, "task")
				m.Checks = []string{"printf 'check " + token + "\\n'; exit 1"}
				if command != "delegate" {
					delegateCLIWriteMeta(t, e, m, reply)
				}
				close(ready)
				args := []string{command}
				switch command {
				case "delegate":
					args = append(args, delegateCLIBrief(t, e, "task.md", "preset: impl\n---\n# task"))
				case "send":
					args = append(args, "task", delegateCLIBrief(t, e, "send.md", "continue"))
				case "await", "show":
					args = append(args, "task")
				case "join":
					args = append(args, m.ID)
				}
				if asJSON {
					args = append(args, "--json")
				}
				code, out, stderr := runCLI(t, e, args...)
				if strings.Contains(out, token) || strings.Contains(stderr, token) {
					t.Fatal("channel token leaked")
				}
				if code != 0 || !strings.Contains(out, "[redacted]") {
					t.Fatalf("redaction missing for %s (code %d)", command, code)
				}
				if (command == "show" || command == "join" || !asJSON) && !strings.Contains(out, "Full report [redacted]") {
					t.Fatal("full report not redacted")
				}
				if asJSON {
					var value any
					if json.Unmarshal([]byte(out), &value) != nil {
						t.Fatal("redaction broke JSON")
					}
				}
			})
		}
	}
}

func TestDelegateFixTokenSplitWritesAndProgress(t *testing.T) {
	e := delegateCLIEnv(t)
	home, _ := e.homeDir()
	run := path.Join(home, proto.RunDir)
	if err := os.MkdirAll(run, 0700); err != nil {
		t.Fatal(err)
	}
	token := "sentinel-channel-token"
	if err := os.WriteFile(path.Join(run, proto.TokenName), []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	c := &cli{env: e, stdout: &out, stderr: &syncWriter{w: &stderr}}
	finish := c.captureSensitiveOutput()
	io.WriteString(c.stdout, "before "+token[:8])
	io.WriteString(c.stdout, token[8:]+" after\n")
	c.stderr.printf("error %s", token[:8])
	c.stderr.printf("%s end\n", token[8:])
	c.delegateProgress("progress %s\n", token)
	if stderr.String() != "progress [redacted]\n" || out.Len() != 0 {
		t.Fatal("unsafe partial output or delayed progress")
	}
	finish()
	if out.String() != "before [redacted] after\n" || stderr.String() != "progress [redacted]\nerror [redacted] end\n" {
		t.Fatal("split write redaction changed unrelated output")
	}
}

func TestDelegateFixJSONEscapedToken(t *testing.T) {
	e := delegateCLIEnv(t)
	home, _ := e.homeDir()
	run := path.Join(home, proto.RunDir)
	if err := os.MkdirAll(run, 0700); err != nil {
		t.Fatal(err)
	}
	token := "sentinel-\"\\<&>-token"
	if err := os.WriteFile(path.Join(run, proto.TokenName), []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	m := delegateCLIMeta(e, 408, "task")
	delegateCLIWriteMeta(t, e, m, "STATUS: done\nSummary.\n\nFull "+token+" end.")
	code, out, stderr := runCLI(t, e, "show", "task", "--json")
	encoded, _ := json.Marshal(token)
	escaped := string(encoded[1 : len(encoded)-1])
	if strings.Contains(out, token) || strings.Contains(out, escaped) || strings.Contains(stderr, token) {
		t.Fatal("escaped channel token leaked")
	}
	var result proto.DelegationEnvelope
	if code != 0 || json.Unmarshal([]byte(out), &result) != nil || !strings.Contains(result.Claim.Reply, "Full [redacted] end.") {
		t.Fatal("escaped token redaction failed")
	}
}

func TestDelegateFixTokenInStderr(t *testing.T) {
	e := delegateCLIEnv(t)
	home, _ := e.homeDir()
	run := path.Join(home, proto.RunDir)
	if err := os.MkdirAll(run, 0700); err != nil {
		t.Fatal(err)
	}
	token := "sentinel-error-token"
	if err := os.WriteFile(path.Join(run, proto.TokenName), []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := runCLI(t, e, "join", "--"+token)
	if strings.Contains(out, token) || strings.Contains(stderr, token) {
		t.Fatal("stderr channel token leaked")
	}
	if code != 2 || !strings.Contains(stderr, "[redacted]") {
		t.Fatal("stderr token was not redacted")
	}
}

func TestDelegateFixShowLineCountsAfterCheckRewrite(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	e.LookPath = exec.LookPath
	delegationTestRepo(t, e.getwd())
	for _, p := range []string{"tracked", "other"} {
		if err := os.WriteFile(path.Join(e.getwd(), p), []byte("before\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "--", "tracked", "other"}, {"commit", "-qm", "tracked baseline"}} {
		flags := []string{"-C", e.getwd(), "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}
		cmd := exec.Command("git", append(flags, args...)...)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git fixture: %v %s", err, output)
		}
	}
	m := delegateCLIMeta(e, 409, "task")
	m.Checks = []string{"printf 'from check\\n' > tracked"}
	delegateCLIWriteMeta(t, e, m, "STATUS: done\nChild report.")
	root, _ := spawnDirectory(e, m.ID)
	defer root.Close()
	base := delegationGit(e).Snapshot(context.Background(), m.CWD, e.now())
	if err := spawnWriteJSON(root, proto.SpawnBaseFile, base); err != nil {
		t.Fatal(err)
	}
	for p, body := range map[string]string{"tracked": "child\nmore\n", "other": "child other\n"} {
		if err := os.WriteFile(path.Join(m.CWD, p), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	code, out, stderr := runCLI(t, e, "await", "task", "--json")
	r := delegateCLIResult(t, out)
	if code != 0 || len(r.Results) != 1 || r.Results[0].Facts.Git == nil {
		t.Fatalf("await code=%d stderr=%s", code, stderr)
	}
	code, out, stderr = runCLI(t, e, "show", "task", "--json")
	var env proto.DelegationEnvelope
	if code != 0 || json.Unmarshal([]byte(out), &env) != nil || env.Facts.Git == nil || env.Facts.Git.Partial {
		t.Fatalf("show code=%d stderr=%s", code, stderr)
	}
	seen := map[string]proto.DelegationChange{}
	for _, c := range env.Facts.Git.Changed {
		seen[c.Path] = c
	}
	tracked, ok := seen["tracked"]
	if !ok || tracked.Added != nil || tracked.Deleted != nil {
		t.Fatal("show counted check changes as child changes")
	}
	other, ok := seen["other"]
	if !ok || other.Added == nil || other.Deleted == nil || *other.Added != 1 || *other.Deleted != 1 {
		t.Fatal("unchanged end content lost its counts")
	}
}

func TestDelegateFixLeasedIncidentalSkipsChecks(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	a, b := delegateCLIMeta(e, 410, "a"), delegateCLIMeta(e, 411, "b")
	b.Checks = []string{"printf run >> incidental-runs"}
	delegateCLIWriteMeta(t, e, a, "STATUS: done\nA.")
	delegateCLIWriteMeta(t, e, b, "STATUS: done\nB.")
	dirB, _ := spawnPath(e, b.ID)
	lease, ok := delegation.TryLease(path.Join(dirB, proto.SpawnMetaFile))
	if !ok {
		t.Fatal("could not lease incidental result")
	}
	defer lease.Release()
	code, out, stderr := runCLI(t, e, "await", "a", "--timeout", "0", "--json")
	r := delegateCLIResult(t, out)
	if code != 0 || len(r.Results) != 1 || r.Results[0].Name != "a" {
		t.Fatalf("leased result: code=%d stderr=%s results=%+v", code, stderr, r)
	}
	if _, err := os.Stat(path.Join(e.getwd(), "incidental-runs")); !os.IsNotExist(err) {
		t.Fatal("ran another waiter's checks")
	}
	if _, err := os.Stat(path.Join(dirB, proto.SpawnChecksFile)); !os.IsNotExist(err) {
		t.Fatal("prepared another waiter's checks cache")
	}
	if _, err := os.Stat(path.Join(dirB, proto.SpawnEndFile)); !os.IsNotExist(err) {
		t.Fatal("collected another waiter's envelope")
	}
	if delegation.Claimed(dirB) {
		t.Fatal("announced leased incidental result")
	}
}

func TestDelegateFixCloseFailureRechecksIdentity(t *testing.T) {
	for _, scenario := range []string{"gone", "reused", "present", "lookup-failed"} {
		for _, byID := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-id=%v", scenario, byID), func(t *testing.T) {
				e := delegateCLIEnv(t)
				m := delegateCLIMeta(e, 412, "task")
				delegateCLIWriteMeta(t, e, m, "")
				dir := t.TempDir()
				tool, attempted := path.Join(dir, "tmux"), path.Join(dir, "attempted")
				epoch := e.now().Unix()
				script := fmt.Sprintf(`#!/bin/sh
while [ "$#" -gt 0 ]; do
 case "$1" in
 list-sessions)
  shift; shift; fmt="$1"; sep=${fmt#*\}}; sep=${sep%%%%\#*}
  current=%d
  if [ -f '%s' ]; then
   case '%s' in
    gone) exit 0;;
    reused) current=%d;;
    lookup-failed) printf 'permission denied\n' >&2; exit 1;;
   esac
  fi
  printf '$417%%s%%s%%s/tmp/private%%s\n' "$sep" "$current" "$sep" "$sep"
  exit 0;;
 if-shell) printf attempted > '%s'; exit 1;;
 esac
 shift
done
exit 1
`, epoch, attempted, scenario, epoch+1, attempted)
				if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				e.LookPath = func(string) (string, error) { return tool, nil }
				target := m.Name
				if byID {
					target = m.ID
				}
				code, out, stderr := runCLI(t, e, "close", target)
				want := 3
				if scenario == "gone" || scenario == "reused" {
					want = 1
					if byID {
						want = 6
					}
				}
				if code != want || out != "" {
					t.Fatalf("close failure: code=%d want=%d stdout=%q stderr=%s", code, want, out, stderr)
				}
				if _, err := os.Stat(attempted); err != nil {
					t.Fatal("conditional close was not attempted")
				}
				if want == 3 && !strings.Contains(stderr, "outside the sandbox") {
					t.Fatal("lost close failure guidance")
				}
				if want != 3 && strings.Contains(stderr, "outside the sandbox") {
					t.Fatal("missing identity misreported as sandbox failure")
				}
			})
		}
	}
}

func delegateFixWaitText(t *testing.T, buffer *lockedBuffer, text string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if strings.Contains(buffer.String(), text) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("live progress did not appear before completion")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDelegateFixSpawnJoinPrefixRedactsToken(t *testing.T) {
	for _, scenario := range []string{"error", "hello-error", "pending", "pending-json"} {
		t.Run(scenario, func(t *testing.T) {
			e := delegateCLIEnv(t)
			var token string
			ready := make(chan struct{})
			opts := fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				<-ready
				if strings.HasPrefix(scenario, "pending") {
					return proto.PendingResult{Pending: true, RequestID: "rq_" + token}, nil
				}
				return nil, proto.Errorf(proto.CodeInternalError, "terminal error %s", token)
			}}
			if scenario == "hello-error" {
				opts.hello = func(_ context.Context, _ *proto.Request, _ proto.HelloParams) (any, error) {
					<-ready
					return nil, proto.Errorf(proto.CodeInternalError, "hello error %s", token)
				}
			}
			terminal := newFakeTerminal(t, opts)
			token = terminal.token
			e = delegateCLITerminalEnv(e, terminal)
			close(ready)
			args := []string{"spawn", proto.AgentCodex, "--preset", "exec", "--prompt", "task", "--join"}
			if scenario == "pending-json" {
				args = append(args, "--json")
			}
			code, out, stderr := runCLI(t, e, args...)
			if strings.Contains(out, token) || strings.Contains(stderr, token) {
				t.Fatal("spawn --join prefix leaked token")
			}
			want := 1
			if strings.HasPrefix(scenario, "pending") {
				want = 5
			}
			if code != want || !strings.Contains(out+stderr, "[redacted]") {
				t.Fatalf("prefix redaction missing (code %d, want %d)", code, want)
			}
			if scenario == "pending-json" {
				var value any
				if json.Unmarshal([]byte(out), &value) != nil {
					t.Fatal("pending JSON was corrupted")
				}
			}
		})
	}
}

func TestDelegateFixSpawnJoinProgressIsLiveAndRedacted(t *testing.T) {
	e := delegateCLIEnv(t)
	var m proto.SpawnMeta
	var token string
	ready := make(chan struct{})
	terminal := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		<-ready
		if req.Method != proto.MethodAgentSpawn {
			t.Error("unexpected method")
		}
		delegateCLIWriteMeta(t, e, m, "")
		return proto.AgentSpawnResult{Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: "ph-" + token, Mode: m.Mode}}}, nil
	}})
	token = terminal.token
	e = delegateCLITerminalEnv(e, terminal)
	m = delegateCLIMeta(e, 413, "task")
	m.Round = 0
	close(ready)
	var out, stderr lockedBuffer
	done := make(chan int, 1)
	go func() {
		done <- Run(e, []string{"spawn", proto.AgentCodex, "--preset", "exec", "--prompt", "task", "--join"}, &out, &stderr)
	}()
	finished := false
	finish := func() {
		root, err := spawnDirectory(e, m.ID)
		if err != nil {
			t.Error(err)
			return
		}
		defer root.Close()
		if err := spawnAtomic(root, proto.SpawnResultFile, []byte("final reply\n")); err != nil {
			t.Error(err)
		}
		if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{Code: 0}); err != nil {
			t.Error(err)
		}
	}
	defer func() {
		if !finished {
			finish()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("spawn join did not stop")
			}
		}
	}()
	delegateFixWaitText(t, &stderr, "(session ph-[redacted]); if this command is killed")
	if strings.Contains(stderr.String(), token) {
		t.Fatal("spawned session leaked token")
	}
	select {
	case <-done:
		finished = true
		t.Fatal("spawn --join ended before its result existed")
	default:
	}
	finish()
	select {
	case code := <-done:
		finished = true
		if code != 0 || out.String() != "final reply\n" || strings.Contains(stderr.String(), token) {
			t.Fatal("spawn join result or redaction changed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("spawn join did not collect its result")
	}
}

func TestDelegateFixJoinWaitingProgressIsLive(t *testing.T) {
	for _, scenario := range []string{"approval", "restricted"} {
		t.Run(scenario, func(t *testing.T) {
			e, root, m, _ := spawnFixture(t)
			spawnStarted(t, e, root)
			finish := func() {
				if err := spawnAtomic(root, proto.SpawnResultFile, []byte("final reply\n")); err != nil {
					t.Error(err)
				}
				if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{Code: 0}); err != nil {
					t.Error(err)
				}
			}
			wanted := "cannot inspect the child process here"
			if scenario == "approval" {
				m.Mode = proto.SpawnModeTUI
				if err := spawnWriteJSON(root, proto.SpawnMetaFile, m); err != nil {
					t.Fatal(err)
				}
				spawnFakeStat(t, e, 43, 42, "S", "101")
				spawnFakeChildren(t, e, "43")
				transcript := path.Join(e.getenv("HOME"), "transcript")
				for _, ev := range []proto.SpawnEvent{
					{E: "dd01", At: e.now().Add(-10 * time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, Phase: proto.SpawnPhaseStart, State: proto.SpawnStateRunning, SessionID: "agent-session", TurnID: "turn-1", Transcript: transcript},
					{E: "dd02", At: e.now().Add(-5 * time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, State: proto.SpawnStateWaiting, SessionID: "agent-session", TurnID: "turn-1", Transcript: transcript},
				} {
					if err := spawnAppend(root, ev); err != nil {
						t.Fatal(err)
					}
				}
				finish = func() {
					if ok, _ := spawnHookReply(root, "dd03", "final reply\n"); !ok {
						t.Error("could not write reply")
					}
					if err := spawnAppend(root, proto.SpawnEvent{E: "dd03", At: e.now().Add(-2 * time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, State: proto.SpawnStateIdle, SessionID: "agent-session", TurnID: "turn-1", Transcript: transcript, TurnEnd: true, Reply: true}); err != nil {
						t.Error(err)
					}
				}
				wanted = "approval; ask the user to check the child pane"
			} else {
				e.ProcRoot = ""
			}
			var out, stderr lockedBuffer
			done := make(chan int, 1)
			go func() { done <- Run(e, []string{"join", m.ID}, &out, &stderr) }()
			finished := false
			defer func() {
				if !finished {
					finish()
					select {
					case <-done:
					case <-time.After(3 * time.Second):
						t.Error("join did not stop")
					}
				}
			}()
			delegateFixWaitText(t, &stderr, wanted)
			select {
			case <-done:
				finished = true
				t.Fatal("join exited before the final reply")
			default:
			}
			finish()
			select {
			case code := <-done:
				finished = true
				if code != 0 || out.String() != "final reply\n" {
					t.Fatal("join result changed")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("join did not collect final reply")
			}
		})
	}
}
