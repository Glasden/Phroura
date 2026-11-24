package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// spendFake answers stats.summary from canned results by grouping, and
// keeps what it was asked, each checked as the serve checks it.
type spendFake struct {
	t     *testing.T
	asked []proto.StatsSummaryParams
	by    map[string]proto.StatsSummaryResult
}

func (f *spendFake) StatsSummary(_ context.Context, p proto.StatsSummaryParams) (proto.StatsSummaryResult, error) {
	if err := p.Validate(); err != nil {
		f.t.Errorf("invalid params %+v: %v", p, err)
	}
	f.asked = append(f.asked, p)
	key := ""
	for i, b := range p.By {
		if i > 0 {
			key += ","
		}
		key += b
	}
	r := f.by[key]
	if r.Rows == nil {
		r.Rows = []proto.StatsSummaryRow{}
	}
	return r, nil
}

func ptr[T any](v T) *T { return &v }

func spendOverview() proto.StatsSummaryResult {
	return proto.StatsSummaryResult{
		Rows: []proto.StatsSummaryRow{
			{Key: map[string]string{"agent": "claude"}, StatsTotals: proto.StatsTotals{Requests: 10, Cost: ptr(int64(5_000_000)), NoCacheCost: ptr(int64(40_000_000))}, Sessions: 3},
			{Key: map[string]string{"agent": "codex"}, StatsTotals: proto.StatsTotals{Requests: 50, Cost: ptr(int64(9_000_000)), NoCacheCost: ptr(int64(60_000_000))}, Sessions: 7},
		},
		Roots:     map[string][]string{"claude": {"/home/u/.claude"}, "codex": {"/home/u/.codex"}, "agy": {"/home/u/.gemini"}},
		ScannedAt: "2026-11-24T15:20:00Z",
		Gaps:      []proto.StatsGap{{From: "2026-11-01T00:00:00Z", To: "2026-11-23T12:53:21Z"}},
	}
}

