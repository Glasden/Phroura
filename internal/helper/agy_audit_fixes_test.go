//go:build linux

package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"sync/atomic"
	"testing"

	"phroura/internal/proto"
)

// A result written before its call, after a /rewind that took back the same
// step numbers: the call it goes with is the new one after it, not the one the
// rewind took back before the user's message (ADR-0106).
func TestAgyChatTurnBeforeAcrossRewind(t *testing.T) {
	file := path.Join(t.TempDir(), "f.txt")
	edit := func(target string) string {
		return fmt.Sprintf(`{"name":"edit_file","args":{"Path":%q,"Target":%q,"Replacement":"X"}}`, file, target)
	}
	oldResult := agyTurnTestResult(5, "DONE", "Made 1 replacement")
	oldResult.toolID = ""
	lines := []agyTurnTestLine{
		{text: agyRewindUser(3, "first")},
		agyTurnTestPlanner(4, edit("A")),
		oldResult,
		{text: agyRewindUser(3, "again")},
		agyTurnTestResult(5, "DONE", "Made 1 replacement"),
		agyTurnTestPlanner(4, edit("B")),
	}
	s, p := agyTurnTestServe(t, file, "X", lines)
	value, err := s.chatTurnFile(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	got := value.(proto.ChatTurnFileResult)
	if got.Unknown || got.Old == nil || *got.Old != "B" {
		t.Fatalf("before the turn: %+v", got)
	}
	// A user's message with no step stops the looking too.
	lines[3] = agyTurnTestLine{text: `{"source":"USER_EXPLICIT","type":"USER_INPUT","content":"again"}` + "\n"}
	lines[5] = agyTurnTestPlanner(4, edit("B"))
	s, p = agyTurnTestServe(t, file, "X", lines[:5])
	value, err = s.chatTurnFile(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if got := value.(proto.ChatTurnFileResult); !got.Unknown {
		t.Fatalf("paired across a user's message with no step: %+v", got)
	}
}

// Where the replacement starts at more places than were replaced, which ones
// were is not known: "aa" made of "X" in "aX" (ADR-0106).
func TestAgyUndoReplacementOverlap(t *testing.T) {
	target, replacement := "X", "aa"
	if _, ok := agyUndoTurnReplacement("aaa", &target, &replacement, 1); ok {
		t.Fatal("overlapping occurrences undone")
	}
	if got, ok := agyUndoTurnReplacement("baab", &target, &replacement, 1); !ok || *got != "bXb" {
		t.Fatalf("single occurrence: %v %v", got, ok)
	}
	if _, ok := agyUndoTurnReplacement("aaa", &target, &replacement, 2); ok {
		t.Fatal("two overlapping occurrences undone as two replacements")
	}
	for s, want := range map[string]int{"": 0, "a": 0, "aa": 1, "aaa": 2, "aaaa": 3, "aabaa": 2} {
		if got := agyOccurrences(s, "aa", 9); got != want {
			t.Errorf("occurrences in %q: %d, want %d", s, got, want)
		}
	}
}

// Only the key agy writes is the step: STEP_INDEX is not (ADR-0106).
func TestAgyChatStepExactKeys(t *testing.T) {
	for _, line := range []string{`{"STEP_INDEX":1,"type":"USER_INPUT"}`, `{"Step_Index":1,"type":"USER_INPUT"}`} {
		if _, _, ok := (agyAgent{}).ChatStep([]byte(line)); ok {
			t.Errorf("%s has a step", line)
		}
	}
	if _, user, ok := (agyAgent{}).ChatStep([]byte(`{"type":"USER_INPUT","step_index":1}`)); !ok || !user {
		t.Fatal("the step in another order")
	}
}

// 1-0.34 is not quite 0.66: what is kept is 66, a point under 67 (§7.5).
func TestAgyStatuslineQuotaRounded(t *testing.T) {
	limits := parseAgyStatuslineQuota([]byte(`{"gemini-5h":{"remaining_fraction":0.34,"reset_time":"2026-11-24T16:03:50Z"}}`))
	if len(limits) != 1 || limits[0].Used != 66 {
		t.Fatalf("limits %+v", limits)
	}
}

// A session's file with a window that has no percentage is not one it told
// (ADR-0095).
func TestUsageSessionMissingPercentage(t *testing.T) {
	requireHookLinux(t)
	f := newHookTerminal(t, fakeOpts{})
	c := &cli{env: hookEnv(f)}
	cache, err := c.openReportCache("usage")
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	name := usageSessionFilename(proto.AgentAgy, agyStatuslineID)
	cache.write(name, map[string]any{"limits": []map[string]any{{"window": 300, "resetsAt": "2026-11-24T16:03:50Z"}}})
	if _, seen := cache.readUsageSession(name); seen {
		t.Fatal("a window without a percentage read as told")
	}
	cache.write(name, map[string]any{"limits": []map[string]any{{"window": 300, "used": 20, "resetsAt": "2026-11-24T16:03:50Z"}}})
	if limits, seen := cache.readUsageSession(name); !seen || len(limits) != 1 || limits[0].Used != 20 {
		t.Fatal("a whole session file not read")
	}
}

// A file read at a size the subscription has gone past gets its own table: a
// rewind after that size does not take back lines before it (ADR-0106).
func TestChatRewindValidityBehindTheWorker(t *testing.T) {
	first, rewind := agyRewindUser(1, "first"), agyRewindUser(1, "again")
	name := path.Join(t.TempDir(), "record")
	if err := os.WriteFile(name, []byte(first+rewind), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := &chatSubscription{reader: agyAgent{}, rewind: &chatRewind{}}
	if err := c.rewind.scan(context.Background(), f, agyAgent{}, int64(len(first+rewind))); err != nil {
		t.Fatal(err)
	}
	if c.validRecord(0) {
		t.Fatal("the worker's table did not take the first line back")
	}
	validity, err := c.recordValidity(context.Background(), f, int64(len(first)))
	if err != nil || !validity.valid(0) {
		t.Fatal("a rewind past the size read took back a line before it")
	}
	if validity, err := c.recordValidity(context.Background(), f, int64(len(first+rewind))); err != nil || validity.valid(0) {
		t.Fatal("the worker's table not used at its own end")
	}
}

// Only the keys agy writes are its limits; a point exactly is not more than
// one given back, fractions or not (§7.5).
func TestAgyStatuslineQuotaKeysAndPoint(t *testing.T) {
	if limits := parseAgyStatuslineQuota([]byte(`{"GEMINI-5H":{"remaining_fraction":0.5,"reset_time":"2026-11-24T16:03:50Z"},"gemini-weekly":{"REMAINING_FRACTION":0.5,"reset_time":"2026-11-24T16:03:50Z"}}`)); len(limits) != 0 {
		t.Fatalf("limits under other keys: %+v", limits)
	}
	kept := proto.UsageLimit{Window: proto.UsageFiveHours, Used: 1.1, ResetsAt: "2026-11-24T16:03:50Z"}
	told := kept
	told.Used = 0.1
	if statuslineLimitGivesBack(told, kept) {
		t.Fatal("a point exactly read as more than one")
	}
}

// The state taken when the window runs out of time is kept, as when the window
// fails at once (§7.5).
func TestAgyStatuslineWindowTimeoutKeepsState(t *testing.T) {
	requireHookLinux(t)
	f := newHookTerminal(t, fakeOpts{
		hello: func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
			return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodSessionStatus, proto.MethodAgentModel}}, nil
		},
		handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method == proto.MethodAgentModel {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return map[string]any{}, nil
		},
	})
	runAgyStatusline(t, f, agyStatuslineInput(t))
	b, err := os.ReadFile(path.Join(f.home, ".phroura/run/statusline/agy-"+agyStatuslineID))
	var cached agyStatuslineRecord
	if err != nil || json.Unmarshal(b, &cached) != nil || cached.State != proto.StateWaiting || cached.Window != 0 {
		t.Fatalf("cache after the window timed out: %s %v", b, err)
	}
}

