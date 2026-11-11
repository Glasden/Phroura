package app

import (
	"errors"
	"time"

	"phroura/internal/deploy"
	"phroura/internal/deploy/helperbin"
	"phroura/internal/ui/view"
)

// deployHelper starts on the UI thread. Connection identity and cancellation
// guard every posted update, including progress and results of a retry.
// It reports whether a deployment started.
func (a *App) deployHelper(c *connection) bool {
	if !a.live(c) || c.deploying || c.serveClosing || a.setup != nil && a.setup.c == c && a.setup.busy {
		return false
	}
	oldSetup := a.setup
	a.resetSetup(c)
	if oldSetup != nil && oldSetup.c == c {
		a.setup.home, a.setup.tmux = oldSetup.home, oldSetup.tmux
	}
	c.serveBarrier()
	c.deploying = true
	a.m.Helper = view.Helper{State: view.HelperPending}
	a.worker(func() {
		var last time.Time
		progress := func(p deploy.Progress) {
			finished := p.Total > 0 && p.Sent >= p.Total
			if !finished && !last.IsZero() && time.Since(last) < 100*time.Millisecond {
				return
			}
			last = time.Now()
			a.o.Platform.Post(func() {
				if !a.shutdown && a.current == c && c.ctx.Err() == nil {
					fraction := float64(0)
					if p.Total > 0 {
						fraction = min(1, max(0, float64(p.Sent)/float64(p.Total)))
					}
					a.m.Helper = view.Helper{State: view.HelperDeploying, Version: p.Version, Arch: p.Arch, Progress: fraction}
				}
			})
		}
		var r deploy.Result
		var err error
		if a.o.Deploy != nil {
			r, err = a.o.Deploy(c.ctx, c.client, progress)
		} else {
			r, err = deploy.Ensure(c.ctx, c.client, deploy.Options{Builds: helperbin.Builds(), BinDir: a.o.BinDir, Progress: progress, Logf: a.o.Logf})
		}
		if c.ctx.Err() != nil {
			return
		}
		if err != nil {
			a.logf("helper deployment failed (%T)", err)
		} else {
			state := "up to date"
			if r.Deployed {
				state = "uploaded"
			}
			a.logf("helper ready (%s, %s)", r.Arch, state)
		}
		a.o.Platform.Post(func() {
			if !a.shutdown && a.current == c && c.ctx.Err() == nil {
				c.deploying = false
				var unsupported *deploy.UnsupportedError
				switch {
				case err == nil:
					a.m.Helper = view.Helper{State: view.HelperReady, Version: r.Version, Arch: r.Arch}
					// Channel B runs the helper, so it starts after it
					// (protocol §1).
					a.setup.helper = r.Path
					a.startServe(c, r.Path)
					a.checkSetup(true)
				case errors.As(err, &unsupported):
					a.m.Helper = view.Helper{State: view.HelperUnsupported, Arch: unsupported.System}
				default:
					a.m.Helper = view.Helper{State: view.HelperFailed}
				}
				// The tabs of a reconnection, and those remembered from the
				// last run, wait for the helper's check, whatever its outcome.
				if err != nil || r.Path == "" {
					c.finishServeAttempt()
				}
				c.helperChecked = true
				a.runRestore(c)
				a.updateConnected(c)
			}
		})
	})
	return true
}
