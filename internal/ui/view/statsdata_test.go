package view

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
)

func statsRequest(id, start, end string) proto.StatsRequest {
	return proto.StatsRequest{StatsRequestData: proto.StatsRequestData{ID: id, Start: start, End: end}, From: proto.StatsFromRecord}
}

func TestStatsDataResetIsAtomic(t *testing.T) {
	var d StatsData
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	next := now.Add(time.Second)
	stamp := now.Format(time.RFC3339)
	old := statsRequest("old", "", stamp)
	first := statsRequest("first", "", stamp)
	second := statsRequest("second", "", stamp)
	initial := proto.StatsChangedParams{Requests: []proto.StatsRequest{old}, Totals: proto.StatsTotals{Requests: 1}, OTel: proto.StatsOTelOff}
	d.Apply(initial, now)
	if d.Got() || d.Live() || len(d.requests) != 0 || !d.at.IsZero() {
		t.Fatal("accepted an increment before the first reset")
	}
	initial.Reset, initial.More = true, true
	d.Apply(initial, now)
	if d.Got() || d.Live() || len(d.requests) != 0 || !d.at.IsZero() {
		t.Fatal("published the first part of the initial reset")
	}
	d.Apply(proto.StatsChangedParams{Totals: initial.Totals, OTel: initial.OTel}, now)
	if !d.Got() || !d.Live() || len(d.requests) != 1 || d.requests[0].ID != old.ID || d.at != now {
		t.Fatal("the final part of the initial reset did not publish the snapshot")
	}

	d.Apply(proto.StatsChangedParams{Reset: true, More: true, Requests: []proto.StatsRequest{first}, Dropped: 3, Window: 42,
		Totals: proto.StatsTotals{Requests: 5}, OTel: proto.StatsOTelOn}, next)
	if len(d.requests) != 1 || d.requests[0].ID != old.ID || d.totals.Requests != 1 || d.otel != initial.OTel || d.window != 0 || d.at != now {
		t.Fatal("a partial reset changed the visible snapshot")
	}
	d.Apply(proto.StatsChangedParams{Requests: []proto.StatsRequest{second}, Dropped: 9,
		Totals: proto.StatsTotals{Requests: 5}, OTel: proto.StatsOTelOn}, next)
	if d.next != nil || len(d.requests) != 2 || d.requests[0].ID != first.ID || d.requests[1].ID != second.ID || d.dropped != 3 ||
		d.totals.Requests != 5 || d.otel != proto.StatsOTelOn || d.window != 42 || d.at != next {
		t.Fatalf("incomplete replacement snapshot: %+v", d)
	}

	initial.More = true
	d.Apply(initial, now)
	d.Pause()
	d.Apply(proto.StatsChangedParams{Requests: []proto.StatsRequest{old}}, now)
	if !d.Got() || d.Live() || d.next != nil || d.requests[0].ID != first.ID || d.at != next {
		t.Fatal("pause published a partial reset or accepted an event before a fresh reset")
	}
	d.Gone()
	if !d.Got() || d.Live() || !d.gone {
		t.Fatal("gone failed to keep the last snapshot and mark it as unavailable")
	}
	d.Apply(proto.StatsChangedParams{Reset: true, OTel: proto.StatsOTelNone}, now)
	if !d.Got() || !d.Live() || d.gone || d.otel != proto.StatsOTelNone || len(d.requests) != 0 || d.dropped != 0 || d.window != 0 {
		t.Fatal("a fresh empty reset did not replace the old record")
	}
	d.Forget()
	if d.Got() || d.Live() || d.gone || d.otel != "" || !d.at.IsZero() {
		t.Fatal("forget kept snapshot state")
	}
}

