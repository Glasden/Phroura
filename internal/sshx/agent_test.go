package sshx

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Agent fixtures use only temporary sockets, including silent peers. closed
// lets tests prove the client released its agent independently of SSH cleanup.
func serveTestAgent(t *testing.T, keyring agent.Agent) (string, <-chan struct{}, *atomic.Int32) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{}, 16)
	var accepted atomic.Int32
	var mu sync.Mutex
	var connections []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections = append(connections, c)
			mu.Unlock()
			accepted.Add(1)
			go func() {
				defer c.Close()
				if keyring == nil {
					io.Copy(io.Discard, c)
				} else {
					agent.ServeAgent(keyring, c)
				}
				closed <- struct{}{}
			}()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-done
		mu.Lock()
		defer mu.Unlock()
		for _, c := range connections {
			c.Close()
		}
	})
	return path, closed, &accepted
}

func expectAgentClosed(t *testing.T, closed <-chan struct{}) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("agent connection leaked")
	}
}

func TestAgentFirst(t *testing.T) {
	priv, signer := newEd25519Signer(t)
	keys := agent.NewKeyring()
	if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	path, closed, _ := serveTestAgent(t, keys)
	t.Setenv("SSH_AUTH_SOCK", path)
	_, host := newEd25519Signer(t)
	srv := newTestServer(t, signer.PublicKey(), host).start()
	file := filepath.Join(t.TempDir(), "encrypted")
	writeEncryptedKey(t, file)
	client, err := Dial(testCtx(t), nil, HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityFiles: []string{file}}, DialOptions{
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1,
		Passphrase: func(PassphraseRequest) ([]byte, error) { t.Error("agent success prompted for file"); return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	runEcho(t, client, "agent")
	expectAgentClosed(t, closed)

}

func TestAgentFilteringAndDeduplication(t *testing.T) {
	for _, mode := range []string{"order", "duplicate", "encrypted duplicate", "encrypted selector", "identities only", "identities only file fallback", "default identity", "legacy public", "public only", "file fallback", "none"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			firstPriv, first := newEd25519Signer(t)
			secondPriv, second := newEd25519Signer(t)
			keys := agent.NewKeyring()
			for _, private := range []any{firstPriv, secondPriv} {
				if err := keys.Add(agent.AddedKey{PrivateKey: private}); err != nil {
					t.Fatal(err)
				}
			}
			path, closed, accepted := serveTestAgent(t, keys)
			t.Setenv("SSH_AUTH_SOCK", path)
			file := filepath.Join(f.home, "selector")
			block, err := ssh.MarshalPrivateKey(secondPriv, "test")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
				t.Fatal(err)
			}
			serverKey := second.PublicKey()
			hc := HostConfig{HostName: "127.0.0.1", User: "alice", IdentityFiles: []string{file}}
			wantOffered := []string{string(first.PublicKey().Marshal()), string(second.PublicKey().Marshal())}
			switch mode {
			case "duplicate", "encrypted duplicate":
				serverKey = f.userKey // reject both agent keys and the duplicate file
			case "identities only":
				hc.IdentitiesOnly = true
				wantOffered = wantOffered[1:]
			case "default identity":
				hc.IdentitiesOnly = true
				hc.IdentityFiles = nil
				file = defaultIdentityFiles(f.home)[0]
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
					t.Fatal(err)
				}
				wantOffered = wantOffered[1:]
			case "legacy public":
				// The selector's .pub is all that can be obtained without a prompt.
				writeLegacyEncryptedKey(t, file, false)
				if err := os.WriteFile(file+".pub", ssh.MarshalAuthorizedKey(second.PublicKey()), 0o600); err != nil {
					t.Fatal(err)
				}
				hc.IdentitiesOnly = true
				wantOffered = wantOffered[1:]
			case "public only":
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file+".pub", ssh.MarshalAuthorizedKey(second.PublicKey()), 0o600); err != nil {
					t.Fatal(err)
				}
				hc.IdentitiesOnly = true
				wantOffered = wantOffered[1:]
			case "file fallback", "identities only file fallback", "none":
				serverKey = f.userKey
				hc.IdentityFiles = []string{f.keyPath}
				if mode == "identities only file fallback" {
					hc.IdentitiesOnly = true
					wantOffered = nil
				}
				if mode == "none" {
					hc.IdentityAgent = "none"
					wantOffered = nil
				}
				wantOffered = append(wantOffered, string(f.userKey.Marshal()))
			}
			if mode == "encrypted duplicate" || mode == "encrypted selector" {
				block, err := ssh.MarshalPrivateKeyWithPassphrase(secondPriv, "test", []byte(testPassphrase))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
					t.Fatal(err)
				}
				if mode == "encrypted selector" {
					hc.IdentitiesOnly = true
					wantOffered = wantOffered[1:]
				}
			}
			switch mode {
			case "order":
				wantOffered = wantOffered[1:]
			case "duplicate", "encrypted duplicate":
				wantOffered = []string{string(second.PublicKey().Marshal()), string(first.PublicKey().Marshal())}
			case "file fallback":
				wantOffered = []string{string(f.userKey.Marshal())}
			}
			_, host := newEd25519Signer(t)
			srv := newTestServer(t, serverKey, host)
			var mu sync.Mutex
			var offered []string
			srv.config.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
				mu.Lock()
				offered = append(offered, string(key.Marshal()))
				mu.Unlock()
				if string(key.Marshal()) == string(serverKey.Marshal()) {
					return &ssh.Permissions{}, nil
				}
				return nil, errors.New("rejected")
			}
			srv.start()
			hc.Port = srv.port
			client, err := Dial(testCtx(t), &Config{home: f.home}, hc, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1,
				Passphrase: func(PassphraseRequest) ([]byte, error) { t.Error("unexpected file prompt"); return nil, nil },
			})
			if mode == "duplicate" || mode == "encrypted duplicate" {
				var ae *AuthenticationError
				var noID *NoIdentityError
				if !errors.As(err, &ae) || errors.As(err, &noID) {
					t.Fatalf("error=%v, want authentication failure", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
			}
			mu.Lock()
			got := append([]string(nil), offered...)
			mu.Unlock()
			if !reflect.DeepEqual(got, wantOffered) {
				t.Fatalf("offered %d keys, want %d in agent/file order", len(got), len(wantOffered))
			}
			if mode == "none" {
				if accepted.Load() != 0 {
					t.Fatal("IdentityAgent none connected")
				}
			} else {
				expectAgentClosed(t, closed)
			}
		})
	}
}

