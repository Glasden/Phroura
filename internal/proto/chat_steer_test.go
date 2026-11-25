package proto

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestChatQueueProtocolVectors(t *testing.T) {
	counts := map[string]int{}
	for _, raw := range chatSectionVectors(t, "### 6.34 ", "### 6.35 ") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var v any
		kind := "params"
		switch {
		case fields["session"] != nil:
			v = &ChatQueueParams{}
		case fields["withdrawn"] != nil:
			v, kind = &ChatWithdrawResult{}, "withdraw"
		default:
			v, kind = &ChatActionResult{}, "sendNow"
		}
		counts[kind]++
		checkChatVector(t, raw, v)
	}
	if want := map[string]int{"params": 2, "sendNow": 2, "withdraw": 3}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("got %v vectors, want %v; review section coverage", counts, want)
	}
	for _, method := range []string{MethodChatSendNow, MethodChatWithdraw} {
		if !slices.Contains(ChannelBMethods, method) {
			t.Errorf("%s is not a channel B method", method)
		}
	}
}

func TestChatSendRunningValidation(t *testing.T) {
	for _, p := range []ChatSendParams{
		{Session: "ph-web-1", Agent: AgentClaude, Text: "x", Running: ChatRunningStep},
		{Session: "ph-web-1", Agent: AgentCodex, Text: "x", Running: ChatRunningTurn},
		{Session: "ph-web-1", Agent: AgentAgy, Text: "x", Running: ChatRunningStep},
		// Agents without ChatSteer are the handler's unsupported, not invalid params.
		{Session: "ph-web-1", Agent: AgentPi, Text: "x", Running: ChatRunningTurn},
		{Session: "ph-web-1", Agent: "future", Text: "x", Running: ChatRunningStep},
	} {
		if e := p.Validate(); e != nil {
			t.Errorf("%+v: %v", p, e)
		}
	}
	for _, p := range []ChatSendParams{
		{Session: "ph-web-1", Agent: AgentCodex, Text: "x", Running: "now"},
		// agy only has Enter to queue for after the turn (ADR-0100).
		{Session: "ph-web-1", Agent: AgentAgy, Text: "x", Running: ChatRunningTurn},
	} {
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("accepted %+v", p)
		}
	}
	for _, p := range []ChatQueueParams{
		{Session: "", Agent: AgentClaude},
		{Session: "ph-web-1", Agent: AgentClaude, TranscriptPath: "relative.jsonl"},
		{Session: "ph-web-1", Agent: AgentClaude, TranscriptPath: "/a/../b.jsonl"},
	} {
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("accepted %+v", p)
		}
	}
}

func TestChatQueueValidation(t *testing.T) {
	ok := func(q ChatQueue) bool {
		p := ChatRowsParams{SubscriptionID: "cs_1", Rows: []ChatRow{}, Queue: &q}
		return p.Validate() == nil
	}
	item := ChatQueueItem{Text: "x", When: ChatRunningStep}
	if !ok(ChatQueue{Items: []ChatQueueItem{}}) || !ok(ChatQueue{Items: []ChatQueueItem{item, {Text: "y", When: "later"}}, SendNow: true}) {
		t.Fatal("rejected a valid queue")
	}
	many := slices.Repeat([]ChatQueueItem{item}, MaxChatQueueItems+1)
	for _, q := range []ChatQueue{
		{},
		{Items: many},
		{Items: []ChatQueueItem{{Text: strings.Repeat("x", MaxChatQueueTextBytes+1), When: ChatRunningStep}}},
		{Items: []ChatQueueItem{{Text: "\xff", When: ChatRunningStep}}},
		{Items: []ChatQueueItem{{Text: "x"}}},
		{Items: []ChatQueueItem{{Text: "x", When: "Step"}}},
	} {
		if ok(q) {
			t.Errorf("accepted %+v", q)
		}
	}
	ended := ChatRowsParams{SubscriptionID: "cs_1", Rows: []ChatRow{}, Ended: true, Queue: &ChatQueue{Items: []ChatQueueItem{}}}
	if ended.Validate() == nil {
		t.Error("accepted a queue on an ended event")
	}
	for _, s := range []string{"", SteerReady, SteerRestart, SteerSetup} {
		if !ValidSteer(s) {
			t.Errorf("rejected steer %q", s)
		}
	}
	if ValidSteer("later") {
		t.Error("accepted an unknown steer")
	}
}

func TestChatSubscribeSessionForScreenQueue(t *testing.T) {
	path := "/home/u/.codex/sessions/2026/11/22/rollout-x.jsonl"
	if spec, _ := LookupAgent(AgentCodex); spec.ChatQueueScreen {
		if e := (&ChatSubscribeParams{SubscriptionID: "cs_1", Agent: AgentCodex, Path: path, Session: "ph-web-1"}).Validate(); e != nil {
			t.Fatal(e)
		}
	}
	// Claude takes it to read the suggestion in its input box (ADR-0119).
	if e := (&ChatSubscribeParams{SubscriptionID: "cs_1", Agent: AgentClaude, Path: "/home/u/.claude/projects/p/x.jsonl", Session: "ph-web-1"}).Validate(); e != nil {
		t.Fatal(e)
	}
	for _, s := range Agents {
		if s.Chat && !s.ChatAPI && !s.ChatSubscribeSession() {
			if e := (&ChatSubscribeParams{SubscriptionID: "cs_1", Agent: s.Kind, Path: "/home/u/x.jsonl", Session: "ph-web-1"}).Validate(); e == nil {
				t.Errorf("%s took a subscription session", s.Kind)
			}
		}
	}
}
