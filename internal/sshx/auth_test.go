package sshx

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestDialLazyPassphrase(t *testing.T) {
	for _, tc := range []struct {
		name     string
		accepted bool
		wrong    int
		cancel   string
	}{
		{name: "unaccepted key never prompts"},
		{name: "accepted key", accepted: true},
		{name: "retry once", accepted: true, wrong: 1},
		{name: "retry twice", accepted: true, wrong: 2},
		{name: "empty answer", accepted: true, cancel: "empty"},
		{name: "callback error", accepted: true, cancel: "error"},
		{name: "three wrong", accepted: true, wrong: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			enc := filepath.Join(f.home, "encrypted")
			pub := writeEncryptedKey(t, enc)
			accepted := f.userKey
			if tc.accepted {
				accepted = pub
			}
			_, host := newEd25519Signer(t)
			srv := newTestServer(t, accepted, host).start()
			hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityFiles: []string{enc, f.keyPath}}
			var requests []PassphraseRequest
			var answers [][]byte
			const wrong = "WRONG-PASSPHRASE-SENTINEL"
			client, err := Dial(testCtx(t), nil, hc, DialOptions{
				HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1,
				Passphrase: func(req PassphraseRequest) ([]byte, error) {
					requests = append(requests, req)
					if tc.cancel == "empty" {
						return nil, nil
					}
					pass := []byte(testPassphrase)
					if req.Attempt <= tc.wrong {
						pass = []byte(wrong)
					}
					answers = append(answers, pass)
					if tc.cancel == "error" {
						return pass, errors.New(wrong + testPassphrase)
					}
					return pass, nil
				},
			})
			if tc.cancel != "" || tc.wrong == 3 {
				var pe *PassphraseError
				var ae *AuthenticationError
				var he *HandshakeError
				if !errors.As(err, &pe) || pe.Canceled != (tc.cancel != "") || pe.File != enc || pe.Target != "alice@"+srv.addr || Retryable(err) || errors.As(err, &ae) || errors.As(err, &he) {
					t.Fatalf("unexpected failure: %v", err)
				}
				for _, secret := range []string{wrong, testPassphrase, "PRIVATE KEY"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatal("error leaked secret material")
					}
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				runEcho(t, client, "lazy")
			}
			want := 0
			if tc.accepted {
				want = min(tc.wrong+1, 3)
				if tc.cancel != "" {
					want = 1
				}
			}
			if len(requests) != want {
				t.Fatalf("prompt count = %d, want %d", len(requests), want)
			}
			for i, req := range requests {
				if req != (PassphraseRequest{File: enc, Target: "alice@" + srv.addr, Attempt: i + 1}) {
					t.Errorf("request = %+v", req)
				}
			}
			for _, pass := range answers {
				if !bytes.Equal(pass, make([]byte, len(pass))) {
					t.Fatal("answer was not cleared")
				}
			}
		})
	}
}

// sshd closes the connection when LoginGraceTime runs out, which a user
// typing a passphrase can outlast. A key unlocked into the KeyCache is used
// by one more dial; without a cache nothing is retried.
func TestDialRetriesAfterServerGaveUpWaiting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cached bool
		legacy bool // decrypted while loading, before the server is asked
	}{
		{name: "cached", cached: true},
		{name: "cached legacy PEM", cached: true, legacy: true},
		{name: "no cache"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			enc := filepath.Join(f.home, "encrypted")
			var pub ssh.PublicKey
			if tc.legacy {
				pub = writeLegacyEncryptedKey(t, enc, false)
			} else {
				pub = writeEncryptedKey(t, enc)
			}
			_, host := newEd25519Signer(t)
			srv := newTestServer(t, pub, host).start()
			hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityFiles: []string{enc}}
			opts := DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1}
			if tc.cached {
				opts.Keys = &KeyCache{}
			}
			asks := 0
			opts.Passphrase = func(PassphraseRequest) ([]byte, error) {
				asks++
				if asks == 1 {
					srv.dropConns() // the grace time ran out while the user typed
				}
				return []byte(testPassphrase), nil
			}
			client, err := Dial(testCtx(t), nil, hc, opts)
			if asks != 1 {
				t.Fatalf("asked %d times, want once", asks)
			}
			if !tc.cached {
				var ae *AuthenticationError
				if !errors.As(err, &ae) || Retryable(err) {
					t.Fatalf("Dial error = %v, want a terminal AuthenticationError", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			defer client.Close()
			runEcho(t, client, "retried")
		})
	}
}

