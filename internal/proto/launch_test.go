package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestLaunchProtocolVectors(t *testing.T) {
	vectors := chatSectionVectors(t, "### 6.26 ", "## 7.")
	values := []any{&LaunchSetParams{}, &LaunchSetResult{}, &LaunchGetParams{}, &LaunchGetResult{}, &LaunchGetResult{}, &LaunchStartParams{}, &LaunchStartParams{}, &LaunchStartResult{}}
	if len(vectors) != len(values) {
		t.Fatalf("vectors = %d, want %d", len(vectors), len(values))
	}
	for i, raw := range vectors {
		checkChatVector(t, raw, values[i])
	}
	var defaults LaunchGetResult
	if err := json.Unmarshal(vectors[4], &defaults); err != nil {
		t.Fatal(err)
	}
	for _, a := range defaults.Agents {
		d, ok := DefaultLaunch(a.Kind)
		if !ok || a.Command != d.Command || a.Resume != d.Resume || !slices.Equal(a.Roots, d.Roots) || a.Source != "default" {
			t.Fatalf("default differs from protocol: %s", a.Kind)
		}
	}
	for _, method := range []string{MethodLaunchSet, MethodLaunchGet, MethodLaunchStart} {
		if !slices.Contains(ChannelBMethods, method) {
			t.Fatalf("missing method %s", method)
		}
	}
}

func TestLaunchDefaultsCoverAgents(t *testing.T) {
	for _, a := range Agents {
		d, ok := DefaultLaunch(a.Kind)
		if ok != (a.Kind != AgentGemini) {
			t.Fatalf("default coverage for %s = %v", a.Kind, ok)
		}
		if ok && d.Validate() != nil {
			t.Fatalf("invalid defaults for %s", a.Kind)
		}
	}
	d, _ := DefaultLaunch(AgentClaude)
	d.Roots[0] = "changed"
	again, _ := DefaultLaunch(AgentClaude)
	if again.Roots[0] == "changed" {
		t.Fatal("defaults share roots with callers")
	}
}

func TestLaunchValidation(t *testing.T) {
	config, _ := DefaultLaunch(AgentClaude)
	for _, change := range []func(*LaunchConfig){
		func(a *LaunchConfig) { a.Kind = AgentGemini },
		func(a *LaunchConfig) { a.Command = "" },
		func(a *LaunchConfig) { a.Command = strings.Repeat("a", 4096) },
		func(a *LaunchConfig) { a.Command = "x\ny" },
		func(a *LaunchConfig) { a.Command = "x\u202ey" },
		func(a *LaunchConfig) { a.Command = "x\xff" },
		func(a *LaunchConfig) { a.Resume = "x\ny" },
		func(a *LaunchConfig) { a.Roots = []string{"relative"} },
		func(a *LaunchConfig) { a.Roots = []string{"/x\ny"} },
		func(a *LaunchConfig) { a.Roots = []string{"/" + strings.Repeat("a", 4096)} },
		func(a *LaunchConfig) { a.Roots = make([]string, MaxSessionRoots+1) },
	} {
		a := config
		change(&a)
		if e := (&LaunchSetParams{Agents: []LaunchConfig{a}}).Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("invalid settings accepted")
		}
	}
	for _, p := range []LaunchSetParams{
		{Agents: []LaunchConfig{config, config}},
		{Agents: []LaunchConfig{config}, Order: []string{AgentCodex}},
		{Agents: []LaunchConfig{config}, Order: []string{AgentClaude, AgentClaude}},
	} {
		if p.Validate() == nil {
			t.Fatal("invalid set accepted")
		}
	}
	for _, change := range []func(*LaunchStartParams){
		func(p *LaunchStartParams) { p.Agent = AgentGemini },
		func(p *LaunchStartParams) { p.Agent = "unknown" },
		func(p *LaunchStartParams) { p.Resume = "bad;id" },
		func(p *LaunchStartParams) { p.Resume = "-option" },
		func(p *LaunchStartParams) { p.CWD = "relative" },
		func(p *LaunchStartParams) { p.CWD = "/a\x00" },
		func(p *LaunchStartParams) { p.Cols = -1 },
		func(p *LaunchStartParams) { p.Rows = MaxTmuxWindowSize + 1 },
	} {
		p := LaunchStartParams{Agent: AgentClaude, CWD: "~"}
		change(&p)
		if p.Validate() == nil {
			t.Fatal("invalid start accepted")
		}
	}
	for _, a := range []LaunchConfig{
		{Kind: AgentClaude, Command: strings.Repeat("a", 4095), Resume: strings.Repeat("a", 4096)},
		{Kind: AgentClaude, Command: "claude", Resume: "no-placeholder", Roots: []string{"~", "/srv/*", "~/profiles/*"}},
	} {
		if e := a.Validate(); e != nil {
			t.Fatal(e)
		}
	}
}
