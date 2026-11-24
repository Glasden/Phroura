package helper

import (
	"slices"
	"testing"

	"phroura/internal/proto"
)

func TestAgyStatuslineQuota(t *testing.T) {
	const fiveHours = `{"remaining_fraction":0.75,"reset_time":"2026-11-12T17:41:22.789+08:00"}`
	const weekly = `{"remaining_fraction":0.125,"reset_time":"2026-11-18T10:14:39Z"}`
	five := proto.UsageLimit{Window: 300, Used: 25, ResetsAt: "2026-11-12T09:41:22Z"}
	week := proto.UsageLimit{Window: 10080, Used: 87.5, ResetsAt: "2026-11-18T10:14:39Z"}
	for _, tc := range []struct {
		name, quota string
		want        []proto.UsageLimit
	}{
		{"both", `{"gemini-weekly":` + weekly + `,"gemini-5h":` + fiveHours + `,"3p-5h":` + weekly + `}`, []proto.UsageLimit{five, week}},
		{"third party only", `{"3p-5h":` + fiveHours + `,"3p-weekly":` + weekly + `}`, nil},
		{"independent windows", `{"gemini-5h":true,"gemini-weekly":` + weekly + `}`, []proto.UsageLimit{week}},
		{"invalid reset", `{"gemini-5h":{"remaining_fraction":1,"reset_time":"tomorrow"}}`, nil},
		{"not an object", `[1,2]`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseAgyStatuslineQuota([]byte(tc.quota)); !slices.Equal(got, tc.want) {
				t.Fatalf("limits %+v, want %+v", got, tc.want)
			}
		})
	}
	for _, raw := range []string{"-0.01", "1.01", "true", `"1"`, `"NaN"`, "null", "1e999"} {
		quota := `{"gemini-5h":{"remaining_fraction":` + raw + `,"reset_time":"2026-11-12T09:41:22Z"}}`
		if got := parseAgyStatuslineQuota([]byte(quota)); len(got) != 0 {
			t.Errorf("accepted remaining fraction %s", raw)
		}
	}
}
