package view

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// What the data tab works out of its snapshot (ADR-0101, DESIGN §9.11.10), apart
// from drawing it. All of it reads the snapshot as it is; nothing here changes it.

// statsTime is a time of the snapshot, zero when it does not parse.
func statsTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// statsStart is when request r was sent: its start, or its end less its duration
// (Codex's OTel rows), zero when neither is known (agy).
func statsStart(r *proto.StatsRequest) time.Time {
	if r.Start != "" {
		return statsTime(r.Start)
	}
	if r.DurationMs > 0 {
		return statsTime(r.End).Add(-time.Duration(r.DurationMs) * time.Millisecond)
	}
	return time.Time{}
}

// statsDuration is how long request r took, 0 when that is not known.
func statsDuration(r *proto.StatsRequest) time.Duration {
	if r.DurationMs > 0 {
		return time.Duration(r.DurationMs) * time.Millisecond
	}
	start := statsStart(r)
	if start.IsZero() {
		return 0
	}
	return max(statsTime(r.End).Sub(start), 0)
}

// statsTTFT is request r's time to first token, 0 when not known. A whole turn's
// (Codex without OTel, ttftKind turn) is not one request's and does not count.
func statsTTFT(r *proto.StatsRequest) time.Duration {
	if r.Error != nil || r.TTFT <= 0 || r.TTFTKind == proto.StatsTTFTTurn {
		return 0
	}
	return time.Duration(r.TTFT) * time.Millisecond
}

// statsSpeed is how fast request r wrote its output, in tokens a second: its
// output over the time from its first token to its end (DESIGN §9.11.10). A
// request with no time to first token has no speed.
func statsSpeed(r *proto.StatsRequest) (float64, bool) {
	ttft, d := statsTTFT(r), statsDuration(r)
	if ttft <= 0 || r.Output <= 0 || d <= ttft {
		return 0, false
	}
	return float64(r.Output) / (d - ttft).Seconds(), true
}

// statsInput is all the input of counts: uncached, read from the cache and
// written to it.
func statsInput(n proto.StatsTokenCounts) int64 {
	return n.Input + n.CacheRead + n.CacheWrite5m + n.CacheWrite1h + n.CacheWrite
}

// statsCacheWrite is all that counts wrote to the cache.
func statsCacheWrite(n proto.StatsTokenCounts) int64 {
	return n.CacheWrite5m + n.CacheWrite1h + n.CacheWrite
}

// statsDist is the spread of some values: how many, and their quantiles.
type statsDist struct {
	n                     int
	median, p10, p90, p99 float64
	sum                   float64
	sorted                []float64
}

func statsDistOf(vals []float64) statsDist {
	d := statsDist{n: len(vals)}
	if d.n == 0 {
		return d
	}
	d.sorted = slices.Clone(vals)
	slices.Sort(d.sorted)
	for _, v := range d.sorted {
		d.sum += v
	}
	d.median, d.p10, d.p90, d.p99 = d.q(.5), d.q(.1), d.q(.9), d.q(.99)
	return d
}

// q is the quantile f of the values, interpolated between the two nearest.
func (d statsDist) q(f float64) float64 {
	if d.n == 0 {
		return 0
	}
	x := f * float64(d.n-1)
	i := int(math.Floor(x))
	if i+1 >= d.n {
		return d.sorted[d.n-1]
	}
	return d.sorted[i] + (d.sorted[i+1]-d.sorted[i])*(x-float64(i))
}

// ttfts is the spread of the requests' times to first token, in milliseconds, and
// how many of them were worked out from the record rather than measured.
func (d *StatsData) ttfts() (statsDist, int) {
	var vals []float64
	derived := 0
	for i := range d.requests {
		r := &d.requests[i]
		if v := statsTTFT(r); v > 0 {
			vals = append(vals, float64(v.Milliseconds()))
			if r.TTFTKind == proto.StatsTTFTDerived {
				derived++
			}
		}
	}
	return statsDistOf(vals), derived
}

