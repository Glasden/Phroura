package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"slices"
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
		if header.Event == "PreInvocation" && (p.State != proto.StateRunning || p.TurnEnd) || header.Event == "Stop" && (p.State != proto.StateIdle || !p.TurnEnd || p.Background != nil || p.End != "") {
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
		`{"hookEventName":"Stop","terminationReason":"` + sentinel + `","error":"` + sentinel + `"}`,
		`{"hookEventName":"Stop","terminationReason":"ERROR","error":"` + sentinel + `"}`,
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
	// A background task's end wakes agy with a SYSTEM_MESSAGE: a turn so begun
	// that ends in no reply has none, not the turn's before it.
	sys := line(0, "SYSTEM_MESSAGE", "<SYSTEM_MESSAGE>task done</SYSTEM_MESSAGE>", false)
	for _, tc := range []struct {
		desc  string
		lines []string
		want  string
	}{
		{"woken, no reply", []string{line(0, "USER_INPUT", "first", false), line(1, "PLANNER_RESPONSE", "Waiting for the tests.", false),
			sys, line(3, "PLANNER_RESPONSE", "", true), line(4, "GENERIC", "running", false)}, ""},
		{"woken, nothing yet", []string{line(0, "USER_INPUT", "first", false), line(1, "PLANNER_RESPONSE", "Waiting for the tests.", false), sys}, ""},
		{"woken, replied", []string{line(0, "USER_INPUT", "first", false), line(1, "PLANNER_RESPONSE", "Waiting for the tests.", false),
			sys, line(3, "PLANNER_RESPONSE", "", true), line(4, "GENERIC", "ok", false), line(5, "PLANNER_RESPONSE", "Tests pass.", false)}, "Tests pass."},
		{"a system message inside the turn", []string{line(0, "USER_INPUT", "first", false), line(1, "PLANNER_RESPONSE", "", true),
			line(2, "GENERIC", "ok", false), sys, line(4, "PLANNER_RESPONSE", "Done.", false)}, "Done."},
		{"the last response calls tools", []string{line(0, "USER_INPUT", "first", false), line(1, "PLANNER_RESPONSE", "Earlier.", false),
			line(2, "PLANNER_RESPONSE", "Let me check.", true), line(3, "GENERIC", "ok", false)}, ""},
		{"an empty response and its error", []string{line(0, "USER_INPUT", "first", false), line(1, "PLANNER_RESPONSE", "Earlier.", false),
			`{"step_index":2,"type":"PLANNER_RESPONSE"}`, line(3, "ERROR_MESSAGE", "model output must contain either output text or tool calls", false)}, ""},
	} {
		write(tc.lines...)
		if got := stop(); got != tc.want {
			t.Fatalf("%s: reply %q, want %q", tc.desc, got, tc.want)
		}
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

// A Stop agy says ended in no reply (an error, a cancel, a limit) carries
// how it ended and reads no record, where an older reply could pass for its own
// (protocol §5.5).
func TestAgyStopWithoutReply(t *testing.T) {
	root := t.TempDir()
	record := agyTranscript(root, agyTestID)
	if err := os.MkdirAll(path.Dir(record), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record, []byte(`{"step_index":0,"type":"USER_INPUT","content":"hi"}
{"step_index":1,"type":"PLANNER_RESPONSE","content":"An older reply."}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := func(reason string) string {
		s := `{"hookEventName":"Stop","conversationId":"` + agyTestID + `","transcriptPath":"` + record + `","cwd":"/home/u/proj","fullyIdle":false`
		if reason != "" {
			s += `,"terminationReason":` + reason
		}
		return s + "}"
	}
	for _, tc := range []struct {
		reason string
		end    string
	}{
		{`"USER_CANCELED"`, proto.StatusEndInterrupted},
		{`"ERROR"`, proto.StatusEndError},
		{`"MAX_INVOCATIONS"`, proto.StatusEndError},
		{`"MAX_FORCED_INVOCATIONS"`, proto.StatusEndError},
		{`"MAX_TOKEN_BUDGET_EXCEEDED"`, proto.StatusEndError},
		{`"TERMINAL_CUSTOM_HOOK"`, proto.StatusEndError},
		// The normal end, and what agy does not document or may rename, read the
		// record: a change in agy must not silence every turn's end.
		{`"NO_TOOL_CALL"`, ""},
		{`"TERMINAL_STEP_TYPE"`, ""},
		{`"SOMETHING_NEW"`, ""},
		{`false`, ""},
		{`{"reason":"ERROR"}`, ""},
		{"", ""},
	} {
		p, err := parseHook(proto.AgentAgy, []byte(stop(tc.reason)))
		if err != nil || p == nil || p.State != proto.StateIdle || !p.TurnEnd || p.Background == nil || p.End != tc.end {
			t.Fatalf("%s: %+v %v", tc.reason, p, err)
		}
		if !(agyAgent{}).FinishHook(context.Background(), Env{}, p) {
			t.Fatalf("%s: status discarded", tc.reason)
		}
		if want := map[bool]string{true: "", false: "An older reply."}[tc.end != ""]; p.Message != want {
			t.Fatalf("%s: message %q, want %q", tc.reason, p.Message, want)
		}
		if err := p.Validate(); err != nil {
			t.Fatalf("%s: %v", tc.reason, err)
		}
	}
	if p, err := parseHook(proto.AgentAgy, []byte(`{"hookEventName":"PreInvocation","terminationReason":"ERROR"}`)); err != nil || p == nil || p.End != "" {
		t.Fatal("end off a turn's end", p, err)
	}
	// Through the hook, the turn still ends, for delegation and the row alike.
	f := newHookTerminal(t, fakeOpts{})
	env := hookEnv(f)
	env.Stdin = strings.NewReader(stop(`"USER_CANCELED"`))
	runHook(t, env, proto.AgentAgy)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("no status sent")
	}
	var sent proto.SessionStatusParams
	if err := json.Unmarshal(f.calls[len(f.calls)-1].params, &sent); err != nil || !sent.TurnEnd || sent.End != proto.StatusEndInterrupted || sent.Message != "" || sent.Background == nil {
		t.Fatalf("sent %+v %v", sent, err)
	}
}

// TestAgyStopParked: a turn the swarm's board woke that ends on swarm_wait parked
// to wait for the next post (ADR-0127). The record is a real coordinator's.
func TestAgyStopParked(t *testing.T) {
	data, err := os.ReadFile("testdata/agy/swarm-parked.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	fixture := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	root := t.TempDir()
	record := agyTranscript(root, agyTestID)
	if err := os.MkdirAll(path.Dir(record), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(record, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	finish := func() *proto.SessionStatusParams {
		t.Helper()
		p := &proto.SessionStatusParams{State: proto.StateIdle, TurnEnd: true, Background: &proto.StatusBackground{Other: 1},
			Agent: &proto.StatusAgent{Kind: proto.AgentAgy, SessionID: agyTestID, TranscriptPath: record}}
		if !(agyAgent{}).FinishHook(context.Background(), Env{}, p) {
			t.Fatal("status discarded")
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write(fixture...)
	if p := finish(); p.End != proto.StatusEndParked || p.Message != "" {
		t.Fatalf("parked on swarm_wait: %+v", p)
	}
	// The turn that added the workers replied: it is told as a reply.
	write(fixture[:18]...)
	if p := finish(); p.End != "" || !strings.HasPrefix(p.Message, "Started a read-only review swarm") {
		t.Fatalf("the reply after adding workers: %+v", p)
	}
	// swarm_wait called, its result not yet written: not known to have parked.
	write(fixture[:27]...)
	if p := finish(); p.End != "" || p.Message != "" {
		t.Fatalf("no result yet: %+v", p)
	}
	failed := strings.Replace(fixture[27], `"status":"DONE"`, `"status":"ERROR"`, 1)
	write(append(slices.Clone(fixture[:27]), failed)...)
	if p := finish(); p.End != "" {
		t.Fatalf("a failed swarm_wait: %+v", p)
	}
	// A batch with another call: every result is written before it counts.
	batch := `{"step_index":26,"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"post_message","args":{}},{"name":"swarm_wait","args":{"since":7}}]}`
	wait := `{"step_index":28,"type":"GENERIC","status":"DONE","content":"Waiting for a message that calls on you by name."}`
	posted := `{"step_index":27,"type":"GENERIC","status":"DONE","content":"{\"status\":\"posted\",\"seq\":8}"}`
	write(append(slices.Clone(fixture[:26]), batch, wait)...)
	if p := finish(); p.End != "" {
		t.Fatalf("a batch with a result missing: %+v", p)
	}
	write(append(slices.Clone(fixture[:26]), batch, posted, wait)...)
	if p := finish(); p.End != proto.StatusEndParked {
		t.Fatalf("a batch that posts and waits: %+v", p)
	}
	// Other tools alone do not park a turn.
	write(append(slices.Clone(fixture[:26]), strings.Replace(fixture[26], "swarm_wait", "read_board", 1), fixture[27])...)
	if p := finish(); p.End != "" {
		t.Fatalf("parked without swarm_wait: %+v", p)
	}
	// Through the hook: the turn still ends, with what runs behind it. agy 1.5.18
	// tells a turn parked on swarm_wait TERMINAL_CUSTOM_HOOK (measured, ADR-0128);
	// any reason but a cancel parks it when the record says so. A turn the record
	// does not show parked keeps the end agy gave it, and an error no words.
	stop := func(reason string) string {
		return `{"hookEventName":"Stop","conversationId":"` + agyTestID + `","transcriptPath":"` + record + `","cwd":"/home/u/proj","fullyIdle":false,"terminationReason":"` + reason + `"}`
	}
	for _, tc := range []struct {
		reason string
		lines  []string
		end    string
	}{
		{"TERMINAL_CUSTOM_HOOK", fixture, proto.StatusEndParked},
		{"TERMINAL_STEP_TYPE", fixture, proto.StatusEndParked},
		{"NO_TOOL_CALL", fixture, proto.StatusEndParked},
		{"ERROR", fixture, proto.StatusEndParked},
		{"USER_CANCELED", fixture, proto.StatusEndInterrupted},
		{"TERMINAL_CUSTOM_HOOK", fixture[:27], proto.StatusEndError},
		{"TERMINAL_CUSTOM_HOOK", fixture[:18], proto.StatusEndError},
	} {
		write(tc.lines...)
		f := newHookTerminal(t, fakeOpts{})
		env := hookEnv(f)
		env.Stdin = strings.NewReader(stop(tc.reason))
		runHook(t, env, proto.AgentAgy)
		f.mu.Lock()
		calls := slices.Clone(f.calls)
		f.mu.Unlock()
		if len(calls) == 0 {
			t.Fatalf("%s, %d lines: no status sent", tc.reason, len(tc.lines))
		}
		var sent proto.SessionStatusParams
		if err := json.Unmarshal(calls[len(calls)-1].params, &sent); err != nil || !sent.TurnEnd || sent.End != tc.end || sent.Message != "" || sent.Background == nil {
			t.Fatalf("%s, %d lines: sent %+v %v", tc.reason, len(tc.lines), sent, err)
		}
	}
}
