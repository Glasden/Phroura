package helper

import (
	"context"
	"errors"
	"fmt"
	"path"
	"testing"
	"time"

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
	_, err = readMergedStatsLedger(context.Background(), dir, sessionTime(p.From), sessionTime(p.To), &statsReadBudget{Left: 10})
	if !errors.Is(err, errStatsReadLimit) {
		t.Fatalf("shared read budget: %v", err)
	}
	requireCode(t, statsSummaryReadError(err), proto.CodeTooLarge)
}

func TestStatsSummaryQueueAndScan(t *testing.T) {
	home := t.TempDir()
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
