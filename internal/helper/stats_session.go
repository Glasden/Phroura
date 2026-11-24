package helper

import (
	"context"
	"maps"
	"os"
	"path"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

type statsSessionView struct {
	params       proto.StatsSubscribeParams
	spec         proto.AgentSpec
	subagents    bool
	primary      statsTranscript
	records      map[string]*statsSessionRecord
	order        []string
	months       map[time.Time]statsSessionMonth
	monthOrder   []time.Time
	otelSessions map[string]bool
	prices       statsSessionPrices
	lastOTel     string
	lastEnd      time.Time
}

type statsSessionRecord struct {
	session     string
	rowSessions map[string]bool
	identity    string
	size        int64
	modified    time.Time
	cursor      statsExtractCursor
	requests    map[string]statsExtractedRequest
	pending     *statsExtractedRequest
	live        *proto.StatsLiveRequest
	turns       []proto.StatsTurn
	compactions map[string]proto.StatsCompaction
	from, to    time.Time
}

type statsSessionMonth struct {
	cursor statsLedgerCursor
	rows   []proto.StatsLedgerLine
}

type statsSessionPrices struct {
	table proto.StatsPrices
	bad   bool
	info  os.FileInfo
	state string
	day   string
}

func newStatsSessionView(p proto.StatsSubscribeParams, spec proto.AgentSpec, reader chatReader) *statsSessionView {
	v := &statsSessionView{
		params: p, spec: spec, primary: statsRecordAdapters[p.Agent].describe(p.Path),
		records: make(map[string]*statsSessionRecord), months: make(map[time.Time]statsSessionMonth),
	}
	_, v.subagents = reader.(chatSubagentReader)
	return v
}

func (v *statsSessionView) poll(ctx context.Context, c *cli, now time.Time) (changed, reset bool) {
	changed, reset = v.pollRecords(ctx, c.env, now)
	if ctx.Err() != nil {
		return changed, reset
	}
	if v.spec.StatsOTel && v.pollOTel(ctx, c, now) {
		changed = true
	}
	if v.prices.poll(c.env, now) {
		changed = true
	}
	// The state can turn off after 60 seconds, or the live request expire,
	// without any transcript or OTel write.
	if r := v.records[v.params.Path]; r != nil && r.live != nil && !statsLiveAt(r.live, now) {
		r.live = nil
		changed = true
	}
	if !v.lastEnd.IsZero() {
		off := now.Sub(v.lastEnd) > time.Minute
		changed = changed || v.lastOTel == proto.StatsOTelUnknown && off || v.lastOTel == proto.StatsOTelOff && !off
	}
	return changed, reset
}

func statsLiveAt(live *proto.StatsLiveRequest, now time.Time) bool {
	age := now.Sub(sessionTime(live.Start))
	return age >= 0 && age < statsClaudeQuiet
}

func (v *statsSessionView) pollRecords(ctx context.Context, env Env, now time.Time) (changed, reset bool) {
	var children []statsCandidate
	if v.subagents {
		statsClaudeSubagents(ctx, strings.TrimSuffix(v.params.Path, ".jsonl"), func(name string, record statsTranscript) {
			children = append(children, statsCandidate{file: name, record: record})
		})
	}
	sort.Slice(children, func(i, j int) bool { return children[i].file < children[j].file })
	candidates := append([]statsCandidate{{file: v.params.Path, record: v.primary}}, children...)
	v.order = v.order[:0]
	present := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		next, replaced := v.readRecord(ctx, env, now, candidate, v.records[candidate.file])
		if next == nil {
			continue
		}
		present[candidate.file] = true
		v.order = append(v.order, candidate.file)
		if replaced || next != v.records[candidate.file] {
			changed, reset = true, reset || replaced
		}
		v.records[candidate.file] = next
	}
	for name := range v.records {
		if !present[name] {
			delete(v.records, name)
			changed, reset = true, true
		}
	}
	return changed, reset
}

