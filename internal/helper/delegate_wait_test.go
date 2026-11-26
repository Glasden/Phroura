package helper

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestDelegateCLIAwaitConcurrentAndExplicit(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 201, "task")
	delegateCLIWriteMeta(t, e, m, "STATUS: done\nDone.\n\nDetails.")
	outputs := make(chan string, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, out, stderr := runCLI(t, e, "await", "--json")
			if code != 0 {
				t.Errorf("%d %s %s", code, out, stderr)
			}
			outputs <- out
		}()
	}
	wg.Wait()
	close(outputs)
	count := 0
	for out := range outputs {
		r := delegateCLIResult(t, out)
		count += len(r.Results)
	}
	if count != 1 {
		t.Fatalf("concurrent reports=%d", count)
	}
	code, out, stderr := runCLI(t, e, "await", "task", "--json")
	r := delegateCLIResult(t, out)
	if code != 0 || len(r.Results) != 1 || r.Results[0].Claim.Reply != "" {
		t.Fatalf("explicit: %d %s %s", code, out, stderr)
	}
}

func TestDelegateCLIAwaitIncidentalLease(t *testing.T) {
	delegateCLIFast(t)
	for _, held := range []bool{false, true} {
		t.Run(map[bool]string{true: "held", false: "free"}[held], func(t *testing.T) {
			e := delegateCLIEnv(t)
			a := delegateCLIMeta(e, 202, "a")
			b := delegateCLIMeta(e, 203, "b")
			delegateCLIWriteMeta(t, e, a, "STATUS: done\nA.")
			delegateCLIWriteMeta(t, e, b, "STATUS: done\nB.")
			if held {
				dir, _ := spawnPath(e, b.ID)
				lease, ok := delegation.TryLease(path.Join(dir, proto.SpawnMetaFile))
				if !ok {
					t.Fatal("lease")
				}
				defer lease.Release()
			}
			code, out, stderr := runCLI(t, e, "await", "a", "--json")
			r := delegateCLIResult(t, out)
			want := 2
			if held {
				want = 1
			}
			if code != 0 || len(r.Results) != want {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			dir, _ := spawnPath(e, b.ID)
			if delegation.Claimed(dir) == held {
				t.Fatal("incidental claim disagrees with lease")
			}
		})
	}
}

func TestDelegateCLIAwaitTimeoutAndMissing(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 204, "working")
	delegateCLIWriteMeta(t, e, m, "")
	for _, seconds := range []string{"0", "1"} {
		start := time.Now()
		code, out, stderr := runCLI(t, e, "await", "working", "--timeout", seconds)
		if code != 5 || out != "still working: working\nnext: phroura await working\n" {
			t.Fatalf("%d %s %s", code, out, stderr)
		}
		if seconds == "0" && time.Since(start) > 300*time.Millisecond {
			t.Fatal("timeout 0 blocked")
		}
	}
	if code, _, _ := runCLI(t, e, "await", "absent", "--timeout", "0"); code != 1 {
		t.Fatalf("missing=%d", code)
	}
	empty := delegateCLIEnv(t)
	code, out, stderr := runCLI(t, empty, "await")
	if code != 0 || out != "still working: none\nnext: phroura show\n" {
		t.Fatalf("empty: %d %s %s", code, out, stderr)
	}
}

