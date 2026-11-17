package view

import (
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
)

func TestLaunchDefaultsMatchProto(t *testing.T) {
	for _, info := range agentInfos {
		launch, ok := proto.DefaultLaunch(info.Kind)
		if !ok {
			continue
		}
		if info.Command != launch.Command || info.Roots != strings.Join(launch.Roots, "\n") || info.Command+" "+info.ResumeArgs != launch.Resume {
			t.Errorf("%s launch defaults differ from proto", info.Kind)
		}
		if got := (Agent{Kind: info.Kind, Command: "custom"}).ResumeCommand(); got != "custom "+info.ResumeArgs {
			t.Errorf("%s custom launch does not carry through to resume", info.Kind)
		}
	}
}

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
		{Kind: proto.AgentAgy, Name: "Antigravity", Icon: icons.Antigravity, Command: "agy", Roots: "~/.gemini"},
		{Kind: proto.AgentOpenCode, Name: "OpenCode", Icon: icons.OpenCode, Command: "opencode"},
	}
	if got := DefaultAgents(); !reflect.DeepEqual(got, want) {
		t.Errorf("DefaultAgents = %+v, want %+v", got, want)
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
	if got := (Agent{Kind: proto.AgentAgy}).ResumeCommand(); got != "agy --conversation {id}" {
		t.Errorf("agy resume = %q", got)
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

func expectedExec(kind string) (string, string) {
	switch kind {
	case proto.AgentClaude:
		return `claude -p --output-format json < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`, `claude -p --output-format json --resume {id} < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`
	case proto.AgentCodex:
		return `codex exec --skip-git-repo-check -o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`, `codex exec --skip-git-repo-check resume {id} -o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`
	case proto.AgentAgy:
		return `agy --output-format json -p "$(cat "$PHROURA_PROMPT_FILE")" > "$PHROURA_RESULT_FILE"`, `agy --output-format json --conversation {id} -p "$(cat "$PHROURA_PROMPT_FILE")" > "$PHROURA_RESULT_FILE"`
	}
	return "", ""
}

func TestAgentSpawnTemplates(t *testing.T) {
	for _, info := range agentInfos {
		tmpl := info.Spawn
		wantCommand, wantResume := expectedExec(info.Kind)
		if tmpl == nil {
			if wantCommand != "" || wantResume != "" {
				t.Errorf("%s has exec commands without a template", info.Kind)
			}
			continue
		}
		if command := presetLine(tmpl.ExecProgram, tmpl.ExecArgs, tmpl.ExecTail); command != wantCommand {
			t.Errorf("%s exec template = %q, want %q", info.Kind, command, wantCommand)
		}
		if resume := presetLine(tmpl.ExecProgram, tmpl.ExecArgs, tmpl.ExecResume, tmpl.ExecTail); resume != wantResume {
			t.Errorf("%s resume template = %q, want %q", info.Kind, resume, wantResume)
		}
		if !reflect.DeepEqual(tmpl.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) {
			t.Errorf("%s effort suggestions differ: %v", info.Kind, tmpl.Efforts)
		}
		for _, permission := range tmpl.Permissions {
			for _, dangerous := range tmpl.Dangerous {
				if permission == dangerous {
					t.Errorf("%s offers dangerous permission %q", info.Kind, permission)
				}
			}
		}
	}
	for _, kind := range []string{proto.AgentPi, proto.AgentGemini} {
		if AgentInfoOf(kind).Spawn != nil {
			t.Errorf("%s must only support raw presets", kind)
		}
	}
}
