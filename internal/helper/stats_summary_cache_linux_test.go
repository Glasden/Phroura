package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"phroura/internal/proto"
)

func TestStatsSummaryIncrementalMatchesFullRead(t *testing.T) {
	ctx := t.Context()
	at := time.Date(2026, 10, 31, 23, 59, 59, 500_000_000, time.UTC)
	from, to := at.Add(-time.Minute), at.Add(time.Minute)
	original := statsTestRow(proto.AgentClaude, "req_one", "fixture", at, 10)
	original.Model = "claude-fixture"
	original.Iterations = []proto.StatsIteration{{Model: original.Model, Input: 10}}
	codex := statsTestRow(proto.AgentCodex, "resp_record", "codex-fixture", at, 22)
	s, home, dir, _ := statsSummaryFixture(t, []proto.StatsLedgerLine{original, codex})
	statsTestPrices(t, home)
	q := &s.statsSummaries
	table := q.loadPrices(home)
	uncachedPrices, _ := loadStatsPrices(home)
	file := path.Join(home, proto.StatsDir, statsMonthName(statsRecords, at))
	key := statsSummaryMonthKey{statsMonthStart(at), statsRecords}

	appendRows := func(kind statsLedgerKind, rows ...proto.StatsLedgerLine) {
		t.Helper()
		if err := appendStatsLedger(ctx, dir, kind, rows); err != nil {
			t.Fatal(err)
		}
	}
	requireRead := func(label string) ([]statsMergedRequest, []statsRowPrice) {
		t.Helper()
		got, prices, _, err := q.readLedger(ctx, dir, from, to, 0, table)
		if err != nil {
			t.Fatalf("%s: incremental read: %v", label, err)
		}
		want, err := readMergedStatsLedger(ctx, dir, from, to, nil)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: incremental and full read differ: got %d rows, want %d rows, err %v", label, len(got), len(want), err)
		}
		for i := range want {
			if p := priceStatsTotal(&want[i], uncachedPrices); !reflect.DeepEqual(prices[i], p) {
				t.Fatalf("%s: price differs for row %d", label, i)
			}
		}
		return got, prices
	}
	requireInodes := func(before, after statsSummaryMonth) {
		t.Helper()
		if before.raw.id != after.raw.id {
			t.Fatal("fixture switched the raw inode")
		}
	}

	_, initialPrices := requireRead("cold")
	before := q.ledger.months[key]
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	originalSize := info.Size()
	row := original
	row.ID, row.Input, row.End = "req_second", 20, sessionStamp(at.Add(-time.Second))
	appendRows(statsRecords, row)
	_, nextPrices := requireRead("records append")
	after := q.ledger.months[key]
	requireInodes(before, after)
	if before.offset >= after.offset || &before.rows[0].Iterations[0] != &after.rows[0].Iterations[0] ||
		initialPrices[0].cost.Cost != nextPrices[1].cost.Cost {
		t.Fatal("record append did not retain the existing row's price and advance its offset")
	}
	row.Input = 30
	appendRows(statsRecords, row)
	got, _ := requireRead("record replacement")
	if len(got) != 3 || got[0].Input != 30 {
		t.Fatal("later row did not replace the same request")
	}

	telemetry := original
	telemetry.Input++
	appendRows(statsOTel, telemetry)
	requireRead("new OTel file")
	telemetry.Input++
	appendRows(statsOTel, telemetry)
	requireRead("grown OTel file")
	telemetry.End = sessionStamp(at.Add(time.Second))
	telemetry.Account = "0123456789abcdef"
	// This failure arrives in the neighbouring month and attaches to the
	// successful request. The Codex usage match also spans the month boundary.
	failed := original
	failed.Error, failed.Input, failed.End = &proto.StatsLedgerError{Status: 429}, 0, sessionStamp(at.Add(2*time.Second))
	failed.Iterations = nil
	usage := codex
	usage.ID, usage.End = "", sessionStamp(at.Add(750*time.Millisecond))
	appendRows(statsOTel, telemetry, failed, usage)
	got, _ = requireRead("OTel append across month boundary")
	var sawAttempt, sawCodexMatch bool
	for _, merged := range got {
		if merged.ID == original.ID {
			sawAttempt = merged.Account == telemetry.Account && merged.Mismatched && len(merged.Attempts) == 1
		}
		if merged.ID == codex.ID {
			sawCodexMatch = merged.From == proto.StatsFromBoth && merged.End == usage.End
		}
	}
	if !sawAttempt || !sawCodexMatch {
		t.Fatal("cross-month merge lost an OTel attempt or Codex match")
	}

	if err := os.Truncate(file, originalSize); err != nil {
		t.Fatal(err)
	}
	requireRead("truncated raw file")
	if q.ledger.months[key].offset != originalSize || len(q.ledger.months[key].rows) != 2 {
		t.Fatal("truncation retained removed rows")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := strings.Replace(string(data), `"input":10`, `"input":90`, 1)
	if rewritten == string(data) || len(rewritten) != len(data) {
		t.Fatal("fixture did not rewrite the prefix in place")
	}
	if err := os.WriteFile(file, []byte(rewritten), 0600); err != nil {
		t.Fatal(err)
	}
	appendRows(statsRecords, row)
	got, _ = requireRead("grown file with changed prefix")
	for _, merged := range got {
		if merged.ID == original.ID && merged.Input != 90 {
			t.Fatal("digest mismatch retained the old prefix")
		}
	}
	before = q.ledger.months[key]
	if err := compactStatsMonth(ctx, dir, path.Base(file)); err != nil {
		t.Fatal(err)
	}
	requireRead("compacted archive")
	after = q.ledger.months[key]
	if before.raw.id == after.raw.id || after.archive.id == (statsLedgerFileID{}) {
		t.Fatal("archive generation was not cached")
	}
	late := row
	late.ID = "req_late"
	appendRows(statsRecords, late)
	requireRead("new late raw suffix")
	late.ID = "req_later"
	appendRows(statsRecords, late)
	requireRead("grown late raw suffix")

	// The next range includes one extra month. Its October data starts at
	// the same decoded slice even though it needs a different merge.
	cachedRows := q.ledger.months[key].rows
	to = to.AddDate(0, 1, 0)
	december := late
	december.ID, december.End = "req_december", sessionStamp(to.Add(-time.Second))
	appendRows(statsRecords, december)
	requireRead("new month in the requested span")
	if &cachedRows[0] != &q.ledger.months[key].rows[0] {
		t.Fatal("widening the span decoded an unchanged month again")
	}
}

