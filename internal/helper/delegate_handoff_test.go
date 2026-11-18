package helper

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestDelegateHandoffWait(t *testing.T) {
	for _, tt := range []struct {
		command string
		wait    string
	}{
		{"delegate", proto.WaitPoll},
		{"send", proto.WaitBackground},
	} {
		t.Run(tt.command, func(t *testing.T) {
			e := delegationCallerEnv(t, delegateCLIEnv(t), "original-conversation", "original-task")
			parent := spawnCaller(e)
			spawnFakeNamedStat(t, e, parent.server, "tmux: server", 1, "S", "200")
			const body = "# Task\nKeep the original body.\n"
			const reqID = "rq_handoff"
			m := delegateCLIMeta(e, 902, "task")
			m.ServerStart = "200"
			m.Checks = []string{"printf ran > checks-ran"}
			file := delegateCLIBrief(t, e, "brief.md", "preset: impl\nname: task\ncheck: "+m.Checks[0]+"\n---\n\n"+body)
			launchArgs := []string{"delegate", file, "--wait", "0"}
			waitArgs := []string{"wait", reqID}
			if tt.command == "send" {
				prev := delegateCLIMeta(e, 901, m.Name)
				delegateCLIWriteMeta(t, e, prev, "STATUS: done\nFirst round.")
				m.Round, m.Prev = 2, prev.ID
				m.Created = e.now().Add(time.Second).Format(time.RFC3339Nano)
				m.MsgKey = delegation.MsgKey(parent.socket, parent.server, parent.id, m.Name, prev.Round, body)
				file = delegateCLIBrief(t, e, "send.md", "check: "+m.Checks[0]+"\n---\n\n"+body)
				launchArgs = []string{"send", m.Name, file, "--wait", "0", "--json"}
				waitArgs = []string{"wait", reqID, "--json"}
				// An earlier handoff for the same name and round is not this request's.
				cli := &cli{env: e}
				cli.saveDelegateHandoff("rq_older", []proto.AgentSpawnChild{{Name: m.Name, Round: m.Round}}, []string{"older body"})
				older := path.Join(e.getenv("HOME"), proto.SpawnDir, delegateHandoffDir, delegateHandoffFilename("rq_older", delegateHandoffParentOf(e)))
				at := time.Unix(1, 0)
				if err := os.Chtimes(older, at, at); err != nil {
					t.Fatal(err)
				}
			}
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				switch req.Method {
				case proto.MethodAgentPresets:
					return delegateCLIPresets(), nil
				case proto.MethodAgentSpawn:
					var p proto.AgentSpawnParams
					if req.Decode(&p) != nil || len(p.Children) != 1 || p.Children[0].Round != m.Round ||
						p.Children[0].MsgKey != m.MsgKey || !slices.Equal(p.Children[0].Checks, m.Checks) {
						t.Errorf("spawn params %+v", p)
					}
					return proto.PendingResult{Pending: true, RequestID: reqID}, nil
				case proto.MethodRequestWait:
					var p proto.RequestWaitParams
					if req.Decode(&p) != nil || p.RequestID != reqID && !(tt.command == "send" && p.RequestID == "") {
						t.Errorf("wait params %+v", p)
					}
					// A finished background round could run its check immediately if wait
					// incorrectly entered the result loop.
					delegateCLIWriteMeta(t, e, m, "STATUS: done\nFinished.")
					return proto.AgentSpawnResult{Wait: tt.wait, Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}}}, nil
				default:
					t.Errorf("unexpected %s", req.Method)
					return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected method")
				}
			}})
			terminalEnv := delegateCLITerminalEnv(e, term)
			code, out, stderr := runCLI(t, terminalEnv, launchArgs...)
			if code != 5 || stderr != "" || !strings.Contains(out, reqID) {
				t.Fatalf("pending: %d %q %q", code, out, stderr)
			}
			handoffPath := path.Join(e.getenv("HOME"), proto.SpawnDir, delegateHandoffDir, delegateHandoffFilename(reqID, delegateHandoffParentOf(e)))
			if info, err := os.Lstat(handoffPath); err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("handoff mode: %v %v", info, err)
			}
			if err := os.Remove(path.Join(e.ProcRoot, "self/fd/1")); err != nil {
				t.Fatal(err)
			}
			waitEnv := delegationCallerEnv(t, terminalEnv, "wait-conversation", "wait-task")
			waitEnv.Now = func() time.Time { return e.now().Add(time.Minute) }
			code, out, stderr = runCLI(t, waitEnv, waitArgs...)
			if code != 0 || stderr != "" {
				t.Fatalf("wait: %d %q %q", code, out, stderr)
			}
			if tt.command == "send" {
				r := delegateCLIResult(t, out)
				if len(r.Results) != 1 || r.Results[0].Verdict != proto.VerdictWorking || r.Results[0].Delegate.Delivery != proto.DeliveryResumed ||
					r.Results[0].Round != 2 || !slices.Equal(r.Next, []string{"phroura await task"}) || r.Results[0].Facts.Checks != nil {
					t.Fatalf("receipt: %s", out)
				}
			} else if !strings.Contains(out, "task  round 1  working") || !strings.HasSuffix(out, "next: phroura await task\n") {
				t.Fatalf("receipt: %q", out)
			}
			var receipt delegateReceipt
			wantCaller := delegation.Caller{Conversation: "original-conversation", Task: "original-task", At: e.now().Format(time.RFC3339Nano)}
			if err := json.Unmarshal(delegateCardsRead(t, e, m.ID, delegateReceiptFile), &receipt); err != nil || receipt.Wait != tt.wait ||
				receipt.Caller == nil || *receipt.Caller != wantCaller {
				t.Fatalf("stored receipt: %+v, caller %v, err %v", receipt, receipt.Caller, err)
			}
			if got := string(delegateCardsRead(t, e, m.ID, "brief.md")); got != body {
				t.Fatalf("brief: got %q, want %q", got, body)
			}
			for _, file := range []string{handoffPath, path.Join(m.CWD, "checks-ran")} {
				if _, err := os.Lstat(file); !os.IsNotExist(err) {
					t.Fatalf("unexpected file %s: %v", file, err)
				}
			}
			// The retained RPC result can be fetched again. The original receipt
			// and brief survive the second wait, even with a different caller.
			if code, out, stderr := runCLI(t, waitEnv, "wait", reqID); code != 0 || !strings.HasSuffix(out, "next: phroura await task\n") || stderr != "" {
				t.Fatalf("second wait: %d %q %q", code, out, stderr)
			}
			if err := json.Unmarshal(delegateCardsRead(t, e, m.ID, delegateReceiptFile), &receipt); err != nil || receipt.Caller == nil || *receipt.Caller != wantCaller {
				t.Fatalf("second wait replaced caller: %v %v", receipt.Caller, err)
			}
			if got := string(delegateCardsRead(t, e, m.ID, "brief.md")); got != body {
				t.Fatalf("second wait replaced brief: %q", got)
			}
		})
	}
}

