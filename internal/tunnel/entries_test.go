package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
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