func TestStatsSummaryKeepsPartialLineForNextAppend(t *testing.T) {
	row := statsTestRow(proto.AgentClaude, "req_one", "fixture", statsFixtureTime, 1)
	s, home, _, p := statsSummaryFixture(t, []proto.StatsLedgerLine{row})
	requireStatsSummary(t, s, p)
	key := statsSummaryMonthKey{statsMonthStart(statsFixtureTime), statsRecords}
	offset := s.statsSummaries.ledger.months[key].offset
	file := path.Join(home, proto.StatsDir, statsMonthName(statsRecords, statsFixtureTime))
	row.ID = "req_two"
	data, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	cut := len(data) / 2
	statsAppendRecord(t, file, data[:cut])
	if got := requireStatsSummary(t, s, p); got.Rows[0].Requests != 1 || s.statsSummaries.ledger.months[key].offset != offset {
		t.Fatal("an incomplete line advanced the committed offset")
	}
	statsAppendRecord(t, file, append(data[cut:], '\n'))
	if got := requireStatsSummary(t, s, p); got.Rows[0].Requests != 2 || s.statsSummaries.ledger.months[key].offset <= offset {
		t.Fatal("the finalized line was not read from its start")
	}
}

type statsSummaryCancelDuringRead struct {
	context.Context
	remaining int
	cancel    context.CancelFunc
}