func TestDelegateHandoffWaitWithoutRecord(t *testing.T) {
	e := delegationCallerEnv(t, delegateCLIEnv(t), "wait-conversation", "wait-task")
	m := delegateCLIMeta(e, 903, "task")
	delegateCLIWriteMeta(t, e, m, "")
	term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
		return proto.AgentSpawnResult{Wait: proto.WaitBackground, Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}}}, nil
	}})
	e = delegateCLITerminalEnv(e, term)
	code, out, stderr := runCLI(t, e, "wait", "rq_without_record")
	if code != 0 || stderr != "" || !strings.Contains(out, "still working: task\n") || !strings.HasSuffix(out, "next: phroura await task\n") {
		t.Fatalf("wait: %d %q %q", code, out, stderr)
	}
	var receipt delegateReceipt
	wantCaller := delegation.Caller{Conversation: "wait-conversation", Task: "wait-task", At: e.now().Format(time.RFC3339Nano)}
	if err := json.Unmarshal(delegateCardsRead(t, e, m.ID, delegateReceiptFile), &receipt); err != nil || receipt.Wait != proto.WaitBackground ||
		receipt.Caller == nil || *receipt.Caller != wantCaller {
		t.Fatalf("stored receipt: %+v, caller %v, err %v", receipt, receipt.Caller, err)
	}
	dir, _ := spawnPath(e, m.ID)
	if _, err := os.Lstat(path.Join(dir, "brief.md")); !os.IsNotExist(err) {
		t.Fatalf("unexpected brief: %v", err)
	}
}

