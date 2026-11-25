package proto

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestStatsPriceLookup(t *testing.T) {
	old := statsTestPrice("2026-01-01", 1, 1)
	current := statsTestPrice("2026-11-01", 2, 2)
	exact := statsTestPrice("2026-11-01", 3, 3)
	builtIn := StatsPrices{Models: map[string][]StatsPrice{"model": {current, old}, "model[1m]": {exact}, "second": {old}}}
	if err := builtIn.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		model, end string
		want       float64
	}{
		{"model", "2026-10-31T23:59:59Z", 1},
		{"model", "2026-11-01T00:00:00Z", 2},
		{"model", "2026-11-01T01:00:00+02:00", 1},
		{"model", "2026-10-31T23:00:00-02:00", 2},
		{"model[1m]", "2026-11-03T00:00:00Z", 3},
		{"model[1m]", "2026-10-31T00:00:00Z", 0},
		{"model[500k]", "2026-11-03T00:00:00Z", 2},
		{"model-20261103", "2026-11-03T00:00:00Z", 2},
		{"model-20261103[1m]", "2026-11-03T00:00:00Z", 2},
		{"model[1m]-20261103", "2026-11-03T00:00:00Z", 2},
		{"model-20261103-a", "2026-11-03T00:00:00Z", 0},
		{"model", "2025-12-31T23:59:59Z", 0},
	} {
		got, ok := builtIn.Lookup(tc.model, statsTestTime(t, tc.end))
		if ok != (tc.want != 0) || ok && *got.Input != tc.want {
			t.Errorf("%s at %s: got %+v, found %t, want input rate %v", tc.model, tc.end, got, ok, tc.want)
		}
	}

	custom := statsTestPrice("2026-11-03", 4, 4)
	user := StatsPrices{Models: map[string][]StatsPrice{"model": {custom}, "added": {old}}}
	merged := MergeStatsPrices(builtIn, user)
	if _, ok := merged.Lookup("model", statsTestTime(t, "2026-11-01T00:00:00Z")); ok {
		t.Error("the override inherited a previous built-in segment")
	}
	for model, want := range map[string]float64{"model": 4, "model[1m]": 3, "second": 1, "added": 1} {
		got, ok := merged.Lookup(model, statsTestTime(t, "2026-11-03T00:00:00Z"))
		if !ok || *got.Input != want {
			t.Errorf("wrong price for %s in merged table", model)
		}
	}
	if got, ok := builtIn.Lookup("model", statsTestTime(t, "2026-11-03T00:00:00Z")); !ok || *got.Input != 2 {
		t.Error("merge modified the built-in table")
	}
}

