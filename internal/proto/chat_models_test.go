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
			if err := json.Unmarshal([]byte(line), &r); err != nil || (r.Current == nil && !r.Valid() || r.Current != nil && !r.ValidLive()) {
				t.Fatalf("invalid catalog result: %v", err)
			}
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
	} {
		if m.Valid() {
			t.Errorf("invalid option accepted: %+v", m)
		}
	}
	valid := ChatModelOption{ID: "openrouter/model:free", Efforts: []string{ChatEffortHigh, ChatEffortUltra}, DefaultEffort: ChatEffortHigh}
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
