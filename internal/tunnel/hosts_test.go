package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
	"time"

	"phroura/internal/proto"
)

type dialFunc func(network, addr string) (net.Conn, error)

func (f dialFunc) Dial(network, addr string) (net.Conn, error) { return f(network, addr) }

func TestHostNormalization(t *testing.T) {
	for _, tc := range []struct {
		host, normalized string
		tried            []string
	}{
		{"localhost", "localhost", []string{"127.0.0.1", "::1"}},
		{"LOCALHOST", "localhost", []string{"127.0.0.1", "::1"}},
		{"localhost.", "localhost", []string{"127.0.0.1", "::1"}},
		{"0.0.0.0", "127.0.0.1", []string{"127.0.0.1"}},
		{"127.0.0.1", "127.0.0.1", []string{"127.0.0.1"}},
		{"127.8.9.10", "127.8.9.10", []string{"127.8.9.10"}},
		{"127.255.255.255", "127.255.255.255", []string{"127.255.255.255"}},
		{"::", "::1", []string{"::1"}},
		{"::1", "::1", []string{"::1"}},
		{"0:0:0:0:0:0:0:1", "::1", []string{"::1"}},
	} {
		t.Run(tc.host, func(t *testing.T) {
			got, err := normalizeHost(tc.host)
			if err != nil || got != tc.normalized {
				t.Fatalf("normalizeHost = %q, %v; want %q", got, err, tc.normalized)
			}
			var tried []string
			m := New(dialFunc(func(network, addr string) (net.Conn, error) {
				h, _, err := net.SplitHostPort(addr)
				if err != nil {
					t.Fatal(err)
				}
				tried = append(tried, h)
				return nil, errors.New("not listening")
			}), nil)
			defer m.Close()
			_, _, err = m.Ensure(t.Context(), tc.host, 12345, 0)
			pe, ok := proto.AsError(err)
			if !ok || pe.Code != proto.CodePortNotListening {
				t.Fatalf("Ensure: %v", err)
			}
			if !reflect.DeepEqual(tried, tc.tried) {
				t.Fatalf("dialed %v; want %v", tried, tc.tried)
			}
		})
	}
}

func TestRejectNonLoopback(t *testing.T) {
	m := New(dialFunc(func(string, string) (net.Conn, error) {
		t.Error("dialed invalid target")
		return nil, errors.New("unexpected dial")
	}), nil)
	defer m.Close()
	for _, host := range []string{"", "example.com", "10.0.0.1", "128.0.0.1", "2001:db8::1", "[::1]", "localhost.evil", "::1%lo",
		// IPv4-mapped IPv6 is not loopback (protocol §5.5): one definition for preview.open and tunnels.
		"::ffff:127.0.0.1"} {
		// Agents' tunnels (Ensure) and those of ports found listening.
		_, _, err := m.Ensure(t.Context(), host, 80, 0)
		pe, ok := proto.AsError(err)
		if !ok || pe.Code != proto.CodeInvalidParams {
			t.Errorf("Ensure(%q): %v", host, err)
		}
		_, _, err = m.EnsureFrom(t.Context(), host, 80, 0, Auto, "")
		if pe, ok := proto.AsError(err); !ok || pe.Code != proto.CodeInvalidParams {
			t.Errorf("EnsureFrom(%q, auto): %v", host, err)
		}
	}
}

// The user's own tunnels may reach other hosts, by a literal IP or a host
// name, but not by what is neither.
func TestRejectInvalidHost(t *testing.T) {
	m := New(dialFunc(func(string, string) (net.Conn, error) {
		t.Error("dialed invalid target")
		return nil, errors.New("unexpected dial")
	}), nil)
	defer m.Close()
	for _, host := range []string{"", "[::1]", "::1%lo", "bad host", "foo:80", "https://example.com", "-host", "host-", "foo..bar", ".", "foo/../bar"} {
		_, _, err := m.EnsureFrom(t.Context(), host, 80, 0, User, "")
		pe, ok := proto.AsError(err)
		if !ok || pe.Code != proto.CodeInvalidParams {
			t.Errorf("EnsureFrom(%q, user): %v", host, err)
		}
	}
	for _, host := range []string{"example.com", "10.0.0.1", "2001:db8::1"} {
		if got, err := NormalizeHost(host); err != nil || got != host {
			t.Errorf("NormalizeHost(%q) = %q, %v", host, got, err)
		}
	}
	for _, port := range []int{-1, 0, 65536} {
		_, _, err := m.Ensure(t.Context(), "localhost", port, 0)
		pe, ok := proto.AsError(err)
		if !ok || pe.Code != proto.CodeInvalidParams {
			t.Errorf("Ensure port %d: %v", port, err)
		}
	}
}