func TestAgentUnavailable(t *testing.T) {
	for _, empty := range []bool{false, true} {
		for _, files := range []bool{false, true} {
			t.Run(fmt.Sprintf("empty=%v/files=%v", empty, files), func(t *testing.T) {
				f := newFixture(t)
				path := filepath.Join(t.TempDir(), "missing.sock")
				if empty {
					path, _, _ = serveTestAgent(t, agent.NewKeyring())
				}
				_, host := newEd25519Signer(t)
				srv := newTestServer(t, f.userKey, host).start()
				hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityAgent: path, IdentityFiles: []string{"none"}}
				if files {
					hc.IdentityFiles = []string{f.keyPath}
				}
				client, err := Dial(testCtx(t), nil, hc, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1})
				if files {
					if err != nil {
						t.Fatal(err)
					}
					client.Close()
					return
				}
				var noID *NoIdentityError
				if !errors.As(err, &noID) || len(noID.Tried) != 1 || noID.Tried[0].File != "ssh-agent ("+path+")" || noID.Tried[0].Reason == "" {
					t.Fatalf("error=%v, want agent diagnostic", err)
				}
			})
		}
	}
}

// Listing and signing both must unblock on cancellation and the handshake
// guard. The peer never replies, including after it accepted an SSH key.
func TestAgentStallBounded(t *testing.T) {
	for _, phase := range []string{"list", "sign"} {
		for _, mode := range []string{"cancel", "guard"} {
			t.Run(phase+"/"+mode, func(t *testing.T) {
				priv, signer := newEd25519Signer(t)
				var keys agent.Agent
				var signStarted chan struct{}
				var release chan struct{}
				releaseAgent := func() {}
				if phase == "sign" {
					keyring := agent.NewKeyring()
					if err := keyring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
						t.Fatal(err)
					}
					signStarted = make(chan struct{})
					release = make(chan struct{})
					releaseAgent = sync.OnceFunc(func() { close(release) })
					defer releaseAgent()
					keys = &blockingAgent{Agent: keyring, started: signStarted, release: release}
				}
				path, closed, accepted := serveTestAgent(t, keys)
				_, host := newEd25519Signer(t)
				srv := newTestServer(t, signer.PublicKey(), host).start()
				ctx, cancel := context.WithCancel(testCtx(t))
				defer cancel()
				timeout := 500 * time.Millisecond
				if mode == "cancel" {
					timeout = time.Minute
				}
				done := make(chan error, 1)
				go func() {
					c, err := Dial(ctx, nil, HostConfig{HostName: "127.0.0.1", Port: srv.port, IdentityAgent: path, IdentityFiles: []string{"none"}}, DialOptions{Timeout: timeout, HostKeyCallback: ssh.InsecureIgnoreHostKey()})
					if c != nil {
						c.Close()
					}
					done <- err
				}()
				if mode == "cancel" {
					deadline := time.After(2 * time.Second)
					for accepted.Load() == 0 {
						select {
						case <-deadline:
							t.Fatal("agent was not connected")
						case <-time.After(time.Millisecond):
						}
					}
					if signStarted != nil {
						select {
						case <-signStarted:
						case <-time.After(2 * time.Second):
							t.Fatal("sign did not start")
						}
					}
					cancel()
				}
				select {
				case err := <-done:
					if mode == "cancel" {
						if !errors.Is(err, context.Canceled) {
							t.Fatal(err)
						}
					} else {
						var ce *ConnectError
						if !errors.As(err, &ce) || !ce.Timeout || Retryable(err) {
							t.Fatalf("guard failure=%v", err)
						}
					}
				case <-time.After(3 * time.Second):
					t.Fatal("agent blocked Dial")
				}
				releaseAgent()
				expectAgentClosed(t, closed)
			})
		}
	}
}

