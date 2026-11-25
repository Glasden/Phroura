package view

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// spendSample is the analytics page of a month of Claude Code: four models
// and the rest, a delegated session in the ranking, the first row open.
func spendSample(now time.Time) SpendPage {
	y, mo, d := now.Local().Date()
	to := time.Date(y, mo, d+1, 0, 0, 0, 0, time.Local)
	from := to.AddDate(0, 0, -30)
	p := SpendPage{
		Loaded: true, Agent: "claude", Agents: []string{"claude", "codex", "agy"}, Dim: SpendByModel, Open: "8f3c2a1b-77d0-4f5e-9a1c-2b6d0e4f9a10",
		From: from, To: to,
		Cycles: []SpendCycle{{Homes: []string{"~/.claude"}, Account: "0123456789abcdef", From: now.Add(-3 * 24 * time.Hour), Reset: now.Add(4 * 24 * time.Hour)}},
		Series: []SpendSeries{
			{Key: "claude-opus-5-5", Slot: 0}, {Key: "claude-sonnet-5-5", Slot: 1}, {Key: "claude-fable-5-2", Slot: 2},
			{Key: "claude-haiku-5-5", Slot: 3}, {Other: true, Slot: -1},
		},
		Roots:     []string{"~/.claude", "~/.claude-profiles/alt1"},
		ScannedAt: now.Add(-4 * time.Minute),
		GapEnd:    now.Add(-26 * time.Hour),
	}
	base := []float64{38e6, 14e6, 6e6, 1.2e6, .6e6}
	var cost, tokens int64
	for i := range 30 {
		b := SpendBucket{Start: from.AddDate(0, 0, i), Cost: make([]int64, 5), Tokens: make([]int64, 5)}
		weekend := b.Start.Weekday() == time.Saturday || b.Start.Weekday() == time.Sunday
		for j, v := range base {
			f := 1 + .55*math.Sin(float64(i)*.7+float64(j)*1.3)
			if weekend {
				f *= .25
			}
			if i < 3 && j == 2 {
				f = 0
			}
			c := int64(v * f)
			b.Cost[j], b.Tokens[j] = c, c*9
			p.Series[j].Cost += c
			p.Series[j].Tokens += c * 9
			cost += c
			tokens += c * 9
		}
		p.Buckets = append(p.Buckets, b)
	}
	noCache := cost * 9
	p.Totals = proto.StatsTotals{Requests: 24102, Failed: 8, Cost: &cost, NoCacheCost: &noCache, Unpriced: 3_200_000,
		StatsTokenCounts: proto.StatsTokenCounts{CacheRead: tokens * 86 / 100, CacheWrite1h: tokens * 9 / 100, Input: tokens / 100, Output: tokens * 4 / 100}}
	p.Sessions, p.Delegated = 183, 5
	sess := func(id, title, project, by string, c int64, ago time.Duration) SpendSession {
		nc := c * 7
		t := c * 8
		return SpendSession{Key: id, Title: title, Project: project, DelegatedBy: by, First: now.Add(-ago - 90*time.Minute), Last: now.Add(-ago),
			Totals: proto.StatsTotals{Requests: c / 100_000, Cost: &c, NoCacheCost: &nc,
				StatsTokenCounts: proto.StatsTokenCounts{CacheRead: t * 90 / 100, CacheWrite1h: t * 6 / 100, Input: t / 100, Output: t * 3 / 100}}}
	}
	p.Ranking = []SpendSession{
		sess("8f3c2a1b-77d0-4f5e-9a1c-2b6d0e4f9a10", "实现 stats.summary 的会话分组和分页", "phroura", "", 141_250_000, 40*time.Minute),
		sess("01a20817-cf46-7392-824b-e056fe5e6474", "usage-summary", "phroura", "ph-phroura-2", 61_400_000, 3*time.Hour),
		sess("5d1e9b0c-2a44-4c1b-8f0e-6a7d3c2b1e90", "手机端多服务器的设置详情页", "phroura / mobile", "", 48_900_000, 27*time.Hour),
		sess("b7a0c3d2-1e5f-4a9b-8c7d-6e5f4a3b2c1d", "", "", "", 12_300_000, 5*24*time.Hour),
		sess("c9d8e7f6-a5b4-4c3d-9e2f-1a0b9c8d7e6f", "Refactor the tunnel state machine and its tests", "atlas", "", 8_800_000, 6*24*time.Hour),
	}
	p.RankTotal = 183
	p.PartsOf = p.Open
	p.Parts = []SpendSeries{
		{Key: "claude-opus-5-5", Slot: 0, Cost: 118_000_000, Tokens: 900_000_000},
		{Key: "claude-haiku-5-5", Slot: 3, Cost: 15_250_000, Tokens: 120_000_000},
		{Key: "claude-sonnet-5-5", Slot: 1, Cost: 8_000_000, Tokens: 50_000_000},
	}
	return p
}

func spendGroupModel(t testing.TB, l lang, now time.Time) *Model {
	m := settingsGroupModel(t, l, now, setSpend)
	m.SpendPage = spendSample(now)
	return m
}

