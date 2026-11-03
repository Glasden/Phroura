package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestFirstCreatorAndRemoteHost(t *testing.T) {
	for _, source := range []Source{Auto, User, Agent} {
		t.Run(string(source), func(t *testing.T) {
			m := New(dialFunc(func(string, string) (net.Conn, error) { a, b := net.Pipe(); b.Close(); return a, nil }), nil)
			defer m.Close()
			info, _, err := m.EnsureFrom(t.Context(), "LOCALHOST.", freePort(t), 0, source, "first")
			if err != nil {
				t.Fatal(err)
			}
			again, _, err := m.Ensure(t.Context(), "localhost", info.RemotePort, 0)
			if err != nil || again.ID != info.ID || again.Created {
				t.Fatalf("reuse: %+v %v", again, err)
			}
			m.Tag(info.ID, Agent, "later")
			e := m.Entries()[0]
			wantSession := ""
			if source == Agent {
				wantSession = "first"
			}
			if e.Source != source || e.Session != wantSession || e.RemoteHost != "localhost" {
				t.Fatalf("entry: %+v", e)
			}
			m.mu.Lock()
			for _, tun := range m.byPort {
				for _, l := range tun.listeners {
					if !l.Addr().(*net.TCPAddr).IP.IsLoopback() {
						t.Errorf("nonloopback: %v", l.Addr())
					}
				}
			}
			m.mu.Unlock()
		})
	}
}

func TestAgentTag(t *testing.T) {
	m := New(dialFunc(func(string, string) (net.Conn, error) { a, b := net.Pipe(); b.Close(); return a, nil }), nil)
	defer m.Close()
	info, _, err := m.Ensure(t.Context(), "localhost", freePort(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	m.Tag(info.ID, Agent, "first")
	m.Tag(info.ID, Agent, "second")
	if got := m.Entries()[0]; got.Source != Agent || got.Session != "first" {
		t.Fatalf("entry: %+v", got)
	}
}

func TestReconcileSessions(t *testing.T) {
	m := New(dialFunc(func(string, string) (net.Conn, error) { a, b := net.Pipe(); b.Close(); return a, nil }), nil)
	defer m.Close()
	open := func(source Source, session string) string {
		t.Helper()
		info, _, err := m.EnsureFrom(t.Context(), "localhost", freePort(t), 0, source, session)
		if err != nil {
			t.Fatal(err)
		}
		return info.ID
	}
	renamed, gone, kept, user := open(Agent, "a"), open(Agent, "b"), open(Agent, "c"), open(User, "")
	changes := 0
	m.OnChange(func() { changes++ })
	// A swap and a removal at once, as a tmux snapshot gives them.
	m.ReconcileSessions(map[string]string{"a": "b", "b": "", "x": "y"})
	sessions := map[string]string{}
	for _, e := range m.Entries() {
		sessions[e.ID] = e.Session
	}
	if sessions[renamed] != "b" || sessions[gone] != "" || sessions[kept] != "c" || sessions[user] != "" || changes != 1 {
		t.Fatalf("sessions %v, %d changes", sessions, changes)
	}
	// The gone session's tunnel is no one's for good: a new session with
	// its name, or a late Tag, does not own it.
	m.Tag(gone, Agent, "b")
	for _, e := range m.Entries() {
		if e.ID == gone && e.Session != "" {
			t.Fatalf("a gone session's tunnel tagged: %+v", e)
		}
	}
	before := changes
	m.ReconcileSessions(map[string]string{"z": ""})
	if changes != before {
		t.Fatal("notified without a change")
	}
}

// An open still waiting for its port when its session goes publishes a
// tunnel no session owns; one whose session was renamed, the new name's.
func TestReconcileSessionsPendingOpen(t *testing.T) {
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	d := newFakeDialer()
	m := New(d, nil)
	defer m.Close()
	gonePort, renamedPort := freePort(t), freePort(t)
	type opened struct {
		info proto.TunnelInfo
		err  error
	}
	open := func(port int, session string) <-chan opened {
		done := make(chan opened, 1)
		go func() {
			info, _, err := m.EnsureFrom(t.Context(), "127.0.0.1", port, time.Hour, Agent, session)
			done <- opened{info, err}
		}()
		return done
	}
	gone, renamed := open(gonePort, "a"), open(renamedPort, "b")
	deadline := time.Now().Add(time.Second)
	for d.count() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("probes never started")
		}
		time.Sleep(time.Millisecond)
	}
	m.ReconcileSessions(map[string]string{"a": "", "b": "c"})
	d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(gonePort)), server.Addr().String())
	d.route(net.JoinHostPort("127.0.0.1", strconv.Itoa(renamedPort)), server.Addr().String())
	sessions := map[string]string{}
	for _, ch := range []<-chan opened{gone, renamed} {
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatal(r.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("open still waiting")
		}
	}
	for _, e := range m.Entries() {
		sessions[strconv.Itoa(e.RemotePort)] = e.Session
	}
	if sessions[strconv.Itoa(gonePort)] != "" || sessions[strconv.Itoa(renamedPort)] != "c" {
		t.Fatalf("sessions %v", sessions)
	}
	// Orphaned for good: a later open from a new session with the gone
	// one's name does not take it.
	for _, e := range m.Entries() {
		if e.RemotePort == gonePort {
			m.Tag(e.ID, Agent, "a")
		}
	}
	for _, e := range m.Entries() {
		if e.RemotePort == gonePort && e.Session != "" {
			t.Fatalf("tagged: %+v", e)
		}
	}
}

