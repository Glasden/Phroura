package app

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// spendFake answers stats.summary from canned results by grouping, and
// keeps what it was asked, each checked as the serve checks it.
type spendFake struct {
	t      *testing.T
	asked  []proto.StatsSummaryParams
	by     map[string]proto.StatsSummaryResult
	before func(context.Context, proto.StatsSummaryParams)
}

func (f *spendFake) StatsSummary(ctx context.Context, p proto.StatsSummaryParams) (proto.StatsSummaryResult, error) {
	if err := p.Validate(); err != nil {
		f.t.Errorf("invalid params %+v: %v", p, err)
	}
	if p.Scan != nil && !*p.Scan && (p.MaxAge == nil || *p.MaxAge != 30_000) {
		f.t.Errorf("without 30 seconds' MaxAge: %+v", p)
	}
	f.asked = append(f.asked, p)
	if f.before != nil {
		f.before(ctx, p)
	}
	r := f.by[strings.Join(p.By, ",")]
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
			res, err := spendFetch(context.Background(), context.Background(), f, spendInput{q: tc.q, scan: tc.scan, offset: 480, projects: tc.projects}, &spendCache{})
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
	res, err := spendFetch(context.Background(), context.Background(), f, spendInput{q: spendQuery{from: now.Add(-time.Hour), to: now, pages: 1}}, &spendCache{})
	if err != nil || len(res.agents) != 0 || len(f.asked) != 1 {
		t.Fatalf("res %+v, err %v, asked %d", res, err, len(f.asked))
	}
}

type spendFixture struct {
	t        *testing.T
	a        *App
	platform *fakePlatform
	caller   *spendFake
	page     *view.SpendPage
	now      time.Time
	poll     func()
	pollAt   time.Time
}

func newSpendFixture(t *testing.T) *spendFixture {
	t.Helper()
	f := &spendFixture{t: t, platform: &fakePlatform{}, now: time.Date(2026, 11, 24, 15, 0, 0, 0, time.Local)}
	f.a = New(Options{Platform: f.platform})
	t.Cleanup(func() {
		f.a.cancel()
		f.a.workers.Wait()
	})
	f.a.now = func() time.Time { return f.now }
	f.a.after = func(d time.Duration, fn func()) func() {
		if d != 5*time.Minute {
			t.Errorf("poll delay %v", d)
		}
		f.poll = fn
		f.pollAt = f.now.Add(d)
		return func() { f.poll = nil }
	}
	f.a.m.Page = view.PageSettings
	for group := 0; group < 64 && !f.a.m.SpendPageOpen(); group++ {
		f.a.m.Settings.Group = group
	}
	if !f.a.m.SpendPageOpen() {
		t.Fatal("no analytics group")
	}
	f.page = &f.a.m.SpendPage
	f.a.current = &connection{ctx: f.a.ctx, chatQueue: &chatQueue{}}
	f.caller = &spendFake{t: t, by: map[string]proto.StatsSummaryResult{"agent": spendOverview()}}
	for dim, keys := range map[string][]string{"model": {"m1", ""}, "project": {"/work", ""}} {
		var result proto.StatsSummaryResult
		for _, key := range keys {
			result.Rows = append(result.Rows, proto.StatsSummaryRow{
				Key: map[string]string{dim: key}, StatsTotals: proto.StatsTotals{Cost: ptr(int64(1)), StatsTokenCounts: proto.StatsTokenCounts{Input: 1}},
			})
		}
		f.caller.by["day,"+dim] = result
		f.caller.by["month,"+dim] = result
	}
	f.a.spend.caller = f.caller
	return f
}

// finish runs the worker's UI update, including a read it starts in turn.
func (f *spendFixture) finish() {
	f.t.Helper()
	for i := 0; i < 3; i++ {
		f.a.workers.Wait()
		f.platform.drain()
		if f.a.spend.cancel == nil {
			return
		}
	}
	f.t.Fatal("reads keep restarting")
}

