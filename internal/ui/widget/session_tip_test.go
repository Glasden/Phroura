package widget

import (
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// §9.2: an idle agent's tooltip line says for how long, in its largest
// whole unit, when its hook told when it went idle.
func TestSessionTipIdle(t *testing.T) {
	msgs := locales.In("en")
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		since time.Time
		want  string
	}{
		{time.Time{}, "Claude Code"},
		{now.Add(-20 * time.Second), "Claude Code · idle"},
		{now.Add(-5*time.Minute - 30*time.Second), "Claude Code · idle for 5 minutes"},
		{now.Add(-61 * time.Minute), "Claude Code · idle for 1 hour"},
		{now.Add(-50 * time.Hour), "Claude Code · idle for 2 days"},
	} {
		s := Session{Name: "ph-a-1", State: SessionIdle, Status: "Claude Code", IdleSince: tc.since}
		if got := sessionTip(msgs, s, now); got != "ph-a-1\n"+tc.want {
			t.Errorf("idle since %v: %q", tc.since, got)
		}
	}
	running := Session{Name: "ph-a-1", State: SessionRunning, Status: "Claude Code", IdleSince: now.Add(-time.Hour)}
	if got := sessionTip(msgs, running, now); got != "ph-a-1\nClaude Code" {
		t.Errorf("running: %q", got)
	}
}