func (c *statsSummaryCancelDuringRead) Err() error {
	c.remaining--
	if c.remaining == 0 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestStatsSummaryCanceledReadKeepsMonthOffsets(t *testing.T) {
	ctx := t.Context()
	row := statsTestRow(proto.AgentClaude, "req_one", "fixture", statsFixtureTime, 1)
	s, _, dir, p := statsSummaryFixture(t, []proto.StatsLedgerLine{row})
	q := &s.statsSummaries
	requireStatsSummary(t, s, p)
	previous := q.ledger
	key := statsSummaryMonthKey{statsMonthStart(statsFixtureTime), statsRecords}
	offset := previous.months[key].offset
	var rows []proto.StatsLedgerLine
	for i := range 300 {
		row.ID = fmt.Sprintf("req_append_%d", i)
		rows = append(rows, row)
	}
	if err := appendStatsLedger(ctx, dir, statsRecords, rows); err != nil {
		t.Fatal(err)
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	// The first file has 300 appended lines. Cancel after entering its tail
	// loop, which checks the context before each line.
	midway := &statsSummaryCancelDuringRead{Context: child, remaining: 100, cancel: cancel}
	_, _, _, err := q.readLedger(midway, dir, sessionTime(p.From), sessionTime(p.To), 0, statsSummaryBuiltin)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-read cancellation: %v", err)
	}
	if q.ledger != previous || q.ledger.months[key].offset != offset || len(q.ledger.months[key].rows) != 1 {
		t.Fatal("canceled read published a partial snapshot")
	}
	retried := requireStatsSummary(t, s, p)
	if retried.Rows[0].Requests != 301 || q.ledger.months[key].offset <= offset {
		t.Fatal("retry omitted the canceled read's tail")
	}
}

func TestStatsSummaryMaxAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		row := statsTestRow(proto.AgentClaude, "req_one", "fixture", statsFixtureTime, 1)
		s, home, dir, p := statsSummaryFixture(t, []proto.StatsLedgerLine{row})
		if got := requireStatsSummary(t, s, p); got.Rows[0].Requests != 1 {
			t.Fatal("missing initial row")
		}
		file := path.Join(home, proto.StatsDir, statsMonthName(statsRecords, statsFixtureTime))
		// The raw file cannot be opened while its mode is invalid. The fresh
		// maxAge path must still return its rows and newly written coverage.
		if err := os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		if err := appendStatsCoverage(t.Context(), dir, statsFixtureTime, true); err != nil {
			t.Fatal(err)
		}
		p.MaxAge = new(1000)
		time.Sleep(750 * time.Millisecond)
		if got := requireStatsSummary(t, s, p); got.Rows[0].Requests != 1 || len(got.Gaps) != 2 {
			t.Fatal("maxAge did not reuse the merge with fresh coverage")
		}
		time.Sleep(250 * time.Millisecond)
		if _, err := s.readStatsSummary(t.Context(), p); err == nil {
			t.Fatal("maxAge hit extended its own freshness or skipped expiry")
		}
		if err := os.Chmod(file, 0600); err != nil {
			t.Fatal(err)
		}
		appendOne := func(id string) {
			t.Helper()
			row.ID = id
			if err := appendStatsLedger(t.Context(), dir, statsRecords, []proto.StatsLedgerLine{row}); err != nil {
				t.Fatal(err)
			}
		}
		appendOne("req_two")
		if got := requireStatsSummary(t, s, p); got.Rows[0].Requests != 2 {
			t.Fatal("expired month span was not refreshed")
		}
		appendOne("req_three")
		if got := requireStatsSummary(t, s, p); got.Rows[0].Requests != 2 {
			t.Fatal("fresh cached span unexpectedly read appended rows")
		}
		p.MaxAge = nil
		if got := requireStatsSummary(t, s, p); got.Rows[0].Requests != 3 {
			t.Fatal("omitted maxAge should check the raw file")
		}
		appendOne("req_four")
		p.MaxAge = new(0)
		if got := requireStatsSummary(t, s, p); got.Rows[0].Requests != 4 {
			t.Fatal("zero maxAge should check the raw file")
		}
	})
}

func TestStatsSummaryCacheTrimsOldMonths(t *testing.T) {
	old := statsMonthStart(statsFixtureTime.AddDate(0, -1, 0))
	recent := old.AddDate(0, 1, 0)
	end := recent.AddDate(0, 1, 0)
	oldSpan, recentSpan := statsSummarySpan{old, end}, statsSummarySpan{recent, end}
	oldKey, recentKey := statsSummaryMonthKey{old, statsRecords}, statsSummaryMonthKey{recent, statsRecords}
	otelKey := statsSummaryMonthKey{old, statsOTel}
	var row statsSummaryMonth
	cache := statsSummaryLedger{
		months: map[statsSummaryMonthKey]statsSummaryMonth{
			oldKey:    {rows: make([]proto.StatsLedgerLine, 1)},
			otelKey:   row,
			recentKey: {rows: make([]proto.StatsLedgerLine, maxStatsSummaryCachedRows)},
		},
		merged: map[statsSummarySpan]*statsSummaryMerged{oldSpan: {}, recentSpan: {}},
	}
	cache.trim(recentSpan)
	if len(cache.months) != 1 || len(cache.months[recentKey].rows) != maxStatsSummaryCachedRows ||
		len(cache.merged) != 1 || cache.merged[recentSpan] == nil {
		t.Fatal("trim did not evict both old sources and their merged span")
	}
}