// speeds is the spread of the requests' speeds, in tokens a second.
func (d *StatsData) speeds() statsDist {
	var vals []float64
	for i := range d.requests {
		if v, ok := statsSpeed(&d.requests[i]); ok {
			vals = append(vals, v)
		}
	}
	return statsDistOf(vals)
}

// begun is when the conversation began, as far as the snapshot knows: its first
// message or its first request. Zero for none.
func (d *StatsData) begun() time.Time {
	var first time.Time
	take := func(t time.Time) {
		if !t.IsZero() && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	if len(d.turns) > 0 {
		take(statsTime(d.turns[0].At))
	}
	if len(d.requests) > 0 {
		r := &d.requests[0]
		take(statsStart(r))
		take(statsTime(r.End))
	}
	if d.current != nil {
		take(statsTime(d.current.Start))
	}
	return first
}

// lasted is how long the conversation has gone on: to now while a request is in
// flight and a subscription stands behind the snapshot, else to its last request
// or message.
func (d *StatsData) lasted(now time.Time) time.Duration {
	begun := d.begun()
	if begun.IsZero() {
		return 0
	}
	last := begun
	if n := len(d.requests); n > 0 {
		last = statsTime(d.requests[n-1].End)
	}
	if n := len(d.turns); n > 0 {
		if t := statsTime(d.turns[n-1].At); t.After(last) {
			last = t
		}
	}
	if d.current != nil && d.live {
		last = now
	}
	return max(last.Sub(begun), 0)
}

// model is the model and effort the conversation uses now: its last main request's,
// else its last request's, else the one in flight.
func (d *StatsData) model() (model, effort string) {
	for i := len(d.requests) - 1; i >= 0; i-- {
		if r := &d.requests[i]; r.Source == "main" && r.Model != "" {
			return r.Model, r.Effort
		}
	}
	if n := len(d.requests); n > 0 {
		return d.requests[n-1].Model, d.requests[n-1].Effort
	}
	if d.current != nil {
		return d.current.Model, ""
	}
	return "", ""
}

// unpricedModel is the model of the last request that has no price, "" for none.
func (d *StatsData) unpricedModel() string {
	for i := len(d.requests) - 1; i >= 0; i-- {
		if r := &d.requests[i]; r.Error == nil && r.Cost == nil && r.Model != "" {
			return r.Model
		}
	}
	return ""
}

// statsSplit is how the main thread's time went: waiting for the first token and
// generating, and the rest, the tools and the user's. known says that some
// request told its time to first token; without, wait is 0 and gen is all the
// model's time.
type statsSplit struct {
	wall, wait, gen, other time.Duration
	known                  bool
}

func (d *StatsData) split(now time.Time) statsSplit {
	s := statsSplit{wall: d.lasted(now)}
	for i := range d.requests {
		r := &d.requests[i]
		if r.Source != "main" || r.Error != nil {
			continue
		}
		dur := statsDuration(r)
		if ttft := statsTTFT(r); ttft > 0 && ttft <= dur {
			s.wait += ttft
			s.gen += dur - ttft
			s.known = true
			continue
		}
		s.gen += dur
	}
	if !s.known {
		s.gen += s.wait
		s.wait = 0
	}
	s.other = max(s.wall-s.wait-s.gen, 0)
	return s
}

// recent are the last n requests, the latest first.
func (d *StatsData) recent(n int) []*proto.StatsRequest {
	var out []*proto.StatsRequest
	for i := len(d.requests) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, &d.requests[i])
	}
	return out
}

// requestCount is how many requests the conversation made, the failed ones too.
func (d *StatsData) requestCount() int64 {
	return d.totals.Requests + d.totals.Failed
}

