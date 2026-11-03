package app

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/localsettings"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// The tests drive the controller and its queued callbacks: no window, no
// SSH connection.
func tunnelsApp(t *testing.T, d tunnel.Dialer) (*App, *fakePlatform, *[]*fakeTimer, *time.Time) {
	t.Helper()
	p := &fakePlatform{}
	a := New(Options{Host: "test", Platform: p})
	ctx, cancel := context.WithCancel(a.ctx)
	c := &connection{ctx: ctx, cancel: cancel, tunnels: tunnel.New(d, nil)}
	a.current = c
	a.connections = append(a.connections, c)
	a.m.Shown = "shown"
	a.AfterFrame()
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	var timers []*fakeTimer
	a.after = func(d time.Duration, fn func()) func() {
		tick := &fakeTimer{d: d, fn: fn}
		timers = append(timers, tick)
		return func() { tick.stopped = true }
	}
	a.watchTunnels(c)
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); p.drain() })
	return a, p, &timers, &now
}

func agentTunnel(t *testing.T, a *App, host string, port int) string {
	t.Helper()
	info, _, err := a.current.tunnels.EnsureFrom(a.ctx, host, port, 0, tunnel.Agent, "ph-first-1")
	if err != nil {
		t.Fatal(err)
	}
	a.syncTunnels(a.current)
	return info.ID
}

func TestTunnelAgentExpiryDisappearReturnAndClose(t *testing.T) {
	a, p, timers, now := tunnelsApp(t, &portDialer{})
	c := a.current
	present := proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30201, "127.0.0.1"), ownedPort(30201, "::1")}}
	a.applyPorts(c, present)
	id := agentTunnel(t, a, "localhost", 30201)
	// An address disappearing is not the listening port disappearing.
	a.applyPorts(c, proto.PortsSnapshot{Ports: present.Ports[1:]})
	if !a.m.Tunnels[0].ClosesAt.IsZero() {
		t.Fatal("started expiry with another listener present")
	}
	a.applyPorts(c, proto.PortsSnapshot{})
	if got := a.m.Tunnels[0].ClosesAt; got != now.Add(10*time.Minute) {
		t.Fatalf("expiry: %v", got)
	}
	first := (*timers)[0]
	a.applyPorts(c, present)
	if !first.stopped || !a.m.Tunnels[0].ClosesAt.IsZero() {
		t.Fatal("return did not cancel expiry")
	}
	first.fn() // a queued callback must not close a returning port
	p.drain()
	if len(c.tunnels.Entries()) != 1 {
		t.Fatal("stale timer closed the tunnel")
	}
	a.applyPorts(c, proto.PortsSnapshot{})
	*now = now.Add(10 * time.Minute)
	(*timers)[1].fn()
	until(t, p.drain, func() bool { return len(a.m.Tunnels) == 0 })
	if len(c.tunnels.Entries()) != 0 {
		t.Fatalf("expired %s remained", id)
	}
}

func TestTunnelExpirySettingsRecalculateAndNever(t *testing.T) {
	a, p, timers, now := tunnelsApp(t, &portDialer{})
	c := a.current
	a.applyPorts(c, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30202, "0.0.0.0")}})
	agentTunnel(t, a, "127.0.0.1", 30202)
	a.m.Settings.AgentTunnelCloseAfter = 0
	a.syncSettings()
	a.applyPorts(c, proto.PortsSnapshot{})
	if len(*timers) != 0 || !a.m.Tunnels[0].ClosesAt.IsZero() {
		t.Fatal("never armed a timer")
	}
	since := *now
	*now = now.Add(2 * time.Minute)
	a.m.Settings.AgentTunnelCloseAfter = time.Hour
	a.syncSettings()
	hour := (*timers)[0]
	if hour.d != 58*time.Minute || a.m.Tunnels[0].ClosesAt != since.Add(time.Hour) {
		t.Fatal("setting change restarted the missing-since clock")
	}
	a.m.Settings.AgentTunnelCloseAfter = 0
	a.syncSettings()
	if !hour.stopped || !a.m.Tunnels[0].ClosesAt.IsZero() {
		t.Fatal("never did not cancel pending expiry")
	}
	hour.fn()
	p.drain()
	if len(c.tunnels.Entries()) != 1 {
		t.Fatal("never closed the tunnel")
	}
	a.m.Settings.AgentTunnelCloseAfter = time.Minute
	a.syncSettings()
	overdue := (*timers)[1]
	if overdue.d != 0 || a.m.Tunnels[0].ClosesAt != since.Add(time.Minute) {
		t.Fatal("overdue expiry did not recalculate")
	}
	overdue.fn()
	until(t, p.drain, func() bool { return len(a.m.Tunnels) == 0 })
}