// pause holds a request until released or the connection is shut down.
func (f *spendFixture) pause(query string) (started <-chan context.Context, release func()) {
	f.t.Helper()
	entered := make(chan context.Context, 1)
	gate := make(chan struct{})
	first := true
	f.caller.before = func(ctx context.Context, p proto.StatsSummaryParams) {
		if !first || spendAskedQuery(p) != query {
			return
		}
		first = false
		entered <- ctx
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	return entered, func() { close(gate) }
}

func waitSpendCall(t *testing.T, started <-chan context.Context) context.Context {
	t.Helper()
	select {
	case ctx := <-started:
		return ctx
	case <-time.After(3 * time.Second):
		t.Fatal("query did not start")
		return nil
	}
}

func spendAskedQuery(p proto.StatsSummaryParams) string {
	if _, parts := p.Filter[proto.StatsBySession]; parts {
		return "Q5"
	}
	switch p.By[0] {
	case proto.StatsByAgent:
		return "Q1"
	case proto.StatsByDay, proto.StatsByMonth:
		return "Q2"
	case proto.StatsByOrigin:
		return "Q3"
	case proto.StatsBySession:
		return "Q4"
	}
	return strings.Join(p.By, ",")
}

func (f *spendFixture) checkCalls(want ...string) []proto.StatsSummaryParams {
	f.t.Helper()
	f.finish()
	asked := f.caller.asked
	f.caller.asked = nil
	var got []string
	for _, p := range asked {
		got = append(got, spendAskedQuery(p))
	}
	if !slices.Equal(got, want) {
		f.t.Fatalf("queries %v, want %v", got, want)
	}
	return asked
}

func TestSpendSelectionQueries(t *testing.T) {
	f := newSpendFixture(t)
	p := f.page
	f.a.syncSpend()
	if !p.Busy || p.Loaded || p.Stale || p.ChartStale {
		t.Fatalf("first read: %+v", p)
	}
	f.checkCalls("Q1", "Q2", "Q3", "Q4")
	if !p.Loaded || p.Agent != "codex" || p.Busy || p.Stale || p.ChartStale {
		t.Fatalf("first read completed: %+v", p)
	}
	for _, step := range []struct {
		name   string
		change func()
		want   []string
	}{
		{"focus legend", func() { p.Focusing, p.Focus = true, "m1" }, []string{"Q4"}},
		{"clear focus", func() { p.Focusing = false }, []string{"Q4"}},
		{"tokens", func() { p.Tokens = true }, []string{"Q4"}},
		{"cost", func() { p.Tokens = false }, []string{"Q4"}},
		{"page", func() { p.Pages = 2 }, []string{"Q4"}},
		{"expand", func() { p.Open = "s1" }, []string{"Q5"}},
		{"collapse", func() { p.Open = "" }, nil},
		{"expand same row", func() { p.Open = "s1" }, nil},
		{"expand another row", func() { p.Open = "s2" }, []string{"Q5"}},
		{"dimension with a row open", func() { p.Dim = view.SpendByOrigin }, []string{"Q2", "Q5"}},
		{"harness with a row open", func() { p.Agent = "claude" }, []string{"Q2", "Q3", "Q4", "Q5"}},
		{"collapse again", func() { p.Open = "" }, nil},
		{"dimension", func() { p.Dim = view.SpendByProject }, []string{"Q2"}},
		{"harness", func() { p.Agent = "codex" }, []string{"Q2", "Q3", "Q4"}},
		{"focus unassigned projects", func() { p.Focusing, p.Focus = true, "" }, []string{"Q4"}},
		{"open project parts", func() { p.Open = "s1" }, []string{"Q5"}},
		{"project definitions", func() { f.a.projects.List = []localstate.Project{{Dir: "/work"}} }, []string{"Q2", "Q4", "Q5"}},
		{"focused dimension", func() { p.Dim = view.SpendByModel }, []string{"Q2", "Q4", "Q5"}},
		{"project definitions unused", func() { f.a.projects.List = nil }, nil},
		{"range and bucket", func() {
			p.Range = view.SpendRange{Kind: view.SpendCustom, From: "2026-07-01", To: "2026-11-24"}
		}, []string{"Q1", "Q2", "Q3", "Q4", "Q5"}},
		{"unavailable harness falls back", func() { p.Agent = "unknown" }, nil},
	} {
		t.Run(step.name, func(t *testing.T) {
			step.change()
			f.a.syncSpend()
			f.checkCalls(step.want...)
			f.a.syncSpend()
			f.checkCalls()
			if p.Stale || p.ChartStale || p.Err != "" || p.PartsOf != p.Open || p.Agent == "unknown" {
				t.Errorf("page after read: %+v", p)
			}
		})
	}
}

func TestSpendSwitchWhileReading(t *testing.T) {
	for _, old := range [][]string{{"Q1", "Q2"}, {"Q1", "Q2", "Q3", "Q4"}} {
		t.Run("blocked "+old[len(old)-1], func(t *testing.T) {
			f := newSpendFixture(t)
			p := f.page
			p.Agent = "claude"
			f.a.syncSpend()
			f.checkCalls("Q1", "Q2", "Q3", "Q4")

			started, release := f.pause(old[len(old)-1])
			f.a.spendRetry()
			ctx := waitSpendCall(t, started)
			p.Agent = "codex"
			f.a.syncSpend()
			if ctx.Err() != nil || !p.Stale || !p.ChartStale {
				t.Errorf("switch: context %v, stale %v/%v", ctx.Err(), p.Stale, p.ChartStale)
			}
			release()
			asked := f.checkCalls(slices.Concat(old, []string{"Q1", "Q2", "Q3", "Q4"})...)
			for _, req := range asked[1:len(old)] {
				if req.Filter["agent"] != "claude" {
					t.Errorf("previous selection: %+v", req)
				}
			}
			for _, req := range asked[len(old)+1:] {
				if req.Filter["agent"] != "codex" {
					t.Errorf("new selection: %+v", req)
				}
			}
			f.a.syncSpend()
			f.checkCalls()
			if p.Agent != "codex" || p.Totals.Requests != 50 || p.Stale || p.ChartStale {
				t.Errorf("final selection: %+v", p)
			}
		})
	}
}

func TestSpendDiscardedFallbackKeepsHarness(t *testing.T) {
	f := newSpendFixture(t)
	f.page.Agent = "codex"
	f.page.Range.Kind = view.SpendLast7
	claude := spendOverview()
	claude.Rows = claude.Rows[:1]
	delete(claude.Roots, "codex")
	f.caller.by["agent"] = claude
	started, release := f.pause("Q4")
	f.a.syncSpend()
	ctx := waitSpendCall(t, started)
	f.page.Range = view.SpendRange{}
	f.a.syncSpend()
	if ctx.Err() != nil {
		t.Errorf("in-flight request was canceled: %v", ctx.Err())
	}
	f.caller.by["agent"] = spendOverview()
	release()
	asked := f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q1", "Q2", "Q3", "Q4")
	for _, req := range asked[1:4] {
		if req.Filter["agent"] != "claude" {
			t.Errorf("short range did not fall back: %+v", req)
		}
	}
	for _, req := range asked[5:] {
		if req.Filter["agent"] != "codex" {
			t.Errorf("long range lost selected harness: %+v", req)
		}
	}
	if p := f.page; p.Agent != "codex" || p.Totals.Requests != 50 || p.Stale || p.ChartStale {
		t.Errorf("page after long range loaded: %+v", p)
	}
}

func TestSpendCarriesScanAcrossSelectionChange(t *testing.T) {
	t.Run("before Q1", func(t *testing.T) {
		f := newSpendFixture(t)
		f.page.Range.Kind = view.SpendLast7
		started, release := f.pause("Q1")
		a := f.a
		// readSpend takes the offset after installing the cancel func and
		// before starting the worker. Switch the range at that point.
		a.now = func() time.Time {
			if a.spend.cancel != nil && f.page.Range.Kind == view.SpendLast7 {
				f.page.Range = view.SpendRange{}
				a.syncSpend()
			}
			return f.now
		}
		a.syncSpend()
		a.workers.Wait()
		if len(f.caller.asked) != 0 {
			t.Fatalf("discarded read sent queries: %+v", f.caller.asked)
		}
		f.platform.drain()
		waitSpendCall(t, started)
		release()
		asked := f.checkCalls("Q1", "Q2", "Q3", "Q4")
		if first := asked[0]; first.Scan != nil || first.MaxAge != nil {
			t.Errorf("replacement's first query must scan: %+v", first)
		}
	})
	t.Run("after Q1", func(t *testing.T) {
		f := newSpendFixture(t)
		f.page.Range.Kind = view.SpendLast7
		started, release := f.pause("Q2")
		f.a.syncSpend()
		waitSpendCall(t, started)
		f.page.Range = view.SpendRange{}
		f.a.syncSpend()
		release()
		asked := f.checkCalls("Q1", "Q2", "Q1", "Q2", "Q3", "Q4")
		if first, replacement := asked[0], asked[2]; first.Scan != nil || replacement.Scan == nil || *replacement.Scan {
			t.Errorf("expected only original Q1 to scan: %+v followed by %+v", first, replacement)
		}
	})
}

func TestSpendReusesCompletedQueriesAfterCancel(t *testing.T) {
	f := newSpendFixture(t)
	f.a.syncSpend()
	f.checkCalls("Q1", "Q2", "Q3", "Q4")
	f.page.Range.Kind = view.SpendLast7
	started, release := f.pause("Q2")
	f.a.syncSpend()
	ctx := waitSpendCall(t, started)
	f.page.Tokens = true
	f.a.syncSpend()
	if ctx.Err() != nil {
		t.Errorf("in-flight request was canceled: %v", ctx.Err())
	}
	release()
	asked := f.checkCalls("Q1", "Q2", "Q3", "Q4")
	if asked[3].Order != proto.StatsOrderTokens || f.page.Agent != "codex" || !f.page.Loaded {
		t.Errorf("ranking %+v, page %+v", asked[3], f.page)
	}
}

func TestSpendAppliesReadThatMatchesAgain(t *testing.T) {
	f := newSpendFixture(t)
	f.a.syncSpend()
	f.checkCalls("Q1", "Q2", "Q3", "Q4")

	started, release := f.pause("Q4")
	f.page.Range = view.SpendRange{Kind: view.SpendLast7}
	f.a.syncSpend()
	ctx := waitSpendCall(t, started)
	f.page.Tokens = true
	f.a.syncSpend()
	f.page.Tokens = false
	f.a.syncSpend()
	if ctx.Err() != nil {
		t.Errorf("in-flight request was canceled: %v", ctx.Err())
	}
	release()
	// A completed answer is applied in its own callback, without a new read.
	f.a.workers.Wait()
	f.platform.drain()
	if f.a.spend.cancel != nil || f.page.Stale || f.page.ChartStale || len(f.page.Buckets) != 7 {
		t.Errorf("matching result did not apply immediately: %+v", f.page)
	}
	f.checkCalls("Q1", "Q2", "Q3", "Q4")
}

func TestSpendPollingAndRetry(t *testing.T) {
	f := newSpendFixture(t)
	f.page.Open = "s1"
	f.a.syncSpend()
	asked := f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q5")
	if asked[0].Scan != nil {
		t.Fatalf("first query must scan: %+v", asked[0])
	}
	if f.poll == nil {
		t.Fatal("no poll scheduled")
	}
	f.now = f.now.Add(5 * time.Minute)
	overview := spendOverview()
	overview.Rows[1].Requests = 60
	f.caller.by["agent"] = overview
	started, release := f.pause("Q1")
	f.poll()
	waitSpendCall(t, started)
	if f.page.Busy || !f.page.Loaded || f.page.Totals.Requests != 50 {
		t.Errorf("poll while in flight: %+v", f.page)
	}
	release()
	for _, req := range f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q5") {
		if req.Scan == nil || *req.Scan {
			t.Errorf("poll scanned: %+v", req)
		}
	}
	if f.page.Busy || f.page.Totals.Requests != 60 {
		t.Errorf("poll completed: %+v", f.page)
	}
	started, release = f.pause("Q1")
	f.a.spendRetry()
	waitSpendCall(t, started)
	if !f.page.Busy {
		t.Error("retry did not set Busy")
	}
	release()
	asked = f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q5")
	if asked[0].Scan != nil || asked[0].MaxAge != nil {
		t.Errorf("retry query must scan: %+v", asked[0])
	}
}

