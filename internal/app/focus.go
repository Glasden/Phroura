package app

import (
	"slices"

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

// syncFocusReports says to each terminal's program where the focus is, after a
// frame (ADR-0119): a terminal built in it has it as its view does, with the
// window's; a session whose Chat shows has it while the window does, the Chat
// standing for the agent's TUI; one that doesn't show has none. Only after a
// frame: the App's other AfterFrame calls build no terminal. UI thread.
func (a *App) syncFocusReports() {
	if a.shutdown {
		return
	}
	visible := a.m.VisibleSessions()
	window := a.o.Platform.Focused()
	for name, tab := range a.terminals {
		in := false
		switch {
		case tab.focusShown != nil:
			in = *tab.focusShown
		case a.m.ChatOn(name) && slices.Contains(visible, name):
			in = window
		}
		tab.focusShown = nil
		tab.focus.set(in)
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
