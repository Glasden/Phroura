package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestDialPasswordOnlyAuthentication(t *testing.T) {
	f := newFixture(t)
	_, host := newEd25519Signer(t)
	srv := newTestServer(t, nil, host)
	srv.config.PublicKeyCallback = nil
	srv.config.PasswordCallback = func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, errors.New("password denied") }
	srv.start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, host.PublicKey()))
	cfg := f.parse(t, f.hostBlock("srv", srv, "IdentityFile none"))
	_, err := Dial(testCtx(t), cfg, cfg.Lookup("srv"), DialOptions{Timeout: 3 * time.Second, Passphrase: func(PassphraseRequest) ([]byte, error) { t.Error("publickey callback should not run"); return nil, nil }})
	var auth *AuthenticationError
	var handshake *HandshakeError
	if !errors.As(err, &auth) || errors.As(err, &handshake) || Retryable(err) || len(auth.Files) != 0 {
		t.Fatalf("error=%v, want terminal authentication failure with no keys", err)
	}
	if !strings.Contains(err.Error(), "no keys offered") || strings.Contains(err.Error(), "offered keys: ") {
		t.Fatalf("error does not explain the unsupported auth method: %v", err)
	}
}

func TestDialTimeoutAfterHostKeyWithoutPublicKeyCallback(t *testing.T) {
	f := newFixture(t)
	_, host := newEd25519Signer(t)
	srv := newTestServer(t, nil, host)
	srv.config.PublicKeyCallback = nil
	srv.config.PasswordCallback = func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, errors.New("denied") }
	release := make(chan struct{})
	defer close(release)
	srv.config.AuthLogCallback = func(_ ssh.ConnMetadata, method string, _ error) {
		if method == "none" {
			<-release
		}
	}
	srv.start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, host.PublicKey()))
	cfg := f.parse(t, f.hostBlock("srv", srv))
	_, err := Dial(testCtx(t), cfg, cfg.Lookup("srv"), DialOptions{Timeout: 3 * time.Second})
	var ce *ConnectError
	if !errors.As(err, &ce) || !ce.Timeout || !ce.AuthStarted || ce.Duration != 3*time.Second || Retryable(err) {
		t.Fatalf("error=%v, want terminal timeout after initial host key check", err)
	}
}

func TestDialInvalidPortIsNotRetryable(t *testing.T) {
	for _, port := range []int{-1, 65536} {
		t.Run(fmt.Sprint(port), func(t *testing.T) {
			_, err := Dial(context.Background(), nil, HostConfig{HostName: "127.0.0.1", Port: port}, DialOptions{})
			var ce *ConnectError
			if err == nil || errors.As(err, &ce) || Retryable(err) || !strings.Contains(err.Error(), "invalid port") {
				t.Fatalf("error=%v, want nonretryable configuration error", err)
			}
		})
	}
}

func TestNetworkDialErrorFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		via, want bool
	}{
		{"dial network error", &net.OpError{Op: "dial", Err: errors.New("refused")}, false, true},
		{"DNS", &net.DNSError{Err: "no such host"}, false, true},
		{"bad address", &net.OpError{Op: "dial", Err: &net.AddrError{Err: "bad address"}}, false, false},
		{"bad IP", &net.OpError{Op: "dial", Err: &net.ParseError{Type: "IP", Text: "bad"}}, false, false},
		{"unknown direct", errors.New("unknown"), false, false},
		{"wrong operation", &net.OpError{Op: "read", Err: io.EOF}, false, false},
		{"jump EOF", io.EOF, true, true},
		{"jump unexpected EOF", io.ErrUnexpectedEOF, true, true},
		{"jump closed", net.ErrClosed, true, true},
		{"jump reset", &net.OpError{Op: "read", Err: io.EOF}, true, true},
		{"jump unknown", errors.New("unknown"), true, false},
		{"jump bad address", &net.AddrError{Err: "bad address"}, true, false},
		{"connection failed", &ssh.OpenChannelError{Reason: ssh.ConnectionFailed}, true, true},
		{"prohibited", &ssh.OpenChannelError{Reason: ssh.Prohibited}, true, false},
		{"unknown channel", &ssh.OpenChannelError{Reason: ssh.UnknownChannelType}, true, false},
		{"resource shortage", &ssh.OpenChannelError{Reason: ssh.ResourceShortage}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := networkDialError(fmt.Errorf("wrapped: %w", tc.err), tc.via); got != tc.want {
				t.Fatalf("networkDialError=%v, want %v", got, tc.want)
			}
		})
	}
}

