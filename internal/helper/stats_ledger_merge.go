package helper

import (
	"context"
	"slices"
	"sort"
	"time"

	"phroura/internal/proto"
)

type statsRequestKey struct{ Agent, ID string }

func statsKey(row proto.StatsLedgerLine) statsRequestKey {
	return statsRequestKey{row.Agent, row.ID}
}

type statsMergedRequest struct {
	statsExtractedRequest
	From       string
	Attempts   []proto.StatsAttempt
	Mismatched bool
}

type statsOTelSpeedNormalizer interface {
	NormalizeStatsOTelSpeed(speed string) string
}

const statsCodexMatchWindow = time.Second

// mergeStatsLedger retains the record-only display metadata, counts a token
// mismatch once per request, and returns chronological results. Inputs are in
// file order within each source so later entries can replace earlier entries.
func mergeStatsLedger(records []statsExtractedRequest, otel []proto.StatsLedgerLine) []statsMergedRequest {
	rows := make([]statsMergedRequest, 0, len(records)+len(otel))
	byID := make(map[statsRequestKey]int)
	for _, record := range records {
		row := statsMergedRequest{statsExtractedRequest: record, From: proto.StatsFromRecord}
		key := statsKey(record.StatsLedgerLine)
		if i, ok := byID[key]; ok && record.ID != "" {
			rows[i] = row
			continue
		}
		if record.ID != "" {
			byID[key] = len(rows)
		}
		rows = append(rows, row)
	}
	codex := make(map[statsCodexMatchKey][]statsCodexCandidate)
	for i, row := range rows {
		if statsOTelMatchesUsage(row.Agent) {
			key := statsCodexKey(row.StatsLedgerLine)
			codex[key] = append(codex[key], statsCodexCandidate{i, sessionTime(row.End)})
		}
	}
	for _, indexes := range codex {
		sort.SliceStable(indexes, func(i, j int) bool {
			return indexes[i].end.Before(indexes[j].end)
		})
	}
	last := make(map[statsRequestKey]int)
	for i, row := range otel {
		if row.Error == nil && row.ID != "" {
			last[statsKey(row)] = i
		}
	}
	type failureKey struct {
		request statsRequestKey
		attempt int64
		end     string
	}
	failureIndexes := make(map[failureKey]int)
	failures := make([]proto.StatsLedgerLine, 0)
	for i, row := range otel {
		// Delegation metadata comes only from records (§6.35).
		row.Origin, row.DelegatedBy = "", ""
		if normalizer, ok := lookupAdapter(row.Agent).(statsOTelSpeedNormalizer); ok {
			// Rows received before the receiver mapped it still say "normal".
			row.Speed = normalizer.NormalizeStatsOTelSpeed(row.Speed)
		}
		key := statsKey(row)
		if row.Error != nil {
			fk := failureKey{request: key, attempt: row.Attempt}
			if row.Attempt == 0 {
				fk.end = row.End
			}
			if index, ok := failureIndexes[fk]; ok && row.ID != "" {
				failures[index] = row
				continue
			}
			if row.ID != "" {
				failureIndexes[fk] = len(failures)
			}
			failures = append(failures, row)
			continue
		}
		if row.ID != "" && last[key] != i {
			continue
		}
		index, ok := byID[key]
		if row.ID == "" && statsOTelMatchesUsage(row.Agent) {
			index = matchStatsCodex(rows, codex[statsCodexKey(row)], row)
			ok = index >= 0
			if !ok {
				row.Source = "side"
			}
		}
		if ok {
			rows[index].addOTel(row)
		} else {
			if row.ID != "" {
				byID[key] = len(rows)
			}
			rows = append(rows, statsMergedRequest{statsExtractedRequest: statsExtractedRequest{StatsLedgerLine: row}, From: proto.StatsFromOTel})
		}
	}

	sort.SliceStable(failures, func(i, j int) bool { return sessionTime(failures[i].End).Before(sessionTime(failures[j].End)) })
	// Handle the latest orphan failure for an ID first. Earlier failures
	// with that ID then become its attempts.
	for i := len(failures) - 1; i >= 0; i-- {
		failure := failures[i]
		key := statsKey(failure)
		if index, ok := byID[key]; ok && failure.ID != "" {
			r := &rows[index]
			if len(r.Attempts) < proto.MaxStatsAttempts {
				r.Attempts = append(r.Attempts, proto.StatsAttempt{End: failure.End, DurationMs: failure.DurationMs, Status: failure.Error.Status})
			}
			if r.Error != nil && r.From == proto.StatsFromRecord {
				r.From = proto.StatsFromBoth
			}
		} else {
			if failure.ID != "" {
				byID[key] = len(rows)
			}
			rows = append(rows, statsMergedRequest{statsExtractedRequest: statsExtractedRequest{StatsLedgerLine: failure}, From: proto.StatsFromOTel})
		}
	}
	for i := range rows {
		a := rows[i].Attempts
		for left, right := 0, len(a)-1; left < right; left, right = left+1, right-1 {
			a[left], a[right] = a[right], a[left]
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return sessionTime(rows[i].End).Before(sessionTime(rows[j].End)) })
	return rows
}

