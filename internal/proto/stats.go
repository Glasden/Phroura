package proto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Session stats and the stats socket (protocol §6.35–§6.37).
const (
	MethodStatsSubscribe   = "stats.subscribe"
	MethodStatsUnsubscribe = "stats.unsubscribe"
	NotifyStatsChanged     = "stats.changed"
	MethodStatsSummary     = "stats.summary"
	MethodStatsScan        = "stats.scan"

	MaxStatsSubscriptions    = 8
	MaxStatsSummaries        = 16 // summary subscriptions, counted apart (ADR-0104)
	MaxStatsRequests         = 5000
	MaxStatsTurns            = 2000
	MaxStatsCompactions      = 256
	MaxStatsAttempts         = 16
	MaxStatsTurnText         = 120 // Unicode code points
	MaxStatsErrorMessage     = 200 // Unicode code points
	MaxStatsSummaryRows      = 5000
	MaxStatsSummaryDays      = 400
	MaxStatsSummaryGroups    = 3
	MaxStatsSummaryProjects  = 64
	MaxStatsSummaryLimit     = 200
	MaxStatsSummaryMaxAge    = 60000 // milliseconds
	MaxStatsSummaryTitle     = 200   // Unicode code points
	MaxStatsUTCOffset        = 840   // minutes, in either direction
	MaxStatsRequestIDBytes   = 256
	MaxStatsTokens           = 1_000_000_000_000
	MaxStatsPricesBytes      = 256 << 10
	MaxStatsRootsPerAgent    = 32
	MaxStatsOTelBodyBytes    = 1 << 20
	MaxStatsSummaryReadBytes = 4 << 30
	MaxStatsScanFileBytes    = 16 << 20
	MaxStatsScanLineBytes    = 4 << 20
	MaxStatsScanReadBytes    = 256 << 20
	MinStatsOTelPort         = 1024
	MaxStatsOTelPort         = 65535
	StatsOTelTokenLen        = 43

	StatsOTelOn      = "on"
	StatsOTelOff     = "off"
	StatsOTelUnknown = "unknown"
	StatsOTelNone    = "none"

	StatsTTFTMeasured = "measured"
	StatsTTFTDerived  = "derived"
	StatsTTFTTurn     = "turn"

	StatsFromRecord = "record"
	StatsFromOTel   = "otel"
	StatsFromBoth   = "both"

	StatsCompactAuto   = "auto"
	StatsCompactManual = "manual"

	StatsByDay     = "day"
	StatsByMonth   = "month"
	StatsByAgent   = "agent"
	StatsByModel   = "model"
	StatsByCWD     = "cwd"
	StatsByAccount = "account"
	StatsBySource  = "source"
	StatsBySession = "session"
	StatsByOrigin  = "origin"
	StatsByProject = "project"

	// The origins of stats.summary (§6.37, ADR-0111); the ledger records only
	// StatsOriginDelegated, the others are worked out when grouping.
	StatsOriginDelegated = "delegated"
	StatsOriginSide      = "side"
	StatsOriginSubagent  = "subagent"
	StatsOriginDirect    = "direct"

	StatsOrderCost     = "cost"
	StatsOrderTokens   = "tokens"
	StatsOrderRequests = "requests"
)

var (
	statsSubscriptionID = regexp.MustCompile(`^st_[0-9A-Za-z_-]{1,64}$`)
	statsRequestID      = regexp.MustCompile(`^[ -~]+$`)
	statsSource         = regexp.MustCompile(`^[a-z0-9_.-]{1,64}$`)
	statsSpeed          = regexp.MustCompile(`^[a-z_]{1,32}$`)
	statsErrorType      = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	statsOTelToken      = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	statsTimestamp      = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
)

// ValidStatsID reports whether s can name a stats subscription.
func ValidStatsID(s string) bool { return statsSubscriptionID.MatchString(s) }

// SupportsStats reports whether serve can subscribe to this agent's stats.
// A well-formed agent kind can pass Validate and get unsupported from serve.
func SupportsStats(agent string) bool {
	spec, ok := LookupAgent(agent)
	return ok && spec.Stats
}

type StatsSubscribeParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Agent          string `json:"agent"`
	Path           string `json:"path"`
	// Summary asks for the totals and StatsSummary alone (ADR-0104).
	Summary bool `json:"summary,omitempty"`
}

func (p *StatsSubscribeParams) Validate() *Error {
	if !ValidStatsID(p.SubscriptionID) || !ValidAgentKind(p.Agent) || !validStatsPath(p.Path) {
		return Errorf(CodeInvalidParams, "invalid stats subscription parameters")
	}
	return nil
}

