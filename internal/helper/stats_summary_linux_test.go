package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
	"phroura/internal/version"
)

func TestStatsSummaryGroupsGapsAndPrices(t *testing.T) {
	home, dir := statsTestDirectory(t)
	statsTestPrices(t, home)
	ctx := context.Background()
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	start, end := day.Add(-10*time.Minute), day.Add(10*time.Minute)
	params := proto.StatsSummaryParams{From: start.Format(time.RFC3339), To: end.Format(time.RFC3339)}
	priced := statsTestRow(proto.AgentClaude, "req_priced", "fixture", day.Add(-3*time.Minute), 10)
	priced.Model, priced.CWD, priced.Source, priced.CacheRead, priced.Output = "claude-fixture", "/synthetic/project", "main", 4, 2
	unknown := statsTestRow(proto.AgentCodex, "resp_unpriced", "fixture", day.Add(3*time.Minute), 3)
	unknown.Model, unknown.CacheRead, unknown.Output, unknown.Reasoning = "unpriced-fixture", 12, 2, 1
	failure := statsTestRow(proto.AgentClaude, "req_failure", "fixture", day.Add(-time.Minute), 0)
	failure.Model, failure.Error = "claude-fixture", &proto.StatsLedgerError{Status: 429}
	excluded := statsTestRow(proto.AgentClaude, "req_exclude", "fixture", end, 50)
	included := statsTestRow(proto.AgentClaude, "req_at_start", "fixture", start, 0)
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{priced, unknown, failure, excluded, included}); err != nil {
		t.Fatal(err)
	}
	otel := priced
	otel.Input, otel.Account = 11, "0123456789abcdef"
	if err := appendStatsLedger(ctx, dir, statsOTel, []proto.StatsLedgerLine{otel}); err != nil {
		t.Fatal(err)
	}
	if err := compactStatsMonths(ctx, dir, statsFixtureTime); err != nil {
		t.Fatal(err)
	}
	for _, m := range []struct {
		at time.Time
		up bool
	}{
		{day.Add(-5 * time.Minute), true}, {day, false}, {day.Add(4 * time.Minute), true},
	} {
		if err := appendStatsCoverage(ctx, dir, m.at, m.up); err != nil {
			t.Fatal(err)
		}
	}
	scannedAt := statsFixtureTime.Format(time.RFC3339)
	if err := dir.writeJSON(path.Base(proto.StatsCursorFile), statsScanCursor{ScannedAt: scannedAt}); err != nil {
		t.Fatal(err)
	}
	peer := newServePeer(t, statsTestEnv(home))
	peer.hello(t)
	run := func(p proto.StatsSummaryParams) proto.StatsSummaryResult {
		t.Helper()
		var result proto.StatsSummaryResult
		if err := peer.call(proto.MethodStatsSummary, p, &result); err != nil {
			t.Fatal(err)
		}
		if err := result.Validate(); err != nil {
			t.Fatal(err)
		}
		return result
	}
	total := run(params)
	if len(total.Rows) != 1 || len(total.Rows[0].Key) != 0 || len(total.Gaps) != 2 || total.ScannedAt != scannedAt ||
		total.Mismatched != 1 || total.PriceFileError {
		t.Fatalf("summary=%+v", total)
	}
	row := total.Rows[0]
	if row.Requests != 3 || row.Failed != 1 || row.Input != 13 || row.CacheRead != 16 || row.Output != 4 ||
		row.Reasoning != 1 || row.Unpriced != 17 || row.Cost == nil || *row.Cost != 30 ||
		row.NoCacheCost == nil || *row.NoCacheCost != 36 ||
		total.Gaps[0] != (proto.StatsGap{From: "2026-10-31T23:50:00Z", To: "2026-10-31T23:55:00Z"}) ||
		total.Gaps[1] != (proto.StatsGap{From: "2026-11-01T00:00:00Z", To: "2026-11-01T00:04:00Z"}) {
		t.Fatalf("summary accounting=%+v, gaps=%+v", row, total.Gaps)
	}
	grouped := params
	grouped.By = []string{proto.StatsByDay, proto.StatsByAccount, proto.StatsByCWD}
	grouped.UTCOffset = 480
	result := run(grouped)
	if len(result.Rows) != 2 || result.Rows[0].Key[proto.StatsByDay] != "2026-11-01" ||
		result.Rows[0].Key[proto.StatsByAccount] != "" || result.Rows[0].Key[proto.StatsByCWD] != "" ||
		result.Rows[0].Cost != nil || result.Rows[0].Requests != 2 || result.Rows[0].Failed != 1 ||
		result.Rows[1].Key[proto.StatsByAccount] != otel.Account || result.Rows[1].Key[proto.StatsByCWD] != priced.CWD {
		t.Fatalf("rows=%+v", result.Rows)
	}
	statsWriteFixture(t, path.Join(home, proto.StatsPricesFile), []byte("{"))
	badPrice := run(params)
	if !badPrice.PriceFileError || badPrice.Rows[0].Cost != nil || badPrice.Rows[0].Unpriced != 33 {
		t.Fatalf("bad price result=%+v", badPrice)
	}
}

