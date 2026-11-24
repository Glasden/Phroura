package chana

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"phroura/internal/proto"
)

// TestSessionStatus checks session.status (§5.5): offered only with
// OnStatus; a valid one is passed on with the session its origin resolved
// to; one for no session succeeds doing nothing; invalid params are
// refused; and its Events have no summary, as hooks send one per tool use.
func TestSessionStatus(t *testing.T) {
	var mu sync.Mutex
	var got []Status
	h := newHarness(t, nil, func(a *Channel) {
		a.opts.OnStatus = func(s Status) {
			mu.Lock()
			got = append(got, s)
			mu.Unlock()
		}
	})
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Methods, ",") != "ping,request.wait,request.cancel,session.status" {
		t.Errorf("methods %v", res.Methods)
	}
	p := proto.SessionStatusParams{State: proto.StateWaiting, Message: "needs approval",
		Agent: &proto.StatusAgent{Kind: proto.AgentClaude, SessionID: "8f3c2a", CWD: "/home/u/proj"}}
	var r map[string]any
	if err := call(t, c, proto.MethodSessionStatus, p, &r); err != nil || len(r) != 0 {
		t.Fatalf("session.status: %v %v", r, err)
	}
	wantCode(t, call(t, c, proto.MethodSessionStatus, proto.SessionStatusParams{State: "busy"}, nil), proto.CodeInvalidParams)
	// The token copied into the message does not get past the channel.
	leak := proto.SessionStatusParams{State: proto.StateWaiting, Message: "paste " + testToken + " here"}
	if err := call(t, c, proto.MethodSessionStatus, leak, &r); err != nil {
		t.Fatal(err)
	}

	// A hello whose origin resolves to no session.
	other := h.dial(t)
	if err := call(t, other, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken,
		Origin: proto.Origin{PID: 1, CWD: "/", Via: proto.ViaHook}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(t, other, proto.MethodSessionStatus, proto.SessionStatusParams{State: proto.StateIdle}, nil); err != nil {
		t.Fatalf("session.status without a session: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0].Session.Name != "ph-test-1" || got[0].Params.State != proto.StateWaiting ||
		got[0].Params.Message != "needs approval" || got[0].Params.Agent.SessionID != "8f3c2a" || got[0].Origin.PID != 4242 {
		t.Fatalf("passed on %+v", got)
	}
	if m := got[1].Params.Message; strings.Contains(m, testToken) || m != "paste [redacted] here" {
		t.Errorf("the token passed on in %q", m)
	}
	events, _ := h.rec.snapshot()
	for _, e := range events {
		if e.Method == proto.MethodSessionStatus && e.Summary != "" {
			t.Errorf("a session.status Event has the summary %q", e.Summary)
		}
	}
}

// TestSessionStatusNotOffered checks that without OnStatus the method is
// unknown.
func TestSessionStatusNotOffered(t *testing.T) {
	h := newHarness(t, nil, nil)
	c := h.helloed(t)
	wantCode(t, call(t, c, proto.MethodSessionStatus, proto.SessionStatusParams{State: proto.StateIdle}, nil), proto.CodeMethodNotFound)
}

// TestAgentModel checks agent.model (§5.5, ADR-0037) as TestSessionStatus does
// session.status: offered only with OnModel, passed on with the resolved session,
// invalid params refused, and the token kept off what the Chat shows.
func TestAgentModel(t *testing.T) {
	var mu sync.Mutex
	var got []Model
	h := newHarness(t, nil, func(a *Channel) {
		a.opts.OnModel = func(m Model) {
			mu.Lock()
			got = append(got, m)
			mu.Unlock()
		}
	})
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Methods, ",") != "ping,request.wait,request.cancel,agent.model" {
		t.Errorf("methods %v", res.Methods)
	}
	const record = "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"
	agent := proto.ModelAgent{Kind: proto.AgentClaude, SessionID: "8f3c2a", TranscriptPath: record}
	p := proto.AgentModelParams{Agent: agent, Model: proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: proto.ChatEffortHigh}}
	var r map[string]any
	if err := call(t, c, proto.MethodAgentModel, p, &r); err != nil || len(r) != 0 {
		t.Fatalf("agent.model: %v %v", r, err)
	}
	wantCode(t, call(t, c, proto.MethodAgentModel, proto.AgentModelParams{Agent: agent}, nil), proto.CodeInvalidParams)
	leak := proto.AgentModelParams{Agent: agent, Model: proto.ChatModel{ID: "x" + testToken, Name: "is " + testToken, Effort: proto.ChatEffortLow}}
	if err := call(t, c, proto.MethodAgentModel, leak, &r); err != nil {
		t.Fatal(err)
	}
	// Nothing left of it once the token is out: not passed on.
	if err := call(t, c, proto.MethodAgentModel, proto.AgentModelParams{Agent: agent, Model: proto.ChatModel{ID: testToken}}, &r); err != nil {
		t.Fatal(err)
	}

	other := h.dial(t)
	if err := call(t, other, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken,
		Origin: proto.Origin{PID: 1, CWD: "/", Via: proto.ViaHook}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(t, other, proto.MethodAgentModel, p, nil); err != nil {
		t.Fatalf("agent.model without a session: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 || got[0].Session.Name != "ph-test-1" || got[0].Params != p || got[0].Origin.PID != 4242 {
		t.Fatalf("passed on %+v", got)
	}
	if m := got[1].Params.Model; m.ID != "" || m.Name != "is [redacted]" || m.Effort != proto.ChatEffortLow {
		t.Errorf("the token passed on in %+v", m)
	}
	events, _ := h.rec.snapshot()
	for _, e := range events {
		if e.Method == proto.MethodAgentModel && e.Summary != "" {
			t.Errorf("an agent.model Event has the summary %q", e.Summary)
		}
	}
	unoffered := newHarness(t, nil, nil).helloed(t)
	wantCode(t, call(t, unoffered, proto.MethodAgentModel, p, nil), proto.CodeMethodNotFound)
}

// TestReportsBeforeRoutesAreReady checks that before the terminal knows its
// sessions, a report resolving to no session fails with not_ready instead of
// succeeding unseen: the helper caches what succeeded and would not tell the
// terminal again (§5.5). Once ready, one for no session succeeds as before.
func TestReportsBeforeRoutesAreReady(t *testing.T) {
	var ready atomic.Bool
	var mu sync.Mutex
	var passed []string
	note := func(m string) { mu.Lock(); passed = append(passed, m); mu.Unlock() }
	h := newHarness(t, nil, func(a *Channel) {
		a.opts.RoutesReady = ready.Load
		session := a.opts.Session
		a.opts.Session = func(o proto.Origin) *proto.SessionInfo {
			if !ready.Load() {
				return nil
			}
			return session(o)
		}
		a.opts.OnStatus = func(Status) { note(proto.MethodSessionStatus) }
		a.opts.OnModel = func(Model) { note(proto.MethodAgentModel) }
		a.opts.OnContext = func(Context) { note(proto.MethodAgentContext) }
	})
	threshold := 367000
	reports := []struct {
		method string
		params any
	}{
		{proto.MethodSessionStatus, proto.SessionStatusParams{State: proto.StateIdle}},
		{proto.MethodAgentModel, proto.AgentModelParams{Agent: proto.ModelAgent{Kind: proto.AgentClaude, TranscriptPath: "/home/u/.claude/projects/p/8f3c2a.jsonl"}, Model: proto.ChatModel{ID: "claude-opus-5-5"}}},
		{proto.MethodAgentContext, proto.AgentContextParams{Agent: proto.ContextAgent{Kind: proto.AgentClaude, SessionID: "8f3c2a"}, Context: proto.AgentContext{Window: 1000000, CompactWindow: 400000, AutoCompact: true, Threshold: &threshold}}},
	}
	c := h.dial(t)
	if _, err := hello(t, c, testToken, proto.Version); err != nil {
		t.Fatal(err)
	}
	for _, r := range reports {
		wantCode(t, call(t, c, r.method, r.params, nil), proto.CodeNotReady)
	}
	ready.Store(true)
	for _, r := range reports {
		if err := call(t, c, r.method, r.params, nil); err != nil {
			t.Fatalf("%s once ready: %v", r.method, err)
		}
	}
	other := h.dial(t)
	if err := call(t, other, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken,
		Origin: proto.Origin{PID: 1, CWD: "/", Via: proto.ViaHook}}, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range reports {
		if err := call(t, other, r.method, r.params, nil); err != nil {
			t.Fatalf("%s for no session once ready: %v", r.method, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(passed, ",") != "session.status,agent.model,agent.context" {
		t.Fatalf("passed on %v", passed)
	}
}