type StatsUnsubscribeParams struct {
	SubscriptionID string `json:"subscriptionId"`
}

func (p *StatsUnsubscribeParams) Validate() *Error {
	if !ValidStatsID(p.SubscriptionID) {
		return Errorf(CodeInvalidParams, "invalid stats subscription ID")
	}
	return nil
}

type StatsSubscribeResult struct{}
type StatsUnsubscribeResult struct{}

// StatsTokenCounts holds the per-request counts and their sums. Input excludes
// cache hits and writes. Output includes Reasoning.
type StatsTokenCounts struct {
	Input        int64 `json:"input,omitempty"`
	CacheRead    int64 `json:"cacheRead,omitempty"`
	CacheWrite5m int64 `json:"cacheWrite5m,omitempty"`
	CacheWrite1h int64 `json:"cacheWrite1h,omitempty"`
	CacheWrite   int64 `json:"cacheWrite,omitempty"`
	Output       int64 `json:"output,omitempty"`
	Reasoning    int64 `json:"reasoning,omitempty"`
	WebSearch    int64 `json:"webSearch,omitempty"`
}

func (c StatsTokenCounts) valid(max int64) bool {
	for _, n := range [...]int64{c.Input, c.CacheRead, c.CacheWrite5m, c.CacheWrite1h, c.CacheWrite, c.Output, c.Reasoning, c.WebSearch} {
		if n < 0 || n > max {
			return false
		}
	}
	return true
}

// StatsIteration is one Claude iteration, priced with its own model.
type StatsIteration struct {
	Model        string `json:"model"`
	Input        int64  `json:"input,omitempty"`
	CacheRead    int64  `json:"cacheRead,omitempty"`
	CacheWrite5m int64  `json:"cacheWrite5m,omitempty"`
	CacheWrite1h int64  `json:"cacheWrite1h,omitempty"`
	Output       int64  `json:"output,omitempty"`
}

func (i StatsIteration) counts() StatsTokenCounts {
	return StatsTokenCounts{Input: i.Input, CacheRead: i.CacheRead, CacheWrite5m: i.CacheWrite5m, CacheWrite1h: i.CacheWrite1h, Output: i.Output}
}