func TestStatsSummaryEmptyInvalidAndTooLarge(t *testing.T) {
	home := t.TempDir()
	peer := newServePeer(t, statsTestEnv(home))
	peer.hello(t)
	p := proto.StatsSummaryParams{From: "2026-11-01T00:00:00Z", To: "2026-12-01T00:00:00Z"}
	var empty proto.StatsSummaryResult
	if err := peer.call(proto.MethodStatsSummary, p, &empty); err != nil || empty.Validate() != nil || len(empty.Rows) != 1 ||
		len(empty.Gaps) != 1 || empty.Gaps[0] != (proto.StatsGap{From: p.From, To: p.To}) || empty.ScannedAt != "" {
		t.Fatalf("empty summary=%+v, err=%v", empty, err)
	}
	for _, invalid := range []proto.StatsSummaryParams{
		{From: p.To, To: p.From},
		{From: "bad date", To: p.To},
		{From: "2020-01-01T00:00:00Z", To: p.To},
		{From: p.From, To: p.To, By: []string{proto.StatsByDay, proto.StatsByMonth}},
		{From: p.From, To: p.To, By: []string{proto.StatsByModel, proto.StatsByModel}},
		{From: p.From, To: p.To, By: []string{"unsupported"}},
		{From: p.From, To: p.To, By: []string{proto.StatsByProject}},
		{From: p.From, To: p.To, By: []string{proto.StatsBySession}, Projects: []string{"/fixture"}},
		{From: p.From, To: p.To, Limit: new(5)},
		{From: p.From, To: p.To, Offset: new(0)},
		{From: p.From, To: p.To, By: []string{proto.StatsByDay}, Order: proto.StatsOrderCost},
		{From: p.From, To: p.To, UTCOffset: 841},
	} {
		requireCode(t, peer.call(proto.MethodStatsSummary, invalid, nil), proto.CodeInvalidParams)
	}
	c := &cli{env: statsTestEnv(home)}
	dir, err := c.openStatsDir(true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	var rows []proto.StatsLedgerLine
	for i := range proto.MaxStatsSummaryRows + 1 {
		row := statsTestRow(proto.AgentClaude, fmt.Sprintf("req_%d", i), "fixture", statsFixtureTime, 1)
		row.CWD = fmt.Sprintf("/synthetic/dir-%d", i)
		rows = append(rows, row)
	}
	if err := appendStatsLedger(context.Background(), dir, statsRecords, rows); err != nil {
		t.Fatal(err)
	}
	p.By = []string{proto.StatsByCWD}
	requireCode(t, peer.call(proto.MethodStatsSummary, p, nil), proto.CodeTooLarge)
	p.Order, p.Limit, p.Offset = proto.StatsOrderRequests, new(1), new(proto.MaxStatsSummaryRows)
	requireCode(t, peer.call(proto.MethodStatsSummary, p, nil), proto.CodeTooLarge)
	_, err = readMergedStatsLedger(context.Background(), dir, sessionTime(p.From), sessionTime(p.To), &statsReadBudget{Left: 10})
	if !errors.Is(err, errStatsReadLimit) {
		t.Fatalf("shared read budget: %v", err)
	}
	requireCode(t, statsSummaryReadError(err), proto.CodeTooLarge)
}

func TestStatsSummaryQueueAndScan(t *testing.T) {
	home, dir := statsTestDirectory(t)
	cursorTime := statsFixtureTime.Add(-time.Minute).Format(time.RFC3339)
	if err := dir.writeJSON(path.Base(proto.StatsCursorFile), statsScanCursor{ScannedAt: cursorTime}); err != nil {
		t.Fatal(err)
	}
	env := statsTestEnv(home)
	cli := &cli{env: env}
	socket, err := cli.openStandinSocket(path.Base(proto.StatsSocketFile), path.Base(proto.StatsTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	defer socket.close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan int, 2)
	release := make(chan struct{})
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for i := 0; i < 2; i++ {
			nc, err := socket.listener.AcceptUnix()
			if err != nil {
				return
			}
			go func(i int) {
				conn := proto.NewConn(nc, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, r *proto.Request) (any, error) {
					if r.Method == proto.MethodHello {
						return proto.StatsHelloResult{Helper: version.Version, Protocol: proto.Version}, nil
					}
					started <- i
					if i == 0 {
						select {
						case <-release:
						case <-ctx.Done():
							return nil, proto.ErrClosed
						}
					}
					return proto.StatsScanResult{ScannedAt: statsFixtureTime.Format(time.RFC3339)}, nil
				}})
				stop := context.AfterFunc(ctx, func() { conn.Close() })
				defer stop()
				_ = conn.Run()
			}(i)
		}
	}()
	defer func() {
		socket.listener.Close()
		<-acceptDone
	}()
	peer := newServePeer(t, env)
	peer.hello(t)
	params := proto.StatsSummaryParams{From: "2026-11-01T00:00:00Z", To: "2026-12-01T00:00:00Z"}
	var skipped proto.StatsSummaryResult
	noScan := params
	noScan.Scan = new(false)
	fastSkip, stopSkip := context.WithTimeout(peer.ctx, 2*time.Second)
	defer stopSkip()
	if err := peer.conn.Call(fastSkip, proto.MethodStatsSummary, noScan, &skipped); err != nil || skipped.ScannedAt != cursorTime {
		t.Fatalf("scan:false returned scannedAt %q, err %v", skipped.ScannedAt, err)
	}
	select {
	case <-started:
		t.Fatal("scan:false requested a scan")
	default:
	}
	call := func() <-chan error {
		done := make(chan error, 1)
		go func() {
			var got proto.StatsSummaryResult
			if err := peer.call(proto.MethodStatsSummary, params, &got); err != nil {
				done <- err
			} else if got.ScannedAt != statsFixtureTime.Format(time.RFC3339) {
				done <- fmt.Errorf("scan timestamp missing")
			} else {
				done <- nil
			}
		}()
		return done
	}
	a := call()
	select {
	case i := <-started:
		if i != 0 {
			t.Fatal("unexpected first scan")
		}
	case <-peer.ctx.Done():
		t.Fatal("first summary did not call stats.scan")
	}
	b := call()
	fast, stop := context.WithTimeout(peer.ctx, 500*time.Millisecond)
	defer stop()
	requireCode(t, peer.conn.Call(fast, proto.MethodStatsUnsubscribe, proto.StatsUnsubscribeParams{SubscriptionID: "st_missing"}, nil), proto.CodeNotFound)
	select {
	case <-started:
		t.Fatal("second scan started before the first summary finished")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for _, done := range []<-chan error{a, b} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-peer.ctx.Done():
			t.Fatal("summary did not reply")
		}
	}
}