func TestStatsPriceValidation(t *testing.T) {
	valid := statsTestPrice("2026-11-01", 2, 5)
	checkChatVector(t, json.RawMessage(`{"models":{"free":[{"from":"2026-11-01","input":0,"output":0,"cacheRead":0,"fast":0,"ultrafast":0,"webSearch":0,"source":"示例","copiedAt":"2026-11-23"}]}}`), &StatsPrices{})
	for _, tc := range []struct {
		name string
		edit func(*StatsPrice)
	}{
		{"from absent", func(p *StatsPrice) { p.From = "" }},
		{"from format", func(p *StatsPrice) { p.From = "2026-1-02" }},
		{"from day", func(p *StatsPrice) { p.From = "2026-02-29" }},
		{"copiedAt absent", func(p *StatsPrice) { p.CopiedAt = "" }},
		{"copiedAt invalid", func(p *StatsPrice) { p.CopiedAt = "2026-11-01T00:00:00Z" }},
		{"source absent", func(p *StatsPrice) { p.Source = "" }},
		{"source control", func(p *StatsPrice) { p.Source = "source\x00" }},
		{"source UTF-8", func(p *StatsPrice) { p.Source = "\xff" }},
		{"source length", func(p *StatsPrice) { p.Source = strings.Repeat("价", 86) }},
		{"input absent", func(p *StatsPrice) { p.Input = nil }},
		{"output absent", func(p *StatsPrice) { p.Output = nil }},
		{"output large", func(p *StatsPrice) { p.Output = new(float64(MaxStatsUnitPrice + 1)) }},
		{"cache negative", func(p *StatsPrice) { p.CacheRead = new(-1.0) }},
		{"fast nonfinite", func(p *StatsPrice) { p.Fast = new(math.NaN()) }},
		{"ultrafast negative", func(p *StatsPrice) { p.Ultrafast = new(-1.0) }},
		{"ultrafast large", func(p *StatsPrice) { p.Ultrafast = new(float64(MaxStatsUnitPrice + 1)) }},
		{"ultrafast nonfinite", func(p *StatsPrice) { p.Ultrafast = new(math.NaN()) }},
		{"web search nonfinite", func(p *StatsPrice) { p.WebSearch = new(math.Inf(1)) }},
		{"long context threshold", func(p *StatsPrice) { p.LongContext = &StatsLongContextPrice{StatsTokenPrice: valid.StatsTokenPrice} }},
		{"long context rates", func(p *StatsPrice) { p.LongContext = &StatsLongContextPrice{Above: 10} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := valid
			tc.edit(&p)
			rejectStats(t, &p)
		})
	}
	for _, table := range []StatsPrices{
		{},
		{Models: map[string][]StatsPrice{"": {valid}}},
		{Models: map[string][]StatsPrice{"model": {}}},
		{Models: map[string][]StatsPrice{"model": {valid, valid}}},
		{Models: map[string][]StatsPrice{"ok": {valid}, "bad": {{}}}},
	} {
		rejectStats(t, &table)
	}
	for _, raw := range []string{
		"not JSON", "{}", "null", `{"models":null}`, `{"models":{"a":[null]}}`,
		`{"models":{"a":[{"from":"2026-11-01","input":1e400,"output":0,"source":"example","copiedAt":"2026-11-01"}]}}`,
		`{"models":{"a":[{"from":"2026-11-01","input":1,"output":0,"cacheRead":null,"source":"example","copiedAt":"2026-11-01"}]}}`,
		`{"models":{"a":[{"from":"2026-11-01","input":1,"output":0,"ultrafast":null,"source":"example","copiedAt":"2026-11-01"}]}}`,
		`{"models":{"a":[{"from":"2026-11-01","input":1,"output":0,"source":"example","copiedAt":"2026-11-01","longContext":{"above":2.5,"input":1,"output":2}}]}}`,
	} {
		if got, err := ParseStatsPrices([]byte(raw)); err == nil || err.Code != CodeInvalidParams || got.Models != nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := ParseStatsPrices(make([]byte, MaxStatsPricesBytes+1)); err == nil || err.Code != CodeTooLarge {
		t.Fatal("price file size limit was not checked")
	}
	if p, err := ParseStatsPrices([]byte(`{"models":{}}`)); err != nil || p.Models == nil {
		t.Fatalf("empty model map: %v", err)
	}
}

func TestStatsPricingRules(t *testing.T) {
	const day = "2026-11-01"
	r := StatsRequestData{Model: "model", End: day + "T00:00:00Z",
		StatsTokenCounts: StatsTokenCounts{Input: 1, CacheRead: 2, CacheWrite5m: 3, CacheWrite1h: 4, CacheWrite: 5, Output: 6, Reasoning: 4}}
	for _, tc := range []struct {
		name string
		edit func(*StatsPrice, *StatsRequestData)
		cost int64
		none int64
	}{
		{"all omitted", func(*StatsPrice, *StatsRequestData) {}, 48, 48},
		{"five minute fallback", func(p *StatsPrice, _ *StatsRequestData) { p.CacheWrite5m = new(5.0) }, 84, 48},
		{"generic before five minute", func(p *StatsPrice, _ *StatsRequestData) {
			p.CacheWrite5m, p.CacheWrite = new(5.0), new(7.0)
		}, 102, 48},
		{"generic used for five minute", func(p *StatsPrice, _ *StatsRequestData) { p.CacheWrite = new(7.0) }, 108, 48},
		{"explicit zero", func(p *StatsPrice, _ *StatsRequestData) {
			p.CacheRead, p.CacheWrite5m, p.CacheWrite1h, p.CacheWrite = new(0.0), new(5.0), new(0.0), new(7.0)
		}, 70, 48},
		{"strictly above threshold", func(p *StatsPrice, _ *StatsRequestData) {
			p.LongContext = &StatsLongContextPrice{Above: 15, StatsTokenPrice: StatsTokenPrice{Input: new(4.0), Output: new(5.0)}}
		}, 48, 48},
		{"long group fallback, ultrafast and search", func(p *StatsPrice, r *StatsRequestData) {
			p.CacheWrite, p.CacheWrite1h = new(200.0), new(100.0)
			p.LongContext = &StatsLongContextPrice{Above: 14, StatsTokenPrice: StatsTokenPrice{Input: new(4.0), CacheRead: new(1.0), CacheWrite5m: new(6.0), Output: new(5.0)}}
			p.Fast, p.Ultrafast, p.WebSearch = new(2.0), new(6.0), new(0.01)
			r.Speed, r.WebSearch = "ultrafast", 3
		}, 678, 570},
		{"standard speed", func(p *StatsPrice, r *StatsRequestData) {
			p.Fast, p.Ultrafast, p.WebSearch = new(2.0), new(6.0), new(0.01)
			r.Speed, r.WebSearch = "standard", 3
		}, 78, 78},
		{"fast zero", func(p *StatsPrice, r *StatsRequestData) { p.Fast, r.Speed = new(0.0), "fast" }, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := r
			price := statsTestPrice(day, 2, 3)
			tc.edit(&price, &request)
			table := StatsPrices{Models: map[string][]StatsPrice{"model": {price}}}
			if got := checkStatsCost(t, table, request, false, &tc.cost, &tc.none); got.Unpriced != 0 {
				t.Errorf("priced request had %d unpriced tokens", got.Unpriced)
			}
		})
	}
	p := StatsPrices{Models: map[string][]StatsPrice{"model": {statsTestPrice(day, 2, 3)}}}
	if got := checkStatsCost(t, p, r, true, nil, nil); got.Unpriced != 0 {
		t.Error("failed request contributed unpriced tokens")
	}
	if got := checkStatsCost(t, StatsPrices{}, r, false, nil, nil); got.Unpriced != 21 {
		t.Errorf("unpriced = %d, want 21", got.Unpriced)
	}
	prices := statsTestPrice(day, 2, 3)
	prices.WebSearch = new(0.01)
	p = StatsPrices{Models: map[string][]StatsPrice{"model": {prices}}}
	for _, speed := range []string{"fast", "ultrafast", "flex", "future_tier"} {
		t.Run("unpriced "+speed, func(t *testing.T) {
			request := r
			request.Speed, request.WebSearch = speed, 3
			if got := checkStatsCost(t, p, request, false, nil, nil); got.Unpriced != 21 {
				t.Errorf("unpriced = %d, want 21", got.Unpriced)
			}
		})
	}
	max := statsTestPrice(day, MaxStatsUnitPrice, MaxStatsUnitPrice)
	max.Fast = new(float64(MaxStatsUnitPrice))
	r.Speed, r.WebSearch = "fast", 0
	r.StatsTokenCounts = StatsTokenCounts{Input: MaxStatsTokens}
	table := StatsPrices{Models: map[string][]StatsPrice{"model": {max}}}
	if _, err := table.Cost(r, false); err == nil || err.Code != CodeTooLarge {
		t.Fatal("cost outside int64 was not reported")
	}
	if _, err := table.Pricer().Cost(r, false); err == nil || err.Code != CodeTooLarge {
		t.Fatal("prepared pricer failed to report cost outside int64")
	}
	r.Speed = ""
	checkStatsCost(t, table, r, false, new(int64(10_000_000_000_000_000)), new(int64(10_000_000_000_000_000)))
}

