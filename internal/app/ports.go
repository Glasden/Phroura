package app

import (
	"context"
	"fmt"
	"slices"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// ephemeralPorts is where Linux's default local port range starts.
const ephemeralPorts = 32768

// These infrastructure services are rarely a development preview; the
// Ports settings name the same list.
func defaultIgnoredPort(port int) bool { return slices.Contains(view.DefaultIgnoredPorts, port) }

// applyPorts merges listening addresses by port number. History belongs to
// the SSH connection: restarting serve must not establish another baseline.
// All port model and history mutations run on the UI thread.
func (a *App) applyPorts(c *connection, snapshot proto.PortsSnapshot) {
	if !a.live(c) {
		return
	}
	a.tunnelPorts(c, snapshot)
	c.portsSnapshot = snapshot
	a.filterPorts(c, snapshot, false)
}

func (a *App) filterPorts(c *connection, snapshot proto.PortsSnapshot, baseline bool) {
	if c.ports == nil {
		c.ports = map[int]view.Port{}
	}
	seen := map[int]bool{}
	var ports []view.Port
	var fresh []int
	for _, p := range snapshot.Ports {
		if p.Port < 1 || p.Port > 65535 || p.PID == nil || *p.PID <= 0 ||
			defaultIgnoredPort(p.Port) || slices.Contains(a.m.Settings.IgnoredPorts, p.Port) || seen[p.Port] {
			continue
		}
		seen[p.Port] = true
		v, known := c.ports[p.Port]
		v.Remote = p.Port
		v.Process, v.Command, v.Dir = portText(p.Process), portText(p.Cmdline), portText(p.CWD)
		if baseline && a.visiblePort(p.Port) == nil {
			v.New = false
		}
		if !known && c.portsReady && !baseline {
			v.New = true
			fresh = append(fresh, p.Port)
		}
		c.ports[p.Port] = v
		ports = append(ports, v)
	}
	c.portsReady = true
	slices.SortFunc(ports, func(a, b view.Port) int { return a.Remote - b.Remote })
	a.m.Ports = ports
	if !seen[a.m.PortPrompt] || !a.m.Settings.PromptPorts || slices.Contains(a.m.Settings.MutedPorts, a.m.PortPrompt) {
		a.m.PortPrompt = 0
	}
	// Snapshots have no arrival order within them. Ascending port order
	// makes simultaneous discoveries deterministic; the last eligible wins.
	slices.Sort(fresh)
	for _, port := range fresh {
		// Ports from 32768 up are mostly ephemeral (Linux's local port
		// range): they show, but neither prompt nor take a tunnel.
		// A click forwards them on demand.
		if port >= ephemeralPorts {
			continue
		}
		if a.m.Settings.PromptPorts && !slices.Contains(a.m.Settings.MutedPorts, port) {
			a.m.PortPrompt = port
		}
		a.forwardPort(c, port, false)
	}
	a.syncTunnels(c)
	a.syncPortPreviews()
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

func (a *App) portForwarded(c *connection, port, local int) {
	if local == 0 || c.ports == nil {
		return
	}
	v, ok := c.ports[port]
	if !ok {
		return
	}
	v.Local, v.LocalURL = local, fmt.Sprintf("http://localhost:%d", local)
	c.ports[port] = v
	if shown := a.visiblePort(port); shown != nil {
		shown.Local, shown.LocalURL = v.Local, v.LocalURL
	}
}

func (a *App) forwardPort(c *connection, port int, preview bool) {
	if c.tunnels == nil {
		return
	}
	a.watchTunnels(c)
	ctx, cancel := context.WithCancel(c.ctx)
	if c.tunnelState.forwards == nil {
		c.tunnelState.forwards = map[int]map[*portForward]struct{}{}
	}
	if c.tunnelState.forwards[port] == nil {
		c.tunnelState.forwards[port] = map[*portForward]struct{}{}
	}
	pending := &portForward{cancel: cancel}
	c.tunnelState.forwards[port][pending] = struct{}{}
	a.worker(func() {
		defer cancel()
		_, _, err := c.tunnels.EnsureFrom(ctx, "localhost", port, 0, tunnel.Auto, "")
		if err != nil {
			a.logf("port forwarding failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			delete(c.tunnelState.forwards[port], pending)
			if len(c.tunnelState.forwards[port]) == 0 {
				delete(c.tunnelState.forwards, port)
			}
			if slices.Contains(a.m.Settings.IgnoredPorts, port) {
				a.ignorePortTunnels(c, []int{port})
				return
			}
			if err != nil {
				return
			}
			a.syncTunnels(c)
			if preview && a.visiblePort(port) != nil {
				a.openPortPreview(port)
			}
			a.syncPortPreviews()
		})
	})
}

func (a *App) previewPort(port int) {
	if c := a.current; c != nil && a.live(c) && a.visiblePort(port) != nil {
		a.forwardPort(c, port, true)
	}
}

// openPortPreview runs after Ensure completes, so the session shown now
// owns the user's click, even if they switched sessions while it waited.
func (a *App) openPortPreview(port int) {
	a.AfterFrame()
	v := a.visiblePort(port)
	if v == nil || v.LocalURL == "" || a.m.Shown == "" {
		return
	}
	if !a.openUserPreview(chana.Preview{URL: v.LocalURL, Remote: port, Local: v.Local}) {
		return
	}
	v.New = false
	a.current.ports[port] = *v
	a.dismissPortPrompt(port)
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

func (a *App) dismissPortPrompt(port int) {
	if port == 0 || a.m.PortPrompt == port {
		a.m.PortPrompt = 0
	}
}

func (a *App) portAction(action view.Action) {
	port := action.Port
	if action.Kind == view.DoPortDismissPrompt {
		a.dismissPortPrompt(port)
		return
	}
	if port < 1 || port > 65535 {
		return
	}
	if action.Kind == view.DoPortIgnore {
		a.m.Settings.IgnoredPorts = normalizedPorts(append(a.m.Settings.IgnoredPorts, port))
		if c := a.current; c != nil && a.live(c) {
			a.ignorePortTunnels(c, []int{port})
		}
		a.m.Ports = slices.DeleteFunc(a.m.Ports, func(p view.Port) bool { return p.Remote == port })
	} else {
		a.m.Settings.MutedPorts = normalizedPorts(append(a.m.Settings.MutedPorts, port))
	}
	a.dismissPortPrompt(port)
}

// Previewing covers existing tags in every session, including unassigned
// ones. Compare local ports too: old tags may outlive an SSH connection.
func (a *App) syncPortPreviews() {
	for i := range a.m.Ports {
		p := &a.m.Ports[i]
		p.Previewing = false
		for _, registered := range a.rightTabs {
			tab, ok := registered.(*previewTab)
			if !ok {
				continue
			}
			if p.Local != 0 && tab.model.Remote == p.Remote && tab.model.Local == p.Local {
				p.Previewing = true
				break
			}
		}
	}
}

func (a *App) syncPortSettings() {
	if !slices.Equal(a.appliedIgnoredPorts, a.m.Settings.IgnoredPorts) {
		if c := a.current; c != nil && a.live(c) {
			a.ignorePortTunnels(c, a.m.Settings.IgnoredPorts)
		}
		a.appliedIgnoredPorts = slices.Clone(a.m.Settings.IgnoredPorts)
		if c := a.current; c != nil && a.live(c) && c.portsReady {
			a.filterPorts(c, c.portsSnapshot, true)
		}
	}
	if !a.m.Settings.PromptPorts || slices.Contains(a.m.Settings.IgnoredPorts, a.m.PortPrompt) || slices.Contains(a.m.Settings.MutedPorts, a.m.PortPrompt) {
		a.m.PortPrompt = 0
	}
}
