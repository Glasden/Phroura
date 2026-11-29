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
		case object["before"] != nil || object["after"] != nil:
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
		if row, ok := v.(*ChatRow); ok && (!ValidChatRowInvokes(row.Invokes) || !ValidChatRowFiles(row.Files) ||
			(row.Invokes != nil || row.Files != nil) && row.Kind != ChatKindUser) {
			t.Fatalf("invalid row references %s", line)
		}
		if event, ok := v.(*chatVectorEnvelope); ok {
			if err := event.Params.Validate(); err != nil {
				t.Fatalf("invalid event vector %s: %v", line, err)
			}
			if delegations := event.Params.Delegations; delegations != nil && !reflect.DeepEqual(delegations.Normalized(), *delegations) {
				t.Errorf("normalization changed the delegation vector %s", line)
			}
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
	if count != 64 {
		t.Fatalf("got %d vectors, review section coverage", count)
	}
}

func TestChatToolOptionalFields(t *testing.T) {
	for _, raw := range []string{
		`{"offset":0,"kind":"toolUse"}`,
		`{"offset":0,"kind":"toolUse","title":"Create a file","bytes":0}`,
		`{"offset":0,"kind":"toolUse","script":true}`,
		`{"offset":0,"kind":"toolResult","added":0,"removed":0}`,
		`{"offset":0,"kind":"toolResult","added":1,"removed":0,"patch":"@@ -0,0 +1,1 @@\n+hello"}`,
	} {
		var row ChatRow
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(row)
		if err != nil || string(encoded) != raw {
			t.Fatalf("roundtrip %s => %s (%v)", raw, encoded, err)
		}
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
	counts := map[string]int{}
	for _, raw := range chatSectionVectors(t, "### 6.14 ", "### 6.15 ") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var v any
		switch {
		case fields["session"] != nil:
			v = &ChatPromptParams{}
			counts["params"]++
		case fields["options"] != nil:
			v = &ChatForm{}
			counts["form"]++
		default:
			v = &ChatPromptResult{}
			counts["result"]++
		}
		checkChatVector(t, raw, v)
		if result, ok := v.(*ChatPromptResult); ok {
			if result.ID != "" && (!result.Open || !ValidChatToken(result.ID)) {
				t.Fatalf("invalid prompt id: %+v", result)
			}
			if result.Screen != nil {
				if err := result.Screen.Validate(); err != nil {
					t.Fatal(err)
				}
			}
		}
		if form, ok := v.(*ChatForm); ok {
			if err := (ChatScreen{Token: strings.Repeat("0", ChatTokenHexChars), Form: form}).Validate(); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The original seven examples (one params, six results) remain covered,
	// with an additional content request, two results, and six standalone forms.
	if want := map[string]int{"params": 2, "result": 8, "form": 6}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("got %v vectors, want %v; review section coverage", counts, want)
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
	section, _, _ = strings.Cut(section, "### 6.16 ")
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
	if count != 13 {
		t.Fatalf("got %d vectors, review section coverage", count)
	}
}

func TestChatReadyValidation(t *testing.T) {
	for _, n := range []int{0, 1, MaxChatAttachments} {
		if e := (&ChatReadyParams{Session: "ph-web-1", Agent: AgentClaude, Images: n}).Validate(); e != nil {
			t.Fatalf("images %d: %v", n, e)
		}
	}
	for _, p := range []ChatReadyParams{
		{Session: "ph-web-1", Agent: AgentClaude, Images: -1},
		{Session: "ph-web-1", Agent: AgentClaude, Images: MaxChatAttachments + 1},
		{Session: "ph-web-1", Agent: AgentClaude, Images: 1, Interrupt: true},
	} {
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("accepted %+v", p)
		}
	}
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

func TestChatMetaOfAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name, cwd, branch string
		valid             bool
	}{
		{"normal", "/home/u/proj", "main", true},
		{"detached", "/", "HEAD", true},
		{"no repository", "/home/u/项目", "", true},
		{"limits", "/" + strings.Repeat("x", MaxChatMetaCWDBytes-1), strings.Repeat("b", MaxChatMetaBranchBytes), true},
		{"empty cwd", "", "main", false},
		{"relative cwd", "home/u/proj", "main", false},
		{"unclean cwd", "/home/u/../proj", "main", false},
		{"trailing slash", "/home/u/", "main", false},
		{"cwd NUL", "/home/\x00proj", "main", false},
		{"cwd control", "/home/\nproj", "main", false},
		{"cwd unicode control", "/home/\u0085proj", "main", false},
		{"cwd utf8", "/home/" + string([]byte{0xff}), "main", false},
		{"cwd too long", "/" + strings.Repeat("x", MaxChatMetaCWDBytes), "main", false},
		{"branch control", "/home/u", "bad\tbranch", false},
		{"branch NUL", "/home/u", "bad\x00branch", false},
		{"branch unicode control", "/home/u", "bad\u007fbranch", false},
		{"branch utf8", "/home/u", string([]byte{0xff}), false},
		{"branch too long", "/home/u", strings.Repeat("b", MaxChatMetaBranchBytes+1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta, ok := ChatMetaOf(tc.cwd, tc.branch)
			if ok != tc.valid || ok && meta != (ChatMeta{CWD: tc.cwd, Branch: tc.branch}) || !ok && meta != (ChatMeta{}) {
				t.Fatal("unexpected metadata validation result")
			}
			p := ChatRowsParams{SubscriptionID: "cs_meta", Rows: []ChatRow{}, Meta: &ChatMeta{CWD: tc.cwd, Branch: tc.branch}}
			if err := p.Validate(); tc.valid && err != nil || !tc.valid && (err == nil || err.Code != CodeInvalidParams) {
				t.Fatal("unexpected event validation result", err)
			}
		})
	}
	for _, tc := range []struct {
		reset, ended bool
		file         string
		valid        bool
	}{
		{false, false, "", true}, {true, false, "1:2", true},
		{true, false, "", false}, {false, true, "", false}, {true, true, "1:2", false},
	} {
		p := ChatRowsParams{SubscriptionID: "cs_meta", Reset: tc.reset, Ended: tc.ended, File: tc.file, Rows: []ChatRow{}, Meta: &ChatMeta{CWD: "/home/u"}}
		if err := p.Validate(); tc.valid && err != nil || !tc.valid && (err == nil || err.Code != CodeInvalidParams) {
			t.Fatal("unexpected reset/ended metadata validation", err)
		}
	}
}

