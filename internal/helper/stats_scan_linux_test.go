package helper

import (
	"context"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const (
	statsFixtureRoot  = "01a1e4fb-0000-7000-8000-000000000001"
	statsFixtureChild = "01a1e4fe-0000-7000-8000-000000000002"
)

// statsCodexChildRollout is a subagent's rollout as Codex 0.170.0 writes it:
// its own session_meta, then a copy of its parent's, then its requests.
func statsCodexChildRollout() []byte {
	lines := []string{
		`{"type":"session_meta","timestamp":"2026-11-23T09:58:00Z","payload":{"id":"` + statsFixtureChild + `","cwd":"/synthetic/codex","source":{"subagent":{"thread_spawn":{"parent_thread_id":"` + statsFixtureRoot + `"}}},"parent_thread_id":"` + statsFixtureRoot + `"}}`,
		`{"type":"session_meta","timestamp":"2026-11-23T09:58:00Z","payload":{"id":"` + statsFixtureRoot + `","cwd":"/synthetic/codex","source":"cli"}}`,
		`{"type":"event_msg","timestamp":"2026-11-23T09:58:01Z","payload":{"type":"thread_settings_applied","thread_settings":{"service_tier":"priority"}}}`,
		`{"type":"token_usage_record","timestamp":"2026-11-23T09:58:05Z","payload":{"session_id":"` + statsFixtureRoot + `","response_id":"resp_child_a","usage":{"input_tokens":10,"output_tokens":5}}}`,
		`{"type":"token_usage_record","timestamp":"2026-11-23T09:58:09Z","payload":{"session_id":"` + statsFixtureRoot + `","response_id":"resp_child_b","usage":{"input_tokens":12,"output_tokens":6}}}`,
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func TestStatsExtractCodexSubagentKeepsFirstMeta(t *testing.T) {
	out, _ := statsExtractFixture(t, statsCodexChildRollout(), statsTranscript{Agent: proto.AgentCodex},
		statsExtractCursor{}, statsFixtureTime, statsFixtureTime, proto.MaxStatsScanFileBytes)
	if len(out.Requests) != 2 {
		t.Fatalf("requests=%+v", out.Requests)
	}
	for _, r := range out.Requests {
		if r.Source != "subagent" || r.Parent != statsFixtureRoot || r.Session != statsFixtureRoot || r.Speed != "fast" {
			t.Fatalf("subagent request=%+v", r)
		}
	}
}

func TestStatsScanRereadsUnderNewerRules(t *testing.T) {
	home, dir := statsTestDirectory(t)
	ctx := context.Background()
	rollout := path.Join(home, ".codex/sessions/2026/11/23/rollout-child.jsonl")
	data := statsCodexChildRollout()
	statsWriteFixture(t, rollout, data)

	// What a helper before Codex rules 1 wrote: no speed, the subagent's
	// requests as the main thread's. resp_child_b was already right.
	at := time.Date(2026, 11, 23, 9, 58, 5, 0, time.UTC)
	stale := statsTestRow(proto.AgentCodex, "resp_child_a", statsFixtureRoot, at, 10)
	stale.Parent, stale.Source, stale.Output = statsFixtureRoot, "main", 5
	right := statsTestRow(proto.AgentCodex, "resp_child_b", statsFixtureRoot, at.Add(4*time.Second), 12)
	right.Parent, right.Source, right.Speed, right.Output = statsFixtureRoot, "subagent", "fast", 6
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{stale, right}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(rollout)
	if err != nil {
		t.Fatal(err)
	}
	dev, ino := statsFileIdentity(info)
	read := statsFileCursor{Device: dev, Inode: ino, Size: info.Size(), statsExtractCursor: statsExtractCursor{Offset: info.Size()}}
	if err := dir.writeJSON(path.Base(proto.StatsCursorFile), statsScanCursor{Files: map[string]statsFileCursor{rollout: read}}); err != nil {
		t.Fatal(err)
	}

	scanner := &statsScanner{ctx: ctx, serve: &serveState{cli: &cli{env: statsTestEnv(home)}}, dir: dir, compact: make(chan struct{}, 1)}
	from, to := at.Add(-time.Hour), at.Add(time.Hour)
	rows := func() []proto.StatsLedgerLine {
		t.Helper()
		if _, err := scanner.scan(); err != nil {
			t.Fatal(err)
		}
		rows, err := readStatsLedger(ctx, dir, statsRecords, from, to, nil)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if raw := rows(); len(raw) != 3 || raw[2].ID != stale.ID {
		t.Fatalf("only the stale row is written again: %+v", raw)
	}
	cursor, err := readStatsCursor(dir)
	if f := cursor.Files[rollout]; err != nil || f.Version != statsExtractVersions[proto.AgentCodex] || f.Offset != int64(len(data)) {
		t.Fatalf("cursor=%+v, err=%v", f, err)
	}
	merged, err := readMergedStatsLedger(ctx, dir, from, to, &statsReadBudget{Left: proto.MaxStatsSummaryReadBytes})
	if err != nil || len(merged) != 2 {
		t.Fatalf("merged=%+v, err=%v", merged, err)
	}
	for _, r := range merged {
		if r.Speed != "fast" || r.Source != "subagent" || r.Parent != statsFixtureRoot {
			t.Fatalf("merged request=%+v", r)
		}
	}
	if raw := rows(); len(raw) != 3 {
		t.Fatalf("a file read under the current rules is not read again: %+v", raw)
	}
}

// Without cursor.json the files are read as new ones: the rows that repair the
// written ones are written all the same.
func TestStatsScanRepairsWithoutCursor(t *testing.T) {
	home, dir := statsTestDirectory(t)
	ctx := context.Background()
	statsWriteFixture(t, path.Join(home, ".codex/sessions/2026/11/23/rollout-child.jsonl"), statsCodexChildRollout())
	at := time.Date(2026, 11, 23, 9, 58, 5, 0, time.UTC)
	stale := statsTestRow(proto.AgentCodex, "resp_child_a", statsFixtureRoot, at, 10)
	stale.Parent, stale.Source = statsFixtureRoot, "main"
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{stale}); err != nil {
		t.Fatal(err)
	}
	scanner := &statsScanner{ctx: ctx, serve: &serveState{cli: &cli{env: statsTestEnv(home)}}, dir: dir, compact: make(chan struct{}, 1)}
	if _, err := scanner.scan(); err != nil {
		t.Fatal(err)
	}
	merged, err := readMergedStatsLedger(ctx, dir, at.Add(-time.Hour), at.Add(time.Hour), &statsReadBudget{Left: proto.MaxStatsSummaryReadBytes})
	if err != nil || len(merged) != 2 || merged[0].ID != stale.ID || merged[0].Speed != "fast" || merged[0].Source != "subagent" {
		t.Fatalf("merged=%+v, err=%v", merged, err)
	}
}

func TestStatsSeenRewrites(t *testing.T) {
	written := statsSeenRequest{session: "root", source: "main"}
	row := func(edit func(*proto.StatsLedgerLine)) proto.StatsLedgerLine {
		r := proto.StatsLedgerLine{Session: "root", StatsRequestData: proto.StatsRequestData{Source: "main"}}
		edit(&r)
		return r
	}
	for _, tc := range []struct {
		name    string
		written statsSeenRequest
		row     proto.StatsLedgerLine
		want    bool
	}{
		{"the same", written, row(func(*proto.StatsLedgerLine) {}), false},
		{"speed read now", written, row(func(r *proto.StatsLedgerLine) { r.Speed = "fast" }), true},
		{"another speed", statsSeenRequest{session: "root", source: "main", speed: "fast"}, row(func(r *proto.StatsLedgerLine) { r.Speed = "ultrafast" }), false},
		{"subagent labelled main", statsSeenRequest{session: "root", source: "main", parent: "root"},
			row(func(r *proto.StatsLedgerLine) { r.Source, r.Parent = "subagent", "root" }), true},
		{"the main thread's own row", written, row(func(r *proto.StatsLedgerLine) { r.Source, r.Parent = "subagent", "root" }), false},
		{"turn TTFT", written, row(func(r *proto.StatsLedgerLine) { r.TTFTKind = proto.StatsTTFTTurn }), true},
		{"another session", written, row(func(r *proto.StatsLedgerLine) { r.Session, r.Speed = "fork", "fast" }), false},
	} {
		if got := tc.written.rewrites(tc.row); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
