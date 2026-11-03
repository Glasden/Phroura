package sshx

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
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

func TestAgentIdentityOrder(t *testing.T) {
	for _, mode := range []string{"configured", "default", "identities only", "all rejected", "identities only rejected"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			keys := agent.NewKeyring()
			var unrelated []string
			for range 6 {
				priv, signer := newEd25519Signer(t)
				if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
					t.Fatal(err)
				}
				unrelated = append(unrelated, string(signer.PublicKey().Marshal()))
			}
			// Agent order is reversed relative to the configured file order.
			var files, selected []string
			for i := range 2 {
				priv, signer := newEd25519Signer(t)
				if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
					t.Fatal(err)
				}
				file := filepath.Join(f.home, fmt.Sprintf("identity-%d.pub", i))
				if mode == "default" {
					file = defaultIdentityFiles(f.home)[i]
				}
				writeFile(t, file, string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
				files = append([]string{file}, files...)
				selected = append([]string{string(signer.PublicKey().Marshal())}, selected...)
			}
			files = append(files, f.keyPath)
			if mode == "default" {
				files = nil
				// Default order is id_ed25519, then id_ecdsa.
				selected[0], selected[1] = selected[1], selected[0]
			}
			path, closed, _ := serveTestAgent(t, keys)
			t.Setenv("SSH_AUTH_SOCK", path)
			_, host := newEd25519Signer(t)
			srv := newTestServer(t, nil, host)
			reject := strings.Contains(mode, "rejected")
			// x/crypto also has a bounded default; disable it only to observe
			// the entire rejected sequence, including the six unrelated keys.
			srv.config.MaxAuthTries = 6
			if reject {
				srv.config.MaxAuthTries = -1
			}
			var mu sync.Mutex
			var offered []string
			srv.config.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
				mu.Lock()
				defer mu.Unlock()
				k := string(key.Marshal())
				offered = append(offered, k)
				if !reject && k == selected[0] {
					return &ssh.Permissions{}, nil
				}
				return nil, errors.New("rejected")
			}
			srv.start()
			hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityFiles: files,
				IdentitiesOnly: strings.HasPrefix(mode, "identities only")}
			want := selected[:1]
			if reject {
				want = append(append([]string(nil), selected...), string(f.userKey.Marshal()))
				if !hc.IdentitiesOnly {
					want = append(want, unrelated...)
				}
			}
			client, err := Dial(testCtx(t), &Config{home: f.home}, hc, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1})
			if reject {
				var ae *AuthenticationError
				if !errors.As(err, &ae) {
					t.Fatalf("error=%v, want authentication failure", err)
				}
				wantUsed := []string{"ssh-agent (" + path + ")", "ssh-agent (" + path + ")", f.keyPath}
				if !hc.IdentitiesOnly {
					for range unrelated {
						wantUsed = append(wantUsed, "ssh-agent ("+path+")")
					}
				}
				if !reflect.DeepEqual(ae.Files, wantUsed) {
					t.Fatal("used identities do not follow offered groups")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				runEcho(t, client, "preferred")
				client.Close()
			}
			mu.Lock()
			got := append([]string(nil), offered...)
			mu.Unlock()
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("wrong public key order (%d keys, want %d)", len(got), len(want))
			}
			expectAgentClosed(t, closed)
		})
	}
}

type failingSignAgent struct {
	agent.Agent
	sign func()
}

func (a *failingSignAgent) Sign(ssh.PublicKey, []byte) (*ssh.Signature, error) {
	a.sign()
	return nil, errors.New("AGENT-ERROR-SECRET-SENTINEL")
}

