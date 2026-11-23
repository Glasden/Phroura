package widget

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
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

// §9.2: what Phroura knows of a child takes the status's place, unquoted: the
// quotes are for what an agent said.
func TestSessionTipNote(t *testing.T) {
	msgs := locales.In("en")
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		note SessionNote
		want string
	}{
		{SessionNoteNoSignal, msgs.SessionNoSignal()},
		{SessionNoteTurnFailed, msgs.SessionTurnFailed()},
		{SessionNoteChildError, msgs.SessionChildError()},
		{SessionNoteLaunchFailed, msgs.SessionLaunchFailed()},
		{SessionNoteNone, msgs.SessionQuote("Claude Code")},
	} {
		s := Session{Name: "ph-a-1", State: SessionWaiting, Status: "Claude Code", Note: tc.note}
		if got := sessionTip(msgs, s, now); got != "ph-a-1\n"+tc.want {
			t.Errorf("note %d: %q", tc.note, got)
		}
	}
}

// §9.2: the tooltip goes by the titles the rows show, the session's and its
// parent's, not by the names tmux has for them.
func TestSessionTipTitles(t *testing.T) {
	msgs := locales.In("en")
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	s := Session{Name: "ph-a-1", Title: "Quota slots", State: SessionRunning, Status: "Claude Code"}
	if got := sessionTip(msgs, s, now); got != "Quota slots\nClaude Code" {
		t.Errorf("titled: %q", got)
	}
	child := Session{Name: "ph-a-2", Parent: "ph-a-1", ParentTitle: "Quota slots", Child: "auth", State: SessionIdle}
	if got := sessionTip(msgs, child, now); got != "auth\n"+msgs.SessionChildOf("Quota slots") {
		t.Errorf("child of a titled parent: %q", got)
	}
}

// TestSessionTipDelegation: a delegated child's tooltip says its round and
// verdict, the sub-agent's claim as its own, and a parent's how many results
// nobody picked up (ADR-0027); the parent's row has its dot for them, below a
// running parent's spinner.
func TestSessionTipDelegation(t *testing.T) {
	msgs := locales.In("en")
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	child := Session{Name: "ph-a-2", Parent: "ph-a-1", Child: "auth", State: SessionIdle, Round: 3, Verdict: SessionVerdictClaimed}
	if got, want := sessionTip(msgs, child, now), "auth\n"+msgs.SessionChildOf("ph-a-1")+"\nRound 3: Says done"; got != want {
		t.Errorf("child tip %q, want %q", got, want)
	}
	child.Verdict = SessionVerdictNone
	if got := sessionTip(msgs, child, now); got != "auth\n"+msgs.SessionChildOf("ph-a-1")+"\nRound 3" {
		t.Errorf("child tip without a verdict %q", got)
	}
	parent := Session{Name: "ph-a-1", State: SessionIdle, Unclaimed: 2}
	if got := sessionTip(msgs, parent, now); got != "ph-a-1\n2 delegations' results have not been picked up" {
		t.Errorf("parent tip %q", got)
	}
	if sessionMarker(parent) != markUpdated {
		t.Error("an idle parent with unclaimed results has no dot")
	}
	parent.State = SessionRunning
	if sessionMarker(parent) != markRunning {
		t.Error("unclaimed results hid a running parent's spinner")
	}
	tok := theme.Resolve(false, ui.Preferences{}, theme.Settings{})
	if SessionVerdictTone(tok, SessionVerdictNeedsUser) != tok.Color.AccentInk || SessionVerdictTone(tok, SessionVerdictClaimed) != tok.Color.Text {
		t.Error("only needing the user has the accent; a claim is plain text")
	}
}
