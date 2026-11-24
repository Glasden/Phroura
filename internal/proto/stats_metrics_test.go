package proto

import (
	"testing"
	"time"
)

func TestStatsRequestMetrics(t *testing.T) {
	const end = "2026-11-23T10:00:03Z"
	measured := StatsRequest{StatsRequestData: StatsRequestData{
		End: end, TTFT: 1001, TTFTKind: StatsTTFTMeasured, DurationMs: 3001,
		StatsTokenCounts: StatsTokenCounts{Output: 40},
	}}
	derived := StatsRequest{StatsRequestData: StatsRequestData{
		Start: "2026-11-23T10:00:00.500Z", End: end, TTFT: 2000, TTFTKind: StatsTTFTDerived,
		StatsTokenCounts: StatsTokenCounts{Output: 50},
	}}
	if got, want := StatsRequestStart(&measured), statsTestTime(t, end).Add(-3001*time.Millisecond); !got.Equal(want) {
		t.Errorf("inferred start = %v, want %v", got, want)
	}
	if got, want := StatsRequestStart(&derived), statsTestTime(t, derived.Start); !got.Equal(want) {
		t.Errorf("recorded start = %v, want %v", got, want)
	}
	if got := StatsRequestDuration(&derived); got != 2500*time.Millisecond {
		t.Errorf("duration = %v, want 2.5s", got)
	}
	if got := StatsRequestTTFT(&measured); got != 1001*time.Millisecond {
		t.Errorf("TTFT = %v, want 1.001s", got)
	}
	if got, ok := StatsRequestSpeed(&measured); !ok || got != 20 {
		t.Errorf("speed = %v, %v, want 20, true", got, ok)
	}

	wholeTurn, failed, noTTFT, negativeTTFT, noOutput, tooShort := measured, measured, measured, measured, measured, measured
	wholeTurn.TTFTKind = StatsTTFTTurn
	failed.Error = &StatsRequestError{}
	noTTFT.TTFT = 0
	negativeTTFT.TTFT = -1
	noOutput.Output, noOutput.TTFT = 0, 2001
	tooShort.DurationMs, tooShort.TTFT = 3000, 3000
	for _, r := range []StatsRequest{wholeTurn, failed, noTTFT, negativeTTFT, noOutput, tooShort} {
		if speed, ok := StatsRequestSpeed(&r); ok || speed != 0 {
			t.Errorf("invalid speed = %v, %v for %+v", speed, ok, r)
		}
	}
	requests := []StatsRequest{tooShort, derived, wholeTurn, measured, failed, noTTFT, negativeTTFT, noOutput}
	if got, want := SummarizeStatsRequests(requests), (StatsSummary{TTFT: 2000.5, Speed: 60}); got != want {
		t.Errorf("summary = %+v, want %+v", got, want)
	}
	if got := SummarizeStatsRequests(nil); got != (StatsSummary{}) {
		t.Errorf("empty summary = %+v", got)
	}
	if got := StatsQuantile([]float64{10, 30, 80}, .25); got != 20 {
		t.Errorf("quantile = %v, want 20", got)
	}
}
