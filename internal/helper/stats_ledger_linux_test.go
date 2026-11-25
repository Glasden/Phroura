package helper

import (
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"testing"
	"time"

	"phroura/internal/proto"
)

func statsTestEnv(home string) Env {
	return Env{Getuid: os.Getuid, Getenv: func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	}, Now: func() time.Time { return statsFixtureTime }}
}

func statsTestDirectory(t *testing.T) (string, *statsDirectory) {
	t.Helper()
	home := t.TempDir()
	c := &cli{env: statsTestEnv(home)}
	dir, err := c.openStatsDir(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	return home, dir
}

func statsTestRow(agent, id, session string, at time.Time, input int64) proto.StatsLedgerLine {
	return proto.StatsLedgerLine{Agent: agent, Session: session, StatsRequestData: proto.StatsRequestData{
		ID: id, End: statsStamp(at, time.Millisecond), StatsTokenCounts: proto.StatsTokenCounts{Input: input},
	}}
}

func TestStatsLedgerArchiveAndCoverage(t *testing.T) {
	home, dir := statsTestDirectory(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 31, 23, 55, 0, 0, time.UTC)
	row := statsTestRow(proto.AgentClaude, "req_fixture", "fixture", at, 12)
	bad := row
	bad.End = "invalid"
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{bad}); err == nil {
		t.Fatal("accepted an invalid row")
	}
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{row}); err != nil {
		t.Fatal(err)
	}
	base := path.Join(home, proto.StatsDir, "records-2026-10.jsonl")
	for name, want := range map[string]os.FileMode{path.Dir(base): 0700, base: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("permissions on %s: %v", path.Base(name), err)
		}
	}
	if err := compactStatsMonths(ctx, dir, statsFixtureTime); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatalf("raw file after archive: %v", err)
	}
	if info, err := os.Stat(base + ".gz"); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("archive mode: %v", err)
	}
	late := statsTestRow(proto.AgentClaude, "req_late", "fixture", at.Add(2*time.Minute), 15)
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{late}); err != nil {
		t.Fatal(err)
	}
	for pass := 0; pass < 2; pass++ {
		rows, err := readStatsLedger(ctx, dir, statsRecords, at, at.Add(time.Hour), nil)
		if err != nil || !reflect.DeepEqual(rows, []proto.StatsLedgerLine{row, late}) {
			t.Fatalf("pass %d: rows=%+v, err=%v", pass, rows, err)
		}
		if err := compactStatsMonths(ctx, dir, statsFixtureTime); err != nil {
			t.Fatal(err)
		}
	}
	_, err := readStatsLedger(ctx, dir, statsRecords, at, at.Add(time.Hour), &statsReadBudget{Left: 4})
	if !errors.Is(err, errStatsReadLimit) {
		t.Fatalf("read budget: %v", err)
	}
	for _, mark := range []struct {
		elapsed time.Duration
		up      bool
	}{
		{0, true}, {5 * time.Minute, true}, {7 * time.Minute, false}, {9 * time.Minute, true},
	} {
		if err := appendStatsCoverage(ctx, dir, at.Add(mark.elapsed), mark.up); err != nil {
			t.Fatal(err)
		}
	}
	gaps, err := readStatsGaps(ctx, dir, at.Add(-time.Minute), at.Add(20*time.Minute), nil)
	want := []proto.StatsGap{
		{From: "2026-10-31T23:54:00Z", To: "2026-10-31T23:55:00Z"},
		{From: "2026-11-01T00:02:00Z", To: "2026-11-01T00:04:00Z"},
		{From: "2026-11-01T00:10:00Z", To: "2026-11-01T00:15:00Z"},
	}
	if err != nil || !reflect.DeepEqual(gaps, want) {
		t.Fatalf("gaps=%+v, err=%v", gaps, err)
	}
}

