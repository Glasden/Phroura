package proto

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestChatModelProtocolVectors(t *testing.T) {
	counts := map[string]int{}
	for _, raw := range chatSectionVectors(t, "### 6.23 ", "### 6.24 ") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var v any = &ChatModelResult{}
		kind := "result"
		if fields["session"] != nil {
			v, kind = &ChatModelParams{}, "params"
		}
		counts[kind]++
		checkChatVector(t, raw, v)
	}
	if want := map[string]int{"params": 11, "result": 10}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("got %v vectors, want %v; review section coverage", counts, want)
	}
	if !slices.Contains(ChannelBMethods, MethodChatModel) {
		t.Fatal("method missing from channel B")
	}
}

func TestChatModelCommands(t *testing.T) {
	claude, _ := LookupAgent(AgentClaude)
	codex, _ := LookupAgent(AgentCodex)
	for _, model := range []string{"default", "opus", "fable", "sonnet", "haiku"} {
		command, ok := ChatModelCommand(claude, ChatModelParams{Model: model})
		if !ok || command != "/model "+model || !ChatModelCommandValid(command) {
			t.Fatalf("model %s: %q %v", model, command, ok)
		}
	}
	for _, effort := range []string{"auto", "low", "medium", "high", "xhigh", "max"} {
		command, ok := ChatModelCommand(claude, ChatModelParams{Effort: effort})
		if !ok || command != "/effort "+effort || !ChatModelCommandValid(command) {
			t.Fatalf("effort %s: %q %v", effort, command, ok)
		}
	}
	for _, on := range []bool{false, true} {
		want := "/effort ultracode off"
		if on {
			want = "/effort ultracode on"
		}
		command, ok := ChatModelCommand(claude, ChatModelParams{Ultracode: &on})
		if !ok || command != want || !ChatModelCommandValid(command) {
			t.Fatalf("ultracode %v: %q %v", on, command, ok)
		}
		p := ChatModelParams{Session: "ph-app-1", Agent: AgentClaude, Ultracode: &on}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, effort := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"} {
		p := ChatModelParams{Session: "external session", Agent: AgentCodex, Model: "provider/gpt-6.1_sol:latest", Effort: effort}
		command, ok := ChatModelCommand(codex, p)
		if !ok || command != "/model provider/gpt-6.1_sol:latest --reasoning="+effort || p.Validate() != nil {
			t.Fatalf("codex %s: %q %v", effort, command, ok)
		}
	}
	// Callers can hold their picker lists without changing the protocol allowlist.
	aliases, efforts := ClaudeChatModelAliases(), ClaudeChatModelEfforts()
	aliases[0], efforts[0] = "injected", "injected"
	if ChatModelCommandValid("/model injected") || ChatModelCommandValid("/effort injected") {
		t.Fatal("mutable command table")
	}
}

func TestChatModelParamsValidation(t *testing.T) {
	on := true
	for mask := 0; mask < 8; mask++ {
		p := ChatModelParams{Session: "ph-app-1", Agent: AgentClaude}
		if mask&1 != 0 {
			p.Model = "opus"
		}
		if mask&2 != 0 {
			p.Effort = "high"
		}
		if mask&4 != 0 {
			p.Ultracode = &on
		}
		want := mask == 1 || mask == 2 || mask == 4
		if (p.Validate() == nil) != want {
			t.Errorf("Claude selection mask %d", mask)
		}
	}
	invalid := []ChatModelParams{
		{Session: "", Agent: AgentClaude, Model: "opus"},
		{Session: "bad.name", Agent: AgentClaude, Model: "opus"},
		{Agent: AgentClaude, Model: "claude-opus-5-5"},
		{Agent: AgentClaude, Model: "opus\n/clear"},
		{Agent: AgentClaude, Effort: "ultra"},
		{Agent: AgentClaude, Effort: "high "},
		{Agent: AgentCodex}, {Agent: AgentCodex, Model: "gpt-6.1-sol"}, {Agent: AgentCodex, Effort: "high"},
		{Agent: AgentCodex, Model: "gpt-6.1-sol", Effort: "auto"},
		{Agent: AgentCodex, Model: "gpt-6.1-sol", Effort: "high", Ultracode: &on},
	}
	for _, model := range []string{"-flag", "gpt model", "gpt\n/clear", "gpt;command", "字", strings.Repeat("x", MaxChatModelIDBytes+1)} {
		invalid = append(invalid, ChatModelParams{Agent: AgentCodex, Model: model, Effort: "high"})
	}
	for _, transcript := range []string{"relative", "/home/u/../record", "/home/u/", "/bad\x00path", "/" + string([]byte{0xff}), "/" + strings.Repeat("x", 16384)} {
		invalid = append(invalid, ChatModelParams{Agent: AgentClaude, Model: "opus", TranscriptPath: transcript})
	}
	for i, p := range invalid {
		if i >= 2 {
			p.Session = "ph-app-1"
		}
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("invalid case %d: %v", i, err)
		}
		if p.TranscriptPath == "" && i >= 2 {
			spec, _ := LookupAgent(p.Agent)
			if _, ok := ChatModelCommand(spec, p); ok {
				t.Errorf("invalid selection %d generated a command", i)
			}
		}
	}
	for _, kind := range []string{"future", AgentGemini, ""} {
		p := ChatModelParams{Session: "ph-app-1", Agent: kind, Model: "opus"}
		if err := p.Validate(); err != nil {
			t.Fatalf("capability left to handler: %v", err)
		}
		spec, _ := LookupAgent(kind)
		if _, ok := ChatModelCommand(spec, p); ok {
			t.Fatal("unsupported agent command")
		}
	}
	for _, command := range []string{"", "/model", "/model opus ", " /model opus", "/model opus\r", "/model claude-opus-5-5", "/effort ultracode", "/effort ultra", "/clear", "/model gpt-6.1-sol --reasoning=high"} {
		if ChatModelCommandValid(command) {
			t.Errorf("invalid fixed command accepted: %q", command)
		}
	}
}
