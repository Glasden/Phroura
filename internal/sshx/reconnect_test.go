package sshx

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestRetryable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"TCP refusal", &ConnectError{Err: errors.New("refused")}, true},
		{"DNS", &ConnectError{Err: &net.DNSError{Err: "not found"}}, true},
		{"timeout before authentication", &ConnectError{Timeout: true, Err: context.DeadlineExceeded}, true},
		{"timeout after authentication", &ConnectError{Timeout: true, AuthStarted: true, Err: context.DeadlineExceeded}, false},
		{"handshake EOF", &HandshakeError{Err: io.EOF}, true},
		{"authentication", &AuthenticationError{Err: io.EOF}, false},
		{"unknown host", &UnknownHostError{}, false},
		{"mismatch", &HostKeyMismatchError{}, false},
		{"no identity", &NoIdentityError{}, false},
		{"canceled", context.Canceled, false},
		{"canceled connection", &ConnectError{Err: context.Canceled}, false},
		{"caller deadline", context.DeadlineExceeded, false},
		{"config", errors.New("bad config"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Retryable(tc.err); got != tc.want {
				t.Fatalf("Retryable=%v, want %v", got, tc.want)
			}
			if tc.err != nil {
				err := fmt.Errorf("ssh: jump host 1 of 2 (jump): %w", tc.err)
				if got := Retryable(err); got != tc.want {
					t.Fatalf("wrapped Retryable=%v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestDialFailureClassification(t *testing.T) {
	// Every case also fails on a jump hop, testing the actual Dial wrapping.
	for _, jump := range []bool{false, true} {
		for _, kind := range []string{"refused", "DNS", "timeout", "handshake", "unknown", "mismatch", "no identity", "authentication", "auth timeout", "canceled", "caller deadline", "known_hosts", "certificate"} {
			t.Run(fmt.Sprintf("jump=%v/%s", jump, kind), func(t *testing.T) {
				f := newFixture(t)
				_, hostKey := newEd25519Signer(t)
				srv := newTestServer(t, f.userKey, hostKey)
				writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
				hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityFiles: []string{f.keyPath}, UserKnownHostsFiles: []string{f.khPath}}
				opts := DialOptions{KeepAlive: -1, Timeout: 3 * time.Second}
				ctx, cancel := context.WithCancel(testCtx(t))
				defer cancel()
				wantRetry := false
				wantType := ""
				switch kind {
				case "refused":
					srv.close()
					wantRetry = true
					wantType = "connect"
				case "DNS":
					// An invalid DNS name is rejected locally by Go's resolver: no query
					// goes to the development machine's external DNS server.
					hc.HostName = "invalid name.invalid"
					wantRetry = true
					wantType = "connect"
				case "timeout":
					opts.Timeout = 100 * time.Millisecond
					hc = stalledHost(t, f)
					wantRetry = true
					wantType = "timeout"
				case "handshake":
					hc.Port = eofPort(t)
					wantRetry, wantType = true, "handshake"
				case "unknown":
					writeFile(t, f.khPath)
					wantType = "unknown"
				case "mismatch":
					_, other := newEd25519Signer(t)
					writeFile(t, f.khPath, knownHostsLine(srv.addr, other.PublicKey()))
					wantType = "mismatch"
				case "no identity":
					hc.IdentityFiles = []string{"none"}
					wantType = "no identity"
				case "authentication":
					srv.config.PublicKeyCallback = func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, errors.New("denied") }
					wantType = "authentication"
				case "auth timeout":
					opts.Timeout = 3 * time.Second
					release := make(chan struct{})
					defer close(release)
					srv.config.PublicKeyCallback = func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
						<-release
						return nil, errors.New("denied")
					}
					wantType = "auth timeout"
				case "canceled":
					cancel()
				case "caller deadline":
					hc = stalledHost(t, f)
					var deadlineCancel context.CancelFunc
					ctx, deadlineCancel = context.WithTimeout(ctx, 100*time.Millisecond)
					defer deadlineCancel()
				case "known_hosts":
					hc.UserKnownHostsFiles = []string{t.TempDir()}
				case "certificate":
					opts.HostKeyCallback = func(string, net.Addr, ssh.PublicKey) error { return errors.New("host certificate invalid") }
				}
				srv.start()
				var cfg *Config
				if jump {
					cfg = f.parse(t, fmt.Sprintf("Host jump\n HostName %q\n Port %d\n User alice\n IdentityFile %q\n UserKnownHostsFile %q\n", hc.HostName, hc.Port, hc.IdentityFiles[0], hc.UserKnownHostsFiles[0]))
					hc = HostConfig{HostName: "unused.invalid", ProxyJump: "jump", UserKnownHostsFiles: []string{f.khPath}}
				}
				_, err := Dial(ctx, cfg, hc, opts)
				if err == nil {
					t.Fatal("Dial unexpectedly succeeded")
				}
				if Retryable(err) != wantRetry {
					t.Fatalf("Retryable(%v)=%v, want %v", err, Retryable(err), wantRetry)
				}
				var ce *ConnectError
				var ae *AuthenticationError
				var unknown *UnknownHostError
				var mismatch *HostKeyMismatchError
				var noID *NoIdentityError
				switch wantType {
				case "connect", "timeout", "auth timeout":
					if !errors.As(err, &ce) || ce.Addr == "" {
						t.Fatalf("error=%v, want ConnectError", err)
					}
					if ce.Timeout != (wantType != "connect") || ce.AuthStarted != (wantType == "auth timeout") {
						t.Fatalf("ConnectError=%+v", ce)
					}
					if kind == "DNS" {
						var dns *net.DNSError
						if !errors.As(err, &dns) {
							t.Fatalf("error=%v, want DNS failure", err)
						}
					}
				case "handshake":
					var hs *HandshakeError
					if !errors.As(err, &hs) || !errors.Is(err, io.EOF) {
						t.Fatalf("error=%v, want handshake EOF", err)
					}
				case "authentication":
					if !errors.As(err, &ae) || !reflect.DeepEqual(ae.Files, []string{f.keyPath}) || !strings.HasPrefix(ae.Target, "alice@") {
						t.Fatalf("error=%v, want AuthenticationError", err)
					}
				case "unknown":
					if !errors.As(err, &unknown) {
						t.Fatalf("error=%v", err)
					}
				case "mismatch":
					if !errors.As(err, &mismatch) {
						t.Fatalf("error=%v", err)
					}
				case "no identity":
					if !errors.As(err, &noID) {
						t.Fatalf("error=%v", err)
					}
				}
				if jump && kind != "canceled" && !strings.Contains(err.Error(), "jump host 1 of 1 (jump)") {
					t.Fatalf("missing jump wrapper: %v", err)
				}
			})
		}
	}
}

func TestDialViaJumpFailureClassification(t *testing.T) {
	f := newFixture(t)
	_, hostKey := newEd25519Signer(t)
	jump := newTestServer(t, f.userKey, hostKey)
	jump.forward = true
	jump.start()
	for _, kind := range []string{"refused", "timeout", "unknown", "authentication", "no identity"} {
		t.Run(kind, func(t *testing.T) {
			target := newTestServer(t, f.userKey, hostKey)
			hc := HostConfig{HostName: "127.0.0.1", Port: target.port, User: "alice", IdentityFiles: []string{f.keyPath}, UserKnownHostsFiles: []string{f.khPath}, ProxyJump: "jump"}
			writeFile(t, f.khPath, knownHostsLine(jump.addr, hostKey.PublicKey()), knownHostsLine(target.addr, hostKey.PublicKey()))
			switch kind {
			case "refused":
				target.close()
			case "timeout":
				stall := stalledHost(t, f)
				hc.Port = stall.Port
			case "unknown":
				writeFile(t, f.khPath, knownHostsLine(jump.addr, hostKey.PublicKey()))
			case "authentication":
				target.config.PublicKeyCallback = func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, errors.New("denied") }
			case "no identity":
				hc.IdentityFiles = []string{"none"}
			}
			target.start()
			cfg := f.parse(t, f.hostBlock("jump", jump))
			_, err := Dial(testCtx(t), cfg, hc, DialOptions{Timeout: 3 * time.Second, KeepAlive: -1})
			want := kind == "refused" || kind == "timeout"
			if err == nil || Retryable(err) != want {
				t.Fatalf("error=%v, Retryable=%v, want %v", err, Retryable(err), want)
			}
			if want {
				var ce *ConnectError
				if !errors.As(err, &ce) || ce.AuthStarted {
					t.Fatalf("error=%v, want pre-auth ConnectError", err)
				}
			}
		})
	}
}

