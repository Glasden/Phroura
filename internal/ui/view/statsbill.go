package view

import (
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

// The bill's arithmetic (DESIGN §9.11.10 账单明细): the requests' costs split by the
// kind of token, the per-request series, the turns and the sources. A request's
// cost comes from the server; the terminal only splits it, in proportion to what
// each kind of token would cost at the request's rates, so that the parts add up
// to what the server said.

// statsBillPart is one kind of token on the bill: how many, what they cost, and
// their rate in dollars a million when every request had the same one.
type statsBillPart struct {
	tokens int64
	cost   float64 // micro-dollars
	rate   float64
	rates  int // how many different rates were seen: 1 shows the rate
}

func (b *statsBillPart) add(tokens int64, cost, rate float64) {
	if tokens == 0 {
		return
	}
	b.tokens += tokens
	b.cost += cost
	if b.rates == 0 || b.rates == 1 && b.rate != rate {
		b.rates++
		b.rate = rate
	}
}

// statsBill is the bill: the four kinds of token and searches, how the cache
// writes split by lifetime, and the reasoning within the output.
type statsBill struct {
	read, write, input, output, search statsBillPart
	write5m, write1h, reasoning        int64
}

// statsRates are the rates of a price for the counts at hand: its long-context
// rates past their threshold, each falling back as the server's do, times the
// speed's multiplier (§6.35).
type statsRates struct{ input, read, write5m, write1h, write, output float64 }

func statsRatesOf(p proto.StatsPrice, n proto.StatsTokenCounts, speed string) statsRates {
	tp := p.StatsTokenPrice
	if p.LongContext != nil && statsInput(n) > p.LongContext.Above {
		tp = p.LongContext.StatsTokenPrice
	}
	// A priced request's speed has a multiplier. Without one (the price changed
	// since) the rates stay the price's, which still split the cost. Rounded so
	// that 0.1 × 3 writes as $0.30.
	multiplier, ok := p.SpeedMultiplier(speed)
	if !ok {
		multiplier = 1
	}
	first := func(ps ...*float64) float64 {
		for _, v := range ps {
			if v != nil {
				return math.Round(*v*multiplier*1e9) / 1e9
			}
		}
		return 0
	}
	return statsRates{
		input:   first(tp.Input),
		read:    first(tp.CacheRead, tp.Input),
		write5m: first(tp.CacheWrite5m, tp.CacheWrite, tp.Input),
		write1h: first(tp.CacheWrite1h, tp.CacheWrite, tp.CacheWrite5m, tp.Input),
		write:   first(tp.CacheWrite, tp.CacheWrite5m, tp.Input),
		output:  first(tp.Output),
	}
}

// bill splits the priced requests' costs.
func (d *StatsData) bill() statsBill {
	var b statsBill
	for i := range d.requests {
		d.billAdd(&b, &d.requests[i])
	}
	return b
}

// billAdd adds request r to the bill, when it was priced.
func (d *StatsData) billAdd(b *statsBill, r *proto.StatsRequest) {
	{
		if r.Error != nil || r.Cost == nil {
			return
		}
		type part struct {
			to     *statsBillPart
			tokens int64
			rate   float64
		}
		var parts []part
		addCounts := func(model string, n proto.StatsTokenCounts) {
			rt := statsRatesOf(d.prices[model], n, r.Speed)
			parts = append(parts,
				part{&b.read, n.CacheRead, rt.read},
				part{&b.write, n.CacheWrite5m, rt.write5m},
				part{&b.write, n.CacheWrite1h, rt.write1h},
				part{&b.write, n.CacheWrite, rt.write},
				part{&b.input, n.Input, rt.input},
				part{&b.output, n.Output, rt.output})
		}
		if len(r.Iterations) == 0 {
			addCounts(r.Model, r.StatsTokenCounts)
		}
		for _, it := range r.Iterations {
			addCounts(it.Model, proto.StatsTokenCounts{Input: it.Input, CacheRead: it.CacheRead,
				CacheWrite5m: it.CacheWrite5m, CacheWrite1h: it.CacheWrite1h, Output: it.Output})
		}
		if r.WebSearch > 0 {
			rate := 0.0
			if p := d.prices[r.Model].WebSearch; p != nil {
				rate = *p
			}
			// Searches are priced a thousand; as tokens a million, they weigh
			// a thousand times as much each.
			parts = append(parts, part{&b.search, r.WebSearch, rate * 1000})
		}
		var weight float64
		for _, pt := range parts {
			weight += float64(pt.tokens) * pt.rate
		}
		for _, pt := range parts {
			share := 0.0
			if weight > 0 {
				share = float64(*r.Cost) * float64(pt.tokens) * pt.rate / weight
			}
			rate := pt.rate
			if pt.to == &b.search {
				rate /= 1000
			}
			pt.to.add(pt.tokens, share, rate)
		}
		b.write5m += r.CacheWrite5m
		b.write1h += r.CacheWrite1h
		b.reasoning += r.Reasoning
		for _, it := range r.Iterations {
			b.write5m += it.CacheWrite5m
			b.write1h += it.CacheWrite1h
		}
	}
}

// statsRateWords writes a rate in dollars: whole when it is, else with at least
// two decimals ("$8", "$0.20", "$0.075").
func statsRateWords(rate float64) string {
	if rate == math.Trunc(rate) {
		return "$" + strconv.FormatFloat(rate, 'f', 0, 64)
	}
	s := strconv.FormatFloat(rate, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i-1 < 2 {
		s += "0"
	}
	return "$" + s
}

// statsCostFine writes micro-dollars to the tenth of a cent under ten cents, for
// sentences where cents matter: "$0.061".
func statsCostFine(locale string, micro int64) string {
	if micro > 0 && micro < 100_000 {
		if micro < 500 {
			return "<$0.001"
		}
		return "$" + strconv.FormatFloat(float64(micro)/1e6, 'f', 3, 64)
	}
	return statsCost(locale, micro)
}

// statsPriceSource is where the prices of the latest priced request were copied
// from, a host, and when: "" when unknown.
func (d *StatsData) statsPriceSource() (host, copied string) {
	for i := len(d.requests) - 1; i >= 0; i-- {
		r := &d.requests[i]
		if r.Cost == nil {
			continue
		}
		p, ok := d.prices[r.Model]
		if !ok {
			continue
		}
		if u, err := url.Parse(p.Source); err == nil && u.Host != "" {
			host = u.Host
		}
		return host, p.CopiedAt
	}
	return "", ""
}

// statsCostPoint is a priced request on the per-request chart.
type statsCostPoint struct {
	at      time.Time
	cost    int64
	request *proto.StatsRequest
}

// costPoints are the priced requests, by when they ended.
func (d *StatsData) costPoints() []statsCostPoint {
	var out []statsCostPoint
	for i := range d.requests {
		r := &d.requests[i]
		if r.Cost == nil || r.Error != nil {
			continue
		}
		if at := statsTime(r.End); !at.IsZero() {
			out = append(out, statsCostPoint{at, *r.Cost, r})
		}
	}
	return out
}

// afterCompaction says that request r is the first main request after one of the
// compactions: it writes the context back to the cache.
func (d *StatsData) afterCompaction(r *proto.StatsRequest) bool {
	end := statsTime(r.End)
	for _, cp := range d.compactions {
		at := statsTime(cp.At)
		if at.IsZero() || !end.After(at) {
			continue
		}
		for i := range d.requests {
			q := &d.requests[i]
			if q.Source != "main" || q.Error != nil || !statsTime(q.End).After(at) {
				continue
			}
			if q == r {
				return true
			}
			break
		}
	}
	return false
}

// cacheReadNow is what reading the cache costs a request now: the last main
// request's cache reads at its rate, in micro-dollars, and how big its context was.
func (d *StatsData) cacheReadNow() (cost int64, context int64, ok bool) {
	for i := len(d.requests) - 1; i >= 0; i-- {
		r := &d.requests[i]
		if r.Source != "main" || r.Error != nil || r.Cost == nil {
			continue
		}
		p, found := d.prices[r.Model]
		if !found {
			return 0, 0, false
		}
		rt := statsRatesOf(p, r.StatsTokenCounts, r.Speed)
		return int64(math.Round(float64(r.CacheRead) * rt.read)), statsInput(r.StatsTokenCounts), true
	}
	return 0, 0, false
}

// rewriteAfterCompaction is what the first main request after the latest
// compaction wrote to the cache, and what it cost.
func (d *StatsData) rewriteAfterCompaction() (tokens, cost int64, ok bool) {
	if len(d.compactions) == 0 {
		return 0, 0, false
	}
	at := statsTime(d.compactions[len(d.compactions)-1].At)
	for i := range d.requests {
		r := &d.requests[i]
		if r.Source != "main" || r.Error != nil || r.Cost == nil || !statsTime(r.End).After(at) {
			continue
		}
		return statsCacheWrite(r.StatsTokenCounts), *r.Cost, true
	}
	return 0, 0, false
}

// statsTurnGroup is what one of the user's messages set off: its requests, their
// cost, how long they took, and the compactions among them.
type statsTurnGroup struct {
	turn        proto.StatsTurn
	requests    int
	cost        int64
	priced      bool
	took        time.Duration
	compactions int
	live        bool
}

// turnGroups are the user's messages, the latest first.
func (d *StatsData) turnGroups() []statsTurnGroup {
	byN := map[int64]*statsTurnGroup{}
	out := make([]statsTurnGroup, len(d.turns))
	for i, tn := range d.turns {
		out[len(d.turns)-1-i] = statsTurnGroup{turn: tn}
	}
	for i := range out {
		byN[out[i].turn.N] = &out[i]
	}
	type span struct{ first, last time.Time }
	spans := map[int64]*span{}
	for i := range d.requests {
		r := &d.requests[i]
		g := byN[r.Turn]
		if g == nil {
			continue
		}
		g.requests++
		if r.Cost != nil {
			g.cost += *r.Cost
			g.priced = true
		}
		sp := spans[r.Turn]
		if sp == nil {
			sp = &span{first: statsTime(g.turn.At)}
			spans[r.Turn] = sp
		}
		if end := statsTime(r.End); end.After(sp.last) {
			sp.last = end
		}
	}
	for n, sp := range spans {
		if !sp.first.IsZero() && sp.last.After(sp.first) {
			byN[n].took = sp.last.Sub(sp.first)
		}
	}
	for i := range out {
		from := statsTime(out[i].turn.At)
		var to time.Time
		if i > 0 {
			to = statsTime(out[i-1].turn.At)
		}
		for _, cp := range d.compactions {
			at := statsTime(cp.At)
			if at.After(from) && (to.IsZero() || at.Before(to)) {
				out[i].compactions++
			}
		}
	}
	if len(out) > 0 && d.current != nil && d.live {
		out[0].live = true
	}
	return out
}

// statsSourceGroup is the requests of one source: how many, their cost, their
// model when all had the same, and whether only OTel told of them.
type statsSourceGroup struct {
	source   string
	requests int
	cost     int64
	priced   bool
	model    string
	otelOnly bool
}

// sourceGroups are the requests by source: the main thread first, then subagents,
// then side requests by cost.
func (d *StatsData) sourceGroups() []statsSourceGroup {
	var out []statsSourceGroup
	index := map[string]int{}
	for i := range d.requests {
		r := &d.requests[i]
		src := r.Source
		if src == "" {
			src = "main"
		}
		j, ok := index[src]
		if !ok {
			j = len(out)
			index[src] = j
			out = append(out, statsSourceGroup{source: src, model: r.Model, otelOnly: true})
		}
		g := &out[j]
		g.requests++
		if r.Cost != nil {
			g.cost += *r.Cost
			g.priced = true
		}
		if g.model != r.Model {
			g.model = ""
		}
		if r.From != proto.StatsFromOTel {
			g.otelOnly = false
		}
	}
	rank := func(g statsSourceGroup) int {
		switch g.source {
		case "main":
			return 0
		case "subagent":
			return 1
		}
		return 2
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			a, b := out[j-1], out[j]
			if rank(a) < rank(b) || rank(a) == rank(b) && a.cost >= b.cost {
				break
			}
			out[j-1], out[j] = b, a
		}
	}
	return out
}
