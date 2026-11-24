package view

import (
	"testing"

	"phroura/internal/proto"
)

// The bill's rates are what the requests were charged: an ultrafast request's
// tokens cost three times the price's rate (§6.35), its searches do not.
func TestStatsBillRatesFollowSpeed(t *testing.T) {
	price := proto.StatsPrice{StatsTokenPrice: proto.StatsTokenPrice{Input: new(2.0), CacheRead: new(0.1), Output: new(10.0)},
		Ultrafast: new(3.0), WebSearch: new(10.0), Source: "https://example.invalid/pricing", CopiedAt: "2026-11-24"}
	request := func(speed string, cost int64) proto.StatsRequest {
		return proto.StatsRequest{Cost: &cost, StatsRequestData: proto.StatsRequestData{Model: "fixture", Speed: speed, End: "2026-11-24T10:00:00Z",
			StatsTokenCounts: proto.StatsTokenCounts{Input: 1_000_000, CacheRead: 10_000_000, Output: 1_000_000, WebSearch: 2}}}
	}
	for _, tc := range []struct {
		speed            string
		cost             int64
		input, read, out string
	}{
		// Tokens 2 + 1 + 10 dollars, two searches at $10 a thousand.
		{"", 13_020_000, "$2", "$0.10", "$10"},
		{"ultrafast", 39_020_000, "$6", "$0.30", "$30"},
	} {
		d := &StatsData{prices: map[string]proto.StatsPrice{"fixture": price}, requests: []proto.StatsRequest{request(tc.speed, tc.cost)}}
		b := d.bill()
		got := func(p statsBillPart) string {
			if p.rates != 1 {
				return "mixed"
			}
			return statsRateWords(p.rate)
		}
		if got(b.input) != tc.input || got(b.read) != tc.read || got(b.output) != tc.out || b.search.rate != 10 {
			t.Fatalf("%q: rates %s %s %s, search %v", tc.speed, got(b.input), got(b.read), got(b.output), b.search.rate)
		}
		if sum := b.input.cost + b.read.cost + b.output.cost + b.search.cost; sum < float64(tc.cost)-1 || sum > float64(tc.cost)+1 {
			t.Fatalf("%q: parts add up to %v, want %d", tc.speed, sum, tc.cost)
		}
		if b.search.cost < 19_999 || b.search.cost > 20_001 {
			t.Fatalf("%q: searches cost %v", tc.speed, b.search.cost)
		}
	}
	// A speed the price no longer has: the price's own rates still split it.
	if rt := statsRatesOf(price, proto.StatsTokenCounts{}, "flex"); rt.output != 10 {
		t.Fatalf("rates without a multiplier: %+v", rt)
	}
}
