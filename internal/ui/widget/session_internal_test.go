package widget

import (
	"testing"
	"time"
)

// A spinner with no start turns too: from the zero time, Sub saturates and
// every frame drew the arc in the same place (Windows, 2026-11-08).
func TestCycleTurnsWithoutAStart(t *testing.T) {
	period := time.Second
	now := time.Date(2026, 11, 8, 8, 0, 0, 0, time.UTC)
	for _, since := range []time.Time{{}, now.Add(-time.Hour)} {
		a, b := cycle(now, since, period), cycle(now.Add(period/4), since, period)
		d := b - a
		if d < 0 {
			d++
		}
		if d < .24 || d > .26 {
			t.Errorf("since %v: a quarter period moved the phase from %v to %v", since, a, b)
		}
	}
}

// §9.2: a row shows one marker, the first that applies of a request of
// Phroura's waiting, the agent waiting, an error, the agent running and
// what happened unseen; a resumable row shows its Resume button instead.
func TestSessionMarker(t *testing.T) {
	for _, tc := range []struct {
		s    Session
		want marker
	}{
		{Session{State: SessionPending, Updated: true}, markPending},
		{Session{State: SessionWaiting, Unread: 2}, markWaiting},
		{Session{State: SessionError, Updated: true}, markError},
		{Session{State: SessionRunning, Updated: true}, markRunning},
		{Session{State: SessionIdle, Updated: true}, markUpdated},
		{Session{State: SessionIdle, Unread: 1}, markUpdated},
		{Session{State: SessionShell, Updated: true}, markUpdated},
		{Session{State: SessionIdle}, markNone},
		{Session{State: SessionShell}, markNone},
		{Session{State: SessionResumable, Updated: true, Unread: 3}, markNone},
	} {
		if got := sessionMarker(tc.s); got != tc.want {
			t.Errorf("%+v: marker %d, want %d", tc.s, got, tc.want)
		}
	}
}