func TestAgentSignFailureFallsBack(t *testing.T) {
	for _, mode := range []string{"same key", "different key", "encrypted key", "cancel", "no file"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			priv, signer := newEd25519Signer(t)
			keys := agent.NewKeyring()
			if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(testCtx(t))
			defer cancel()
			var signs atomic.Int32
			path, closed, _ := serveTestAgent(t, &failingSignAgent{Agent: keys, sign: func() {
				signs.Add(1)
				if mode == "cancel" {
					cancel()
				}
			}})
			file := filepath.Join(f.home, "identity")
			var block *pem.Block
			var err error
			if mode == "encrypted key" || mode == "cancel" {
				block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "test", []byte(testPassphrase))
			} else {
				block, err = ssh.MarshalPrivateKey(priv, "test")
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
				t.Fatal(err)
			}
			files := []string{file}
			if mode == "different key" || mode == "no file" {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
				writeFile(t, file+".pub", string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
				if mode == "different key" {
					files = append(files, f.keyPath)
				}
			}
			_, host := newEd25519Signer(t)
			srv := newTestServer(t, signer.PublicKey(), host)
			srv.config.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
				if string(key.Marshal()) == string(signer.PublicKey().Marshal()) || string(key.Marshal()) == string(f.userKey.Marshal()) {
					return &ssh.Permissions{}, nil
				}
				return nil, errors.New("rejected")
			}
			srv.start()
			var prompts int
			client, err := Dial(ctx, &Config{home: f.home}, HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice",
				IdentityAgent: path, IdentityFiles: files}, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1,
				Passphrase: func(PassphraseRequest) ([]byte, error) {
					prompts++
					return []byte(testPassphrase), nil
				}})
			switch mode {
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("error=%v, want cancellation", err)
				}
			case "no file":
				var ae *AuthenticationError
				if !errors.As(err, &ae) {
					t.Fatalf("error=%v, want authentication failure", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				runEcho(t, client, "file fallback")
				client.Close()
			}
			if err != nil && (strings.Contains(err.Error(), "AGENT-ERROR-SECRET-SENTINEL") || strings.Contains(err.Error(), testPassphrase)) {
				t.Fatal("authentication error leaked secret material")
			}
			wantPrompts := 0
			if mode == "encrypted key" {
				wantPrompts = 1
			}
			if signs.Load() != 1 || prompts != wantPrompts {
				t.Fatalf("agent signs=%d, prompts=%d (want 1, %d)", signs.Load(), prompts, wantPrompts)
			}
			expectAgentClosed(t, closed)
		})
	}
}

// TestAgentSignFailureTriesOtherFiles checks that an agent failing to sign
// the first of two configured keys it holds leaves the second key's file
// to try: x/crypto gives up the agent's whole step with the first.
func TestAgentSignFailureTriesOtherFiles(t *testing.T) {
	f := newFixture(t)
	privA, signerA := newEd25519Signer(t)
	privB, signerB := newEd25519Signer(t)
	keys := agent.NewKeyring()
	for _, priv := range []any{privA, privB} {
		if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
			t.Fatal(err)
		}
	}
	var signs atomic.Int32
	path, closed, _ := serveTestAgent(t, &failingSignAgent{Agent: keys, sign: func() { signs.Add(1) }})
	fileA := filepath.Join(f.home, "a.pub")
	writeFile(t, fileA, string(ssh.MarshalAuthorizedKey(signerA.PublicKey())))
	fileB := filepath.Join(f.home, "b")
	block, err := ssh.MarshalPrivateKey(privB, "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	_, host := newEd25519Signer(t)
	srv := newTestServer(t, signerA.PublicKey(), host)
	srv.config.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if k := string(key.Marshal()); k == string(signerA.PublicKey().Marshal()) || k == string(signerB.PublicKey().Marshal()) {
			return &ssh.Permissions{}, nil
		}
		return nil, errors.New("rejected")
	}
	srv.start()
	client, err := Dial(testCtx(t), &Config{home: f.home}, HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice",
		IdentityAgent: path, IdentityFiles: []string{fileA, fileB}}, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1})
	if err != nil {
		t.Fatal(err)
	}
	runEcho(t, client, "second file")
	client.Close()
	if signs.Load() != 1 {
		t.Fatalf("agent signs=%d, want 1", signs.Load())
	}
	expectAgentClosed(t, closed)
}

// Replace only the signing deadline after a real agent list succeeds. This
// exercises transport loss and timeout without waiting agentSignTimeout.
type failedAgentTransport struct {
	agentTransport
	mode string
}

func (c *failedAgentTransport) SetDeadline(time.Time) error {
	switch c.mode {
	case "closed":
		c.Close()
		return nil
	case "timeout":
		return c.agentTransport.SetDeadline(time.Now().Add(-time.Second))
	default:
		return errors.New("AGENT-ERROR-SECRET-SENTINEL")
	}
}

