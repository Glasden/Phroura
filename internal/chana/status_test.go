package chana

import (
	"strings"
	"sync"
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
