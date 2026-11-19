package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestChatSearchProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.28 ")
	if !ok {
		t.Fatal("missing search section")
	}
	section, _, _ = strings.Cut(section, "### 6.29 ")
	for _, method := range []string{MethodChatSearch, MethodSessionsSearch} {
		if !slices.Contains(ChannelBMethods, method) || !strings.Contains(section, "`"+method+"`") {
			t.Fatal("missing method", method)
		}
	}
	count := 0
	for line := range strings.Lines(section) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		count++
		var v any
		switch {
		case strings.HasPrefix(line, `{"subscriptionId":`):
			v = &ChatSearchParams{}
		case strings.HasPrefix(line, `{"hits":`):
			v = &ChatSearchResult{}
		case strings.HasPrefix(line, `{"text":`):
			v = &SessionsSearchParams{}
		case strings.HasPrefix(line, `{"conversations":`):
			v = &SessionsSearchResult{}
		default:
			t.Fatalf("unclassified search vector %s", line)
		}
		if err := json.Unmarshal([]byte(line), v); err != nil {
			t.Fatal(err)
		}
		if p, ok := v.(interface{ Validate() *Error }); ok && p.Validate() != nil {
			t.Fatalf("invalid request %s", line)
		}
		switch r := v.(type) {
		case *ChatSearchResult:
			if r.Start < 0 || r.End < r.Start || r.Hits == nil {
				t.Fatalf("invalid chat search result %s", line)
			}
			validateSearchVectorHits(t, r.Hits)
		case *SessionsSearchResult:
			if r.Conversations == nil {
				t.Fatalf("missing conversations %s", line)
			}
			for _, c := range r.Conversations {
				if !sessionSearchAgent(c.Agent) || !ValidAgentSessionID(c.ID) || len(c.Hits) == 0 || len(c.Hits) > 3 {
					t.Fatalf("invalid conversation %s", line)
				}
				validateSearchVectorHits(t, c.Hits)
			}
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var want, got any
		if json.Unmarshal([]byte(line), &want) != nil || json.Unmarshal(encoded, &got) != nil || !reflect.DeepEqual(want, got) {
			t.Errorf("roundtrip %s => %s", line, encoded)
		}
	}
	if count != 10 {
		t.Fatalf("got %d search vectors, review section coverage", count)
	}
}

func validateSearchVectorHits(t *testing.T, hits []ChatSearchHit) {
	t.Helper()
	for _, hit := range hits {
		switch hit.Kind {
		case ChatKindUser, ChatKindText, ChatKindThinking, ChatKindToolUse, ChatKindToolResult:
		default:
			t.Fatalf("invalid hit kind %q", hit.Kind)
		}
		if hit.Offset < 0 || hit.Index < 0 || hit.Match == "" || hit.At != "" && !validRFC3339(hit.At) ||
			hit.Tool != "" && hit.Kind != ChatKindToolUse {
			t.Fatalf("invalid hit %+v", hit)
		}
	}
}

func TestChatSearchValidation(t *testing.T) {
	for _, text := range []string{"", "  \u00a0", "x\n", "x\x00", "x\x7f", "x\u200d",
		"x\u2028", "x\u2029", "�", "x\xff", strings.Repeat("界", 257)} {
		chat := ChatSearchParams{SubscriptionID: "cs_1", Text: text}
		sessions := SessionsSearchParams{Text: text}
		if chat.Validate() == nil || sessions.Validate() == nil {
			t.Errorf("accepted search text %q", text)
		}
	}
	text := strings.Repeat("界", 256)
	negative, zero := int64(-1), int64(0)
	for _, p := range []ChatSearchParams{
		{SubscriptionID: "wrong", Text: text},
		{SubscriptionID: "cs_1", Text: text, Scope: "typo"},
		{SubscriptionID: "cs_1", Text: text, MaxHits: -1},
		{SubscriptionID: "cs_1", Text: text, MaxHits: 201},
		{SubscriptionID: "cs_1", Text: text, Before: &negative},
	} {
		if p.Validate() == nil {
			t.Errorf("accepted invalid chat search parameters %+v", p)
		}
	}
	for _, limit := range []int{0, 1, 200} {
		p := ChatSearchParams{SubscriptionID: "cs_1", Text: text, Scope: ChatSearchAll, MaxHits: limit, Before: &zero}
		if p.Validate() != nil || limit == 0 && p.HitLimit() != 50 || limit != 0 && p.HitLimit() != limit {
			t.Errorf("chat search limit %d: got %d, error %v", limit, p.HitLimit(), p.Validate())
		}
	}
	for _, p := range []SessionsSearchParams{
		{Text: text, Scope: "typo"},
		{Text: text, Since: "yesterday"},
		{Text: text, Before: "yesterday"},
		{Text: text, Limit: -1},
		{Text: text, Limit: 101},
		{Text: text, Agents: []string{AgentPi}},
		{Text: text, Agents: []string{AgentOpenCode}},
		{Text: text, Roots: map[string][]string{AgentPi: {"~/.pi"}}},
		{Text: text, Roots: map[string][]string{AgentAgy: {"relative"}}},
	} {
		if p.Validate() == nil {
			t.Errorf("accepted invalid sessions search parameters %+v", p)
		}
	}
	for _, limit := range []int{0, 1, 100} {
		p := SessionsSearchParams{Text: text, Scope: ChatSearchConversation, Limit: limit,
			Agents: []string{AgentClaude, AgentCodex, AgentAgy}, Before: "2026-11-07T10:33:59.410Z"}
		if p.Validate() != nil || limit == 0 && p.ListLimit() != 20 || limit != 0 && p.ListLimit() != limit {
			t.Errorf("sessions search limit %d: got %d, error %v", limit, p.ListLimit(), p.Validate())
		}
	}
	for _, p := range []ChatHistoryParams{
		{SubscriptionID: "cs_1", After: &negative},
		{SubscriptionID: "cs_1", Before: 1, After: &zero},
	} {
		if p.Validate() == nil {
			t.Errorf("accepted invalid history parameters %+v", p)
		}
	}
	p := ChatHistoryParams{SubscriptionID: "cs_1", After: &zero}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
}