func TestStatsSummaryQueueLimit(t *testing.T) {
	// Hold the queue in the state it has while the worker is reading the ledger.
	s := &serveState{statsSummaries: statsSummaryQueue{running: true}}
	p := proto.StatsSummaryParams{From: "2026-11-01T00:00:00Z", To: "2026-12-01T00:00:00Z"}
	const limit = 16
	for i := range limit {
		if _, err := s.statsSummary(t.Context(), &proto.Request{}, p); err != nil {
			t.Fatalf("request %d rejected before the queue filled: %v", i+1, err)
		}
	}
	_, err := s.statsSummary(t.Context(), &proto.Request{}, p)
	if pe := requireCode(t, err, proto.CodeRateLimited); pe.Message != "too many stats.summary requests queued" {
		t.Errorf("unexpected error message: %q", pe.Message)
	}
	if got := len(s.statsSummaries.pending); got != limit {
		t.Errorf("queued %d requests, want %d", got, limit)
	}
}

func statsSummaryFixture(t *testing.T, rows []proto.StatsLedgerLine) (*serveState, string, *statsDirectory, proto.StatsSummaryParams) {
	t.Helper()
	home, dir := statsTestDirectory(t)
	if err := appendStatsLedger(t.Context(), dir, statsRecords, rows); err != nil {
		t.Fatal(err)
	}
	s := &serveState{cli: &cli{env: statsTestEnv(home)}}
	t.Cleanup(s.statsSummaries.clearLedger)
	return s, home, dir, proto.StatsSummaryParams{
		From: sessionStamp(statsFixtureTime.Add(-time.Hour)), To: sessionStamp(statsFixtureTime.Add(time.Hour)), Scan: new(false),
	}
}