var spendScreens = []screen{
	{name: "settings-spend", w: 1440, h: 1700,
		model: spendGroupModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsSpend(), tx.SpendRange30(), tx.SpendRequests(), tx.SpendSessions(), tx.SpendChartCost(),
				tx.SpendRanking(), tx.SpendDelegatedTag(), tx.SpendCopyID(), "24,110"}
		}},
	// An agent with no prices, by origin, nothing open.
	{name: "settings-spend-tokens", w: 1440, h: 1300,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := spendGroupModel(t, l, now)
			p := &m.SpendPage
			p.Agent, p.Dim, p.Open = "codex", SpendByOrigin, ""
			p.Totals.Cost, p.Totals.NoCacheCost = nil, nil
			p.Series = []SpendSeries{{Key: proto.StatsOriginDirect, Slot: 0}, {Key: proto.StatsOriginDelegated, Slot: 1}, {Key: proto.StatsOriginSubagent, Slot: 2}, {Key: proto.StatsOriginSide, Slot: 3}}
			for i := range p.Buckets {
				p.Buckets[i].Tokens = p.Buckets[i].Tokens[:4]
				p.Buckets[i].Cost = p.Buckets[i].Cost[:4]
				for j, v := range p.Buckets[i].Tokens {
					p.Series[j].Tokens += v
				}
			}
			for i := range p.Ranking {
				p.Ranking[i].Totals.Cost, p.Ranking[i].Totals.NoCacheCost = nil, nil
			}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SpendChartTokens(), tx.SpendNoPrices(), tx.SpendNoPrice(), tx.SpendOriginDelegated()}
		}},
	// The pointer on a bar: the column lit, its tooltip.
	{name: "settings-spend-hover", w: 1440, h: 1000,
		model: spendGroupModel,
		act: func(tt *ui.Tester) {
			tt.Frame()
			tt.Move(640, 520)
			tt.Frame()
			tt.Move(641, 520)
			tt.Frame()
		},
		want: func(tx locales.Messages) []string { return []string{tx.SpendChartCost()} }},
	// Switched to another harness, its numbers not come yet: skeletons,
	// not the old harness's numbers under the new name.
	{name: "settings-spend-switching", w: 1440, h: 1100,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := spendGroupModel(t, l, now)
			p := &m.SpendPage
			p.Agent, p.Stale, p.ChartStale, p.Busy, p.Open = "codex", true, true, true, ""
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.SpendRanking(), tx.SpendChartCost()} }},
	// Another dimension asked: the chart waits, the rest stays.
	{name: "settings-spend-dim", w: 1440, h: 1100,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := spendGroupModel(t, l, now)
			p := &m.SpendPage
			p.Dim, p.ChartStale, p.Busy, p.Open = SpendByProject, true, true, ""
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.SpendRanking(), "24,110"} }},
	{name: "settings-spend-empty", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := settingsGroupModel(t, l, now, setSpend)
			m.SpendPage = SpendPage{State: SpendEmpty}
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.SpendEmptyTitle(), tx.SpendEmptyAction()} }},
	{name: "settings-spend-loading", w: 1440, h: 1100,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := settingsGroupModel(t, l, now, setSpend)
			m.SpendPage = SpendPage{Busy: true, Agents: []string{"claude", "codex"}, Agent: "claude"}
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.SpendRanking()} }},
}

// TestSpendRankingHeaderSteady checks that the ranking's title line keeps
// its place as a legend item is focused and its chip shows beside it.
func TestSpendRankingHeaderSteady(t *testing.T) {
	tx := locales.In("zh-Hans")
	for _, scale := range []float32{1, 1.25} {
		var m *Model
		tt := uitest.New(t, uitest.Env{Locale: "zh-Hans"}, 1440, 1900, func(c *ui.Context, _ *theme.Tokens) {
			if m == nil {
				m = spendGroupModel(t, "zh-Hans", c.Now())
				m.SpendPage.Focus = "claude-opus-5-5"
			}
			Window(c, m)
		}, uitest.Settings(theme.Settings{Scale: scale}))
		tt.Frame()
		off, ok := tt.Find(tx.SpendRankingByCost())
		m.SpendPage.Focusing = true
		tt.Frame()
		on, _ := tt.Find(tx.SpendRankingByCost())
		if _, chip := tt.Find(tx.SpendFocus("Opus 5.5")); !ok || !chip || off.Y != on.Y {
			t.Errorf("scale %v: the title line moved from %v to %v as the chip showed (chip %v)", scale, off.Y, on.Y, chip)
		}
	}
}

// TestSpendSwitchKeepsLayout checks that skeletons take the numbers'
// place while another harness's come: what is below does not move.
func TestSpendSwitchKeepsLayout(t *testing.T) {
	tx := locales.In("zh-Hans")
	var m *Model
	tt := uitest.New(t, uitest.Env{Locale: "zh-Hans"}, 1440, 1900, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			m = spendGroupModel(t, "zh-Hans", c.Now())
			m.SpendPage.Open = ""
		}
		Window(c, m)
	})
	tt.Frame()
	mix, ok1 := tt.Find(tx.SpendPartRead())
	head, ok2 := tt.Find(tx.SpendRankingByCost())
	m.SpendPage.Agent, m.SpendPage.Stale, m.SpendPage.ChartStale = "codex", true, true
	tt.Frame()
	mix2, _ := tt.Find(tx.SpendPartRead())
	head2, _ := tt.Find(tx.SpendRankingByCost())
	if !ok1 || !ok2 || mix.Y != mix2.Y || head.Y != head2.Y {
		t.Errorf("switching moved the token mix %v → %v and the ranking %v → %v", mix.Y, mix2.Y, head.Y, head2.Y)
	}
	for _, s := range []string{"11.2B", "24,110"} {
		if _, shown := tt.Find(s); shown {
			t.Errorf("the old harness's %s shows while switching", s)
		}
	}
}
