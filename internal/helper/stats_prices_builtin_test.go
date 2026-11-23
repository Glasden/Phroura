package helper

import (
	"testing"
	"time"

	"phroura/internal/proto"
)

// TestStatsBuiltinPrices checks the embedded table against the pages it was
// copied from, a few prices each, and that a dated or bracketed ID finds it.
func TestStatsBuiltinPrices(t *testing.T) {
	if len(statsBuiltinPrices.Models) == 0 {
		t.Fatal("embedded price table is empty")
	}
	for model, segments := range statsBuiltinPrices.Models {
		for _, s := range segments {
			if s.Source == "" || s.CopiedAt == "" || s.From == "" {
				t.Errorf("%s: segment without source, copiedAt or from", model)
			}
		}
	}
	at := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		model         string
		input, output float64
	}{
		{"claude-opus-5-5", 4, 20},
		{"claude-fable-5-2", 8, 40},
		{"claude-sonnet-4-5-20250929", 3, 15},
		{"claude-opus-4-1-20250805", 15, 75},
		{"claude-opus-5-5[1m]", 4, 20},
		{"gpt-6.2-sol", 2, 10},
		{"gpt-6-luna", 0.1, 0.5},
	} {
		p, ok := statsBuiltinPrices.Lookup(tc.model, at)
		if !ok || p.Input == nil || p.Output == nil || *p.Input != tc.input || *p.Output != tc.output {
			t.Errorf("%s: got %+v, %v; want input %v output %v", tc.model, p, ok, tc.input, tc.output)
		}
	}
	if _, ok := statsBuiltinPrices.Lookup("gemini-3-pro", at); ok {
		t.Error("an unlisted model has a price")
	}
	var _ proto.StatsPrices = statsBuiltinPrices
}