func requireStatsSummary(t *testing.T, s *serveState, p proto.StatsSummaryParams) proto.StatsSummaryResult {
	t.Helper()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	result, err := s.readStatsSummary(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := result.Validate(); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestStatsSummarySessionOriginAndProject(t *testing.T) {
	row := func(i int, session, source, cwd string) proto.StatsLedgerLine {
		r := statsTestRow(proto.AgentClaude, fmt.Sprintf("req_%d", i), session, statsFixtureTime.Add(time.Duration(i)*time.Second), 1)
		r.Source, r.CWD, r.Model = source, cwd, "other-model"
		return r
	}
	start := row(1, "parent", "main", "")
	firstCWD := row(2, "parent", "main", "/a/b/nested")
	child := row(3, "child", "subagent", "/somewhere")
	child.Parent, child.Model, child.Account = "parent", "filtered-model", "1234567890abcdef"
	side := row(4, "parent", "compact", "/a/bc")
	side.Model, side.Account = child.Model, child.Account
	delegated := row(5, "parent", "exec", "/somewhere")
	delegated.Origin, delegated.DelegatedBy = proto.StatsOriginDelegated, "ph-first-1"
	last := row(6, "parent", "main", "")
	last.Origin, last.DelegatedBy = proto.StatsOriginDelegated, "ph-last-1"
	directSDK := row(7, "direct", "sdk", "/a/bc")
	directExec := row(8, "direct", "exec", "/a")
	plainSide := row(9, "plain", "compact", "/outside")
	plainChild := row(10, "child-alone", "subagent", "/another")
	failed := row(11, "child-alone", "subagent", "")
	failed.Input, failed.Error = 0, &proto.StatsLedgerError{Status: 429}
	s, _, _, p := statsSummaryFixture(t, []proto.StatsLedgerLine{
		last, side, start, delegated, child, firstCWD, directSDK, directExec, plainSide, plainChild, failed,
	})
	p.By = []string{proto.StatsByOrigin, proto.StatsByProject}
	p.Projects = []string{"/a", "/a/b"}
	got := requireStatsSummary(t, s, p)
	type wantGroup struct {
		origin, project  string
		requests, failed int64
		first, last      string
	}
	want := []wantGroup{
		{proto.StatsOriginDelegated, "/a/b", 6, 0, start.End, last.End},
		{proto.StatsOriginDirect, "/a", 2, 0, directSDK.End, directExec.End},
		{proto.StatsOriginSide, "", 1, 0, plainSide.End, plainSide.End},
		{proto.StatsOriginSubagent, "", 1, 1, plainChild.End, failed.End},
	}
	if len(got.Rows) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got.Rows), len(want))
	}
	for i, r := range got.Rows {
		w := want[i]
		if r.Key[proto.StatsByOrigin] != w.origin || r.Key[proto.StatsByProject] != w.project ||
			r.Sessions != 1 || r.Requests != w.requests || r.Failed != w.failed || r.First != w.first || r.Last != w.last {
			t.Errorf("row %d = %+v, want %+v", i, r, w)
		}
	}
	total := requireStatsSummary(t, s, proto.StatsSummaryParams{From: p.From, To: p.To, Scan: p.Scan}).Rows[0]
	if total.Sessions != 4 || total.First != start.End || total.Last != failed.End {
		t.Errorf("wrong total metadata: %+v", total)
	}
	p.By = []string{proto.StatsBySession}
	p.Filter = map[string]string{
		proto.StatsByOrigin: proto.StatsOriginDelegated, proto.StatsByAgent: proto.AgentClaude,
		proto.StatsByProject: "/a/b", proto.StatsByModel: child.Model, proto.StatsByAccount: child.Account, proto.StatsBySession: "parent",
	}
	got = requireStatsSummary(t, s, p)
	if len(got.Rows) != 1 {
		t.Fatalf("filtered rows=%+v", got.Rows)
	}
	r := got.Rows[0]
	if r.Key[proto.StatsBySession] != "parent" || r.Sessions != 1 || r.Requests != 2 ||
		r.First != child.End || r.Last != side.End || r.Session.CWD != firstCWD.CWD || r.Session.DelegatedBy != delegated.DelegatedBy {
		t.Errorf("filtered row=%+v, session=%+v", r, r.Session)
	}
	p.Filter[proto.StatsByModel] = firstCWD.Model
	if r := requireStatsSummary(t, s, p); len(r.Rows) != 0 {
		t.Errorf("nonmatching model passed other filters: %+v", r.Rows)
	}
}

func TestStatsSummaryEmptySourceIsDirect(t *testing.T) {
	main := statsTestRow(proto.AgentAgy, "agy-main:1", "agy-main", statsFixtureTime, 1)
	side := statsTestRow(proto.AgentAgy, "agy-side:1", "agy-side", statsFixtureTime, 2)
	side.Source = "compact"
	s, _, _, p := statsSummaryFixture(t, []proto.StatsLedgerLine{main, side})
	p.By = []string{proto.StatsByOrigin}
	p.Filter = map[string]string{proto.StatsByOrigin: proto.StatsOriginDirect}
	got := requireStatsSummary(t, s, p)
	if len(got.Rows) != 1 || got.Rows[0].Key[proto.StatsByOrigin] != proto.StatsOriginDirect || got.Rows[0].Input != main.Input {
		t.Fatalf("empty-source main request did not match direct: %+v", got.Rows)
	}
}

