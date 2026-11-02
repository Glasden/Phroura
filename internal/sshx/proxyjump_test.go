package sshx

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// stalledJumpConn stops delivering packets after the direct-tcpip open, so
// neither the target banner nor a channel-close reply can reach the client.
type stalledJumpConn struct {
	net.Conn
	stall   atomic.Bool
	blocked chan struct{}
	done    chan struct{}
	once    sync.Once
}

func (c *stalledJumpConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.stall.Load() {
		close(c.blocked)
		<-c.done
		return 0, net.ErrClosed
	}
	return n, err
}

func (c *stalledJumpConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return c.Conn.Close()
}

func stalledJump(t *testing.T, f *fixture) (*testServer, <-chan struct{}) {
	t.Helper()
	_, hostKey := newEd25519Signer(t)
	s := newTestServer(t, f.userKey, hostKey)
	blocked := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		raw, err := s.ln.Accept()
		if err != nil {
			return
		}
		c := &stalledJumpConn{Conn: raw, blocked: blocked, done: make(chan struct{})}
		defer c.Close()
		s.mu.Lock()
		s.conns = append(s.conns, c)
		s.mu.Unlock()
		sc, chans, reqs, err := ssh.NewServerConn(c, s.config)
		if err != nil {
			return
		}
		defer sc.Close()
		go ssh.DiscardRequests(reqs)
		for nc := range chans {
			if nc.ChannelType() != "direct-tcpip" {
				nc.Reject(ssh.UnknownChannelType, "unsupported")
				continue
			}
			// Arm before confirming the open: even an already pending Read
			// must withhold the next packet (the target's client banner).
			c.stall.Store(true)
			ch, requests, err := nc.Accept()
			if err != nil {
				return
			}
			go ssh.DiscardRequests(requests)
			// Accept the tunnel but never send the target's SSH banner.
			io.Copy(io.Discard, ch)
			return
		}
	}()
	t.Cleanup(func() {
		s.close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("stalled jump server did not stop")
		}
	})
	return s, blocked
}

func TestDialProxyJumpStalledHandshake(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			jump, blocked := stalledJump(t, f)
			cfg := f.parse(t, f.hostBlock("jump", jump)+
				"Host target\n  HostName target.invalid\n  User alice\n  IdentityFile none\n  ProxyJump jump\n")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			timeout := time.Second
			if mode == "cancel" {
				timeout = time.Minute
			}
			result := make(chan error, 1)
			done := make(chan struct{})
			go func() {
				defer close(done)
				client, err := Dial(ctx, cfg, cfg.Lookup("target"), DialOptions{
					Timeout: timeout, HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1,
				})
				if client != nil {
					client.Close()
				}
				result <- err
			}()
			// Clean up a stuck Dial even when running against the broken code.
			t.Cleanup(func() {
				cancel()
				jump.close()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Error("stalled Dial did not stop after cleanup")
				}
			})
			select {
			case <-blocked:
			case err := <-result:
				t.Fatalf("Dial returned before target handshake stalled: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("target handshake did not start")
			}
			if mode == "cancel" {
				cancel()
			}
			select {
			case err := <-result:
				if mode == "cancel" {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("Dial error = %v, want context.Canceled", err)
					}
					return
				}
				var ce *ConnectError
				if !errors.As(err, &ce) || !ce.Timeout || ce.AuthStarted || ce.Addr != "target.invalid:22" || ce.Duration != timeout || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("Dial error = %v, want target handshake timeout before authentication", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("Dial did not return within 5s after stalled target handshake (%s)", mode)
			}
		})
	}
}
