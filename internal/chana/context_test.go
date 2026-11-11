package chana

import (
	"strings"
	"sync"
	"testing"

	"phroura/internal/proto"
)

func TestAgentContext(t *testing.T) {
	var mu sync.Mutex
	var got []Context
	h := newHarness(t, nil, func(a *Channel) {
		a.opts.OnContext = func(c Context) { mu.Lock(); defer mu.Unlock(); got = append(got, c) }
	})
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil || strings.Join(res.Methods, ",") != "ping,request.wait,request.cancel,agent.context" {
		t.Fatal(res, err)
	}
	threshold := 367000
	p := proto.AgentContextParams{Agent: proto.ContextAgent{Kind: proto.AgentClaude, SessionID: "8f3c2a"}, Context: proto.AgentContext{Window: 1000000, CompactWindow: 400000, AutoCompact: true, Threshold: &threshold}}
	// More than a minute's display quota must still pass: context is exempt.
	for i := 0; i < 35; i++ {
		var result map[string]any
		if err := call(t, c, proto.MethodAgentContext, p, &result); err != nil || len(result) != 0 {
			t.Fatal(i, result, err)
		}
	}
	wantCode(t, call(t, c, proto.MethodAgentContext, proto.AgentContextParams{}, nil), proto.CodeInvalidParams)
	other := h.dial(t)
	if err := call(t, other, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken, Origin: proto.Origin{PID: 1, CWD: "/", Via: proto.ViaHook}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(t, other, proto.MethodAgentContext, p, nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(got) != 35 || got[0].Session.Name != "ph-test-1" || got[0].Params.Agent != p.Agent || got[0].Origin.PID != 4242 || got[0].Params.Context.Threshold == nil || *got[0].Params.Context.Threshold != threshold {
		t.Fatalf("passed on %+v", got)
	}
	mu.Unlock()
	for _, event := range func() []Event { events, _ := h.rec.snapshot(); return events }() {
		if event.Method == proto.MethodAgentContext && event.Summary != "" {
			t.Fatal("context activity exposed parameters")
		}
	}
	unoffered := newHarness(t, nil, nil).helloed(t)
	wantCode(t, call(t, unoffered, proto.MethodAgentContext, p, nil), proto.CodeMethodNotFound)
}