func TestStatsSummaryOrderAndPage(t *testing.T) {
	var rows []proto.StatsLedgerLine
	add := func(session, model string, requests int, counts proto.StatsTokenCounts) {
		for i := range requests {
			r := statsTestRow(proto.AgentClaude, fmt.Sprintf("req_%s-%d", session, i), session, statsFixtureTime, 0)
			r.Source, r.Model, r.StatsTokenCounts = "main", model, counts
			rows = append(rows, r)
		}
	}
	add("expensive", "claude-fixture", 1, proto.StatsTokenCounts{Input: 10})
	add("bursty", "claude-fixture", 3, proto.StatsTokenCounts{CacheRead: 5})
	add("unknown", "unpriced-fixture", 2, proto.StatsTokenCounts{Output: 32, Reasoning: 32})
	add("another", "unpriced-fixture", 1, proto.StatsTokenCounts{Output: 80})
	add("cached", "claude-fixture", 1, proto.StatsTokenCounts{CacheRead: 1})
	add("zero", "claude-fixture", 1, proto.StatsTokenCounts{})
	s, home, _, p := statsSummaryFixture(t, rows)
	statsTestPrices(t, home)
	p.By = []string{proto.StatsBySession}
	sessions := func(result proto.StatsSummaryResult) []string {
		var ids []string
		for _, r := range result.Rows {
			ids = append(ids, r.Key[proto.StatsBySession])
		}
		return ids
	}
	for _, test := range []struct {
		order string
		ids   []string
	}{
		{"", []string{"another", "bursty", "cached", "expensive", "unknown", "zero"}},
		{proto.StatsOrderCost, []string{"expensive", "bursty", "cached", "zero", "another", "unknown"}},
		{proto.StatsOrderTokens, []string{"another", "unknown", "bursty", "expensive", "cached", "zero"}},
		{proto.StatsOrderRequests, []string{"bursty", "unknown", "another", "cached", "expensive", "zero"}},
	} {
		p.Order = test.order
		got := requireStatsSummary(t, s, p)
		if got.Total != nil || !slices.Equal(sessions(got), test.ids) {
			t.Errorf("%q: got %v, want %v", p.Order, sessions(got), test.ids)
		}
	}
	p.Order, p.Limit, p.Offset = proto.StatsOrderCost, new(2), new(3)
	got := requireStatsSummary(t, s, p)
	if got.Total == nil || *got.Total != 6 || !slices.Equal(sessions(got), []string{"zero", "another"}) {
		t.Fatalf("page = %+v", got)
	}
	p.Offset = new(200)
	got = requireStatsSummary(t, s, p)
	if got.Total == nil || *got.Total != 6 || len(got.Rows) != 0 || got.Rows == nil {
		t.Fatalf("past last page = %+v", got)
	}
	p.Filter = map[string]string{proto.StatsBySession: "absent"}
	got = requireStatsSummary(t, s, p)
	if got.Total == nil || *got.Total != 0 || len(got.Rows) != 0 {
		t.Fatalf("empty filtered page = %+v", got)
	}
	p.Filter, p.Offset, p.Limit = nil, new(5), nil
	if got = requireStatsSummary(t, s, p); got.Total != nil || !slices.Equal(sessions(got), []string{"unknown"}) {
		t.Fatalf("offset without limit = %+v", got)
	}
}

func TestStatsSummaryPageTitlesAndRoots(t *testing.T) {
	const codexID = "01a20817-cf46-7392-824b-e056fe5e6474"
	claude := statsTestRow(proto.AgentClaude, "req_rank", "claude-fixture", statsFixtureTime, 40)
	codex := statsTestRow(proto.AgentCodex, "resp_rank", codexID, statsFixtureTime, 30)
	missing := statsTestRow(proto.AgentCodex, "resp_missing", "missing", statsFixtureTime, 5)
	s, home, dir, p := statsSummaryFixture(t, []proto.StatsLedgerLine{claude, codex, missing})
	claudeRoot, codexDefault := path.Join(home, ".claude"), path.Join(home, ".codex")
	codexRoot := path.Join(home, "other-codex")
	if err := os.MkdirAll(codexDefault, 0700); err != nil {
		t.Fatal(err)
	}
	if err := dir.writeJSON(path.Base(proto.StatsRootsFile), statsRoots{
		proto.AgentClaude: {claudeRoot}, proto.AgentCodex: {codexRoot, path.Join(home, "does-not-exist")},
	}); err != nil {
		t.Fatal(err)
	}
	claudeFile := path.Join(claudeRoot, "projects/fixture/claude-fixture.jsonl")
	customTitle := sessionJSON(t, map[string]any{"type": "custom-title", "customTitle": " Claude\n\t fixture "})
	sessionFile(t, claudeFile, claudeFixture(t, "/workspace/fixture", statsFixtureTime)+customTitle, statsFixtureTime)
	codexFile := path.Join(codexRoot, "sessions/2026/11/23/rollout-2026-11-23T12-00-00-"+codexID+".jsonl")
	sessionFile(t, codexFile, codexFixture(t, codexID, map[string]any{"source": "exec"}), statsFixtureTime)
	index := path.Join(codexRoot, "session_index.jsonl")
	sessionFile(t, index, sessionJSON(t, map[string]string{"id": codexID, "thread_name": " Codex\n fixture "})+
		sessionJSON(t, map[string]string{"id": "missing", "thread_name": "Stale index entry"}), statsFixtureTime)
	sessionFile(t, path.Join(codexRoot, "history.jsonl"),
		sessionJSON(t, map[string]string{"session_id": codexID, "text": "fallback title"}), statsFixtureTime)
	reads := make(map[string]int)
	s.statsSummaries.titles = &sessionCache{files: make(map[string]sessionCacheEntry), onRead: func(name string) { reads[name]++ }}
	p.By, p.Order, p.Limit = []string{proto.StatsBySession}, proto.StatsOrderTokens, new(1)
	first := requireStatsSummary(t, s, p)
	if len(first.Rows) != 1 || first.Rows[0].Session.Title != "Claude fixture" || reads[claudeFile] != 1 || reads[codexFile] != 0 || reads[index] != 0 {
		t.Fatalf("Claude page=%+v, title reads=%v", first.Rows, reads)
	}
	if len(first.Roots) != 2 || !slices.Equal(first.Roots[proto.AgentClaude], []string{claudeRoot}) ||
		!slices.Equal(first.Roots[proto.AgentCodex], []string{codexDefault, codexRoot}) {
		t.Fatalf("roots=%v", first.Roots)
	}
	p.Filter = map[string]string{proto.StatsByAgent: proto.AgentCodex}
	next := requireStatsSummary(t, s, p)
	if len(next.Rows) != 1 || next.Rows[0].Session.Title != "Codex fixture" || len(next.Roots) != 1 ||
		!slices.Equal(next.Roots[proto.AgentCodex], []string{codexDefault, codexRoot}) {
		t.Fatalf("Codex page=%+v, roots=%v", next.Rows, next.Roots)
	}
	p.Offset = new(1)
	if next = requireStatsSummary(t, s, p); len(next.Rows) != 1 || next.Rows[0].Session.Title != "" {
		t.Fatalf("stale index yielded a title: %+v", next.Rows)
	}
	p.Offset = nil
	requireStatsSummary(t, s, p)
	if reads[claudeFile] != 1 || reads[codexFile] != 1 || reads[index] != 1 {
		t.Errorf("unchanged title inputs were read again: %v", reads)
	}
}