// A state whose report failed is not kept: the terminal may have taken it, so
// the one before it, coming back, is told again (§7.5).
func TestAgyStatuslineFailedStateToldAgain(t *testing.T) {
	requireHookLinux(t)
	var fail atomic.Bool
	f := newHookTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
		if fail.Load() {
			return nil, proto.Errorf(proto.CodeNotReady, "test failure")
		}
		return map[string]any{}, nil
	}})
	waiting := agyStatuslineInput(t)
	var fields map[string]any
	if err := json.Unmarshal(waiting, &fields); err != nil {
		t.Fatal(err)
	}
	fields["agent_state"], fields["tool_confirmation_pending"] = "working", false
	working, _ := json.Marshal(fields)
	runAgyStatusline(t, f, waiting)
	fail.Store(true)
	runAgyStatusline(t, f, working)
	fail.Store(false)
	before := hookCallCount(f)
	runAgyStatusline(t, f, waiting)
	if hookCallCount(f) == before {
		t.Fatal("the state before a failed report was not told again")
	}
}

// A failed report takes only its own item out of the record as it is then:
// what another refresh wrote meanwhile stays, and a record left by another
// reporter goes (§7.5).
func TestAgyStatuslineFailureKeepsOthersWrites(t *testing.T) {
	requireHookLinux(t)
	f := newHookTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
		return nil, proto.Errorf(proto.CodeNotReady, "test failure")
	}})
	c := &cli{env: hookEnv(f)}
	cache, err := c.openStatuslineCache()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := statuslineTokenIdentity(tokenPath(f.sock))
	if err != nil {
		t.Fatal(err)
	}
	pid := reporterPID(c.env)
	name := "agy-" + agyStatuslineID
	read := func() (r agyStatuslineRecord) {
		t.Helper()
		if !cache.read(name, &r) {
			t.Fatal("no record")
		}
		return r
	}
	// The window another refresh wrote stays; only the state goes.
	cache.write(name, agyStatuslineRecord{Conn: identity, PID: pid, State: proto.StateIdle, Window: 1048576})
	runAgyStatusline(t, f, agyStatuslineInput(t))
	if got := read(); got.State != "" || got.Window != 1048576 {
		t.Fatalf("after a failed state: %+v", got)
	}
	// Another reporter's record does not stay to hide the next report.
	cache.write(name, agyStatuslineRecord{Conn: identity, PID: pid + 1, State: proto.StateWaiting})
	runAgyStatusline(t, f, agyStatuslineInput(t))
	if got := read(); got.PID != pid || got.State != "" {
		t.Fatalf("another reporter's record kept: %+v", got)
	}
	cache.Close()
}
