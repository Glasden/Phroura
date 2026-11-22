package proto

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

func TestUsageProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.19 ")
	if !ok {
		t.Fatal("missing usage section")
	}
	section, _, _ = strings.Cut(section, "\n---")
	_, block, ok := strings.Cut(section, "```jsonc\n")
	if !ok {
		t.Fatal("missing usage vectors")
	}
	block, _, _ = strings.Cut(block, "```")
	_, block, ok = strings.Cut(block, "// usage.read params\n")
	if !ok {
		t.Fatal("missing usage params")
	}
	params, result, ok := strings.Cut(block, "// usage.read result\n")
	if !ok {
		t.Fatal("missing usage result")
	}
	var p UsageReadParams
	if err := json.Unmarshal([]byte(strings.TrimSpace(params)), &p); err != nil || p.Validate() != nil {
		t.Fatalf("invalid params: %v", err)
	}
	var r UsageReadResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(result)), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Usage) != 2 {
		t.Fatal("incomplete result")
	}
	for _, u := range r.Usage {
		if !u.Valid() {
			t.Fatalf("invalid usage vector: %+v", u)
		}
	}
}

func TestUsageParameters(t *testing.T) {
	if (&UsageReadParams{}).Validate() != nil {
		t.Fatal("empty params rejected")
	}
	for _, bad := range []string{"", "relative", "/home/../other", "/home/./u", "/home//u", "/u/", "/" + strings.Repeat("x", MaxUsagePathBytes), "/u\x00", "/u\n", "/u\u202e", "/u\u2066", "/u\xff"} {
		if (&UsageReadParams{Records: []string{bad}}).Validate() == nil {
			t.Errorf("accepted invalid path %q", bad)
		}
	}
	records := make([]string, MaxUsageRecords)
	for i := range records {
		records[i] = fmt.Sprintf("/record/%d", i)
	}
	if (&UsageReadParams{Records: records}).Validate() != nil {
		t.Fatal("maximum valid record count rejected")
	}
	for _, records := range [][]string{{"/one", "/one"}, append(records, "/record/extra")} {
		if (&UsageReadParams{Records: records}).Validate() == nil {
			t.Fatal("accepted duplicate or excessive records")
		}
	}
}

func validUsageFixture() AgentUsage {
	return AgentUsage{Agent: AgentClaude, Home: "/home/u/.claude", At: "2026-11-12T00:00:00Z", Limits: []UsageLimit{{Window: 300, Used: 10, ResetsAt: "2026-11-13T00:00:00Z"}}}
}

// Readings from records come in no order (ADR-0095): the later reading's
// windows, each the later window of the two or the larger use of one.
func TestMergeRecordUsage(t *testing.T) {
	week := func(used float64, reset string) UsageLimit {
		return UsageLimit{Window: 10080, Used: used, ResetsAt: reset}
	}
	five := UsageLimit{Window: 300, Used: 40, ResetsAt: "2026-11-19T10:00:07Z"}
	const reset = "2026-11-23T08:49:11Z"
	older := AgentUsage{Agent: AgentCodex, Home: "/home/u/.codex", At: "2026-11-19T08:02:18Z", Limits: []UsageLimit{five, week(88, reset)}}
	newer := AgentUsage{Agent: AgentCodex, Home: "/home/u/.codex", At: "2026-11-19T08:02:19Z", Limits: []UsageLimit{week(87, reset)}}
	for _, got := range []AgentUsage{MergeRecordUsage(older, newer), MergeRecordUsage(newer, older)} {
		if got.At != newer.At || len(got.Limits) != 1 || got.Limits[0] != week(88, reset) {
			t.Fatalf("merged %+v", got)
		}
	}
	if newer.Limits[0].Used != 87 {
		t.Fatal("merge changed its argument")
	}
	// Resets within a minute are one window's; later by a minute is a later window.
	for _, tc := range []struct {
		reset string
		want  float64
	}{{"2026-11-23T08:49:50Z", 88}, {"2026-11-23T08:50:11Z", 87}, {"2026-11-23T08:48:11Z", 88}} {
		n := newer
		n.Limits = []UsageLimit{week(87, tc.reset)}
		if got := MergeRecordUsage(older, n); got.Limits[0].Used != tc.want {
			t.Errorf("reset %s: %+v", tc.reset, got.Limits)
		}
	}
}

func TestUsageValid(t *testing.T) {
	if !validUsageFixture().Valid() {
		t.Fatal("valid fixture rejected")
	}
	for _, mutate := range []func(*AgentUsage){
		func(u *AgentUsage) { u.Agent = "future" },
		func(u *AgentUsage) { u.Home = "relative" },
		func(u *AgentUsage) { u.Home = "/a/../b" },
		func(u *AgentUsage) { u.Home = "/u\u202e" },
		func(u *AgentUsage) { u.Home = "/u\x01" },
		func(u *AgentUsage) { u.Home = "/" + strings.Repeat("x", MaxUsagePathBytes) },
		func(u *AgentUsage) { u.At = "2026-11-12T00:00:00.001Z" },
		func(u *AgentUsage) { u.At = "2026-11-12T00:00:00+00:00" },
		func(u *AgentUsage) { u.At = "bad" },
		func(u *AgentUsage) { u.Limits = nil },
		func(u *AgentUsage) { u.Limits = append(u.Limits, u.Limits[0]) },
		func(u *AgentUsage) {
			u.Limits = append(u.Limits, UsageLimit{Window: 1, Used: 1, ResetsAt: u.Limits[0].ResetsAt})
		},
		func(u *AgentUsage) {
			for i := 1; i <= MaxUsageLimits; i++ {
				l := u.Limits[0]
				l.Window += i
				u.Limits = append(u.Limits, l)
			}
		},
	} {
		u := validUsageFixture()
		mutate(&u)
		if u.Valid() {
			t.Errorf("accepted invalid usage: %+v", u)
		}
	}
	for _, bad := range []UsageLimit{
		{Window: 0, Used: 1, ResetsAt: "2026-11-13T00:00:00Z"},
		{Window: MaxUsageWindow + 1, Used: 1, ResetsAt: "2026-11-13T00:00:00Z"},
		{Window: 300, Used: -1, ResetsAt: "2026-11-13T00:00:00Z"},
		{Window: 300, Used: 100.1, ResetsAt: "2026-11-13T00:00:00Z"},
		{Window: 300, Used: math.NaN(), ResetsAt: "2026-11-13T00:00:00Z"},
		{Window: 300, Used: math.Inf(1), ResetsAt: "2026-11-13T00:00:00Z"},
		{Window: 300, Used: 1, ResetsAt: "2026-11-13T01:00:00+01:00"},
		{Window: 300, Used: 1, ResetsAt: "2026-11-13T00:00:00.1Z"},
		{Window: 300, Used: 1, ResetsAt: "1970-01-01T00:00:00Z"},
		{Window: 300, Used: 1, ResetsAt: "1969-12-31T23:59:59Z"},
	} {
		if bad.Valid() {
			t.Errorf("accepted invalid window: %+v", bad)
		}
	}
	for _, used := range []float64{0, 100} {
		u := validUsageFixture()
		u.Limits[0].Used = used
		if !u.Valid() {
			t.Fatal("rejected boundary percentage")
		}
	}
	in := time.Date(2026, 11, 12, 1, 0, 0, 999999999, time.FixedZone("offset", 3600))
	if got := UsageTime(in); got != "2026-11-12T00:00:00Z" || !ValidUsageTime(got) {
		t.Fatal(got)
	}
}