func TestStatsSummaryDelegatedPageTitles(t *testing.T) {
	const (
		claudeID = "claude-brief"
		codexID  = "01a20817-cf46-7392-824b-e056fe5e6474"
		lateID   = "01a20817-cf46-7392-824b-e056fe5e6475"
		body     = "private-fixture-brief-body"
	)
	claude := statsTestRow(proto.AgentClaude, "req_brief", claudeID, statsFixtureTime, 40)
	codex := statsTestRow(proto.AgentCodex, "resp_brief", codexID, statsFixtureTime, 30)
	late := statsTestRow(proto.AgentCodex, "resp_late", lateID, statsFixtureTime, 20)
	claude.Origin, codex.Origin, late.Origin = proto.StatsOriginDelegated, proto.StatsOriginDelegated, proto.StatsOriginDelegated
	codex.DelegatedBy = "ph-fixture-1"
	s, home, _, p := statsSummaryFixture(t, []proto.StatsLedgerLine{claude, codex, late})
	marker := fmt.Sprintf(proto.SpawnPromptSource, "ph-fixture-1")
	claudeFile := path.Join(home, ".claude/projects/fixture", claudeID+".jsonl")
	claudeUser := func(content any, meta bool) string {
		return sessionJSON(t, map[string]any{
			"type": "user", "cwd": "/workspace/fixture", "isMeta": meta,
			"message": map[string]any{"content": content},
		})
	}
	sessionFile(t, claudeFile, claudeUser(marker+"\n# Meta prompt", true)+
		claudeUser([]map[string]string{
			{"type": "text", "text": marker + "\r\n \t\r\n\t## \tClaude  brief \u202e\r\n" + body},
			{"type": "text", "text": "Private second block"},
		}, false), statsFixtureTime)

	codexRoot := path.Join(home, ".codex")
	codexFile := path.Join(codexRoot, "sessions/2026/11/23/rollout-2026-11-23T12-00-00-"+codexID+".jsonl")
	lateFile := path.Join(codexRoot, "sessions/2026/11/23/rollout-2026-11-23T12-00-00-"+lateID+".jsonl")
	codexItem := func(role string, blocks ...map[string]string) string {
		return sessionJSON(t, map[string]any{"type": "response_item", "payload": map[string]any{
			"type": "message", "role": role, "content": blocks,
		}})
	}
	marked := codexItem("user",
		map[string]string{"type": "input_image"},
		map[string]string{"type": "input_text", "text": marker + "\n\n" + delegation.Prompt("usage-audit", 1, "# usage-audit\n\n正文\n"+body, "", nil)},
		map[string]string{"type": "input_text", "text": "Private second block"})
	sessionFile(t, codexFile, codexFixture(t, codexID, nil)+
		codexItem("user", map[string]string{"type": "input_text", "text": "Environment context"})+
		codexItem("developer", map[string]string{"type": "input_text", "text": marker + "\n# Developer context"})+
		marked+codexItem("user", map[string]string{"type": "input_text", "text": marker + "\n# Later prompt"}), statsFixtureTime)
	sessionFile(t, lateFile, codexFixture(t, lateID, nil)+`{"type":"token_usage_record"}`+"\n"+marked, statsFixtureTime)
	sessionFile(t, path.Join(codexRoot, "history.jsonl"),
		sessionJSON(t, map[string]string{"session_id": codexID, "text": marker + "\n# Old history title"})+
			sessionJSON(t, map[string]string{"session_id": lateID, "text": marker + "\n# Old history title"}), statsFixtureTime)

	reads := make(map[string]int)
	s.statsSummaries.titles = &sessionCache{files: make(map[string]sessionCacheEntry), onRead: func(name string) { reads[name]++ }}
	p.By, p.Order, p.Limit = []string{proto.StatsBySession}, proto.StatsOrderTokens, new(1)
	for i, wantTitle := range []string{"Claude brief", "usage-audit", ""} {
		p.Offset = new(i)
		got := requireStatsSummary(t, s, p)
		if len(got.Rows) != 1 || got.Rows[0].Session.Title != wantTitle {
			t.Fatalf("page %d did not return the expected title %q", i, wantTitle)
		}
		if i == 0 && (reads[claudeFile] != 2 || reads[codexFile] != 0 || reads[lateFile] != 0) ||
			i == 1 && (reads[codexFile] != 2 || reads[lateFile] != 0) ||
			i == 2 && reads[lateFile] != 2 {
			t.Fatalf("page %d read transcripts outside the page or missed its prompt lookup: %v", i, reads)
		}
		wire, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(wire), body) || strings.Contains(string(wire), marker) ||
			wantTitle == "" && strings.Contains(string(wire), `"title":`) {
			t.Fatalf("page %d exposed content beyond the selected title", i)
		}
	}
}