func TestConnectionChangesAndSingleClose(t *testing.T) {
	// Real local TCP streams exercise both copy directions and listener cleanup.
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		for {
			c, err := server.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	d := newFakeDialer()
	port := freePort(t)
	d.route(fmt.Sprintf("127.0.0.1:%d", port), server.Addr().String())
	m := New(d, nil)
	defer m.Close()
	updates := make(chan []Entry, 100)
	m.OnChange(func() { updates <- m.Entries(); m.List() }) // reentry proves neither lock is held
	info, _, err := m.Ensure(t.Context(), "127.0.0.1", port, 0)
	if err != nil {
		t.Fatal(err)
	}
	waitCount := func(n int) {
		t.Helper()
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		for {
			select {
			case es := <-updates:
				if len(es) == 1 && es[0].Conns == n {
					return
				}
			case <-timer.C:
				t.Fatalf("no change notification for %d connections; entries=%+v", n, m.Entries())
			}
		}
	}
	local := fmt.Sprintf("127.0.0.1:%d", info.LocalPort)
	c, err := net.Dial("tcp", local)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitCount(1)
	c.SetDeadline(time.Now().Add(time.Second))
	c.Write([]byte("a"))
	b := make([]byte, 1)
	if _, err := io.ReadFull(c, b); err != nil || string(b) != "a" {
		t.Fatalf("forward: %q %v", b, err)
	}
	if got := m.Entries()[0].Conns; got != 1 {
		t.Fatalf("counted both halves: %d", got)
	}
	c.Close()
	waitCount(0)
	c, err = net.Dial("tcp", local)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitCount(1)
	m.Close(info.ID)
	c.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := c.Read(b); err == nil {
		t.Fatal("live connection survived close")
	}
	if dial, err := net.DialTimeout("tcp", local, time.Second); err == nil {
		dial.Close()
		t.Fatal("listener survived close")
	}
	if len(m.Entries()) != 0 {
		t.Fatal("closed entry remained")
	}
	next, _, err := m.Ensure(t.Context(), "127.0.0.1", port, 0)
	if err != nil || !next.Created || next.ID == info.ID {
		t.Fatalf("new Ensure: %+v %v", next, err)
	}
}

func TestSingleCloseCancelsPendingEnsure(t *testing.T) {
	d := newFakeDialer()
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	d.route("127.0.0.1:30177", server.Addr().String())
	m := New(d, nil)
	defer m.Close()
	info, _, err := m.Ensure(t.Context(), "127.0.0.1", 30177, 0)
	if err != nil {
		t.Fatal(err)
	}
	d.failAll(errors.New("not listening"))
	done := make(chan error, 1)
	go func() { _, _, err := m.Ensure(t.Context(), "127.0.0.1", 30177, time.Hour); done <- err }()
	deadline := time.Now().Add(time.Second)
	for d.count() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("probe never started")
		}
		time.Sleep(time.Millisecond)
	}
	m.Close(info.ID)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("pending Ensure: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Ensure still waiting")
	}
}