func TestDialJumpChannelRejectionClassification(t *testing.T) {
	f := newFixture(t)
	_, host := newEd25519Signer(t)
	for _, forward := range []bool{false, true} {
		t.Run(fmt.Sprintf("forward=%v", forward), func(t *testing.T) {
			jump := newTestServer(t, f.userKey, host)
			jump.forward = forward
			jump.start()
			target := newTestServer(t, f.userKey, host)
			target.close()
			writeFile(t, f.khPath, knownHostsLine(jump.addr, host.PublicKey()), knownHostsLine(target.addr, host.PublicKey()))
			cfg := f.parse(t, f.hostBlock("jump", jump)+f.hostBlock("target", target, "ProxyJump jump"))
			_, err := Dial(testCtx(t), cfg, cfg.Lookup("target"), DialOptions{Timeout: 5 * time.Second})
			var channel *ssh.OpenChannelError
			var ce *ConnectError
			wantReason := ssh.UnknownChannelType
			if forward {
				wantReason = ssh.ConnectionFailed
			}
			if !errors.As(err, &channel) || channel.Reason != wantReason || Retryable(err) != forward || errors.As(err, &ce) != forward {
				t.Fatalf("error=%v, want reason %v and Retryable=%v", err, wantReason, forward)
			}
			if !strings.Contains(err.Error(), target.addr) {
				t.Fatalf("error lost target address: %v", err)
			}
		})
	}
}

func TestDialTimeoutDuration(t *testing.T) {
	f := newFixture(t)
	for _, override := range []bool{false, true} {
		t.Run(fmt.Sprintf("override=%v", override), func(t *testing.T) {
			hc := stalledHost(t, f)
			hc.ConnectTimeout = 150 * time.Millisecond
			opts := DialOptions{}
			want := hc.ConnectTimeout
			if override {
				opts.Timeout = 200 * time.Millisecond
				want = opts.Timeout
			}
			_, err := Dial(testCtx(t), nil, hc, opts)
			var ce *ConnectError
			if !errors.As(err, &ce) || ce.Duration != want || !strings.Contains(err.Error(), "timed out after "+want.String()) {
				t.Fatalf("error=%v, want timeout duration %v", err, want)
			}
		})
	}
}

func TestPassphraseBytesClearedOnCallbackError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "encrypted")
	writeEncryptedKey(t, file)
	pass := []byte("synthetic-secret-sentinel")
	ids := identities{ctx: context.Background(), passphrase: func(PassphraseRequest) ([]byte, error) { return pass, errors.New("prompt failed") }}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	signer, reason := ids.decrypt(file, data, [32]byte{}, 0)
	clear(data)
	if signer != nil || reason != reasonNoPassphrase {
		t.Fatal("expected passphrase callback failure")
	}
	if !bytes.Equal(pass, make([]byte, len(pass))) {
		t.Fatal("passphrase bytes were not cleared on callback error")
	}
}

func TestDialRekeyDuringPassphraseFailure(t *testing.T) {
	f := newFixture(t)
	enc := filepath.Join(f.home, "encrypted")
	// No clear public key: the prompt must run during loading, before a
	// pending rekey can block the public-key acceptance reply.
	pub := writeLegacyEncryptedKey(t, enc, false)
	_, host := newEd25519Signer(t)
	srv := newTestServer(t, pub, host)
	srv.config.RekeyThreshold = 256
	srv.config.BannerCallback = func(ssh.ConnMetadata) string { return strings.Repeat("synthetic-banner ", 256) }
	srv.start()
	hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityFiles: []string{enc}}
	// An oversized banner forces a second KEX while publickey authentication
	// is starting. Release its host callback at the same time as key loading
	// fails, exercising the formerly unsynchronized record read/write.
	for i := 0; i < 16; i++ {
		hostErrorFirst := i >= 8
		rekey := make(chan struct{})
		release := make(chan struct{})
		finished := make(chan struct{})
		var releaseOnce sync.Once
		releaseHost := func() { releaseOnce.Do(func() { close(release) }) }
		var checks atomic.Int32
		_, err := Dial(testCtx(t), nil, hc, DialOptions{
			Timeout: 5 * time.Second, KeepAlive: -1,
			HostKeyCallback: func(string, net.Addr, ssh.PublicKey) error {
				if checks.Add(1) == 2 {
					close(rekey)
					<-release
					defer close(finished)
					return &UnknownHostError{Host: "rekey"}
				}
				return nil
			},
			Passphrase: func(PassphraseRequest) ([]byte, error) {
				select {
				case <-rekey:
				case <-time.After(5 * time.Second):
					t.Error("server did not rekey")
				}
				releaseHost()
				if hostErrorFirst {
					// The server observes the transport close only after the
					// client has recorded the rekey error. Fail key loading
					// afterwards, so host-key failure must take precedence.
					select {
					case <-srv.closed:
					case <-time.After(5 * time.Second):
						t.Error("server did not close after rekey failure")
					}
				}
				return nil, errors.New("prompt canceled")
			},
		})
		releaseHost()
		if err == nil || Retryable(err) {
			t.Fatalf("error=%v, want terminal failure", err)
		}
		if hostErrorFirst {
			var unknown *UnknownHostError
			if !errors.As(err, &unknown) || unknown.Host != "rekey" {
				t.Fatalf("host key failure lost to identity failure: %v", err)
			}
		} else {
			srv.waitClosed(t, 1)
		}
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("rekey callback did not finish")
		}
	}
}