func TestStatsPricerPreciseDecimalFallback(t *testing.T) {
	const day = "2026-11-01"
	table := StatsPrices{Models: map[string][]StatsPrice{"model": {statsTestPrice(day, 0.0005, 0)}}}
	r := StatsRequestData{Model: "model", End: day + "T00:00:00Z", StatsTokenCounts: StatsTokenCounts{Input: 999}}
	checkStatsCost(t, table, r, false, new(int64(0)), new(int64(0)))
	r.Input++
	checkStatsCost(t, table, r, false, new(int64(1)), new(int64(1)))
}

func TestStatsSpeedMultiplier(t *testing.T) {
	p := statsTestPrice("2026-11-01", 2, 3)
	p.Fast, p.Ultrafast = new(2.0), new(3.0)
	for speed, want := range map[string]float64{"": 1, "standard": 1, "fast": 2, "ultrafast": 3} {
		if got, ok := p.SpeedMultiplier(speed); !ok || got != want {
			t.Errorf("%q: %v, %v; want %v", speed, got, ok, want)
		}
	}
	p.Ultrafast = nil
	for _, speed := range []string{"ultrafast", "flex", "normal"} {
		if _, ok := p.SpeedMultiplier(speed); ok {
			t.Errorf("%q has a multiplier", speed)
		}
	}
}