func (v *statsSessionView) readRecord(ctx context.Context, env Env, now time.Time, candidate statsCandidate, old *statsSessionRecord) (*statsSessionRecord, bool) {
	f, info, identity, err := openChatFile(candidate.file, env)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	replaced := old != nil && (identity != old.identity || info.Size() < old.size ||
		info.Size() == old.size && !info.ModTime().Equal(old.modified))
	if old != nil && !replaced && old.size == info.Size() {
		return old, false
	}
	next := &statsSessionRecord{
		requests: make(map[string]statsExtractedRequest), compactions: make(map[string]proto.StatsCompaction),
		rowSessions: make(map[string]bool),
	}
	if old != nil && !replaced {
		*next = *old
	}
	next.identity, next.size, next.modified = identity, info.Size(), info.ModTime()
	next.session = candidate.record.Session

	for {
		start := next.cursor.Offset
		if carry := next.cursor.Claude.Carry; carry != nil {
			start = carry.Offset
		}
		out, cursor, err := extractStats(ctx, f, info, candidate.record, next.cursor, now, proto.MaxStatsScanFileBytes, true)
		if err != nil {
			return nil, false
		}
		next.cursor, next.pending, next.live = cursor, out.Pending, out.Live
		if cursor.Codex.Session != "" {
			next.session = cursor.Codex.Session
		}
		statsBounds(&next.from, &next.to, out.From)
		statsBounds(&next.from, &next.to, out.To)
		for _, row := range out.Requests {
			next.requests[row.ID] = row
			next.rowSessions[row.Session] = true
		}
		if candidate.file == v.params.Path {
			next.turns = append(next.turns, out.Turns...)
			for _, compaction := range out.Compactions {
				next.compactions[compaction.At] = compaction
			}
		}
		if start+out.ReadBytes >= info.Size() || cursor.Offset <= start && (cursor.Claude.Carry == nil || cursor.Claude.Carry.Offset <= start) {
			return next, replaced
		}
	}
}

func (v *statsSessionView) pollOTel(ctx context.Context, c *cli, now time.Time) bool {
	dir, err := c.openStatsDir(false)
	if err != nil {
		var changed bool
		for _, cache := range v.months {
			changed = changed || len(cache.rows) != 0
		}
		clear(v.months)
		v.monthOrder = nil
		return changed
	}
	defer dir.Close()

	sessions := make(map[string]bool)
	if v.records[v.params.Path] == nil && v.primary.Session != "" {
		sessions[v.primary.Session] = true
	}
	var from, to time.Time
	for _, record := range v.records {
		if record.session != "" {
			sessions[record.session] = true
		}
		maps.Copy(sessions, record.rowSessions)
		if record.pending != nil {
			sessions[record.pending.Session] = true
		}
		statsBounds(&from, &to, record.from)
		statsBounds(&from, &to, record.to)
	}
	// A newly discovered session ID (for example, a Claude subagent)
	// can have OTel rows in a prefix we've already read.
	rescan := !maps.Equal(v.otelSessions, sessions)
	v.otelSessions = sessions
	match := func(row proto.StatsLedgerLine) bool {
		return row.Agent == v.params.Agent && sessions[row.Session]
	}
	if from.IsZero() {
		// A new conversation can have telemetry before the first record line.
		from, to = now, now
	}
	lo, hi := statsMonthStart(from.Add(-statsCodexMatchWindow)), statsMonthStart(to.Add(statsCodexMatchWindow))
	months, err := statsListOTelMonths(dir, lo, hi)
	if err != nil {
		months = nil
	}
	var changed bool
	for month, cache := range v.months {
		if !slices.Contains(months, month) {
			delete(v.months, month)
			changed = changed || len(cache.rows) > 0
		}
	}
	for _, month := range months {
		cache := v.months[month]
		start := cache.cursor
		if rescan {
			start = statsLedgerCursor{}
		}
		rows, cursor, reset, err := readStatsLedgerTail(ctx, dir, statsOTel, month, start, nil, match)
		if err != nil {
			if len(cache.rows) > 0 {
				changed = true
			}
			delete(v.months, month)
			continue
		}
		if reset || rescan {
			changed = changed || (len(cache.rows) != 0 || len(rows) != 0) && !reflect.DeepEqual(cache.rows, rows)
			cache.rows = rows
		} else if len(rows) != 0 {
			cache.rows = append(cache.rows, rows...)
			changed = true
		}
		cache.cursor = cursor
		v.months[month] = cache
	}
	v.monthOrder = months
	return changed
}

