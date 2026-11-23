package view

import (
	"strconv"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// statsTabID is the data tab's ID in the fixtures.
const statsTabID = "d_1"

// statsRand is a small deterministic generator, so that the fixtures' numbers stay
// the same from run to run.
type statsRand uint64

func (r *statsRand) next() float64 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return float64(uint64(*r)>>11) / float64(1<<53)
}

// statsSession is a conversation of Claude Code on claude-opus-5-5 like the
// mockups' (DESIGN §9.11.10): requests every twenty seconds or so for nearly three
// hours, the context growing and compacted four times, a few side requests from
// OTel, and one in flight for three seconds. Costs are at claude-opus-5-5's prices.
func statsSession(now time.Time, n int) StatsData {
	rnd := statsRand(7)
	begun := now.Add(-2*time.Hour - 58*time.Minute)
	price := func(c proto.StatsTokenCounts) (cost, plain int64) {
		cost = c.Input*4 + c.CacheRead*2/10 + c.CacheWrite5m*5 + c.CacheWrite1h*8 + c.Output*20
		plain = (c.Input+c.CacheRead+c.CacheWrite5m+c.CacheWrite1h)*4 + c.Output*20
		return
	}
	at := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
	d := StatsData{got: true, live: true, otel: proto.StatsOTelOn, at: now}
	var tot proto.StatsTotals
	var cost, plain int64
	ctx := int64(42000)
	step := (now.Add(-10 * time.Second).Sub(begun)) / time.Duration(n)
	turn := int64(0)
	texts := []string{"接下来想开始 ADR-0090 的第二阶段", "先把协议写了", "可以", "跑一遍测试，失败的逐条看", "推送然后发开发通道吧"}
	rewrite := false
	for i := 0; i < n; i++ {
		start := begun.Add(time.Duration(i)*step + time.Duration(rnd.next()*float64(step)/3))
		if i == 0 || i == n*3/5 || i == n*4/5 || i == n*9/10 || i == n-8 {
			turn++
			d.turns = append(d.turns, proto.StatsTurn{N: turn, At: at(start.Add(-2 * time.Second)), Text: texts[turn-1]})
		}
		source := "main"
		if i%57 == 13 {
			source = "generate_session_title"
		} else if i%23 == 5 {
			source = "subagent"
		}
		ttft := int64(1900 + rnd.next()*1100)
		if rnd.next() > .96 {
			ttft += int64(rnd.next() * 4000)
		}
		out := int64(150 + rnd.next()*900)
		speed := 100 + rnd.next()*45
		dur := time.Duration(ttft)*time.Millisecond + time.Duration(float64(out)/speed*float64(time.Second))
		ctx += int64(800 + rnd.next()*1400)
		if ctx > 362000 {
			d.compactions = append(d.compactions, proto.StatsCompaction{At: at(start.Add(-time.Second)), Trigger: proto.StatsCompactAuto, Pre: ctx, Post: 36900})
			cc := int64(220000)
			d.requests = append(d.requests, proto.StatsRequest{StatsRequestData: proto.StatsRequestData{
				ID: "req_c" + strconv.Itoa(i), Source: "compact", Model: "claude-opus-5-5",
				Start: at(start.Add(-40 * time.Second)), End: at(start.Add(-2 * time.Second)),
				StatsTokenCounts: proto.StatsTokenCounts{CacheRead: ctx - 3000, Input: 3000, Output: 9000},
			}, From: proto.StatsFromOTel, Turn: turn, Cost: &cc})
			tot.Requests++
			ctx = 36900
			rewrite = true
		}
		c := proto.StatsTokenCounts{Input: 2 + int64(rnd.next()*4), CacheRead: ctx - 2400, CacheWrite1h: 2400, Output: out, Reasoning: out / 3}
		if rewrite && source == "main" {
			c.CacheRead, c.CacheWrite1h, rewrite = 4200, ctx-4200+90000, false
		}
		r := proto.StatsRequest{StatsRequestData: proto.StatsRequestData{
			ID: "req_" + strconv.Itoa(1000+i), Source: source, Model: "claude-opus-5-5", Effort: "xhigh",
			Start: at(start), End: at(start.Add(dur)), TTFT: ttft, TTFTKind: proto.StatsTTFTMeasured, StatsTokenCounts: c,
		}, From: proto.StatsFromBoth, Turn: turn}
		if source == "subagent" {
			r.From = proto.StatsFromRecord
		}
		if source == "generate_session_title" {
			r.From = proto.StatsFromOTel
			r.Model = "claude-haiku-4-5"
			r.StatsTokenCounts = proto.StatsTokenCounts{Input: 900, Output: 12}
			r.End = at(start.Add(time.Duration(ttft)*time.Millisecond + 120*time.Millisecond))
		}
		rc, rp := price(r.StatsTokenCounts)
		r.Cost = &rc
		cost += rc
		plain += rp
		d.requests = append(d.requests, r)
		tot.Requests++
		tot.Input += r.Input
		tot.CacheRead += r.CacheRead
		tot.CacheWrite1h += r.CacheWrite1h
		tot.Output += r.Output
		tot.Reasoning += r.Reasoning
	}
	tot.Cost, tot.NoCacheCost = &cost, &plain
	d.totals = tot
	d.current = &proto.StatsLiveRequest{Start: at(now.Add(-3 * time.Second)), Source: "main", Model: "claude-opus-5-5"}
	f := func(v float64) *float64 { return &v }
	d.prices = map[string]proto.StatsPrice{"claude-opus-5-5": {StatsTokenPrice: proto.StatsTokenPrice{
		Input: f(4), CacheRead: f(.2), CacheWrite5m: f(5), CacheWrite1h: f(8), Output: f(20)},
		Source: "https://platform.claude.com/docs/en/about-claude/pricing", CopiedAt: "2026-11-23"}}
	return d
}

