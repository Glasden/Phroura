package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestLaunchProtocolVectors(t *testing.T) {
	vectors := chatSectionVectors(t, "### 6.26 ", "### 6.27 ")
	values := []any{&LaunchSetParams{}, &LaunchSetResult{}, &LaunchGetParams{}, &LaunchGetResult{}, &LaunchGetResult{}, &LaunchStartParams{}, &LaunchStartParams{}, &LaunchStartParams{}, &LaunchStartResult{}}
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
	var set LaunchSetParams
	if err := json.Unmarshal(vectors[0], &set); err != nil || set.Coordinator == nil || set.Coordinator.System != DefaultCoordinatorSystem {
		t.Fatalf("protocol's coordinator example is not DefaultCoordinatorSystem: %v", err)
	}
	for _, a := range defaults.Agents {
		if !slices.Equal(a.Roles, LaunchRoles(a.Kind)) {
			t.Fatalf("protocol's roles for %s = %v, want %v", a.Kind, a.Roles, LaunchRoles(a.Kind))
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
		if ok != a.Sessions {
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

func TestLaunchCoordinator(t *testing.T) {
	for _, a := range Agents {
		want := a.Kind == AgentClaude
		if CanCoordinate(a.Kind) != want || (len(LaunchRoles(a.Kind)) == 1) != want {
			t.Fatalf("CanCoordinate(%s) = %v, want %v", a.Kind, CanCoordinate(a.Kind), want)
		}
		if a.CoordinatorFlag != "" && a.CoordinatorWait != WaitBackground {
			t.Fatalf("%s has a coordinator flag but polls", a.Kind)
		}
	}
	if CanCoordinate("unknown") || LaunchRoles("unknown") != nil {
		t.Fatal("unknown kind can coordinate")
	}
	ok := LaunchStartParams{Agent: AgentClaude, CWD: "~", Role: RoleCoordinator, Resume: "8f3c2a1b-0000-4000-8000-000000000000"}
	if e := ok.Validate(); e != nil {
		t.Fatal(e)
	}
	for _, p := range []LaunchStartParams{
		{Agent: AgentClaude, CWD: "~", Role: "worker"},
		{Agent: AgentCodex, CWD: "~", Role: RoleCoordinator},
		{Agent: AgentAgy, CWD: "~", Role: RoleCoordinator},
	} {
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("invalid role accepted: %+v", p)
		}
	}
	config, _ := DefaultLaunch(AgentClaude)
	// Only whitespace would reach the agent as nothing: command substitution drops
	// the trailing newlines (ADR-0130's V-level 1).
	for _, s := range []string{"", "\n", " \t\n", "a\x00b", "a\xffb", strings.Repeat("a", MaxSpawnSystemBytes+1)} {
		p := LaunchSetParams{Agents: []LaunchConfig{config}, Coordinator: &LaunchCoordinator{System: s}}
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("invalid coordinator text accepted: %q", s[:min(len(s), 8)])
		}
	}
	for _, s := range []string{DefaultCoordinatorSystem, "多行\n说明", strings.Repeat("a", MaxSpawnSystemBytes)} {
		p := LaunchSetParams{Agents: []LaunchConfig{config}, Coordinator: &LaunchCoordinator{System: s}}
		if e := p.Validate(); e != nil {
			t.Fatal(e)
		}
	}
}
