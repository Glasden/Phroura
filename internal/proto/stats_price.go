package proto

import (
	"encoding/json"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"
)

const (
	MaxStatsUnitPrice        = 10000
	MaxStatsPriceSourceBytes = 256
)

// StatsPrices is the content of prices.json (§6.35).
type StatsPrices struct {
	Models map[string][]StatsPrice `json:"models"`
}

// StatsPrice is a model's price segment. Events use the same details without
// From. Prices are in USD per million tokens. Fast and Ultrafast are
// multipliers, and WebSearch is in USD per thousand searches.
type StatsPrice struct {
	From string `json:"from,omitempty"`
	StatsTokenPrice
	Fast        *float64               `json:"fast,omitempty"`
	Ultrafast   *float64               `json:"ultrafast,omitempty"`
	WebSearch   *float64               `json:"webSearch,omitempty"`
	LongContext *StatsLongContextPrice `json:"longContext,omitempty"`
	Source      string                 `json:"source"`
	CopiedAt    string                 `json:"copiedAt"`
}

type StatsTokenPrice struct {
	Input        *float64 `json:"input,omitempty"`
	CacheRead    *float64 `json:"cacheRead,omitempty"`
	CacheWrite5m *float64 `json:"cacheWrite5m,omitempty"`
	CacheWrite1h *float64 `json:"cacheWrite1h,omitempty"`
	CacheWrite   *float64 `json:"cacheWrite,omitempty"`
	Output       *float64 `json:"output,omitempty"`
}

type StatsLongContextPrice struct {
	Above int64 `json:"above"`
	StatsTokenPrice
}

var statsTokenPriceFields = []string{"input", "cacheRead", "cacheWrite5m", "cacheWrite1h", "cacheWrite", "output"}

func (p *StatsPrice) UnmarshalJSON(b []byte) error {
	fields := append([]string{"fast", "ultrafast", "webSearch", "longContext"}, statsTokenPriceFields...)
	if err := rejectNullStatsFields(b, fields...); err != nil {
		return err
	}
	type plain StatsPrice
	var wire plain
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	*p = StatsPrice(wire)
	return nil
}

func (p *StatsLongContextPrice) UnmarshalJSON(b []byte) error {
	if err := rejectNullStatsFields(b, statsTokenPriceFields...); err != nil {
		return err
	}
	type plain StatsLongContextPrice
	var wire plain
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	*p = StatsLongContextPrice(wire)
	return nil
}

func (p *StatsPrices) Validate() *Error {
	if p.Models == nil {
		return Errorf(CodeInvalidParams, "stats prices require a models object")
	}
	for model, segments := range p.Models {
		if model == "" || !validChatText(model, MaxChatModelIDBytes) || len(segments) == 0 {
			return Errorf(CodeInvalidParams, "invalid stats price model")
		}
		dates := make(map[string]bool, len(segments))
		for _, segment := range segments {
			if err := segment.Validate(); err != nil {
				return err
			}
			if dates[segment.From] {
				return Errorf(CodeInvalidParams, "duplicate stats price date")
			}
			dates[segment.From] = true
		}
	}
	return nil
}

func (p *StatsPrice) Validate() *Error {
	if !validStatsDate(time.DateOnly, p.From) || !p.validDetails() {
		return Errorf(CodeInvalidParams, "invalid stats price")
	}
	return nil
}

func (p StatsPrice) validDetails() bool {
	if !p.StatsTokenPrice.valid() || !validStatsPrice(p.Fast) || !validStatsPrice(p.Ultrafast) || !validStatsPrice(p.WebSearch) ||
		!validStatsDate(time.DateOnly, p.CopiedAt) || !validChatText(p.Source, MaxStatsPriceSourceBytes) || p.Source == "" {
		return false
	}
	return p.LongContext == nil || p.LongContext.Above > 0 && p.LongContext.StatsTokenPrice.valid()
}

func (p StatsTokenPrice) valid() bool {
	return p.Input != nil && p.Output != nil && validStatsPrice(p.Input) && validStatsPrice(p.Output) &&
		validStatsPrice(p.CacheRead) && validStatsPrice(p.CacheWrite5m) && validStatsPrice(p.CacheWrite1h) && validStatsPrice(p.CacheWrite)
}

