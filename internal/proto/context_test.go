package proto

import (
	"encoding/json"
	"os"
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
