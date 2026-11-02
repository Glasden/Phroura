package widget

import "testing"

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