func TestHostKeys(t *testing.T) {
	d := dialFunc(func(string, string) (net.Conn, error) { a, b := net.Pipe(); b.Close(); return a, nil })
	m := New(d, nil)
	defer m.Close()
	port := freePort(t)
	ensure := func(host string) proto.TunnelInfo {
		t.Helper()
		info, _, err := m.Ensure(t.Context(), host, port, 0)
		if err != nil {
			t.Fatal(err)
		}
		// Inspect every listener, including random-port fallbacks.
		for _, tun := range m.byPort {
			for _, l := range tun.listeners {
				if !l.Addr().(*net.TCPAddr).IP.IsLoopback() {
					t.Errorf("non-loopback listener: %s", l.Addr())
				}
			}
		}
		return info
	}
	local := ensure("LOCALHOST")
	v4 := ensure("127.0.0.1")
	if local.ID == v4.ID || !v4.Created {
		t.Fatal("localhost and 127.0.0.1 shared a tunnel")
	}
	if got := ensure("0.0.0.0"); got.ID != v4.ID || got.Created {
		t.Fatal("0.0.0.0 did not reuse 127.0.0.1")
	}
	v6 := ensure("::1")
	if got := ensure("::"); got.ID != v6.ID || got.Created {
		t.Fatal(":: did not reuse ::1")
	}
	other := ensure("127.0.0.2")
	list := m.List()
	if len(list) != 4 {
		t.Fatalf("List = %+v", list)
	}
	for i, info := range list {
		if info.ID != fmt.Sprintf("tn_%d", i+1) || info.Created {
			t.Errorf("List[%d] = %+v", i, info)
		}
	}
	if other.ID == v4.ID {
		t.Fatal("different IPv4 loopback hosts shared a tunnel")
	}
	m.Close()
	if len(m.List()) != 0 {
		t.Fatal("List after Close is not empty")
	}
	if _, _, err := m.Ensure(t.Context(), "localhost", port, 0); err == nil {
		t.Fatal("Ensure after Close succeeded")
	}
}

func TestLocalhostFollowsServer(t *testing.T) {
	d := newFakeDialer()
	m := New(d, nil)
	defer m.Close()
	port := freePort(t)
	server := func(body string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		t.Cleanup(srv.Close)
		return srv
	}
	s4, s6 := server("v4"), server("v6")
	addr4, addr6 := net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), net.JoinHostPort("::1", strconv.Itoa(port))
	d.route(addr4, s4.Listener.Addr().String())
	var id string
	for _, body := range []string{"v4", "v6", "v4"} {
		if body == "v6" {
			d.mu.Lock()
			delete(d.routes, addr4)
			d.mu.Unlock()
			d.route(addr6, s6.Listener.Addr().String())
		}
		if body == "v4" {
			d.route(addr4, s4.Listener.Addr().String())
		}
		info, _, err := m.Ensure(t.Context(), "localhost", port, 0)
		if err != nil {
			t.Fatal(err)
		}
		if id != "" && (info.ID != id || info.Created) {
			t.Fatal("moving server replaced its tunnel")
		}
		id = info.ID
		hc := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		resp, err := hc.Get("http://127.0.0.1:" + strconv.Itoa(info.LocalPort))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || string(got) != body {
			t.Fatalf("forwarded body = %q, %v; want %s", got, err, body)
		}
	}
}

func TestPortWaitCancellation(t *testing.T) {
	for _, closeManager := range []bool{false, true} {
		t.Run(fmt.Sprint(closeManager), func(t *testing.T) {
			probed := make(chan struct{}, 1)
			m := New(dialFunc(func(string, string) (net.Conn, error) {
				select {
				case probed <- struct{}{}:
				default:
				}
				return nil, errors.New("not listening")
			}), nil)
			defer m.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, _, err := m.Ensure(ctx, "localhost", 12345, 300*time.Second); done <- err }()
			<-probed
			if closeManager {
				m.Close()
			} else {
				cancel()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Error("wait succeeded")
				}
			case <-time.After(time.Second):
				t.Fatal("wait did not end")
			}
		})
	}
}

func TestDialWait(t *testing.T) {
	for _, tc := range []struct {
		name        string
		portWait    time.Duration
		answerAfter time.Duration
	}{
		{name: "unanswered"},
		{name: "longer port wait", portWait: 300 * time.Millisecond, answerAfter: 150 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release, dialDone := make(chan struct{}), make(chan struct{})
			a, b := net.Pipe()
			defer b.Close()
			m := New(dialFunc(func(string, string) (net.Conn, error) {
				defer close(dialDone)
				var answer <-chan time.Time
				if tc.answerAfter > 0 {
					timer := time.NewTimer(tc.answerAfter)
					defer timer.Stop()
					answer = timer.C
				}
				select {
				case <-release:
				case <-answer:
				}
				return a, nil
			}), nil)
			m.dialWait = 20 * time.Millisecond
			defer func() {
				close(release)
				m.Close()
				<-dialDone
				b.SetReadDeadline(time.Now().Add(time.Second))
				if _, err := b.Read(make([]byte, 1)); err != io.EOF {
					t.Errorf("probe connection was not closed: %v", err)
				}
			}()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			_, _, err := m.Ensure(ctx, "127.0.0.1", 12345, tc.portWait)
			if tc.answerAfter > 0 {
				if err != nil {
					t.Fatalf("Ensure: %v", err)
				}
			} else {
				var pe *proto.Error
				if !errors.As(err, &pe) || pe.Code != proto.CodeTunnelFailed {
					t.Fatalf("Ensure: %v; want tunnel_failed", err)
				}
			}
		})
	}
}

// A peer need not answer a direct-tcpip open before the channel closes. Even
// Dialer's non-context API must not keep a canceled Ensure waiting for it.
func TestCancelDuringDial(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	a, b := net.Pipe()
	defer b.Close()
	dialDone := make(chan struct{})
	m := New(dialFunc(func(string, string) (net.Conn, error) { close(entered); <-release; close(dialDone); return a, nil }), nil)
	defer m.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, _, err := m.Ensure(ctx, "localhost", 12345, 300*time.Second); done <- err }()
	<-entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Ensure: %v", err)
		}
	case <-time.After(time.Second):
		t.Error("Ensure blocked in Dial")
	}
	close(release)
	<-dialDone
	b.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := b.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("late connection was not closed: %v", err)
	}
}