func TestStatsClaudeDelegationRequestBoundary(t *testing.T) {
	const parent = "ph-project-2"
	marker := fmt.Sprintf(proto.SpawnPromptSource, parent)
	prefix, _, _ := strings.Cut(proto.SpawnPromptSource, "%s")
	record := statsClaudeTranscript("/fixture/projects/project/session-fixture.jsonl")
	marked := statsFixtureUser(record.Agent, fmt.Sprintf("%q", marker+"\n# Fixture brief"))
	virtualUser := strings.Replace(marked, `"type":"user"`, `"type":"user","isVirtual":true`, 1)
	assistant := statsFixtureRequest(record.Agent, record.Session, "previous")
	for _, tc := range []struct {
		name, transcript string
		delegated        bool
	}{
		{"api-request", `{"type":"api-request","id":"a1","timestamp":"2026-11-23T10:00:01Z"}` + "\n" + marked, false},
		{"legacy assistant", assistant + marked, false},
		{"api error without request ID", `{"type":"assistant","isApiErrorMessage":true,"uuid":"failed","timestamp":"2026-11-23T10:00:01Z","message":{"model":"<synthetic>"}}` + "\n" + marked, false},
		{"synthetic assistant", strings.Replace(assistant, `"claude-fixture"`, `"<synthetic>"`, 1) + marked, true},
		{"assistant without usage", `{"type":"assistant","requestId":"partial","message":{"model":"claude-fixture","usage":null}}` + "\n" + marked, true},
		{"assistant with invalid token data", strings.Replace(assistant, `"input_tokens":10`, `"input_tokens":"invalid"`, 1) + marked, false},
		{"virtual api-request and assistant", `{"type":"api-request","isVirtual":true}` + "\n" + strings.Replace(assistant, `"type":"assistant"`, `"type":"assistant","isVirtual":true`, 1) + marked, true},
		{"virtual user", virtualUser, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.transcript + statsFixtureRequest(record.Agent, record.Session, "last")
			quiet := statsFixtureTime.Add(-statsClaudeQuiet)
			out, _ := statsExtractFixture(t, []byte(data), record, statsExtractCursor{}, statsFixtureTime, quiet, proto.MaxStatsScanFileBytes)
			wantOrigin, wantParent, wantTitle := "", "", ""
			if tc.delegated {
				wantOrigin, wantParent, wantTitle = proto.StatsOriginDelegated, parent, "Fixture brief"
			}
			if n := len(out.Requests); n == 0 {
				t.Error("transcript yielded no requests")
			} else if r := out.Requests[n-1]; r.ID != "last" || r.Origin != wantOrigin || r.DelegatedBy != wantParent {
				t.Errorf("final request=%+v, want origin %q and parent %q", r, wantOrigin, wantParent)
			}
			scan := &sessionScan{ctx: t.Context(), cache: &sessionCache{}}
			file := path.Join(t.TempDir(), "fixture.jsonl")
			sessionFile(t, file, data, statsFixtureTime)
			if got := scan.statsSummaryDelegatedTitle(record.Agent, file, prefix); got != wantTitle {
				t.Errorf("title=%q, want %q", got, wantTitle)
			}
		})
	}
}