func TestSpendInteractionPreservesPollDeadline(t *testing.T) {
	f := newSpendFixture(t)
	f.a.syncSpend()
	f.checkCalls("Q1", "Q2", "Q3", "Q4")
	f.now = f.now.Add(4 * time.Minute)
	f.page.Open = "s1"
	f.a.syncSpend()
	f.checkCalls("Q5")
	f.now = f.now.Add(time.Minute + time.Second)
	if f.poll == nil || f.pollAt.After(f.now) {
		t.Fatalf("poll should be due at %v, scheduled for %v", f.now, f.pollAt)
	}
	f.poll()
	for _, req := range f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q5") {
		if req.Scan == nil || *req.Scan {
			t.Errorf("poll scanned: %+v", req)
		}
	}
}

func TestSpendCacheUsesUTCOffset(t *testing.T) {
	f := newSpendFixture(t)
	f.now = f.now.UTC()
	f.a.syncSpend()
	first := f.checkCalls("Q1", "Q2", "Q3", "Q4")[1]
	f.now = f.now.In(time.FixedZone("local", 3600))
	f.a.readSpend(f.a.spend.asked, spendChanged)
	second := f.checkCalls("Q1", "Q2", "Q3", "Q4")[1]
	if first.From != second.From || first.To != second.To || first.UTCOffset != 0 || second.UTCOffset != 60 {
		t.Errorf("expected the chart query with a new offset: %+v followed by %+v", first, second)
	}
}

