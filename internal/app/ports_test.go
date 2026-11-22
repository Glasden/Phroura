package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"sync"
	"testing"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// portDialer probes in-memory streams; no real SSH server is contacted.
type portDialer struct {
	mu    sync.Mutex
	addrs []string
	gate  <-chan struct{}
	fail  bool
}

func (d *portDialer) Dial(_, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.addrs = append(d.addrs, addr)
	d.mu.Unlock()
	if d.gate != nil {
		<-d.gate
	}
	if d.fail {
		return nil, errors.New("private remote failure")
	}
	a, b := net.Pipe()
	b.Close()
	return a, nil
}

func ownedPort(port int, host string) proto.Port {
	pid, process, command, dir := 42, "node", "sentinel-untrusted-command", "/home/u/web"
	return proto.Port{Port: port, Host: host, PID: &pid, Process: &process, Cmdline: &command, CWD: &dir}
}

func (f *fakeServe) portChange(t *testing.T, delta proto.PortsChangedParams) {
	t.Helper()
	f.mu.Lock()
	s := f.servers[len(f.servers)-1]
	f.mu.Unlock()
	if err := s.Notify(proto.NotifyPortsChanged, delta); err != nil {
		t.Fatal(err)
	}
}

func startPortsApp(t *testing.T, ports []proto.Port, d *portDialer) (*App, *fakePlatform, *fakeServe) {
	t.Helper()
	f := &fakeServe{noTmux: true, ports: ports}
	a, p := serveApp(t, f)
	a.current.tunnels.Close()
	a.current.tunnels = tunnel.New(d, nil)
	a.m.Shown = "shown"
	a.AfterFrame()
	until(t, p.drain, func() bool { return a.current.tunnelState.observed })
	return a, p, f
}

func (d *portDialer) dialed() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.addrs)
}

func remotes(ports []view.Port) []int {
	var out []int
	for _, p := range ports {
		out = append(out, p.Remote)
	}
	return out
}

// Ports found listening are listed, never forwarded by themselves
// (ADR-0094); the user's click forwards one as the user's and previews it.
func TestServePortsListedAndPreviewedOnClick(t *testing.T) {
	d := &portDialer{}
	baseline := ownedPort(30101, "127.0.0.1")
	a, p, f := startPortsApp(t, []proto.Port{baseline}, d)
	c := a.current
	until(t, p.drain, func() bool { return a.visiblePort(30101) != nil })
	newPort := ownedPort(30102, "127.0.0.1")
	ipv6 := ownedPort(30102, "::1")
	ipv6Process := "ipv6-node"
	ipv6.Process = &ipv6Process
	f.portChange(t, proto.PortsChangedParams{Added: []proto.Port{newPort, ipv6}})
	until(t, p.drain, func() bool { return a.visiblePort(30102) != nil })
	v := *a.visiblePort(30102)
	if len(a.m.Ports) != 2 || v.Process != "node" || v.Command != *newPort.Cmdline || v.Dir != *newPort.CWD || v.LocalURL != "" || v.TunnelID != "" {
		t.Fatalf("listed port %+v", v)
	}
	if len(c.tunnels.Entries()) != 0 || len(a.m.Tunnels) != 0 || len(p.pages) != 0 || d.dialed() != 0 {
		t.Fatal("a port found listening took a tunnel or a preview")
	}
	// The click opens an ordinary tab in the session shown at completion.
	a.m.Shown, a.m.Panes.RightHidden = "other", true
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30102})
	until(t, p.drain, func() bool { return len(p.pages) == 1 })
	v = *a.visiblePort(30102)
	if tab := a.m.Right.Tabs[0]; tab.Agent || v.LocalURL == "" || tab.Preview.URL != v.LocalURL || a.previewTab(tab.ID).owner != "other" ||
		a.m.Right.Chosen != 0 || a.m.Panes.RightHidden {
		t.Fatalf("user preview %+v, ports %+v", a.m.Right, a.m.Ports)
	}
	if got := c.tunnels.Entries(); len(got) != 1 || got[0].Source != tunnel.User || got[0].LocalPort != v.Local ||
		len(a.m.Tunnels) != 1 || a.m.Tunnels[0].Source != view.TunnelUser || !a.m.Tunnels[0].Loopback || v.TunnelID != got[0].ID {
		t.Fatalf("the click's tunnel: %+v / %+v", got, a.m.Tunnels)
	}
	// Another click selects the same tab: no other tunnel, page or load.
	a.m.Right.Chosen = -1
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30102})
	until(t, p.drain, func() bool { return a.m.Right.Chosen == 0 })
	if len(p.pages) != 1 || len(p.pages[0].urls) != 1 || len(c.tunnels.Entries()) != 1 {
		t.Fatal("the same port made another tunnel, page or load")
	}
	// Removing one address keeps the port by its other address.
	f.portChange(t, proto.PortsChangedParams{Removed: []proto.PortAddress{{Port: 30102, Host: "127.0.0.1"}}})
	until(t, p.drain, func() bool { return a.visiblePort(30102) != nil && a.visiblePort(30102).Process == ipv6Process })
	if a.visiblePort(30102).Local != v.Local {
		t.Fatal("the port lost its tunnel with one of its addresses")
	}
	// After a serve restart the ports are listed again, with their tunnel.
	process := "restarted"
	newPort.Process = &process
	f.mu.Lock()
	f.ports = []proto.Port{baseline, newPort}
	server := f.servers[len(f.servers)-1]
	f.mu.Unlock()
	server.Close()
	until(t, p.drain, func() bool { return a.visiblePort(30102) != nil && a.visiblePort(30102).Process == "restarted" })
	if a.visiblePort(30102).Local != v.Local || len(c.tunnels.Entries()) != 1 {
		t.Fatalf("restart: %+v", a.m.Ports)
	}
	// The port going leaves the user's tunnel, which it finds coming back.
	f.portChange(t, proto.PortsChangedParams{Removed: []proto.PortAddress{{Port: 30102, Host: "127.0.0.1"}}})
	until(t, p.drain, func() bool { return a.visiblePort(30102) == nil })
	if len(c.tunnels.Entries()) != 1 {
		t.Fatal("a port going closed the user's tunnel")
	}
	f.portChange(t, proto.PortsChangedParams{Added: []proto.Port{newPort}})
	until(t, p.drain, func() bool { return a.visiblePort(30102) != nil })
	if a.visiblePort(30102).Local != v.Local {
		t.Fatal("the port came back without its tunnel")
	}
}

