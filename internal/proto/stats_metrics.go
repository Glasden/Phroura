package proto

import (
	"math"
	"slices"
	"time"
)

// StatsRequestStart returns the request's start, or its end less its duration
// (Codex's OTel rows). It returns zero when neither is known (agy).
func StatsRequestStart(r *StatsRequest) time.Time {
	if r.Start != "" {
		return statsMetricTime(r.Start)
	}
	if r.DurationMs > 0 {
		return statsMetricTime(r.End).Add(-time.Duration(r.DurationMs) * time.Millisecond)
	}
	return time.Time{}
}

// StatsRequestDuration returns the request's duration, or zero when unknown.
func StatsRequestDuration(r *StatsRequest) time.Duration {
	if r.DurationMs > 0 {
		return time.Duration(r.DurationMs) * time.Millisecond
	}
	start := StatsRequestStart(r)
	if start.IsZero() {
		return 0
	}
	return max(statsMetricTime(r.End).Sub(start), 0)
}

func statsMetricTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// StatsRequestTTFT returns the time to first token, or zero for missing times,
// failed requests and measurements that cover a whole turn.
func StatsRequestTTFT(r *StatsRequest) time.Duration {
	if r.Error != nil || r.TTFT <= 0 || r.TTFTKind == StatsTTFTTurn {
		return 0
	}
	return time.Duration(r.TTFT) * time.Millisecond
}

// StatsRequestSpeed returns tokens per second from the first token to the end.
func StatsRequestSpeed(r *StatsRequest) (float64, bool) {
	ttft, duration := StatsRequestTTFT(r), StatsRequestDuration(r)
	if ttft <= 0 || r.Output <= 0 || duration <= ttft {
		return 0, false
	}
	return float64(r.Output) / (duration - ttft).Seconds(), true
}

// StatsQuantile returns the quantile f (0 to 1) of sorted values, linearly
// interpolated between neighbors. An empty slice has a quantile of zero.
func StatsQuantile(sorted []float64, f float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	x := f * float64(n-1)
	i := int(math.Floor(x))
	if i+1 >= n {
		return sorted[n-1]
	}
	return sorted[i] + (sorted[i+1]-sorted[i])*(x-float64(i))
}

// SummarizeStatsRequests computes the TTFT and speed medians for requests.
// The caller supplies turn and compaction counts from the record.
func SummarizeStatsRequests(requests []StatsRequest) StatsSummary {
	var ttfts, speeds []float64
	for i := range requests {
		r := &requests[i]
		if ttft := StatsRequestTTFT(r); ttft > 0 {
			ttfts = append(ttfts, float64(ttft.Milliseconds()))
		}
		if speed, ok := StatsRequestSpeed(r); ok {
			speeds = append(speeds, speed)
		}
	}
	slices.Sort(ttfts)
	slices.Sort(speeds)
	return StatsSummary{TTFT: StatsQuantile(ttfts, .5), Speed: StatsQuantile(speeds, .5)}
}