func TestSpendStale(t *testing.T) {
	for _, tc := range []struct {
		name         string
		change       func(*spendFixture)
		stale, chart bool
	}{
		{"harness", func(f *spendFixture) { f.page.Agent = "claude" }, true, true},
		{"range start", func(f *spendFixture) { f.page.Range.Kind = view.SpendLast7 }, true, true},
		{"range end", func(f *spendFixture) {
			from := f.page.From.Local().Format(time.DateOnly)
			to := f.page.To.Local().AddDate(0, 0, -2).Format(time.DateOnly)
			f.page.Range = view.SpendRange{Kind: view.SpendCustom, From: from, To: to}
		}, true, true},
		{"dimension", func(f *spendFixture) { f.page.Dim = view.SpendByOrigin }, false, true},
		{"bucket only", func(f *spendFixture) { f.a.spend.displayed.q.monthly = true }, false, true},
		{"order and row", func(f *spendFixture) { f.page.Tokens, f.page.Open = true, "s1" }, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpendFixture(t)
			f.a.syncSpend()
			f.checkCalls("Q1", "Q2", "Q3", "Q4")
			tc.change(f)
			f.a.syncSpend()
			if p := f.page; !p.Loaded || p.Stale != tc.stale || p.ChartStale != tc.chart {
				t.Errorf("loaded/stale/chart %v/%v/%v, want true/%v/%v", p.Loaded, p.Stale, p.ChartStale, tc.stale, tc.chart)
			}
		})
	}
}

