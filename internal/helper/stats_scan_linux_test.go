package helper

import (
	"context"
	"fmt"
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
	if f := cursor.Files[rollout]; err != nil || f.Version != (codexAgent{}).StatsExtractVersion() || f.Offset != int64(len(data)) {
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

func TestStatsScanStagedRewritesKeepSession(t *testing.T) {
	home, dir := statsTestDirectory(t)
	ctx := t.Context()
	at := time.Date(2026, 11, 23, 10, 0, 5, 0, time.UTC)
	const parent = "ph-project-2"
	const agent = proto.AgentCodex
	seed := statsTestRow(agent, "copied", "original", at, 10)
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{seed}); err != nil {
		t.Fatal(err)
	}
	marked := fmt.Sprintf("%q", fmt.Sprintf(proto.SpawnPromptSource, parent))
	refresh := statsFixtureRequest(agent, "original", "refresh")
	data := statsFixtureUser(agent, marked) + statsFixtureRequest(agent, "original", "copied") +
		statsFixtureRequest(agent, "fork", "copied") + refresh + strings.Replace(refresh, `"input_tokens":10`, `"input_tokens":20`, 1)
	statsWriteFixture(t, path.Join(home, ".codex/sessions/2026/11/23/rollout-fixture.jsonl"), []byte(data))
	scanner := &statsScanner{ctx: ctx, serve: &serveState{cli: &cli{env: statsTestEnv(home)}}, dir: dir}
	if _, err := scanner.scan(); err != nil {
		t.Fatal(err)
	}
	rows, err := readStatsLedger(ctx, dir, statsRecords, at.Add(-time.Hour), at.Add(time.Hour), nil)
	if err != nil || len(rows) != 3 {
		t.Fatalf("ledger rows=%+v, err=%v", rows, err)
	}
	if r := rows[1]; r.ID != "copied" || r.Session != "original" || r.Origin != proto.StatsOriginDelegated || r.DelegatedBy != parent {
		t.Errorf("delegation backfill moved to another session: %+v", r)
	}
	if r := rows[2]; r.ID != "refresh" || r.Session != "original" || r.Input != 20 {
		t.Errorf("same-session rewrite did not retain the later row: %+v", r)
	}
}

func TestStatsScanBackfillsAccountAndOrigin(t *testing.T) {
	home, dir := statsTestDirectory(t)
	ctx := context.Background()
	const parent = "ph-project-2"
	digest := proto.ClaudeStatsAccount(statsFixtureAccount)
	claude := path.Join(home, ".claude/projects/project/claude-fixture.jsonl")
	codex := path.Join(home, ".codex/sessions/2026/11/23/rollout-fixture.jsonl")
	prompt := fmt.Sprintf("%q", fmt.Sprintf(proto.SpawnPromptSource, parent))
	claudeData := statsFixtureOwner + statsFixtureUser(proto.AgentClaude, prompt) +
		statsFixtureRequest(proto.AgentClaude, "claude-fixture", "needs-account") +
		statsFixtureRequest(proto.AgentClaude, "claude-fixture", "needs-origin") +
		statsFixtureRequest(proto.AgentClaude, "claude-fixture", "already-complete")
	codexData := statsFixtureUser(proto.AgentCodex, prompt) +
		statsFixtureRequest(proto.AgentCodex, "codex-fixture", "needs-origin") +
		statsFixtureRequest(proto.AgentCodex, "codex-fixture", "already-complete")
	statsWriteFixture(t, claude, []byte(claudeData))
	statsWriteFixture(t, codex, []byte(codexData))
	at := time.Date(2026, 11, 23, 10, 0, 5, 0, time.UTC)
	newRow := func(agent, session, id, account, origin string) proto.StatsLedgerLine {
		r := statsTestRow(agent, id, session, at, 10)
		r.Source, r.Account, r.Origin = "main", account, origin
		if origin != "" {
			r.DelegatedBy = parent
		}
		return r
	}
	seed := []proto.StatsLedgerLine{
		newRow(proto.AgentClaude, "claude-fixture", "needs-account", "", proto.StatsOriginDelegated),
		newRow(proto.AgentClaude, "claude-fixture", "needs-origin", digest, ""),
		newRow(proto.AgentClaude, "claude-fixture", "already-complete", digest, proto.StatsOriginDelegated),
		newRow(proto.AgentCodex, "codex-fixture", "needs-origin", "", ""),
		newRow(proto.AgentCodex, "codex-fixture", "already-complete", "", proto.StatsOriginDelegated),
	}
	if err := appendStatsLedger(ctx, dir, statsRecords, seed); err != nil {
		t.Fatal(err)
	}
	stale := statsScanCursor{Files: make(map[string]statsFileCursor)}
	for file, version := range map[string]int{claude: 0, codex: 1} {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		dev, ino := statsFileIdentity(info)
		stale.Files[file] = statsFileCursor{Device: dev, Inode: ino, Size: info.Size(), Version: version, statsExtractCursor: statsExtractCursor{Offset: info.Size()}}
	}
	cursorFile := path.Base(proto.StatsCursorFile)
	writeStaleCursor := func() {
		t.Helper()
		if err := dir.writeJSON(cursorFile, stale); err != nil {
			t.Fatal(err)
		}
	}
	newScanner := func() *statsScanner {
		return &statsScanner{ctx: ctx, serve: &serveState{cli: &cli{env: statsTestEnv(home)}}, dir: dir}
	}
	scan := func(scanner *statsScanner) []proto.StatsLedgerLine {
		t.Helper()
		if _, err := scanner.scan(); err != nil {
			t.Fatal(err)
		}
		rows, err := readStatsLedger(ctx, dir, statsRecords, at.Add(-time.Hour), at.Add(time.Hour), nil)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	writeStaleCursor()
	scanner := newScanner()
	rows := scan(scanner)
	if len(rows) != len(seed)+3 {
		t.Fatalf("backfilled rows=%+v", rows)
	}
	for _, r := range rows[len(seed):] {
		wantAccount := ""
		if r.Agent == proto.AgentClaude {
			wantAccount = digest
		}
		if r.ID == "already-complete" || r.Account != wantAccount || r.Origin != proto.StatsOriginDelegated || r.DelegatedBy != parent {
			t.Fatalf("backfilled row=%+v", r)
		}
	}
	cursor, err := readStatsCursor(dir)
	if err != nil || cursor.Files[claude].Version != 1 || cursor.Files[codex].Version != 2 ||
		cursor.Files[claude].Offset != int64(len(claudeData)) || cursor.Files[codex].Offset != int64(len(codexData)) {
		t.Fatalf("cursor=%+v, err=%v", cursor, err)
	}
	writeStaleCursor()
	scanner = newScanner()
	if got := len(scan(scanner)); got != len(rows) {
		t.Fatalf("reread after restart wrote more rows: %d, want %d", got, len(rows))
	}
	if got := len(scan(scanner)); got != len(rows) {
		t.Fatalf("idle scan wrote more rows: %d, want %d", got, len(rows))
	}
	statsWriteFixture(t, claude, []byte(claudeData+statsFixtureRequest(proto.AgentClaude, "claude-fixture", "appended")))
	more := scan(scanner)
	if len(more) != len(rows)+1 || more[len(rows)].ID != "appended" || more[len(rows)].Account != digest ||
		more[len(rows)].Origin != proto.StatsOriginDelegated || more[len(rows)].DelegatedBy != parent {
		t.Fatalf("rows after idle scan=%+v", more)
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
		{"missing account", written, row(func(r *proto.StatsLedgerLine) { r.Account = "abcdef0123456789" }), true},
		{"existing account", statsSeenRequest{session: "root", hasAccount: true}, row(func(r *proto.StatsLedgerLine) { r.Account = "abcdef0123456789" }), false},
		{"missing origin", written, row(func(r *proto.StatsLedgerLine) { r.Origin = proto.StatsOriginDelegated }), true},
		{"existing origin", statsSeenRequest{session: "root", hasOrigin: true}, row(func(r *proto.StatsLedgerLine) { r.Origin, r.DelegatedBy = proto.StatsOriginDelegated, "ph-project-2" }), false},
		{"another session", written, row(func(r *proto.StatsLedgerLine) { r.Session, r.Speed = "fork", "fast" }), false},
		{"another session with account and origin", written, row(func(r *proto.StatsLedgerLine) {
			r.Session, r.Account, r.Origin = "fork", "abcdef0123456789", proto.StatsOriginDelegated
		}), false},
	} {
		if got := tc.written.rewrites(tc.row); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