// StatsRequestData is the part of a request shared by the ledger and the event.
type StatsRequestData struct {
	ID         string `json:"id,omitempty"`
	Parent     string `json:"parent,omitempty"`
	Source     string `json:"source,omitempty"`
	Model      string `json:"model,omitempty"`
	Effort     string `json:"effort,omitempty"`
	Speed      string `json:"speed,omitempty"`
	Start      string `json:"start,omitempty"`
	End        string `json:"end"`
	TTFT       int64  `json:"ttft,omitempty"`
	TTFTKind   string `json:"ttftKind,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Attempt    int64  `json:"attempt,omitempty"`
	StatsTokenCounts
	Iterations []StatsIteration `json:"iterations,omitempty"`
}

func (r StatsRequestData) valid() bool {
	if r.ID != "" && !validStatsRequestID(r.ID) ||
		r.Parent != "" && !ValidAgentSessionID(r.Parent) ||
		r.Source != "" && !statsSource.MatchString(r.Source) ||
		!validChatText(r.Model, MaxChatModelIDBytes) ||
		r.Speed != "" && !statsSpeed.MatchString(r.Speed) ||
		!validStatsTime(r.End, 3) || r.Start != "" && !validStatsTime(r.Start, 3) ||
		r.TTFT < 0 || r.DurationMs < 0 || r.Start != "" && r.DurationMs != 0 ||
		r.Attempt < 0 || !r.StatsTokenCounts.valid(MaxStatsTokens) {
		return false
	}
	switch r.TTFTKind {
	case "":
		if r.TTFT != 0 {
			return false
		}
	case StatsTTFTMeasured, StatsTTFTDerived, StatsTTFTTurn:
		if r.TTFT == 0 {
			return false
		}
	default:
		return false
	}
	for _, i := range r.Iterations {
		if i.Model == "" || !validChatText(i.Model, MaxChatModelIDBytes) || !i.counts().valid(MaxStatsTokens) {
			return false
		}
	}
	return true
}

// StatsLedgerError stores a failure without any of the agent's error text.
type StatsLedgerError struct {
	Status int    `json:"status,omitempty"`
	Type   string `json:"type,omitempty"`
}

func (e StatsLedgerError) valid() bool {
	return validStatsHTTPStatus(e.Status) && (e.Type == "" || statsErrorType.MatchString(e.Type))
}

// StatsLedgerLine is one JSONL row written by the stats process (§6.35).
type StatsLedgerLine struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
	CWD     string `json:"cwd,omitempty"`
	Account string `json:"account,omitempty"`
	StatsRequestData
	AgentCost int64             `json:"agentCost,omitempty"`
	Error     *StatsLedgerError `json:"error,omitempty"`
	// Origin is StatsOriginDelegated on the record rows of a session spawn
	// or delegate started, DelegatedBy the tmux session that sent it (§6.35,
	// ADR-0111).
	Origin      string `json:"origin,omitempty"`
	DelegatedBy string `json:"delegatedBy,omitempty"`
}

func (r *StatsLedgerLine) Validate() *Error {
	spec, _ := LookupAgent(r.Agent)
	// Only OTel rows without request IDs and failed attempts lack one (§6.35).
	if !spec.Stats || !ValidAgentSessionID(r.Session) ||
		r.ID == "" && r.Error == nil && (!spec.StatsOTel || spec.StatsOTelIDs) ||
		r.CWD != "" && !validStatsPath(r.CWD) ||
		r.Account != "" && !ValidUsageAccount(r.Account) ||
		r.Origin != "" && r.Origin != StatsOriginDelegated || r.DelegatedBy != "" && (r.Origin == "" || !validTarget(r.DelegatedBy)) ||
		r.Effort != "" && !ValidAgentChatEffort(r.Agent, r.Effort) ||
		!r.StatsRequestData.valid() || r.AgentCost < 0 ||
		r.Error != nil && (!r.Error.valid() || r.StatsTokenCounts != (StatsTokenCounts{}) || len(r.Iterations) != 0) {
		return Errorf(CodeInvalidParams, "invalid stats ledger row")
	}
	return nil
}

// ClaudeStatsAccount hashes the UTF-8 bytes of user.account_uuid. Reject empty
// and invalid values, including replacement runes introduced by JSON decoding.
func ClaudeStatsAccount(accountUUID string) string {
	if accountUUID == "" || !utf8.ValidString(accountUUID) || strings.ContainsRune(accountUUID, utf8.RuneError) {
		return ""
	}
	sum := sha256.Sum256([]byte(accountUUID))
	return hex.EncodeToString(sum[:UsageAccountLen/2])
}

// StatsRequest is the merged request displayed in a stats subscription.
type StatsRequest struct {
	StatsRequestData
	Cost     *int64             `json:"cost,omitempty"`
	Turn     int64              `json:"turn,omitempty"`
	From     string             `json:"from"`
	Subagent string             `json:"subagent,omitempty"`
	Attempts []StatsAttempt     `json:"attempts,omitempty"`
	Error    *StatsRequestError `json:"error,omitempty"`
}

type StatsRequestError struct {
	StatsLedgerError
	Message string `json:"message,omitempty"`
}

type StatsAttempt struct {
	End        string `json:"end"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Status     int    `json:"status,omitempty"`
}

func (r *StatsRequest) Validate() *Error {
	if r.ID == "" || !r.StatsRequestData.valid() || r.Effort != "" && !ValidChatEffort(r.Effort) ||
		r.Turn < 0 || r.Subagent != "" && !validStatsRequestID(r.Subagent) ||
		r.Cost != nil && *r.Cost < 0 || len(r.Attempts) > MaxStatsAttempts ||
		r.Error != nil && (r.Cost != nil || r.StatsTokenCounts != (StatsTokenCounts{}) || len(r.Iterations) != 0 ||
			!r.Error.valid() || !validStatsText(r.Error.Message, MaxStatsErrorMessage)) {
		return Errorf(CodeInvalidParams, "invalid stats request")
	}
	switch r.From {
	case StatsFromRecord, StatsFromOTel, StatsFromBoth:
	default:
		return Errorf(CodeInvalidParams, "invalid stats request origin")
	}
	var last time.Time
	for i, a := range r.Attempts {
		end, ok := parseUTCStatsTime(a.End, 3)
		if !ok || i > 0 && end.Before(last) || a.DurationMs < 0 || !validStatsHTTPStatus(a.Status) {
			return Errorf(CodeInvalidParams, "invalid stats request attempt")
		}
		last = end
	}
	return nil
}

type StatsTotals struct {
	Requests int64 `json:"requests,omitempty"`
	Failed   int64 `json:"failed,omitempty"`
	StatsTokenCounts
	Cost        *int64 `json:"cost,omitempty"`
	NoCacheCost *int64 `json:"noCacheCost,omitempty"`
	Unpriced    int64  `json:"unpriced,omitempty"`
}