func TestSpendFetch(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	from := time.Date(2026, 10, 26, 0, 0, 0, 0, loc)
	to := from.AddDate(0, 0, 30)
	for _, tc := range []struct {
		name     string
		q        spendQuery
		scan     bool
		projects []string
		check    func(t *testing.T, asked []proto.StatsSummaryParams, res spendResult)
	}{
		{name: "default harness, the most spent, by model", q: spendQuery{from: from, to: to, pages: 1}, scan: true,
			check: func(t *testing.T, asked []proto.StatsSummaryParams, res spendResult) {
				if res.agent != "codex" || !slices.Equal(res.agents, []string{"claude", "codex", "agy"}) {
					t.Errorf("agent %q of %v", res.agent, res.agents)
				}
				if len(asked) != 4 || asked[0].Scan != nil || asked[1].Scan == nil || *asked[1].Scan {
					t.Fatalf("asked %+v", asked)
				}
				if !slices.Equal(asked[1].By, []string{"day", "model"}) || asked[1].Filter["agent"] != "codex" || asked[1].Projects != nil {
					t.Errorf("chart %+v", asked[1])
				}
				if asked[3].Order != "cost" || *asked[3].Limit != 20 || asked[0].UTCOffset != 480 {
					t.Errorf("ranking %+v", asked[3])
				}
			}},
		{name: "by project, focused on one, a row open, by tokens", q: spendQuery{agent: "claude", from: from, to: to, dim: view.SpendByProject, tokens: true, focusing: true, focus: "/home/u/proj", pages: 3, open: "s1"},
			projects: []string{"/home/u/proj", "/home/u/proj/web"},
			check: func(t *testing.T, asked []proto.StatsSummaryParams, res spendResult) {
				if res.agent != "claude" || len(asked) != 5 {
					t.Fatalf("agent %q, asked %d", res.agent, len(asked))
				}
				if asked[0].Scan == nil || *asked[0].Scan {
					t.Error("scanned unasked")
				}
				for _, i := range []int{1, 3, 4} {
					if len(asked[i].Projects) != 2 {
						t.Errorf("query %d without projects: %+v", i, asked[i])
					}
				}
				if asked[2].Projects != nil {
					t.Errorf("origins with projects: %+v", asked[2])
				}
				if asked[3].Filter["project"] != "/home/u/proj" || asked[3].Order != "tokens" || *asked[3].Limit != 60 {
					t.Errorf("ranking %+v", asked[3])
				}
				if asked[4].Filter["session"] != "s1" || !slices.Equal(asked[4].By, []string{"project"}) {
					t.Errorf("parts %+v", asked[4])
				}
			}},
		{name: "focused on the folders in no project", q: spendQuery{agent: "claude", from: from, to: to, dim: view.SpendByProject, focusing: true, focus: "", pages: 1},
			projects: []string{"/home/u/proj"},
			check: func(t *testing.T, asked []proto.StatsSummaryParams, _ spendResult) {
				if len(asked) != 4 || asked[0].Projects != nil || asked[2].Projects != nil {
					t.Fatalf("projects on queries without project: %+v", asked)
				}
				if f, ok := asked[3].Filter["project"]; !ok || f != "" || asked[3].Projects == nil {
					t.Errorf("ranking %+v", asked[3])
				}
			}},
		{name: "no projects yet: an empty list, still given", q: spendQuery{agent: "claude", from: from, to: to, dim: view.SpendByProject, pages: 1}, projects: []string{},
			check: func(t *testing.T, asked []proto.StatsSummaryParams, _ spendResult) {
				if asked[1].Projects == nil {
					t.Error("projects left out")
				}
			}},
		{name: "a cycle's account", q: spendQuery{agent: "claude", from: from, to: to.Add(time.Hour), account: "0123456789abcdef", monthly: false, pages: 1},
			check: func(t *testing.T, asked []proto.StatsSummaryParams, _ spendResult) {
				for _, p := range asked {
					if p.Filter["account"] != "0123456789abcdef" {
						t.Errorf("without the account: %+v", p)
					}
				}
			}},
		{name: "months", q: spendQuery{agent: "claude", from: from.AddDate(0, -6, 0), to: to, monthly: true, pages: 1},
			check: func(t *testing.T, asked []proto.StatsSummaryParams, _ spendResult) {
				if asked[1].By[0] != "month" {
					t.Errorf("chart %+v", asked[1])
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &spendFake{t: t, by: map[string]proto.StatsSummaryResult{"agent": spendOverview()}}
			res, err := spendFetch(context.Background(), f, spendInput{q: tc.q, scan: tc.scan, offset: 480, projects: tc.projects})
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, f.asked, res)
		})
	}
}

func TestSpendFetchNoLedger(t *testing.T) {
	f := &spendFake{t: t, by: map[string]proto.StatsSummaryResult{}}
	now := time.Now()
	res, err := spendFetch(context.Background(), f, spendInput{q: spendQuery{from: now.Add(-time.Hour), to: now, pages: 1}})
	if err != nil || len(res.agents) != 0 || len(f.asked) != 1 {
		t.Fatalf("res %+v, err %v, asked %d", res, err, len(f.asked))
	}
}