func TestStatsDataMergesFieldsAndSorts(t *testing.T) {
	const (
		t0 = "2026-11-23T12:00:00Z"
		t1 = "2026-11-23T12:00:00.1Z"
		t2 = "2026-11-23T12:00:01+00:00"
		t3 = "2026-11-23T12:00:01Z"
	)
	now, _ := time.Parse(time.RFC3339, t0)
	var d StatsData
	d.Apply(proto.StatsChangedParams{
		Reset: true, Dropped: 7, Window: 100, PriceFileError: new(true),
		OTel: proto.StatsOTelUnknown, Totals: proto.StatsTotals{Requests: 10, Failed: 3},
		Prices: map[string]proto.StatsPrice{"model": {Input: new(5.0)}},
		Live:   proto.StatsLiveUpdate{Present: true, Request: &proto.StatsLiveRequest{Start: t1}},
		Requests: []proto.StatsRequest{
			statsRequest("early", "", t0), statsRequest("a", t0, t3), statsRequest("b", t1, t2),
		},
		Turns:       []proto.StatsTurn{{N: 2, Text: "old"}},
		Compactions: []proto.StatsCompaction{{At: t1, Pre: 8}},
	}, now)
	d.Apply(proto.StatsChangedParams{
		OTel: proto.StatsOTelOn, Totals: proto.StatsTotals{Requests: 12}, Dropped: 99,
		Requests: []proto.StatsRequest{
			statsRequest("early", "", t1), statsRequest("c", t0, t2), statsRequest("first", "", t3),
		},
		Turns:       []proto.StatsTurn{{N: 2, Text: "updated"}, {N: 1, Text: "start"}},
		Compactions: []proto.StatsCompaction{{At: t1, Pre: 9}, {At: t0, Pre: 4}},
	}, now)
	var ids []string
	for _, r := range d.requests {
		ids = append(ids, r.ID)
	}
	if !slices.Equal(ids, []string{"early", "first", "a", "c", "b"}) || d.requests[0].End != t1 {
		t.Fatalf("incorrect request merge or order: %v", ids)
	}
	if !slices.Equal(d.turns, []proto.StatsTurn{{N: 1, Text: "start"}, {N: 2, Text: "updated"}}) ||
		!slices.Equal(d.compactions, []proto.StatsCompaction{{At: t0, Pre: 4}, {At: t1, Pre: 9}}) {
		t.Fatalf("incorrect turn or compaction merge: %v, %v", d.turns, d.compactions)
	}
	if d.totals.Requests != 12 || d.totals.Failed != 0 || d.otel != proto.StatsOTelOn || d.dropped != 7 {
		t.Fatal("delta did not replace totals and OTel or retained the wrong dropped count")
	}
	price := d.prices["model"].Input
	if d.window != 100 || !d.priceFileError || price == nil || *price != 5 || d.current == nil || d.current.Start != t1 {
		t.Fatal("omitted fields did not keep their previous values")
	}
	d.Apply(proto.StatsChangedParams{Window: 200, Prices: map[string]proto.StatsPrice{}, PriceFileError: new(false), Live: proto.StatsLiveUpdate{Present: true}}, now)
	if d.window != 200 || d.priceFileError || d.prices == nil || len(d.prices) != 0 || d.current != nil {
		t.Fatal("explicit field updates did not replace or clear previous values")
	}
}

func TestStatsDataBoundsMergedLists(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	at := func(i int) string { return now.Add(time.Duration(i) * time.Second).Format(time.RFC3339) }
	initial := proto.StatsChangedParams{Reset: true, Dropped: 10}
	for i := range proto.MaxStatsRequests {
		initial.Requests = append(initial.Requests, statsRequest(fmt.Sprint(i), "", at(i)))
	}
	for i := range proto.MaxStatsTurns {
		initial.Turns = append(initial.Turns, proto.StatsTurn{N: int64(i + 1)})
	}
	for i := range proto.MaxStatsCompactions {
		initial.Compactions = append(initial.Compactions, proto.StatsCompaction{At: at(i)})
	}
	var d StatsData
	d.Apply(initial, now)
	d.Apply(proto.StatsChangedParams{
		Requests:    []proto.StatsRequest{statsRequest("0", "", at(proto.MaxStatsRequests+1)), statsRequest("next", "", at(proto.MaxStatsRequests+2))},
		Turns:       []proto.StatsTurn{{N: proto.MaxStatsTurns + 1}},
		Compactions: []proto.StatsCompaction{{At: at(proto.MaxStatsCompactions)}},
	}, now)
	if len(d.requests) != proto.MaxStatsRequests || d.requests[0].ID != "2" || d.requests[len(d.requests)-2].ID != "0" || d.dropped != 11 {
		t.Fatal("request cap dropped the wrong item or count")
	}
	if len(d.turns) != proto.MaxStatsTurns || d.turns[0].N != 2 || len(d.compactions) != proto.MaxStatsCompactions || d.compactions[0].At != at(1) {
		t.Fatal("turn or compaction cap did not keep the latest items")
	}
	d.Apply(proto.StatsChangedParams{Requests: []proto.StatsRequest{statsRequest("later", "", at(proto.MaxStatsRequests+3))}}, now)
	if d.dropped != 12 {
		t.Fatal("request drop count did not accumulate")
	}
}