// Legacy PEM does not carry a clear public key; .pub is the only lazy path.
func writeLegacyEncryptedKey(t *testing.T, file string, withPublic bool) ssh.PublicKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	block, err := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key), []byte(testPassphrase), x509.PEMCipherAES256)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if withPublic {
		if err := os.WriteFile(file+".pub", ssh.MarshalAuthorizedKey(signer.PublicKey()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return signer.PublicKey()
}

func TestLegacyPassphrase(t *testing.T) {
	for _, withPublic := range []bool{false, true} {
		for _, mode := range []string{"unaccepted", "RSA SHA2", "retry", "cancel", "three wrong"} {
			t.Run(fmt.Sprintf("pub=%v/%s", withPublic, mode), func(t *testing.T) {
				f := newFixture(t)
				file := filepath.Join(f.home, "legacy")
				pub := writeLegacyEncryptedKey(t, file, withPublic)
				accepted := pub
				if mode == "unaccepted" {
					accepted = f.userKey
				}
				_, host := newEd25519Signer(t)
				srv := newTestServer(t, accepted, host)
				srv.config.PublicKeyAuthAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoED25519}
				srv.start()
				hc := HostConfig{HostName: "127.0.0.1", Port: srv.port, User: "alice", IdentityFiles: []string{file, f.keyPath}}
				var attempts []int
				client, err := Dial(testCtx(t), nil, hc, DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey(), KeepAlive: -1,
					Passphrase: func(req PassphraseRequest) ([]byte, error) {
						attempts = append(attempts, req.Attempt)
						if req.File != file || req.Target != "alice@"+srv.addr {
							t.Error("wrong legacy request")
						}
						if mode == "cancel" {
							return nil, nil
						}
						if mode == "three wrong" || mode == "retry" && req.Attempt == 1 {
							return []byte("wrong-legacy-sentinel"), nil
						}
						return []byte(testPassphrase), nil
					}})
				if mode == "cancel" || mode == "three wrong" {
					if withPublic {
						var pe *PassphraseError
						if !errors.As(err, &pe) || pe.Canceled != (mode == "cancel") {
							t.Fatalf("error = %v", err)
						}
					} else {
						var ae *AuthenticationError
						if !errors.As(err, &ae) {
							t.Fatalf("error = %v, want skipped legacy file then rejected other key", err)
						}
						ids := identities{ctx: testCtx(t), target: "alice@" + srv.addr, files: []string{file}, pause: func() {}, resume: func() {}, passphrase: func(PassphraseRequest) ([]byte, error) {
							if mode == "cancel" {
								return nil, nil
							}
							return []byte("wrong-legacy-sentinel"), nil
						}}
						_, loadErr := ids.callback()
						var noID *NoIdentityError
						reason := reasonNoPassphrase
						if mode == "three wrong" {
							reason = reasonBadPassphrase
						}
						if !errors.As(loadErr, &noID) || !reflect.DeepEqual(noID.Tried, []TriedIdentity{{File: file, Reason: reason}}) {
							t.Fatalf("legacy skip: %v", loadErr)
						}
					}
					if strings.Contains(err.Error(), "wrong-legacy-sentinel") || strings.Contains(err.Error(), testPassphrase) {
						t.Fatal("legacy error leaked passphrase")
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					defer client.Close()
					runEcho(t, client, "legacy")
				}
				want := []int{1}
				if withPublic && mode == "unaccepted" {
					want = nil
				}
				if mode == "retry" {
					want = []int{1, 2}
				}
				if mode == "three wrong" {
					want = []int{1, 2, 3}
				}
				if !reflect.DeepEqual(attempts, want) {
					t.Errorf("attempts = %v, want %v", attempts, want)
				}
			})
		}
	}
}

func TestPassphraseCancellationReturnsBeforeCallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	started := make(chan struct{})
	pass := []byte("late-answer-sentinel")
	ids := identities{ctx: ctx, passphrase: func(PassphraseRequest) ([]byte, error) { close(started); <-release; return pass, nil }}
	done := make(chan error, 1)
	go func() { _, err := ids.askPassphrase("test", 1); done <- err }()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("prompt blocked cancellation")
	}
	close(release)
}