func TestFillSpend(t *testing.T) {
	from := time.Date(2026, 11, 22, 0, 0, 0, 0, time.Local)
	to := from.AddDate(0, 0, 3)
	q := spendQuery{agent: "claude", from: from, to: to, dim: view.SpendByProject, open: "s1", pages: 1}
	row := func(day, project string, cost int64, tokens int64) proto.StatsSummaryRow {
		return proto.StatsSummaryRow{Key: map[string]string{"day": day, "project": project}, StatsTotals: proto.StatsTotals{Cost: &cost, NoCacheCost: &cost, StatsTokenCounts: proto.StatsTokenCounts{Input: tokens}}}
	}
	var chart []proto.StatsSummaryRow
	for i, dir := range []string{"/p/a", "/p/b", "", "/p/c", "/p/d", "/p/e", "/p/f", "/p/g", "/p/h"} {
		chart = append(chart, row("2026-11-23", dir, int64(100-i*10)*1000, 1))
	}
	chart = append(chart, row("2026-11-24", "/p/a", 5000, 1), row("2026-12-01", "/p/a", 1, 1))
	res := spendResult{agent: "claude", agents: []string{"claude", "codex"}, overview: spendOverview(), chart: chart,
		origins: []proto.StatsSummaryRow{{Key: map[string]string{"origin": "delegated"}, Sessions: 2}, {Key: map[string]string{"origin": "direct"}, Sessions: 9}},
		ranking: proto.StatsSummaryResult{Rows: []proto.StatsSummaryRow{{Key: map[string]string{"session": "s1"}, First: "2026-11-23T01:00:00Z", Last: "2026-11-23T02:00:00Z",
			Session: &proto.StatsSummarySession{Title: "t", CWD: "/p/a/web", DelegatedBy: "ph-x-1"}}}, Total: ptr(41)},
		parts: []proto.StatsSummaryRow{{Key: map[string]string{"project": "/p/a"}, StatsTotals: proto.StatsTotals{Cost: ptr(int64(7))}}, {Key: map[string]string{"project": "/p/zz"}, StatsTotals: proto.StatsTotals{Cost: ptr(int64(3))}}},
	}
	slots := map[string]int{"/p/b": 4}
	var p view.SpendPage
	names := map[string]string{"/p/a": "alpha", "/p/a/web": "alpha"}
	fillSpend(&p, q, res, slots, func(d string) string { return names[d] }, func(d string) string { return "~" + d[len("/home/u"):] })
	if p.Delegated != 2 || p.Sessions != 3 || p.RankTotal != 41 || !p.Loaded {
		t.Errorf("delegated %d sessions %d total %d", p.Delegated, p.Sessions, p.RankTotal)
	}
	if !slices.Equal(p.Roots, []string{"~/.claude"}) || p.ScannedAt.IsZero() || p.GapEnd.IsZero() || p.NoOTel {
		t.Errorf("roots %v scanned %v gap %v %v", p.Roots, p.ScannedAt, p.GapEnd, p.NoOTel)
	}
	keys := make([]string, len(p.Series))
	for i, s := range p.Series {
		keys[i] = s.Key
		if s.Other {
			keys[i] = "*"
		}
	}
	// Six named, the sessions in no project among them and grey; the rest folded.
	if !slices.Equal(keys, []string{"/p/a", "/p/b", "", "/p/c", "/p/d", "/p/e", "*"}) {
		t.Fatalf("series %v", keys)
	}
	if p.Series[0].Name != "alpha" || p.Series[6].Cost != 40_000+30_000+20_000 {
		t.Errorf("series %+v", p.Series)
	}
	if p.Series[1].Slot != 4 || p.Series[2].Slot != -1 || p.Series[0].Slot == 4 {
		t.Errorf("slots %+v", p.Series)
	}
	if len(p.Buckets) != 3 || p.Buckets[1].Cost[0] != 100_000 || p.Buckets[2].Cost[0] != 5000 || p.Buckets[1].Cost[6] != 40_000+30_000+20_000 {
		t.Errorf("buckets %+v", p.Buckets)
	}
	if len(p.Ranking) != 1 || p.Ranking[0].Project != "alpha" || p.Ranking[0].DelegatedBy != "ph-x-1" || p.Ranking[0].Last.IsZero() {
		t.Errorf("ranking %+v", p.Ranking)
	}
	if p.PartsOf != "s1" || len(p.Parts) != 2 || p.Parts[0].Slot != 0 || p.Parts[1].Slot != -1 {
		t.Errorf("parts %+v", p.Parts)
	}
}