func TestChatModelValidation(t *testing.T) {
	off, on := false, true
	for _, model := range []ChatModel{
		{ID: "claude-opus-5-5"}, {Name: "Opus 5.5"}, {Name: "模型"}, {Ultracode: &off}, {Ultracode: &on},
		{ID: strings.Repeat("i", MaxChatModelIDBytes), Name: strings.Repeat("n", MaxChatModelNameBytes), Effort: ChatEffortHigh, Ultracode: &off},
	} {
		if !model.Valid() {
			t.Fatal("valid model rejected", model)
		}
		for _, tc := range []struct {
			reset, ended bool
			file         string
			valid        bool
		}{
			{false, false, "", true}, {true, false, "1:2", true},
			{true, false, "", false}, {false, true, "", false}, {true, true, "1:2", false},
		} {
			p := ChatRowsParams{SubscriptionID: "cs_model", Rows: []ChatRow{}, Reset: tc.reset, Ended: tc.ended, File: tc.file, Model: &model}
			err := p.Validate()
			if tc.valid && err != nil || !tc.valid && (err == nil || err.Code != CodeInvalidParams) {
				t.Fatal("model event validation", err)
			}
		}
	}
	for _, effort := range []string{ChatEffortNone, ChatEffortMinimal, ChatEffortLow, ChatEffortMedium,
		ChatEffortHigh, ChatEffortXHigh, ChatEffortMax, ChatEffortUltra, ChatEffortPersistent} {
		if !ValidCodexChatEffort(effort) || !(ChatModel{Effort: effort}).Valid() {
			t.Fatal("valid effort rejected", effort)
		}
	}
	if ValidCodexChatEffort(ChatEffortAuto) || !(ChatModel{Effort: ChatEffortAuto}).Valid() {
		t.Fatal("auto is only valid for Claude")
	}
	for _, effort := range []string{"", "HIGH", "maximum", "high ", "high\x00"} {
		if ValidChatEffort(effort) {
			t.Fatal("invalid effort accepted")
		}
	}
	invalid := []ChatModel{{}, {Effort: "unknown"}, {ID: strings.Repeat("i", MaxChatModelIDBytes+1)}, {Name: strings.Repeat("n", MaxChatModelNameBytes+1)}}
	for _, text := range []string{"bad\x00text", "bad\ntext", "bad\u0085text", "bad\u007ftext", string([]byte{0xff})} {
		invalid = append(invalid, ChatModel{ID: text, Effort: ChatEffortHigh}, ChatModel{Name: text, Ultracode: &off})
	}
	for _, model := range invalid {
		p := ChatRowsParams{SubscriptionID: "cs_model", Rows: []ChatRow{}, Model: &model}
		if model.Valid() || p.Validate() == nil {
			t.Fatal("invalid model accepted")
		}
	}
	b, err := json.Marshal(ChatModel{Ultracode: &off})
	if err != nil || string(b) != `{"ultracode":false}` {
		t.Fatal("explicit off lost", err)
	}
	for _, raw := range []string{`{"id":1}`, `{"name":[]}`, `{"effort":false}`, `{"ultracode":"false"}`} {
		var model ChatModel
		if json.Unmarshal([]byte(raw), &model) == nil {
			t.Fatal("wrong model field type accepted")
		}
	}
}