func statsListOTelMonths(dir *statsDirectory, lo, hi time.Time) ([]time.Time, error) {
	entries, err := os.ReadDir(dir.name())
	if err != nil {
		return nil, err
	}
	var months []time.Time
	for _, entry := range entries {
		name, ok := strings.CutPrefix(entry.Name(), "otel-")
		if !ok {
			continue
		}
		month, ok := strings.CutSuffix(strings.TrimSuffix(name, ".gz"), ".jsonl")
		if !ok {
			continue
		}
		at, err := time.Parse(statsMonthLayout, month)
		if err == nil && !at.Before(lo) && !at.After(hi) && !slices.Contains(months, at) {
			months = append(months, at)
		}
	}
	return months, nil // ReadDir sorts names, which follow UTC month order.
}

func (p *statsSessionPrices) poll(env Env, now time.Time) bool {
	day := now.UTC().Format(time.DateOnly)
	changed := p.day != day
	p.day = day
	home, err := env.homeDir()
	state := "absent"
	var info os.FileInfo
	if err == nil {
		info, err = os.Stat(path.Join(home, proto.StatsPricesFile))
		switch {
		case err == nil:
			state = "present"
		case !os.IsNotExist(err):
			state = "unreadable"
		}
	}
	if state == p.state && (info == nil || p.info != nil && os.SameFile(info, p.info) &&
		info.Mode() == p.info.Mode() && info.Size() == p.info.Size() && info.ModTime().Equal(p.info.ModTime())) {
		return changed
	}
	p.state, p.info = state, info
	p.table, p.bad = statsBuiltinPrices, false
	if state != "absent" {
		p.table, p.bad = loadStatsPrices(home)
	}
	return true
}

func (v *statsSessionView) merged() ([]statsMergedRequest, bool) {
	var records []statsExtractedRequest
	for _, name := range v.order {
		record := v.records[name]
		for _, row := range record.requests {
			if record.pending != nil && row.ID == record.pending.ID {
				continue
			}
			records = append(records, row)
		}
		if row := record.pending; row != nil {
			records = append(records, *row)
		}
	}
	var otel []proto.StatsLedgerLine
	for _, month := range v.monthOrder {
		otel = append(otel, v.months[month].rows...)
	}
	return mergeStatsLedger(records, otel), len(otel) != 0
}