func TestTunnelServeRestartBaselineAndUnavailable(t *testing.T) {
	a, p, timers, _ := tunnelsApp(t, &portDialer{})
	c := a.current
	present := proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30203, "127.0.0.1")}}
	a.applyPorts(c, present)
	agentTunnel(t, a, "localhost", 30203)
	a.applyPorts(c, proto.PortsSnapshot{})
	old := (*timers)[0]
	a.tunnelsUnavailable(c)
	if !old.stopped {
		t.Fatal("unavailable serve left expiry running")
	}
	old.fn()
	p.drain()
	a.applyPorts(c, proto.PortsSnapshot{}) // the restarted serve's baseline
	if len(*timers) != 1 || !a.m.Tunnels[0].ClosesAt.IsZero() {
		t.Fatal("restart baseline inferred a disappearance")
	}
	a.applyPorts(c, present)
	a.applyPorts(c, proto.PortsSnapshot{})
	if len(*timers) != 2 {
		t.Fatal("new disappearance after baseline did not start expiry")
	}
	a.disconnect()
	if len(a.m.Tunnels) != 0 || !(*timers)[1].stopped {
		t.Fatal("disconnect did not clear panel and timers")
	}
}

func TestTunnelNonLoopbackAndOtherSourcesNeverExpire(t *testing.T) {
	a, _, timers, _ := tunnelsApp(t, &portDialer{})
	c := a.current
	present := proto.PortsSnapshot{}
	for i, source := range []tunnel.Source{tunnel.User, tunnel.Auto, tunnel.User} {
		host := "localhost"
		if i == 2 {
			// Only the user's own reach past loopback.
			host = "remote.example"
		}
		port := 30204 + i
		present.Ports = append(present.Ports, ownedPort(port, "127.0.0.1"))
		if _, _, err := c.tunnels.EnsureFrom(c.ctx, host, port, 0, source, ""); err != nil {
			t.Fatal(err)
		}
	}
	a.applyPorts(c, present)
	a.applyPorts(c, proto.PortsSnapshot{})
	if len(*timers) != 0 {
		t.Fatal("non-agent/non-loopback expiry")
	}
	for _, v := range a.m.Tunnels {
		if !v.ClosesAt.IsZero() {
			t.Fatalf("unexpected expiry %+v", v)
		}
	}
}

func TestTunnelCreateValidationFailureAndSingleClose(t *testing.T) {
	a, p, _, _ := tunnelsApp(t, &portDialer{})
	for _, tc := range []struct {
		host   string
		port   int
		want   view.TunnelError
		notice view.NoticeText
	}{
		{"", 80, view.TunnelInvalidHost, view.NoticeTunnelInvalidHost},
		{"bad/host", 80, view.TunnelInvalidHost, view.NoticeTunnelInvalidHost},
		{"localhost", 0, view.TunnelInvalidPort, view.NoticeTunnelInvalidPort},
		{"localhost", 65536, view.TunnelInvalidPort, view.NoticeTunnelInvalidPort},
	} {
		a.m.Notices = nil
		a.do(view.Action{Kind: view.DoTunnelCreate, Host: tc.host, Port: tc.port})
		if a.m.TunnelForm.Error != tc.want || a.m.TunnelForm.Pending || len(a.m.Notices) != 1 || a.m.Notices[0].Text != tc.notice {
			t.Fatalf("validation: %+v / %+v", a.m.TunnelForm, a.m.Notices)
		}
	}
	a.do(view.Action{Kind: view.DoTunnelCreate, Host: "Remote.example.", Port: 30207})
	if !a.m.TunnelForm.Pending {
		t.Fatal("missing pending state")
	}
	until(t, p.drain, func() bool { return !a.m.TunnelForm.Pending })
	if len(a.m.Tunnels) != 1 || a.m.Tunnels[0].RemoteHost != "remote.example" || a.m.Tunnels[0].Source != view.TunnelUser || a.m.Tunnels[0].Session != "" {
		t.Fatalf("create: %+v", a.m.Tunnels)
	}
	a.do(view.Action{Kind: view.DoTunnelClose, ID: a.m.Tunnels[0].ID})
	until(t, p.drain, func() bool { return len(a.m.Tunnels) == 0 })
	// A remote dial failure becomes a fixed localized error, never remote text.
	a.current.tunnels.Close()
	a.do(view.Action{Kind: view.DoTunnelCreate, Host: "remote.example", Port: 30207})
	until(t, p.drain, func() bool { return !a.m.TunnelForm.Pending })
	if a.m.TunnelForm.Error != view.TunnelFailed || a.m.Notices[len(a.m.Notices)-1].Text != view.NoticeTunnelFailed {
		t.Fatal("failure not surfaced")
	}
	a.disconnect()
	a.do(view.Action{Kind: view.DoTunnelCreate, Host: "remote.example", Port: 30207})
	if a.m.TunnelForm.Error != view.TunnelUnavailable {
		t.Fatal("disconnected create accepted")
	}
}

