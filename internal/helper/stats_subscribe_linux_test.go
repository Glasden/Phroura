package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func statsPeerEvent(t *testing.T, peer *servePeer, id string) proto.StatsChangedParams {
	t.Helper()
	for {
		select {
		case event := <-peer.notifications:
			if event.method != proto.NotifyStatsChanged {
				continue
			}
			var changed proto.StatsChangedParams
			if err := json.Unmarshal(event.raw, &changed); err != nil {
				t.Fatal(err)
			}
			if changed.SubscriptionID != id {
				continue
			}
			if err := changed.Validate(); err != nil {
				t.Fatal(err)
			}
			return changed
		case <-peer.ctx.Done():
			t.Fatal("no stats event")
		}
	}
}

func statsPeerSubscribe(t *testing.T, peer *servePeer, agent, id, record string) proto.StatsChangedParams {
	t.Helper()
	var result proto.StatsSubscribeResult
	if err := peer.call(proto.MethodStatsSubscribe, proto.StatsSubscribeParams{
		SubscriptionID: id, Agent: agent, Path: record,
	}, &result); err != nil {
		t.Fatal(err)
	}
	return statsPeerEvent(t, peer, id)
}

func statsPeerSubscribeSummary(t *testing.T, peer *servePeer, agent, id, record string) proto.StatsChangedParams {
	t.Helper()
	if err := peer.call(proto.MethodStatsSubscribe, proto.StatsSubscribeParams{
		SubscriptionID: id, Agent: agent, Path: record, Summary: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	event := statsPeerEvent(t, peer, id)
	if !event.Reset || event.Summary == nil {
		t.Fatalf("expected a summary reset, got %+v", event)
	}
	return event
}

func statsTestPrices(t *testing.T, home string) {
	t.Helper()
	data, err := os.ReadFile("testdata/stats/prices.json")
	if err != nil {
		t.Fatal(err)
	}
	statsWriteFixture(t, path.Join(home, proto.StatsPricesFile), data)
}

func statsAppendRecord(t *testing.T, file string, data []byte) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func statsEventRequest(t *testing.T, event proto.StatsChangedParams, id string) proto.StatsRequest {
	t.Helper()
	for _, r := range event.Requests {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("event does not have request %q", id)
	return proto.StatsRequest{}
}

func TestStatsSubscribeResetDeltaAndLive(t *testing.T) {
	home, dir := statsTestDirectory(t)
	statsTestPrices(t, home)
	name := path.Join(home, ".claude/projects/project/session-fixture.jsonl")
	statsWriteFixture(t, name, statsFixture(t, "claude"))
	child := strings.TrimSuffix(name, ".jsonl") + "/subagents/workflows/fixture/agent-worker.jsonl"
	statsWriteFixture(t, child, statsFixture(t, "claude-child"))
	peer := newServePeer(t, statsTestEnv(home))
	peer.hello(t)
	const id = "st_session"
	initial := statsPeerSubscribe(t, peer, proto.AgentClaude, id, name)
	if !initial.Reset || initial.More || initial.OTel != proto.StatsOTelUnknown || len(initial.Requests) != 5 ||
		len(initial.Turns) != 1 || len(initial.Compactions) != 1 || !initial.Live.Present || initial.Live.Request == nil {
		t.Fatalf("initial reset=%v, OTel=%s, requests=%d, turns=%d, live=%+v",
			initial.Reset, initial.OTel, len(initial.Requests), len(initial.Turns), initial.Live)
	}
	if initial.Totals.Requests != 4 || initial.Totals.Failed != 1 || initial.Totals.Unpriced != 11 ||
		initial.Totals.Cost == nil || *initial.Totals.Cost != 600 || initial.Totals.NoCacheCost == nil ||
		len(initial.Prices) != 1 || initial.Prices["claude-fixture"].From != "" {
		t.Fatalf("initial totals=%+v", initial.Totals)
	}
	first := statsEventRequest(t, initial, "req_1")
	if first.Cost == nil || *first.Cost != 410 || first.Turn != 1 || first.From != proto.StatsFromRecord {
		t.Fatalf("first=%+v", first)
	}
	failure := statsEventRequest(t, initial, "err:fixture-failure")
	if failure.Cost != nil || failure.Error == nil || failure.Error.Message != "failedfixture" {
		t.Fatalf("failure=%+v", failure)
	}
	subagent := statsEventRequest(t, initial, "req_child")
	if subagent.Subagent != "worker" || subagent.Source != "subagent" || subagent.Turn != 1 || subagent.Cost != nil {
		t.Fatalf("subagent=%+v", subagent)
	}

	at := time.Date(2026, 11, 23, 10, 0, 5, 0, time.UTC)
	otel := statsTestRow(proto.AgentClaude, "req_1", "session-fixture", at, 3)
	otel.TTFT, otel.TTFTKind = 1510, proto.StatsTTFTMeasured
	if err := appendStatsLedger(peer.ctx, dir, statsOTel, []proto.StatsLedgerLine{otel}); err != nil {
		t.Fatal(err)
	}
	statsAppendRecord(t, name, []byte(`{"type":"assistant","requestId":"req_next","requestRef":"a5","timestamp":"2026-11-23T10:00:25Z","message":{"model":"missing-fixture","usage":{"input_tokens":1,"output_tokens":2}}}`+"\n"))
	delta := statsPeerEvent(t, peer, id)
	if delta.Reset || delta.More || delta.OTel != proto.StatsOTelOn || delta.Prices != nil ||
		len(delta.Requests) != 2 || len(delta.Turns) != 0 || len(delta.Compactions) != 0 ||
		!delta.Live.Present || delta.Live.Request != nil || delta.Totals.Requests != 5 || delta.Totals.Unpriced != 14 {
		t.Fatalf("delta=%+v", delta)
	}
	if changed := statsEventRequest(t, delta, "req_1"); changed.TTFT != 1510 || changed.From != proto.StatsFromBoth {
		t.Fatalf("matched request=%+v", changed)
	}

	if err := os.Truncate(name, 0); err != nil {
		t.Fatal(err)
	}
	reset := statsPeerEvent(t, peer, id)
	if !reset.Reset || len(reset.Turns) != 0 || len(reset.Requests) != 2 || reset.Totals.Failed != 0 {
		t.Fatalf("truncate reset=%+v", reset)
	}
	if err := peer.call(proto.MethodStatsUnsubscribe, proto.StatsUnsubscribeParams{SubscriptionID: id}, nil); err != nil {
		t.Fatal(err)
	}
	requireCode(t, peer.call(proto.MethodStatsUnsubscribe, proto.StatsUnsubscribeParams{SubscriptionID: id}, nil), proto.CodeNotFound)
	statsAppendRecord(t, name, statsFixture(t, "claude"))
	select {
	case event := <-peer.notifications:
		if event.method == proto.NotifyStatsChanged {
			t.Fatal("notification after unsubscribe")
		}
	case <-time.After(1100 * time.Millisecond):
	}
}

func TestStatsSubscribeOTelOnlyIDsAndMatchReset(t *testing.T) {
	home, dir := statsTestDirectory(t)
	name := path.Join(home, ".codex/sessions/2026/11/23/rollout-fixture.jsonl")
	fixture := statsFixture(t, "codex")
	split := bytes.Index(fixture, []byte(`{"type":"token_usage_record"`))
	statsWriteFixture(t, name, fixture[:split])
	at := time.Date(2026, 11, 23, 10, 0, 5, 0, time.UTC)
	first := statsTestRow(proto.AgentCodex, "", "codex-fixture", at, 70)
	first.CacheRead, first.Output = 30, 20
	other := statsTestRow(proto.AgentCodex, "", "codex-fixture", at, 500)
	notThisSession := other
	notThisSession.Session = "another-fixture"
	if err := appendStatsLedger(context.Background(), dir, statsOTel, []proto.StatsLedgerLine{first, other, notThisSession}); err != nil {
		t.Fatal(err)
	}
	peer := newServePeer(t, statsTestEnv(home))
	peer.hello(t)
	const id = "st_foreign"
	initial := statsPeerSubscribe(t, peer, proto.AgentCodex, id, name)
	base := "otel:" + first.End
	if !initial.Reset || len(initial.Requests) != 2 || initial.OTel != proto.StatsOTelOn || initial.Window != 256000 ||
		initial.Requests[0].ID != base || initial.Requests[1].ID != base+"#2" {
		t.Fatalf("initial=%+v", initial)
	}
	summaryPeer := newServePeer(t, statsTestEnv(home))
	summaryPeer.hello(t)
	statsPeerSubscribeSummary(t, summaryPeer, proto.AgentCodex, id, name)
	// Keep both display IDs occupied even after the first event matches.
	// Reusing a display ID for different telemetry still needs a reset.
	third := other
	third.Input = 600
	if err := appendStatsLedger(peer.ctx, dir, statsOTel, []proto.StatsLedgerLine{third}); err != nil {
		t.Fatal(err)
	}
	statsAppendRecord(t, name, fixture[split:])
	reset := statsPeerEvent(t, peer, id)
	if !reset.Reset || len(reset.Requests) != 4 {
		t.Fatalf("match reset=%+v", reset)
	}
	if matched := statsEventRequest(t, reset, "resp_1"); matched.From != proto.StatsFromBoth || matched.TTFT != 660 {
		t.Fatalf("matched=%+v", matched)
	}
	if request := statsEventRequest(t, reset, "resp_2"); request.Speed != "fast" {
		t.Fatalf("record speed=%q, want fast", request.Speed)
	}
	summary := statsPeerEvent(t, summaryPeer, id)
	if !summary.Reset || summary.Summary == nil || !reflect.DeepEqual(summary.Totals, reset.Totals) {
		t.Fatalf("expected summary reset after matching OTel, got %+v", summary)
	}
}

func TestStatsSubscribeOTelStates(t *testing.T) {
	at := statsFixtureTime
	row := statsMergedRequest{statsExtractedRequest: statsExtractedRequest{
		StatsLedgerLine: statsTestRow(proto.AgentClaude, "req_test", "fixture", at, 0),
	}}
	for _, tc := range []struct {
		name                 string
		supported, telemetry bool
		rows                 []statsMergedRequest
		at                   time.Time
		want                 string
	}{
		{"none", false, false, nil, at, proto.StatsOTelNone},
		{"empty", true, false, nil, at, proto.StatsOTelUnknown},
		{"fresh", true, false, []statsMergedRequest{row}, at.Add(time.Minute), proto.StatsOTelUnknown},
		{"old", true, false, []statsMergedRequest{row}, at.Add(time.Minute + time.Second), proto.StatsOTelOff},
		{"received", true, true, []statsMergedRequest{row}, at.Add(time.Hour), proto.StatsOTelOn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := statsSessionOTel(tc.supported, tc.telemetry, tc.rows, tc.at); got != tc.want {
				t.Fatalf("otel=%q, want %q", got, tc.want)
			}
		})
	}
}

func TestStatsSubscribeCachesOnlySessionOTel(t *testing.T) {
	home, dir := statsTestDirectory(t)
	ctx := context.Background()
	c := &cli{env: statsTestEnv(home)}
	name := path.Join(home, ".claude/projects/project/session-fixture.jsonl")
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	params := proto.StatsSubscribeParams{Agent: proto.AgentClaude, Path: name}
	view := newStatsSessionView(params, spec, claudeAgent{})
	month := statsMonthStart(statsFixtureTime)
	own := statsTestRow(proto.AgentClaude, "req_same_id", "session-fixture", statsFixtureTime, 3)
	foreign := own
	foreign.Session = "other-session"
	child := statsTestRow(proto.AgentClaude, "req_child", "agent-worker", statsFixtureTime, 11)
	write := func(rows ...proto.StatsLedgerLine) {
		t.Helper()
		if err := appendStatsLedger(ctx, dir, statsOTel, rows); err != nil {
			t.Fatal(err)
		}
	}
	write(own, foreign, child)
	if !view.pollOTel(ctx, c, statsFixtureTime) || len(view.months[month].rows) != 1 ||
		view.months[month].rows[0].Session != own.Session {
		t.Fatal("initial cache did not filter other sessions")
	}
	before := view.months[month].cursor
	write(foreign)
	if view.pollOTel(ctx, c, statsFixtureTime) || len(view.months[month].rows) != 1 ||
		view.months[month].cursor.Offset <= before.Offset {
		t.Fatal("foreign append should advance the cursor without changing the snapshot")
	}
	if err := compactStatsMonth(ctx, dir, statsMonthName(statsOTel, month)); err != nil {
		t.Fatal(err)
	}
	if view.pollOTel(ctx, c, statsFixtureTime) || len(view.months[month].rows) != 1 {
		t.Fatal("archive replacement with unchanged session rows triggered a change")
	}
	childPath := strings.TrimSuffix(name, ".jsonl") + "/subagents/agent-worker.jsonl"
	statsWriteFixture(t, childPath, statsFixture(t, "claude-child"))
	view.pollRecords(ctx, c.env, statsFixtureTime)
	if !view.pollOTel(ctx, c, statsFixtureTime) || len(view.months[month].rows) != 2 ||
		view.months[month].rows[1].Session != child.Session {
		t.Fatal("new subagent did not pick up its earlier telemetry")
	}
}

func TestStatsSubscribeLimitsAndPaths(t *testing.T) {
	home := t.TempDir()
	name := path.Join(home, ".claude/projects/project/missing.jsonl")
	if err := os.MkdirAll(path.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	fifo := path.Join(path.Dir(name), "fixture-private-fifo.jsonl")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	regular := path.Join(home, "regular.jsonl")
	statsWriteFixture(t, regular, statsFixture(t, "claude"))
	link := path.Join(path.Dir(name), "fixture-private-link.jsonl")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	peer := newServePeer(t, statsTestEnv(home))
	peer.hello(t)
	call := func(agent, id, path string) error {
		return peer.call(proto.MethodStatsSubscribe, proto.StatsSubscribeParams{SubscriptionID: id, Agent: agent, Path: path}, nil)
	}
	for _, bad := range []string{fifo, link, regular, "fixture-private-relative"} {
		err := call(proto.AgentClaude, "st_reusable", bad)
		requireCode(t, err, proto.CodeNotFound)
		if strings.Contains(err.Error(), bad) || strings.Contains(err.Error(), path.Base(bad)) {
			t.Fatal("unsafe path was disclosed")
		}
	}
	requireCode(t, call(proto.AgentPi, "st_unsupported", name), proto.CodeUnsupported)
	for i := range proto.MaxStatsSubscriptions {
		id := fmt.Sprintf("st_limit_%d", i)
		if err := call(proto.AgentClaude, id, name); err != nil {
			t.Fatal(err)
		}
		empty := statsPeerEvent(t, peer, id)
		if !empty.Reset || empty.OTel != proto.StatsOTelUnknown || len(empty.Requests) != 0 {
			t.Fatalf("missing record reset=%+v", empty)
		}
	}
	requireCode(t, call(proto.AgentClaude, "st_limit_0", name), proto.CodeInvalidParams)
	requireCode(t, call(proto.AgentClaude, "st_over", name), proto.CodeTooLarge)
	subscribeSummary := func(id string) error {
		return peer.call(proto.MethodStatsSubscribe, proto.StatsSubscribeParams{
			SubscriptionID: id, Agent: proto.AgentClaude, Path: name, Summary: true,
		}, nil)
	}
	requireCode(t, subscribeSummary("st_limit_0"), proto.CodeInvalidParams)
	for i := range proto.MaxStatsSummaries {
		id := fmt.Sprintf("st_summary_%d", i)
		empty := statsPeerSubscribeSummary(t, peer, proto.AgentClaude, id, name)
		if *empty.Summary != (proto.StatsSummary{}) || empty.OTel != proto.StatsOTelUnknown {
			t.Fatalf("missing record summary=%+v, OTel=%s", *empty.Summary, empty.OTel)
		}
	}
	requireCode(t, subscribeSummary("st_summary_over"), proto.CodeTooLarge)
	requireCode(t, call(proto.AgentClaude, "st_summary_0", name), proto.CodeInvalidParams)
	requireCode(t, call(proto.AgentClaude, "st_over", name), proto.CodeTooLarge)
	if err := peer.call(proto.MethodStatsUnsubscribe, proto.StatsUnsubscribeParams{SubscriptionID: "st_summary_0"}, nil); err != nil {
		t.Fatal(err)
	}
	statsPeerSubscribeSummary(t, peer, proto.AgentClaude, "st_summary_over", name)
	if err := peer.call(proto.MethodStatsUnsubscribe, proto.StatsUnsubscribeParams{SubscriptionID: "st_limit_0"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(proto.AgentClaude, "st_reusable", name); err != nil {
		t.Fatal(err)
	}
	statsPeerEvent(t, peer, "st_reusable")
}

func TestStatsSubscribeSummaryTracksFull(t *testing.T) {
	home, dir := statsTestDirectory(t)
	statsTestPrices(t, home)
	name := path.Join(home, ".claude/projects/project/session-fixture.jsonl")
	statsWriteFixture(t, name, statsFixture(t, "claude"))
	fullPeer, summaryPeer := newServePeer(t, statsTestEnv(home)), newServePeer(t, statsTestEnv(home))
	fullPeer.hello(t)
	summaryPeer.hello(t)
	const fullID, summaryID = "st_details", "st_summary"
	full := statsPeerSubscribe(t, fullPeer, proto.AgentClaude, fullID, name)
	initial := statsPeerSubscribeSummary(t, summaryPeer, proto.AgentClaude, summaryID, name)
	want := proto.SummarizeStatsRequests(full.Requests)
	want.Turns, want.Compactions = 1, 1
	if full.Summary != nil || full.Live.Request == nil || len(full.Prices) == 0 || want.TTFT == 0 || want.Speed == 0 ||
		*initial.Summary != want || initial.OTel != full.OTel || !reflect.DeepEqual(initial.Totals, full.Totals) {
		t.Fatalf("initial summary=%+v, want %+v with full subscription totals and OTel", initial, want)
	}

	// A live request only changes the full subscription. Wait until the full
	// worker sees the change and give the summary worker another poll to see it.
	statsAppendRecord(t, name, []byte(`{"type":"api-request","id":"a6","timestamp":"2026-11-23T10:00:20Z","querySource":"repl_main_thread","params":{"model":"claude-fixture"}}`+"\n"))
	live := statsPeerEvent(t, fullPeer, fullID)
	if live.Reset || live.Live.Request == nil || live.Live.Request.Start == full.Live.Request.Start {
		t.Fatalf("expected a live-only change, got %+v", live)
	}
	timer := time.NewTimer(statsPoll + 100*time.Millisecond)
	defer timer.Stop()
	select {
	case event := <-summaryPeer.notifications:
		t.Fatalf("notification after a live-only change: %s", event.method)
	case <-timer.C:
	}

	otel := statsTestRow(proto.AgentClaude, "req_1", "session-fixture", time.Date(2026, 11, 23, 10, 0, 5, 0, time.UTC), 3)
	otel.TTFT, otel.TTFTKind = 1600, proto.StatsTTFTMeasured
	if err := appendStatsLedger(summaryPeer.ctx, dir, statsOTel, []proto.StatsLedgerLine{otel}); err != nil {
		t.Fatal(err)
	}
	fullDelta := statsPeerEvent(t, fullPeer, fullID)
	updated := statsPeerEvent(t, summaryPeer, summaryID)
	if fullDelta.Reset || len(fullDelta.Requests) != 1 || fullDelta.Requests[0].ID != otel.ID || updated.Reset || updated.Summary == nil {
		t.Fatalf("expected OTel deltas, full=%+v summary=%+v", fullDelta, updated)
	}
	for i := range full.Requests {
		if full.Requests[i].ID == otel.ID {
			full.Requests[i] = fullDelta.Requests[0]
		}
	}
	want = proto.SummarizeStatsRequests(full.Requests)
	want.Turns, want.Compactions = 1, 1
	if *updated.Summary != want || updated.OTel != proto.StatsOTelOn || !reflect.DeepEqual(updated.Totals, fullDelta.Totals) {
		t.Fatalf("updated summary=%+v, want %+v with full subscription totals and OTel on", updated, want)
	}

	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	replacement := name + ".new"
	statsWriteFixture(t, replacement, data)
	if err := os.Rename(replacement, name); err != nil {
		t.Fatal(err)
	}
	replaced := statsPeerEvent(t, summaryPeer, summaryID)
	if !replaced.Reset || replaced.Summary == nil || *replaced.Summary != want || replaced.OTel != updated.OTel ||
		!reflect.DeepEqual(replaced.Totals, updated.Totals) {
		t.Fatalf("expected reset with unchanged values after replacing the file, got %+v", replaced)
	}
	if event := statsPeerEvent(t, fullPeer, fullID); !event.Reset || len(event.Requests) != len(full.Requests) {
		t.Fatalf("expected full subscription reset after replacing the file, got %+v", event)
	}

	if err := os.Truncate(name, 0); err != nil {
		t.Fatal(err)
	}
	fullReset := statsPeerEvent(t, fullPeer, fullID)
	reset := statsPeerEvent(t, summaryPeer, summaryID)
	want = proto.SummarizeStatsRequests(fullReset.Requests)
	if !fullReset.Reset || !reset.Reset || reset.Summary == nil || *reset.Summary != want ||
		reset.OTel != fullReset.OTel || !reflect.DeepEqual(reset.Totals, fullReset.Totals) {
		t.Fatalf("summary after truncation=%+v, want reset with %+v and full subscription totals and OTel", reset, want)
	}
}

func TestStatsSubscribeSummaryRetention(t *testing.T) {
	home, dir := statsTestDirectory(t)
	name := path.Join(home, ".codex/sessions/2026/11/23/rollout-fixture.jsonl")
	const session = "summary-fixture"
	const turns, compactions = proto.MaxStatsTurns + 3, proto.MaxStatsCompactions + 2
	var record bytes.Buffer
	fmt.Fprintf(&record, `{"type":"session_meta","timestamp":%q,"payload":{"id":%q}}`+"\n", statsFixtureTime.Format(time.RFC3339), session)
	for range turns {
		fmt.Fprintf(&record, `{"type":"event_msg","timestamp":%q,"payload":{"type":"user_message","message":"fixture"}}`+"\n", statsFixtureTime.Format(time.RFC3339))
	}
	for i := range compactions {
		at := statsFixtureTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339)
		fmt.Fprintf(&record, `{"type":"compacted","timestamp":%q}`+"\n", at)
	}
	statsWriteFixture(t, name, record.Bytes())

	rows := make([]proto.StatsLedgerLine, proto.MaxStatsRequests+1)
	for i := range rows {
		row := statsTestRow(proto.AgentCodex, "", session, statsFixtureTime.Add(time.Duration(i)*time.Millisecond), 10)
		row.DurationMs, row.Output, row.TTFTKind = 1000, 20, proto.StatsTTFTMeasured
		row.TTFT = 100
		if i > proto.MaxStatsRequests/2 {
			row.TTFT = 300
		}
		rows[i] = row
	}
	if err := appendStatsLedger(context.Background(), dir, statsOTel, rows); err != nil {
		t.Fatal(err)
	}
	peer := newServePeer(t, statsTestEnv(home))
	peer.hello(t)
	const fullID = "st_retention_full"
	full := statsPeerSubscribe(t, peer, proto.AgentCodex, fullID, name)
	var requests []proto.StatsRequest
	var retainedTurns, retainedCompactions int
	for part := full; ; part = statsPeerEvent(t, peer, fullID) {
		requests = append(requests, part.Requests...)
		retainedTurns += len(part.Turns)
		retainedCompactions += len(part.Compactions)
		if !part.More {
			break
		}
	}
	if len(requests) != proto.MaxStatsRequests || retainedTurns != proto.MaxStatsTurns || retainedCompactions != proto.MaxStatsCompactions || full.Dropped != 1 {
		t.Fatalf("retained requests=%d turns=%d compactions=%d dropped=%d", len(requests), retainedTurns, retainedCompactions, full.Dropped)
	}
	want := proto.SummarizeStatsRequests(requests)
	if want.TTFT != 200 || want.Speed <= 20/.9 {
		t.Fatalf("fixture should give both medians from the retained requests: %+v", want)
	}
	want.Turns, want.Compactions = turns, compactions
	summary := statsPeerSubscribeSummary(t, peer, proto.AgentCodex, "st_retention_summary", name)
	if *summary.Summary != want || summary.OTel != full.OTel || !reflect.DeepEqual(summary.Totals, full.Totals) || summary.Totals.Requests != int64(len(rows)) {
		t.Fatalf("summary=%+v, want %+v with totals for all requests and OTel", summary, want)
	}
}

func TestStatsSubscribeBatchAndDropped(t *testing.T) {
	home := t.TempDir()
	name := path.Join(home, ".claude/projects/project/batch.jsonl")
	const extra = 4
	var data bytes.Buffer
	for i := range proto.MaxStatsRequests + extra {
		fmt.Fprintf(&data, `{"type":"assistant","uuid":"failure-%04d","isApiErrorMessage":true,"apiErrorStatus":429,"timestamp":"2026-11-23T10:00:00Z","message":{"model":"<synthetic>","content":[{"type":"text","text":%q}]}}`+"\n", i, strings.Repeat("<", proto.MaxStatsErrorMessage))
	}
	statsWriteFixture(t, name, data.Bytes())
	peer := newServePeer(t, statsTestEnv(home))
	peer.hello(t)
	const id = "st_batch"
	part := statsPeerSubscribe(t, peer, proto.AgentClaude, id, name)
	if !part.Reset || !part.More || part.Dropped != extra {
		t.Fatalf("first part reset=%v, more=%v, dropped=%d", part.Reset, part.More, part.Dropped)
	}
	var ids []string
	for {
		if part.Totals.Failed != proto.MaxStatsRequests+extra || part.OTel != proto.StatsOTelUnknown {
			t.Fatalf("part totals=%+v OTel=%s", part.Totals, part.OTel)
		}
		for _, r := range part.Requests {
			ids = append(ids, r.ID)
		}
		if !part.More {
			break
		}
		part = statsPeerEvent(t, peer, id)
		if part.Reset {
			t.Fatal("batch reset more than once")
		}
	}
	if len(ids) != proto.MaxStatsRequests || !slices.IsSorted(ids) || ids[0] != "err:failure-0004" {
		t.Fatalf("part count=%d or ordering wrong", len(ids))
	}
}

func TestStatsSubscribeMissingRecordAppears(t *testing.T) {
	home := t.TempDir()
	const session = "11111111-2222-4333-8444-555555555555"
	record := path.Join(home, ".gemini/antigravity-cli/brain", session, ".system_generated/logs/transcript_full.jsonl")
	peer := newServePeer(t, statsTestEnv(home))
	peer.hello(t)
	const id = "st_wait"
	empty := statsPeerSubscribe(t, peer, proto.AgentAgy, id, record)
	if !empty.Reset || empty.OTel != proto.StatsOTelNone || len(empty.Requests) != 0 {
		t.Fatalf("empty=%+v", empty)
	}
	statsWriteFixture(t, record, statsFixture(t, "agy"))
	delta := statsPeerEvent(t, peer, id)
	if delta.Reset || delta.OTel != proto.StatsOTelNone || len(delta.Requests) != 1 ||
		delta.Requests[0].ID != session+":1" || delta.Requests[0].Turn != 1 {
		t.Fatalf("delta=%+v", delta)
	}
}
