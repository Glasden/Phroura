package conn

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"phroura/internal/sshx"
)

// This fixture needs no shell, forwarding or external sshd. Closing the listener
// and all accepted transports also joins its server goroutines.
type localServer struct {
	listener   net.Listener
	config     *ssh.ServerConfig
	reject     atomic.Bool
	mu         sync.Mutex
	transports []net.Conn
	wg         sync.WaitGroup
	acceptDone chan struct{}
}

func newLocalServer(t *testing.T, configure ...func(*ssh.ServerConfig)) (*localServer, sshx.HostConfig) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	host, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &localServer{listener: ln, acceptDone: make(chan struct{})}
	s.config = &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if s.reject.Load() || !bytes.Equal(k.Marshal(), signer.PublicKey().Marshal()) {
			return nil, errors.New("key denied")
		}
		return &ssh.Permissions{}, nil
	}}
	s.config.AddHostKey(host)
	for _, setup := range configure {
		setup(s.config)
	}
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "id")
	block, err := ssh.MarshalPrivateKey(key, "synthetic fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	kh := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(kh, []byte(knownhosts.Line([]string{knownhosts.Normalize(ln.Addr().String())}, host.PublicKey())+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s.wg.Go(func() {
		defer close(s.acceptDone)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.transports = append(s.transports, c)
			s.mu.Unlock()
			s.wg.Go(func() {
				defer c.Close()
				sc, channels, requests, err := ssh.NewServerConn(c, s.config)
				if err != nil {
					return
				}
				defer sc.Close()
				s.wg.Go(func() { ssh.DiscardRequests(requests) })
				for ch := range channels {
					ch.Reject(ssh.UnknownChannelType, "unsupported")
				}
			})
		}
	})
	t.Cleanup(func() { ln.Close(); <-s.acceptDone; s.drop(); s.wg.Wait() })
	return s, sshx.HostConfig{HostName: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "alice", IdentityFiles: []string{keyPath}, UserKnownHostsFiles: []string{kh}}
}
func (s *localServer) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.transports {
		c.Close()
	}
	s.transports = nil
}

func TestRealSSHReconnectThenAuthenticationStops(t *testing.T) {
	srv, hc := newLocalServer(t)
	clock := newClock()
	states := make(chan State, 50)
	connected := make(chan bool, 5)
	var attempts atomic.Int32
	m := New(Options{
		Clock: clock, Random: func() float64 { return .5 },
		Dial: func(ctx context.Context, reconnect bool) (*ssh.Client, error) {
			attempts.Add(1)
			return sshx.Dial(ctx, nil, hc, sshx.DialOptions{Timeout: 3 * time.Second, KeepAlive: -1})
		},
		OnState:     func(s State) { states <- s },
		OnConnected: func(_ *ssh.Client, reconnect bool) { connected <- reconnect },
	})
	t.Cleanup(func() { m.Close(); receive(t, m.Done()) })
	h := &harness{t: t, clock: clock, m: m, states: states}
	h.state(Connected)
	if receive(t, connected) {
		t.Fatal("initial dial marked reconnect")
	}
	srv.drop()
	h.waiting(Reconnecting)
	clock.advance(time.Second)
	h.state(Connected)
	if !receive(t, connected) {
		t.Fatal("reconnect callback missing")
	}
	srv.reject.Store(true)
	srv.drop()
	h.waiting(Reconnecting)
	clock.advance(time.Second)
	state := h.state(Disconnected)
	var auth *sshx.AuthenticationError
	if state.Reason != Failure || !errors.As(state.Err, &auth) {
		t.Fatalf("state=%+v", state)
	}
	clock.advance(24 * time.Hour)
	m.Close()
	receive(t, m.Done())
	if n := attempts.Load(); n != 3 {
		t.Fatalf("dials=%d, want exactly 3", n)
	}
}
