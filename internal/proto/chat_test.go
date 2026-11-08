package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type chatVectorEnvelope struct {
	JSONRPC string         `json:"jsonrpc"`
	Method  string         `json:"method"`
	Params  ChatRowsParams `json:"params"`
}

// Every JSON example in §6.13 is decoded into its actual protocol type and
// round-tripped, so examples cannot silently diverge from the implementation.
func TestChatProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.13 ")
	if !ok {
		t.Fatal("missing section")
	}
	section, _, _ = strings.Cut(section, "### 6.14 ")
	count := 0
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var object map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &object); err != nil {
			t.Fatal(err)
		}
		var v any
		switch {
		case object["method"] != nil:
			v = &chatVectorEnvelope{}
		case object["kind"] != nil:
			v = &ChatRow{}
		case object["agent"] != nil:
			v = &ChatSubscribeParams{}
		case object["before"] != nil:
			v = &ChatHistoryParams{}
		case object["start"] != nil:
			v = &ChatHistoryResult{}
		case object["subscriptionId"] != nil:
			v = &ChatUnsubscribeParams{}
		default:
			v = &struct{}{}
		}
		if err := json.Unmarshal([]byte(line), v); err != nil {
			t.Fatal(err)
		}
		if p, ok := v.(interface{ Validate() *Error }); ok && p.Validate() != nil {
			t.Fatalf("invalid vector %s", line)
		}
		if event, ok := v.(*chatVectorEnvelope); ok && event.Params.Validate() != nil {
			t.Fatalf("invalid event vector %s", line)
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		json.Unmarshal([]byte(line), &a)
		json.Unmarshal(out, &b)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("roundtrip %s => %s", line, out)
		}
		count++
	}
	if count != 17 {
		t.Fatalf("got %d vectors, review section coverage", count)
	}
}
func TestChatValidation(t *testing.T) {
	valid := func() ChatSubscribeParams {
		return ChatSubscribeParams{SubscriptionID: "cs_1", Agent: AgentClaude, Path: "/root/projects/p/t.jsonl"}
	}
	zero := int64(0)
	negative := int64(-1)
	for _, id := range []string{"cs_a", "cs_" + strings.Repeat("x", 64)} {
		p := valid()
		p.SubscriptionID = id
		if p.Validate() != nil {
			t.Fatal(id)
		}
	}
	for _, mutate := range []func(*ChatSubscribeParams){
		func(p *ChatSubscribeParams) { p.SubscriptionID = "cs_" }, func(p *ChatSubscribeParams) { p.SubscriptionID = "w_1" }, func(p *ChatSubscribeParams) { p.SubscriptionID = "cs_" + strings.Repeat("x", 65) }, func(p *ChatSubscribeParams) { p.SubscriptionID = "cs_!" },
		func(p *ChatSubscribeParams) { p.After = &zero }, func(p *ChatSubscribeParams) { p.File = "1:2" }, func(p *ChatSubscribeParams) { p.File = "1:2"; p.After = &negative },
		func(p *ChatSubscribeParams) { p.MaxRows = -1 }, func(p *ChatSubscribeParams) { p.MaxRows = 1001 }, func(p *ChatSubscribeParams) { p.Path = "relative" }, func(p *ChatSubscribeParams) { p.Path = "/a/../b" },
	} {
		p := valid()
		mutate(&p)
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("accepted %+v", p)
		}
	}
	for _, n := range []int{0, 1, 1000} {
		p := valid()
		p.MaxRows = n
		p.After = &zero
		p.File = "1:2"
		if p.Validate() != nil {
			t.Fatal(p)
		}
	}
	for _, raw := range []string{`{"subscriptionId":"cs_1","agent":"claude","path":"/p","maxRows":0}`, `{"subscriptionId":"cs_1","agent":"claude","path":"/p","maxRows":null}`} {
		var p ChatSubscribeParams
		if json.Unmarshal([]byte(raw), &p) != nil || p.Validate() != nil || p.Limit() != DefaultChatRows {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{`{"subscriptionId":"cs_1","before":0}`, `{"subscriptionId":"cs_1","before":0,"maxRows":0}`, `{"subscriptionId":"cs_1","before":0,"maxRows":null}`} {
		var p ChatHistoryParams
		if json.Unmarshal([]byte(raw), &p) != nil || p.Validate() != nil || p.Limit() != DefaultChatRows {
			t.Fatal(raw)
		}
	}

	for _, p := range []ChatHistoryParams{{SubscriptionID: "cs_1", Before: -1}, {SubscriptionID: "cs_1", MaxRows: 1001}, {SubscriptionID: "bad"}} {
		if p.Validate() == nil {
			t.Fatal(p)
		}
	}
	if (&ChatHistoryParams{SubscriptionID: "cs_1", Before: 0, MaxRows: 1}).Validate() != nil || (&ChatUnsubscribeParams{SubscriptionID: "cs_1"}).Validate() != nil {
		t.Fatal("valid params rejected")
	}
	if (&ChatUnsubscribeParams{SubscriptionID: "bad"}).Validate() == nil {
		t.Fatal("invalid ID")
	}
	// A reset without a file: the record isn't there yet, and nothing comes with it.
	rows := func(edit func(*ChatRowsParams)) *ChatRowsParams {
		p := &ChatRowsParams{SubscriptionID: "cs_1", Reset: true, Rows: []ChatRow{}}
		edit(p)
		return p
	}
	if rows(func(*ChatRowsParams) {}).Validate() != nil || rows(func(p *ChatRowsParams) { p.File, p.Start, p.End = "1:2", 3, 9 }).Validate() != nil {
		t.Fatal("valid rows rejected")
	}
	for _, edit := range []func(*ChatRowsParams){
		func(p *ChatRowsParams) { p.End = 9 }, func(p *ChatRowsParams) { p.Start, p.End = 3, 3 },
		func(p *ChatRowsParams) { p.Rows = []ChatRow{{Kind: ChatKindUser, Text: "x"}} },
	} {
		if p := rows(edit); p.Validate() == nil {
			t.Errorf("accepted %+v", p)
		}
	}
}

func TestChatPromptProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.14 ")
	if !ok {
		t.Fatal("missing section")
	}
	section, _, _ = strings.Cut(section, "### 6.15 ")
	count := 0
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var v any = &ChatPromptResult{}
		if strings.Contains(line, `"session"`) {
			v = &ChatPromptParams{}
		}
		if err := json.Unmarshal([]byte(line), v); err != nil {
			t.Fatal(err)
		}
		if p, ok := v.(*ChatPromptParams); ok && p.Validate() != nil {
			t.Fatal("invalid prompt vector")
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Errorf("roundtrip %s => %s", line, out)
		}
		count++
	}
	if count != 5 {
		t.Fatalf("got %d vectors, review section coverage", count)
	}
}

