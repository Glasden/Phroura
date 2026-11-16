package app

import (
	"context"
	"time"

	"phroura/internal/fsx"
	"phroura/internal/textsafe"
	"phroura/internal/ui/view"
)

// Updates installs the builds of the dev channel (ADR-0036). It is nil in
// builds without the channel: nothing checks, nothing shows.
type Updates interface {
	// Check asks the server files reads for a build newer than the running
	// one. It blocks; call it in a worker.
	Check(ctx context.Context, files *fsx.Client) (UpdateCheck, error)
	// Relaunch quits the terminal as the tray's Quit does, and starts the
	// installed build. UI thread.
	Relaunch()
}

// UpdateCheck is what a check found.
type UpdateCheck struct {
	// Unpublished: nothing was ever published on the server.
	Unpublished bool
	// Offer is the newer build; nil when there is none.
	Offer *UpdateOffer
}

// UpdateOffer is a newer build on the server.
type UpdateOffer struct {
	// Version and Notes come from the server's manifest.
	Version, Notes string
	// Install downloads the build over the connection it was found on,
	// checks its signature and puts it in place of the running one, which
	// keeps running. It blocks; call it in a worker.
	Install func(ctx context.Context, progress func(done, total int64)) error
}

// updateInterval is how often a connected terminal checks again.
const updateInterval = 30 * time.Minute

// updateState is the dev channel's state on the UI thread.
type updateState struct {
	// conn is the connection checked on, and offer what its server has:
	// the offer installs over that connection only.
	conn  *connection
	offer *UpdateOffer
	// checking: a check runs; generation tells its answer from a later
	// one's, and from one after a disconnection.
	checking   bool
	generation uint64
	stopTimer  func()
}

// updateConnected checks c's server once its helper is checked, and every
// updateInterval from then on. UI thread.
func (a *App) updateConnected(c *connection) {
	if a.o.Updates == nil || a.update.conn == c {
		return
	}
	a.update.conn = c
	a.checkUpdate()
}

// updateDisconnected forgets what the connection's server offered: its
// files are closed with it. An install that runs fails with the connection.
// UI thread.
func (a *App) updateDisconnected() {
	u := &a.update
	if a.o.Updates == nil {
		return
	}
	if u.stopTimer != nil {
		u.stopTimer()
		u.stopTimer = nil
	}
	u.conn, u.offer = nil, nil
	if u.checking {
		u.checking = false
		u.generation++
	}
	switch a.m.Update.State {
	case view.UpdateInstalling, view.UpdateRestarting:
	default:
		a.m.Update = view.Update{State: view.UpdateUnknown}
	}
}

// checkUpdate asks the server for a newer build, as the user asked or the
// timer did. UI thread.
func (a *App) checkUpdate() {
	u := &a.update
	c := a.current
	if a.o.Updates == nil || c == nil || !a.live(c) || u.checking {
		return
	}
	switch a.m.Update.State {
	case view.UpdateInstalling, view.UpdateRestarting:
		return
	}
	if u.stopTimer != nil {
		u.stopTimer()
		u.stopTimer = nil
	}
	u.conn = c
	u.checking = true
	u.generation++
	generation := u.generation
	if !a.m.Update.Offered() {
		a.m.Update = view.Update{State: view.UpdateChecking}
	}
	updates, files := a.o.Updates, c.files
	a.worker(func() {
		found, err := updates.Check(c.ctx, files)
		a.o.Platform.Post(func() {
			if !a.live(c) || u.generation != generation {
				return
			}
			u.checking = false
			u.stopTimer = a.after(updateInterval, func() {
				u.stopTimer = nil
				a.checkUpdate()
			})
			installing := a.m.Update.State == view.UpdateInstalling || a.m.Update.State == view.UpdateRestarting
			switch {
			case installing:
			case err != nil:
				// The server's words stay out of the log (fsx cleans them,
				// and only the type is written).
				a.logf("update check failed (%T)", err)
				if !a.m.Update.Offered() {
					a.m.Update = view.Update{State: view.UpdateCheckFailed}
				}
			case found.Offer != nil:
				u.offer = found.Offer
				a.m.Update = view.Update{State: view.UpdateAvailable, Version: found.Offer.Version, Notes: found.Offer.Notes}
				a.logf("update available (%s)", textsafe.Line(found.Offer.Version, 40))
			case found.Unpublished:
				u.offer = nil
				a.m.Update = view.Update{State: view.UpdateUnpublished}
			default:
				u.offer = nil
				a.m.Update = view.Update{State: view.UpdateCurrent}
			}
		})
	})
}

// installUpdate installs the offered build and starts it: only the user's
// click gets here (ADR-0036). UI thread.
func (a *App) installUpdate() {
	u := &a.update
	c := a.current
	if a.o.Updates == nil || u.offer == nil || u.conn != c || c == nil || !a.live(c) {
		return
	}
	switch a.m.Update.State {
	case view.UpdateAvailable, view.UpdateInstallFailed:
	default:
		return
	}
	// Installing restarts the window.
	if !a.unsavedAsk(nil, a.installUpdate) {
		return
	}
	offer := u.offer
	u.generation++
	u.checking = false
	generation := u.generation
	a.m.Update.State, a.m.Update.Progress = view.UpdateInstalling, 0
	a.logf("update install started (%s)", textsafe.Line(offer.Version, 40))
	updates := a.o.Updates
	a.worker(func() {
		last := -1
		err := offer.Install(c.ctx, func(done, total int64) {
			if total <= 0 {
				return
			}
			percent := int(min(max(done*100/total, 0), 100))
			if percent == last {
				return
			}
			last = percent
			a.o.Platform.Post(func() {
				if !a.shutdown && a.m.Update.State == view.UpdateInstalling {
					a.m.Update.Progress = float64(percent) / 100
				}
			})
		})
		a.o.Platform.Post(func() {
			if a.shutdown || a.m.Update.State != view.UpdateInstalling {
				return
			}
			if err != nil {
				a.logf("update install failed (%T)", err)
				a.m.Update.State = view.UpdateInstallFailed
				// Lost with its connection, the offer comes back from the
				// next check, which waited for the install.
				if u.offer == nil && !u.checking {
					a.checkUpdate()
				}
				return
			}
			a.logf("update installed, relaunching")
			a.m.Update.State = view.UpdateRestarting
			// A check answered meanwhile has nothing to change.
			if u.generation == generation {
				u.generation++
			}
			updates.Relaunch()
		})
	})
}