func TestStatsSummaryDelegatedTitleBounds(t *testing.T) {
	prefix, _, _ := strings.Cut(proto.SpawnPromptSource, "%s")
	marker := fmt.Sprintf(proto.SpawnPromptSource, "ph-fixture-1")
	user := func(content string) string {
		return sessionJSON(t, map[string]any{"type": "user", "message": map[string]string{"content": content}})
	}
	scan := &sessionScan{ctx: t.Context(), cache: &sessionCache{}}
	file := path.Join(t.TempDir(), "fixture.jsonl")
	marked := user(marker + "\n# Valid brief")
	for _, tc := range []struct{ name, transcript string }{
		{"after-api-request", `{"type":"api-request"}` + "\n" + marked},
		{"after-legacy-assistant-request", `{"type":"assistant","requestId":"req_fixture","message":{"model":"example","usage":{}}}` + "\n" + marked},
		{"after-byte-cap", user(strings.Repeat("x", statsSummaryDelegatedTitleLimit)) + marked},
		{"first-marked-prompt-has-no-title", user(marker+"\n##\nPrivate body") + marked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessionFile(t, file, tc.transcript, statsFixtureTime)
			if scan.statsSummaryDelegatedTitle(proto.AgentClaude, file, prefix) != "" {
				t.Fatal("expected no title")
			}
		})
	}
}

func TestStatsSummaryLedgerCache(t *testing.T) {
	ctx := t.Context()
	at := statsFixtureTime
	r := statsTestRow(proto.AgentClaude, "req_one", "fixture", at, 1)
	s, home, dir, p := statsSummaryFixture(t, []proto.StatsLedgerLine{r})
	q := &s.statsSummaries
	from, to := sessionTime(p.From), sessionTime(p.To)
	read := func(from, to time.Time) ([]statsMergedRequest, []proto.StatsGap) {
		t.Helper()
		got, _, gaps, err := q.readLedger(ctx, dir, from, to, 0, statsSummaryBuiltin)
		if err != nil || len(got) == 0 {
			t.Fatalf("ledger range %v–%v: got %d rows, err %v", from, to, len(got), err)
		}
		return got, gaps
	}
	a, _ := read(from, to)
	b, _ := read(from.In(time.FixedZone("test", 3600)), to)
	if &a[0] != &b[0] {
		t.Fatal("second read decoded the unchanged ledger")
	}
	b, _ = read(from.Add(time.Second), to)
	if &a[0] != &b[0] {
		t.Fatal("changing from within the month span rebuilt the merge")
	}
	c, _ := read(from.Add(time.Second), to.Add(time.Second))
	if &b[0] != &c[0] {
		t.Fatal("changing to within the month span rebuilt the merge")
	}
	r.ID, r.Input = "req_two", 2
	if err := appendStatsLedger(ctx, dir, statsRecords, []proto.StatsLedgerLine{r}); err != nil {
		t.Fatal(err)
	}
	d, _ := read(from.Add(time.Second), to.Add(time.Second))
	if len(d) != 2 || &d[0] == &c[0] {
		t.Fatal("changed ledger data left cache valid")
	}
	r.ID, r.Input = "req_otel", 3
	if err := appendStatsLedger(ctx, dir, statsOTel, []proto.StatsLedgerLine{r}); err != nil {
		t.Fatal(err)
	}
	e, _ := read(from.Add(time.Second), to.Add(time.Second))
	if len(e) != 3 {
		t.Fatal("new OTel ledger left cache valid")
	}
	if err := appendStatsCoverage(ctx, dir, at, true); err != nil {
		t.Fatal(err)
	}
	f, gaps := read(from.Add(time.Second), to.Add(time.Second))
	if &e[0] != &f[0] || len(gaps) != 2 {
		t.Fatalf("new coverage should change only gaps: gaps=%v", gaps)
	}
	file := path.Join(home, proto.StatsDir, statsMonthName(statsRecords, at))
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	replacement := file + ".replacement"
	if err := os.WriteFile(replacement, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, file); err != nil {
		t.Fatal(err)
	}
	g, _ := read(from.Add(time.Second), to.Add(time.Second))
	if &f[0] == &g[0] {
		t.Fatal("inode replacement left cache valid")
	}
	if err := os.Chtimes(file, info.ModTime(), info.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	h, _ := read(from.Add(time.Second), to.Add(time.Second))
	if &g[0] == &h[0] {
		t.Fatal("mtime change left cache valid")
	}
}

func TestStatsSummaryCacheIdleExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var q statsSummaryQueue
		entry := new(statsSummaryLedger)
		q.mu.Lock()
		q.keepLedger(entry)
		q.mu.Unlock()
		time.Sleep(statsSummaryCacheIdle - time.Second)
		q.mu.Lock()
		q.keepLedger(entry)
		q.mu.Unlock()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		q.mu.Lock()
		got := q.ledger
		q.mu.Unlock()
		if got != entry {
			t.Fatal("a refreshed cache entry expired early")
		}
		time.Sleep(statsSummaryCacheIdle)
		synctest.Wait()
		q.mu.Lock()
		got = q.ledger
		q.mu.Unlock()
		if got != nil {
			t.Fatal("idle cache entry retained")
		}
	})
}
