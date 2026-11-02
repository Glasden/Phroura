package app

import (
	"fmt"
	"slices"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// portPreferences stays in memory for the window's lifetime, by host.
type portPreferences struct {
	ignored, muted map[int]bool
}

// ephemeralPorts is where Linux's default local port range starts.
const ephemeralPorts = 32768

// These infrastructure services are rarely a development preview.
func defaultIgnoredPort(port int) bool {
	switch port {
	case 22, 25, 53, 111, 631, 3306, 5432, 6379, 9200, 11211, 27017:
		return true
	}
	return false
}

// applyPorts merges listening addresses by port number. History belongs to
// the SSH connection: restarting serve must not establish another baseline.
// All port model and history mutations run on the UI thread.
func (a *App) applyPorts(c *connection, snapshot proto.PortsSnapshot) {
	if !a.live(c) {
		return
	}
	if c.ports == nil {
		c.ports = map[int]view.Port{}
	}
	seen := map[int]bool{}
	var ports []view.Port
	var fresh []int
	for _, p := range snapshot.Ports {
		if p.Port < 1 || p.Port > 65535 || p.PID == nil || *p.PID <= 0 ||
			defaultIgnoredPort(p.Port) || a.ignoredPorts[p.Port] || seen[p.Port] {
			continue
		}
		seen[p.Port] = true
		v, known := c.ports[p.Port]
		v.Remote = p.Port
		v.Process, v.Command, v.Dir = portText(p.Process), portText(p.Cmdline), portText(p.CWD)
		if !known && c.portsReady {
			v.New = true
			fresh = append(fresh, p.Port)
		}
		c.ports[p.Port] = v
		ports = append(ports, v)
	}
	c.portsReady = true
	slices.SortFunc(ports, func(a, b view.Port) int { return a.Remote - b.Remote })
	a.m.Ports = ports
	if !seen[a.m.PortPrompt] {
		a.m.PortPrompt = 0
	}
	// Snapshots have no arrival order within them. Ascending port order
	// makes simultaneous discoveries deterministic; the last eligible wins.
	slices.Sort(fresh)
	for _, port := range fresh {
		// Ports from 32768 up are mostly ephemeral (Linux's local port
		// range): they show, but neither prompt nor take a tunnel, which
		// cannot be closed alone. A click forwards them on demand.
		if port >= ephemeralPorts {
			continue
		}
		if !a.mutedPorts[port] {
			a.m.PortPrompt = port
		}
		a.forwardPort(c, port, false)
	}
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
	a.worker(func() {
		info, _, err := c.tunnels.Ensure(c.ctx, "localhost", port, 0)
		if err != nil {
			a.logf("port forwarding failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || err != nil {
				return
			}
			a.portForwarded(c, port, info.LocalPort)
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
		if a.ignoredPorts == nil {
			a.ignoredPorts = map[int]bool{}
		}
		a.ignoredPorts[port] = true
		a.m.Ports = slices.DeleteFunc(a.m.Ports, func(p view.Port) bool { return p.Remote == port })
	} else {
		if a.mutedPorts == nil {
			a.mutedPorts = map[int]bool{}
		}
		a.mutedPorts[port] = true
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