func TestPortsFilteringAndConnectionLifetime(t *testing.T) {
	d := &portDialer{}
	a, p, _ := startPortsApp(t, nil, d)
	c := a.current
	ports := []proto.Port{ownedPort(30111, "127.0.0.1"), ownedPort(30111, "::1"), ownedPort(40111, "::"),
		{Port: 30112, Host: "0.0.0.0"}, ownedPort(22, "0.0.0.0"), ownedPort(5432, "127.0.0.1"), ownedPort(70000, "::")}
	a.applyPorts(c, proto.PortsSnapshot{Ports: ports})
	p.drain()
	// Others' processes, common services and no ports stay out; high
	// ports are listed like the others.
	if got := remotes(a.m.Ports); !slices.Equal(got, []int{30111, 40111}) {
		t.Fatalf("listed %v", got)
	}
	if len(c.tunnels.Entries()) != 0 || d.dialed() != 0 {
		t.Fatal("listed ports were forwarded")
	}
	// A new SSH connection lists its own; the old one writes nothing.
	ctx, cancel := context.WithCancel(a.ctx)
	next := &connection{ctx: ctx, cancel: cancel, tunnels: tunnel.New(&portDialer{}, nil)}
	a.connections = append(a.connections, next)
	a.disconnect()
	if len(a.m.Ports) != 0 {
		t.Fatal("disconnect kept stale ports")
	}
	a.current = next
	a.applyPorts(next, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30114, "::")}})
	before := slices.Clone(a.m.Ports)
	a.applyPorts(c, proto.PortsSnapshot{Ports: ports})
	if len(before) != 1 || !reflect.DeepEqual(a.m.Ports, before) {
		t.Fatal("old connection wrote ports")
	}
}

func TestPortForwardingPostsAndRejectsLateResults(t *testing.T) {
	gate := make(chan struct{})
	d := &portDialer{gate: gate}
	a, p, f := startPortsApp(t, []proto.Port{ownedPort(30121, "127.0.0.1")}, d)
	until(t, p.drain, func() bool { return a.visiblePort(30121) != nil })
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30121})
	until(t, func() {}, func() bool { return d.dialed() > 0 })
	if len(p.pages) != 0 || a.m.Ports[0].Local != 0 {
		t.Fatal("blocked Ensure changed UI")
	}
	a.m.Shown = "switched-while-forwarding"
	close(gate)
	until(t, p.drain, func() bool { return len(p.pages) == 1 })
	if a.previewTab(a.m.Right.Tabs[0].ID).owner != a.m.Shown {
		t.Fatal("preview opened in previous session")
	}
	// Queue a serve callback, then change the current connection before Post runs.
	f.portChange(t, proto.PortsChangedParams{Added: []proto.Port{ownedPort(30122, "::1")}})
	until(t, func() {}, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.queue) > 0 })
	old := a.current
	ctx, cancel := context.WithCancel(a.ctx)
	next := &connection{ctx: ctx, cancel: cancel, tunnels: tunnel.New(&portDialer{}, nil)}
	a.connections = append(a.connections, next)
	a.current = next
	a.m.Ports = nil
	a.applyPorts(next, proto.PortsSnapshot{})
	p.drain()
	if len(a.m.Ports) != 0 {
		t.Fatal("late callback wrote replacement connection")
	}
	a.retire(old)
}