func TestTunnelIgnoreOnlyAutoAndClearPortAddress(t *testing.T) {
	for _, settings := range []bool{false, true} {
		t.Run(fmt.Sprint(settings), func(t *testing.T) {
			a, p, _, _ := tunnelsApp(t, &portDialer{})
			c := a.current
			ports := []proto.Port{ownedPort(30208, "127.0.0.1"), ownedPort(30209, "127.0.0.1"), ownedPort(30210, "127.0.0.1")}
			a.applyPorts(c, proto.PortsSnapshot{Ports: ports})
			for i, source := range []tunnel.Source{tunnel.Auto, tunnel.Agent, tunnel.User} {
				if _, _, err := c.tunnels.EnsureFrom(c.ctx, "localhost", 30208+i, 0, source, ""); err != nil {
					t.Fatal(err)
				}
			}
			a.syncTunnels(c)
			if a.visiblePort(30208).TunnelID == "" || a.visiblePort(30208).LocalURL == "" {
				t.Fatal("port missing tunnel data")
			}
			if settings {
				a.m.Settings.IgnoredPorts = []int{30208, 30209, 30210}
				a.syncSettings()
			} else {
				for _, port := range []int{30208, 30209, 30210} {
					a.do(view.Action{Kind: view.DoPortIgnore, Port: port})
				}
			}
			until(t, p.drain, func() bool { return len(a.m.Tunnels) == 2 })
			for _, e := range c.tunnels.Entries() {
				if e.Source == tunnel.Auto {
					t.Fatal("auto survived ignore")
				}
			}
			if v := c.ports[30208]; v.Local != 0 || v.LocalURL != "" || v.TunnelID != "" {
				t.Fatalf("historical local address remained %+v", v)
			}
			a.m.Settings.IgnoredPorts = nil
			a.syncSettings()
			if v := a.visiblePort(30208); v.Local != 0 || v.LocalURL != "" || v.TunnelID != "" {
				t.Fatalf("unignored address stale %+v", v)
			}
		})
	}
}

func TestTunnelCloseKeepsPreviewAndClearsPort(t *testing.T) {
	a, p, _, _ := tunnelsApp(t, &portDialer{})
	c := a.current
	a.applyPorts(c, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30211, "127.0.0.1")}})
	a.do(view.Action{Kind: view.DoPortPreview, Port: 30211})
	until(t, p.drain, func() bool { return len(p.pages) == 1 })
	v := *a.visiblePort(30211)
	if !v.Previewing || v.TunnelID == "" {
		t.Fatalf("preview missing data: %+v", v)
	}
	a.do(view.Action{Kind: view.DoTunnelClose, ID: v.TunnelID})
	until(t, p.drain, func() bool { return a.visiblePort(30211).Local == 0 })
	if got := a.visiblePort(30211); got.LocalURL != "" || got.TunnelID != "" || got.Previewing || len(a.m.Right.Tabs) != 1 || p.pages[0].destroyed != 0 {
		t.Fatalf("close state: %+v / %+v", got, a.m.Right)
	}
}

func TestTunnelIgnoreCancelsPendingForward(t *testing.T) {
	gate := make(chan struct{})
	d := &portDialer{gate: gate}
	a, p, _, _ := tunnelsApp(t, d)
	defer close(gate)
	c := a.current
	a.applyPorts(c, proto.PortsSnapshot{})
	a.applyPorts(c, proto.PortsSnapshot{Ports: []proto.Port{ownedPort(30212, "127.0.0.1")}})
	until(t, p.drain, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return len(d.addrs) > 0 })
	a.do(view.Action{Kind: view.DoPortIgnore, Port: 30212})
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
	if len(c.tunnels.Entries()) != 0 || len(a.m.Tunnels) != 0 || len(c.tunnelState.forwards) != 0 {
		t.Fatal("ignored pending forward survived")
	}
}