// statsCategories is what Claude's plugin says the context is made of.
func statsCategories() []proto.ContextCategory {
	return []proto.ContextCategory{
		{Name: "System prompt", Tokens: 4200, Kind: proto.ContextCategoryUsed},
		{Name: "System tools", Tokens: 21700, Kind: proto.ContextCategoryUsed},
		{Name: "MCP tools", Tokens: 9800, Kind: proto.ContextCategoryUsed},
		{Name: "Memory files", Tokens: 8600, Kind: proto.ContextCategoryUsed},
		{Name: "Messages", Tokens: 261400, Kind: proto.ContextCategoryUsed},
		{Name: "Free space", Tokens: 694300, Kind: proto.ContextCategoryFree},
	}
}

// withStatsTab adds the shown session's data tab to the right island, chosen.
func withStatsTab(m *Model, d StatsData) *StatsTab {
	s := &StatsTab{Session: m.Shown, Data: d}
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: statsTabID, Kind: TabStats, Stats: s})
	m.Right.Chosen, m.Right.Inbox, m.Panes.RightHidden = len(m.Right.Tabs)-1, false, false
	return s
}

// statsModel is the main window on the Chat of chatAgentsModel, its data tab open
// in the right island on the overview.
func statsModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatAgentsModel(t, l, now)
	p := m.Chats[m.Shown]
	p.Compaction = ChatCompaction{Known: true, Window: 1000000, CompactWindow: 1000000, AutoCompact: true, Threshold: 370000, Categories: statsCategories()}
	p.Context = ChatContext{Used: 305700, UsedKnown: true}
	withStatsTab(m, statsSession(now, 467))
	return m
}

// statsPageModel is statsModel on one of its detail pages.
func statsPageModel(pg statsPage) func(t testing.TB, l lang, now time.Time) *Model {
	return func(t testing.TB, l lang, now time.Time) *Model {
		m := statsModel(t, l, now)
		m.Right.Tabs[m.Right.Chosen].Stats.page = pg
		return m
	}
}

// statsEmptyModel is a new conversation: no message sent yet, the context what
// Claude Code holds before the first.
func statsEmptyModel(t testing.TB, l lang, now time.Time) *Model {
	m := statsModel(t, l, now)
	p := m.Chats[m.Shown]
	cats := statsCategories()[:4]
	cats = append(cats, proto.ContextCategory{Name: "Free space", Tokens: 955700, Kind: proto.ContextCategoryFree})
	p.Compaction.Categories = cats
	p.Context = ChatContext{Used: 44300, UsedKnown: true}
	m.Right.Tabs[m.Right.Chosen].Stats.Data = StatsData{got: true, live: true, otel: proto.StatsOTelOn, at: now}
	return m
}

// statsNearModel is statsModel 19k short of auto-compaction.
func statsNearModel(t testing.TB, l lang, now time.Time) *Model {
	m := statsModel(t, l, now)
	p := m.Chats[m.Shown]
	p.Compaction.Categories[4].Tokens += 45300
	p.Compaction.Categories[5].Tokens -= 45300
	p.Context = ChatContext{Used: 351000, UsedKnown: true}
	return m
}