func TestDelegateCLINeedsUserOncePerBlock(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 205, "blocked")
	m.Mode = proto.SpawnModeTUI
	delegateCLIWriteMeta(t, e, m, "")
	root, _ := spawnDirectory(e, m.ID)
	defer root.Close()
	spawnStarted(t, e, root)
	spawnFakeStat(t, e, 43, 42, "S", "101")
	spawnFakeChildren(t, e, "43")
	session := "agent-session"
	transcript := path.Join(e.getwd(), "transcript")
	if err := spawnAppend(root, proto.SpawnEvent{E: "aaaa", At: e.now().Add(-110 * time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, Phase: proto.SpawnPhaseStart, State: proto.SpawnStateRunning, SessionID: session, TurnID: "turn-1", Transcript: transcript}); err != nil {
		t.Fatal(err)
	}
	waiting := func(at time.Time) {
		t.Helper()
		if err := spawnAppend(root, proto.SpawnEvent{E: "bbbb", At: at.Format(time.RFC3339Nano), Via: proto.SpawnViaHook, State: proto.SpawnStateWaiting, SessionID: session, TurnID: "turn-1", Transcript: transcript}); err != nil {
			t.Fatal(err)
		}
	}
	waiting(e.now().Add(-90 * time.Second))
	code, out, stderr := runCLI(t, e, "await", "blocked", "--timeout", "0", "--json")
	r := delegateCLIResult(t, out)
	if code != 0 || len(r.Results) != 1 || r.Results[0].Verdict != proto.VerdictNeedsUser || r.Results[0].Delegate.Session != "ph-blocked" || strings.Join(r.Next, " ") != "phroura await blocked" {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	code, out, stderr = runCLI(t, e, "await", "blocked", "--timeout", "0", "--json")
	r = delegateCLIResult(t, out)
	if code != 5 || len(r.Results) != 0 {
		t.Fatalf("same block: %d %s %s", code, out, stderr)
	}
	if err := spawnAppend(root, proto.SpawnEvent{E: "cccc", At: e.now().Add(-80 * time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, State: proto.SpawnStateRunning, SessionID: session, TurnID: "turn-1", Transcript: transcript}); err != nil {
		t.Fatal(err)
	}
	waiting(e.now().Add(-70 * time.Second))
	code, out, stderr = runCLI(t, e, "await", "blocked", "--timeout", "0", "--json")
	r = delegateCLIResult(t, out)
	if code != 0 || len(r.Results) != 1 {
		t.Fatalf("new block: %d %s %s", code, out, stderr)
	}
}

func TestDelegateCLICheckOnceVerdictsAndLateEnd(t *testing.T) {
	delegateCLIFast(t)
	for _, scenario := range []string{"done", "unmet", "claimed", "no-check"} {
		t.Run(scenario, func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 206, "checked")
			if scenario != "claimed" {
				m.Checks = []string{"printf run >> checks-ran"}
				if scenario == "unmet" {
					m.Checks = append(m.Checks, "printf failure; exit 1")
				}
			}
			delegateCLIWriteMeta(t, e, m, "STATUS: done\nChild report.")
			args := []string{"await", "checked", "--json"}
			if scenario == "no-check" {
				args = append(args, "--no-check")
			}
			for i := 0; i < 2; i++ {
				code, out, stderr := runCLI(t, e, args...)
				r := delegateCLIResult(t, out)
				want := scenario
				if scenario == "no-check" {
					want = proto.VerdictClaimed
				}
				if code != 0 || len(r.Results) != 1 || r.Results[0].Verdict != want || r.Results[0].Claim.Reply != "" {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
				if scenario == "no-check" && r.Results[0].Facts.Checks != nil {
					t.Fatal("no-check exposed old checks")
				}
			}
			root, _ := spawnDirectory(e, m.ID)
			defer root.Close()
			var end proto.FactsSnapshot
			if !delegateReadJSON(root, proto.SpawnEndFile, &end) || !end.Late {
				t.Fatal("CLI did not publish late end")
			}
			checks := delegateStoredChecks(root)
			if scenario == "no-check" {
				if checks != nil {
					t.Fatal("no-check wrote checks file")
				}
			} else if checks == nil {
				t.Fatal("checks not persisted")
			}
			data, err := os.ReadFile(path.Join(m.CWD, "checks-ran"))
			if scenario == "done" || scenario == "unmet" {
				if err != nil || string(data) != "run" {
					t.Fatalf("ran more than once: %q %v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("unexpected check run")
			}
		})
	}
}

func TestDelegateCLICheckConcurrentOnce(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 207, "checked")
	m.Checks = []string{"sleep 0.05; printf run >> checks-ran"}
	delegateCLIWriteMeta(t, e, m, "STATUS: done\nReady.")
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, out, stderr := runCLI(t, e, "await", "checked", "--json")
			if code != 0 || len(delegateCLIResult(t, out).Results) != 1 {
				t.Errorf("%d %s %s", code, out, stderr)
			}
		}()
	}
	wg.Wait()
	data, err := os.ReadFile(path.Join(m.CWD, "checks-ran"))
	if err != nil || string(data) != "run" {
		t.Fatalf("concurrent check runs: %q %v", data, err)
	}
}

