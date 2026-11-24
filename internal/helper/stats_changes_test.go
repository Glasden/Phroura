package helper

import (
	"encoding/json"
	"testing"

	"phroura/internal/proto"
)

func TestStatsDeltaClearsOptionalFields(t *testing.T) {
	before := proto.StatsChangedParams{
		SubscriptionID: "st_optional", OTel: proto.StatsOTelOff,
		Prices:         map[string]proto.StatsPrice{"fixture": {}},
		PriceFileError: new(bool), Live: proto.StatsLiveUpdate{Present: true, Request: &proto.StatsLiveRequest{}},
	}
	*before.PriceFileError = true
	next := statsChangeBaseline(before)
	delta, changed := statsChanges(&before, next, false)
	if !changed || delta.Reset {
		t.Fatalf("expected delta clearing optional fields")
	}
	wire, err := json.Marshal(delta)
	if err != nil {
		t.Fatal(err)
	}
	var decoded proto.StatsChangedParams
	if err := json.Unmarshal(wire, &decoded); err != nil || decoded.Validate() != nil ||
		decoded.Prices == nil || len(decoded.Prices) != 0 || decoded.PriceFileError == nil || *decoded.PriceFileError ||
		!decoded.Live.Present || decoded.Live.Request != nil {
		t.Fatalf("cleared fields did not survive the wire, err=%v", err)
	}
	if _, changed := statsChanges(&next, next, false); changed {
		t.Fatal("unchanged snapshots must not emit a delta")
	}
}

func TestStatsSummaryChanges(t *testing.T) {
	snapshot := proto.StatsChangedParams{
		SubscriptionID: "st_summary", OTel: proto.StatsOTelUnknown,
		Totals: proto.StatsTotals{Requests: 1, Cost: new(int64(10)), NoCacheCost: new(int64(20))},
		Live:   proto.StatsLiveUpdate{Present: true},
	}
	summary := proto.StatsSummary{Turns: 1}
	previous, send := statsSummaryChanges(nil, snapshot, summary, false)
	if !send || !previous.Reset || previous.Validate() != nil {
		t.Fatalf("expected a valid initial summary reset, got %+v", previous)
	}
	snapshot.Totals.Cost = new(int64(10))
	if _, send := statsSummaryChanges(&previous, snapshot, summary, false); send {
		t.Fatal("unchanged values announced again")
	}
	for _, tc := range []struct {
		name string
		edit func(*proto.StatsChangedParams, *proto.StatsSummary)
	}{
		{"OTel", func(p *proto.StatsChangedParams, _ *proto.StatsSummary) { p.OTel = proto.StatsOTelOn }},
		{"totals", func(p *proto.StatsChangedParams, _ *proto.StatsSummary) { p.Totals.Cost = new(int64(11)) }},
		{"summary", func(_ *proto.StatsChangedParams, s *proto.StatsSummary) { s.Turns++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, nextSummary := snapshot, summary
			tc.edit(&next, &nextSummary)
			event, send := statsSummaryChanges(&previous, next, nextSummary, false)
			if !send || event.Reset || event.Validate() != nil {
				t.Fatalf("expected a valid summary update, got %+v", event)
			}
		})
	}
}