func TestDelegateHandoffWaitLaunchFailures(t *testing.T) {
	for _, tt := range []struct {
		name string
		code int
		want string
	}{
		{"partial", 0, proto.VerdictWorking},
		{"all", 1, proto.VerdictCrashed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 904, "first")
			failure := &proto.SpawnChildError{Reason: "unsupported"}
			children := []proto.SpawnedChild{{Name: "first", Error: failure}, {Name: "second", Error: failure}}
			if tt.code == 0 {
				delegateCLIWriteMeta(t, e, m, "")
				children[0] = proto.SpawnedChild{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}
			} else {
				// Another delegation of this parent goes on: the roster names it.
				delegateCLIWriteMeta(t, e, delegateCLIMeta(e, 907, "build"), "")
			}
			term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
				return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: children}, nil
			}})
			e = delegateCLITerminalEnv(e, term)
			const id = "rq_failures"
			cli := &cli{env: e}
			cli.saveDelegateHandoff(id, []proto.AgentSpawnChild{
				{Name: "first", Round: 1, Kind: proto.AgentCodex, Preset: "impl"},
				{Name: "second", Round: 1, Kind: proto.AgentCodex, Preset: "impl"},
			}, []string{"First task", "Second task"})
			code, out, stderr := runCLI(t, e, "wait", id, "--json")
			r := delegateCLIResult(t, out)
			if code != tt.code || len(r.Results) != 2 || r.Results[0].Name != "first" || r.Results[0].Verdict != tt.want ||
				r.Results[1].Name != "second" || r.Results[1].Verdict != proto.VerdictCrashed || r.Results[1].Delegate.Kind != proto.AgentCodex ||
				!strings.Contains(stderr, "second: child failed to launch (unsupported)") {
				t.Fatalf("wait: %d %q %q", code, out, stderr)
			}
			if tt.code == 1 && !slices.Equal(r.StillWorking, []string{"build"}) || tt.code == 0 && !slices.Contains(r.Next, "phroura await first") {
				t.Fatalf("tail: %s", out)
			}
			if tt.code == 0 {
				if got := string(delegateCardsRead(t, e, m.ID, "brief.md")); got != "First task" {
					t.Fatalf("wrong brief: %q", got)
				}
			}
			handoffPath := path.Join(e.getenv("HOME"), proto.SpawnDir, delegateHandoffDir, delegateHandoffFilename(id, delegateHandoffParentOf(e)))
			if _, err := os.Lstat(handoffPath); !os.IsNotExist(err) {
				t.Fatalf("handoff was retained: %v", err)
			}
		})
	}
}

func TestDelegateHandoffParent(t *testing.T) {
	e := delegateCLIEnv(t)
	caller := spawnCaller(e)
	spawnFakeNamedStat(t, e, caller.server, "tmux: server", 1, "S", "200")
	cli := &cli{env: e}
	const id = "rq_parent"
	cli.saveDelegateHandoff(id, []proto.AgentSpawnChild{{Name: "task", Round: 1}}, []string{"body"})
	root, err := openDelegateHandoffs(e, false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	parent := delegateHandoffParentOf(e)
	children := []proto.SpawnedChild{{Name: "task"}}
	for _, other := range []delegateHandoffParent{
		{ParentSocket: "/other", Parent: parent.Parent, ServerPid: parent.ServerPid, ServerStart: parent.ServerStart},
		{ParentSocket: parent.ParentSocket, Parent: "$999", ServerPid: parent.ServerPid, ServerStart: parent.ServerStart},
		{ParentSocket: parent.ParentSocket, Parent: parent.Parent, ServerPid: parent.ServerPid + 1, ServerStart: parent.ServerStart},
		{ParentSocket: parent.ParentSocket, Parent: parent.Parent, ServerPid: parent.ServerPid, ServerStart: "300"},
	} {
		for _, requestID := range []string{id, ""} {
			if _, file, _ := findDelegateHandoff(root, requestID, other, children, nil, time.Time{}); file != "" {
				t.Fatalf("other parent matched: %+v with id %q", other, requestID)
			}
		}
	}
	parent.ServerStart = ""
	if got, _, _ := findDelegateHandoff(root, id, parent, children, nil, time.Time{}); got.RequestID != id {
		t.Fatal("missing server start hid a matching handoff")
	}
}

func TestDelegateHandoffCleanup(t *testing.T) {
	e := delegateCLIEnv(t)
	e.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	cli := &cli{env: e, stderr: &syncWriter{w: io.Discard}}
	parent := delegateHandoffParentOf(e)
	home := e.getenv("HOME")
	files := path.Join(home, proto.SpawnDir, delegateHandoffDir)
	for _, id := range []string{"rq_old", "rq_recent"} {
		cli.saveDelegateHandoff(id, []proto.AgentSpawnChild{{Name: "task", Round: 1}}, []string{"body"})
	}
	old := path.Join(files, delegateHandoffFilename("rq_old", parent))
	recent := path.Join(files, delegateHandoffFilename("rq_recent", parent))
	oldTime := e.now().Add(-25 * time.Hour)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	recentTime := e.now().Add(-23 * time.Hour)
	if err := os.Chtimes(recent, recentTime, recentTime); err != nil {
		t.Fatal(err)
	}
	base, err := os.OpenRoot(path.Join(home, ".phroura"))
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	s := spawnTestState(e, tmuxRunner{env: e})
	s.cleanupSpawn(context.Background(), base)
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Fatalf("old handoff was retained: %v", err)
	}
	if _, err := os.Lstat(recent); err != nil {
		t.Fatalf("recent handoff was removed: %v", err)
	}
}

