package app

import (
	"slices"
	"time"

	"phroura/internal/ui/view"
)

// WindowFocused takes the session in front of the user as seen (DESIGN
// §9.2), and retries at once while a reconnect waits for its next attempt
// (ADR-0005), as the user is back. UI thread.
func (a *App) WindowFocused() {
	if a.shutdown {
		return
	}
	a.seeShown()
	a.syncIcon()
	if a.manager == nil || a.m.Host.State != view.ConnReconnecting || a.m.Host.RetryIn <= 0 {
		return
	}
	// The state shown may be a moment old: the wait may have just ended in a
	// dial, or the round been given up. RetryWaiting judges the manager's own
	// state as it handles the request, and does nothing outside the wait. The
	// countdown stops here, until the next notification says where things are.
	a.retryGeneration++
	if a.retryTimer != nil {
		a.retryTimer()
		a.retryTimer = nil
	}
	a.m.Host.RetryIn = 0
	a.manager.RetryWaiting()
}

// focusGrace is how long a session the user last saw stays theirs to its
// program (ADR-0123): one left for another, or for another window, as work
// goes on in parallel, still gets its agent's suggestions, and its recap once
// it has been left this long.
const focusGrace = 30 * time.Minute

// syncFocusReports says to each terminal's program where the focus is, after a
// frame (ADR-0119, ADR-0123): a session shows while the window has the
// keyboard and shows this server, as its terminal was built in the frame or
// its Chat, standing for the agent's TUI, shows in a pane. Only after a frame:
// the App's other AfterFrame calls build no terminal. UI thread.
func (a *App) syncFocusReports() {
	if a.shutdown {
		return
	}
	visible := a.m.VisibleSessions()
	window := a.o.Platform.Focused()
	now := a.now().Round(0)
	for name, tab := range a.terminals {
		seen := window && (tab.focusBuilt || a.m.ChatOn(name) && slices.Contains(visible, name))
		if seen || tab.focusSeen {
			// It shows, or did till this frame, which may come long after the last
			// one: its half hour starts now.
			a.focusSaw(name, now)
		}
		tab.focusSeen, tab.focusBuilt = seen, false
	}
	a.applyFocusReports()
}

// applyFocusReports reports the focus in each session that shows, as the last
// frame said, or did within focusGrace, and waits for the next of the others
// to go out of it. The wait reads the window again: a frame saying that it
// went to the back may not have come. Wall clock: a sleep of the computer
// counts as time away. UI thread.
func (a *App) applyFocusReports() {
	if a.shutdown {
		return
	}
	now := a.now().Round(0)
	window := a.o.Platform.Focused()
	for name, tab := range a.terminals {
		if tab.focusSeen {
			// Showing as the last frame said, or till now, the window gone to the back.
			a.focusSaw(name, now)
			tab.focusSeen = window
		}
	}
	var due time.Time
	for name, at := range a.focusSeenAt {
		end := at.Add(focusGrace)
		if !now.Before(end) {
			delete(a.focusSeenAt, name)
			continue
		}
		if tab := a.terminals[name]; tab != nil && !tab.focusSeen && (due.IsZero() || end.Before(due)) {
			due = end
		}
	}
	for name, tab := range a.terminals {
		_, in := a.focusSeenAt[name]
		tab.focus.set(in)
	}
	if due.Equal(a.focusDue) {
		return
	}
	a.stopFocusTimer()
	if due.IsZero() {
		return
	}
	a.focusDue = due
	gen := a.focusGen
	a.focusTimer = a.after(due.Sub(now), func() {
		if gen != a.focusGen {
			// Stopped as it ended, its call already on the way.
			return
		}
		a.focusTimer, a.focusDue = nil, time.Time{}
		a.applyFocusReports()
	})
}

// focusSaw notes that a session showed at now. UI thread.
func (a *App) focusSaw(name string, now time.Time) {
	if a.focusSeenAt == nil {
		a.focusSeenAt = map[string]time.Time{}
	}
	a.focusSeenAt[name] = now
}

// stopFocusTimer stops the wait applyFocusReports set. UI thread.
func (a *App) stopFocusTimer() {
	if a.focusTimer != nil {
		a.focusTimer()
	}
	a.focusGen++
	a.focusTimer, a.focusDue = nil, time.Time{}
}

// focusRename keeps when a session showed under its new name. UI thread.
func (a *App) focusRename(old, name string) {
	at, ok := a.focusSeenAt[old]
	delete(a.focusSeenAt, old)
	delete(a.focusSeenAt, name)
	if ok {
		a.focusSeenAt[name] = at
	}
}

// behind reports that the window shows another server's App (ADR-0088 §2):
// none of this one's sessions shows in a pane then.
func (a *App) behind() bool {
	b, ok := a.o.Platform.(interface{ Behind() bool })
	return ok && b.Behind()
}

// paneSessions are the sessions in the window's panes (protocol §5.6): the
// visible ones, this server's terminals that show, whether the window's
// current server is this one or not (ADR-0089 §4).
func (a *App) paneSessions() []string { return a.m.VisibleSessions() }

// inFront reports whether session is the one the window shows, its content
// no news: not while the window shows another server.
func (a *App) inFront(session string) bool { return session == a.m.Shown && !a.behind() }

// WindowFocused forwards focus to the window's servers: the current one's
// session in front is seen, and every server's reconnect waiting retries at
// once (ADR-0088). UI thread.
func (s *Shell) WindowFocused() {
	if s.shutdown {
		return
	}
	for _, a := range s.apps {
		a.WindowFocused()
	}
}
