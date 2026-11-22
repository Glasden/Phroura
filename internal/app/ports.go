package app

import (
	"fmt"
	"slices"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// These infrastructure services are rarely a development preview: the
// tunnel panel leaves them out, and the Tunnels settings name them.
func defaultIgnoredPort(port int) bool { return slices.Contains(view.DefaultIgnoredPorts, port) }

// applyPorts lists the server's ports in the tunnel panel (DESIGN §9.11.6),
// their listening addresses merged by number. Nothing is forwarded until
// the user asks (ADR-0094). All port model mutations run on the UI thread.
func (a *App) applyPorts(c *connection, snapshot proto.PortsSnapshot) {
	if !a.live(c) {
		return
	}
	seen := map[int]bool{}
	var ports []view.Port
	for _, p := range snapshot.Ports {
		if p.Port < 1 || p.Port > 65535 || p.PID == nil || *p.PID <= 0 || defaultIgnoredPort(p.Port) || seen[p.Port] {
			continue
		}
		seen[p.Port] = true
		ports = append(ports, view.Port{Remote: p.Port, Process: portText(p.Process), Command: portText(p.Cmdline), Dir: portText(p.CWD)})
	}
	slices.SortFunc(ports, func(a, b view.Port) int { return a.Remote - b.Remote })
	a.m.Ports = ports
	// Then the agents' tunnels by what listens, and the ports' tunnels.
	a.tunnelPorts(c, snapshot)
}

func portText(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (a *App) visiblePort(port int) *view.Port {
	for i := range a.m.Ports {
		if a.m.Ports[i].Remote == port {
			return &a.m.Ports[i]
		}
	}
	return nil
}

// previewPort is the user's click on a listed port: it forwards the port,
// reusing a tunnel there, and shows it in the session shown once
// forwarded. A tunnel failing says so: the click is the only way a port
// gets one now (ADR-0094).
func (a *App) previewPort(port int) {
	c := a.current
	if c == nil || !a.live(c) || c.tunnels == nil || a.visiblePort(port) == nil {
		return
	}
	a.watchTunnels(c)
	a.worker(func() {
		_, _, err := c.tunnels.EnsureFrom(c.ctx, proto.DefaultTunnelHost, port, 0, tunnel.User, "")
		if err != nil {
			a.logf("port forwarding failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			if err != nil {
				a.notify(view.NoticeError, view.NoticeTunnelFailed)
				return
			}
			a.syncTunnels(c)
			a.openPortPreview(port)
		})
	})
}

// openPortPreview runs after Ensure completes, so the session shown now
// owns the user's click, even if they switched sessions while it waited.
func (a *App) openPortPreview(port int) {
	a.AfterFrame()
	v := a.visiblePort(port)
	if v == nil || v.LocalURL == "" || a.m.Shown == "" {
		return
	}
	a.openUserPreview(chana.Preview{URL: v.LocalURL, Remote: port, Local: v.Local})
}

// previewTunnel is the user's Preview on a tunnel of the panel: one to
// the server's loopback shows in the session shown.
func (a *App) previewTunnel(id string) {
	c := a.current
	if c == nil || !a.live(c) || c.tunnels == nil {
		return
	}
	for _, e := range c.tunnels.Entries() {
		if e.ID == id && proto.IsLoopbackHost(e.RemoteHost) {
			a.openUserPreview(chana.Preview{URL: fmt.Sprintf("http://localhost:%d", e.LocalPort), Remote: e.RemotePort, Local: e.LocalPort})
			return
		}
	}
}

// openUserPreview selects or creates a preview in the session shown now.
// Callers may arrive without a port snapshot, including terminal links.
func (a *App) openUserPreview(p chana.Preview) bool {
	a.AfterFrame()
	if a.m.Shown == "" {
		return false
	}
	right := &a.m.Right
	i := slices.IndexFunc(right.Tabs, func(t view.RightTab) bool {
		return t.Preview != nil && previewAddress(t.Preview.URL) == previewAddress(p.URL)
	})
	if i < 0 {
		tab, err := a.newPreview(a.m.Shown, p, false)
		if err != nil {
			a.logf("user preview failed (%s)", codeReason(err))
			return false
		}
		a.beginLoad(tab, p.URL, nil)
		if err := tab.page.LoadURL(p.URL); err != nil {
			a.loaded(tab, p.URL, err)
		}
		i = len(right.Tabs) - 1
	}
	// An agent's tab stays marked as the agent's (§8 rule 7): selected, it
	// is safe from eviction anyway.
	right.ForgetOpeners()
	right.Chosen, right.Inbox, a.m.Panes.RightHidden = i, false, false
	return true
}