// delegateHandoffWaitEnv is a parent with round 1 of task launched by a card the
// fake terminal answers; the round has ended, its prompt.md gone (§6.12).
func delegateHandoffWaitEnv(t *testing.T, n int) (Env, proto.SpawnMeta) {
	t.Helper()
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, n, "task")
	delegateCLIWriteMeta(t, e, m, "STATUS: done\nFinished.")
	term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
		return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}}}, nil
	}})
	return delegateCLITerminalEnv(e, term), m
}

func delegateHandoffExists(t *testing.T, e Env, id string) bool {
	t.Helper()
	_, err := os.Lstat(path.Join(e.getenv("HOME"), proto.SpawnDir, delegateHandoffDir, delegateHandoffFilename(id, delegateHandoffParentOf(e))))
	return err == nil
}

// TestDelegateHandoffNotAnotherRequests: a wait without an ID takes no record, as
// its result does not say which request it was; nor does a wait take its request's
// record once it is older than a day (ADR-0077).
func TestDelegateHandoffNotAnotherRequests(t *testing.T) {
	e, m := delegateHandoffWaitEnv(t, 908)
	child := []proto.AgentSpawnChild{{Name: m.Name, Round: m.Round, Kind: m.Kind, Preset: m.Preset}}
	old := delegationCallerEnv(t, e, "old-conversation", "old-task")
	(&cli{env: old}).saveDelegateHandoff("rq_rejected", child, []string{"The rejected task"})
	(&cli{env: old}).saveDelegateHandoff("rq_stale", child, []string{"The task"})
	stale := path.Join(e.getenv("HOME"), proto.SpawnDir, delegateHandoffDir, delegateHandoffFilename("rq_stale", delegateHandoffParentOf(e)))
	at := e.now().Add(-delegateHandoffMaxAge - time.Minute)
	if err := os.Chtimes(stale, at, at); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"wait"}, {"wait", "rq_stale"}} {
		if code, out, stderr := runCLI(t, e, args...); code != 0 || !strings.HasSuffix(out, "next: phroura await task\n") {
			t.Fatalf("%v: %d %q %q", args, code, out, stderr)
		}
	}
	var receipt delegateReceipt
	if err := json.Unmarshal(delegateCardsRead(t, e, m.ID, delegateReceiptFile), &receipt); err != nil || receipt.Caller != nil && receipt.Caller.Conversation == "old-conversation" {
		t.Fatalf("receipt from another request's record: %+v %v", receipt.Caller, err)
	}
	dir, _ := spawnPath(e, m.ID)
	if _, err := os.Lstat(path.Join(dir, "brief.md")); !os.IsNotExist(err) {
		t.Fatalf("a brief from another request's record: %v", err)
	}
	if !delegateHandoffExists(t, e, "rq_rejected") || !delegateHandoffExists(t, e, "rq_stale") {
		t.Fatal("a record not taken was removed")
	}
}

// TestDelegateHandoffOtherParent: a wait finishes only the rounds its own session
// started; another session's round gets no receipt and the output stays spawn's.
func TestDelegateHandoffOtherParent(t *testing.T) {
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 909, "task")
	m.Parent = "$999"
	delegateCLIWriteMeta(t, e, m, "")
	term := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
		return proto.AgentSpawnResult{Wait: proto.WaitPoll, Children: []proto.SpawnedChild{{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode}}}, nil
	}})
	e = delegateCLITerminalEnv(e, term)
	code, out, _ := runCLI(t, e, "wait", "rq_other")
	if code != 0 || strings.Contains(out, "next: phroura await") {
		t.Fatalf("wait: %d %q", code, out)
	}
	dir, _ := spawnPath(e, m.ID)
	if _, err := os.Lstat(path.Join(dir, delegateReceiptFile)); !os.IsNotExist(err) {
		t.Fatalf("a receipt in another session's round: %v", err)
	}
}