// tunnel.open's local port: the one asked for, else the remote port's
// number; a taken one gives way with a warning, and a reused tunnel says
// where it listens (protocol §5.5).
func TestOpenLocalPort(t *testing.T) {
	m := New(dialFunc(func(string, string) (net.Conn, error) { a, b := net.Pipe(); b.Close(); return a, nil }), nil)
	defer m.Close()
	remote, local := freePort(t), freePort(t)
	info, warnings, err := m.Open(t.Context(), Request{Host: "localhost", RemotePort: remote, LocalPort: local, Source: Agent, Session: "s"})
	if err != nil || info.LocalPort != local || len(warnings) != 0 {
		t.Fatalf("asked local port: %+v %q %v", info, warnings, err)
	}
	again, warnings, err := m.Open(t.Context(), Request{Host: "localhost", RemotePort: remote, LocalPort: freePort(t), Source: Agent})
	if err != nil || again.ID != info.ID || again.Created || len(warnings) != 1 || !strings.Contains(warnings[0], fmt.Sprint(local)) {
		t.Fatalf("reuse with another local port: %+v %q %v", again, warnings, err)
	}
	if _, warnings, _ := m.Open(t.Context(), Request{Host: "localhost", RemotePort: remote, Source: Agent}); len(warnings) != 0 {
		t.Fatalf("reuse without a local port: %q", warnings)
	}
	// A taken local port gives way.
	taken, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	busy := taken.Addr().(*net.TCPAddr).Port
	other, warnings, err := m.Open(t.Context(), Request{Host: "localhost", RemotePort: freePort(t), LocalPort: busy, Source: Agent})
	if err != nil || other.LocalPort == busy || len(warnings) != 1 || warnings[0] != fmt.Sprintf("local port %d is taken; using %d", busy, other.LocalPort) {
		t.Fatalf("taken local port: %+v %q %v", other, warnings, err)
	}
	if _, _, err := m.Open(t.Context(), Request{Host: "localhost", RemotePort: 80, LocalPort: 70000, Source: Agent}); err == nil {
		t.Fatal("invalid local port")
	}
}

// Only a tunnel the user confirmed reaches past the server's loopback for an
// agent; the flag means nothing for ports found listening.
func TestOpenRemoteNeedsConfirmation(t *testing.T) {
	var dialed []string
	m := New(dialFunc(func(_, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}), nil)
	defer m.Close()
	if _, _, err := m.Open(t.Context(), Request{Host: "10.0.3.12", RemotePort: 5432, Source: Agent}); err == nil {
		t.Fatal("an agent's tunnel to another host without confirmation")
	}
	if _, _, err := m.Open(t.Context(), Request{Host: "10.0.3.12", RemotePort: 5432, Source: Auto, Remote: true}); err == nil {
		t.Fatal("an automatic tunnel to another host")
	}
	if len(dialed) != 0 {
		t.Fatalf("dialed %v", dialed)
	}
	info, _, err := m.Open(t.Context(), Request{Host: "DB.Internal.", RemotePort: 5432, Source: Agent, Session: "s", Remote: true})
	if err != nil || len(dialed) != 1 || dialed[0] != "db.internal:5432" {
		t.Fatalf("confirmed: %+v %v %v", info, err, dialed)
	}
	if e := m.Entries()[0]; e.Source != Agent || e.Session != "s" || e.RemoteHost != "db.internal" {
		t.Fatalf("entry %+v", e)
	}
}
