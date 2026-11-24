package proto

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestAgentModelsProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.27 ")
	if !ok {
		t.Fatal("missing section")
	}
	section, _, _ = strings.Cut(section, "### 6.28 ")
	var params, results int
	for line := range strings.Lines(section) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, `{"agent":`) {
			var p AgentModelsParams
			if err := json.Unmarshal([]byte(line), &p); err != nil || p.Validate() != nil {
				t.Fatalf("invalid request %s: %v", line, err)
			}
			params++
		}
		if strings.HasPrefix(line, `{"models":`) {
			var r AgentModelsResult
			if err := json.Unmarshal([]byte(line), &r); err != nil || !r.Valid() {
				t.Fatalf("invalid result %s: %v", line, err)
			}
			results++
		}
	}
	if params != 1 || results != 4 {
		t.Fatalf("vectors: %d requests, %d results", params, results)
	}
	if !strings.Contains(section, "`"+MethodAgentModels+"`") {
		t.Fatal("section does not name the method")
	}
}

func TestAgentModelsValidation(t *testing.T) {
	if (&AgentModelsParams{Agent: "nope"}).Validate() == nil || (&AgentModelsParams{Agent: AgentGemini}).Validate() != nil {
		t.Fatal("params: unregistered kinds are invalid, registered ones are the handler's")
	}
	for _, m := range []AgentModelOption{
		{},
		{ID: "model x"},
		{ID: "model\r/clear"},
		{ID: strings.Repeat("a", 129)},
		{ID: "model", Name: "model"},
		{ID: "model", Name: "bad\u0007"},
		{ID: "model", Efforts: []string{"High"}},
		{ID: "model", Efforts: []string{"high", "high"}},
		{ID: "model", Efforts: []string{"high"}, DefaultEffort: "low"},
		{ID: "model", DefaultEffort: "low"},
		{ID: "model", Tiers: []string{"Priority"}},
		{ID: "model", Tiers: []string{"ultra-fast"}},
		{ID: "model", Tiers: []string{""}},
		{ID: "model", Tiers: []string{strings.Repeat("a", 33)}},
		{ID: "model", Tiers: []string{"priority", "priority"}},
	} {
		if m.Valid() {
			t.Errorf("invalid option accepted: %+v", m)
		}
	}
	many := make([]string, MaxAgentModelEfforts+1)
	for i := range many {
		many[i] = strings.Repeat("e", i+1)
	}
	if (AgentModelOption{ID: "model", Efforts: many}).Valid() {
		t.Error("too many efforts accepted")
	}
	if (AgentModelOption{ID: "model", Tiers: many[:MaxAgentModelTiers+1]}).Valid() || !(AgentModelOption{ID: "model", Tiers: many[:MaxAgentModelTiers]}).Valid() {
		t.Error("tiers: at most MaxAgentModelTiers")
	}
	valid := AgentModelOption{ID: "claude-fable-5-2[1m]", Name: "Fable", Efforts: []string{"low", "ultra"}, DefaultEffort: "low", Tiers: []string{"priority", "ultra_fast"}}
	if !valid.Valid() || !(AgentModelsResult{Models: []AgentModelOption{valid}}).Valid() || (AgentModelsResult{Models: []AgentModelOption{valid, valid}}).Valid() {
		t.Fatal("failed to accept a valid catalog or reject duplicate IDs")
	}
	if (AgentModelsResult{}).Valid() || !(AgentModelsResult{Models: []AgentModelOption{}}).Valid() {
		t.Fatal("models must be an array, possibly empty")
	}
	if (AgentModelsResult{Models: make([]AgentModelOption, MaxAgentModels+1)}).Valid() {
		t.Fatal("too many models accepted")
	}
}

func TestAgentModelCatalogKinds(t *testing.T) {
	var kinds []string
	for _, spec := range Agents {
		if spec.ModelCatalog {
			kinds = append(kinds, spec.Kind)
		}
	}
	if want := []string{AgentClaude, AgentCodex, AgentAgy}; !slices.Equal(kinds, want) {
		t.Fatalf("ModelCatalog kinds = %v, want %v", kinds, want)
	}
	aliases := ClaudeModelAliases()
	if !(AgentModelsResult{Models: aliases}).Valid() || slices.ContainsFunc(aliases, func(m AgentModelOption) bool { return m.ID == "default" }) {
		t.Fatalf("aliases: %+v", aliases)
	}
	aliases[0].ID = "changed"
	if ClaudeModelAliases()[0].ID != "opus" {
		t.Fatal("ClaudeModelAliases shares its table")
	}
}
