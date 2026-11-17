package app

import "phroura/internal/ui/view"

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

// WindowFocused forwards focus to the window's current host. UI thread.
func (s *Shell) WindowFocused() {
	if !s.shutdown && s.app != nil {
		s.app.WindowFocused()
	}
}
