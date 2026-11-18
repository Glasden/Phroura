package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestDelegateL5PendingApproval(t *testing.T) {
	for _, command := range []string{"delegate", "send"} {
		for _, notification := range []string{"none", "with-id", "without-id"} {
			t.Run(command+"/"+notification, func(t *testing.T) {
				e := delegateCLIEnv(t)
				old := delegateCLIMeta(e, 501, "first")
				if command == "send" {
					delegateCLIWriteMeta(t, e, old, "STATUS: done\nReady.")
				}
				term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
					if req.Method == proto.MethodAgentPresets {
						// A different method's notification must not produce spawn progress.
						req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: "rq_other", Method: req.Method})
						return delegateCLIPresets(), nil
					}
					if req.Method != proto.MethodAgentSpawn {
						t.Errorf("unexpected method %s", req.Method)
					}
					if notification != "none" {
						id := ""
						if notification == "with-id" {
							id = "rq_card"
						}
						req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: id, Method: req.Method, Kind: "confirm"})
					}
					return proto.PendingResult{Pending: true, RequestID: "rq_card"}, nil
				}})
				e = delegateCLITerminalEnv(e, term)
				var args []string
				if command == "delegate" {
					a := delegateCLIBrief(t, e, "first.md", "preset: impl\nname: first\n---\nTask.")
					b := delegateCLIBrief(t, e, "second.md", "preset: impl\nname: second\n---\nTask.")
					args = []string{"delegate", a, b}
				} else {
					file := delegateCLIBrief(t, e, "send.md", "---\nContinue.")
					args = []string{"send", "first", file}
				}
				code, out, stderr := runCLI(t, e, args...)
				want := ""
				if notification != "none" {
					suffix := "\n"
					if notification == "with-id" {
						suffix = "; if this command is killed: phroura wait rq_card\n"
					}
					want = "phroura: first: waiting for the user's approval (codex/impl)" + suffix
					if command == "delegate" {
						want += "phroura: second: waiting for the user's approval (codex/impl)" + suffix
					}
				}
				if code != 5 || stderr != want || !strings.Contains(out, "next: phroura wait rq_card") {
					t.Fatalf("code=%d out=%q stderr=%q want=%q", code, out, stderr, want)
				}
			})
		}
	}
}