func TestPortPreviewBypassesAgentLimit(t *testing.T) {
	a, p, _ := startPortsApp(t, []proto.Port{ownedPort(30131, "127.0.0.1")}, &portDialer{})
	until(t, p.drain, func() bool { return a.visiblePort(30131) != nil })
	for i := range 5 {
		tab, err := a.newPreview(a.m.Shown, previewForPort(31000+i), true)
		if err != nil {
			t.Fatal(err)
		}
		a.m.Right.Tabs[i].Pinned = true
		tab.model.State = view.PreviewLoaded
	}
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30131})
	until(t, p.drain, func() bool { return len(a.m.Right.Tabs) == 6 })
	if a.m.Right.Tabs[5].Agent || len(p.pages) != 6 {
		t.Fatal("user preview inherited agent limit")
	}
}

func TestPortPreviewReusesAgentTunnelAndTag(t *testing.T) {
	a, p, _ := startPortsApp(t, []proto.Port{ownedPort(30132, "127.0.0.1")}, &portDialer{})
	until(t, p.drain, func() bool { return a.visiblePort(30132) != nil })
	info, _, err := a.current.tunnels.Ensure(a.current.ctx, "localhost", 30132, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf("http://localhost:%d/", info.LocalPort)
	done := make(chan error, 1)
	owner := a.m.Shown
	go func() {
		_, err := a.ShowPreview(a.ctx, chana.Preview{ID: "agent", URL: raw, AgentURL: "http://localhost:30132/",
			Remote: 30132, Local: info.LocalPort, Session: &proto.SessionInfo{Name: owner}})
		done <- err
	}()
	until(t, p.drain, func() bool { return len(p.pages) == 1 })
	p.pages[0].load("", nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if v := a.visiblePort(30132); v.TunnelID != info.ID || v.Local != info.LocalPort || a.m.Right.Chosen != -1 {
		t.Fatal("agent preview did not update port data or changed selection")
	}
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30132})
	until(t, p.drain, func() bool { return a.m.Right.Chosen == 0 })
	if len(p.pages) != 1 || len(a.current.tunnels.List()) != 1 || !a.m.Right.Tabs[0].Agent {
		t.Fatal("user click did not reuse the agent's tab, or unmarked it")
	}
}

func previewForPort(port int) chana.Preview {
	return chana.Preview{URL: fmt.Sprintf("http://localhost:%d", port), Remote: port, Local: port}
}

// A click is the only way a port gets a tunnel: one failing says so.
func TestPortForwardFailureSaysSo(t *testing.T) {
	a, p, _ := startPortsApp(t, []proto.Port{ownedPort(30141, "127.0.0.1")}, &portDialer{fail: true})
	until(t, p.drain, func() bool { return a.visiblePort(30141) != nil })
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30141})
	done := make(chan struct{})
	go func() { a.workers.Wait(); close(done) }()
	until(t, p.drain, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	p.drain()
	if len(p.pages) != 0 || a.m.Ports[0].LocalURL != "" {
		t.Fatal("failed forwarding opened a preview")
	}
	if n := len(a.m.Notices); n == 0 || a.m.Notices[n-1].Text != view.NoticeTunnelFailed {
		t.Fatalf("failure not said: %+v", a.m.Notices)
	}
}

// A tunnel's Preview in the panel shows one to the server's loopback in
// the session shown, as the user's; one to another host shows nothing.
func TestTunnelPreviewOpensLoopbackOnly(t *testing.T) {
	a, p, _ := startPortsApp(t, nil, &portDialer{})
	c := a.current
	a.watchTunnels(c)
	local, _, err := c.tunnels.EnsureFrom(c.ctx, "127.0.0.1", 30171, 0, tunnel.User, "")
	if err != nil {
		t.Fatal(err)
	}
	remote, _, err := c.tunnels.EnsureFrom(c.ctx, "remote.example", 30172, 0, tunnel.User, "")
	if err != nil {
		t.Fatal(err)
	}
	a.syncTunnels(c)
	if len(a.m.Tunnels) != 2 || !a.m.Tunnels[0].Loopback || a.m.Tunnels[1].Loopback {
		t.Fatalf("loopback marks: %+v", a.m.Tunnels)
	}
	a.do(view.Action{Kind: view.DoTunnelPreview, ID: remote.ID})
	p.drain()
	if len(p.pages) != 0 {
		t.Fatal("a tunnel to another host was previewed")
	}
	a.m.Panes.RightHidden = true
	a.do(view.Action{Kind: view.DoTunnelPreview, ID: local.ID})
	until(t, p.drain, func() bool { return len(p.pages) == 1 })
	if tab := a.m.Right.Tabs[0]; tab.Agent || tab.Preview.URL != fmt.Sprintf("http://localhost:%d", local.LocalPort) ||
		a.m.Right.Chosen != 0 || a.m.Panes.RightHidden {
		t.Fatalf("tunnel preview %+v", a.m.Right)
	}
}