func TestAgentTransportFailureFallsBack(t *testing.T) {
	for _, mode := range []string{"closed", "timeout", "deadline failure"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			data, err := os.ReadFile(f.keyPath)
			if err != nil {
				t.Fatal(err)
			}
			priv, err := ssh.ParseRawPrivateKey(data)
			clear(data)
			if err != nil {
				t.Fatal("cannot parse generated test key")
			}
			keys := agent.NewKeyring()
			if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
				t.Fatal(err)
			}
			path, closed, _ := serveTestAgent(t, keys)
			ids := &identities{ctx: testCtx(t), files: []string{f.keyPath}, agentPath: path, pause: func() {}, resume: func() {}}
			defer ids.closeAgent()
			_, host := newEd25519Signer(t)
			srv := newTestServer(t, f.userKey, host).start()
			conn, err := net.Dial("tcp", srv.addr)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			c, chans, reqs, err := ssh.NewClientConn(conn, srv.addr, &ssh.ClientConfig{User: "alice", HostKeyCallback: ssh.InsecureIgnoreHostKey(),
				AuthCallback: func(state *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
					method, err := ids.nextAuth(state)
					if ids.authStep == 1 && ids.agent != nil {
						ids.agent.conn = &failedAgentTransport{agentTransport: ids.agent.conn, mode: mode}
					}
					return method, err
				}})
			if err != nil {
				t.Fatal(err)
			}
			client := ssh.NewClient(c, chans, reqs)
			runEcho(t, client, "transport fallback")
			client.Close()
			if ids.err != nil || !reflect.DeepEqual(ids.used, []string{"ssh-agent (" + path + ")", f.keyPath}) {
				t.Fatal("agent transport failure stopped file fallback or lost used identities")
			}
			ids.closeAgent()
			expectAgentClosed(t, closed)
		})
	}
}

func TestUnsetIdentityAgentDoesNotConnect(t *testing.T) {
	for _, name := range []string{"PHROURA_TEST_AGENT_UNSET", "PHROURA_TEST_AGENT_EMPTY"} {
		for _, braced := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/braced=%v", name, braced), func(t *testing.T) {
				t.Setenv(name, "")
				if strings.HasSuffix(name, "UNSET") {
					if err := os.Unsetenv(name); err != nil {
						t.Fatal(err)
					}
				}
				f := newFixture(t)
				priv, signer := newEd25519Signer(t)
				keys := agent.NewKeyring()
				if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
					t.Fatal(err)
				}
				path, _, accepted := serveTestAgent(t, keys)
				t.Setenv("SSH_AUTH_SOCK", path)
				_, host := newEd25519Signer(t)
				srv := newTestServer(t, signer.PublicKey(), host).start()
				variable := "$" + name
				if braced {
					variable = "${" + name + "}"
				}
				cfg := f.parse(t, fmt.Sprintf("Host test\n HostName 127.0.0.1\n Port %d\n IdentityAgent %s\n IdentityFile none\n", srv.port, variable))
				client, err := dialAlias(t, cfg, "test", DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1})
				if client != nil {
					client.Close()
				}
				var noID *NoIdentityError
				if !errors.As(err, &noID) || accepted.Load() != 0 {
					t.Fatalf("error=%v, agent connections=%d; want no identities and no agent connection", err, accepted.Load())
				}
			})
		}
	}
}

func TestPublicIdentityFile(t *testing.T) {
	f := newFixture(t)
	priv, signer := newEd25519Signer(t)
	file := filepath.Join(f.home, "work.pub")
	writeFile(t, file, string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	keys := agent.NewKeyring()
	if err := keys.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	path, closed, _ := serveTestAgent(t, keys)
	_, host := newEd25519Signer(t)
	srv := newTestServer(t, signer.PublicKey(), host).start()
	client, err := Dial(testCtx(t), &Config{home: f.home}, HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice",
		IdentityAgent: path, IdentityFiles: []string{file}, IdentitiesOnly: true}, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1})
	if err != nil {
		t.Fatal(err)
	}
	runEcho(t, client, "public identity")
	client.Close()
	expectAgentClosed(t, closed)

	// A public selector remains an unusable private key without its agent.
	_, err = Dial(testCtx(t), &Config{home: f.home}, HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice",
		IdentityAgent: "none", IdentityFiles: []string{file}}, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1})
	var noID *NoIdentityError
	if !errors.As(err, &noID) || !reflect.DeepEqual(noID.Tried, []TriedIdentity{{File: file, Reason: reasonInvalid}}) {
		t.Fatalf("error=%v, want unsupported private key diagnostic", err)
	}
}
