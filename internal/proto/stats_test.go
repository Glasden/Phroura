package proto

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const statsSummarySubscribeSection = "**摘要订阅**（ADR-0104）"

func TestStatsProtocolVectors(t *testing.T) {
	sections := []struct {
		start, end string
		counts     map[string]int
	}{
		{"### 6.35 ", "### 6.36 ", map[string]int{"hello params": 1, "hello result": 1, "scan params": 1, "scan result": 1, "ledger": 6, "price file": 1}},
		{"### 6.36 ", statsSummarySubscribeSection, map[string]int{"subscribe": 1, "unsubscribe": 1, "subscription result": 2, "event": 2}},
		{statsSummarySubscribeSection, "### 6.37 ", map[string]int{"subscribe": 1, "subscription result": 1, "event": 2}},
		{"### 6.37 ", "### 6.38 ", map[string]int{"summary params": 2, "summary result": 2}},
	}
	for _, section := range sections {
		t.Run(section.start, func(t *testing.T) {
			counts := map[string]int{}
			for _, raw := range chatSectionVectors(t, section.start, section.end) {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(raw, &fields); err != nil {
					t.Fatal(err)
				}
				payload, kind, value := statsVector(t, raw, fields, counts)
				counts[kind]++
				checkChatVector(t, payload, value)
			}
			if !reflect.DeepEqual(counts, section.counts) {
				t.Fatalf("got %v vectors, want %v; review section coverage", counts, section.counts)
			}
		})
	}
	methods := []string{MethodStatsSubscribe, MethodStatsUnsubscribe, MethodStatsSummary}
	if !slices.Equal(ChannelBMethods[len(ChannelBMethods)-len(methods):], methods) ||
		slices.Contains(ChannelBMethods, MethodStatsScan) || slices.Contains(ChannelBMethods, NotifyStatsChanged) {
		t.Fatalf("invalid stats channel B methods: %v", ChannelBMethods)
	}
}

func statsVector(t *testing.T, raw json.RawMessage, fields map[string]json.RawMessage, counts map[string]int) (json.RawMessage, string, any) {
	t.Helper()
	if fields["jsonrpc"] != nil {
		switch string(fields["method"]) {
		case `"` + MethodHello + `"`:
			return fields["params"], "hello params", &StatsHelloParams{}
		case `"` + MethodStatsScan + `"`:
			return fields["params"], "scan params", &StatsScanParams{}
		case `"` + NotifyStatsChanged + `"`:
			return fields["params"], "event", &StatsChangedParams{}
		case "":
			var result map[string]json.RawMessage
			if err := json.Unmarshal(fields["result"], &result); err != nil {
				t.Fatal(err)
			}
			switch {
			case result["helper"] != nil:
				return fields["result"], "hello result", &StatsHelloResult{}
			case result["scannedAt"] != nil:
				return fields["result"], "scan result", &StatsScanResult{}
			}
		}
		t.Fatalf("unrecognized stats RPC vector: %s", raw)
	}
	switch {
	case fields["models"] != nil:
		return raw, "price file", &StatsPrices{}
	case fields["path"] != nil:
		return raw, "subscribe", &StatsSubscribeParams{}
	case fields["subscriptionId"] != nil:
		return raw, "unsubscribe", &StatsUnsubscribeParams{}
	case fields["rows"] != nil:
		return raw, "summary result", &StatsSummaryResult{}
	case fields["from"] != nil:
		return raw, "summary params", &StatsSummaryParams{}
	case fields["agent"] != nil:
		return raw, "ledger", &StatsLedgerLine{}
	case len(fields) == 0 && counts["unsubscribe"] > 0:
		return raw, "subscription result", &StatsUnsubscribeResult{}
	case len(fields) == 0 && counts["subscribe"] > 0:
		return raw, "subscription result", &StatsSubscribeResult{}
	}
	t.Fatalf("unrecognized stats vector: %s", raw)
	return nil, "", nil
}

