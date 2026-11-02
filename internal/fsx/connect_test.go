package fsx

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sshPeer is an in-process SSH server. No external host or credentials are used.
func sshPeer(t *testing.T, serve func(ssh.NewChannel)) *ssh.Client {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		peer, channels, requests, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		defer peer.Close()
		go ssh.DiscardRequests(requests)
		for ch := range channels {
			go serve(ch)
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User: "test", HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); await(t, finished) })
	return client
}

func TestRepeatedCanceledWaitersShareChannelOpen(t *testing.T) {
	var opens, dials atomic.Int32
	reached, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	client := sshPeer(t, func(ch ssh.NewChannel) {
		if opens.Add(1) == 1 {
			close(reached)
		}
		// Never answer channel-open until test cleanup, regardless of how
		// many callers cancel. Count protocol requests, not goroutine totals.
		<-release
		_ = ch.Reject(ssh.Prohibited, "")
	})
	c := New(client, Options{Dial: func(ctx context.Context) (*sftp.Client, func(), error) {
		dials.Add(1)
		return Connect(ctx, client)
	}})
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Home(ctx); done <- err }()
	await(t, reached)
	cancel()
	awaitError(t, done, context.Canceled)
	for range 20 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		_, err := c.Home(ctx)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrNoSession) {
			t.Fatalf("pending dial: %v; want deadline and ErrNoSession", err)
		}
	}
	if dials.Load() != 1 || opens.Load() != 1 {
		t.Fatalf("pending dial accumulated: dials %d, channel opens %d", dials.Load(), opens.Load())
	}
	closed := make(chan error, 1)
	go func() { closed <- c.Close() }()
	awaitError(t, closed, nil)
	if _, err := c.Home(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: %v", err)
	}
	if _, _, err := client.SendRequest("keepalive@test", true, nil); err != nil {
		t.Fatalf("Close shut down the shared SSH transport: %v", err)
	}
}

func TestConnectRefusals(t *testing.T) {
	for _, reason := range []ssh.RejectionReason{ssh.Prohibited, ssh.ResourceShortage} {
		t.Run(reason.String(), func(t *testing.T) {
			client := sshPeer(t, func(ch ssh.NewChannel) { _ = ch.Reject(reason, "UNTRUSTED") })
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, _, err := Connect(ctx, client)
			if !errors.Is(err, ErrNoSession) || err.Error() != ErrNoSession.Error() {
				t.Fatalf("channel refused: %v", err)
			}
		})
	}
	t.Run("subsystem", func(t *testing.T) {
		client := sshPeer(t, func(ch ssh.NewChannel) {
			stream, requests, err := ch.Accept()
			if err != nil {
				return
			}
			defer stream.Close()
			for r := range requests {
				_ = r.Reply(false, nil)
			}
		})
		_, _, err := Connect(context.Background(), client)
		if !errors.Is(err, ErrNoSFTP) {
			t.Fatalf("subsystem refused: %v", err)
		}
	})
}

func TestConnectAndPipeCancellation(t *testing.T) {
	for _, phase := range []string{"channel", "subsystem", "handshake", "operation"} {
		t.Run(phase, func(t *testing.T) {
			reached, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			// Register first, so a blocked server is released after SSH closes.
			t.Cleanup(func() { close(release) })
			client := sshPeer(t, func(ch ssh.NewChannel) {
				if phase == "channel" {
					close(reached)
					<-release
					_ = ch.Reject(ssh.Prohibited, "")
					return
				}
				stream, requests, err := ch.Accept()
				if err != nil {
					return
				}
				defer stream.Close()
				for r := range requests {
					if r.Type != "subsystem" {
						_ = r.Reply(false, nil)
						continue
					}
					if phase == "subsystem" {
						close(reached)
						<-release
						return
					}
					_ = r.Reply(true, nil)
					if phase == "handshake" {
						close(reached)
						<-release
						return
					}
					h := &handlers{block: func(_, _ string) { once.Do(func() { close(reached) }); <-release }}
					srv := sftp.NewRequestServer(stream, sftp.Handlers{FileGet: h, FileList: h})
					_ = srv.Serve()
					return
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				if phase == "operation" {
					c := New(client, Options{})
					defer c.Close()
					_, err := c.Home(ctx)
					done <- err
				} else {
					_, cleanup, err := Connect(ctx, client)
					if cleanup != nil {
						cleanup()
					}
					done <- err
				}
			}()
			await(t, reached)
			cancel()
			awaitError(t, done, context.Canceled)
			// The shared SSH transport must remain usable after cancellation.
			if _, _, err := client.SendRequest("keepalive@test", false, nil); err != nil {
				t.Fatalf("shared SSH connection closed: %v", err)
			}
		})
	}
}
