package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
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
	until(t, p.drain, func() bool { return a.current.portsReady })
	return a, p, f
}

func TestServePortsPreviewAndRestart(t *testing.T) {
	baseline := ownedPort(30101, "127.0.0.1")
	a, p, f := startPortsApp(t, []proto.Port{baseline}, &portDialer{})
	c := a.current
	if len(a.m.Ports) != 1 || a.m.Ports[0].New || a.m.Ports[0].Local != 0 || a.m.Ports[0].LocalURL != "" ||
		a.m.PortPrompt != 0 || len(c.tunnels.List()) != 0 {
		t.Fatalf("baseline forwarded or prompted: %+v", a.m.Ports)
	}
	newPort := ownedPort(30102, "127.0.0.1")
	ipv6 := ownedPort(30102, "::1")
	ipv6Process := "ipv6-node"
	ipv6.Process = &ipv6Process
	f.portChange(t, proto.PortsChangedParams{Added: []proto.Port{newPort, ipv6}})
	until(t, p.drain, func() bool { v := a.visiblePort(30102); return v != nil && v.LocalURL != "" })
	v := *a.visiblePort(30102)
	if len(a.m.Ports) != 2 || !v.New || v.Process != "node" || v.Command != *newPort.Cmdline || v.Dir != *newPort.CWD ||
		v.LocalURL != fmt.Sprintf("http://localhost:%d", v.Local) || a.m.PortPrompt != 30102 || len(p.pages) != 0 {
		t.Fatalf("new port %+v, prompt %d", v, a.m.PortPrompt)
	}
	// A user click opens an ordinary tab in the session shown at completion.
	a.m.Shown, a.m.Panes.RightHidden = "other", true
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30102})
	until(t, p.drain, func() bool { return len(p.pages) == 1 })
	if tab := a.m.Right.Tabs[0]; tab.Agent || tab.Preview.URL != v.LocalURL || a.previewTab(tab.ID).owner != "other" ||
		a.m.Right.Chosen != 0 || a.m.Panes.RightHidden || a.m.PortPrompt != 0 || !a.visiblePort(30102).Previewing || a.visiblePort(30102).New {
		t.Fatalf("user preview %+v, ports %+v", a.m.Right, a.m.Ports)
	}
	if got := c.tunnels.List(); len(got) != 1 || got[0].LocalPort != v.Local {
		t.Fatalf("preview did not reuse automatic tunnel: %+v", got)
	}
	// Another user click selects the same tag without another page or load.
	a.m.Right.Chosen = -1
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30102})
	until(t, p.drain, func() bool { return a.m.Right.Chosen == 0 })
	if len(p.pages) != 1 || len(p.pages[0].urls) != 1 {
		t.Fatal("same URL created or reloaded a page")
	}
	// Removing one address keeps the port represented by its other address.
	f.portChange(t, proto.PortsChangedParams{Removed: []proto.PortAddress{{Port: 30102, Host: "127.0.0.1"}}})
	until(t, p.drain, func() bool { return a.visiblePort(30102) != nil && a.visiblePort(30102).Process == ipv6Process })
	f.portChange(t, proto.PortsChangedParams{Removed: []proto.PortAddress{{Port: 30102, Host: "::1"}}, Added: []proto.Port{newPort}})
	until(t, p.drain, func() bool {
		return a.visiblePort(30102) != nil && a.visiblePort(30102).Process == "node" && a.visiblePort(30102).Local == v.Local
	})
	a.do(view.Action{Kind: view.DoCloseTab, Tab: a.m.Right.Tabs[0].ID})
	if a.visiblePort(30102).Previewing {
		t.Fatal("closed page still previewing")
	}
	// Re-subscribing after a serve restart preserves the connection history.
	process := "restarted"
	newPort.Process = &process
	f.mu.Lock()
	f.ports = []proto.Port{baseline, newPort}
	server := f.servers[len(f.servers)-1]
	f.mu.Unlock()
	server.Close()
	until(t, p.drain, func() bool { return a.visiblePort(30102).Process == "restarted" })
	if a.m.PortPrompt != 0 || a.visiblePort(30102).New || a.visiblePort(30102).Local != v.Local {
		t.Fatalf("restart treated known port as new: %+v", a.m.Ports)
	}
	// All listening addresses must disappear before the merged entry goes.
	f.portChange(t, proto.PortsChangedParams{Removed: []proto.PortAddress{{Port: 30102, Host: "127.0.0.1"}}})
	until(t, p.drain, func() bool { return a.visiblePort(30102) == nil })
	if len(c.tunnels.List()) != 1 {
		t.Fatal("disappearing port closed tunnel")
	}
	f.portChange(t, proto.PortsChangedParams{Added: []proto.Port{newPort}})
	until(t, p.drain, func() bool { return a.visiblePort(30102) != nil })
	if a.visiblePort(30102).Local != v.Local || a.m.PortPrompt != 0 {
		t.Fatal("reappearing known port lost its tunnel or repeated prompt")
	}
	// Baseline ports are forwarded on demand.
	a.do(view.Action{Kind: view.DoPortPreview, Port: baseline.Port})
	until(t, p.drain, func() bool { return a.visiblePort(baseline.Port).Previewing })
	if len(c.tunnels.List()) != 2 || a.visiblePort(baseline.Port).New {
		t.Fatal("baseline preview did not forward on demand")
	}
}

