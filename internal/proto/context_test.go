package proto

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestAgentContextVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "#### `agent.context`")
	if !ok {
		t.Fatal("missing agent.context section")
	}
	_, params, ok := strings.Cut(section, "// params\n")
	if !ok {
		t.Fatal("missing params")
	}
	params, _, ok = strings.Cut(params, "// result")
	if !ok {
		t.Fatal("missing result")
	}
	var p AgentContextParams
	if err := json.Unmarshal([]byte(params), &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.Agent.Kind != AgentClaude || p.Agent.SessionID != "8f3c2a" || p.Context.Window != 1000000 || p.Context.CompactWindow != 400000 || !p.Context.AutoCompact || p.Context.Threshold == nil || *p.Context.Threshold != 367000 {
		t.Fatalf("decoded %+v", p)
	}
	want := []ContextCategory{
		{Name: "System prompt", Tokens: 3100, Kind: ContextCategoryUsed},
		{Name: "System tools", Tokens: 14200, Kind: ContextCategoryUsed},
		{Name: "Memory files", Tokens: 9800, Kind: ContextCategoryUsed},
		{Name: "Messages", Tokens: 138500, Kind: ContextCategoryUsed},
		{Name: "Free space", Tokens: 201400, Kind: ContextCategoryFree},
		{Name: "Autocompact buffer", Tokens: 33000, Kind: ContextCategoryBuffer},
	}
	if !slices.Equal(p.Context.Categories, want) {
		t.Fatalf("categories = %+v, want %+v", p.Context.Categories, want)
	}
	checkChatVector(t, json.RawMessage(params), &AgentContextParams{})
}

func TestAgentContextCategories(t *testing.T) {
	const validItem = `{"name":"Messages","tokens":8,"kind":"used"}`
	const base = `{"agent":{"kind":"claude","sessionId":"session-1"},"context":{"window":100,"compactWindow":90,"autoCompact":false`
	for _, tc := range []struct {
		name, field string
		want        []ContextCategory
	}{
		{"absent", "", nil},
		{"null", `,"categories":null`, nil},
		{"empty", `,"categories":[]`, nil},
		{"unknown kind", `,"categories":[` + validItem + `,{"name":"Future","tokens":5,"kind":"new"},{"name":"Tools","tokens":0,"kind":"deferred","future":7}]`,
			[]ContextCategory{{Name: "Messages", Tokens: 8, Kind: ContextCategoryUsed}, {Name: "Tools", Tokens: 0, Kind: ContextCategoryDeferred}}},
		{"24 items", `,"categories":[` + strings.TrimSuffix(strings.Repeat(validItem+",", MaxContextCategories), ",") + `]`,
			slices.Repeat([]ContextCategory{{Name: "Messages", Tokens: 8, Kind: ContextCategoryUsed}}, MaxContextCategories)},
		{"25 items", `,"categories":[` + strings.TrimSuffix(strings.Repeat(validItem+",", MaxContextCategories+1), ",") + `]`, nil},
		{"object", `,"categories":{}`, nil},
		{"null item", `,"categories":[` + validItem + `,null]`, nil},
		{"empty name", `,"categories":[` + validItem + `,{"name":"","tokens":1,"kind":"used"}]`, nil},
		{"long name", `,"categories":[` + validItem + `,{"name":"` + strings.Repeat("字", 22) + `","tokens":1,"kind":"used"}]`, nil},
		{"missing tokens", `,"categories":[` + validItem + `,{"name":"Tools","kind":"used"}]`, nil},
		{"null tokens", `,"categories":[` + validItem + `,{"name":"Tools","tokens":null,"kind":"used"}]`, nil},
		{"negative tokens", `,"categories":[` + validItem + `,{"name":"Tools","tokens":-1,"kind":"used"}]`, nil},
		{"too many tokens", `,"categories":[` + validItem + `,{"name":"Tools","tokens":100000001,"kind":"used"}]`, nil},
		{"exponent tokens", `,"categories":[` + validItem + `,{"name":"Tools","tokens":1e3,"kind":"used"}]`, nil},
		{"missing kind", `,"categories":[` + validItem + `,{"name":"Tools","tokens":1}]`, nil},
		{"numeric kind", `,"categories":[` + validItem + `,{"name":"Tools","tokens":1,"kind":1}]`, nil},
		{"unknown kind with malformed fields", `,"categories":[` + validItem + `,{"name":"Tools","tokens":"one","kind":"new"}]`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p AgentContextParams
			if err := json.Unmarshal([]byte(base+tc.field+`}}`), &p); err != nil {
				t.Fatal(err)
			}
			if err := p.Validate(); err != nil {
				t.Fatal(err)
			}
			if p.Context.Window != 100 || p.Context.CompactWindow != 90 || !slices.Equal(p.Context.Categories, tc.want) {
				t.Fatalf("context = %+v, want categories %+v", p.Context, tc.want)
			}
		})
	}
}

func TestAgentContextValidation(t *testing.T) {
	identity := `"agent":{"kind":"claude","sessionId":"session-1"},`
	for _, c := range []string{
		`{"window":1,"compactWindow":100000000,"autoCompact":true,"threshold":1}`,
		`{"window":100000000,"compactWindow":1,"autoCompact":false}`,
	} {
		var p AgentContextParams
		if err := json.Unmarshal([]byte(`{`+identity+`"context":`+c+`}`), &p); err != nil || p.Validate() != nil {
			t.Fatalf("valid context %s: %v", c, err)
		}
	}
	for _, c := range []string{
		`null`, `{}`, `{"window":1,"compactWindow":1}`, `{"window":1,"compactWindow":1,"autoCompact":null}`,
		`{"window":1,"compactWindow":1,"autoCompact":true}`,
		`{"window":1,"compactWindow":1,"autoCompact":true,"threshold":null}`,
		`{"window":1,"compactWindow":1,"autoCompact":false,"threshold":null}`,
		`{"window":1,"compactWindow":1,"autoCompact":false,"Threshold":null}`,
		`{"window":1,"compactWindow":1,"autoCompact":false,"threshold":1}`,
		`{"window":0,"compactWindow":1,"autoCompact":false}`,
		`{"window":100000001,"compactWindow":1,"autoCompact":false}`,
		`{"window":1,"compactWindow":-1,"autoCompact":false}`,
		`{"window":1,"compactWindow":100000001,"autoCompact":false}`,
		`{"window":1,"compactWindow":1,"autoCompact":true,"threshold":0}`,
		`{"window":1,"compactWindow":1,"autoCompact":true,"threshold":100000001}`,
		`{"window":1.5,"compactWindow":1,"autoCompact":false}`,
		`{"window":1e3,"compactWindow":1,"autoCompact":false}`,
		`{"window":"1","compactWindow":1,"autoCompact":false}`,
	} {
		var p AgentContextParams
		if err := json.Unmarshal([]byte(`{`+identity+`"context":`+c+`}`), &p); err == nil && p.Validate() == nil {
			t.Errorf("accepted %s", c)
		}
	}
	for _, agent := range []string{`{}`, `{"kind":"codex","sessionId":"x"}`, `{"kind":"claude","sessionId":"../x"}`, `{"kind":"claude","sessionId":""}`, `{"kind":"claude","sessionId":"a\nb"}`, `{"kind":"claude","sessionId":"` + strings.Repeat("x", 4097) + `"}`} {
		var p AgentContextParams
		if err := json.Unmarshal([]byte(`{"agent":`+agent+`,"context":{"window":1,"compactWindow":1,"autoCompact":false}}`), &p); err == nil && p.Validate() == nil {
			t.Errorf("accepted %s", agent)
		}
	}
}