// statsTokens writes a count of tokens short, in k and M whatever the language
// (DESIGN §9.11.10): 582, 4.2k, 306k, 1.69M, 11M.
func statsTokens(n int64) string {
	trim := func(s string) string {
		if strings.Contains(s, ".") {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
		return s
	}
	v := float64(n)
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case v < 100_000:
		return trim(strconv.FormatFloat(v/1000, 'f', 1, 64)) + "k"
	case v < 999_500:
		return strconv.FormatFloat(math.Round(v/1000), 'f', 0, 64) + "k"
	case v < 9_995_000:
		return trim(strconv.FormatFloat(v/1e6, 'f', 2, 64)) + "M"
	case v < 99_950_000:
		return trim(strconv.FormatFloat(v/1e6, 'f', 1, 64)) + "M"
	}
	return strconv.FormatFloat(math.Round(v/1e6), 'f', 0, 64) + "M"
}

// statsCost writes micro-dollars as dollars with two decimals, "<$0.01" under a
// cent but not nothing.
func statsCost(locale string, micro int64) string {
	if micro > 0 && micro < 5_000 {
		return "<$0.01"
	}
	return "$" + i18n.FormatNumber(locale, float64(micro)/1e6, i18n.NumberOptions{MinFractionDigits: 2, MaxFractionDigits: 2})
}

// statsSeconds writes milliseconds as seconds with one decimal: "2.4 s".
func statsSeconds(locale string, ms float64) string {
	return i18n.FormatNumber(locale, ms/1000, i18n.NumberOptions{MinFractionDigits: 1, MaxFractionDigits: 1}) + " s"
}

// statsRate writes a speed, whole tokens a second.
func statsRate(locale string, v float64) string {
	return i18n.FormatNumber(locale, math.Round(v), i18n.NumberOptions{Integer: true})
}

// statsPercent writes a fraction as a percentage with one decimal, two under 1%.
func statsPercent(locale string, f float64) string {
	digits := 1
	if f > 0 && f < .01 {
		digits = 2
	}
	return i18n.FormatNumber(locale, f, i18n.NumberOptions{Percent: true, MinFractionDigits: digits, MaxFractionDigits: digits})
}

// statsClock writes a time of day to the second, in this machine's zone.
func statsClock(locale string, t time.Time) string {
	return i18n.FormatDate(locale, t.Local(), i18n.DateOptions{Skeleton: "Hms"})
}

// statsSpan writes a long while: hours and minutes, minutes, or seconds.
func statsSpan(tx locales.Messages, d time.Duration) string {
	switch m := int(d / time.Minute); {
	case m >= 60:
		return tx.StatsSpanHoursMinutes(m/60, m%60)
	case m >= 1:
		return tx.StatsSpanMinutes(m)
	}
	return tx.StatsSpanSeconds(int(d / time.Second))
}

// statsSourceName is what a request's source is called: the main thread, a
// subagent, or a side request by its kind, as the record or OTel named it.
func statsSourceName(tx locales.Messages, source string) string {
	switch source {
	case "main", "":
		return tx.StatsSourceMain()
	case "subagent":
		return tx.StatsSourceSubagent()
	case "compact":
		return tx.StatsSourceCompact()
	case "generate_session_title":
		return tx.StatsSourceTitle()
	case "extract_memories":
		return tx.StatsSourceMemories()
	case "prompt_suggestion":
		return tx.StatsSourceSuggestion()
	case "away_summary":
		return tx.StatsSourceAway()
	case "web_fetch_apply":
		return tx.StatsSourceWebFetch()
	}
	return source
}

// modelChanges is how many times the main thread's model changed.
func (d *StatsData) modelChanges() int {
	n, last := 0, ""
	for i := range d.requests {
		r := &d.requests[i]
		if r.Source != "main" && r.Source != "" || r.Model == "" {
			continue
		}
		if last != "" && r.Model != last {
			n++
		}
		last = r.Model
	}
	return n
}

// turnTTFTs are the times to first token of whole turns (Codex without OTel), which
// are no one request's.
func (d *StatsData) turnTTFTs() statsDist {
	var vals []float64
	for i := range d.requests {
		r := &d.requests[i]
		if r.TTFTKind == proto.StatsTTFTTurn && r.TTFT > 0 && r.Error == nil {
			vals = append(vals, float64(r.TTFT))
		}
	}
	return statsDistOf(vals)
}
