package app

import (
	"context"
	"fmt"
	"net"
	"slices"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// tunnelState is a connection's tunnels as the panel shows them (DESIGN
// §9.11.6), the auto-close timers of agents' tunnels and the automatic
// forwards being made. UI thread; the manager's notifications only post
// back to it.
type tunnelState struct {
	manager  *tunnel.Manager
	observed bool
	snapshot proto.PortsSnapshot
	expiries map[string]*tunnelExpiry
	duration time.Duration
	forwards map[int]map[*portForward]struct{}
	// queued gathers the manager's notifications, one a connection opens
	// or closes, into one sync on the UI thread.
	queued atomic.Bool
}
type tunnelExpiry struct {
	since, at time.Time
	stop      func()
}
type portForward struct{ cancel context.CancelFunc }

func (a *App) watchTunnels(c *connection) {
	if c.tunnels == nil || c.tunnelState.manager == c.tunnels {
		return
	}
	c.tunnelState.manager = c.tunnels
	queued := &c.tunnelState.queued
	c.tunnels.OnChange(func() {
		if queued.Swap(true) {
			return
		}
		a.o.Platform.Post(func() {
			queued.Store(false)
			if a.live(c) {
				a.syncTunnels(c)
			}
		})
	})
	a.syncTunnels(c)
}

func (a *App) syncTunnels(c *connection) {
	if !a.live(c) || c.tunnels == nil {
		return
	}
	entries := c.tunnels.Entries()
	a.m.Tunnels = nil
	alive := map[string]bool{}
	for _, e := range entries {
		alive[e.ID] = true
		v := view.Tunnel{ID: e.ID, RemoteHost: e.RemoteHost, Remote: e.RemotePort, Local: e.LocalPort,
			Source: view.TunnelSource(e.Source), Session: e.Session, Conns: e.Conns}
		if x := c.tunnelState.expiries[e.ID]; x != nil {
			v.ClosesAt = x.at
		}
		a.m.Tunnels = append(a.m.Tunnels, v)
	}
	for id, x := range c.tunnelState.expiries {
		if !alive[id] {
			if x.stop != nil {
				x.stop()
			}
			delete(c.tunnelState.expiries, id)
		}
	}
	// Rebuild even historical ports: a later reappearance must not reuse a dead URL.
	for port, v := range c.ports {
		v.TunnelID, v.Local, v.LocalURL = "", 0, ""
		for _, e := range entries {
			if e.RemotePort == port && proto.IsLoopbackHost(e.RemoteHost) && (v.TunnelID == "" || e.RemoteHost == "localhost") {
				v.TunnelID, v.Local = e.ID, e.LocalPort
				v.LocalURL = fmt.Sprintf("http://localhost:%d", e.LocalPort)
				// Port clicks forward localhost, so prefer that tunnel when both exist.
				if e.RemoteHost == "localhost" {
					break
				}
			}
		}
		c.ports[port] = v
		if shown := a.visiblePort(port); shown != nil {
			shown.TunnelID, shown.Local, shown.LocalURL = v.TunnelID, v.Local, v.LocalURL
		}
	}
	a.syncPortPreviews()
}

func tunnelListening(e tunnel.Entry, snapshot proto.PortsSnapshot) bool {
	for _, p := range snapshot.Ports {
		if p.Port != e.RemotePort {
			continue
		}
		if e.RemoteHost == "localhost" {
			if p.Host == "127.0.0.1" || p.Host == "::1" || p.Host == "0.0.0.0" || p.Host == "::" {
				return true
			}
			continue
		}
		ip := net.ParseIP(e.RemoteHost)
		other := net.ParseIP(p.Host)
		if ip != nil && other != nil && (ip.Equal(other) || other.IsUnspecified() && (ip.To4() != nil) == (other.To4() != nil)) {
			return true
		}
	}
	return false
}

func (a *App) tunnelPorts(c *connection, snapshot proto.PortsSnapshot) {
	a.watchTunnels(c)
	s := &c.tunnelState
	if c.tunnels != nil {
		for _, e := range c.tunnels.Entries() {
			if e.Source != tunnel.Agent || !proto.IsLoopbackHost(e.RemoteHost) {
				continue
			}
			if tunnelListening(e, snapshot) {
				a.cancelTunnelExpiry(c, e.ID)
			} else if s.observed && tunnelListening(e, s.snapshot) && s.expiries[e.ID] == nil {
				if s.expiries == nil {
					s.expiries = map[string]*tunnelExpiry{}
				}
				s.expiries[e.ID] = &tunnelExpiry{since: a.now()}
				a.armTunnelExpiry(c, e.ID)
			}
		}
	}
	s.snapshot, s.observed = snapshot, true
	a.syncTunnels(c)
}

// tunnelsUnavailable stops the auto-close timers while channel B is not
// ready: the next snapshot only sets a baseline, so that a port is not
// taken as gone from what was not seen.
func (a *App) tunnelsUnavailable(c *connection) {
	c.tunnelState.observed = false
	for id := range c.tunnelState.expiries {
		a.cancelTunnelExpiry(c, id)
	}
	if a.live(c) {
		a.syncTunnels(c)
	}
}
func (a *App) cancelTunnelExpiry(c *connection, id string) {
	if x := c.tunnelState.expiries[id]; x != nil {
		if x.stop != nil {
			x.stop()
		}
		delete(c.tunnelState.expiries, id)
	}
}
func (a *App) armTunnelExpiry(c *connection, id string) {
	x := c.tunnelState.expiries[id]
	if x == nil {
		return
	}
	if x.stop != nil {
		x.stop()
		x.stop = nil
	}
	x.at = time.Time{}
	d := a.m.Settings.AgentTunnelCloseAfter
	if d <= 0 {
		return
	}
	x.at = x.since.Add(d)
	at := x.at
	x.stop = a.after(max(0, at.Sub(a.now())), func() {
		if !a.live(c) || c.tunnelState.expiries[id] != x || x.at != at {
			return
		}
		a.cancelTunnelExpiry(c, id)
		a.closeTunnel(c, id)
	})
}
func (a *App) syncTunnelSettings() {
	c := a.current
	if c == nil || !a.live(c) {
		return
	}
	if c.tunnelState.duration != a.m.Settings.AgentTunnelCloseAfter {
		c.tunnelState.duration = a.m.Settings.AgentTunnelCloseAfter
		for id := range c.tunnelState.expiries {
			a.armTunnelExpiry(c, id)
		}
		a.syncTunnels(c)
	}
}

func (a *App) closeTunnel(c *connection, id string) {
	if c.tunnels == nil || id == "" {
		return
	}
	a.cancelTunnelExpiry(c, id)
	a.worker(func() {
		c.tunnels.Close(id)
		a.o.Platform.Post(func() {
			if a.live(c) {
				a.syncTunnels(c)
			}
		})
	})
}

func (a *App) tunnelAction(action view.Action) {
	c := a.current
	if action.Kind == view.DoTunnelClose {
		if c != nil && a.live(c) {
			a.closeTunnel(c, action.ID)
		}
		return
	}
	if a.m.TunnelForm.Pending {
		return
	}
	a.m.TunnelForm.Error = view.TunnelOK
	host, err := tunnel.NormalizeHost(action.Host)
	if err != nil {
		a.tunnelError(view.TunnelInvalidHost)
		return
	}
	if action.Port < 1 || action.Port > 65535 {
		a.tunnelError(view.TunnelInvalidPort)
		return
	}
	if c == nil || !a.live(c) || c.tunnels == nil {
		a.tunnelError(view.TunnelUnavailable)
		return
	}
	a.watchTunnels(c)
	a.m.TunnelForm.Pending = true
	a.worker(func() {
		_, _, err := c.tunnels.EnsureFrom(c.ctx, host, action.Port, 0, tunnel.User, "")
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			a.m.TunnelForm.Pending = false
			if err != nil {
				a.tunnelError(view.TunnelFailed)
			}
			a.syncTunnels(c)
		})
	})
}

// tunnelError tells the New tunnel form what went wrong. What the form
// could only have sent while it showed (a bad host or port) it alone says;
// what comes later, as the server's refusal, a toast says too, for a panel
// closed in the meantime.
func (a *App) tunnelError(err view.TunnelError) {
	a.m.TunnelForm.Error = err
	switch err {
	case view.TunnelUnavailable:
		a.notify(view.NoticeError, view.NoticeTunnelUnavailable)
	case view.TunnelFailed:
		a.notify(view.NoticeError, view.NoticeTunnelFailed)
	}
}

// ignorePortTunnels cancels the automatic forwards being made to ports
// and closes their automatic tunnels; agents' and the user's stay.
func (a *App) ignorePortTunnels(c *connection, ports []int) {
	for port, forwards := range c.tunnelState.forwards {
		if slices.Contains(ports, port) {
			for f := range forwards {
				f.cancel()
			}
			delete(c.tunnelState.forwards, port)
		}
	}
	if c.tunnels == nil {
		return
	}
	for _, e := range c.tunnels.Entries() {
		if e.Source == tunnel.Auto && slices.Contains(ports, e.RemotePort) {
			a.closeTunnel(c, e.ID)
		}
	}
}
