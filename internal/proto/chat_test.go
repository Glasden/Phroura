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
	section, _, _ = strings.Cut(section, "## 7.")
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
	if count != 16 {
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
}