// TestDelegateHandoffKeptUntilWritten: a record stays while the round's files
// cannot be written, so the same wait can finish the handoff later.
func TestDelegateHandoffKeptUntilWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes in a read-only directory")
	}
	e, m := delegateHandoffWaitEnv(t, 910)
	(&cli{env: e}).saveDelegateHandoff("rq_kept", []proto.AgentSpawnChild{{Name: m.Name, Round: m.Round}}, []string{"The task"})
	dir, _ := spawnPath(e, m.ID)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	runCLI(t, e, "wait", "rq_kept")
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if !delegateHandoffExists(t, e, "rq_kept") {
		t.Fatal("the record went with the brief unwritten")
	}
	if code, out, stderr := runCLI(t, e, "wait", "rq_kept"); code != 0 || stderr != "" {
		t.Fatalf("wait: %d %q %q", code, out, stderr)
	}
	if got := string(delegateCardsRead(t, e, m.ID, "brief.md")); got != "The task" || delegateHandoffExists(t, e, "rq_kept") {
		t.Fatalf("brief %q, record kept %v", got, delegateHandoffExists(t, e, "rq_kept"))
	}
}

// TestDelegateHandoffCallerWithoutToken: a caller carrying the channel's token is
// written nowhere (invariant 3).
func TestDelegateHandoffCallerWithoutToken(t *testing.T) {
	e, m := delegateHandoffWaitEnv(t, 911)
	token := outputToken(e)
	if token == "" {
		t.Fatal("no token in the fake terminal's environment")
	}
	e = delegationCallerEnv(t, e, token, "task-id")
	c := &cli{env: e}
	if got := c.delegationCallerSafe(delegation.Caller{Conversation: token}); got != (delegation.Caller{}) {
		t.Fatalf("caller kept: %+v", got)
	}
	c.saveDelegateHandoff("rq_token", []proto.AgentSpawnChild{{Name: m.Name, Round: m.Round}}, []string{"The task"})
	record, err := os.ReadFile(path.Join(e.getenv("HOME"), proto.SpawnDir, delegateHandoffDir, delegateHandoffFilename("rq_token", delegateHandoffParentOf(e))))
	if err != nil || strings.Contains(string(record), token) {
		t.Fatalf("record: %v, has the token %v", err, strings.Contains(string(record), token))
	}
	runCLI(t, e, "wait", "rq_token")
	if strings.Contains(string(delegateCardsRead(t, e, m.ID, delegateReceiptFile)), token) {
		t.Fatal("the receipt has the token")
	}
	// The token the command said hello with counts once the file is gone too.
	gone := &cli{env: delegateCLIEnv(t), authToken: token}
	if got := gone.delegationCallerSafe(delegation.Caller{Conversation: token}); got != (delegation.Caller{}) {
		t.Fatalf("caller kept without the token file: %+v", got)
	}
}

// TestDelegateHandoffFilesThatAreNot: a record that is a link is not read, and a
// brief.md that is a directory is no brief written, so the record stays.
func TestDelegateHandoffFilesThatAreNot(t *testing.T) {
	e, m := delegateHandoffWaitEnv(t, 913)
	(&cli{env: e}).saveDelegateHandoff("rq_real", []proto.AgentSpawnChild{{Name: m.Name, Round: m.Round}}, []string{"The task"})
	parent := delegateHandoffParentOf(e)
	dir := path.Join(e.getenv("HOME"), proto.SpawnDir, delegateHandoffDir)
	data, err := os.ReadFile(path.Join(dir, delegateHandoffFilename("rq_real", parent)))
	if err != nil {
		t.Fatal(err)
	}
	copied := strings.Replace(string(data), `"requestId":"rq_real"`, `"requestId":"rq_link"`, 1)
	if err := os.WriteFile(path.Join(dir, "copy.json"), []byte(copied), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("copy.json", path.Join(dir, delegateHandoffFilename("rq_link", parent))); err != nil {
		t.Fatal(err)
	}
	root, err := openDelegateHandoffs(e, false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	children := []proto.SpawnedChild{{ID: m.ID, Name: m.Name}}
	if _, file, _ := findDelegateHandoff(root, "rq_link", parent, children, nil, time.Time{}); file != "" {
		t.Fatal("a link was read as a record")
	}
	if _, file, _ := findDelegateHandoff(root, "rq_real", parent, children, nil, time.Time{}); file == "" {
		t.Fatal("the record itself was not read")
	}
	round, _ := spawnPath(e, m.ID)
	if err := os.Mkdir(path.Join(round, "brief.md"), 0700); err != nil {
		t.Fatal(err)
	}
	runCLI(t, e, "wait", "rq_real")
	if !delegateHandoffExists(t, e, "rq_real") {
		t.Fatal("the record went with brief.md a directory")
	}
}