func TestDelegateCLIEndPrecedesChecksAndSharedFacts(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	e.LookPath = exec.LookPath
	delegationTestRepo(t, e.getwd())
	m := delegateCLIMeta(e, 208, "facts")
	m.Checks = []string{"printf check > check-output"}
	m.Writes = []string{"dirty.txt"}
	delegateCLIWriteMeta(t, e, m, "STATUS: done\nUpdated.")
	root, _ := spawnDirectory(e, m.ID)
	defer root.Close()
	base := delegationGit(e).Snapshot(context.Background(), m.CWD, e.now())
	if err := spawnWriteJSON(root, proto.SpawnBaseFile, base); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(m.CWD, "child.txt"), []byte("child\n"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := runCLI(t, e, "await", "facts", "--json")
	r := delegateCLIResult(t, out)
	if code != 0 || len(r.Results) != 1 || r.Results[0].Facts.Git == nil {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	g := r.Results[0].Facts.Git
	if !g.Shared || !g.Late || len(g.Changed) != 1 || g.Changed[0].Path != "child.txt" || len(g.OutsideWrites) != 1 {
		t.Fatalf("facts=%+v", g)
	}
	var end proto.FactsSnapshot
	if !delegateReadJSON(root, proto.SpawnEndFile, &end) || end.Dirty["check-output"] != "" {
		t.Fatalf("check contaminated end=%+v", end)
	}
}

func TestDelegateCLIShowRosterReportAndTurns(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 209, "task")
	m.Checks = []string{"touch should-not-run"}
	reply := "STATUS: done\nSummary.\n\nFull raw report.\n"
	delegateCLIWriteMeta(t, e, m, reply)
	code, out, stderr := runCLI(t, e, "show")
	if code != 0 || !strings.Contains(out, "task round 1 claimed codex/impl ph-task unread") {
		t.Fatalf("roster: %d %s %s", code, out, stderr)
	}
	code, out, stderr = runCLI(t, e, "show", "--json")
	var roster proto.DelegationRoster
	if code != 0 || json.Unmarshal([]byte(out), &roster) != nil || len(roster.Delegations) != 1 || roster.Delegations[0].Claim.Reply != "" {
		t.Fatalf("roster JSON: %d %s %s", code, out, stderr)
	}
	code, out, stderr = runCLI(t, e, "show", "task", "--json")
	var env proto.DelegationEnvelope
	if code != 0 || json.Unmarshal([]byte(out), &env) != nil || env.Claim.Reply != reply || env.Facts.Checks != nil {
		t.Fatalf("show JSON: %d %s %s", code, out, stderr)
	}
	code, out, stderr = runCLI(t, e, "show", "task")
	if code != 0 || !strings.Contains(out, "\n\n"+reply) || !strings.Contains(out, "claim (untrusted): Summary.") {
		t.Fatalf("show report: %d %s %s", code, out, stderr)
	}
	dir, _ := spawnPath(e, m.ID)
	if delegation.Claimed(dir) {
		t.Fatal("show announced result")
	}
	if _, err := os.Stat(path.Join(m.CWD, "should-not-run")); !os.IsNotExist(err) {
		t.Fatal("show ran a check")
	}
	if code, _, _ := runCLI(t, e, "show", "task", "--turn", "2"); code != 2 {
		t.Fatalf("exec turn=%d", code)
	}
	if code, _, _ := runCLI(t, e, "show", "missing"); code != 1 {
		t.Fatalf("missing show=%d", code)
	}
}

func TestDelegateCLICurrentRoundUsesCreated(t *testing.T) {
	e := delegateCLIEnv(t)
	old := delegateCLIMeta(e, 210, "task")
	old.Round = 8
	old.Created = e.now().Add(-time.Hour).Format(time.RFC3339Nano)
	delegateCLIWriteMeta(t, e, old, "STATUS: done\nOld.")
	current := delegateCLIMeta(e, 211, "task")
	current.Round = 1
	delegateCLIWriteMeta(t, e, current, "STATUS: done\nNew.")
	got := delegationCurrent(e)["task"]
	if got.ID != current.ID {
		t.Fatalf("selected old high round %+v", got)
	}
	current.Round = 2
	current.ID = "sp_00000000000000d4"
	delegateCLIWriteMeta(t, e, current, "STATUS: done\nTie.")
	if got := delegationCurrent(e)["task"]; got.ID != current.ID {
		t.Fatalf("round tie=%+v", got)
	}
}

func TestDelegateCLICloseNamesAndParent(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	a := delegateCLIMeta(e, 212, "a")
	b := delegateCLIMeta(e, 213, "b")
	delegateCLIWriteMeta(t, e, a, "")
	delegateCLIWriteMeta(t, e, b, "")
	toolDir := t.TempDir()
	tool := path.Join(toolDir, "tmux")
	marker := path.Join(toolDir, "kills")
	// Echo the caller's dynamic -F separator exactly, as a real tmux server does.
	script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 case "$1" in
 list-sessions)
  shift; shift; fmt="$1"; sep=${fmt#*\}}; sep=${sep%%\#*}
  for id in 217 218; do
   [ -e '` + toolDir + `'/closed-$id ] || printf '$%s%s1772575200%s/tmp/private%s\n' "$id" "$sep" "$sep" "$sep"
  done
  exit 0;;
 if-shell) printf 'kill\n' >> '` + marker + `'; : > '` + toolDir + `'/closed-"${4#\$}"; exit 0;;
 esac
 shift
done
exit 1
`
	// The fixture's timestamp is 2026-11-04T10:00:00Z, supplied below numerically.
	epoch := e.now().Unix()
	script = strings.ReplaceAll(script, "1772575200", fmt.Sprint(epoch))
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	e.LookPath = func(string) (string, error) { return tool, nil }
	code, out, stderr := runCLI(t, e, "close", "a", b.ID)
	if code != 0 {
		t.Fatalf("close: %d %s %s", code, out, stderr)
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "kill\nkill\n" {
		t.Fatalf("kills=%q err=%v", data, err)
	}
	for _, target := range []string{"absent", "sp_ffffffffffffffff"} {
		code, _, _ := runCLI(t, e, "close", target)
		want := 0
		if proto.ValidSpawnID(target) {
			want = 6
		}
		if code != want {
			t.Errorf("%s=%d want%d", target, code, want)
		}
	}
	old := e.Getenv
	e.Getenv = func(key string) string {
		if key == "TMUX" {
			return "/tmp/private,10,99"
		}
		return old(key)
	}
	for _, tt := range []struct {
		target string
		want   int
	}{{"a", 1}, {a.ID, 6}} {
		code, _, _ := runCLI(t, e, "close", tt.target)
		if code != tt.want {
			t.Errorf("other parent %s=%d", tt.target, code)
		}
	}
	data, _ = os.ReadFile(marker)
	if string(data) != "kill\nkill\n" {
		t.Fatal("closed another parent's session")
	}
}

func TestDelegateCLIShowTUILaterTurn(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 214, "turns")
	m.Mode = proto.SpawnModeTUI
	delegateCLIWriteMeta(t, e, m, "")
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	transcript := path.Join(e.getwd(), "transcript")
	for i := 1; i <= 2; i++ {
		at := e.now().Add(time.Duration(-30+i*5) * time.Second)
		turn := fmt.Sprintf("turn-%d", i)
		event := fmt.Sprintf("%032x", i)
		if err := spawnAppend(root, proto.SpawnEvent{E: event, At: at.Format(time.RFC3339Nano), Via: proto.SpawnViaHook, Phase: proto.SpawnPhaseStart, State: proto.SpawnStateRunning, SessionID: "agent-session", TurnID: turn, Transcript: transcript}); err != nil {
			t.Fatal(err)
		}
		event = fmt.Sprintf("%032x", i+10)
		if ok, _ := spawnHookReply(root, event, fmt.Sprintf("STATUS: done\nTurn %d.\n", i)); !ok {
			t.Fatal("reply")
		}
		if err := spawnAppend(root, proto.SpawnEvent{E: event, At: at.Add(time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, State: proto.SpawnStateIdle, SessionID: "agent-session", TurnID: turn, Transcript: transcript, TurnEnd: true, Reply: true}); err != nil {
			t.Fatal(err)
		}
	}
	code, out, stderr := runCLI(t, e, "show", "turns", "--json")
	var env proto.DelegationEnvelope
	if code != 0 || json.Unmarshal([]byte(out), &env) != nil || env.Facts.UserTurns != 1 || !strings.Contains(env.Claim.Reply, "Turn 1.") {
		t.Fatalf("first: %d %s %s", code, out, stderr)
	}
	code, out, stderr = runCLI(t, e, "show", "turns", "--turn", "2", "--json")
	var turn proto.SpawnJoinResult
	if code != 0 || json.Unmarshal([]byte(out), &turn) != nil || turn.Turn != 2 || !strings.Contains(turn.Reply, "Turn 2.") {
		t.Fatalf("second: %d %s %s", code, out, stderr)
	}
}

func TestDelegateCLISendScopeAndPresetValidation(t *testing.T) {
	delegateCLIFast(t)
	for _, scenario := range []string{"replace", "header-name", "header-cwd", "header-preset", "deleted"} {
		t.Run(scenario, func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 215, "task")
			m.Writes = []string{"old/"}
			m.Checks = []string{"false"}
			delegateCLIWriteMeta(t, e, m, "STATUS: done\nReady.")
			text := "writes: new/**\ncheck: echo header\n---\nContinue."
			switch scenario {
			case "header-name":
				text = "name: renamed\n---\nContinue."
			case "header-cwd":
				text = "cwd: /other\n---\nContinue."
			case "header-preset":
				text = "preset: other\n---\nContinue."
			}
			var calls atomic.Int32
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				calls.Add(1)
				if scenario == "deleted" {
					return nil, proto.Errorf(proto.CodeNotFound, "preset gone")
				}
				var p proto.AgentSpawnParams
				_ = req.Decode(&p)
				if len(p.Children) != 1 || len(p.Children[0].Writes) != 1 || p.Children[0].Writes[0] != "flag/**" || len(p.Children[0].Checks) != 2 || p.Children[0].Checks[1] != "echo second" {
					t.Errorf("replacement=%+v", p)
				}
				return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: "sp_00000000000000d8", Name: "task", Session: "ph-next", Mode: "exec"}}}, nil
			}})
			file := delegateCLIBrief(t, e, "send.md", text)
			e = delegateCLITerminalEnv(e, term)
			code, out, stderr := runCLI(t, e, "send", "task", file, "--writes", "flag/**", "--check", "true", "--check", "echo second")
			if strings.HasPrefix(scenario, "header-") {
				if code != 2 || calls.Load() != 0 {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
			} else if scenario == "deleted" {
				if code != 1 || !strings.Contains(out, "next: phroura presets") {
					t.Fatalf("%d %s %s", code, out, stderr)
				}
			} else if code != 0 || calls.Load() != 1 {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
		})
	}
}

func TestDelegateCLIBatchOrderUsesTime(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	a, b := delegateCLIMeta(e, 302, "a"), delegateCLIMeta(e, 303, "b")
	for _, m := range []proto.SpawnMeta{a, b} {
		delegateCLIWriteMeta(t, e, m, "STATUS: done\nReady.")
		root, _ := spawnDirectory(e, m.ID)
		at := e.now()
		if m.Name == "a" {
			at = at.Add(100 * time.Millisecond)
		}
		if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: at.Format(time.RFC3339Nano), Error: "git is unavailable"}); err != nil {
			t.Fatal(err)
		}
		root.Close()
	}
	code, out, stderr := runCLI(t, e, "await", "--timeout", "0", "--json")
	r := delegateCLIResult(t, out)
	if code != 0 || len(r.Results) != 2 || r.Results[0].Name != "b" || r.Results[1].Name != "a" {
		t.Fatalf("time order: %d %s %s", code, out, stderr)
	}
}

func TestDelegateCLIBatchCollectsNearbyResults(t *testing.T) {
	delegateCLIFast(t)
	delegateBatchWindow = 80 * time.Millisecond
	e := delegateCLIEnv(t)
	a, b := delegateCLIMeta(e, 304, "a"), delegateCLIMeta(e, 305, "b")
	delegateCLIWriteMeta(t, e, a, "STATUS: done\nA.")
	delegateCLIWriteMeta(t, e, b, "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(20 * time.Millisecond)
		root, err := spawnDirectory(e, b.ID)
		if err != nil {
			t.Error(err)
			return
		}
		defer root.Close()
		if err := spawnAtomic(root, proto.SpawnResultFile, []byte("STATUS: done\nB.")); err != nil {
			t.Error(err)
		}
		if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{Code: 0}); err != nil {
			t.Error(err)
		}
	}()
	start := time.Now()
	code, out, stderr := runCLI(t, e, "await", "--json")
	<-done
	r := delegateCLIResult(t, out)
	if code != 0 || len(r.Results) != 2 || time.Since(start) < delegateBatchWindow {
		t.Fatalf("batch: %d %s %s elapsed=%v", code, out, stderr, time.Since(start))
	}
}
