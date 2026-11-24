package proto

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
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
	if len(r.Usage) != 3 || !slices.Equal(UsageAgents, []string{AgentClaude, AgentCodex, AgentAgy}) {
		t.Fatal("incomplete result")
	}
	for i, u := range r.Usage {
		if !u.Valid() || u.Agent != UsageAgents[i] {
			t.Fatalf("invalid usage vector: %+v", u)
		}
	}
	if c := r.Usage[1].Credits; c == nil || c.Balance == nil || *c.Balance != 9591.35 || r.Usage[0].Credits != nil {
		t.Fatalf("credits vector: %+v", c)
	}
	if r.Usage[1].Account != "5c1f0e7a92d4b836" || r.Usage[0].Account != "" {
		t.Fatalf("account vector: %+v", r.Usage)
	}
	spec, ok := LookupAgent(AgentAgy)
	if !ok || !spec.Usage || spec.UsageRecords || !spec.StatuslineWindow || !spec.UsageProbe {
		t.Fatal("incorrect agy usage or statusline capabilities")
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
	// The account is the later reading's, or the other's where it tells none.
	for _, tc := range []struct{ older, newer, want string }{
		{"aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb", "bbbbbbbbbbbbbbbb"},
		{"aaaaaaaaaaaaaaaa", "", "aaaaaaaaaaaaaaaa"},
		{"", "bbbbbbbbbbbbbbbb", "bbbbbbbbbbbbbbbb"},
	} {
		o, n := older, newer
		o.Account, n.Account = tc.older, tc.newer
		for _, got := range []AgentUsage{MergeRecordUsage(o, n), MergeRecordUsage(n, o)} {
			if got.Account != tc.want {
				t.Errorf("accounts %q, %q: merged %q", tc.older, tc.newer, got.Account)
			}
		}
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
		func(u *AgentUsage) { u.Account = "5C1F0E7A92D4B836" },
		func(u *AgentUsage) { u.Account = "5c1f0e7a92d4b83" },
		func(u *AgentUsage) { u.Account = "5c1f0e7a92d4b8360" },
		func(u *AgentUsage) { u.Account = "5c1f0e7a92d4b83g" },
		func(u *AgentUsage) { u.Account = "5c1f0e7a92d4b8\u00e9" },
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
	if u := validUsageFixture(); func() bool { u.Account = "0123456789abcdef"; return !u.Valid() }() {
		t.Fatal("rejected a valid account")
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

func TestUsageProbeProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.33 ")
	if !ok {
		t.Fatal("missing usage.probe section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	if !strings.Contains(section, "`"+MethodUsageProbe+"`") || !slices.Contains(ChannelBMethods, MethodUsageProbe) {
		t.Fatal("usage.probe is not a channel B method of its section")
	}
	_, block, ok := strings.Cut(section, "```jsonc\n")
	if !ok {
		t.Fatal("missing usage.probe vectors")
	}
	block, _, _ = strings.Cut(block, "```")
	_, block, ok = strings.Cut(block, "// usage.probe params\n")
	if !ok {
		t.Fatal("missing usage.probe params")
	}
	params, results, ok := strings.Cut(block, "// usage.probe result\n")
	if !ok {
		t.Fatal("missing usage.probe result")
	}
	var p UsageProbeParams
	if err := json.Unmarshal([]byte(strings.TrimSpace(params)), &p); err != nil || p.Validate() != nil || p.Agent != AgentAgy {
		t.Fatalf("invalid params %+v: %v", p, err)
	}
	told, missing, ok := strings.Cut(results, "// usage.probe result：没问到\n")
	if !ok {
		t.Fatal("missing the reason vector")
	}
	var r UsageProbeResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(told)), &r); err != nil {
		t.Fatal(err)
	}
	if !r.Valid(AgentAgy) || len(r.Usage.Groups) != 2 || r.Usage.Credits == nil || r.Usage.Credits.Balance == nil || *r.Usage.Credits.Balance != 0 {
		t.Fatalf("usage vector: %+v", r.Usage)
	}
	if r.Valid(AgentCodex) {
		t.Fatal("another agent's usage accepted")
	}
	usage := r.Usage
	r = UsageProbeResult{}
	if err := json.Unmarshal([]byte(strings.TrimSpace(missing)), &r); err != nil || !r.Valid(AgentAgy) || r.Reason != UsageProbeMissing {
		t.Fatalf("reason vector %+v: %v", r, err)
	}
	if (&UsageProbeParams{Agent: "future"}).Validate() == nil {
		t.Fatal("unregistered kind accepted")
	}
	for _, bad := range []UsageProbeResult{{}, {Reason: "later"}, {Usage: usage, Reason: UsageProbeFailed}} {
		if bad.Valid(AgentAgy) {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestUsageCreditsAndGroups(t *testing.T) {
	balance := func(v float64) *UsageCredits { return &UsageCredits{Balance: &v} }
	for _, c := range []*UsageCredits{balance(0), balance(9591.35), balance(MaxUsageCredits), {Unlimited: true}} {
		u := validUsageFixture()
		u.Credits = c
		if !u.Valid() {
			t.Errorf("rejected credits %+v", *c)
		}
	}
	both := balance(1)
	both.Unlimited = true
	for _, c := range []*UsageCredits{{}, both, balance(-1), balance(MaxUsageCredits * 2), balance(math.NaN()), balance(math.Inf(1))} {
		u := validUsageFixture()
		u.Credits = c
		if u.Valid() {
			t.Errorf("accepted credits %+v", *c)
		}
	}
	grouped := func() AgentUsage {
		u := validUsageFixture()
		u.Agent, u.Home = AgentAgy, "/home/u/.gemini"
		other := []UsageLimit{{Window: 300, Used: 0, ResetsAt: "2026-11-13T00:00:00Z"}}
		u.Groups = []UsageGroup{{Name: "Gemini Models", Limits: slices.Clone(u.Limits)}, {Name: "Claude and GPT models", Limits: other}}
		return u
	}
	if !grouped().Valid() {
		t.Fatal("rejected groups")
	}
	for _, mutate := range []func(*AgentUsage){
		func(u *AgentUsage) { u.Groups = []UsageGroup{} },
		func(u *AgentUsage) { u.Groups[0].Limits[0].Used = 11 },
		func(u *AgentUsage) { u.Groups[1].Name = "" },
		func(u *AgentUsage) { u.Groups[1].Name = strings.Repeat("x", MaxUsageGroupName+1) },
		func(u *AgentUsage) { u.Groups[1].Name = "Gemini\u202e" },
		func(u *AgentUsage) { u.Groups[1].Name = "bad\xff" },
		func(u *AgentUsage) { u.Groups[1].Limits = nil },
		func(u *AgentUsage) {
			for len(u.Groups) <= MaxUsageGroups {
				u.Groups = append(u.Groups, u.Groups[1])
			}
		},
	} {
		u := grouped()
		mutate(&u)
		if u.Valid() {
			t.Errorf("accepted groups %+v", u.Groups)
		}
	}
}

// A balance is the newer reading's, unless an older one read within a minute
// of it has less left (ADR-0096).
func TestMergeRecordUsageCredits(t *testing.T) {
	reading := func(at string, balance float64) AgentUsage {
		u := AgentUsage{Agent: AgentCodex, Home: "/home/u/.codex", At: at, Limits: []UsageLimit{{Window: 10080, Used: 100, ResetsAt: "2026-11-23T08:49:11Z"}}}
		u.Credits = &UsageCredits{Balance: &balance}
		return u
	}
	for _, tc := range []struct {
		older, newer AgentUsage
		want         float64
	}{
		{reading("2026-11-22T09:45:18Z", 9591), reading("2026-11-22T09:45:19Z", 9592), 9591},
		{reading("2026-11-22T09:44:19Z", 9591), reading("2026-11-22T09:45:19Z", 9592), 9592},
		{reading("2026-11-22T09:45:18Z", 9593), reading("2026-11-22T09:45:19Z", 9592), 9592},
		{reading("2026-11-18T11:53:40Z", 9000), reading("2026-11-22T09:45:19Z", 23022), 23022},
	} {
		for _, got := range []AgentUsage{MergeRecordUsage(tc.older, tc.newer), MergeRecordUsage(tc.newer, tc.older)} {
			if got.Credits == nil || got.Credits.Balance == nil || *got.Credits.Balance != tc.want {
				t.Errorf("%s %v, %s %v: %+v", tc.older.At, *tc.older.Credits.Balance, tc.newer.At, *tc.newer.Credits.Balance, got.Credits)
			}
		}
	}
	older, newer := reading("2026-11-22T09:45:18Z", 9591), reading("2026-11-22T09:45:19Z", 9592)
	got := MergeRecordUsage(older, newer)
	*got.Credits.Balance = 1
	if *older.Credits.Balance != 9591 || *newer.Credits.Balance != 9592 {
		t.Fatal("merged credits share their argument's")
	}
	newer.Credits = nil
	if MergeRecordUsage(older, newer).Credits != nil {
		t.Fatal("credits the newer reading does not tell")
	}
	newer.Credits = &UsageCredits{Unlimited: true}
	if c := MergeRecordUsage(older, newer).Credits; c == nil || !c.Unlimited {
		t.Fatalf("unlimited lost: %+v", c)
	}

	// Merged one after another, a balance goes by when it was read: 10 at
	// 10:00:00 is over a minute before 100 at 10:01:40, whatever At the
	// entry it was merged into has by then.
	readings := []AgentUsage{reading("2026-11-22T10:00:00Z", 10), reading("2026-11-22T10:00:50Z", 100), reading("2026-11-22T10:01:40Z", 100)}
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 0, 2}, {0, 2, 1}} {
		u := readings[order[0]]
		for _, i := range order[1:] {
			u = MergeRecordUsage(u, readings[i])
		}
		if *u.Credits.Balance != 100 || u.At != "2026-11-22T10:01:40Z" {
			t.Errorf("order %v: %v at %s", order, *u.Credits.Balance, u.At)
		}
	}
	// Within a minute of each other, the smaller stays as more come.
	u := MergeRecordUsage(reading("2026-11-22T10:00:00Z", 10), reading("2026-11-22T10:00:30Z", 100))
	if u = MergeRecordUsage(u, reading("2026-11-22T10:00:59Z", 100)); *u.Credits.Balance != 10 {
		t.Errorf("within the minute: %v", *u.Credits.Balance)
	}
}

func TestUsageProbeResultCarriesGroups(t *testing.T) {
	u := AgentUsage{Agent: AgentAgy, Home: "/home/u/.gemini", At: "2026-11-22T10:04:25Z", Limits: []UsageLimit{{Window: 300, Used: 1, ResetsAt: "2026-11-22T15:04:25Z"}}}
	if (UsageProbeResult{Usage: &u}).Valid(AgentAgy) {
		t.Fatal("an answer without its groups")
	}
	u.Groups = []UsageGroup{{Name: "Gemini Models", Limits: u.Limits}}
	if !(UsageProbeResult{Usage: &u}).Valid(AgentAgy) {
		t.Fatal("one group")
	}
}