func TestPortsFilteringPromptsAndConnectionLifetime(t *testing.T) {
	a, p, _ := startPortsApp(t, nil, &portDialer{})
	c := a.current
	if !c.portsReady {
		t.Fatal("empty snapshot did not establish baseline")
	}
	ports := []proto.Port{ownedPort(30111, "127.0.0.1"), ownedPort(30111, "::1"), ownedPort(40111, "::"),
		{Port: 30112, Host: "0.0.0.0"}, ownedPort(22, "0.0.0.0"), ownedPort(5432, "127.0.0.1"), ownedPort(70000, "::")}
	a.applyPorts(c, proto.PortsSnapshot{Ports: ports})
	until(t, p.drain, func() bool { return len(a.m.Ports) == 2 && a.m.Ports[0].Local != 0 })
	if a.m.PortPrompt != 30111 || !a.visiblePort(40111).New || a.visiblePort(40111).Local != 0 {
		t.Fatalf("high port changed prompt or took a tunnel: %+v / %d", a.m.Ports, a.m.PortPrompt)
	}
	a.do(view.Action{Kind: view.DoPortDismissPrompt, Port: 30112})
	if a.m.PortPrompt != 30111 {
		t.Fatal("stale dismiss closed a newer prompt")
	}
	a.do(view.Action{Kind: view.DoPortDismissPrompt, Port: 30111})
	if a.m.PortPrompt != 0 || !a.visiblePort(30111).New {
		t.Fatal("timer dismiss did not preserve new marker")
	}
	a.do(view.Action{Kind: view.DoPortIgnore, Port: 30111})
	a.do(view.Action{Kind: view.DoPortMute, Port: 30113})
	a.applyPorts(c, proto.PortsSnapshot{Ports: append(ports, ownedPort(30113, "127.0.0.1"))})
	until(t, p.drain, func() bool { return a.visiblePort(30113) != nil && a.visiblePort(30113).Local != 0 })
	if a.visiblePort(30111) != nil || a.m.PortPrompt != 0 || a.visiblePort(30113) == nil {
		t.Fatal("ignore or mute failed")
	}
	a.applyPorts(c, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30115, "::"), ownedPort(30114, "::")}})
	if a.m.PortPrompt != 30115 {
		t.Fatal("simultaneous discoveries did not replace prompt deterministically")
	}
	// A new SSH connection starts a fresh baseline; preferences last this run.
	ctx, cancel := context.WithCancel(a.ctx)
	next := &connection{ctx: ctx, cancel: cancel, tunnels: tunnel.New(&portDialer{}, nil)}
	a.connections = append(a.connections, next)
	a.disconnect()
	if len(a.m.Ports) != 0 || a.m.PortPrompt != 0 {
		t.Fatal("disconnect kept stale ports")
	}
	a.current = next
	a.applyPorts(next, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30111, "::"), ownedPort(30114, "::")}})
	if len(a.m.Ports) != 1 || a.m.Ports[0].Remote != 30114 || a.m.Ports[0].New || a.m.Ports[0].Local != 0 {
		t.Fatalf("new connection baseline: %+v", a.m.Ports)
	}
	before := append([]view.Port(nil), a.m.Ports...)
	a.applyPorts(c, proto.PortsSnapshot{Ports: ports})
	if !reflect.DeepEqual(a.m.Ports, before) {
		t.Fatal("old connection wrote ports")
	}
	a.applyPorts(next, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30113, "::")}})
	until(t, p.drain, func() bool { return a.visiblePort(30113).Local != 0 })
	if a.m.PortPrompt != 0 {
		t.Fatal("mute did not survive reconnect")
	}
}