func TestDialServerRestart(t *testing.T) {
	f := newFixture(t)
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, f.userKey, hostKey).start()
	addr := srv.addr
	writeFile(t, f.khPath, knownHostsLine(addr, hostKey.PublicKey()))
	cfg := f.parse(t, f.hostBlock("srv", srv))
	client, err := dialAlias(t, cfg, "srv", DialOptions{KeepAlive: -1})
	if err != nil {
		t.Fatal(err)
	}
	srv.close()
	waitDone(t, client)
	if _, err = Dial(testCtx(t), cfg, cfg.Lookup("srv"), DialOptions{}); !Retryable(err) {
		t.Fatalf("server down error=%v", err)
	}
	// Reuse the test server's authentication and host keys, rebinding only its
	// listener. Its prior serving goroutine has already seen the closed listener.
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	replacement := newTestServer(t, f.userKey, hostKey)
	replacement.ln.Close()
	replacement.ln = ln
	replacement.addr = addr
	_, port, _ := net.SplitHostPort(addr)
	replacement.port, _ = strconv.Atoi(port)
	replacement.start()
	client, err = dialAlias(t, cfg, "srv", DialOptions{KeepAlive: -1})
	if err != nil {
		t.Fatal(err)
	}
	runEcho(t, client, "restarted")
}