func (t *StatsTotals) Validate() *Error {
	const maxInt64 = 1<<63 - 1
	if t.Requests < 0 || t.Failed < 0 || t.Unpriced < 0 || !t.StatsTokenCounts.valid(maxInt64) ||
		(t.Cost == nil) != (t.NoCacheCost == nil) || t.Cost != nil && (*t.Cost < 0 || *t.NoCacheCost < 0) {
		return Errorf(CodeInvalidParams, "invalid stats totals")
	}
	return nil
}

type StatsTurn struct {
	N    int64  `json:"n"`
	At   string `json:"at"`
	Text string `json:"text"`
}

type StatsCompaction struct {
	At      string `json:"at"`
	Trigger string `json:"trigger,omitempty"`
	Pre     int64  `json:"pre,omitempty"`
	Post    int64  `json:"post,omitempty"`
}

type StatsLiveRequest struct {
	Start  string `json:"start"`
	Source string `json:"source,omitempty"`
	Model  string `json:"model,omitempty"`
}

// StatsLiveUpdate distinguishes omission (unchanged) from present with a nil
// request (explicit JSON null, clearing the previous live request).
type StatsLiveUpdate struct {
	Present bool
	Request *StatsLiveRequest
}

func (u StatsLiveUpdate) IsZero() bool { return !u.Present }

func (u StatsLiveUpdate) MarshalJSON() ([]byte, error) {
	return json.Marshal(u.Request)
}

func (u *StatsLiveUpdate) UnmarshalJSON(b []byte) error {
	var request *StatsLiveRequest
	if err := json.Unmarshal(b, &request); err != nil {
		return err
	}
	*u = StatsLiveUpdate{Present: true, Request: request}
	return nil
}

// StatsChangedParams carries one snapshot or a delta. A non-nil empty Prices
// map clears the list, and a non-nil false PriceFileError clears the error.
type StatsChangedParams struct {
	SubscriptionID string                `json:"subscriptionId"`
	Reset          bool                  `json:"reset,omitempty"`
	More           bool                  `json:"more,omitempty"`
	OTel           string                `json:"otel"`
	Totals         StatsTotals           `json:"totals"`
	Prices         map[string]StatsPrice `json:"prices,omitzero"`
	PriceFileError *bool                 `json:"priceFileError,omitempty"`
	Requests       []StatsRequest        `json:"requests,omitempty"`
	Dropped        int64                 `json:"dropped,omitempty"`
	Live           StatsLiveUpdate       `json:"live,omitzero"`
	Turns          []StatsTurn           `json:"turns,omitempty"`
	Compactions    []StatsCompaction     `json:"compactions,omitempty"`
	Window         int                   `json:"window,omitempty"`
	// Summary is a summary subscription's numbers (ADR-0104); nil in a full one.
	Summary *StatsSummary `json:"summary,omitempty"`
}

// StatsSummary is what a summary subscription tells besides the totals (protocol
// §6.36, ADR-0104): how many user messages and compactions, and the medians of the
// time to first token, in milliseconds, and of the speed, in tokens a second. A zero
// field is one not known.
type StatsSummary struct {
	Turns       int64   `json:"turns,omitempty"`
	Compactions int64   `json:"compactions,omitempty"`
	TTFT        float64 `json:"ttft,omitempty"`
	Speed       float64 `json:"speed,omitempty"`
}

// Bound aggregate counts independently of the retained detail lists.
const maxStatsSummaryCount = 1_000_000_000_000

func (s StatsSummary) valid() bool {
	return s.Turns >= 0 && s.Turns <= maxStatsSummaryCount &&
		s.Compactions >= 0 && s.Compactions <= maxStatsSummaryCount &&
		s.TTFT >= 0 && !math.IsInf(s.TTFT, 0) && s.Speed >= 0 && !math.IsInf(s.Speed, 0)
}

func (p *StatsChangedParams) UnmarshalJSON(b []byte) error {
	type plain StatsChangedParams
	wire := struct {
		plain
		Totals  *StatsTotals    `json:"totals"`
		Summary json.RawMessage `json:"summary"`
	}{}
	if err := json.Unmarshal(b, &wire); err != nil {
		// A malformed detail field can fail before the decoder reaches summary.
		var header struct {
			Summary json.RawMessage `json:"summary"`
		}
		if json.Unmarshal(b, &header) == nil && header.Summary != nil {
			return Errorf(CodeInvalidParams, "invalid stats summary event")
		}
		return err
	}
	if wire.Totals == nil {
		return Errorf(CodeInvalidParams, "stats event requires totals")
	}
	if wire.Summary != nil {
		if err := json.Unmarshal(wire.Summary, &wire.plain.Summary); err != nil || wire.plain.Summary == nil {
			return Errorf(CodeInvalidParams, "invalid stats event summary")
		}
		// The decoded Go values alone cannot detect a forbidden key with an
		// explicit zero or null value. Match keys as encoding/json does.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(b, &fields); err != nil {
			return err
		}
		for key := range fields {
			for _, name := range [...]string{"requests", "turns", "compactions", "prices", "priceFileError", "window", "live", "more", "dropped"} {
				if strings.EqualFold(key, name) {
					return Errorf(CodeInvalidParams, "stats summary event contains detail fields")
				}
			}
		}
	}
	*p = StatsChangedParams(wire.plain)
	p.Totals = *wire.Totals
	return nil
}

