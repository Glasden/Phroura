package proto

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestChatModelsProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.16 ")
	if !ok {
		t.Fatal("missing section")
	}
	section, _, _ = strings.Cut(section, "### 6.17 ")
	agy, _ := LookupAgent(AgentAgy)
	var params, result bool
	for line := range strings.Lines(section) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, `{"subscriptionId":`) || strings.HasPrefix(line, `{"session":`) {
			var p ChatModelsParams
			if err := json.Unmarshal([]byte(line), &p); err != nil || p.Validate() != nil {
				t.Fatalf("invalid catalog request: %v", err)
			}
			params = true
		}
		if strings.HasPrefix(line, `{"models":`) {
			var r ChatModelsResult
			if err := json.Unmarshal([]byte(line), &r); err != nil || !r.Valid() && !r.ValidLive() && !r.ValidLiveFor(agy) {
				t.Fatalf("invalid catalog result: %v", err)
			}
			checkChatVector(t, []byte(line), &r)
			result = true
		}
	}
	if !params || !result {
		t.Fatal("catalog vectors incomplete")
	}
}

func TestChatModelsRejectInjectedOptions(t *testing.T) {
	for _, id := range []string{"", "--reasoning=ultra", "model\r/clear", "model --reasoning=ultra", "model\u202e", strings.Repeat("a", MaxChatModelIDBytes+1)} {
		if ValidCodexChatModelID(id) {
			t.Errorf("unsafe model ID accepted: %q", id)
		}
	}
	for _, m := range []ChatModelOption{
		{ID: "model"},
		{ID: "model", Efforts: []string{ChatEffortAuto}},
		{ID: "model", Efforts: []string{ChatEffortHigh, ChatEffortHigh}},
		{ID: "model", Efforts: []string{ChatEffortHigh}, DefaultEffort: ChatEffortUltra},
		{ID: "model", Efforts: []string{ChatEffortHigh}, Tiers: []string{"priority", "priority"}},
		{ID: "model", Efforts: []string{ChatEffortHigh}, Tiers: []string{"Bad-Tier"}},
		{ID: "model", Efforts: []string{ChatEffortHigh}, Tiers: []string{strings.Repeat("a", 33)}},
	} {
		if m.Valid() {
			t.Errorf("invalid option accepted: %+v", m)
		}
	}
	valid := ChatModelOption{ID: "openrouter/model:free", Efforts: []string{ChatEffortHigh, ChatEffortUltra}, DefaultEffort: ChatEffortHigh, Tiers: []string{"priority", "future_tier"}}
	if !(ChatModelsResult{Models: []ChatModelOption{valid}}).Valid() || (ChatModelsResult{Models: []ChatModelOption{valid, valid}}).Valid() {
		t.Fatal("failed to accept a valid catalog or reject duplicate IDs")
	}
}

func TestLiveChatModelTargetsAndSelections(t *testing.T) {
	binding := strings.Repeat("a", 64)
	open := ChatModelParams{Session: "ph-test-1", Agent: AgentOpenCode, AgentPID: 123, Binding: binding, NativeMenu: true}
	if open.Validate() != nil {
		t.Fatal("home menu rejected")
	}
	for _, mutate := range []func(*ChatModelParams){
		func(p *ChatModelParams) { p.AgentSessionID = "ses_existing" },
		func(p *ChatModelParams) { p.Binding = "stale" },
		func(p *ChatModelParams) { p.Effort = "high" },
		func(p *ChatModelParams) { p.TranscriptPath = "/tmp/other" },
		func(p *ChatModelParams) { p.NativeMenu = false; p.Model = "no-provider" },
	} {
		bad := open
		mutate(&bad)
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid target or selection %+v", bad)
		}
	}
	options := []ChatModelOption{{ID: "provider/family/model", Efforts: []string{"custom-high", "off"}}, {ID: "local/plain", Efforts: []string{}}}
	r := ChatModelsResult{Current: &ChatModelSelection{ID: "local/plain"}, Models: options, Binding: binding}
	if !r.ValidLive() || r.Valid() {
		t.Fatal("live options and Codex command options must be validated independently")
	}
	r.Models[0].Efforts = []string{"safe\u202Ereversed"}
	if r.ValidLive() {
		t.Fatal("accepted format control in a variant")
	}
	pi, _ := LookupAgent(AgentPi)
	if _, ok := ChatModelCommand(pi, ChatModelParams{Model: "provider/model", Effort: "high"}); ok {
		t.Fatal("generated a PTY command for Pi")
	}
}

// TestCodexPaneCatalog: before its first message Codex's catalog is read by pane, and
// may tell the model its status line shows; nothing else goes with it (ADR-0082).
func TestCodexPaneCatalog(t *testing.T) {
	pane := ChatModelsParams{Session: "ph-web-2", Agent: AgentCodex, CurrentOnly: true}
	if pane.Validate() != nil {
		t.Fatal("pane target rejected")
	}
	for _, bad := range []ChatModelsParams{
		{Session: "ph-web-2", Agent: AgentCodex, SubscriptionID: "cs_1"},
		{Session: "ph-web-2", Agent: AgentCodex, TranscriptPath: "/home/u/.codex/sessions/2026/11/18/rollout-x.jsonl"},
		{Session: "ph-web-2", Agent: AgentCodex, AgentPID: 12},
		{Session: "ph-web-2", Agent: AgentCodex, AgentSessionID: "ses_1"},
		{Session: "ph-web-2", Agent: AgentClaude},
	} {
		if bad.Validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	option := ChatModelOption{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Efforts: []string{ChatEffortHigh}}
	good := ChatModelsResult{Models: []ChatModelOption{option}, Current: &ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: ChatEffortHigh}}
	if !good.Valid() || !(ChatModelsResult{Models: []ChatModelOption{}, Current: good.Current}).Valid() {
		t.Fatal("rejected a pane catalog with its current model")
	}
	for _, current := range []*ChatModelSelection{
		{ID: "gpt-6.1-sol"},
		{ID: "gpt-6.1-sol", Effort: ChatEffortAuto},
		{ID: "--reasoning=ultra", Effort: ChatEffortHigh},
		{ID: "gpt-6.1-sol", Name: "GPT\x1b[2J", Effort: ChatEffortHigh},
		{ID: "gpt-6.1-sol", Effort: ChatEffortHigh, Speed: ChatSpeedFast},
		{ID: "gpt-6.1-sol", Effort: ChatEffortHigh, Speed: "flex"},
	} {
		r := good
		r.Current = current
		if r.Valid() {
			t.Errorf("accepted current %+v", current)
		}
	}
	for _, mutate := range []func(*ChatModelsResult){
		func(r *ChatModelsResult) { r.Binding = strings.Repeat("a", 64) },
		func(r *ChatModelsResult) { r.Reason = "modelConflict" },
	} {
		r := good
		mutate(&r)
		if r.Valid() {
			t.Errorf("accepted a live field: %+v", r)
		}
	}
}