func (v *statsSessionView) snapshot(ctx context.Context, now time.Time) (proto.StatsChangedParams, error) {
	merged, hasOTel := v.merged()
	next := proto.StatsChangedParams{SubscriptionID: v.params.SubscriptionID}
	next.OTel = statsSessionOTel(v.spec.StatsOTel, hasOTel, merged, now)
	v.lastOTel = next.OTel
	v.lastEnd = time.Time{}
	if len(merged) > 0 {
		v.lastEnd = sessionTime(merged[len(merged)-1].End)
	}
	if v.prices.bad {
		value := true
		next.PriceFileError = &value
	}
	var turns []proto.StatsTurn
	if main := v.records[v.params.Path]; main != nil {
		turns = slices.Clone(main.turns)
		sort.SliceStable(turns, func(i, j int) bool { return sessionTime(turns[i].At).Before(sessionTime(turns[j].At)) })
		next.Turns = slices.Clone(main.turns[max(0, len(main.turns)-proto.MaxStatsTurns):])
		next.Window = main.cursor.Codex.Window
		if main.live != nil && statsLiveAt(main.live, now) {
			next.Live = proto.StatsLiveUpdate{Present: true, Request: main.live}
		}
		for _, compaction := range main.compactions {
			next.Compactions = append(next.Compactions, compaction)
		}
		sort.Slice(next.Compactions, func(i, j int) bool {
			return sessionTime(next.Compactions[i].At).Before(sessionTime(next.Compactions[j].At))
		})
		next.Compactions = next.Compactions[max(0, len(next.Compactions)-proto.MaxStatsCompactions):]
	}
	sort.SliceStable(merged, func(i, j int) bool {
		a, b := sessionTime(merged[i].End), sessionTime(merged[j].End)
		if a.Equal(b) {
			return merged[i].ID < merged[j].ID
		}
		return a.Before(b)
	})
	statsAssignIDs(merged)
	visible := max(0, len(merged)-proto.MaxStatsRequests)
	next.Dropped = int64(visible)
	for i, row := range merged {
		if err := ctx.Err(); err != nil {
			return next, err
		}
		cost, costErr := addStatsTotal(&next.Totals, row, v.prices.table)
		if costErr != nil {
			return next, costErr
		}
		statsAddPrice(&next, v.prices.table, row.Model, now)
		for _, iteration := range row.Iterations {
			statsAddPrice(&next, v.prices.table, iteration.Model, now)
		}
		if i < visible {
			continue
		}
		request := proto.StatsRequest{
			StatsRequestData: row.StatsRequestData, Cost: cost.Cost, From: row.From,
			Subagent: row.Subagent, Attempts: row.Attempts, Turn: statsRequestTurn(row, turns),
		}
		if row.Error != nil {
			request.Error = &proto.StatsRequestError{StatsLedgerError: *row.Error, Message: row.ErrorMessage}
		}
		ok, err := statsRequestFits(next, request)
		if err != nil {
			return next, err
		}
		if !ok {
			next.Dropped++
			continue
		}
		next.Requests = append(next.Requests, request)
	}
	return next, nil
}

func (v *statsSessionView) summary(requests []proto.StatsRequest) proto.StatsSummary {
	summary := proto.SummarizeStatsRequests(requests)
	if main := v.records[v.params.Path]; main != nil {
		if n := len(main.turns); n > 0 {
			summary.Turns = main.turns[n-1].N
		}
		summary.Compactions = int64(len(main.compactions))
	}
	return summary
}

func statsSessionOTel(supported, hasOTel bool, rows []statsMergedRequest, now time.Time) string {
	switch {
	case !supported:
		return proto.StatsOTelNone
	case hasOTel:
		return proto.StatsOTelOn
	case len(rows) > 0 && now.Sub(sessionTime(rows[len(rows)-1].End)) > time.Minute:
		return proto.StatsOTelOff
	default:
		return proto.StatsOTelUnknown
	}
}

func statsAssignIDs(rows []statsMergedRequest) {
	used := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.ID != "" {
			used[row.ID] = true
		}
	}
	counts := make(map[string]int)
	for i := range rows {
		row := &rows[i]
		if row.ID != "" {
			continue
		}
		base := "otel:" + row.End
		for {
			counts[base]++
			id := base
			if n := counts[base]; n > 1 {
				id += "#" + strconv.Itoa(n)
			}
			if !used[id] {
				row.ID = id
				used[id] = true
				break
			}
		}
	}
}

func statsRequestTurn(r statsMergedRequest, sorted []proto.StatsTurn) int64 {
	at := r.Start
	if at == "" {
		at = r.End
	}
	when := sessionTime(at)
	i := sort.Search(len(sorted), func(i int) bool { return sessionTime(sorted[i].At).After(when) })
	if i == 0 {
		return 0
	}
	return sorted[i-1].N
}

// statsSessionPrice keeps the current segment distinct from the historical
// segment used to compute the individual request.
func statsSessionPrice(prices proto.StatsPrices, model string, now time.Time) (proto.StatsPrice, bool) {
	price, ok := prices.Lookup(model, now)
	price.From = ""
	return price, ok
}

func statsAddPrice(event *proto.StatsChangedParams, prices proto.StatsPrices, model string, now time.Time) {
	if model == "" {
		return
	}
	if _, present := event.Prices[model]; present {
		return
	}
	if price, ok := statsSessionPrice(prices, model, now); ok {
		if event.Prices == nil {
			event.Prices = make(map[string]proto.StatsPrice)
		}
		event.Prices[model] = price
	}
}