func (p *StatsChangedParams) Validate() *Error {
	if !ValidStatsID(p.SubscriptionID) || len(p.Requests) > MaxStatsRequests ||
		len(p.Turns) > MaxStatsTurns || len(p.Compactions) > MaxStatsCompactions ||
		p.Dropped < 0 || p.Window < 0 || p.Window > MaxChatContextTokens {
		return Errorf(CodeInvalidParams, "invalid stats event")
	}
	switch p.OTel {
	case StatsOTelOn, StatsOTelOff, StatsOTelUnknown, StatsOTelNone:
	default:
		return Errorf(CodeInvalidParams, "invalid stats OTel state")
	}
	if err := p.Totals.Validate(); err != nil {
		return err
	}
	if p.Summary != nil {
		if !p.Summary.valid() || p.Requests != nil || p.Turns != nil || p.Compactions != nil || p.Prices != nil ||
			p.PriceFileError != nil || p.Window != 0 || p.Live.Present || p.Live.Request != nil || p.More || p.Dropped != 0 {
			return Errorf(CodeInvalidParams, "invalid stats summary event")
		}
		return nil
	}
	for model, price := range p.Prices {
		if model == "" || !validChatText(model, MaxChatModelIDBytes) || price.From != "" || !price.validDetails() {
			return Errorf(CodeInvalidParams, "invalid stats event price")
		}
	}
	if r := p.Live.Request; r != nil && (!p.Live.Present || !validStatsTime(r.Start, 3) ||
		r.Source != "" && !statsSource.MatchString(r.Source) || !validChatText(r.Model, MaxChatModelIDBytes)) {
		return Errorf(CodeInvalidParams, "invalid live stats request")
	}
	if err := validateStatsRequests(p.Requests); err != nil {
		return err
	}
	for _, turn := range p.Turns {
		if turn.N <= 0 || !validStatsTime(turn.At, 3) || !validStatsText(turn.Text, MaxStatsTurnText) {
			return Errorf(CodeInvalidParams, "invalid stats turn")
		}
	}
	for _, c := range p.Compactions {
		if !validStatsTime(c.At, 3) || c.Trigger != "" && c.Trigger != StatsCompactAuto && c.Trigger != StatsCompactManual ||
			c.Pre < 0 || c.Pre > MaxStatsTokens || c.Post < 0 || c.Post > MaxStatsTokens {
			return Errorf(CodeInvalidParams, "invalid stats compaction")
		}
	}
	return nil
}

func validateStatsRequests(requests []StatsRequest) *Error {
	seen := make(map[string]struct{}, len(requests))
	var last time.Time
	for i, r := range requests {
		if err := r.Validate(); err != nil {
			return err
		}
		end, _ := parseStatsTime(r.End)
		if _, duplicate := seen[r.ID]; duplicate || i > 0 && end.Before(last) {
			return Errorf(CodeInvalidParams, "duplicate or out-of-order stats request")
		}
		seen[r.ID] = struct{}{}
		last = end
	}
	return nil
}

type StatsSummaryParams struct {
	From      string            `json:"from"`
	To        string            `json:"to"`
	By        []string          `json:"by,omitzero"`
	UTCOffset int               `json:"utcOffset,omitempty"`
	Projects  []string          `json:"projects,omitzero"`
	Filter    map[string]string `json:"filter,omitzero"`
	Order     string            `json:"order,omitempty"`
	Limit     *int              `json:"limit,omitempty"`
	Offset    *int              `json:"offset,omitempty"`
	Scan      *bool             `json:"scan,omitempty"`
	// MaxAge lets a query with Scan false be answered from a ledger read
	// at most this many milliseconds ago, though it has changed since.
	MaxAge *int `json:"maxAge,omitempty"`
}