func TestStatsSummaryReadBudgetIncludesArchivedPrefix(t *testing.T) {
	home, dir := statsTestDirectory(t)
	ctx := context.Background()
	at := statsFixtureTime.AddDate(0, -1, 0)
	row := statsTestRow(proto.AgentClaude, "req_fixture", "fixture", at, 12)
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{row}); err != nil {
		t.Fatal(err)
	}
	month := statsMonthName(statsRecords, at)
	name := path.Join(home, proto.StatsDir, month)
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the original inode so both generations model a crash after
	// publishing the gzip and before unlinking the raw file.
	backup := name + ".before"
	if err := os.Link(name, backup); err != nil {
		t.Fatal(err)
	}
	if err := compactStatsMonth(ctx, dir, month); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, name); err != nil {
		t.Fatal(err)
	}
	total := 2 * info.Size()
	for _, left := range []int64{info.Size() - 1, total - 1} {
		_, err := readMergedStatsLedger(ctx, dir, at, at.Add(time.Second), &statsReadBudget{Left: left})
		if !errors.Is(err, errStatsReadLimit) {
			t.Fatalf("budget %d did not reject archive recovery: %v", left, err)
		}
	}
	budget := &statsReadBudget{Left: total}
	rows, err := readMergedStatsLedger(ctx, dir, at, at.Add(time.Second), budget)
	if err != nil || len(rows) != 1 || rows[0].ID != row.ID || budget.Left != 0 {
		t.Fatalf("exact recovery budget: rows=%+v, left=%d, err=%v", rows, budget.Left, err)
	}
}

func TestStatsMerge(t *testing.T) {
	at := statsFixtureTime
	record := statsTestRow(proto.AgentClaude, "req_fixture", "fixture", at, 20)
	record.Model, record.Source, record.CWD = "test-model", "main", "/synthetic/project"
	record.TTFT, record.TTFTKind = 380, proto.StatsTTFTDerived
	duplicate := record
	duplicate.Input = 42
	failure := statsTestRow(proto.AgentClaude, record.ID, record.Session, at.Add(-time.Second), 0)
	failure.Error, failure.Attempt, failure.DurationMs = &proto.StatsLedgerError{Status: 429}, 1, 210
	failureOld := failure
	failureOld.DurationMs = 15
	orphan := failure
	orphan.ID, orphan.Attempt = "req_orphan", 2
	noID := orphan
	noID.ID = ""
	telemetry := statsTestRow(proto.AgentClaude, record.ID, record.Session, at.Add(100*time.Millisecond), 43)
	telemetry.Start, telemetry.TTFT, telemetry.TTFTKind = statsStamp(at.Add(-2*time.Second), time.Millisecond), 440, proto.StatsTTFTMeasured
	telemetry.Account, telemetry.AgentCost, telemetry.Attempt, telemetry.Effort = "0123456789abcdef", 23, 2, "high"
	telemetryOld := telemetry
	telemetryOld.AgentCost = 3
	compact := statsTestRow(proto.AgentClaude, "req_compact", "fixture", at.Add(time.Minute), 15)
	compact.Source = "compact"
	codex := statsTestRow(proto.AgentCodex, "resp_fixture", "codex-fixture", at, 4)
	codex.CacheRead, codex.Output, codex.Speed = 7, 3, "fast"
	codexOTel := codex
	codexOTel.ID, codexOTel.End = "", statsStamp(at.Add(time.Second), time.Millisecond)
	codexOTel.TTFT, codexOTel.TTFTKind = 3, proto.StatsTTFTMeasured
	side := codexOTel
	side.CacheRead--
	side.Speed = ""
	codexOTel.Speed = "ultrafast"
	merged := mergeStatsLedger([]statsExtractedRequest{{StatsLedgerLine: record}, {StatsLedgerLine: duplicate, Subagent: "fixture-child"}, {StatsLedgerLine: codex}},
		[]proto.StatsLedgerLine{telemetryOld, failureOld, failure, orphan, noID, telemetry, compact, codexOTel, side})
	if len(merged) != 6 {
		t.Fatalf("merged=%+v", merged)
	}
	for _, row := range merged {
		switch row.ID {
		case record.ID:
			if row.End != telemetry.End || row.Start != telemetry.Start || row.TTFT != 440 || row.Input != 42 ||
				row.From != proto.StatsFromBoth || !row.Mismatched || row.CWD != record.CWD || row.Subagent != "fixture-child" ||
				row.AgentCost != 23 || row.Account != telemetry.Account || row.Attempt != 2 || row.Effort != "high" ||
				len(row.Attempts) != 1 || row.Attempts[0].DurationMs != 210 || row.Attempts[0].Status != 429 {
				t.Fatalf("Claude match=%+v", row)
			}
		case codex.ID:
			if row.From != proto.StatsFromBoth || row.End != codexOTel.End || row.Mismatched || row.TTFT != 3 || row.Speed != "fast" {
				t.Fatalf("Codex match=%+v", row)
			}
		case orphan.ID:
			if row.Error == nil || row.From != proto.StatsFromOTel {
				t.Fatalf("orphan failure=%+v", row)
			}
		case compact.ID:
			if row.Source != "compact" || row.From != proto.StatsFromOTel {
				t.Fatalf("compact=%+v", row)
			}
		case "":
			if row.Agent == proto.AgentCodex && row.Source != "side" || row.Agent == proto.AgentClaude && row.Error == nil {
				t.Fatalf("unmatched=%+v", row)
			}
		}
	}
}