func TestSpendChartStaleWhenProjectsChange(t *testing.T) {
	f := newSpendFixture(t)
	f.page.Dim = view.SpendByProject
	f.a.projects.List = []localstate.Project{{Dir: "/work"}}
	f.a.syncSpend()
	f.checkCalls("Q1", "Q2", "Q3", "Q4")
	started, release := f.pause("Q2")
	f.a.projects.List = append(f.a.projects.List, localstate.Project{Dir: "/work/web"})
	f.a.syncSpend()
	waitSpendCall(t, started)
	if p := f.page; !p.Loaded || p.Stale || !p.ChartStale {
		t.Errorf("loaded/stale/chart %v/%v/%v, want true/false/true", p.Loaded, p.Stale, p.ChartStale)
	}
	release()
	asked := f.checkCalls("Q2")
	if !slices.Equal(asked[0].Projects, []string{"/work", "/work/web"}) || f.page.ChartStale {
		t.Errorf("replacement projects %v, chart stale %v", asked[0].Projects, f.page.ChartStale)
	}
}

func TestSpendAccountChangesQueriesAndStaleness(t *testing.T) {
	const account = "0123456789abcdef"
	const home = "/home/u/codex"
	f := newSpendFixture(t)
	a, p := f.a, f.page
	p.Open = "s1"
	a.syncSpend()
	f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q5")
	a.usage.conn = a.current
	a.usage.version++
	a.usage.entries = map[usageKey]proto.AgentUsage{
		{agent: "codex", home: home}: {
			Agent: "codex", Home: home, Account: account, At: f.now.Format(time.RFC3339),
			Limits: []proto.UsageLimit{{Window: int(p.To.Sub(p.From) / time.Minute), ResetsAt: p.To.Format(time.RFC3339)}},
		},
	}
	p.Range = view.SpendRange{Kind: view.SpendThisCycle, Home: home}
	a.syncSpend()
	q := a.spend.asked.q
	if !p.From.Equal(q.from) || !p.To.Equal(q.to) || !p.Stale || !p.ChartStale {
		t.Errorf("account-only change: shown %v – %v, current %v – %v, stale %v/%v", p.From, p.To, q.from, q.to, p.Stale, p.ChartStale)
	}
	for _, req := range f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q5") {
		if req.Filter["account"] != account {
			t.Errorf("missing account: %+v", req)
		}
	}
	if p.Stale || p.ChartStale {
		t.Errorf("staleness after read: %v/%v", p.Stale, p.ChartStale)
	}
}