type blockingAgent struct {
	agent.Agent
	started chan struct{}
	release <-chan struct{}
}

func (a *blockingAgent) Sign(key ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	close(a.started)
	<-a.release
	return a.Agent.Sign(key, data)
}

func TestIdentityAgentConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PHROURA_TEST_UNSET", "")
	t.Setenv("PHROURA_TEST_AGENT", filepath.Join(home, "env.sock"))
	for _, tc := range []struct{ value, want string }{
		{"none", "none"}, {"SSH_AUTH_SOCK", "SSH_AUTH_SOCK"},
		{"$PHROURA_TEST_AGENT", os.Getenv("PHROURA_TEST_AGENT")}, {"${PHROURA_TEST_AGENT}", os.Getenv("PHROURA_TEST_AGENT")},
		{"$PHROURA_TEST_UNSET", "none"}, {"${PHROURA_TEST_UNSET}", "none"}, {"~/.ssh/%h_%r_%p_%%", filepath.Join(home, ".ssh", "real_alice_2200_%")},
		{"agent.sock", filepath.Join(home, "agent.sock")},
	} {
		t.Run(tc.value, func(t *testing.T) {
			cfg, err := ParseConfig(strings.NewReader("Host test\n HostName real\n User alice\n Port 2200\n IdentityAgent "+tc.value+"\n IdentityAgent ignored\nHost *\n IdentityAgent later\n"), home)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Lookup("test").IdentityAgent; got != tc.want {
				t.Errorf("IdentityAgent=%q, want %q", got, tc.want)
			}
		})
	}
	for _, line := range []string{"IdentityAgent", "IdentityAgent a b"} {
		if _, err := ParseConfig(strings.NewReader(line), home); err == nil {
			t.Error("accepted invalid IdentityAgent")
		}
	}
	t.Setenv("SSH_AUTH_SOCK", "synthetic-agent")
	for _, value := range []string{"", "SSH_AUTH_SOCK"} {
		if got := identityAgentPath(value); got != "synthetic-agent" {
			t.Errorf("agent path=%q", got)
		}
	}
	if identityAgentPath("none") != "" {
		t.Error("none enabled agent")
	}
}