// statsFailedModel is statsModel whose latest request failed on the rate limit,
// the one before it retried once after an overload, nothing in flight.
func statsFailedModel(t testing.TB, l lang, now time.Time) *Model {
	m := statsModel(t, l, now)
	d := &m.Right.Tabs[m.Right.Chosen].Stats.Data
	at := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
	last := &d.requests[len(d.requests)-1]
	start := statsStart(last)
	last.Attempts = []proto.StatsAttempt{{End: at(start.Add(-3900 * time.Millisecond)), DurationMs: 2800, Status: 529}}
	d.requests = append(d.requests, proto.StatsRequest{StatsRequestData: proto.StatsRequestData{
		ID: "req_failed", Source: "main", Model: "claude-opus-5-5", Effort: "xhigh",
		Start: at(now.Add(-6 * time.Second)), End: at(now.Add(-5 * time.Second)),
	}, From: proto.StatsFromBoth, Turn: d.turns[len(d.turns)-1].N,
		Error: &proto.StatsRequestError{StatsLedgerError: proto.StatsLedgerError{Status: 429, Type: "rate_limit_error"},
			Message: "You've hit your 5-hour limit · resets 10:10pm"}})
	d.totals.Requests++
	d.current = nil
	return m
}

// statsCodexModel is a Codex conversation without OTel, over: its requests from
// the record, unpriced, the time to first token only the first turn's.
func statsCodexModel(t testing.TB, l lang, now time.Time) *Model {
	m := statsModel(t, l, now)
	p := m.Chats[m.Shown]
	p.Agent = proto.AgentCodex
	p.AgentModel = ChatModelState{ID: "gpt-6.2-sol", Effort: "high"}
	p.Compaction = ChatCompaction{}
	p.Context = ChatContext{Used: 145000, UsedKnown: true}
	rnd := statsRand(11)
	at := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
	begun := now.Add(-8*time.Minute - 49*time.Second)
	d := StatsData{got: true, live: true, otel: proto.StatsOTelOff, at: now, window: 828000}
	d.turns = []proto.StatsTurn{{N: 1, At: at(begun), Text: "实现 ADR-0090 第二批的手机端"}}
	ctx := int64(21300)
	var tot proto.StatsTotals
	for i := 0; i < 38; i++ {
		end := begun.Add(time.Duration(i+1) * (8*time.Minute + 30*time.Second) / 38)
		start := end.Add(-time.Duration(9+rnd.next()*6) * time.Second)
		out := int64(90 + rnd.next()*1000)
		r := proto.StatsRequest{StatsRequestData: proto.StatsRequestData{
			ID: "codex_" + strconv.Itoa(i), Source: "main", Model: "gpt-6.2-sol", Effort: "high", Start: at(start), End: at(end),
			StatsTokenCounts: proto.StatsTokenCounts{Input: ctx / 30, CacheRead: ctx - ctx/30, Output: out, Reasoning: out / 2},
		}, From: proto.StatsFromRecord, Turn: 1}
		if i == 0 {
			r.TTFT, r.TTFTKind = 4400, proto.StatsTTFTTurn
		}
		d.requests = append(d.requests, r)
		tot.Requests++
		tot.Input += r.Input
		tot.CacheRead += r.CacheRead
		tot.Output += r.Output
		tot.Reasoning += r.Reasoning
		ctx += int64(2000 + rnd.next()*4500)
	}
	d.totals = tot
	m.Right.Tabs[m.Right.Chosen].Stats.Data = d
	return m
}

// statsAgyModel is an agy conversation: no OTel and no window, its times to the
// second, its model changed once.
func statsAgyModel(t testing.TB, l lang, now time.Time) *Model {
	m := statsModel(t, l, now)
	p := m.Chats[m.Shown]
	p.Agent = proto.AgentAgy
	p.AgentModel = ChatModelState{ID: "gemini-4-carbon", Effort: "high"}
	p.Compaction = ChatCompaction{}
	p.Context = ChatContext{Used: 452000, UsedKnown: true}
	rnd := statsRand(5)
	at := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
	begun := now.Add(-4*time.Hour - 20*time.Minute)
	d := StatsData{got: true, live: true, otel: proto.StatsOTelNone, at: now}
	ctx := int64(30000)
	var tot proto.StatsTotals
	for i := 0; i < 370; i++ {
		end := begun.Add(time.Duration(i+1) * (4*time.Hour + 19*time.Minute) / 370)
		model := "gemini-4-carbon"
		effort := "high"
		if i > 300 && i < 340 {
			model, effort = "gemini-4-hydrogen", "xhigh"
		}
		out := int64(100 + rnd.next()*1500)
		read := ctx * 9 / 10
		if rnd.next() < .05 {
			read = 0
		}
		r := proto.StatsRequest{StatsRequestData: proto.StatsRequestData{
			ID: "agy_" + strconv.Itoa(i), Source: "main", Model: model, Effort: effort, End: at(end),
			StatsTokenCounts: proto.StatsTokenCounts{Input: ctx - read, CacheRead: read, Output: out},
		}, From: proto.StatsFromRecord, Turn: int64(i/40 + 1)}
		d.requests = append(d.requests, r)
		tot.Requests++
		tot.Input += r.Input
		tot.CacheRead += r.CacheRead
		tot.Output += r.Output
		ctx += int64(rnd.next() * 2600)
		if ctx > 516000 {
			ctx = 120000
		}
	}
	d.totals = tot
	m.Right.Tabs[m.Right.Chosen].Stats.Data = d
	return m
}