func (p *StatsSummaryParams) UnmarshalJSON(b []byte) error {
	if err := rejectNullStatsFields(b, "by", "utcOffset", "projects", "filter", "order", "limit", "offset", "scan", "maxAge"); err != nil {
		return err
	}
	type plain StatsSummaryParams
	var params plain
	wire := struct {
		*plain
		Filter map[string]*string `json:"filter"`
		Order  *string            `json:"order"`
	}{plain: &params}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	if wire.Order != nil {
		if *wire.Order == "" {
			return Errorf(CodeInvalidParams, "invalid stats summary order")
		}
		params.Order = *wire.Order
	}
	filter, err := statsStringFields(wire.Filter)
	if err != nil {
		return err
	}
	params.Filter = filter
	*p = StatsSummaryParams(params)
	return nil
}

func (p *StatsSummaryParams) Validate() *Error {
	from, fromOK := parseStatsTime(p.From)
	to, toOK := parseStatsTime(p.To)
	day, month := slices.Contains(p.By, StatsByDay), slices.Contains(p.By, StatsByMonth)
	if !fromOK || !toOK || !from.Before(to) || to.Sub(from) > MaxStatsSummaryDays*24*time.Hour ||
		len(p.By) > MaxStatsSummaryGroups || p.UTCOffset < -MaxStatsUTCOffset || p.UTCOffset > MaxStatsUTCOffset ||
		day && month {
		return Errorf(CodeInvalidParams, "invalid stats summary parameters")
	}
	for i, group := range p.By {
		if !validStatsGroup(group) || slices.Contains(p.By[:i], group) {
			return Errorf(CodeInvalidParams, "invalid stats summary grouping")
		}
	}
	_, projectFilter := p.Filter[StatsByProject]
	if (projectFilter || slices.Contains(p.By, StatsByProject)) != (p.Projects != nil) || len(p.Projects) > MaxStatsSummaryProjects {
		return Errorf(CodeInvalidParams, "invalid stats summary projects")
	}
	for i, project := range p.Projects {
		if !validStatsPath(project) || slices.Contains(p.Projects[:i], project) {
			return Errorf(CodeInvalidParams, "invalid stats summary project path")
		}
	}
	for group, value := range p.Filter {
		switch group {
		case StatsByAgent, StatsByModel, StatsByOrigin, StatsByProject, StatsByAccount, StatsBySession:
			if validStatsGroupValue(group, value) {
				continue
			}
		}
		return Errorf(CodeInvalidParams, "invalid stats summary filter")
	}
	switch p.Order {
	case "":
		if p.Limit != nil || p.Offset != nil {
			return Errorf(CodeInvalidParams, "stats summary pagination requires order")
		}
	case StatsOrderCost, StatsOrderTokens, StatsOrderRequests:
		if day || month {
			return Errorf(CodeInvalidParams, "invalid stats summary grouping for order")
		}
	default:
		return Errorf(CodeInvalidParams, "invalid stats summary order")
	}
	if p.MaxAge != nil && (p.Scan == nil || *p.Scan || *p.MaxAge < 0 || *p.MaxAge > MaxStatsSummaryMaxAge) {
		return Errorf(CodeInvalidParams, "invalid stats summary maxAge")
	}
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > MaxStatsSummaryLimit) || p.Offset != nil && *p.Offset < 0 {
		return Errorf(CodeInvalidParams, "invalid stats summary pagination")
	}
	return nil
}

func validStatsGroup(group string) bool {
	switch group {
	case StatsByDay, StatsByMonth, StatsByAgent, StatsByModel, StatsByCWD, StatsByAccount, StatsBySource,
		StatsBySession, StatsByOrigin, StatsByProject:
		return true
	}
	return false
}

type StatsSummaryRow struct {
	Key map[string]string `json:"key"`
	StatsTotals
	Sessions int                  `json:"sessions"`
	First    string               `json:"first,omitempty"`
	Last     string               `json:"last,omitempty"`
	Session  *StatsSummarySession `json:"session,omitempty"`
}

func (r *StatsSummaryRow) UnmarshalJSON(b []byte) error {
	if err := rejectNullStatsFields(b, "sessions", "first", "last", "session"); err != nil {
		return err
	}
	type plain StatsSummaryRow
	var row plain
	wire := struct {
		*plain
		Key map[string]*string `json:"key"`
	}{plain: &row}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	key, err := statsStringFields(wire.Key)
	if err != nil {
		return err
	}
	row.Key = key
	*r = StatsSummaryRow(row)
	return nil
}

func statsStringFields(wire map[string]*string) (map[string]string, error) {
	if wire == nil {
		return nil, nil
	}
	fields := make(map[string]string, len(wire))
	for key, value := range wire {
		if value == nil {
			return nil, Errorf(CodeInvalidParams, "stats field must have a value")
		}
		fields[key] = *value
	}
	return fields, nil
}