func validStatsPrice(price *float64) bool {
	return price == nil || !math.IsNaN(*price) && *price >= 0 && *price <= MaxStatsUnitPrice
}

// ParseStatsPrices validates a whole user price file before it can be used.
func ParseStatsPrices(data []byte) (StatsPrices, *Error) {
	if len(data) > MaxStatsPricesBytes {
		return StatsPrices{}, Errorf(CodeTooLarge, "stats price file exceeds size limit")
	}
	var prices StatsPrices
	if !utf8.Valid(data) || json.Unmarshal(data, &prices) != nil {
		return StatsPrices{}, Errorf(CodeInvalidParams, "invalid stats price file")
	}
	if err := prices.Validate(); err != nil {
		return StatsPrices{}, err
	}
	return prices, nil
}

// MergeStatsPrices combines validated tables. Each user model replaces all
// built-in segments under that ID. The returned map shares its price data
// with the inputs and should be treated as read-only.
func MergeStatsPrices(builtIn, user StatsPrices) StatsPrices {
	models := make(map[string][]StatsPrice, len(builtIn.Models)+len(user.Models))
	for model, segments := range builtIn.Models {
		models[model] = segments
	}
	for model, segments := range user.Models {
		models[model] = segments
	}
	return StatsPrices{Models: models}
}

var (
	statsPriceBracket = regexp.MustCompile(`\[[^\[\]]+\]$`)
	statsPriceDate    = regexp.MustCompile(`-[0-9]{8}$`)
)

// Lookup selects the latest segment whose effective date covers end in UTC.
func (p StatsPrices) Lookup(model string, end time.Time) (StatsPrice, bool) {
	segments, exact := p.Models[model]
	if !exact {
		name := statsPriceBracket.ReplaceAllString(model, "")
		undated := statsPriceDate.ReplaceAllString(name, "")
		// Some IDs carry the date after the closing square bracket.
		if name == model && undated != model {
			undated = statsPriceBracket.ReplaceAllString(undated, "")
		}
		segments = p.Models[undated]
	}
	day := end.UTC().Format(time.DateOnly)
	var best StatsPrice
	for _, candidate := range segments {
		if candidate.From <= day && candidate.From > best.From {
			best = candidate
		}
	}
	return best, best.From != ""
}

// StatsCost is a request's pair of prices in integer microdollars. Both are
// nil for failures or missing prices; only missing prices add Unpriced tokens.
type StatsCost struct {
	Cost        *int64
	NoCacheCost *int64
	Unpriced    int64
}

// Cost prices validated request data against a validated price table. It
// rounds the full request once, after including any iterations and searches.
func (p StatsPrices) Cost(r StatsRequestData, failed bool) (StatsCost, *Error) {
	if failed {
		return StatsCost{}, nil
	}
	end, ok := parseStatsTime(r.End)
	if !ok {
		return StatsCost{}, Errorf(CodeInvalidParams, "invalid stats request end")
	}
	mainPrice, hasMainPrice := p.Lookup(r.Model, end)
	if !hasMainPrice && (len(r.Iterations) == 0 || r.WebSearch != 0) {
		return StatsCost{Unpriced: r.billableTokens()}, nil
	}

	var actual, noCache big.Rat
	if len(r.Iterations) == 0 && !mainPrice.addTokens(&actual, &noCache, r.StatsTokenCounts, r.Speed) {
		return StatsCost{Unpriced: r.billableTokens()}, nil
	}
	for _, iteration := range r.Iterations {
		price, found := p.Lookup(iteration.Model, end)
		if !found || !price.addTokens(&actual, &noCache, iteration.counts(), r.Speed) {
			return StatsCost{Unpriced: r.billableTokens()}, nil
		}
	}
	var searches big.Rat
	// Convert USD per thousand searches to microdollars per search.
	// Speed multipliers apply only to tokens (§6.35).
	addStatsCharge(&searches, r.WebSearch*1000, mainPrice.WebSearch)
	actual.Add(&actual, &searches)
	noCache.Add(&noCache, &searches)

	charged, ok := roundStatsCost(&actual)
	uncached, uncachedOK := roundStatsCost(&noCache)
	if !ok || !uncachedOK {
		return StatsCost{}, Errorf(CodeTooLarge, "stats request cost exceeds integer range")
	}
	return StatsCost{Cost: &charged, NoCacheCost: &uncached}, nil
}