// TestStatsSummaryCacheTrimKeepsTheSpanRead checks that trimming evicts
// what the span just read does not use before its months, even newer ones:
// otherwise every query on an older range would read its months again.
func TestStatsSummaryCacheTrimKeepsTheSpanRead(t *testing.T) {
	old := statsMonthStart(statsFixtureTime.AddDate(0, -2, 0))
	newer := old.AddDate(0, 2, 0)
	read, other := statsSummarySpan{old, old.AddDate(0, 1, 0)}, statsSummarySpan{newer, newer.AddDate(0, 1, 0)}
	oldKey, newerKey := statsSummaryMonthKey{old, statsRecords}, statsSummaryMonthKey{newer, statsRecords}
	now := time.Now()
	cache := statsSummaryLedger{
		months: map[statsSummaryMonthKey]statsSummaryMonth{
			oldKey:   {rows: make([]proto.StatsLedgerLine, 1)},
			newerKey: {rows: make([]proto.StatsLedgerLine, maxStatsSummaryCachedRows)},
		},
		merged: map[statsSummarySpan]*statsSummaryMerged{
			read:  {usedAt: now.Add(-time.Hour), rows: make([]statsMergedRequest, maxStatsSummaryMergedRows)},
			other: {usedAt: now, rows: make([]statsMergedRequest, 1)},
		},
	}
	cache.trim(read)
	if len(cache.months) != 1 || len(cache.months[oldKey].rows) != 1 || len(cache.merged) != 1 || cache.merged[read] == nil {
		t.Fatalf("trim kept months %v and spans %v, not the span read", slices.Collect(maps.Keys(cache.months)), slices.Collect(maps.Keys(cache.merged)))
	}
}

func TestStatsSummaryCachedPricingMatchesPerRowTotals(t *testing.T) {
	ctx := t.Context()
	at := statsFixtureTime
	makeRow := func(id, model string, input int64) proto.StatsLedgerLine {
		row := statsTestRow(proto.AgentClaude, id, "fixture", at, input)
		row.Model, row.CWD = model, "/project"
		at = at.Add(time.Millisecond)
		return row
	}
	priced := makeRow("req_priced", "claude-fixture", 5)
	priced.CacheRead, priced.CacheWrite1h, priced.Output = 1, 2, 3
	priced.Origin, priced.DelegatedBy = proto.StatsOriginDelegated, "ph-fixture-2"
	zero := makeRow("req_zero", "claude-fixture", 0)
	unpriced := makeRow("req_unpriced", "unknown-fixture", 20)
	failed := makeRow("req_failed", "claude-fixture", 0)
	failed.Error = &proto.StatsLedgerError{Status: 429}
	iterations := makeRow("req_iterations", "claude-fixture", 2)
	iterations.Speed, iterations.Source, iterations.Session, iterations.Parent = "fast", "subagent", "child", "fixture"
	iterations.Iterations = []proto.StatsIteration{
		{Model: "claude-fixture", CacheRead: 1},
		{Model: "claude-fixture", Input: 2, Output: 3},
	}
	s, home, dir, p := statsSummaryFixture(t, []proto.StatsLedgerLine{priced, zero, unpriced, failed, iterations})
	statsTestPrices(t, home)
	otel := priced
	otel.Input, otel.Account = 6, "0123456789abcdef"
	if err := appendStatsLedger(ctx, dir, statsOTel, []proto.StatsLedgerLine{otel}); err != nil {
		t.Fatal(err)
	}
	if err := appendStatsCoverage(ctx, dir, statsFixtureTime, true); err != nil {
		t.Fatal(err)
	}
	scannedAt := sessionStamp(statsFixtureTime)
	if err := dir.writeJSON(path.Base(proto.StatsCursorFile), statsScanCursor{ScannedAt: scannedAt}); err != nil {
		t.Fatal(err)
	}
	p.By = []string{proto.StatsByDay, proto.StatsByOrigin, proto.StatsByModel}
	p.UTCOffset = 480
	bySession := p
	bySession.By, bySession.Order, bySession.Limit, bySession.Offset = []string{proto.StatsBySession}, proto.StatsOrderCost, new(20), new(0)
	byProject := p
	byProject.By = []string{proto.StatsByProject, proto.StatsByAccount}
	byProject.Projects, byProject.Filter = []string{"/project"}, map[string]string{proto.StatsByOrigin: proto.StatsOriginDelegated}
	total := p
	total.By = nil

	from, to := sessionTime(p.From), sessionTime(p.To)
	rows, err := readMergedStatsLedger(ctx, dir, from, to, nil)
	if err != nil {
		t.Fatal(err)
	}
	gaps, err := readStatsGaps(ctx, dir, from, to, nil)
	if err != nil {
		t.Fatal(err)
	}
	compare := func() int64 {
		t.Helper()
		prices, bad := loadStatsPrices(home)
		var amount int64
		for _, params := range []proto.StatsSummaryParams{total, p, bySession, byProject} {
			got := requireStatsSummary(t, s, params)
			want := proto.StatsSummaryResult{
				Gaps: gaps, ScannedAt: scannedAt, PriceFileError: bad,
				Roots: statsSummaryRoots(s.cli.env, home, nil, params.Filter[proto.StatsByAgent]),
			}
			targets, err := groupStatsSummary(ctx, rows, params, func(t *proto.StatsTotals, _ int, row *statsMergedRequest) *proto.Error {
				_, err := addStatsTotal(t, *row, prices)
				return err
			}, &want)
			if err != nil {
				t.Fatal(err)
			}
			s.statsSummaries.fillTitles(ctx, want.Roots, targets, want.Rows)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("cached summary and per-row summary differ for groups %v", params.By)
			}
			if len(params.By) == 0 && got.Rows[0].Cost != nil {
				amount = *got.Rows[0].Cost
			}
		}
		return amount
	}
	first := compare()
	pricesFile := path.Join(home, proto.StatsPricesFile)
	data, err := os.ReadFile(pricesFile)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(pricesFile)
	if err != nil {
		t.Fatal(err)
	}
	replacement := pricesFile + ".replacement"
	updated := strings.Replace(string(data), `"input":2`, `"input":8`, 1)
	statsWriteFixture(t, replacement, []byte(updated))
	if err := os.Chtimes(replacement, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, pricesFile); err != nil {
		t.Fatal(err)
	}
	// A fresh ledger should still use the changed prices file. Its mtime and
	// size are unchanged, so this also exercises the prices file identity.
	total.MaxAge = new(60000)
	if second := compare(); second <= first || first == 0 {
		t.Fatalf("prices replacement did not increase totals: before %d, after %d", first, second)
	}
}