func TestPortForwardingPostsAndRejectsLateResults(t *testing.T) {
	gate := make(chan struct{})
	d := &portDialer{gate: gate}
	a, p, f := startPortsApp(t, []proto.Port{ownedPort(30121, "127.0.0.1")}, d)
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30121})
	until(t, func() {}, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return len(d.addrs) > 0 })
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
	if len(a.m.Ports) != 0 || a.m.PortPrompt != 0 {
		t.Fatal("late callback wrote replacement connection")
	}
	a.retire(old)
}

func TestPortPreviewBypassesAgentLimit(t *testing.T) {
	a, p, _ := startPortsApp(t, []proto.Port{ownedPort(30131, "127.0.0.1")}, &portDialer{})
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
	if !a.visiblePort(30132).Previewing || a.visiblePort(30132).Local != info.LocalPort || a.m.Right.Chosen != -1 {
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

func TestPortForwardFailureDoesNotOpenPreview(t *testing.T) {
	a, p, _ := startPortsApp(t, []proto.Port{ownedPort(30141, "127.0.0.1")}, &portDialer{fail: true})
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
}

// Ignored and muted ports are the server's (ADR-0086): another does not
// take them, and its own come back with it, whatever the host's case.
func TestPortPreferencesFollowTheServer(t *testing.T) {
	s, _ := testShell(t, shellOptions(t))
	s.Connect("first")
	s.app.o.Connected()
	s.app.do(view.Action{Kind: view.DoPortIgnore, Port: 30151})
	s.app.do(view.Action{Kind: view.DoPortMute, Port: 30152})
	s.Connect("second")
	if len(s.app.m.Settings.IgnoredPorts) != 0 || len(s.app.m.Settings.MutedPorts) != 0 {
		t.Fatal("another server took first's ports")
	}
	s.Connect("FIRST")
	if !reflect.DeepEqual(s.app.m.Settings.IgnoredPorts, []int{30151}) || !reflect.DeepEqual(s.app.m.Settings.MutedPorts, []int{30152}) {
		t.Fatal("host switch forgot this run's port choices")
	}
}

func TestPortSettingsUnignoreUsesBaseline(t *testing.T) {
	a, p, _ := startPortsApp(t, nil, &portDialer{})
	a.m.Settings.IgnoredPorts = []int{30161}
	a.AfterFrame()
	a.applyPorts(a.current, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30161, "::1")}})
	if len(a.m.Ports) != 0 || len(a.current.tunnels.List()) != 0 {
		t.Fatal("ignored port shown or forwarded")
	}
	a.m.Settings.IgnoredPorts = nil
	a.AfterFrame()
	v := a.visiblePort(30161)
	if v == nil || v.New || v.Local != 0 || a.m.PortPrompt != 0 || len(a.current.tunnels.List()) != 0 {
		t.Fatal("unignored port treated as newly discovered")
	}
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30161})
	until(t, p.drain, func() bool { return a.visiblePort(30161).Local != 0 })
	a.m.PortPrompt = 30161
	a.m.Settings.MutedPorts = []int{30161}
	a.AfterFrame()
	if a.m.PortPrompt != 0 {
		t.Fatal("muted prompt stayed open")
	}
	a.m.Settings.IgnoredPorts = []int{30161}
	a.AfterFrame()
	until(t, p.drain, func() bool { return len(a.current.tunnels.List()) == 0 })
	if a.visiblePort(30161) != nil {
		t.Fatal("ignoring port kept row")
	}
	a.m.Settings.IgnoredPorts = nil
	a.AfterFrame()
	if v := a.visiblePort(30161); v == nil || v.New || v.Local != 0 || v.LocalURL != "" || a.m.PortPrompt != 0 {
		t.Fatal("unignoring restored a closed automatic tunnel")
	}
}

func TestPortsPromptDisabledStillForwards(t *testing.T) {
	a, p, _ := startPortsApp(t, nil, &portDialer{})
	a.m.Settings.PromptPorts = false
	a.applyPorts(a.current, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30162, "::1")}})
	until(t, p.drain, func() bool { return a.visiblePort(30162).Local != 0 })
	if a.m.PortPrompt != 0 || !a.visiblePort(30162).New {
		t.Fatal("disabled prompt affected discovery or still prompted")
	}
}
