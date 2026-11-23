package chanb

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"phroura/internal/proto"
)

func TestStatsCallsAndNotifications(t *testing.T) {
	sub := proto.StatsSubscribeParams{SubscriptionID: "st_1", Agent: proto.AgentClaude, Path: "/u/.claude/projects/p/test.jsonl"}
	summary := proto.StatsSummaryParams{From: "2026-11-01T00:00:00Z", To: "2026-12-01T00:00:00Z", By: []string{proto.StatsByAgent}}
	totals := proto.StatsTotals{Requests: 2}
	rows := []proto.StatsSummaryRow{{Key: map[string]string{proto.StatsByAgent: proto.AgentClaude}, StatsTotals: totals}}
	methods := make(chan string, 3)
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		var params, want, result any
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodStatsSubscribe:
			params, want = new(proto.StatsSubscribeParams), &sub
		case proto.MethodStatsUnsubscribe:
			params, want = new(proto.StatsUnsubscribeParams), &proto.StatsUnsubscribeParams{SubscriptionID: sub.SubscriptionID}
		case proto.MethodStatsSummary:
			params, want = new(proto.StatsSummaryParams), &summary
			result = proto.StatsSummaryResult{Rows: rows}
		default:
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
		}
		if err := req.Decode(params); err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(params, want) {
			t.Errorf("%s params = %+v, want %+v", req.Method, params, want)
		}
		methods <- req.Method
		return result, nil
	})
	ready := make(chan *ChatCalls, 1)
	events := make(chan proto.StatsChangedParams, 3)
	logs := make(chan string, 4)
	c := Start(testContext(t), nil, Options{Dial: f.dial, OnState: func(s State) {
		if s.Kind == Ready {
			ready <- s.Chat
		}
	}, OnStats: func(p proto.StatsChangedParams) { events <- p }, Logf: func(s string, args ...any) { logs <- fmt.Sprintf(s, args...) }})
	defer func() { c.Close(); f.stopped(t) }()
	server := receive(t, f.servers)
	calls := receive(t, ready)
	ctx := testContext(t)
	if err := calls.StatsSubscribe(ctx, sub); err != nil {
		t.Fatal(err)
	}
	if err := server.Notify(proto.NotifyStatsChanged, map[string]any{"subscriptionId": sub.SubscriptionID, "otel": proto.StatsOTelOn}); err != nil {
		t.Fatal(err)
	}
	if err := server.Notify(proto.NotifyStatsChanged, proto.StatsChangedParams{SubscriptionID: sub.SubscriptionID, OTel: "sentinel"}); err != nil {
		t.Fatal(err)
	}
	event := proto.StatsChangedParams{SubscriptionID: sub.SubscriptionID, Reset: true, OTel: proto.StatsOTelOn, Totals: totals}
	if err := server.Notify(proto.NotifyStatsChanged, event); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := receive(t, logs); got != "channel B: invalid stats.changed params" {
			t.Fatalf("unexpected log %q", got)
		}
	}
	if got := receive(t, events); !reflect.DeepEqual(got, event) {
		t.Fatalf("delivered %+v, want %+v", got, event)
	}
	if got, err := calls.StatsSummary(ctx, summary); err != nil || !reflect.DeepEqual(got.Rows, rows) {
		t.Fatalf("summary %+v, %v", got, err)
	}
	if err := calls.StatsUnsubscribe(ctx, sub.SubscriptionID); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{proto.MethodStatsSubscribe, proto.MethodStatsSummary, proto.MethodStatsUnsubscribe} {
		if got := receive(t, methods); got != want {
			t.Fatalf("method %s, want %s", got, want)
		}
	}
}
