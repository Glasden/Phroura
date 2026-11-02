package helper

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestHookPi(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	yes, no := true, false
	for _, tc := range []struct {
		name, event, mode, reason, state string
		idle                             *bool
		turnEnd                          bool
	}{
		{name: "session start", event: "session_start", mode: "tui", state: proto.StateIdle},
		{name: "agent start", event: "agent_start", mode: "tui", state: proto.StateRunning},
		{name: "agent settled", event: "agent_settled", mode: "tui", state: proto.StateIdle, turnEnd: true},
		{name: "prompt start", event: "ui_prompt_start", mode: "tui", state: proto.StateWaiting},
		{name: "prompt end idle", event: "ui_prompt_end", mode: "tui", state: proto.StateIdle, idle: &yes},
		{name: "prompt end running", event: "ui_prompt_end", mode: "tui", state: proto.StateRunning, idle: &no},
		{name: "prompt end default", event: "ui_prompt_end", mode: "tui", state: proto.StateRunning},
		{name: "quit", event: "session_shutdown", mode: "tui", reason: "quit", state: proto.StateEnded},
		{name: "reload", event: "session_shutdown", mode: "tui", reason: "reload"},
		{name: "new", event: "session_shutdown", mode: "tui", reason: "new"},
		{name: "resume", event: "session_shutdown", mode: "tui", reason: "resume"},
		{name: "fork", event: "session_shutdown", mode: "tui", reason: "fork"},
		{name: "missing reason", event: "session_shutdown", mode: "tui"},
		{name: "rpc", event: "agent_settled", mode: "rpc"},
		{name: "print", event: "agent_settled", mode: "print"},
		{name: "missing mode", event: "agent_settled"},
		{name: "unknown event", event: "unknown", mode: "tui"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := proto.PiHookEvent{Event: tc.event, Mode: tc.mode, Reason: tc.reason, Idle: tc.idle,
				SessionID: "pi-session", SessionFile: "/home/u/.pi/agent/sessions/project/test.jsonl", CWD: "/home/u/proj"}
			input, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			e := hookEnv(f)
			e.Stdin = panicHookReader{} // pi must use the final argument, never stdin.
			before := hookCallCount(f)
			runHook(t, e, "pi", "ignored-prefix", string(input))
			if tc.state == "" {
				if hookCallCount(f) != before {
					t.Fatal("unmapped event sent status")
				}
				return
			}
			var got proto.SessionStatusParams
			call := f.lastCall(t)
			if hookCallCount(f) != before+1 || call.method != proto.MethodSessionStatus || json.Unmarshal(call.params, &got) != nil {
				t.Fatal("expected exactly one session.status")
			}
			want := proto.SessionStatusParams{State: tc.state, TurnEnd: tc.turnEnd, Agent: &proto.StatusAgent{
				Kind: proto.AgentPi, SessionID: event.SessionID, TranscriptPath: event.SessionFile, CWD: event.CWD,
			}}
			if !reflect.DeepEqual(got, want) || f.lastHello(t).Origin.Via != proto.ViaHook {
				t.Fatalf("got %+v agent %+v, want %+v agent %+v", got, got.Agent, want, want.Agent)
			}
		})
	}
	for _, args := range [][]string{
		{"pi"}, {"pi", ""}, {"pi", "null"}, {"pi", "[]"}, {"pi", `{"event":`},
		{"pi", `{"event":"ui_prompt_end","mode":"tui","idle":42}`},
		{"pi", `{"event":"agent_start","mode":"tui","cwd":"relative"}`},
		{"pi", `{"event":"agent_start","mode":"tui","padding":"` + strings.Repeat("x", maxHookInput) + `"}`},
	} {
		before := hookCallCount(f)
		e := hookEnv(f)
		e.Stdin = panicHookReader{}
		runHook(t, e, args...)
		if hookCallCount(f) != before {
			t.Fatal("invalid pi input sent status")
		}
	}
	// A complete envelope at exactly 64 KiB is accepted.
	prefix, suffix := `{"event":"agent_start","mode":"tui","padding":"`, `"}`
	before := hookCallCount(f)
	runHook(t, hookEnv(f), "pi", prefix+strings.Repeat("x", maxHookInput-len(prefix)-len(suffix))+suffix)
	if hookCallCount(f) != before+1 {
		t.Fatal("complete envelope at the input limit was discarded")
	}
}
