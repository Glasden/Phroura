package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const agyTestID = "aaaaaaa0-0000-4000-8000-000000000000"

func TestAgyHookFixtures(t *testing.T) {
	entries, err := os.ReadDir("testdata/agy/hooks")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	f := newHookTerminal(t, fakeOpts{})
	for _, entry := range entries {
		data, err := os.ReadFile(path.Join("testdata/agy/hooks", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var header struct {
			Event string `json:"hookEventName"`
		}
		if json.Unmarshal(data, &header) != nil {
			t.Fatal("bad fixture")
		}
		seen[header.Event] = true
		before := hookCallCount(f)
		env := hookEnv(f)
		env.Stdin = bytes.NewReader(data)
		runHook(t, env, proto.AgentAgy)
		wantCalls := before
		if header.Event == "PreInvocation" || header.Event == "Stop" {
			wantCalls++
		}
		if got := hookCallCount(f); got != wantCalls {
			t.Fatalf("event %s sent %d calls, want %d", header.Event, got-before, wantCalls-before)
		}
		p, err := parseHook(proto.AgentAgy, data)
		if err != nil {
			t.Fatal(err)
		}
		if header.Event != "PreInvocation" && header.Event != "Stop" {
			if p != nil {
				t.Fatalf("unexpected event %s", header.Event)
			}
			continue
		}
		if p == nil || p.Agent.Kind != proto.AgentAgy || p.Agent.SessionID != agyTestID || p.Agent.CWD != "/home/u/proj" || p.Agent.TranscriptPath != agyTranscript("/home/u/.gemini", agyTestID) {
			t.Fatalf("fixture %s: %+v", entry.Name(), p)
		}
		if header.Event == "PreInvocation" && (p.State != proto.StateRunning || p.TurnEnd) || header.Event == "Stop" && (p.State != proto.StateIdle || !p.TurnEnd || p.Background != nil) {
			t.Fatalf("mapping %s: %+v", entry.Name(), p)
		}
	}
	if len(seen) != 6 {
		t.Fatal("expected all six native events", seen)
	}
	for _, input := range []string{`{"hook_event_name":"Stop"}`, `{"event":"Stop"}`, `{}`, `{"hookEventName":"Future"}`} {
		p, err := parseHook(proto.AgentAgy, []byte(input))
		if err != nil || p != nil {
			t.Fatal("fallback event name accepted", p, err)
		}
	}
	p, err := parseHook(proto.AgentAgy, []byte(`{"hookEventName":"Stop","fullyIdle":false,"transcriptPath":"/home/u/.gemini/antigravity/brain/wrong.jsonl"}`))
	if err != nil || p == nil || p.Background == nil || p.Background.Other != 1 || p.Agent.TranscriptPath != "" || p.Agent.CWD != "" {
		t.Fatal("background/path/cwd", p, err)
	}
	if p, err := (agyAgent{}).ParseHook(hookLastArg, []byte(`{}`)); p != nil || err != nil {
		t.Fatal("unsupported source")
	}
}

func TestAgyHookSentinel(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	env := hookEnv(f)
	const sentinel = "PRIVATE-AGY-LAST-USER-INPUT"
	for _, input := range []string{
		`{"hookEventName":"PreInvocation","lastUserInput":"` + sentinel + `","terminationReason":"` + sentinel + `","error":"` + sentinel + `"}`,
		`{"hookEventName":"Stop","lastUserInput":{"arbitrary":"` + sentinel + `"}}`,
		`{"hookEventName":123,"lastUserInput":"` + sentinel + `"}`,
	} {
		env.Stdin = strings.NewReader(input)
		runHook(t, env, proto.AgentAgy)
	}
	f.mu.Lock()
	for _, call := range f.calls {
		if bytes.Contains(call.params, []byte(sentinel)) {
			t.Error("payload leaked")
		}
	}
	f.mu.Unlock()
	log, _ := os.ReadFile(path.Join(f.home, ".phroura/logs/hook.log"))
	if bytes.Contains(log, []byte(sentinel)) {
		t.Fatal("input leaked to log")
	}
}

func agyFakePresence(t *testing.T, root, target string) string {
	t.Helper()
	fd := path.Join(root, "200/fd")
	if err := os.MkdirAll(fd, 0o700); err != nil {
		t.Fatal(err)
	}
	link := path.Join(fd, "7")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	return link
}

func TestAgyPresenceAndChildHooks(t *testing.T) {
	root := writeProcTree(t, fakeProc{pid: 300, ppid: 200, comm: "sh"}, fakeProc{pid: 200, ppid: 1, comm: "agy"})
	env := Env{ProcRoot: root, Getppid: func() int { return 300 }}
	record := agyTranscript("/home/u/.gemini", agyTestID)
	link := agyFakePresence(t, root, "/home/u/.gemini/antigravity-cli/presence/"+agyTestID+".lock (deleted)")
	state, id, transcript, waiting := (agyAgent{}).ReadSelfState(env, 200, nil)
	if state != "" || waiting != "" || id != agyTestID || transcript != record {
		t.Fatalf("identity: %q %q %q %q", state, id, transcript, waiting)
	}
	for _, tc := range []struct {
		id   string
		want bool
	}{{agyTestID, true}, {"bbbbbbb0-0000-4000-8000-000000000000", false}} {
		if got := (agyAgent{}).FinishHook(context.Background(), env, &proto.SessionStatusParams{Agent: &proto.StatusAgent{SessionID: tc.id}}); got != tc.want {
			t.Fatal("child filter", tc, got)
		}
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	// A stale db fd is not identity; absence/unreadability must fail open.
	if err := os.Symlink("/home/u/.gemini/antigravity-cli/conversations/"+agyTestID+".db", link); err != nil {
		t.Fatal(err)
	}
	if !(agyAgent{}).FinishHook(context.Background(), env, &proto.SessionStatusParams{Agent: &proto.StatusAgent{SessionID: "child"}}) {
		t.Fatal("missing presence suppressed hook")
	}
	_, id, transcript, _ = (agyAgent{}).ReadSelfState(env, 200, nil)
	if id != "" || transcript != "" {
		t.Fatal("database treated as presence")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if !(agyAgent{}).FinishHook(ctx, env, &proto.SessionStatusParams{Agent: &proto.StatusAgent{SessionID: "child"}}) || time.Since(start) > 50*time.Millisecond {
		t.Fatal("cancel did not fail open immediately")
	}
	for _, target := range []string{"/antigravity-cli/presence/" + agyTestID + ".lock", "/home/u/../x/antigravity-cli/presence/" + agyTestID + ".lock", "/home/u/.gemini/antigravity-cli/presence/INVALID.lock", "/home/u/.gemini/antigravity-cli/presence/" + agyTestID + ".db"} {
		if r, id := agyPresencePath(target); r != "" || id != "" {
			t.Fatal("invalid presence accepted", target)
		}
	}
}

func TestAgyDetectionTopmost(t *testing.T) {
	root := writeProcTree(t, fakeProc{pid: 100, ppid: 1, comm: "sh"}, fakeProc{pid: 200, ppid: 100, comm: "agy"}, fakeProc{pid: 150, ppid: 200, comm: "agy"})
	got := scanProcesses(t.Context(), root).agent(100)
	if got == nil || got.Kind != proto.AgentAgy || got.PID != 200 {
		t.Fatal("wrong process", got)
	}
	if agentKind("agy", nil) != proto.AgentAgy || agentKind("agy-other", nil) != "" {
		t.Fatal("recognizer")
	}
}

func TestAgyPresenceLimitsAndNearestProcess(t *testing.T) {
	root := writeProcTree(t, fakeProc{pid: 300, ppid: 200, comm: "sh"}, fakeProc{pid: 200, ppid: 100, comm: "agy"}, fakeProc{pid: 100, ppid: 1, comm: "agy"})
	env := Env{ProcRoot: root, Getppid: func() int { return 300 }}
	link := agyFakePresence(t, root, "/home/u/.gemini/antigravity-cli/presence/"+agyTestID+".lock")
	if err := os.MkdirAll(path.Join(root, "100/fd"), 0o700); err != nil {
		t.Fatal(err)
	}
	const other = "bbbbbbb0-0000-4000-8000-000000000000"
	if err := os.Symlink("/home/u/.gemini/antigravity-cli/presence/"+other+".lock", path.Join(root, "100/fd/4")); err != nil {
		t.Fatal(err)
	}
	_, id := agyPresence(context.Background(), env, 300, true)
	if id != agyTestID {
		t.Fatal("did not use nearest process", id)
	}
	// Session changes are read afresh; no pid-keyed cache can retain an old lock.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/home/u/.gemini/antigravity-cli/presence/"+other+".lock", link); err != nil {
		t.Fatal(err)
	}
	_, id, _, _ = (agyAgent{}).ReadSelfState(env, 200, nil)
	if id != other {
		t.Fatal("session switch kept stale identity", id)
	}
	// More than the scan cap deliberately gives no identity and never filters.
	for i := 0; i < 1024; i++ {
		name := path.Join(root, "200/fd", "extra-"+strconv.Itoa(i))
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, id = agyPresence(context.Background(), env, 300, true)
	if id != "" {
		t.Fatal("fd scan exceeded its cap")
	}
	if !(agyAgent{}).FinishHook(context.Background(), env, &proto.SessionStatusParams{Agent: &proto.StatusAgent{SessionID: agyTestID}}) {
		t.Fatal("unavailable identity filtered hook")
	}
}

func TestAgyPresenceWalksPastLocklessProcess(t *testing.T) {
	root := writeProcTree(t, fakeProc{pid: 300, ppid: 200, comm: "sh"}, fakeProc{pid: 200, ppid: 100, comm: "agy"}, fakeProc{pid: 100, ppid: 1, comm: "agy"})
	env := Env{ProcRoot: root, Getppid: func() int { return 300 }}
	for _, dir := range []string{"200/fd", "100/fd"} {
		if err := os.MkdirAll(path.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/home/u/.gemini/antigravity-cli/presence/"+agyTestID+".lock", path.Join(root, "100/fd/4")); err != nil {
		t.Fatal(err)
	}
	if _, id := agyPresence(context.Background(), env, 300, true); id != agyTestID {
		t.Fatal("did not reach the process holding the lock", id)
	}
	// Reading a pane's own process never borrows an ancestor's conversation.
	if _, id, _, _ := (agyAgent{}).ReadSelfState(env, 200, nil); id != "" {
		t.Fatal("self state walked to an ancestor", id)
	}
	if (agyAgent{}).FinishHook(context.Background(), env, &proto.SessionStatusParams{Agent: &proto.StatusAgent{SessionID: "bbbbbbb0-0000-4000-8000-000000000000"}}) {
		t.Fatal("child hook passed a lockless helper")
	}
}

// Stop carries no reply: the hook takes the turn's from the record, for the
// notification (protocol §5.5).
func TestAgyStopReplyMessage(t *testing.T) {
	root := t.TempDir()
	record := agyTranscript(root, agyTestID)
	if record == "" {
		t.Fatal("test root is no session root")
	}
	if err := os.MkdirAll(path.Dir(record), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(record, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	line := func(step int, kind, content string, calls bool) string {
		m := map[string]any{"step_index": step, "type": kind, "content": content}
		if calls {
			m["tool_calls"] = []any{map[string]any{"name": "run_command"}}
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	finish := func(p *proto.SessionStatusParams) string {
		t.Helper()
		if !(agyAgent{}).FinishHook(context.Background(), Env{}, p) {
			t.Fatal("status discarded")
		}
		return p.Message
	}
	stop := func() string {
		return finish(&proto.SessionStatusParams{State: proto.StateIdle, TurnEnd: true,
			Agent: &proto.StatusAgent{Kind: proto.AgentAgy, SessionID: agyTestID, TranscriptPath: record}})
	}
	long := strings.Repeat("长", proto.MaxStatusMessageLen+50)
	write(line(0, "USER_INPUT", "<USER_REQUEST>\nhi\n</USER_REQUEST>", false),
		line(1, "PLANNER_RESPONSE", "Let me look.", true),
		line(2, "RUN_COMMAND", "ok", false),
		line(3, "PLANNER_RESPONSE", long, false),
		`{"step_index":4,"type":"SYSTEM_MESSAGE"`)
	p := &proto.SessionStatusParams{State: proto.StateIdle, TurnEnd: true,
		Agent: &proto.StatusAgent{Kind: proto.AgentAgy, SessionID: agyTestID, TranscriptPath: record}}
	if got := finish(p); got != string([]rune(long)[:proto.MaxStatusMessageLen]) {
		t.Fatalf("reply %q", got)
	}
	if err := p.Validate(); err != nil {
		t.Fatal("status with the reply", err)
	}
	// The last planner response of the turn only calls tools: an earlier turn's
	// reply is not this one's.
	write(line(0, "USER_INPUT", "first", false),
		line(1, "PLANNER_RESPONSE", "old reply", false),
		line(2, "USER_INPUT", "second", false),
		line(3, "PLANNER_RESPONSE", "", true))
	if got := stop(); got != "" {
		t.Fatalf("reply across a user input %q", got)
	}
	// Only a turn's end reads the record.
	write(line(0, "USER_INPUT", "first", false), line(1, "PLANNER_RESPONSE", "done", false))
	if got := stop(); got != "done" {
		t.Fatalf("reply %q", got)
	}
	if got := finish(&proto.SessionStatusParams{State: proto.StateRunning,
		Agent: &proto.StatusAgent{Kind: proto.AgentAgy, SessionID: agyTestID, TranscriptPath: record}}); got != "" {
		t.Fatalf("running read the reply %q", got)
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if got := stop(); got != "" {
		t.Fatalf("missing record %q", got)
	}
	// Through the hook, the reply reaches session.status.
	write(line(0, "USER_INPUT", "first", false), line(1, "PLANNER_RESPONSE", "Hook reply.", false))
	f := newHookTerminal(t, fakeOpts{})
	env := hookEnv(f)
	env.Stdin = strings.NewReader(`{"hookEventName":"Stop","conversationId":"` + agyTestID + `","transcriptPath":"` + record + `","cwd":"/home/u/proj","fullyIdle":true}`)
	runHook(t, env, proto.AgentAgy)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("no status sent")
	}
	var sent proto.SessionStatusParams
	if err := json.Unmarshal(f.calls[len(f.calls)-1].params, &sent); err != nil || sent.Message != "Hook reply." || !sent.TurnEnd {
		t.Fatalf("sent %+v %v", sent, err)
	}
}