func TestChatContextAndWindowValidation(t *testing.T) {
	for _, used := range []int{0, MaxChatContextTokens} {
		p := ChatRowsParams{SubscriptionID: "cs_context", Rows: []ChatRow{}, Context: &ChatContext{Used: used}}
		if p.Validate() != nil {
			t.Fatal("valid usage rejected", used)
		}
		encoded, err := json.Marshal(p)
		var decoded ChatRowsParams
		if err != nil || json.Unmarshal(encoded, &decoded) != nil || decoded.Context == nil || decoded.Context.Used != used {
			t.Fatal("usage did not roundtrip")
		}
	}
	for _, raw := range []string{`{}`, `{"used":null}`, `{"used":"0"}`, `{"used":1.5}`, `{"used":1e3}`, `{"used":-1}`, `{"used":100000001}`} {
		var p ChatRowsParams
		err := json.Unmarshal([]byte(`{"subscriptionId":"cs_context","rows":[],"context":`+raw+`}`), &p)
		if err == nil && p.Validate() == nil {
			t.Fatal("invalid usage accepted", raw)
		}
	}
	for _, p := range []ChatRowsParams{
		{SubscriptionID: "cs_context", Rows: []ChatRow{}, Reset: true, Context: &ChatContext{}},
		{SubscriptionID: "cs_context", Rows: []ChatRow{}, Ended: true, Context: &ChatContext{}},
	} {
		if p.Validate() == nil {
			t.Fatal("context on empty reset or ended accepted")
		}
	}
	for _, window := range []int{1, MaxChatContextTokens} {
		if !(ChatModel{Window: window}).Valid() {
			t.Fatal("window-only model rejected")
		}
	}
	for _, window := range []int{-1, MaxChatContextTokens + 1} {
		if (ChatModel{ID: "model", Window: window}).Valid() {
			t.Fatal("invalid window accepted")
		}
	}
	for _, raw := range []string{`{"window":1e3}`, `{"window":1.5}`, `{"window":"1000"}`} {
		var model ChatModel
		if json.Unmarshal([]byte(raw), &model) == nil {
			t.Fatal("non-integer window accepted")
		}
	}
}