func TestStatsSummaryScannedAtCache(t *testing.T) {
	s, home, dir, p := statsSummaryFixture(t, nil)
	name := path.Base(proto.StatsCursorFile)
	file := path.Join(home, proto.StatsCursorFile)
	first := sessionStamp(statsFixtureTime)
	second := sessionStamp(statsFixtureTime.Add(time.Second))
	write := func(at string) {
		t.Helper()
		if err := dir.writeJSON(name, statsScanCursor{ScannedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	write(first)
	if got := requireStatsSummary(t, s, p).ScannedAt; got != first {
		t.Fatal("initial cursor was not read")
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(data), first, second, 1)
	if err := os.WriteFile(file, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := requireStatsSummary(t, s, p).ScannedAt; got != first {
		t.Fatal("unchanged cursor stamp did not reuse the cached value")
	}
	write(second)
	if got := requireStatsSummary(t, s, p).ScannedAt; got != second {
		t.Fatal("replaced cursor did not refresh scannedAt")
	}
	write("invalid")
	if got := requireStatsSummary(t, s, p).ScannedAt; got != "" {
		t.Fatal("invalid cursor exposed a scan time")
	}
}

// TestStatsSummaryMergedRowsFitWhatTheyKeep checks that a merge whose OTel
// rows fold into their records keeps no room for the rows it folded: the
// cache's bounds count the rows kept.
func TestStatsSummaryMergedRowsFitWhatTheyKeep(t *testing.T) {
	var records, otel []proto.StatsLedgerLine
	for i := range 64 {
		row := statsTestRow(proto.AgentClaude, fmt.Sprintf("req_%d", i), "fixture", statsFixtureTime.Add(time.Duration(i)*time.Second), 1)
		records = append(records, row)
		otel = append(otel, row)
	}
	month := statsMonthStart(statsFixtureTime)
	span := statsSummarySpan{month, month.AddDate(0, 1, 0)}
	cache := statsSummaryLedger{months: map[statsSummaryMonthKey]statsSummaryMonth{
		{month, statsRecords}: {rows: records},
		{month, statsOTel}:    {rows: otel},
	}}
	rows := cache.merge(span)
	if len(rows) != len(records) || cap(rows) > len(rows)+len(rows)/8 {
		t.Fatalf("merged %d rows into an array of %d", len(rows), cap(rows))
	}
}
