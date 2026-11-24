package helper

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

const agyAgentModelFixture = `Fetching available models...
gemini-4-argon-medium	Gemini 4 Argon (Medium)
gemini-4-argon-high	Gemini 4 Argon (High)
gemini-4-argon-low	Gemini 4 Argon (Low)
gemini-4-hydrogen-high	Gemini 4 Hydrogen (High)
gemini-4-hydrogen-xhigh	Gemini 4 Hydrogen (XHigh)
gemini-4-hydrogen-medium	Gemini 4 Hydrogen (Medium)
gemini-4-hydrogen-low	Gemini 4 Hydrogen (Low)
gemini-pro-orchestrator-g1-pro	Orchestrator (Argon)
gemini-3.8-flash-high	Gemini 3.8 Flash (High)
gemini-3.8-flash-medium	Gemini 3.8 Flash (Medium)
gemini-3.8-flash-low	Gemini 3.8 Flash (Low)
claude-opus-5-5-low	Claude Opus 5.5 (Low)
claude-opus-5-5-medium	Claude Opus 5.5 (Medium)
claude-opus-5-5-high	Claude Opus 5.5 (High)
claude-sonnet-5-5-low	Claude Sonnet 5.5 (Low)
claude-sonnet-5-5-medium	Claude Sonnet 5.5 (Medium)
claude-sonnet-5-5-high	Claude Sonnet 5.5 (High)
gpt-oss-120b-medium	GPT-OSS 120B (Medium)
`

func TestAgyAgentModelGrouping(t *testing.T) {
	want := []proto.AgentModelOption{
		{ID: "gemini-4-argon", Name: "Gemini 4 Argon", Efforts: []string{"low", "medium", "high"}},
		{ID: "gemini-4-hydrogen", Name: "Gemini 4 Hydrogen", Efforts: []string{"low", "medium", "high", "xhigh"}},
		{ID: "gemini-pro-orchestrator-g1-pro", Name: "Orchestrator (Argon)"},
		{ID: "gemini-3.8-flash", Name: "Gemini 3.8 Flash", Efforts: []string{"low", "medium", "high"}},
		{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Efforts: []string{"low", "medium", "high"}},
		{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Efforts: []string{"low", "medium", "high"}},
		{ID: "gpt-oss-120b", Name: "GPT-OSS 120B", Efforts: []string{"medium"}},
	}
	if got := parseAgyAgentModelCatalog(agyAgentModelFixture); !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %#v, want %#v", got, want)
	}
}

func TestAgyAgentModelGroupingEdges(t *testing.T) {
	input := "ignored\nfamily\tFirst Name\nfamily-high\tLater (High)\nfamily-low\tLater (Low)\nfamily-high\tDuplicate\n" +
		"other-max\tOther (Argon)\nother\tOther Bare\n-high\t-high\n" +
		"id with spaces-high\tBad\nextra\tToo\tMany\nsame\tsame\nunsafe-high\tBad\x00Name\n" +
		"carriage-medium\tCarriage (mEdIuM)\r\n"
	want := []proto.AgentModelOption{
		{ID: "family", Name: "First Name", Efforts: []string{"low", "high"}},
		{ID: "other", Name: "Other (Argon)", Efforts: []string{"max"}},
		{ID: "-high"}, {ID: "same"}, {ID: "unsafe", Efforts: []string{"high"}},
		{ID: "carriage", Name: "Carriage", Efforts: []string{"medium"}},
	}
	if got := parseAgyAgentModelCatalog(input); !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %#v, want %#v", got, want)
	}
}

func TestAgyAgentModelFamilyIDLimit(t *testing.T) {
	id := strings.Repeat("a", 128)
	want := []proto.AgentModelOption{{ID: id, Name: "Long", Efforts: []string{"high"}}}
	if got := parseAgyAgentModelCatalog(id + "-high\tLong (High)\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %#v, want %#v", got, want)
	}
}

func TestAgentModelResultValidationAndLimits(t *testing.T) {
	input := []proto.AgentModelOption{{ID: "invalid id"}, {ID: "bad", Efforts: []string{"UPPER"}}, {ID: "one"}, {ID: "one", Name: "Duplicate"}}
	for i := 0; i < proto.MaxAgentModels+5; i++ {
		input = append(input, proto.AgentModelOption{ID: fmt.Sprintf("model-%d", i)})
	}
	got := agentModelsResult(input)
	if !got.Valid() || len(got.Models) != proto.MaxAgentModels || got.Models[0].ID != "one" || got.Models[1].ID != "model-0" {
		t.Fatalf("result = %#v", got)
	}
	if got := agentModelsResult(nil); !got.Valid() || got.Models == nil || len(got.Models) != 0 {
		t.Fatalf("empty result = %#v", got)
	}
}

func TestCodexAgentModelParser(t *testing.T) {
	input := `{"models":[
		{"slug":"late","visibility":"list","priority":3},
		{"slug":"all[1m]","display_name":"All","visibility":"list","priority":1,"default_reasoning_level":"ultra","supported_reasoning_levels":[{"effort":"none"},{"effort":"minimal"},{"effort":"ultra"},{"effort":"low"},{"effort":"low"},{"effort":"bad-value"},{"effort":"UPPER"}]},
		{"slug":"noeffort","display_name":"noeffort","visibility":"list","priority":1,"default_reasoning_level":"high","supported_reasoning_levels":[{"effort":"invalid!"}]},
		{"slug":"late","display_name":"Duplicate","visibility":"list","priority":4},
		{"slug":"unsafe","display_name":"Bad\u202eName","visibility":"list","priority":2},
		{"slug":"longname","display_name":"` + strings.Repeat("a", 65) + `","visibility":"list","priority":2},
		{"slug":"hidden","visibility":"hide"},
		{"slug":"bad id","visibility":"list"},
		{"slug":42,"visibility":"list"},
		{"slug":"mixed","display_name":7,"visibility":"list","priority":5,"default_reasoning_level":["high"],"supported_reasoning_levels":[{"effort":"low"},{"effort":42},7,{"effort":"high"}]},
		{"slug":"tiers","visibility":"list","priority":6,"additional_speed_tiers":["fast","ultrafast","turbo"],"service_tiers":[{"id":"priority","name":"Fast"},{"id":"ultrafast"},{"id":"priority"},{"id":"Bad-Tier"},{"id":7},"flex",{"name":"no id"}]},
		{"slug":"badtiers","visibility":"list","priority":7,"service_tiers":{"id":"priority"}},
		{"slug":"notiers","visibility":"list","priority":8,"service_tiers":[]}
	]}`
	want := []proto.AgentModelOption{
		{ID: "all[1m]", Name: "All", Efforts: []string{"none", "minimal", "ultra", "low"}, DefaultEffort: "ultra"},
		{ID: "noeffort"}, {ID: "unsafe"}, {ID: "longname"}, {ID: "late"},
		{ID: "mixed", Efforts: []string{"low", "high"}}, // a bad field drops itself, not the model
		// service_tiers, not additional_speed_tiers (ADR-0102)
		{ID: "tiers", Tiers: []string{"priority", "ultrafast"}},
		{ID: "badtiers"}, {ID: "notiers"},
	}
	if got := parseCodexAgentModelCatalog([]byte(input)); !reflect.DeepEqual(got, want) || !agentModelsResult(got).Valid() {
		t.Fatalf("catalog = %#v, want %#v", got, want)
	}
	for _, input := range []string{"", "{", `{"models":{}}`} {
		if got := parseCodexAgentModelCatalog([]byte(input)); len(got) != 0 {
			t.Fatalf("bad catalog = %#v", got)
		}
	}
}
