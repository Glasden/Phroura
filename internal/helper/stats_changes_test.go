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