func TestDelegateL5PendingProgressImmediateAndRedacted(t *testing.T) {
	e := delegateCLIEnv(t)
	notified, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		if req.Method == proto.MethodAgentPresets {
			return delegateCLIPresets(), nil
		}
		req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: "rq_card", Method: req.Method, Kind: "confirm"})
		close(notified)
		<-release
		return proto.PendingResult{Pending: true, RequestID: "rq_card"}, nil
	}})
	e = delegateCLITerminalEnv(e, term)
	file := delegateCLIBrief(t, e, "brief.md", "preset: impl\nname: first\n---\nTask.")
	// Token replacement also applies to progress sent directly from onNotify.
	// A substring of a valid delegation name exercises redaction without putting
	// an invalid random token in a name.
	if err := os.WriteFile(tokenPath(term.sock), []byte("first\n"), 0600); err != nil {
		t.Fatal(err)
	}
	term.opts.hello = func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
		return proto.HelloResult{Protocol: proto.Version}, nil
	}
	var stderr lockedBuffer
	done := make(chan int, 1)
	go func() { done <- Run(e, []string{"delegate", file}, io.Discard, &stderr) }()
	select {
	case <-notified:
	case code := <-done:
		t.Fatalf("returned before pending: %d %q", code, stderr.String())
	case <-time.After(3 * time.Second):
		t.Fatal("no pending notification")
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(stderr.String(), "[redacted]: waiting for the user's approval") {
		if time.Now().After(deadline) {
			t.Fatalf("progress not flushed while waiting: %q", stderr.String())
		}
		time.Sleep(time.Millisecond)
	}
	if strings.Contains(stderr.String(), "first") || strings.Contains(stderr.String(), "waiting for user (") {
		t.Fatal("pending progress leaked token or used generic message")
	}
	// Release and join before fakeTerminal cleanup.
	release <- struct{}{}
	select {
	case code := <-done:
		if code != 5 {
			t.Fatalf("code=%d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CLI did not finish")
	}
}

func TestDelegateL5CommandHelp(t *testing.T) {
	seen := map[string]bool{}
	for command, terms := range map[string][]string{
		"delegate": {"Brief:", "headers", "--preset", "--writes", "--check", "--cwd", "--wait", "--timeout", "--no-check", "--json"},
		"send":     {"same agent conversation", "--changes", "inherited", "--wait", "--timeout", "--no-check", "--json"},
		"await":    {"--recheck", "--no-check", "--timeout", "--json", "offline"},
		"show":     {"without blocking, claiming results or running checks", "--turn N", "--json", "offline"},
	} {
		code, out, stderr := runCLI(t, testEnv(nil), command, "--help")
		_, body, _ := strings.Cut(out, "\n")
		description, _, hasExit := strings.Cut(body, "Exit codes:")
		if code != 0 || stderr != "" || !hasExit || !strings.HasSuffix(out, delegationExitHelp) || seen[description] {
			t.Fatalf("%s help: %d %q %q", command, code, out, stderr)
		}
		seen[description] = true
		lines := strings.Split(strings.TrimSpace(description), "\n")
		if len(lines) < 4 || len(lines) > 10 {
			t.Errorf("%s has %d description lines", command, len(lines))
		}
		for _, line := range strings.Split(body, "\n") {
			if len(line) > 80 {
				t.Errorf("%s help line exceeds 80 columns: %q", command, line)
			}
		}
		for _, term := range terms {
			if !strings.Contains(out, term) {
				t.Errorf("%s help missing %q", command, term)
			}
		}
	}
}

func TestDelegateL5NextJSONDeduplicates(t *testing.T) {
	var out bytes.Buffer
	c := &cli{stdout: &out}
	env := proto.DelegationEnvelope{Name: "task", Verdict: proto.VerdictUnmet}
	env.Next = delegation.Next(env)
	c.printDelegationResults([]proto.DelegationEnvelope{env, env}, nil, nil, true)
	r := delegateCLIResult(t, out.String())
	want := []string{"phroura send task <brief>", "phroura await task --recheck", "phroura close task"}
	if !reflect.DeepEqual(r.Next, want) || !reflect.DeepEqual(r.Results[0].Next, want) {
		t.Fatalf("next=%v results=%+v", r.Next, r.Results)
	}
	out.Reset()
	c.printDelegationResults([]proto.DelegationEnvelope{env, env}, nil, nil, false)
	for _, next := range want {
		if strings.Count(out.String(), "next: "+next+"\n") != 1 {
			t.Fatalf("next choice not printed once: %q", out.String())
		}
	}
	if strings.Contains(out.String(), "|") {
		t.Fatalf("pipe in next: %q", out.String())
	}
}

func delegateL5Cache(t *testing.T, e Env, m proto.SpawnMeta, exit int) {
	t.Helper()
	dir, _ := spawnPath(e, m.ID)
	data, _ := json.Marshal(proto.ChecksFile{At: e.now().Format(time.RFC3339Nano), Results: []proto.CheckResult{{Cmd: m.Checks[0], Exit: exit}}})
	if ok, err := delegation.WriteOnce(dir, proto.SpawnChecksFile, data); err != nil || !ok {
		t.Fatalf("cache: %v %v", ok, err)
	}
}

func TestAwaitRecheckReplacesChecksAndVerdict(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 502, "task")
	m.Checks = []string{"printf run >> checks-ran; test -f fixed"}
	delegateCLIWriteMeta(t, e, m, "STATUS: done\nReady.")
	code, out, stderr := runCLI(t, e, "await", "task", "--json")
	if code != 0 || delegateCLIResult(t, out).Results[0].Verdict != proto.VerdictUnmet {
		t.Fatalf("initial: %d %s %s", code, out, stderr)
	}
	dir, _ := spawnPath(e, m.ID)
	old, err := os.Open(path.Join(dir, proto.SpawnChecksFile))
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := os.WriteFile(path.Join(m.CWD, "fixed"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{{"--recheck"}, nil} {
		args := append([]string{"await", "task", "task", "--json"}, flags...)
		code, out, stderr = runCLI(t, e, args...)
		r := delegateCLIResult(t, out)
		if code != 0 || len(r.Results) != 1 || r.Results[0].Verdict != proto.VerdictDone || len(r.Results[0].Facts.Checks) != 1 || r.Results[0].Facts.Checks[0].Exit != 0 {
			t.Fatalf("recheck/cache: %d %s %s", code, out, stderr)
		}
	}
	data, err := os.ReadFile(path.Join(m.CWD, "checks-ran"))
	if err != nil || string(data) != "runrun" {
		t.Fatalf("check executions: %q %v", data, err)
	}
	var previous proto.ChecksFile
	if json.NewDecoder(old).Decode(&previous) != nil || previous.Results[0].Exit != 1 {
		t.Fatal("old inode was overwritten instead of atomically replaced")
	}
	root, _ := spawnDirectory(e, m.ID)
	defer root.Close()
	if got := delegateStoredChecks(root); len(got) != 1 || got[0].Exit != 0 {
		t.Fatalf("persisted=%+v", got)
	}
	info, err := os.Stat(path.Join(dir, proto.SpawnChecksFile))
	if err != nil || info.Mode().Perm() != 0600 || !delegation.Claimed(dir) {
		t.Fatalf("permissions/claim: %v %v", info, err)
	}
}

func TestAwaitRecheckOnlyNamedResults(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	for i, name := range []string{"named", "incidental"} {
		m := delegateCLIMeta(e, 503+i, name)
		m.Checks = []string{"printf run >> " + name + "-ran"}
		delegateCLIWriteMeta(t, e, m, "STATUS: done\nReady.")
		delegateL5Cache(t, e, m, 1)
	}
	code, out, stderr := runCLI(t, e, "await", "named", "--recheck", "--json")
	r := delegateCLIResult(t, out)
	verdicts := map[string]string{}
	for _, result := range r.Results {
		verdicts[result.Name] = result.Verdict
	}
	if code != 0 || len(r.Results) != 2 || verdicts["named"] != proto.VerdictDone || verdicts["incidental"] != proto.VerdictUnmet {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	if data, err := os.ReadFile(path.Join(e.getwd(), "named-ran")); err != nil || string(data) != "run" {
		t.Fatalf("named runs=%q %v", data, err)
	}
	if _, err := os.Stat(path.Join(e.getwd(), "incidental-ran")); !os.IsNotExist(err) {
		t.Fatal("incidental result was rechecked")
	}
}

func TestAwaitRecheckWaitsAndRunsOnce(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 505, "task")
	m.Checks = []string{"printf run >> checks-ran"}
	delegateCLIWriteMeta(t, e, m, "")
	code, out, stderr := runCLI(t, e, "await", "task", "--recheck", "--timeout", "0", "--json")
	if code != 5 || len(delegateCLIResult(t, out).Results) != 0 {
		t.Fatalf("running: %d %s %s", code, out, stderr)
	}
	if _, err := os.Stat(path.Join(m.CWD, "checks-ran")); !os.IsNotExist(err) {
		t.Fatal("checked an unfinished round")
	}
	done := make(chan delegateFixResult, 1)
	go func() {
		code, out, stderr := runCLI(t, e, "await", "task", "--recheck", "--timeout", "3", "--json")
		done <- delegateFixResult{code, out, stderr}
	}()
	dir, _ := spawnPath(e, m.ID)
	deadline := time.Now().Add(2 * time.Second)
	for !delegation.LeaseHeld(path.Join(dir, proto.SpawnMetaFile)) {
		if time.Now().After(deadline) {
			t.Fatal("wait did not acquire its lease")
		}
		time.Sleep(time.Millisecond)
	}
	root, _ := spawnDirectory(e, m.ID)
	defer root.Close()
	if err := spawnAtomic(root, proto.SpawnResultFile, []byte("STATUS: done\nReady.")); err != nil {
		t.Fatal(err)
	}
	if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: e.now().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	r := delegateFixFinish(t, done)
	if r.code != 0 || delegateCLIResult(t, r.out).Results[0].Verdict != proto.VerdictDone {
		t.Fatalf("finished: %+v", r)
	}
	if data, err := os.ReadFile(path.Join(m.CWD, "checks-ran")); err != nil || string(data) != "run" {
		t.Fatalf("more than one execution: %q %v", data, err)
	}
}

func TestAwaitRecheckSaveFailureStillPrintsFreshChecks(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 506, "task")
	m.Checks = []string{"true"}
	delegateCLIWriteMeta(t, e, m, "STATUS: done\nReady.")
	dir, _ := spawnPath(e, m.ID)
	if err := os.Mkdir(path.Join(dir, proto.SpawnChecksFile), 0700); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := runCLI(t, e, "await", "task", "--recheck", "--json")
	r := delegateCLIResult(t, out)
	if code != 0 || r.Results[0].Verdict != proto.VerdictDone || !strings.Contains(stderr, "cannot save check results here") {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
}

func TestAwaitRecheckUsage(t *testing.T) {
	for _, args := range [][]string{
		{"await", "--recheck"},
		{"await", "--recheck", "--timeout", "0"},
		{"await", "task", "--recheck", "--no-check"},
		{"await", "task", "--no-check", "--recheck"},
	} {
		code, out, stderr := runCLI(t, testEnv(nil), args...)
		if code != 2 || out != "" || !strings.Contains(stderr, "--recheck requires names") {
			t.Fatalf("%v: %d %q %q", args, code, out, stderr)
		}
	}
}

// A poll receipt's next is the command alone, pasted into a shell as is; the
// advice about when to run it is a line of its own.
func TestPollReceiptNextIsACommand(t *testing.T) {
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 230, "polled")
	delegateCLIWriteMeta(t, e, m, "")
	var out, stderr bytes.Buffer
	c := &cli{env: e, stdout: &out, stderr: &syncWriter{w: &stderr}}
	if code := c.pollDelegationReceipt([]proto.SpawnMeta{m}, nil, false); code != 0 {
		t.Fatalf("receipt code=%d", code)
	}
	want := "results: run the await below when you need them; each wait costs a model turn\nstill working: polled\nnext: phroura await polled\n"
	if !strings.HasSuffix(out.String(), want) {
		t.Fatalf("receipt:\n%s", out.String())
	}
}