func (c StatsTokenCounts) totalInput() int64 {
	return c.Input + c.CacheRead + c.CacheWrite + c.CacheWrite5m + c.CacheWrite1h
}

func (c StatsTokenCounts) billableTokens() int64 { return c.totalInput() + c.Output }

func (p StatsPrice) addTokens(actual, noCache *big.Rat, counts StatsTokenCounts, speed string) bool {
	rates := p.StatsTokenPrice
	if p.LongContext != nil && counts.totalInput() > p.LongContext.Above {
		rates = p.LongContext.StatsTokenPrice
	}
	// A price in USD per million tokens is also microdollars per token.
	var output, charge, uncached big.Rat
	addStatsCharge(&output, counts.Output, rates.Output)
	charge.Set(&output)
	uncached.Set(&output)
	addStatsCharge(&charge, counts.Input, rates.Input)
	addStatsCharge(&charge, counts.CacheRead, firstStatsPrice(rates.CacheRead, rates.Input))
	addStatsCharge(&charge, counts.CacheWrite5m, firstStatsPrice(rates.CacheWrite5m, rates.CacheWrite, rates.Input))
	addStatsCharge(&charge, counts.CacheWrite1h, firstStatsPrice(rates.CacheWrite1h, rates.CacheWrite, rates.CacheWrite5m, rates.Input))
	addStatsCharge(&charge, counts.CacheWrite, firstStatsPrice(rates.CacheWrite, rates.CacheWrite5m, rates.Input))
	addStatsCharge(&uncached, counts.totalInput(), rates.Input)
	if !p.applySpeed(&charge, &uncached, speed) {
		return false
	}
	actual.Add(actual, &charge)
	noCache.Add(noCache, &uncached)
	return true
}

// SpeedMultiplier is what speed multiplies this price's token rates by: 1 for
// the standard speed, false when the price has no rate for it (§6.35).
func (p StatsPrice) SpeedMultiplier(speed string) (float64, bool) {
	var multiplier *float64
	switch speed {
	case "", "standard":
		return 1, true
	case "fast":
		multiplier = p.Fast
	case "ultrafast":
		multiplier = p.Ultrafast
	}
	if multiplier == nil {
		return 0, false
	}
	return *multiplier, true
}

func (p StatsPrice) applySpeed(cost, noCache *big.Rat, speed string) bool {
	multiplier, ok := p.SpeedMultiplier(speed)
	if !ok {
		return false
	}
	if multiplier != 1 {
		rate := statsDecimal(multiplier)
		cost.Mul(cost, rate)
		noCache.Mul(noCache, rate)
	}
	return true
}

func firstStatsPrice(prices ...*float64) *float64 {
	for _, p := range prices {
		if p != nil {
			return p
		}
	}
	return nil
}

func addStatsCharge(total *big.Rat, units int64, price *float64) {
	if units == 0 || price == nil || *price == 0 {
		return
	}
	var charge big.Rat
	charge.SetInt64(units)
	charge.Mul(&charge, statsDecimal(*price))
	total.Add(total, &charge)
}

// Use the shortest round-trippable decimal so a price such as 0.15 rounds
// as written, even when its binary floating-point value is just below it.
func statsDecimal(price float64) *big.Rat {
	decimal, _ := new(big.Rat).SetString(strconv.FormatFloat(price, 'g', -1, 64))
	return decimal
}

func roundStatsCost(cost *big.Rat) (int64, bool) {
	var adjusted big.Rat
	adjusted.Add(cost, big.NewRat(1, 2))
	var rounded big.Int
	rounded.Quo(adjusted.Num(), adjusted.Denom())
	return rounded.Int64(), rounded.IsInt64()
}