func TestStatsLiveWireStates(t *testing.T) {
	var event StatsChangedParams
	for _, values := range []string{
		`,"live":{"start":"2026-11-23T12:41:33.200Z","source":"main","model":"opus"}`,
		`,"live":null,"prices":{},"priceFileError":false`,
		``,
	} {
		raw := json.RawMessage(`{"subscriptionId":"st_1","otel":"unknown","totals":{"cost":0,"noCacheCost":0}` + values + `}`)
		checkChatVector(t, raw, &event)
		wantPresent := strings.Contains(values, `"live"`)
		wantRequest := strings.Contains(values, `"start"`)
		if event.Live.Present != wantPresent || (event.Live.Request != nil) != wantRequest {
			t.Errorf("wrong live state for %s", raw)
		}
	}
	for _, contents := range []string{`"otel":"on"`, `"otel":"on","totals":null`, `"otel":"on","totals":[]`} {
		if err := json.Unmarshal([]byte(`{"subscriptionId":"st_1",`+contents+`}`), &event); err == nil {
			t.Errorf("accepted invalid event: %s", contents)
		}
	}
}

func TestStatsSummaryEventValidation(t *testing.T) {
	valid := StatsChangedParams{SubscriptionID: "st_summary", OTel: StatsOTelOn, Summary: &StatsSummary{}}
	checkChatVector(t, json.RawMessage(`{"subscriptionId":"st_summary","otel":"on","totals":{},"summary":{}}`), &valid)
	for _, s := range []StatsSummary{
		{Turns: -1}, {Turns: maxStatsSummaryCount + 1},
		{Compactions: -1}, {Compactions: maxStatsSummaryCount + 1},
		{TTFT: -1}, {TTFT: math.NaN()}, {TTFT: math.Inf(1)}, {TTFT: math.Inf(-1)},
		{Speed: -1}, {Speed: math.NaN()}, {Speed: math.Inf(1)}, {Speed: math.Inf(-1)},
	} {
		p := valid
		p.Summary = &s
		rejectStats(t, &p)
	}
	for _, tc := range []struct {
		field string
		value string
		edit  func(*StatsChangedParams)
	}{
		{"requests", `[]`, func(p *StatsChangedParams) { p.Requests = []StatsRequest{} }},
		{"turns", `[]`, func(p *StatsChangedParams) { p.Turns = []StatsTurn{} }},
		{"compactions", `[]`, func(p *StatsChangedParams) { p.Compactions = []StatsCompaction{} }},
		{"prices", `{}`, func(p *StatsChangedParams) { p.Prices = map[string]StatsPrice{} }},
		{"priceFileError", `false`, func(p *StatsChangedParams) { p.PriceFileError = new(bool) }},
		{"window", `0`, func(p *StatsChangedParams) { p.Window = 1 }},
		{"live", `null`, func(p *StatsChangedParams) { p.Live.Present = true }},
		{"more", `false`, func(p *StatsChangedParams) { p.More = true }},
		{"dropped", `0`, func(p *StatsChangedParams) { p.Dropped = 1 }},
	} {
		t.Run(tc.field, func(t *testing.T) {
			p := valid
			tc.edit(&p)
			rejectStats(t, &p)
			for _, extra := range []string{`"` + tc.field + `":` + tc.value, `"` + strings.ToUpper(tc.field) + `":null`} {
				raw := []byte(`{"subscriptionId":"st_summary","otel":"on","totals":{},"summary":{},` + extra + `}`)
				err, ok := AsError(json.Unmarshal(raw, &p))
				if !ok || err.Code != CodeInvalidParams {
					t.Errorf("expected invalid_params for %s, got %v", raw, err)
				}
			}
		})
	}
	for _, summary := range []string{`null`, `[]`, `{"speed":1e400}`} {
		var p StatsChangedParams
		err, ok := AsError(json.Unmarshal([]byte(`{"subscriptionId":"st_summary","otel":"on","totals":{},"summary":`+summary+`}`), &p))
		if !ok || err.Code != CodeInvalidParams {
			t.Errorf("expected invalid_params for summary %s, got %v", summary, err)
		}
	}
	raw := []byte(`{"subscriptionId":"st_summary","otel":"on","totals":{},"live":false,"summary":{}}`)
	var invalid StatsChangedParams
	if err, ok := AsError(json.Unmarshal(raw, &invalid)); !ok || err.Code != CodeInvalidParams {
		t.Errorf("expected invalid_params for summary with malformed live field, got %v", err)
	}
	p := valid
	p.Live.Request = &StatsLiveRequest{}
	rejectStats(t, &p)
	valid.Summary = &StatsSummary{Turns: maxStatsSummaryCount, Compactions: maxStatsSummaryCount, TTFT: 0.5}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestStatsSubscribeValidation(t *testing.T) {
	valid := StatsSubscribeParams{SubscriptionID: "st_a_9-Z", Agent: "future-agent", Path: "/home/u/x.jsonl"}
	if valid.Validate() != nil || SupportsStats(valid.Agent) {
		t.Fatal("a syntactically valid future agent must reach the handler")
	}
	for _, agent := range []string{AgentClaude, AgentCodex, AgentAgy} {
		if !SupportsStats(agent) {
			t.Errorf("stats missing for %s", agent)
		}
	}
	for _, p := range []StatsSubscribeParams{
		{SubscriptionID: "st_", Agent: valid.Agent, Path: valid.Path},
		{SubscriptionID: "st_" + strings.Repeat("x", 65), Agent: valid.Agent, Path: valid.Path},
		{SubscriptionID: valid.SubscriptionID, Agent: "Codex", Path: valid.Path},
		{SubscriptionID: valid.SubscriptionID, Agent: valid.Agent, Path: "relative"},
		{SubscriptionID: valid.SubscriptionID, Agent: valid.Agent, Path: "/home/../x"},
		{SubscriptionID: valid.SubscriptionID, Agent: valid.Agent, Path: "/home/u\x00/x"},
	} {
		rejectStats(t, &p)
	}
	rejectStats(t, &StatsUnsubscribeParams{SubscriptionID: "sa_1"})
}

func TestStatsLedgerValidation(t *testing.T) {
	valid := StatsLedgerLine{
		Agent: AgentClaude, Session: "session-1", CWD: "/home/u", Account: "0123456789abcdef",
		StatsRequestData: StatsRequestData{ID: "req_1", Parent: "parent-1", Model: "opus[1m]", Effort: "xhigh", Speed: "fast", Source: "subagent",
			Start: "2026-11-23T12:39:40.120Z", End: "2026-11-23T12:39:51.268Z", TTFT: 90, TTFTKind: StatsTTFTDerived,
			StatsTokenCounts: StatsTokenCounts{Input: MaxStatsTokens},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []StatsLedgerLine{
		{Agent: AgentCodex, Session: valid.Session, StatsRequestData: StatsRequestData{End: "2026-11-23T12:39:51.268Z"}},
		{Agent: AgentAgy, Session: valid.Session, StatsRequestData: StatsRequestData{ID: "session-1:9", End: "2026-11-23T12:39:51Z"}},
		{Agent: AgentClaude, Session: valid.Session, StatsRequestData: StatsRequestData{End: "2026-11-23T12:39:51+00:00", DurationMs: 10}, Error: &StatsLedgerError{Status: 500}},
	} {
		if err := p.Validate(); err != nil {
			t.Errorf("rejected %+v: %v", p, err)
		}
	}
	for _, tc := range []struct {
		name string
		edit func(*StatsLedgerLine)
	}{
		{"agent", func(r *StatsLedgerLine) { r.Agent = AgentPi }},
		{"session", func(r *StatsLedgerLine) { r.Session = "" }},
		{"id absent", func(r *StatsLedgerLine) { r.ID = "" }},
		{"id long", func(r *StatsLedgerLine) { r.ID = strings.Repeat("x", MaxStatsRequestIDBytes+1) }},
		{"id non-ASCII", func(r *StatsLedgerLine) { r.ID = "编号" }},
		{"id control", func(r *StatsLedgerLine) { r.ID = "x\x7f" }},
		{"parent", func(r *StatsLedgerLine) { r.Parent = "../others" }},
		{"source", func(r *StatsLedgerLine) { r.Source = "main/thread" }},
		{"source long", func(r *StatsLedgerLine) { r.Source = strings.Repeat("a", 65) }},
		{"model", func(r *StatsLedgerLine) { r.Model = "opus\n" }},
		{"model long", func(r *StatsLedgerLine) { r.Model = strings.Repeat("a", MaxChatModelIDBytes+1) }},
		{"effort", func(r *StatsLedgerLine) { r.Effort = "minimal" }},
		{"speed", func(r *StatsLedgerLine) { r.Speed = "Fast" }},
		{"cwd", func(r *StatsLedgerLine) { r.CWD = "/x/../y" }},
		{"account", func(r *StatsLedgerLine) { r.Account = "0123456789abcdeF" }},
		{"start zone", func(r *StatsLedgerLine) { r.Start = "2026-11-23T13:40:00+01:00" }},
		{"end absent", func(r *StatsLedgerLine) { r.End = "" }},
		{"end precision", func(r *StatsLedgerLine) { r.End = "2026-11-23T13:40:00.0001Z" }},
		{"end date", func(r *StatsLedgerLine) { r.End = "2026-11-31T13:40:00Z" }},
		{"ttft negative", func(r *StatsLedgerLine) { r.TTFT = -1 }},
		{"ttft zero", func(r *StatsLedgerLine) { r.TTFT = 0 }},
		{"ttft kind", func(r *StatsLedgerLine) { r.TTFTKind = "estimated" }},
		{"duration with start", func(r *StatsLedgerLine) { r.DurationMs = 1 }},
		{"attempt", func(r *StatsLedgerLine) { r.Attempt = -1 }},
		{"token negative", func(r *StatsLedgerLine) { r.Output = -1 }},
		{"token too high", func(r *StatsLedgerLine) { r.Input = MaxStatsTokens + 1 }},
		{"iteration model", func(r *StatsLedgerLine) { r.Iterations = []StatsIteration{{Input: 1}} }},
		{"iteration count", func(r *StatsLedgerLine) { r.Iterations = []StatsIteration{{Model: "opus", Output: -1}} }},
		{"agent cost", func(r *StatsLedgerLine) { r.AgentCost = -1 }},
		{"error type", func(r *StatsLedgerLine) { r.Error = &StatsLedgerError{Type: "rate-limit"} }},
		{"error status", func(r *StatsLedgerLine) { r.Error = &StatsLedgerError{Status: 600} }},
		{"failed tokens", func(r *StatsLedgerLine) { r.Error = &StatsLedgerError{Status: 500} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := valid
			tc.edit(&r)
			rejectStats(t, &r)
		})
	}
	if digest := ClaudeStatsAccount("abc"); digest != "ba7816bf8f01cfea" || !ValidUsageAccount(digest) {
		t.Fatalf("Claude account digest = %q", digest)
	}
	if ClaudeStatsAccount("") != "" || ClaudeStatsAccount("\xff") != "" || ClaudeStatsAccount("abc\ufffd") != "" {
		t.Fatal("hashed an absent or invalid Claude account value")
	}
}

func TestStatsChangedValidation(t *testing.T) {
	const end = "2026-11-23T13:40:00Z"
	r := StatsRequest{StatsRequestData: StatsRequestData{ID: "r", End: end}, From: StatsFromRecord}
	valid := StatsChangedParams{SubscriptionID: "st_a", OTel: StatsOTelOn, Requests: []StatsRequest{r}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*StatsChangedParams)
	}{
		{"state", func(p *StatsChangedParams) { p.OTel = "pending" }},
		{"window", func(p *StatsChangedParams) { p.Window = MaxChatContextTokens + 1 }},
		{"dropped", func(p *StatsChangedParams) { p.Dropped = -1 }},
		{"requests", func(p *StatsChangedParams) { p.Requests = make([]StatsRequest, MaxStatsRequests+1) }},
		{"turns", func(p *StatsChangedParams) { p.Turns = make([]StatsTurn, MaxStatsTurns+1) }},
		{"compactions", func(p *StatsChangedParams) { p.Compactions = make([]StatsCompaction, MaxStatsCompactions+1) }},
		{"total counts", func(p *StatsChangedParams) { p.Totals.Input = -1 }},
		{"total costs", func(p *StatsChangedParams) { p.Totals.Cost = new(int64(0)) }},
		{"turn ordinal", func(p *StatsChangedParams) { p.Turns = []StatsTurn{{At: end}} }},
		{"turn control", func(p *StatsChangedParams) { p.Turns = []StatsTurn{{N: 1, At: end, Text: "a\nb"}} }},
		{"turn length", func(p *StatsChangedParams) {
			p.Turns = []StatsTurn{{N: 1, At: end, Text: strings.Repeat("字", MaxStatsTurnText+1)}}
		}},
		{"compaction trigger", func(p *StatsChangedParams) { p.Compactions = []StatsCompaction{{At: end, Trigger: "other"}} }},
		{"live timestamp", func(p *StatsChangedParams) {
			p.Live = StatsLiveUpdate{Present: true, Request: &StatsLiveRequest{Start: "yesterday"}}
		}},
		{"duplicate request", func(p *StatsChangedParams) { p.Requests = append(p.Requests, r) }},
		{"out of order", func(p *StatsChangedParams) {
			p.Requests = append(p.Requests, StatsRequest{StatsRequestData: StatsRequestData{ID: "s", End: "2026-11-23T13:39:00Z"}, From: StatsFromBoth})
		}},
		{"untrimmed event price", func(p *StatsChangedParams) {
			p.Prices = map[string]StatsPrice{"model": statsTestPrice("2026-01-01", 1, 1)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := valid
			tc.edit(&p)
			rejectStats(t, &p)
		})
	}
	for _, tc := range []struct {
		name string
		edit func(*StatsRequest)
	}{
		{"missing ID", func(p *StatsRequest) { p.ID = "" }},
		{"origin", func(p *StatsRequest) { p.From = "logs" }},
		{"subagent", func(p *StatsRequest) { p.Subagent = "id\x00" }},
		{"attempts", func(p *StatsRequest) { p.Attempts = make([]StatsAttempt, MaxStatsAttempts+1) }},
		{"attempt duration", func(p *StatsRequest) { p.Attempts = []StatsAttempt{{End: end, DurationMs: -1}} }},
		{"attempt order", func(p *StatsRequest) {
			p.Attempts = []StatsAttempt{{End: end}, {End: "2026-11-23T13:39:59Z"}}
		}},
		{"failed cost", func(p *StatsRequest) { p.Cost, p.Error = new(int64(1)), &StatsRequestError{} }},
		{"failed tokens", func(p *StatsRequest) { p.Input, p.Error = 1, &StatsRequestError{} }},
		{"error message", func(p *StatsRequest) {
			p.Error = &StatsRequestError{Message: strings.Repeat("字", MaxStatsErrorMessage+1)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := r
			tc.edit(&p)
			rejectStats(t, &p)
		})
	}
	atLimit := valid
	atLimit.Turns = []StatsTurn{{N: 1, At: end, Text: strings.Repeat("字", MaxStatsTurnText)}}
	atLimit.Requests = []StatsRequest{r}
	atLimit.Requests[0].Error = &StatsRequestError{Message: strings.Repeat("字", MaxStatsErrorMessage)}
	if err := atLimit.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestStatsSummaryValidation(t *testing.T) {
	const from, to = "2026-11-23T00:00:00Z", "2026-11-24T00:00:00Z"
	for _, p := range []StatsSummaryParams{
		{From: from, To: to},
		{From: "2026-11-23T00:00:00-14:00", To: to, By: []string{}, UTCOffset: -840},
		{From: from, To: "2027-12-28T00:00:00Z", By: []string{"month", "agent", "model"}, UTCOffset: 840},
	} {
		if err := p.Validate(); err != nil {
			t.Errorf("rejected %+v: %v", p, err)
		}
	}
	for _, p := range []StatsSummaryParams{
		{From: "2026-11-23", To: to},
		{From: "2026-11-23T00:00:00+00:60", To: to},
		{From: from, To: ""},
		{From: from, To: from},
		{From: to, To: from},
		{From: from, To: "2027-12-28T00:00:00.000000001Z"},
		{From: from, To: to, By: []string{"quarter"}},
		{From: from, To: to, By: []string{"day", "source", "account", "cwd"}},
		{From: from, To: to, By: []string{"source", "source"}},
		{From: from, To: to, By: []string{"day", "month"}},
		{From: from, To: to, UTCOffset: 841},
		{From: from, To: to, UTCOffset: -841},
	} {
		rejectStats(t, &p)
	}
	for _, raw := range []string{
		`{"from":"2026-11-23T00:00:00Z","to":"2026-11-24T00:00:00Z","by":null}`,
		`{"from":"2026-11-23T00:00:00Z","to":"2026-11-24T00:00:00Z","utcOffset":null}`,
		`{"from":"2026-11-23T00:00:00Z","to":"2026-11-24T00:00:00Z","utcOffset":1.5}`,
	} {
		var p StatsSummaryParams
		if err := json.Unmarshal([]byte(raw), &p); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	checkChatVector(t, json.RawMessage(`{"rows":[{"key":{},"cost":0,"noCacheCost":0,"sessions":0}]}`), &StatsSummaryResult{})
	for _, r := range []StatsSummaryResult{
		{},
		{Rows: make([]StatsSummaryRow, MaxStatsSummaryRows+1)},
		{Rows: []StatsSummaryRow{{Key: nil}}},
		{Rows: []StatsSummaryRow{{Key: map[string]string{"day": "2026-11-31"}}}},
		{Rows: []StatsSummaryRow{{Key: map[string]string{"month": "2026-13"}}}},
		{Rows: []StatsSummaryRow{{Key: map[string]string{"acct": "0123456789abcdef"}}}},
		{Rows: []StatsSummaryRow{}, Gaps: []StatsGap{{From: to, To: from}}},
		{Rows: []StatsSummaryRow{}, Mismatched: -1},
		{Rows: []StatsSummaryRow{}, ScannedAt: "2026-11-23T13:40:00.123Z"},
	} {
		rejectStats(t, &r)
	}
}

func TestStatsSummaryRankingValidation(t *testing.T) {
	const window = `"from":"2026-11-23T00:00:00Z","to":"2026-11-24T00:00:00Z"`
	for _, fields := range []string{
		`"by":["project"],"projects":[]`,
		`"by":["agent","session","origin"],"filter":{"account":"","project":"","model":""},"projects":["/"]`,
		`"order":"tokens","limit":1,"offset":0,"scan":false`,
		`"scan":false,"maxAge":30000`, `"scan":false,"maxAge":0`, `"scan":false,"maxAge":60000`,
		`"order":"requests","offset":5001`,
	} {
		checkChatVector(t, json.RawMessage("{"+window+","+fields+"}"), &StatsSummaryParams{})
	}
	for _, fields := range []string{
		`"by":["project"]`, `"filter":{"project":""}`, `"projects":[]`,
		`"by":["session"],"projects":["/project"]`, `"by":["project"],"projects":["a"]`,
		`"by":["project"],"projects":["/a/../b"]`, `"by":["project"],"projects":["/a","/a"]`,
		`"by":["project"],"projects":[null]`, `"projects":null`,
		`"filter":null`, `"filter":{"account":null}`, `"filter":{"agent":"pi"}`,
		`"filter":{"source":"main"}`, `"filter":{"day":"2026-11-23"}`, `"filter":{"origin":"unknown"}`,
		`"filter":{"account":"wrong"}`, `"filter":{"session":"../unsafe"}`, `"filter":{"model":42}`,
		`"order":""`, `"order":"name"`, `"order":null`, `"order":"cost","by":["day"]`,
		`"order":"tokens","by":["month"]`, `"limit":5`, `"offset":0`,
		`"order":"cost","limit":0`, `"order":"cost","limit":201`, `"order":"cost","limit":null`,
		`"order":"cost","offset":-1`, `"order":"cost","offset":1.5`, `"order":"cost","offset":null`,
		`"scan":null`, `"scan":"false"`,
		`"maxAge":30000`, `"scan":true,"maxAge":30000`, `"scan":false,"maxAge":-1`, `"scan":false,"maxAge":60001`,
		`"scan":false,"maxAge":null`, `"scan":false,"maxAge":1.5`,
	} {
		var p StatsSummaryParams
		if err := json.Unmarshal([]byte("{"+window+","+fields+"}"), &p); err == nil && p.Validate() == nil {
			t.Errorf("accepted %s", fields)
		}
	}
	p := StatsSummaryParams{From: "2026-11-23T00:00:00Z", To: "2026-11-24T00:00:00Z",
		By: []string{StatsByProject}, Projects: make([]string, MaxStatsSummaryProjects+1)}
	rejectStats(t, &p)
}

func TestStatsSummaryResultMetadata(t *testing.T) {
	const times = `"first":"2026-11-23T00:00:00.120Z","last":"2026-11-23T00:00:00.12Z"`
	checkChatVector(t, json.RawMessage(`{"rows":[],"total":0,"roots":{}}`), &StatsSummaryResult{})
	checkChatVector(t, json.RawMessage(`{"rows":[{"key":{"session":"fixture","origin":"direct","project":""},"requests":1,"sessions":1,"session":{},`+times+`}]}`), &StatsSummaryResult{})
	checkChatVector(t, json.RawMessage(`{"rows":[{"key":{"session":"fixture"},"sessions":0,"session":{"title":"`+strings.Repeat("界", 200)+`"}}]}`), &StatsSummaryResult{})
	for _, raw := range []string{
		`{"rows":[],"total":null}`, `{"rows":[],"total":-1}`, `{"rows":[],"total":5001}`,
		`{"rows":[{"key":{}}],"total":0}`,
		`{"rows":[],"roots":null}`, `{"rows":[],"roots":{"claude":null}}`,
		`{"rows":[],"roots":{"claude":["/test","/test"]}}`, `{"rows":[],"roots":{"codex":["relative"]}}`,
		`{"rows":[],"roots":{"pi":["/test"]}}`,
		`{"rows":[{"key":{"project":null}}]}`,
		`{"rows":[{"key":{},"sessions":null}]}`, `{"rows":[{"key":{},"sessions":-1}]}`,
		`{"rows":[{"key":{},"sessions":2,"requests":1,` + times + `}]}`,
		`{"rows":[{"key":{},"sessions":1,"requests":1}]}`,
		`{"rows":[{"key":{},"sessions":1,"requests":1,"first":"2026-11-24T00:00:00Z","last":"2026-11-23T00:00:00Z"}]}`,
		`{"rows":[{"key":{},"first":null}]}`, `{"rows":[{"key":{},"last":null}]}`,
		`{"rows":[{"key":{},"session":{}}]}`, `{"rows":[{"key":{"session":"fixture"}}]}`,
		`{"rows":[{"key":{"session":"fixture"},"session":null}]}`,
		`{"rows":[{"key":{"session":"fixture"},"session":{"title":null}}]}`,
		`{"rows":[{"key":{"session":"fixture"},"session":{"title":"bad\n title"}}]}`,
		`{"rows":[{"key":{"session":"fixture"},"session":{"title":"` + strings.Repeat("界", MaxStatsSummaryTitle+1) + `"}}]}`,
		`{"rows":[{"key":{"session":"fixture"},"session":{"cwd":"relative"}}]}`,
		`{"rows":[{"key":{"session":"fixture"},"session":{"delegatedBy":"bad:target"}}]}`,
	} {
		var result StatsSummaryResult
		if err := json.Unmarshal([]byte(raw), &result); err == nil && result.Validate() == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestStatsSocketSetup(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{
		CodexOTelBlock, SetupMessageClaudeOTelConflict, SetupMessageCodexOTelConflict,
		SetupOTelPortPlaceholder, SetupOTelTokenPlaceholder, ServeStats,
	} {
		// The fenced TOML carries four leading spaces in the Markdown list.
		if !strings.Contains(strings.ReplaceAll(string(doc), "\n    ", "\n"), token) {
			t.Errorf("stats setup template missing from protocol.md: %q", token)
		}
	}
	env := ClaudeOTelEnv()
	for _, entry := range env {
		if !strings.Contains(string(doc), "`"+entry.Key+"` 为 `"+`"`+entry.Value+`"`+"`") {
			t.Errorf("Claude env %s differs from protocol.md", entry.Key)
		}
	}
	token := strings.Repeat("A", StatsOTelTokenLen)
	config := StatsOTelConfig{Port: MinSetupOTelPort, Token: token}
	if err := config.Validate(); err != nil {
		t.Fatal(err)
	}
	got := RenderSetupOTel(CodexOTelBlock, config)
	if !strings.Contains(got, "http://127.0.0.1:20000/v1/logs") ||
		!strings.Contains(got, "Bearer "+token) || strings.Contains(got, "<otel") {
		t.Error("Codex OTel substitution did not fill both placeholders")
	}
	if got := RenderSetupOTel(env[5].Value, config); got != "Authorization=Bearer "+token {
		t.Error("Claude OTel substitution did not fill the token placeholder")
	}
	checkChatVector(t, json.RawMessage(`{"protocol":1,"helper":"v","otel":{"port":1024,"listening":false}}`), &StatsHelloResult{})
	for _, raw := range []string{
		`{"protocol":1,"helper":"v","otel":{"port":1024}}`,
		`{"protocol":1,"helper":"v","otel":{"port":1024,"listening":null}}`,
	} {
		var result StatsHelloResult
		if err := json.Unmarshal([]byte(raw), &result); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, v := range []interface{ Validate() *Error }{
		&StatsHelloParams{Helper: "v", Token: token},
		&StatsHelloResult{Protocol: 1, Helper: "v", OTel: &StatsHelloOTel{Port: 1023}},
		&StatsHelloResult{Protocol: 1, Helper: "v\n"},
		&StatsScanResult{ScannedAt: "2026-11-23T13:40:00+01:00"},
		&StatsScanResult{ScannedAt: "2026-11-23T13:40:00.001Z"},
		&StatsOTelConfig{Port: MinStatsOTelPort - 1, Token: token},
		&StatsOTelConfig{Port: MaxStatsOTelPort + 1, Token: token},
		&StatsOTelConfig{Port: config.Port, Token: token[:42]},
		&StatsOTelConfig{Port: config.Port, Token: token[:42] + "="},
	} {
		rejectStats(t, v)
	}
}

func TestStatsProtocolCosts(t *testing.T) {
	var batches []StatsChangedParams
	for _, raw := range chatSectionVectors(t, "### 6.36 ", statsSummarySubscribeSection) {
		var msg struct {
			Method string
			Params StatsChangedParams
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Method == NotifyStatsChanged {
			batches = append(batches, msg.Params)
		}
	}
	if len(batches) != 2 || len(batches[0].Requests) != 2 || len(batches[1].Requests) != 1 {
		t.Fatal("expected a snapshot with two requests and a delta with one")
	}
	model := batches[0].Requests[0].Model
	segment, ok := batches[0].Prices[model]
	if !ok {
		t.Fatalf("missing price for %q", model)
	}
	segment.From = "2026-01-01"
	prices := StatsPrices{Models: map[string][]StatsPrice{model: {segment}}}
	var delta StatsCost
	for _, batch := range batches {
		for _, req := range batch.Requests {
			delta = checkStatsCost(t, prices, req.StatsRequestData, false, req.Cost, nil)
		}
		checkStatsCost(t, prices, StatsRequestData{Model: model, End: batch.Requests[0].End,
			StatsTokenCounts: batch.Totals.StatsTokenCounts}, false, batch.Totals.Cost, batch.Totals.NoCacheCost)
	}
	base, next := batches[0].Totals, batches[1].Totals
	if *next.Cost != *base.Cost+*delta.Cost || *next.NoCacheCost != *base.NoCacheCost+*delta.NoCacheCost {
		t.Fatal("the updated event totals do not equal the snapshot plus the new request")
	}
	var summary StatsSummaryResult
	for _, raw := range chatSectionVectors(t, "### 6.37 ", "## 7. ") {
		if err := json.Unmarshal(raw, &summary); err != nil {
			t.Fatal(err)
		}
		if summary.Rows != nil {
			break // the day/agent example uses the same price table as §6.36
		}
	}
	if len(summary.Rows) != 2 {
		t.Fatal("expected two summary rows")
	}
	for _, row := range summary.Rows {
		costModel := ""
		if row.Key[StatsByAgent] == AgentClaude {
			costModel = model
		}
		got := checkStatsCost(t, prices, StatsRequestData{Model: costModel, End: row.Key[StatsByDay] + "T13:40:00Z",
			StatsTokenCounts: row.StatsTokenCounts}, false, row.Cost, row.NoCacheCost)
		if got.Unpriced != row.Unpriced {
			t.Errorf("summary unpriced = %d, want %d", got.Unpriced, row.Unpriced)
		}
	}
}

func rejectStats(t *testing.T, v interface{ Validate() *Error }) {
	t.Helper()
	if e := v.Validate(); e == nil || e.Code != CodeInvalidParams {
		t.Errorf("expected invalid_params for %+v, got %v", v, e)
	}
}

func checkStatsCost(t *testing.T, table StatsPrices, r StatsRequestData, failed bool, cost, noCache *int64) StatsCost {
	t.Helper()
	got, err := table.Cost(r, failed)
	if err != nil {
		t.Fatal(err)
	}
	if prepared, err := table.Pricer().Cost(r, failed); err != nil || !reflect.DeepEqual(prepared, got) {
		t.Errorf("prepared prices differ from rational prices: %v", err)
	}
	if !reflect.DeepEqual(got.Cost, cost) {
		t.Errorf("%s (%s): cost %v, want %v", r.ID, r.Model, statsCostValue(got.Cost), statsCostValue(cost))
	}
	// Request examples omit the uncached amount, even when it was calculated.
	if noCache != nil || cost == nil {
		if !reflect.DeepEqual(got.NoCacheCost, noCache) {
			t.Errorf("%s (%s): no-cache cost %v, want %v", r.ID, r.Model, statsCostValue(got.NoCacheCost), statsCostValue(noCache))
		}
	}
	return got
}

func statsCostValue(cost *int64) any {
	if cost == nil {
		return nil
	}
	return *cost
}

func statsTestPrice(from string, input, output float64) StatsPrice {
	return StatsPrice{From: from, Source: "example", CopiedAt: from, StatsTokenPrice: StatsTokenPrice{Input: &input, Output: &output}}
}

func statsTestTime(t *testing.T, s string) time.Time {
	t.Helper()
	end, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return end
}
