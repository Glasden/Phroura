package app

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func (f *chatServe) modelAsks() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.agentModelAsks)
}

// TestAgentModels: the preset editor's models are read once a connection, again
// on refresh; a failed refresh keeps the ones before; a new hello forgets them
// and drops what an older one still answers (ADR-0073).
func TestAgentModels(t *testing.T) {
	h := chatApp(t)
	sol := proto.AgentModelOption{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Efforts: []string{"low", "high"}, DefaultEffort: "low"}
	h.f.mu.Lock()
	h.f.agentModels = func(p proto.AgentModelsParams) (proto.AgentModelsResult, error) {
		return proto.AgentModelsResult{Models: []proto.AgentModelOption{sol}}, nil
	}
	h.f.mu.Unlock()
	ask := view.Action{Kind: view.DoAgentModels, Agent: proto.AgentCodex}
	h.a.do(ask)
	if cat := h.a.m.AgentModels[proto.AgentCodex]; !cat.Loading || cat.Loaded {
		t.Fatalf("asking: %+v", cat)
	}
	h.a.do(ask)
	until(t, h.p.drain, func() bool { return h.a.m.AgentModels[proto.AgentCodex].Loaded })
	if cat := h.a.m.AgentModels[proto.AgentCodex]; cat.Failed || cat.Loading || !reflect.DeepEqual(cat.Models, []proto.AgentModelOption{sol}) {
		t.Fatalf("loaded: %+v", cat)
	}
	h.a.do(ask)
	h.p.drain()
	if asks := h.f.modelAsks(); !slices.Equal(asks, []string{proto.AgentCodex}) {
		t.Fatalf("asks %v: once a connection", asks)
	}

	h.f.mu.Lock()
	h.f.agentModels = func(p proto.AgentModelsParams) (proto.AgentModelsResult, error) {
		return proto.AgentModelsResult{}, proto.Errorf(proto.CodeInternalError, "no")
	}
	h.f.mu.Unlock()
	refresh := ask
	refresh.On = true
	h.a.do(refresh)
	until(t, h.p.drain, func() bool { cat := h.a.m.AgentModels[proto.AgentCodex]; return cat.Loaded && !cat.Loading })
	if cat := h.a.m.AgentModels[proto.AgentCodex]; !cat.Failed || !reflect.DeepEqual(cat.Models, []proto.AgentModelOption{sol}) {
		t.Fatalf("failed refresh: %+v", cat)
	}

	// An answer that breaks the protocol's rules is a failure too.
	h.f.mu.Lock()
	h.f.agentModels = func(p proto.AgentModelsParams) (proto.AgentModelsResult, error) {
		return proto.AgentModelsResult{Models: []proto.AgentModelOption{{ID: "bad id"}}}, nil
	}
	h.f.mu.Unlock()
	h.a.do(view.Action{Kind: view.DoAgentModels, Agent: proto.AgentAgy})
	until(t, h.p.drain, func() bool { return h.a.m.AgentModels[proto.AgentAgy].Loaded })
	if cat := h.a.m.AgentModels[proto.AgentAgy]; !cat.Failed || len(cat.Models) != 0 {
		t.Fatalf("invalid answer: %+v", cat)
	}

	// Between a hello and Ready, nothing is asked or kept: the editor asks
	// again once Ready.
	h.c.modelsReady = false
	h.a.do(view.Action{Kind: view.DoAgentModels, Agent: proto.AgentClaude})
	if _, ok := h.a.m.AgentModels[proto.AgentClaude]; ok || len(h.f.modelAsks()) != 3 {
		t.Fatalf("asked before Ready: %v", h.f.modelAsks())
	}
	h.c.modelsReady = true

	h.a.do(view.Action{Kind: view.DoAgentModels, Agent: proto.AgentPi})
	h.a.do(view.Action{Kind: view.DoAgentModels, Agent: "nope"})
	if _, ok := h.a.m.AgentModels[proto.AgentPi]; ok || len(h.f.modelAsks()) != 3 {
		t.Fatalf("asked for a kind without a catalog: %v", h.f.modelAsks())
	}

	hold, answered := make(chan struct{}), make(chan struct{})
	h.f.mu.Lock()
	h.f.agentModels = func(p proto.AgentModelsParams) (proto.AgentModelsResult, error) {
		<-hold
		defer close(answered)
		return proto.AgentModelsResult{Models: []proto.AgentModelOption{sol}}, nil
	}
	h.f.mu.Unlock()
	h.a.do(view.Action{Kind: view.DoAgentModels, Agent: proto.AgentClaude})
	until(t, h.p.drain, func() bool { return len(h.f.modelAsks()) == 4 })
	h.a.resetAgentModels()
	if h.a.m.AgentModels != nil {
		t.Fatal("a hello kept the models")
	}
	close(hold)
	<-answered
	for range 20 {
		h.p.drain()
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := h.a.m.AgentModels[proto.AgentClaude]; ok {
		t.Fatal("an answer to the hello before took effect")
	}

	// A disconnection mid-read forgets the models and ends the read.
	hold = make(chan struct{})
	h.f.mu.Lock()
	h.f.agentModels = func(p proto.AgentModelsParams) (proto.AgentModelsResult, error) {
		<-hold
		return proto.AgentModelsResult{Models: []proto.AgentModelOption{sol}}, nil
	}
	h.f.mu.Unlock()
	h.a.do(refresh)
	until(t, h.p.drain, func() bool { return len(h.f.modelAsks()) == 5 })
	h.a.retire(h.c)
	close(hold)
	if h.a.m.AgentModels != nil {
		t.Fatalf("a disconnection kept the models: %+v", h.a.m.AgentModels)
	}
	for range 20 {
		h.p.drain()
		time.Sleep(5 * time.Millisecond)
	}
	if h.a.m.AgentModels != nil {
		t.Fatalf("a read from before the disconnection took effect: %+v", h.a.m.AgentModels)
	}
}
