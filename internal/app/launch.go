package app

import (
	"context"
	"reflect"
	"slices"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// launchSettings projects only settings the user edits, never roots learned from hooks.
func launchSettings(s view.Settings) proto.LaunchSetParams {
	p := proto.LaunchSetParams{Agents: []proto.LaunchConfig{}, Order: []string{}}
	for _, ag := range s.Agents {
		if _, ok := proto.DefaultLaunch(ag.Kind); !ok {
			continue
		}
		p.Agents = append(p.Agents, proto.LaunchConfig{Kind: ag.Kind,
			Command: ag.LaunchCommand(), Resume: ag.ResumeCommand(), Roots: sessionRoots(ag.Roots, nil)})
	}
	for _, kind := range s.Quick {
		if slices.ContainsFunc(p.Agents, func(a proto.LaunchConfig) bool { return a.Kind == kind }) && !slices.Contains(p.Order, kind) {
			p.Order = append(p.Order, kind)
		}
	}
	return p
}

// syncLaunchSettings publishes once per serve hello and after relevant settings edits.
// UI state is captured here; RPCs run in a worker. Attempts are serialized so an
// older command cannot overwrite an edit made while its publication was in flight.
func (a *App) syncLaunchSettings() {
	c := a.current
	// A server whose settings are not decided yet keeps what its launch.json
	// has until they are (ADR-0086 §6).
	if c == nil || !a.live(c) || !c.launchReady || c.launchBusy || a.m.ServerCard != nil {
		return
	}
	p := launchSettings(a.m.Settings)
	if c.launchSent != nil && reflect.DeepEqual(*c.launchSent, p) {
		return
	}
	c.launchSent = &p
	if p.Validate() != nil {
		// Never include commands, paths, or server error text in the log.
		a.logf("launch settings not published: invalid settings")
		return
	}
	serve := c.serveClient()
	if serve == nil {
		return
	}
	c.launchBusy = true
	epoch := c.launchEpoch
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		_, err := serve.LaunchSet(ctx, p)
		cancel()
		if err != nil {
			a.logf("launch settings publish failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			c.launchBusy = false
			if epoch != c.launchEpoch {
				c.launchSent = nil
			}
			a.syncLaunchSettings()
		})
	})
}