type StatsSummarySession struct {
	Title       string `json:"title,omitempty"`
	CWD         string `json:"cwd,omitempty"`
	DelegatedBy string `json:"delegatedBy,omitempty"`
}

func (s *StatsSummarySession) UnmarshalJSON(b []byte) error {
	if err := rejectNullStatsFields(b, "title", "cwd", "delegatedBy"); err != nil {
		return err
	}
	type plain StatsSummarySession
	return json.Unmarshal(b, (*plain)(s))
}

type StatsGap struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type StatsSummaryResult struct {
	Rows           []StatsSummaryRow   `json:"rows"`
	Total          *int                `json:"total,omitempty"`
	Roots          map[string][]string `json:"roots,omitzero"`
	Gaps           []StatsGap          `json:"gaps,omitzero"`
	Mismatched     int64               `json:"mismatched,omitempty"`
	ScannedAt      string              `json:"scannedAt,omitempty"`
	PriceFileError bool                `json:"priceFileError,omitempty"`
}

func (r *StatsSummaryResult) UnmarshalJSON(b []byte) error {
	if err := rejectNullStatsFields(b, "total", "roots"); err != nil {
		return err
	}
	type plain StatsSummaryResult
	return json.Unmarshal(b, (*plain)(r))
}

func (r *StatsSummaryResult) Validate() *Error {
	if r.Rows == nil || len(r.Rows) > MaxStatsSummaryRows || r.Mismatched < 0 ||
		r.Total != nil && (*r.Total < len(r.Rows) || *r.Total > MaxStatsSummaryRows || len(r.Rows) > MaxStatsSummaryLimit) ||
		r.ScannedAt != "" && !validStatsTime(r.ScannedAt, 0) {
		return Errorf(CodeInvalidParams, "invalid stats summary result")
	}
	for _, row := range r.Rows {
		if err := row.StatsTotals.Validate(); err != nil {
			return err
		}
		_, day := row.Key[StatsByDay]
		_, month := row.Key[StatsByMonth]
		if row.Key == nil || len(row.Key) > MaxStatsSummaryGroups || day && month {
			return Errorf(CodeInvalidParams, "invalid stats summary key")
		}
		for group, value := range row.Key {
			if !validStatsGroupValue(group, value) {
				return Errorf(CodeInvalidParams, "invalid stats summary group value")
			}
		}
		// Older summaries omit all three aggregation fields.
		if row.Sessions < 0 || int64(row.Sessions)-row.Requests > row.Failed {
			return Errorf(CodeInvalidParams, "invalid stats summary session count")
		}
		if row.Sessions != 0 || row.First != "" || row.Last != "" {
			first, firstOK := parseUTCStatsTime(row.First, 3)
			last, lastOK := parseUTCStatsTime(row.Last, 3)
			if row.Sessions == 0 || !firstOK || !lastOK || last.Before(first) {
				return Errorf(CodeInvalidParams, "invalid stats summary request times")
			}
		}
		_, bySession := row.Key[StatsBySession]
		if (row.Session != nil) != bySession {
			return Errorf(CodeInvalidParams, "invalid stats summary session metadata")
		}
		if session := row.Session; session != nil &&
			(!validStatsText(session.Title, MaxStatsSummaryTitle) ||
				session.CWD != "" && !validStatsPath(session.CWD) ||
				session.DelegatedBy != "" && !validTarget(session.DelegatedBy)) {
			return Errorf(CodeInvalidParams, "invalid stats summary session metadata")
		}
	}
	for agent, roots := range r.Roots {
		// The default root is additional to the configured directory cap.
		if !SupportsStats(agent) || len(roots) == 0 || len(roots) > MaxStatsRootsPerAgent+1 {
			return Errorf(CodeInvalidParams, "invalid stats summary roots")
		}
		for i, root := range roots {
			if !validStatsPath(root) || !ValidSessionRoot(root) || slices.Contains(roots[:i], root) {
				return Errorf(CodeInvalidParams, "invalid stats summary root path")
			}
		}
	}
	for _, gap := range r.Gaps {
		from, fromOK := parseUTCStatsTime(gap.From, 9)
		to, toOK := parseUTCStatsTime(gap.To, 9)
		if !fromOK || !toOK || !from.Before(to) {
			return Errorf(CodeInvalidParams, "invalid stats coverage gap")
		}
	}
	return nil
}

