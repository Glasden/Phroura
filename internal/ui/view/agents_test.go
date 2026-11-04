package view

import (
	"reflect"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
)

func TestAgentInfos(t *testing.T) {
	seen := map[string]bool{}
	for _, info := range agentInfos {
		spec, ok := proto.LookupAgent(info.Kind)
		if !ok || seen[info.Kind] {
			t.Fatalf("unregistered or duplicate agent info %q", info.Kind)
		}
		seen[info.Kind] = true
		if AgentInfoOf(info.Kind) != info {
			t.Errorf("agent info lookup differs for %q", info.Kind)
		}
		if info.Listed && spec.Sessions && info.ResumeArgs == "" {
			t.Errorf("listed session agent %q has no resume arguments", info.Kind)
		}
	}
	for _, spec := range proto.Agents {
		if !seen[spec.Kind] {
			t.Errorf("no agent info for %q", spec.Kind)
		}
	}
	for _, kind := range []string{"aider", proto.AgentOther, "", "untrusted agent"} {
		want := AgentInfo{Kind: kind, Name: "Agent", Icon: icons.Bot}
		if got := AgentInfoOf(kind); got != want {
			t.Errorf("AgentInfoOf(%q) = %+v, want %+v", kind, got, want)
		}
		if got := (Agent{Kind: kind, Command: "custom"}).ResumeCommand(); got != "" {
			t.Errorf("unregistered kind %q defaults to resume command %q", kind, got)
		}
	}
	want := []Agent{
		{Kind: AgentClaude, Name: "Claude Code", Icon: icons.Claude, Command: "claude", Roots: "~/.claude\n~/.claude-profiles/*"},
		{Kind: AgentCodex, Name: "Codex", Icon: icons.OpenAI, Command: "codex --no-daemon", Roots: "~/.codex"},
		// Listed for its settings and history, without a project-row button (ADR-0009).
		{Kind: proto.AgentPi, Name: "pi", Icon: icons.PiAgent, Command: "pi", Roots: "~/.pi/agent"},
	}
	if got := DefaultAgents(); !reflect.DeepEqual(got, want) {
		t.Errorf("DefaultAgents = %+v, want %+v", got, want)
	}
	if AgentClaude != proto.AgentClaude || AgentCodex != proto.AgentCodex {
		t.Error("view and protocol agent constants differ")
	}
	for _, info := range agentInfos {
		if got := (Agent{Kind: info.Kind}).LaunchCommand(); got != info.Command {
			t.Errorf("default launch for %q = %q, want %q", info.Kind, got, info.Command)
		}
	}
	if got, want := AgentInfoOf(proto.AgentPi), (AgentInfo{Kind: proto.AgentPi, Name: "pi", Icon: icons.PiAgent, Command: "pi", ResumeArgs: "--session {id}", Roots: "~/.pi/agent", Listed: true}); got != want {
		t.Errorf("pi defaults = %+v, want %+v", got, want)
	}
	if got := (Agent{Kind: proto.AgentPi}).ResumeCommand(); got != "pi --session {id}" {
		t.Errorf("pi resume = %q", got)
	}
}

func TestDefaultQuick(t *testing.T) {
	want := []string{AgentClaude, AgentCodex}
	if got := DefaultQuick(); !reflect.DeepEqual(got, want) {
		t.Fatalf("DefaultQuick = %v", got)
	}
	got := DefaultQuick()
	got[0] = QuickShell
	if !reflect.DeepEqual(DefaultQuick(), want) {
		t.Fatal("DefaultQuick returned shared storage")
	}
}