func TestTunnelPreviewReusesFirstCreator(t *testing.T) {
	for _, source := range []tunnel.Source{tunnel.Auto, tunnel.User, tunnel.Agent} {
		t.Run(string(source), func(t *testing.T) {
			a, p, _, _ := tunnelsApp(t, &portDialer{})
			c := a.current
			info, _, err := c.tunnels.EnsureFrom(c.ctx, "localhost", 30213, 0, source, "")
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				_, err := a.ShowPreview(a.ctx, chana.Preview{ID: "preview", TunnelID: info.ID, URL: fmt.Sprintf("http://localhost:%d", info.LocalPort), AgentURL: "http://localhost:30213", Remote: 30213, Local: info.LocalPort, Session: &proto.SessionInfo{Name: "first"}})
				done <- err
			}()
			until(t, p.drain, func() bool { return len(p.pages) == 1 })
			p.pages[0].load("", nil)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			e := c.tunnels.Entries()[0]
			want := ""
			if source == tunnel.Agent {
				want = "first"
			}
			if e.Source != source || e.Session != want || len(a.m.Tunnels) != 1 || a.m.Tunnels[0].Session != want {
				t.Fatalf("reuse changed creator %+v", e)
			}
		})
	}
}

func TestTunnelSettingsProjection(t *testing.T) {
	if s := settingsFromDisk(localsettings.Snapshot{}); s.AgentTunnelCloseAfter != 10*time.Minute {
		t.Fatal("missing default")
	}
	for _, d := range []time.Duration{time.Minute, 10 * time.Minute, time.Hour, 0, 123 * time.Second} {
		s := defaultSettings()
		s.AgentTunnelCloseAfter = d
		v := settingsProjection(s)
		if v.Ports.AgentTunnelCloseSeconds.Present != (d != 10*time.Minute) {
			t.Fatal("default override not omitted")
		}
		if got := settingsFromDisk(v).AgentTunnelCloseAfter; got != d {
			t.Fatalf("roundtrip %v = %v", d, got)
		}
	}
}

func TestTunnelAppReceivesConnectionCounts(t *testing.T) {
	// A pipe makes the remote channel stay live while the local socket is open.
	remotes := make(chan net.Conn, 10)
	d := tunnelAppDialer(func(string, string) (net.Conn, error) { a, b := net.Pipe(); remotes <- b; return a, nil })
	a, p, _, _ := tunnelsApp(t, d)
	defer func() {
		for {
			select {
			case c := <-remotes:
				c.Close()
			default:
				return
			}
		}
	}()
	id := agentTunnel(t, a, "localhost", 30214)
	addr := fmt.Sprintf("127.0.0.1:%d", a.m.Tunnels[0].Local)
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	until(t, p.drain, func() bool { return a.m.Tunnels[0].Conns == 1 })
	a.do(view.Action{Kind: view.DoTunnelClose, ID: id})
	until(t, p.drain, func() bool { return len(a.m.Tunnels) == 0 })
}

type tunnelAppDialer func(string, string) (net.Conn, error)

func (d tunnelAppDialer) Dial(network, addr string) (net.Conn, error) { return d(network, addr) }

func TestTunnelServeRestartCallbacks(t *testing.T) {
	a, p, f := startPortsApp(t, []proto.Port{ownedPort(30215, "127.0.0.1")}, &portDialer{})
	c := a.current
	var timers []*fakeTimer
	a.after = func(d time.Duration, fn func()) func() {
		tick := &fakeTimer{d: d, fn: fn}
		timers = append(timers, tick)
		return func() { tick.stopped = true }
	}
	agentTunnel(t, a, "localhost", 30215)
	f.mu.Lock()
	f.ports = nil
	server := f.servers[len(f.servers)-1]
	f.mu.Unlock()
	server.Close()
	until(t, p.drain, func() bool { return c.tunnelState.observed && len(c.portsSnapshot.Ports) == 0 })
	if !a.m.Tunnels[0].ClosesAt.IsZero() || len(timers) != 0 {
		t.Fatal("serve restart baseline inferred missing port")
	}
	f.portChange(t, proto.PortsChangedParams{Added: []proto.Port{ownedPort(30215, "127.0.0.1")}})
	until(t, p.drain, func() bool { return len(c.portsSnapshot.Ports) == 1 })
	f.portChange(t, proto.PortsChangedParams{Removed: []proto.PortAddress{{Port: 30215, Host: "127.0.0.1"}}})
	until(t, p.drain, func() bool { return len(timers) == 1 })
	// Stopping serve while a valid countdown is running must suspend it too.
	f.mu.Lock()
	server = f.servers[len(f.servers)-1]
	f.mu.Unlock()
	server.Close()
	until(t, p.drain, func() bool { return timers[0].stopped })
	timers[0].fn()
	if len(c.tunnels.Entries()) != 1 {
		t.Fatal("unavailable serve closed the agent tunnel")
	}
}
