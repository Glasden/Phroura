package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestChatModelRoles: agy's live picker has plain IDs, its own levels, the
// Orchestrator's two roles and the TUI's mode; nothing of it passes for another
// live agent, and nothing of another's for agy (§6.16, §6.23, ADR-0090).
func TestChatModelRoles(t *testing.T) {
	agy, _ := LookupAgent(AgentAgy)
	pi, _ := LookupAgent(AgentPi)
	binding := strings.Repeat("d", 64)
	record := "/home/u/.gemini/antigravity-cli/brain/8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b/.system_generated/logs/transcript_full.jsonl"
	for _, p := range []ChatModelsParams{
		{Session: "ph-web-3", Agent: AgentAgy, TranscriptPath: record},
		{Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, CurrentOnly: true},
	} {
		if p.Validate() != nil {
			t.Errorf("rejected agy target %+v", p)
		}
	}
	for _, p := range []ChatModelsParams{
		{Session: "ph-web-3", Agent: AgentAgy},
		{Session: "ph-web-3", Agent: AgentAgy, TranscriptPath: record, AgentPID: 4321},
		{Session: "ph-web-3", Agent: AgentAgy, AgentSessionID: "8f3c2a1b-0c4d-4e5f-9a6b-7c8d9e0f1a2b"},
		{Session: "ph-web-3", Agent: AgentAgy, TranscriptPath: "relative/transcript_full.jsonl"},
		{Session: "ph-web-3", Agent: AgentAgy, SubscriptionID: "cs_1"},
		{Session: "ph-web-3", Agent: AgentPi, AgentPID: 4321},
	} {
		if p.Validate() == nil {
			t.Errorf("accepted target %+v", p)
		}
	}

	neon := ChatModelOption{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Efforts: []string{"low", "high"}}
	oss := ChatModelOption{ID: "gpt-oss-120b", Name: "GPT-OSS 120B", Efforts: []string{}}
	orch := ChatModelOption{ID: ChatModelOrchestrator, Name: "Orchestrator", Efforts: []string{}}
	hydrogen := ChatModelOption{ID: "gemini-4-hydrogen", Name: "Gemini 4 Hydrogen", Efforts: []string{"xhigh"}}
	current := &ChatModelSelection{ID: ChatModelOrchestrator, Name: "Orchestrator",
		Planner:  &ChatModelRole{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Effort: "high"},
		Executor: &ChatModelRole{Name: "Unlisted Model", Effort: "xhigh"}}
	good := ChatModelsResult{Models: []ChatModelOption{neon, orch, oss, hydrogen}, Current: current, Binding: binding, Mode: "plan",
		Orchestrator: &ChatModelRoleOptions{Planners: []ChatModelOption{neon}, Executors: []ChatModelOption{hydrogen}}}
	if !good.ValidLiveFor(agy) || good.ValidLiveFor(pi) || good.ValidLive() || good.Valid() {
		t.Fatal("agy catalog must pass only as agy's")
	}
	if !(ChatModelsResult{Models: []ChatModelOption{}, Reason: ChatReasonUnknown}).ValidLiveFor(agy) {
		t.Fatal("rejected an empty catalog with a reason")
	}
	for name, mutate := range map[string]func(*ChatModelsResult){
		"no binding":          func(r *ChatModelsResult) { r.Binding = "" },
		"provider id":         func(r *ChatModelsResult) { r.Models[0].ID = "google/gemini" },
		"argument in id":      func(r *ChatModelsResult) { r.Models[0].ID = "gemini --x" },
		"foreign level":       func(r *ChatModelsResult) { r.Models[0].Efforts = []string{"ultra"} },
		"default effort":      func(r *ChatModelsResult) { r.Models[0].DefaultEffort = "low" },
		"nil efforts":         func(r *ChatModelsResult) { r.Models[2].Efforts = nil },
		"orchestrator levels": func(r *ChatModelsResult) { r.Models[1].Efforts = []string{"low"} },
		"roles without item": func(r *ChatModelsResult) {
			r.Models = []ChatModelOption{neon, hydrogen}
			r.Current = nil
			r.Reason = ChatReasonUnknown
		},
		"orchestrator planner": func(r *ChatModelsResult) { r.Orchestrator.Planners = []ChatModelOption{orch} },
		"duplicate planner":    func(r *ChatModelsResult) { r.Orchestrator.Planners = []ChatModelOption{neon, neon} },
		"no executors":         func(r *ChatModelsResult) { r.Orchestrator.Executors = nil },
		"missing executor":     func(r *ChatModelsResult) { r.Current.Executor = nil },
		"orchestrator effort":  func(r *ChatModelsResult) { r.Current.Effort = "high" },
		"anonymous role":       func(r *ChatModelsResult) { r.Current.Executor = &ChatModelRole{Effort: "xhigh"} },
		"role level":           func(r *ChatModelsResult) { r.Current.Planner.Effort = "auto" },
		"roles on plain":       func(r *ChatModelsResult) { r.Current.ID = "gemini-4-neon" },
		"mode control":         func(r *ChatModelsResult) { r.Mode = "plan\x1b[2J" },
		"name control":         func(r *ChatModelsResult) { r.Models[0].Name = "Neon\u202e" },
	} {
		var r ChatModelsResult
		raw, _ := json.Marshal(good)
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		mutate(&r)
		if r.ValidLiveFor(agy) {
			t.Errorf("%s: accepted %+v", name, r)
		}
	}
	plain := &ChatModelSelection{ID: "gpt-oss-120b", Name: "GPT-OSS 120B"}
	if !plain.ValidFor(agy) || plain.ValidFor(pi) || (&ChatModelSelection{ID: "local/smart", Effort: "fast"}).ValidFor(agy) {
		t.Fatal("selections must be validated by agent")
	}

	set := ChatModelParams{Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, Model: ChatModelOrchestrator,
		Planner: &ChatModelRole{ID: "claude-opus-5-5", Effort: "low"}, Executor: &ChatModelRole{ID: "gemini-4-hydrogen"}}
	if err := set.Validate(); err != nil {
		t.Fatalf("rejected orchestrator selection: %v", err)
	}
	single := ChatModelParams{Session: "ph-web-3", Agent: AgentAgy, TranscriptPath: record, Binding: binding, Model: "gemini-4-neon", Effort: "max"}
	if err := single.Validate(); err != nil {
		t.Fatalf("rejected plain selection: %v", err)
	}
	for name, p := range map[string]ChatModelParams{
		"no binding":       {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Model: "gemini-4-neon"},
		"both targets":     {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, TranscriptPath: record, Binding: binding, Model: "gemini-4-neon"},
		"foreign level":    {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, Model: "gemini-4-neon", Effort: "ultra"},
		"command in model": {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, Model: "x\r/clear"},
		"native menu":      {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, NativeMenu: true},
		"roles on plain":   {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, Model: "gemini-4-neon", Planner: &ChatModelRole{ID: "gemini-4-neon"}},
		"missing role":     {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, Model: ChatModelOrchestrator, Planner: &ChatModelRole{ID: "gemini-4-neon"}},
		"role by name":     {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, Model: ChatModelOrchestrator, Planner: &ChatModelRole{ID: "a", Name: "A"}, Executor: &ChatModelRole{ID: "b"}},
		"nested":           {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, Model: ChatModelOrchestrator, Planner: &ChatModelRole{ID: ChatModelOrchestrator}, Executor: &ChatModelRole{ID: "b"}},
		"orchestrator lvl": {Session: "ph-web-3", Agent: AgentAgy, AgentPID: 4321, Binding: binding, Model: ChatModelOrchestrator, Effort: "low", Planner: &ChatModelRole{ID: "a"}, Executor: &ChatModelRole{ID: "b"}},
		"roles for pi":     {Session: "ph-web-3", Agent: AgentPi, TranscriptPath: "/home/u/.pi/agent/sessions/x/y.jsonl", Binding: binding, Model: "p/m", Planner: &ChatModelRole{ID: "a"}},
		"roles for claude": {Session: "ph-web-3", Agent: AgentClaude, Model: "opus", Planner: &ChatModelRole{ID: "a"}},
	} {
		if p.Validate() == nil {
			t.Errorf("%s: accepted %+v", name, p)
		}
	}
}