func statsOTelMatchesUsage(agent string) bool {
	spec, ok := proto.LookupAgent(agent)
	return ok && spec.StatsOTel && !spec.StatsOTelIDs
}

type statsCodexMatchKey struct {
	session                  string
	input, cacheRead, output int64
}

func statsCodexKey(row proto.StatsLedgerLine) statsCodexMatchKey {
	return statsCodexMatchKey{row.Session, row.Input, row.CacheRead, row.Output}
}

type statsCodexCandidate struct {
	index int
	end   time.Time
}

func matchStatsCodex(rows []statsMergedRequest, indexes []statsCodexCandidate, otel proto.StatsLedgerLine) int {
	at := sessionTime(otel.End)
	start := sort.Search(len(indexes), func(i int) bool {
		return !indexes[i].end.Before(at.Add(-statsCodexMatchWindow))
	})
	best, distance := -1, statsCodexMatchWindow+1
	for _, candidate := range indexes[start:] {
		d := candidate.end.Sub(at)
		if d > statsCodexMatchWindow {
			break
		}
		if rows[candidate.index].From != proto.StatsFromRecord {
			continue
		}
		if d < 0 {
			d = -d
		}
		if d < distance {
			best, distance = candidate.index, d
		}
	}
	return best
}

func (r *statsMergedRequest) addOTel(otel proto.StatsLedgerLine) {
	r.From = proto.StatsFromBoth
	r.Mismatched = statsTokenMismatch(r.StatsTokenCounts, otel.StatsTokenCounts)
	if otel.Start != "" {
		r.Start, r.DurationMs = otel.Start, 0
	}
	r.End = otel.End
	if otel.TTFTKind == proto.StatsTTFTMeasured {
		r.TTFT, r.TTFTKind = otel.TTFT, otel.TTFTKind
	}
	r.AgentCost, r.Attempt = otel.AgentCost, otel.Attempt
	// Origin and DelegatedBy come from the record. Older records may also
	// lack Account, and an OTel row with an account takes precedence.
	if otel.Account != "" {
		r.Account = otel.Account
	}
	if r.Source == "" {
		r.Source = otel.Source
	}
	if r.Model == "" {
		r.Model = otel.Model
	}
	if r.Effort == "" {
		r.Effort = otel.Effort
	}
	if r.Speed == "" {
		r.Speed = otel.Speed
	}
}

func statsTokenMismatch(record, otel proto.StatsTokenCounts) bool {
	a := [...]int64{record.Input, record.CacheRead, record.CacheWrite5m, record.CacheWrite1h, record.CacheWrite, record.Output, record.Reasoning, record.WebSearch}
	b := [...]int64{otel.Input, otel.CacheRead, otel.CacheWrite5m, otel.CacheWrite1h, otel.CacheWrite, otel.Output, otel.Reasoning, otel.WebSearch}
	for i, n := range a {
		if n != 0 && b[i] != 0 && n != b[i] {
			return true
		}
	}
	return false
}

// readMergedStatsLedger is the range query for stats.summary.
func readMergedStatsLedger(ctx context.Context, dir *statsDirectory, from, to time.Time, budget *statsReadBudget) ([]statsMergedRequest, error) {
	// A Codex match can cross the range boundary or UTC month boundary.
	if !from.Before(to) {
		return nil, nil
	}
	start, end := statsMergedLedgerRange(from, to)
	rows, err := readStatsLedger(ctx, dir, statsRecords, start, end, budget)
	if err != nil {
		return nil, err
	}
	otel, err := readStatsLedger(ctx, dir, statsOTel, start, end, budget)
	if err != nil {
		return nil, err
	}
	records := make([]statsExtractedRequest, len(rows))
	for i, row := range rows {
		records[i].StatsLedgerLine = row
	}
	merged := mergeStatsLedger(records, otel)
	result := merged[:0]
	for _, row := range merged {
		at := sessionTime(row.End)
		if !at.Before(from) && at.Before(to) {
			result = append(result, row)
		}
	}
	// Narrow queries can discard most of the months used for matching.
	// Keep those discarded rows out of the range's cached backing array.
	if len(result) < cap(merged)/2 {
		return slices.Clone(result), nil
	}
	clear(merged[len(result):])
	return result, nil
}

func statsMergedLedgerRange(from, to time.Time) (start, end time.Time) {
	return statsMonthStart(from.Add(-statsCodexMatchWindow)),
		statsMonthStart(to.Add(statsCodexMatchWindow-time.Nanosecond)).AddDate(0, 1, 0)
}