func TestChatPromptValidation(t *testing.T) {
	for _, session := range []string{"ph-web-1", "external session", "x;", "-dash", strings.Repeat("字", 256)} {
		if e := (&ChatPromptParams{Session: session, Agent: AgentClaude}).Validate(); e != nil {
			t.Fatal(e)
		}
	}
	for _, session := range []string{"", "bad:name", "bad.name", "bad\nname", strings.Repeat("字", 257)} {
		if e := (&ChatPromptParams{Session: session, Agent: AgentClaude}).Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("accepted %q", session)
		}
	}
	// Unsupported adapters are capability failures, not parameter failures.
	if e := (&ChatPromptParams{Session: "ph-web-1", Agent: "future"}).Validate(); e != nil {
		t.Fatal(e)
	}
	first := 0
	b, err := json.Marshal(ChatPromptResult{Open: true, First: &first, Last: 0, Cols: 80, Rows: 24})
	if err != nil || !strings.Contains(string(b), `"first":0`) || !strings.Contains(string(b), `"last":0`) {
		t.Fatalf("zero row omitted: %s (%v)", b, err)
	}
}

func TestChatReadyProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.15 ")
	if !ok {
		t.Fatal("missing section")
	}
	section, _, _ = strings.Cut(section, "## 7.")
	count := 0
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var v any = &ChatReadyResult{}
		if strings.Contains(line, `"session"`) {
			v = &ChatReadyParams{}
		}
		if err := json.Unmarshal([]byte(line), v); err != nil {
			t.Fatal(err)
		}
		if p, ok := v.(*ChatReadyParams); ok && p.Validate() != nil {
			t.Fatal("invalid readiness vector")
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Errorf("roundtrip %s => %s", line, out)
		}
		count++
	}
	if count != 5 {
		t.Fatalf("got %d vectors, review section coverage", count)
	}
}

func TestChatReadyValidation(t *testing.T) {
	for _, session := range []string{"ph-web-1", "external session", "x;", "-dash", strings.Repeat("字", 256)} {
		if e := (&ChatReadyParams{Session: session, Agent: "future"}).Validate(); e != nil {
			t.Fatal(e)
		}
	}
	for _, session := range []string{"", "bad:name", "bad.name", "bad\nname", "bad\x00name", strings.Repeat("字", 257)} {
		if e := (&ChatReadyParams{Session: session, Agent: AgentClaude}).Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("accepted %q", session)
		}
	}
}