func TestSpendReplacedConnection(t *testing.T) {
	f := newSpendFixture(t)
	const home = "/home/u/codex"
	f.a.usage.conn = f.a.current
	f.a.usage.version++
	f.a.usage.entries = map[usageKey]proto.AgentUsage{
		{agent: "codex", home: home}: {
			Agent: "codex", Home: home, At: f.now.Format(time.RFC3339),
			Limits: []proto.UsageLimit{{Window: proto.UsageSevenDays, ResetsAt: f.now.Add(time.Hour).Format(time.RFC3339)}},
		},
	}
	f.page.Open = "s1"
	f.a.syncSpend()
	f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q5")
	if !f.page.Loaded || f.page.Totals.Requests == 0 || len(f.page.Roots) == 0 || len(f.page.Cycles) != 1 {
		t.Fatalf("missing old data: %+v", f.page)
	}
	started, release := f.pause("Q1")
	f.a.spendRetry()
	ctx := waitSpendCall(t, started)
	f.a.spendRetry()
	if f.a.spend.refresh != spendScanRefresh {
		t.Fatal("retry was not queued")
	}
	// The replacement has not finished starting its helper.
	f.a.current = &connection{ctx: f.a.ctx}
	f.a.syncSpend()
	if ctx.Err() != nil || f.a.spend.refresh != spendChanged || !reflect.DeepEqual(f.a.spend.cache, spendCache{}) {
		t.Errorf("old read state survived: context %v, refresh %v, cache %+v", ctx.Err(), f.a.spend.refresh, f.a.spend.cache)
	}
	want := view.SpendPage{State: view.SpendOffline, Agent: "codex", Open: "s1"}
	if !reflect.DeepEqual(*f.page, want) {
		t.Errorf("page after connection change: %+v", f.page)
	}
	release()
	f.checkCalls("Q1")
	if !reflect.DeepEqual(*f.page, want) {
		t.Errorf("old callback changed the page: %+v", f.page)
	}
	f.a.current.chatQueue = &chatQueue{}
	f.a.syncSpend()
	asked := f.checkCalls("Q1", "Q2", "Q3", "Q4", "Q5")
	if asked[0].Scan != nil || !f.page.Loaded {
		t.Errorf("replacement's first read: params %+v, loaded %v", asked[0], f.page.Loaded)
	}
}

func TestSpendCycleRefresh(t *testing.T) {
	f := newSpendFixture(t)
	a, p := f.a, f.page
	a.current = nil
	a.serverHome, p.Agent = "/home/u", "claude"
	a.usage.entries = make(map[usageKey]proto.AgentUsage)
	for _, agent := range []string{"claude", "codex"} {
		home := "/home/u/" + agent
		a.usage.entries[usageKey{agent: agent, home: home}] = proto.AgentUsage{
			Agent: agent, Home: home, At: f.now.Format(time.RFC3339),
			Limits: []proto.UsageLimit{{Window: proto.UsageSevenDays, ResetsAt: f.now.Add(time.Hour).Format(time.RFC3339)}},
		}
	}
	a.syncSpend()
	if len(p.Cycles) != 1 || !slices.Equal(p.Cycles[0].Homes, []string{"~/claude"}) {
		t.Fatalf("initial cycles: %+v", p.Cycles)
	}
	at := a.spend.cycleAt
	f.now = f.now.Add(time.Second)
	a.syncSpend()
	if a.spend.cycleAt != at {
		t.Error("recomputed within one second")
	}
	f.now = f.now.Add(time.Nanosecond)
	a.syncSpend()
	if a.spend.cycleAt != f.now {
		t.Error("did not recompute after one second")
	}
	p.Agent = "codex"
	a.syncSpend()
	if len(p.Cycles) != 1 || !slices.Equal(p.Cycles[0].Homes, []string{"~/codex"}) {
		t.Fatalf("cycles after harness changed: %+v", p.Cycles)
	}
	a.serverHome = "/new"
	a.syncSpend()
	if len(p.Cycles) != 1 || !slices.Equal(p.Cycles[0].Homes, []string{"/home/u/codex"}) {
		t.Fatalf("cycles after server home changed: %+v", p.Cycles)
	}
	clear(a.usage.entries)
	a.usage.version++
	a.syncSpend()
	if len(p.Cycles) != 0 {
		t.Errorf("cycles after entries changed: %+v", p.Cycles)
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