func validStatsGroupValue(group, value string) bool {
	switch group {
	case StatsByDay:
		return validStatsDate(time.DateOnly, value)
	case StatsByMonth:
		return validStatsDate("2006-01", value)
	case StatsByAgent:
		return SupportsStats(value)
	case StatsByModel:
		return validChatText(value, MaxChatModelIDBytes)
	case StatsByCWD, StatsByProject:
		return value == "" || validStatsPath(value)
	case StatsByAccount:
		return value == "" || ValidUsageAccount(value)
	case StatsBySource:
		return value == "" || statsSource.MatchString(value)
	case StatsBySession:
		return ValidAgentSessionID(value)
	case StatsByOrigin:
		switch value {
		case StatsOriginDelegated, StatsOriginSide, StatsOriginSubagent, StatsOriginDirect:
			return true
		}
	}
	return false
}

type StatsHelloParams struct {
	Protocol int    `json:"protocol"`
	Helper   string `json:"helper"`
	Token    string `json:"token"`
}

// Validate checks the shape. The socket handler checks the token and protocol
// against its own values with unauthorized and protocol_mismatch respectively.
func (p *StatsHelloParams) Validate() *Error {
	if p.Protocol <= 0 || p.Helper == "" || !validChatText(p.Helper, 256) || p.Token == "" {
		return Errorf(CodeInvalidParams, "invalid stats hello parameters")
	}
	return nil
}

type StatsHelloOTel struct {
	Port      int  `json:"port"`
	Listening bool `json:"listening"`
}

func (o *StatsHelloOTel) UnmarshalJSON(b []byte) error {
	wire := struct {
		Port      int   `json:"port"`
		Listening *bool `json:"listening"`
	}{}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	if wire.Listening == nil {
		return Errorf(CodeInvalidParams, "stats hello requires receiver state")
	}
	*o = StatsHelloOTel{Port: wire.Port, Listening: *wire.Listening}
	return nil
}

type StatsHelloResult struct {
	Protocol int             `json:"protocol"`
	Helper   string          `json:"helper"`
	OTel     *StatsHelloOTel `json:"otel,omitempty"`
}

func (r *StatsHelloResult) Validate() *Error {
	if r.Protocol <= 0 || r.Helper == "" || !validChatText(r.Helper, 256) ||
		r.OTel != nil && !validStatsOTelPort(r.OTel.Port) {
		return Errorf(CodeInvalidParams, "invalid stats hello result")
	}
	return nil
}

type StatsScanParams struct{}

type StatsScanResult struct {
	ScannedAt string `json:"scannedAt"`
}

func (r *StatsScanResult) Validate() *Error {
	if !validStatsTime(r.ScannedAt, 0) {
		return Errorf(CodeInvalidParams, "invalid stats scan timestamp")
	}
	return nil
}

// StatsOTelConfig is the content of stats/otel.json (§6.35).
type StatsOTelConfig struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func (c *StatsOTelConfig) Validate() *Error {
	if !validStatsOTelPort(c.Port) || len(c.Token) != StatsOTelTokenLen || !statsOTelToken.MatchString(c.Token) {
		return Errorf(CodeInvalidParams, "invalid stats OTel configuration")
	}
	return nil
}

func validStatsOTelPort(port int) bool { return port >= MinStatsOTelPort && port <= MaxStatsOTelPort }

func validStatsPath(file string) bool { return validAbsolutePath(file) && path.Clean(file) == file }

func validStatsRequestID(id string) bool {
	return len(id) <= MaxStatsRequestIDBytes && statsRequestID.MatchString(id)
}

func validStatsHTTPStatus(status int) bool { return status == 0 || status >= 100 && status <= 599 }

func validStatsText(s string, maxRunes int) bool {
	return utf8.RuneCountInString(s) <= maxRunes && validChatText(s, len(s))
}

func parseStatsTime(s string) (time.Time, bool) {
	if !statsTimestamp.MatchString(s) {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

func validStatsTime(s string, fractionDigits int) bool {
	_, ok := parseUTCStatsTime(s, fractionDigits)
	return ok
}

func parseUTCStatsTime(s string, fractionDigits int) (time.Time, bool) {
	clock, utc := strings.CutSuffix(s, "Z")
	if !utc {
		clock, utc = strings.CutSuffix(s, "+00:00")
	}
	if !utc {
		return time.Time{}, false
	}
	if _, fraction, present := strings.Cut(clock, "."); present && len(fraction) > fractionDigits {
		return time.Time{}, false
	}
	return parseStatsTime(s)
}

func validStatsDate(layout, s string) bool {
	d, err := time.Parse(layout, s)
	return err == nil && d.Format(layout) == s
}

func rejectNullStatsFields(b []byte, names ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	for key, v := range fields {
		if string(v) == "null" && slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(key, name) }) {
			return Errorf(CodeInvalidParams, "stats field must have a value")
		}
	}
	return nil
}