func TestStatsMergeRecordOriginAndAccount(t *testing.T) {
	at := statsFixtureTime
	record := statsTestRow(proto.AgentClaude, "req_fixture", "fixture", at, 1)
	record.Account, record.Origin, record.DelegatedBy = "0123456789abcdef", proto.StatsOriginDelegated, "ph-fixture-1"
	otel := statsTestRow(record.Agent, record.ID, record.Session, at, 1)
	otel.Origin, otel.DelegatedBy = proto.StatsOriginDelegated, "ph-wrong-1"
	for _, test := range []struct{ otel, account string }{
		{"", record.Account},
		{"1234567890abcdef", "1234567890abcdef"},
	} {
		otel.Account = test.otel
		rows := mergeStatsLedger([]statsExtractedRequest{{StatsLedgerLine: record}}, []proto.StatsLedgerLine{otel})
		if len(rows) != 1 || rows[0].From != proto.StatsFromBoth || rows[0].Account != test.account ||
			rows[0].Origin != record.Origin || rows[0].DelegatedBy != record.DelegatedBy {
			t.Fatalf("wrong merged metadata for OTel account %q: %+v", test.otel, rows)
		}
	}
	record.Origin, record.DelegatedBy = "", ""
	rows := mergeStatsLedger([]statsExtractedRequest{{StatsLedgerLine: record}}, []proto.StatsLedgerLine{otel})
	if len(rows) != 1 || rows[0].Origin != "" || rows[0].DelegatedBy != "" {
		t.Fatalf("merged request used OTel delegation metadata: %+v", rows)
	}
	rows = mergeStatsLedger(nil, []proto.StatsLedgerLine{otel})
	if len(rows) != 1 || rows[0].Origin != "" || rows[0].DelegatedBy != "" {
		t.Fatalf("OTel-only request carried delegation metadata: %+v", rows)
	}
}

func TestStatsMergeClaudeOTelNormalSpeed(t *testing.T) {
	if statsClaudeOTelSpeed("normal") != "standard" || statsClaudeOTelSpeed("fast") != "fast" || statsClaudeOTelSpeed("Bad") != "" {
		t.Fatal("Claude OTel speeds")
	}
	// A side request only OTel saw, received before the receiver mapped
	// "normal": it is priced at the standard rate.
	side := statsTestRow(proto.AgentClaude, "req_side", "fixture", statsFixtureTime, 10)
	side.Source, side.Speed, side.Model = "compact", "normal", "claude-fixture"
	merged := mergeStatsLedger(nil, []proto.StatsLedgerLine{side})
	if len(merged) != 1 || merged[0].Speed != "standard" {
		t.Fatalf("merged=%+v", merged)
	}
	price := 1.0
	prices := proto.StatsPrices{Models: map[string][]proto.StatsPrice{"claude-fixture": {{From: "2024-01-01",
		StatsTokenPrice: proto.StatsTokenPrice{Input: &price, Output: &price}, Source: "https://example.invalid", CopiedAt: "2026-11-24"}}}}
	cost, err := prices.Cost(merged[0].StatsRequestData, false)
	if err != nil || cost.Cost == nil || cost.Unpriced != 0 {
		t.Fatalf("cost=%+v, err=%v", cost, err)
	}
}