var statsScreens = []screen{
	// ADR-0101: the overview of a Claude conversation with OTel, a request in flight.
	{name: "main-stats", w: 1440, h: 900, model: statsModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.TabStats(), tx.StatsOTelOn(), tx.StatsTileCost(), tx.StatsContextTitle(), tx.StatsRecentTitle()}
		}},
	// A new conversation, nothing sent yet.
	{name: "main-stats-empty", w: 1440, h: 900, model: statsEmptyModel,
		want: func(tx locales.Messages) []string { return []string{tx.TabStats(), tx.StatsNoRequests()} }},
	// 19k short of auto-compaction.
	{name: "main-stats-near", w: 1440, h: 900, model: statsNearModel,
		want: func(tx locales.Messages) []string { return []string{tx.StatsContextTitle()} }},
	// The latest request failed on the rate limit.
	{name: "main-stats-failed", w: 1440, h: 900, model: statsFailedModel,
		want: func(tx locales.Messages) []string { return []string{tx.StatsFailedRateLimit()} }},
	{name: "main-stats-requests-failed", w: 1440, h: 1300,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := statsFailedModel(t, l, now)
			s := m.Right.Tabs[m.Right.Chosen].Stats
			s.page, s.selected = statsRequestsPage, "req_failed"
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.StatsFailedRateLimit(), tx.StatsNotBilled()} }},
	// Codex without OTel, over.
	{name: "main-stats-codex", w: 1440, h: 900, model: statsCodexModel,
		want: func(tx locales.Messages) []string { return []string{tx.StatsOTelOff()} }},
	// agy: no OTel, no window.
	{name: "main-stats-agy", w: 1440, h: 900, model: statsAgyModel,
		want: func(tx locales.Messages) []string { return []string{tx.TabStats()} }},
	// The time to first token and the speed.
	{name: "main-stats-ttft", w: 1440, h: 1400, model: statsPageModel(statsTTFTPage),
		want: func(tx locales.Messages) []string {
			return []string{tx.StatsPageTTFT(), tx.StatsDistribution(), tx.StatsByContext(), tx.StatsSlowest("5")}
		}},
	{name: "main-stats-speed", w: 1440, h: 1400, model: statsPageModel(statsSpeedPage),
		want: func(tx locales.Messages) []string {
			return []string{tx.StatsPageSpeed(), tx.StatsByOutput(), tx.StatsOutputMix()}
		}},
	// The context: what it is made of, how it grew, the compactions.
	{name: "main-stats-context", w: 1440, h: 1300, model: statsPageModel(statsContextPage),
		want: func(tx locales.Messages) []string {
			return []string{tx.StatsPageContext(), tx.StatsCategory(), tx.StatsTrend(), tx.StatsCompactionLog()}
		}},
	// The requests: the latest two minutes' waterfall, the table, the chosen one.
	{name: "main-stats-requests", w: 1440, h: 1500, model: statsPageModel(statsRequestsPage),
		want: func(tx locales.Messages) []string {
			return []string{tx.StatsPageRequests(), tx.StatsWhenRecent(), tx.StatsColOutput(), tx.StatsInput()}
		}},
	// The bill: the receipt, each request's cost, by message and by source.
	{name: "main-stats-bill", w: 1440, h: 1500, model: statsPageModel(statsBillPage),
		want: func(tx locales.Messages) []string {
			return []string{tx.StatsPageBill(), tx.StatsTokCacheRead(), tx.StatsPerRequestCost(), tx.StatsByMessage(), tx.StatsBySource()}
		}},
}