func TestSpendAssignSlots(t *testing.T) {
	slots := map[string]int{}
	spendAssignSlots(slots, []string{"a", "b", "c"})
	if slots["a"] != 0 || slots["b"] != 1 || slots["c"] != 2 {
		t.Fatalf("first %v", slots)
	}
	// Color follows the value, not its rank.
	spendAssignSlots(slots, []string{"c", "d"})
	if slots["c"] != 2 || slots["d"] != 3 || slots["a"] != 0 {
		t.Fatalf("second %v", slots)
	}
	spendAssignSlots(slots, []string{"e", "f"})
	// All six held: a new one takes the slot of one not shown.
	spendAssignSlots(slots, []string{"g", "a", "b", "c", "d", "e"})
	if slots["g"] != 5 || slots["a"] != 0 {
		t.Fatalf("third %v", slots)
	}
	if _, ok := slots["f"]; ok {
		t.Errorf("f kept the slot g took: %v", slots)
	}
}

func TestSpendRangeOf(t *testing.T) {
	now := time.Date(2026, 11, 24, 15, 0, 0, 0, time.Local)
	end := time.Date(2026, 11, 25, 0, 0, 0, 0, time.Local)
	from, to, _ := spendRangeOf(view.SpendRange{}, nil, now)
	if !to.Equal(end) || !from.Equal(end.AddDate(0, 0, -30)) {
		t.Errorf("30 days %v – %v", from, to)
	}
	from, _, _ = spendRangeOf(view.SpendRange{Kind: view.SpendLast7}, nil, now)
	if !from.Equal(end.AddDate(0, 0, -7)) {
		t.Errorf("7 days from %v", from)
	}
	from, to, _ = spendRangeOf(view.SpendRange{Kind: view.SpendCustom, From: "2026-11-01", To: "2026-11-03"}, nil, now)
	if !from.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local)) || !to.Equal(time.Date(2026, 11, 4, 0, 0, 0, 0, time.Local)) {
		t.Errorf("custom %v – %v", from, to)
	}
	cy := view.SpendCycle{Homes: []string{"~/.claude"}, Account: "0123456789abcdef", From: now.Add(-48 * time.Hour), Reset: now.Add(120 * time.Hour)}
	from, to, account := spendRangeOf(view.SpendRange{Kind: view.SpendThisCycle, Home: "~/.claude"}, []view.SpendCycle{cy}, now)
	if !from.Equal(cy.From) || !to.Equal(cy.Reset) || account != cy.Account {
		t.Errorf("cycle %v – %v %q", from, to, account)
	}
	// A cycle gone falls back to 30 days.
	from, _, account = spendRangeOf(view.SpendRange{Kind: view.SpendThisCycle, Home: "~/.other"}, []view.SpendCycle{cy}, now)
	if !from.Equal(end.AddDate(0, 0, -30)) || account != "" {
		t.Errorf("gone cycle %v %q", from, account)
	}
}

func TestSpendCycles(t *testing.T) {
	now := time.Date(2026, 11, 24, 15, 0, 0, 0, time.UTC)
	reset := now.Add(96 * time.Hour).Format(time.RFC3339)
	entries := map[usageKey]proto.AgentUsage{
		{agent: "claude", home: "/home/u/.claude"}: {Agent: "claude", Home: "/home/u/.claude", Account: "0123456789abcdef", At: now.Format(time.RFC3339), Limits: []proto.UsageLimit{
			{Window: 300, Used: 10, ResetsAt: now.Add(time.Hour).Format(time.RFC3339)}, {Window: 10080, Used: 40, ResetsAt: reset}}},
		{agent: "codex", home: "/home/u/.codex"}: {Agent: "codex", Home: "/home/u/.codex", At: now.Format(time.RFC3339), Limits: []proto.UsageLimit{{Window: 300, Used: 1, ResetsAt: reset}}},
	}
	cycles := spendCycles(entries, "claude", "/home/u", now)
	if len(cycles) != 1 || cycles[0].Account != "0123456789abcdef" || !slices.Equal(cycles[0].Homes, []string{"~/.claude"}) || cycles[0].Reset.Sub(cycles[0].From) != 7*24*time.Hour {
		t.Errorf("claude %+v", cycles)
	}
	if got := spendCycles(entries, "codex", "/home/u", now); len(got) != 0 {
		t.Errorf("codex has no weekly window: %+v", got)
	}
}