func TestStatsPricingIterations(t *testing.T) {
	const day = "2026-11-01"
	main := statsTestPrice(day, 100, 100)
	main.WebSearch = new(0.001)
	small := statsTestPrice(day, 0.15, 0)
	large := statsTestPrice(day, 0.05, 0)
	small.Fast, large.Fast = new(2.0), new(2.0)
	small.Ultrafast = new(6.0)
	large.LongContext = &StatsLongContextPrice{Above: 1, StatsTokenPrice: StatsTokenPrice{Input: new(0.1), Output: new(0.0)}}
	p := StatsPrices{Models: map[string][]StatsPrice{"main": {main}, "small": {small}, "large": {large}}}
	r := StatsRequestData{Model: "main", End: day + "T00:00:00Z", StatsTokenCounts: StatsTokenCounts{Input: 3, CacheRead: 1},
		Iterations: []StatsIteration{{Model: "small", Input: 2}, {Model: "large", Input: 1, CacheRead: 1}}}
	// The two unrounded iteration prices are 0.30 and 0.20 microdollars.
	checkStatsCost(t, p, r, false, new(int64(1)), new(int64(1)))
	r.WebSearch = 1
	checkStatsCost(t, p, r, false, new(int64(2)), new(int64(2)))
	// fast doubles the iterations (0.60 + 0.40) but not the search fee.
	r.Speed = "fast"
	checkStatsCost(t, p, r, false, new(int64(2)), new(int64(2)))
	r.Speed = "ultrafast"
	if got := checkStatsCost(t, p, r, false, nil, nil); got.Unpriced != 4 {
		t.Errorf("unpriced with one iteration missing a multiplier = %d, want 4", got.Unpriced)
	}
	p.Models["large"][0].Ultrafast = new(3.0)
	// Each iteration uses its own multiplier (1.80 + 0.60), then add 1 for search.
	checkStatsCost(t, p, r, false, new(int64(3)), new(int64(3)))
	r.Speed = "flex"
	if got := checkStatsCost(t, p, r, false, nil, nil); got.Unpriced != 4 {
		t.Errorf("unpriced with flex iterations = %d, want 4", got.Unpriced)
	}
	r.Speed = "fast"
	r.Model = "absent"
	if got := checkStatsCost(t, p, r, false, nil, nil); got.Unpriced != 4 {
		t.Errorf("unpriced with an unknown search model = %d, want 4", got.Unpriced)
	}
	r.WebSearch = 0
	checkStatsCost(t, p, r, false, new(int64(1)), new(int64(1)))
	r.Iterations[1].Model = "absent"
	if got := checkStatsCost(t, p, r, false, nil, nil); got.Unpriced != 4 {
		t.Errorf("unpriced with an unknown iteration model = %d, want 4", got.Unpriced)
	}
}
