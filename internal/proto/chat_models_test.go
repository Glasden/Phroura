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
		if strings.HasPrefix(line, `{"subscriptionId":`) {
			var p ChatModelsParams
			if err := json.Unmarshal([]byte(line), &p); err != nil || p.Validate() != nil {
				t.Fatalf("invalid catalog request: %v", err)
			}
			params = true
		}
		if strings.HasPrefix(line, `{"models":`) {
			var r ChatModelsResult
			if err := json.Unmarshal([]byte(line), &r); err != nil || !r.Valid() {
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
