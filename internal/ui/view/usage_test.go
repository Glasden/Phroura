package view

import (
	"strings"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// usageSample is a Claude account 1% into its 5 hours, ahead in its week,
// and a Codex one on a weekly limit only, as the Pro plan has.
func usageSample(now time.Time) []AgentUsage {
	return []AgentUsage{
		{Agent: "claude", At: now.Add(-20 * time.Second), Limits: []UsageLimit{
			{Window: 5 * time.Hour, Used: 1, ResetsAt: now.Add(4*time.Hour + 44*time.Minute)},
			{Window: 7 * 24 * time.Hour, Used: 41, ResetsAt: now.Add(4*24*time.Hour + 13*time.Hour + 14*time.Minute)},
		}},
		{Agent: "codex", At: now.Add(-3 * time.Minute), Limits: []UsageLimit{
			{Window: 7 * 24 * time.Hour, Used: 12.4, ResetsAt: now.Add(3*24*time.Hour + 20*time.Hour)},
		}},
	}
}

func TestUsageShown(t *testing.T) {
	now := time.Date(2026, 11, 12, 13, 46, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		l       UsageLimit
		percent int
		elapsed float64
		near    bool
		reset   bool
	}{
		{"a fifth gone", UsageLimit{Window: 5 * time.Hour, Used: 10, ResetsAt: now.Add(4 * time.Hour)}, 10, .2, false, false},
		{"rounded", UsageLimit{Window: time.Hour, Used: 12.5, ResetsAt: now.Add(time.Hour)}, 13, 0, false, false},
		{"not used up", UsageLimit{Window: time.Hour, Used: 99.6, ResetsAt: now.Add(time.Hour)}, 99, 0, true, false},
		{"used up", UsageLimit{Window: time.Hour, Used: 100, ResetsAt: now.Add(time.Minute)}, 100, 59. / 60, true, false},
		{"over", UsageLimit{Window: time.Hour, Used: 140, ResetsAt: now.Add(time.Minute)}, 100, 59. / 60, true, false},
		{"near", UsageLimit{Window: time.Hour, Used: 90, ResetsAt: now.Add(time.Minute)}, 90, 59. / 60, true, false},
		// A reset time too far for its window, as a clock running behind gives.
		{"before its start", UsageLimit{Window: time.Hour, Used: 5, ResetsAt: now.Add(2 * time.Hour)}, 5, 0, false, false},
		{"reset", UsageLimit{Window: time.Hour, Used: 80, ResetsAt: now}, 0, 0, false, true},
		{"no window", UsageLimit{Used: 80, ResetsAt: now.Add(time.Hour)}, 0, 0, false, true},
	} {
		s := usageOf(tc.l, now)
		if s.percent != tc.percent || s.near != tc.near || s.reset != tc.reset || s.elapsed < tc.elapsed-1e-9 || s.elapsed > tc.elapsed+1e-9 {
			t.Errorf("%s: %+v", tc.name, s)
		}
	}
}

func TestUsageLabels(t *testing.T) {
	tx := locales.In("en")
	for w, want := range map[time.Duration]string{5 * time.Hour: "5h", 7 * 24 * time.Hour: "7d", 90 * time.Minute: "90m", 24 * time.Hour: "1d"} {
		if got := usageLabel(tx, w); got != want {
			t.Errorf("label of %v: %q, want %q", w, got, want)
		}
	}
	for d, want := range map[time.Duration]string{
		30 * time.Second:                       "1 minute",
		42*time.Minute + time.Second:           "43 minutes",
		4*time.Hour + 42*time.Minute:           "4 h 42 min",
		4*24*time.Hour + 13*time.Hour + 5*60e9: "4 d 13 h",
	} {
		if got := usageLeft(tx, d); got != want {
			t.Errorf("left of %v: %q, want %q", d, got, want)
		}
	}
}

func TestUsageTip(t *testing.T) {
	tx := locales.In("en")
	now := time.Date(2026, 11, 12, 13, 46, 0, 0, time.UTC)
	u := usageSample(now)
	got := strings.Split(usageTip(tx, "en", u[0], now), "\n")
	want := []string{
		"Claude Code",
		"5 hours: 1% used, resets 6:30 PM (in 4 h 44 min)",
		"5% of the time gone, 4% behind an even pace",
		"7 days: 41% used, resets Tue 3:00 AM (in 4 d 13 h)",
		"35% of the time gone, 6% ahead of an even pace; at this rate used up Mon 2:20 AM",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Claude's tip:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// Several accounts name theirs; old numbers say how old; spent and
	// reset windows say so.
	old := AgentUsage{Agent: "codex", Home: "~/.codex-sub", At: now.Add(-25 * time.Minute), Limits: []UsageLimit{
		{Window: 5 * time.Hour, Used: 100, ResetsAt: now.Add(72 * time.Minute)},
		{Window: 7 * 24 * time.Hour, Used: 30, ResetsAt: now.Add(-time.Minute)},
	}}
	tip := usageTip(tx, "en", old, now)
	for _, s := range []string{"Codex · ~/.codex-sub", "5 hours: used up, back 2:58 PM (in 1 h 12 min)", "7 days: reset", "As of 25 minutes ago"} {
		if !strings.Contains(tip, s) {
			t.Errorf("tip lacks %q:\n%s", s, tip)
		}
	}
	if strings.Contains(tip, "% of the time gone") {
		t.Errorf("a pace for a spent or reset window:\n%s", tip)
	}
}

// Early in a window the rate so far says nothing yet: no time to run out.
func TestUsageTipProjectsLate(t *testing.T) {
	tx := locales.In("en")
	now := time.Date(2026, 11, 12, 13, 46, 0, 0, time.UTC)
	u := AgentUsage{Agent: "claude", At: now, Limits: []UsageLimit{{Window: 5 * time.Hour, Used: 6, ResetsAt: now.Add(4*time.Hour + 45*time.Minute)}}}
	tip := usageTip(tx, "en", u, now)
	if !strings.Contains(tip, "5% of the time gone, 1% ahead of an even pace") || strings.Contains(tip, "used up") {
		t.Errorf("tip:\n%s", tip)
	}
}
