package view

import (
	"testing"
	"time"

	"glaterm/internal/ui/locales"
)

// TestRequestOutcomes checks how the activity stream records a closed
// request: the user's decision, or the agent, the clock or the connection
// ending it. Only an allowed request is green, none is a Warning: nothing
// about a closed request waits for the user (§5.3).
func TestRequestOutcomes(t *testing.T) {
	tx := locales.In("en")
	action := tx.ConfirmTunnel()
	for _, tc := range []struct {
		name    string
		outcome RequestOutcome
		allowed bool
		reason  string
		title   string
		decided bool
	}{
		{"allowed", OutcomeAllowed, true, "", tx.ActivityAllowed(action), true},
		{"denied", OutcomeDenied, false, "denied", tx.ActivityDenied(action), true},
		{"withdrawn", OutcomeCancelled, false, "cancelled", tx.ActivityWithdrawn(action), false},
		{"cancelled by the user", OutcomeUserCancelled, false, "cancelled", tx.ActivityCancelled(action), true},
		{"session closed", OutcomeSessionClosed, false, "session_closed", tx.ActivitySessionClosed(action), false},
		{"expired", OutcomeExpired, false, "expired", tx.ActivityExpired(action), false},
		{"connection lost", OutcomeDisconnected, false, "connection_lost", tx.ActivityDisconnected(action), false},
		{"legacy allowed", OutcomeUnspecified, true, "", tx.ActivityAllowed(action), true},
		{"legacy denied", OutcomeUnspecified, false, "", tx.ActivityDenied(action), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var start time.Time
			tt, _, tok := run(t, func(now time.Time) *Model {
				start = now
				m := mainModel(t, "en", now, false)
				m.Drawer.Expanded = true
				m.Activity = append(m.Activity, Activity{Time: now, Session: m.Shown, Kind: ActDecided,
					Request: &Confirm{Method: ConfirmTunnel, Target: "10.0.3.12:5432"},
					Allowed: tc.allowed, Outcome: tc.outcome, Error: tc.reason, Decided: now})
				return m
			})
			tt.Frame()
			if !tt.HasText(tc.title) {
				t.Fatalf("no %q in %v", tc.title, tt.Texts())
			}
			at := clock("en", start)
			second := tx.ActivityClosedAt("10.0.3.12:5432", at)
			if tc.decided {
				second = tx.ActivityDecidedAt("10.0.3.12:5432", at)
			}
			if !tt.HasText(second) {
				t.Errorf("no %q in %v", second, tt.Texts())
			}
			_, col := activityIcon(tok, Activity{Kind: ActDecided, Allowed: tc.allowed, Outcome: tc.outcome, Error: tc.reason})
			switch {
			case col == tok.Color.Warning:
				t.Error("a closed request shows as a Warning")
			case tc.allowed != (col == tok.Color.Success):
				t.Errorf("green %v for allowed %v", col == tok.Color.Success, tc.allowed)
			}
		})
	}
}