func TestKeyCacheDials(t *testing.T) {
	f := newFixture(t)
	encPath := filepath.Join(f.home, "id_encrypted")
	pub := writeEncryptedKey(t, encPath)
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, pub, hostKey).start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
	hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityFiles: []string{encPath}, UserKnownHostsFiles: []string{f.khPath}}
	for _, cached := range []bool{true, false} {
		t.Run(fmt.Sprintf("cached=%v", cached), func(t *testing.T) {
			var cache *KeyCache
			if cached {
				cache = &KeyCache{}
			}
			var asks atomic.Int32
			opts := DialOptions{Keys: cache, KeepAlive: -1, Passphrase: func(PassphraseRequest) ([]byte, error) { asks.Add(1); return []byte(testPassphrase), nil }}
			dial := func() {
				t.Helper()
				c, err := Dial(testCtx(t), nil, hc, opts)
				if err != nil {
					t.Fatal(err)
				}
				c.Close()
			}
			dial()
			dial()
			want := int32(2)
			if cached {
				want = 1
			}
			if asks.Load() != want {
				t.Fatalf("prompts=%d, want %d", asks.Load(), want)
			}
			if cached {
				data, _ := encryptedKey()
				// PEM trailing whitespace changes the file hash without changing the key.
				changed := append(append([]byte(nil), data...), '\n')
				if err := os.WriteFile(encPath, changed, 0600); err != nil {
					t.Fatal(err)
				}
				dial()
				want++
				if asks.Load() != want {
					t.Fatal("changed file did not prompt")
				}
				// Concurrent dials share the warm cache without prompting.
				var wg sync.WaitGroup
				for i := 0; i < 4; i++ {
					wg.Go(dial)
				}
				wg.Wait()
				if asks.Load() != want {
					t.Fatal("warm concurrent dials prompted again")
				}
				// Hits work without a prompt callback at all.
				opts.Passphrase = nil
				dial()
				cache.Clear()
				opts.Passphrase = func(PassphraseRequest) ([]byte, error) { asks.Add(1); return []byte(testPassphrase), nil }
				dial()
				want++
				if asks.Load() != want {
					t.Fatal("Clear did not evict decrypted key")
				}
				out := fmt.Sprintf("%v %+v %#v", cache, cache, cache)
				// Inspect format output only for synthetic sentinels; never print it.
				for _, secret := range []string{testPassphrase, "PRIVATE KEY", string(data), string(changed)} {
					if strings.Contains(out, secret) {
						t.Fatal("cache formatting leaks key material")
					}
				}
			}
		})
	}
}