func TestStatsMergeRange(t *testing.T) {
	_, dir := statsTestDirectory(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	record := statsTestRow(proto.AgentCodex, "resp_crossing", "cutoff", at.Add(-time.Millisecond), 2)
	otel := record
	otel.ID, otel.End = "", statsStamp(at.Add(time.Millisecond), time.Millisecond)
	otel.Speed = "ultrafast"
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{record}); err != nil {
		t.Fatal(err)
	}
	if err := appendStatsLedger(ctx, dir, statsOTel, []proto.StatsLedgerLine{otel}); err != nil {
		t.Fatal(err)
	}
	rows, err := readMergedStatsLedger(ctx, dir, at, at.Add(time.Minute), nil)
	if err != nil || len(rows) != 1 || rows[0].ID != record.ID || rows[0].From != proto.StatsFromBoth || rows[0].Speed != "ultrafast" {
		t.Fatalf("range rows=%+v, err=%v", rows, err)
	}
}

func TestStatsPrices(t *testing.T) {
	home, _ := statsTestDirectory(t)
	if table, bad := loadStatsPrices(home); bad || !reflect.DeepEqual(table, statsBuiltinPrices) {
		t.Fatalf("missing file: models=%v, bad=%v", table.Models, bad)
	}
	file := path.Join(home, proto.StatsPricesFile)
	data := []byte(`{"models":{"synthetic":[{"from":"2026-11-01","input":2,"output":4,"ultrafast":6,"source":"test fixture","copiedAt":"2026-11-23"}]}}`)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	table, bad := loadStatsPrices(home)
	price, ok := table.Lookup("synthetic", statsFixtureTime)
	if bad || !ok || price.Input == nil || *price.Input != 2 || price.Ultrafast == nil || *price.Ultrafast != 6 {
		t.Fatalf("valid override=%+v, bad=%v", price, bad)
	}
	if err := os.WriteFile(file, append(data, 'x'), 0600); err != nil {
		t.Fatal(err)
	}
	if table, bad := loadStatsPrices(home); !bad || !reflect.DeepEqual(table, statsBuiltinPrices) {
		t.Fatalf("invalid file: models=%v, bad=%v", table.Models, bad)
	}
}

func TestStatsLedgerTail(t *testing.T) {
	_, dir := statsTestDirectory(t)
	ctx := context.Background()
	at := statsFixtureTime.AddDate(0, -1, 0)
	one := statsTestRow(proto.AgentClaude, "req_first", "fixture", at, 2)
	two := statsTestRow(proto.AgentClaude, "req_second", "fixture", at, 5)
	three := statsTestRow(proto.AgentClaude, "req_third", "fixture", at, 7)
	cursor := statsLedgerCursor{}
	check := func(want []proto.StatsLedgerLine, shouldReset bool) {
		t.Helper()
		rows, next, reset, err := readStatsLedgerTail(ctx, dir, statsOTel, at, cursor, nil, nil)
		if err != nil || reset != shouldReset || !reflect.DeepEqual(rows, want) {
			t.Fatalf("rows=%+v, reset=%v, err=%v", rows, reset, err)
		}
		cursor = next
	}
	write := func(r proto.StatsLedgerLine) {
		t.Helper()
		if err := appendStatsLedger(ctx, dir, statsOTel, []proto.StatsLedgerLine{r}); err != nil {
			t.Fatal(err)
		}
	}
	write(one)
	check([]proto.StatsLedgerLine{one}, false)
	check(nil, false)
	write(two)
	check([]proto.StatsLedgerLine{two}, false)
	if err := compactStatsMonths(ctx, dir, statsFixtureTime); err != nil {
		t.Fatal(err)
	}
	check([]proto.StatsLedgerLine{one, two}, true)
	write(three)
	check([]proto.StatsLedgerLine{three}, false)
}

// readStatsLedger reads validated, unmerged rows whose ends are in [from,to).
// A query may extend the range before merging to match across its boundaries.
func readStatsLedger(ctx context.Context, dir *statsDirectory, kind statsLedgerKind, from, to time.Time, budget *statsReadBudget) ([]proto.StatsLedgerLine, error) {
	var rows []proto.StatsLedgerLine
	for month := statsMonthStart(from); from.Before(to) && month.Before(to); month = month.AddDate(0, 1, 0) {
		err := visitStatsMonth(ctx, dir, statsMonthName(kind, month), budget, func(line []byte) {
			if row, ok := decodeStatsLedgerRow(line); ok {
				at := sessionTime(row.End)
				if !at.Before(from) && at.Before(to) {
					rows = append(rows, row)
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// readMergedStatsLedger provides a full-read reference for summary tests.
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
	first, last := statsMergedSlice(merged, from, to)
	return merged[first:last], nil
}