func TestKeyCacheUnencryptedAndConcurrent(t *testing.T) {
	cache := &KeyCache{}
	keyPath := filepath.Join(t.TempDir(), "id")
	writeUserKey(t, keyPath)
	load := func() ssh.Signer {
		ids := identities{ctx: context.Background(), keys: cache, passphrase: func(PassphraseRequest) ([]byte, error) { t.Error("unexpected prompt"); return nil, nil }}
		signer, reason := ids.loadFile(keyPath)
		if signer == nil {
			t.Errorf("loadFile failed: %s", reason)
		}
		return signer
	}
	first := load()
	writeUserKey(t, keyPath)
	second := load()
	if reflect.DeepEqual(first.PublicKey().Marshal(), second.PublicKey().Marshal()) {
		t.Fatal("unencrypted key was cached")
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Go(func() {
			for j := 0; j < 20; j++ {
				load()
				cache.Clear()
			}
		})
	}
	wg.Wait()
	// A clear must also invalidate a decryption which started earlier.
	hash := [32]byte{1}
	_, gen := cache.get(keyPath, hash)
	cache.Clear()
	cache.put(keyPath, hash, second, gen)
	if signer, _ := cache.get(keyPath, hash); signer != nil {
		t.Fatal("in-flight decryption repopulated cleared cache")
	}
}

func TestKeyCacheSecretSentinels(t *testing.T) {
	const secret = "PRIVATE-MATERIAL-SENTINEL-7bd4e2"
	dir := t.TempDir()
	bad := filepath.Join(dir, "invalid_key")
	writeFile(t, bad, "-----BEGIN OPENSSH PRIVATE KEY-----", secret, "-----END OPENSSH PRIVATE KEY-----")
	enc := filepath.Join(dir, "encrypted_key")
	writeEncryptedKey(t, enc)
	cache := &KeyCache{}
	for _, file := range []string{bad, enc} {
		ids := &identities{
			ctx: context.Background(), target: "alice@test:22", files: []string{file}, keys: cache,
			pause: func() {}, resume: func() {},
			passphrase: func(PassphraseRequest) ([]byte, error) {
				return []byte(testPassphrase), errors.New(secret + testPassphrase)
			},
		}
		signers, err := ids.callback()
		if err == nil && len(signers) > 0 {
			_, err = signers[0].Sign(rand.Reader, []byte("test"))
		}
		if err == nil {
			t.Fatal("expected unusable key")
		}
		out := fmt.Sprintf("%v %+v %v %+v", cache, cache, err, err)
		for _, sentinel := range []string{secret, testPassphrase, "PRIVATE KEY"} {
			if strings.Contains(out, sentinel) {
				t.Fatal("error or cache formatting leaked a secret")
			}
		}
	}
}

// EOF after reading the client's version, before any key exchange or auth.
func eofPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(3 * time.Second))
			bufio.NewReader(c).ReadString('\n')
			c.Close()
		}
	}()
	t.Cleanup(func() { ln.Close(); <-done })
	return ln.Addr().(*net.TCPAddr).Port
}
