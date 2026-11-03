package sshx

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// fixture holds a user key and a known_hosts path in a temporary directory
// that also serves as the home directory.
type fixture struct {
	home    string
	keyPath string
	userKey ssh.PublicKey
	khPath  string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home := t.TempDir()
	f := &fixture{
		home:    home,
		keyPath: filepath.Join(home, "keys", "id_test"),
		khPath:  filepath.Join(home, "kh", "known_hosts"),
	}
	f.userKey = writeUserKey(t, f.keyPath)
	return f
}

func (f *fixture) parse(t *testing.T, text string) *Config {
	t.Helper()
	cfg, err := ParseConfig(strings.NewReader(text), f.home)
	if err != nil {
		t.Fatalf("ParseConfig: %v\n%s", err, text)
	}
	return cfg
}

// hostBlock is a Host block reaching s as alice with the fixture's key and
// known_hosts.
func (f *fixture) hostBlock(alias string, s *testServer, extra ...string) string {
	b := fmt.Sprintf("Host %s\n  HostName 127.0.0.1\n  Port %d\n  User alice\n  IdentityFile %q\n  UserKnownHostsFile %q\n",
		alias, s.port, f.keyPath, f.khPath)
	for _, e := range extra {
		b += "  " + e + "\n"
	}
	return b
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func dialAlias(t *testing.T, cfg *Config, alias string, opts DialOptions) (*ssh.Client, error) {
	t.Helper()
	client, err := Dial(testCtx(t), cfg, cfg.Lookup(alias), opts)
	if err == nil {
		t.Cleanup(func() { client.Close() })
	}
	return client, err
}

func TestDialHostKeyAlias(t *testing.T) {
	f := newFixture(t)
	_, ed := newEd25519Signer(t)
	rsaKey := newRSASigner(t)
	srv := newTestServer(t, f.userKey, ed, rsaKey).start()
	const keyAlias = "key.example"
	cfg := f.parse(t, f.hostBlock("forwarded", srv, "HostKeyAlias KEY.EXAMPLE"))
	// Only the alias is known. Each known key must win when both are offered.
	for _, known := range []ssh.Signer{ed, rsaKey} {
		writeFile(t, f.khPath, knownHostsLine(keyAlias+":22", known.PublicKey()))
		for _, manual := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/manual=%v", known.PublicKey().Type(), manual), func(t *testing.T) {
				hc := cfg.Lookup("forwarded")
				if manual {
					hc = HostConfig{
						Alias: "forwarded", HostName: "127.0.0.1", Port: srv.port, User: "alice",
						HostKeyAlias: "KEY.EXAMPLE", IdentityFiles: []string{f.keyPath},
						UserKnownHostsFiles: []string{f.khPath},
					}
				}
				client, err := Dial(testCtx(t), cfg, hc, DialOptions{})
				if err != nil {
					t.Fatalf("Dial: %v", err)
				}
				defer client.Close()
				runEcho(t, client, "alias")
			})
		}
	}

	t.Run("same known_hosts without HostKeyAlias", func(t *testing.T) {
		cfg := f.parse(t, f.hostBlock("forwarded", srv))
		_, err := dialAlias(t, cfg, "forwarded", DialOptions{})
		var unknown *UnknownHostError
		if !errors.As(err, &unknown) || unknown.Host != "[127.0.0.1]:"+strconv.Itoa(srv.port) {
			t.Fatalf("Dial error = %v, want unknown dialed address", err)
		}
	})
}

func TestDialHostKeyAliasNetworkErrors(t *testing.T) {
	for _, handshake := range []bool{false, true} {
		t.Run(fmt.Sprintf("handshake=%v", handshake), func(t *testing.T) {
			f := newFixture(t)
			_, hostKey := newEd25519Signer(t)
			srv := newTestServer(t, f.userKey, hostKey)
			if handshake {
				srv.config.KeyExchanges = []string{"no-such-key-exchange"}
				srv.start()
			} else {
				srv.close()
			}
			cfg := f.parse(t, f.hostBlock("forwarded", srv, "HostKeyAlias KEY.EXAMPLE"))
			_, err := dialAlias(t, cfg, "forwarded", DialOptions{})
			var connectErr *ConnectError
			var handshakeErr *HandshakeError
			if handshake {
				if !errors.As(err, &handshakeErr) || handshakeErr.Addr != srv.addr {
					t.Fatalf("Dial error = %v, want handshake error at %s", err, srv.addr)
				}
			} else if !errors.As(err, &connectErr) || connectErr.Addr != srv.addr {
				t.Fatalf("Dial error = %v, want connect error at %s", err, srv.addr)
			}
		})
	}
}

func TestDialHostKeyAliasErrors(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(fmt.Sprintf("mismatch=%v", mismatch), func(t *testing.T) {
			f := newFixture(t)
			_, hostKey := newEd25519Signer(t)
			srv := newTestServer(t, f.userKey, hostKey).start()
			const keyAlias = "key.example"
			if mismatch {
				_, other := newEd25519Signer(t)
				writeFile(t, f.khPath, knownHostsLine(keyAlias+":22", other.PublicKey()))
			} else {
				writeFile(t, f.khPath)
			}
			cfg := f.parse(t, f.hostBlock("forwarded", srv, "HostKeyAlias KEY.EXAMPLE"))
			_, err := dialAlias(t, cfg, "forwarded", DialOptions{})
			if mismatch {
				var changed *HostKeyMismatchError
				want := HostKeyMismatchError{
					Host: keyAlias, KeyType: ssh.KeyAlgoED25519, Fingerprint: ssh.FingerprintSHA256(hostKey.PublicKey()),
					KnownFile: f.khPath, KnownLine: 1,
				}
				if !errors.As(err, &changed) || *changed != want {
					t.Fatalf("Dial error = %v, want %+v", err, want)
				}
				if !strings.Contains(err.Error(), `ssh-keygen -R "key.example"`) {
					t.Errorf("wrong removal command: %v", err)
				}
			} else {
				var unknown *UnknownHostError
				want := UnknownHostError{
					Host: keyAlias, SSHAlias: "forwarded", KeyType: ssh.KeyAlgoED25519,
					Fingerprint: ssh.FingerprintSHA256(hostKey.PublicKey()), Key: hostKey.PublicKey(), File: f.khPath,
				}
				if !errors.As(err, &unknown) || !reflect.DeepEqual(*unknown, want) {
					t.Fatalf("Dial error = %v, want %+v", err, want)
				}
				if !strings.Contains(err.Error(), "(ssh forwarded)") {
					t.Errorf("suggested command does not use the configured route: %v", err)
				}
			}
			if users := srv.authenticatedUsers(); len(users) != 0 {
				t.Errorf("authenticated although the host key check failed: %q", users)
			}
		})
	}
}

func TestDialSuccess(t *testing.T) {
	f := newFixture(t)
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, f.userKey, hostKey).start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
	cfg := f.parse(t, f.hostBlock("srv", srv))

	client, err := dialAlias(t, cfg, "srv", DialOptions{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	runEcho(t, client, "hello")
	if got := srv.authenticatedUsers(); !reflect.DeepEqual(got, []string{"alice"}) {
		t.Errorf("authenticated users = %q, want [alice]", got)
	}
	client.Close()
	srv.waitClosed(t, 1)
}

func TestDialDefaultFiles(t *testing.T) {
	home := t.TempDir()
	// id_ed25519 is missing, so the loader goes on to id_ecdsa.
	userKey := writeUserKey(t, filepath.Join(home, ".ssh", "id_ecdsa"))
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, userKey, hostKey).start()
	writeFile(t, filepath.Join(home, ".ssh", "known_hosts2"), knownHostsLine(srv.addr, hostKey.PublicKey()))
	cfg, err := ParseConfig(strings.NewReader(fmt.Sprintf("Host srv\n  HostName 127.0.0.1\n  Port %d\n  User alice\n", srv.port)), home)
	if err != nil {
		t.Fatal(err)
	}
	client, err := dialAlias(t, cfg, "srv", DialOptions{})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	runEcho(t, client, "defaults")
}

func TestDialHostKeyCallbackOverride(t *testing.T) {
	f := newFixture(t)
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, f.userKey, hostKey).start()
	cfg := f.parse(t, f.hostBlock("srv", srv)) // known_hosts does not exist
	client, err := dialAlias(t, cfg, "srv", DialOptions{HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	runEcho(t, client, "override")
}

func TestDialUnknownHost(t *testing.T) {
	f := newFixture(t)
	_, hostKey := newEd25519Signer(t)
	_, otherKey := newEd25519Signer(t)
	srv := newTestServer(t, f.userKey, hostKey).start()

	tests := []struct {
		name  string
		setup func(t *testing.T) string // returns extra config lines
	}{
		{"missing known_hosts file", func(t *testing.T) string { return "" }},
		{"other hosts only", func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "known_hosts")
			writeFile(t, path,
				knownHostsLine("127.0.0.1:22", hostKey.PublicKey()), // same address, other port
				knownHostsLine("example.com:"+strconv.Itoa(srv.port), otherKey.PublicKey()))
			return fmt.Sprintf("UserKnownHostsFile %q", path)
		}},
		{"UserKnownHostsFile none", func(t *testing.T) string { return "UserKnownHostsFile none" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The extra line comes first so that it wins over the block's
			// own UserKnownHostsFile.
			cfg := f.parse(t, tt.setup(t)+"\n"+f.hostBlock("srv", srv))
			_, err := dialAlias(t, cfg, "srv", DialOptions{})
			var unknown *UnknownHostError
			if !errors.As(err, &unknown) {
				t.Fatalf("Dial error = %v, want *UnknownHostError", err)
			}
			wantHost := "[127.0.0.1]:" + strconv.Itoa(srv.port)
			if unknown.Host != wantHost || unknown.KeyType != ssh.KeyAlgoED25519 ||
				unknown.Fingerprint != ssh.FingerprintSHA256(hostKey.PublicKey()) ||
				!strings.HasPrefix(unknown.Fingerprint, "SHA256:") {
				t.Errorf("UnknownHostError = %+v", unknown)
			}
			if msg := err.Error(); !strings.Contains(msg, "(ssh -p "+strconv.Itoa(srv.port)+" 127.0.0.1)") {
				t.Errorf("message does not say how to add the key: %s", msg)
			}
			if users := srv.authenticatedUsers(); len(users) != 0 {
				t.Errorf("authenticated despite unknown host key: %q", users)
			}
		})
	}
}

func TestDialHostKeyMismatch(t *testing.T) {
	f := newFixture(t)
	_, hostKey := newEd25519Signer(t)
	_, otherKey := newEd25519Signer(t)
	srv := newTestServer(t, f.userKey, hostKey).start()
	writeFile(t, f.khPath,
		"# comment",
		knownHostsLine("example.com:22", hostKey.PublicKey()),
		knownHostsLine(srv.addr, otherKey.PublicKey()))
	cfg := f.parse(t, f.hostBlock("srv", srv))

	_, err := dialAlias(t, cfg, "srv", DialOptions{})
	var mismatch *HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("Dial error = %v, want *HostKeyMismatchError", err)
	}
	want := HostKeyMismatchError{
		Host:        "[127.0.0.1]:" + strconv.Itoa(srv.port),
		KeyType:     ssh.KeyAlgoED25519,
		Fingerprint: ssh.FingerprintSHA256(hostKey.PublicKey()),
		KnownFile:   f.khPath,
		KnownLine:   3,
	}
	if *mismatch != want {
		t.Errorf("HostKeyMismatchError = %+v, want %+v", *mismatch, want)
	}
	if msg := err.Error(); !strings.Contains(msg, f.khPath+" line 3") || !strings.Contains(msg, "ssh-keygen -R") {
		t.Errorf("message does not locate the known key: %s", msg)
	}
}

// A server with RSA and ed25519 host keys must present the one known_hosts
// has; x/crypto's default preference would pick RSA first.
func TestDialHostKeyAlgorithms(t *testing.T) {
	f := newFixture(t)
	_, edKey := newEd25519Signer(t)
	rsaKey := newRSASigner(t)
	srv := newTestServer(t, f.userKey, rsaKey, edKey).start()

	for _, known := range []ssh.Signer{edKey, rsaKey} {
		t.Run(known.PublicKey().Type(), func(t *testing.T) {
			writeFile(t, f.khPath, knownHostsLine(srv.addr, known.PublicKey()))
			cfg := f.parse(t, f.hostBlock("srv", srv))
			client, err := dialAlias(t, cfg, "srv", DialOptions{})
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			runEcho(t, client, "algo")
		})
	}
}

// A server whose host key type changed (known_hosts has RSA, the server only
// ed25519) is a mismatch with the new key's fingerprint, not a handshake
// failing with "no common algorithm".
func TestDialHostKeyTypeChanged(t *testing.T) {
	f := newFixture(t)
	_, edKey := newEd25519Signer(t)
	rsaKey := newRSASigner(t)
	srv := newTestServer(t, f.userKey, edKey).start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, rsaKey.PublicKey()))
	cfg := f.parse(t, f.hostBlock("srv", srv))

	_, err := dialAlias(t, cfg, "srv", DialOptions{})
	var mismatch *HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("Dial error = %v, want *HostKeyMismatchError", err)
	}
	if mismatch.KeyType != ssh.KeyAlgoED25519 || mismatch.Fingerprint != ssh.FingerprintSHA256(edKey.PublicKey()) {
		t.Errorf("HostKeyMismatchError = %+v", *mismatch)
	}
	if users := srv.authenticatedUsers(); len(users) != 0 {
		t.Errorf("authenticated despite the mismatch: %q", users)
	}
}

// A jump host reached through a ProxyCommand is refused, not dialed
// directly.
func TestDialJumpHostProxyCommand(t *testing.T) {
	cfg, err := ParseConfig(strings.NewReader(
		"Host bastion\n  ProxyCommand cloudflared access ssh --hostname %h\nHost target\n  ProxyJump bastion\n"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = Dial(context.Background(), cfg, cfg.Lookup("target"), DialOptions{})
	if err == nil || !strings.Contains(err.Error(), "jump host bastion: ProxyCommand is not supported") {
		t.Fatalf("Dial error = %v", err)
	}
}

func TestAlgorithmsForKeyTypes(t *testing.T) {
	got := algorithmsForKeyTypes([]string{ssh.KeyAlgoED25519, ssh.KeyAlgoRSA, ssh.KeyAlgoED25519, "unknown-type"})
	want := []string{ssh.KeyAlgoED25519, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("algorithmsForKeyTypes = %q, want %q", got, want)
	}
}

func TestDialEncryptedKey(t *testing.T) {
	const passphrase = testPassphrase
	f := newFixture(t)
	encPath := filepath.Join(f.home, "keys", "id_enc")
	encKey := writeEncryptedKey(t, encPath)
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, encKey, hostKey).start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
	block := fmt.Sprintf("Host srv\n  HostName 127.0.0.1\n  Port %d\n  User alice\n  IdentityFile %q\n  UserKnownHostsFile %q\n",
		srv.port, encPath, f.khPath)
	cfg := f.parse(t, "IdentityAgent none\n"+block)

	t.Run("passphrase given", func(t *testing.T) {
		var asked []string
		client, err := dialAlias(t, cfg, "srv", DialOptions{
			Passphrase: func(req PassphraseRequest) ([]byte, error) {
				asked = append(asked, req.File)
				return []byte(passphrase), nil
			},
		})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		runEcho(t, client, "decrypted")
		if !reflect.DeepEqual(asked, []string{encPath}) {
			t.Errorf("Passphrase asked for %q, want [%s]", asked, encPath)
		}
	})

	cases := []struct {
		name       string
		passphrase func(PassphraseRequest) ([]byte, error)
		reason     string
	}{
		{"no prompt", nil, reasonEncrypted},
		{"wrong passphrase", func(PassphraseRequest) ([]byte, error) { return []byte("Tr0ub4dor&3-wrong"), nil }, reasonBadPassphrase},
		{"prompt cancelled", func(PassphraseRequest) ([]byte, error) { return nil, errors.New("cancelled") }, reasonNoPassphrase},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := dialAlias(t, cfg, "srv", DialOptions{Passphrase: tc.passphrase})
			if tc.passphrase == nil {
				var noID *NoIdentityError
				if !errors.As(err, &noID) || !reflect.DeepEqual(noID.Tried, []TriedIdentity{{File: encPath, Reason: tc.reason}}) {
					t.Fatalf("Dial error = %v, want skipped encrypted key", err)
				}
			} else {
				var passErr *PassphraseError
				if !errors.As(err, &passErr) || passErr.Canceled != (tc.reason == reasonNoPassphrase) || Retryable(err) {
					t.Fatalf("Dial error = %v, want terminal PassphraseError", err)
				}
			}
			msg := err.Error()
			for _, secret := range []string{passphrase, "Tr0ub4dor", "PRIVATE KEY"} {
				if strings.Contains(msg, secret) {
					t.Errorf("error message leaks a secret (%d bytes matched)", len(secret))
				}
			}
		})
	}
}

// The handshake timeout is suspended while the user types the passphrase.
func TestDialPassphraseDoesNotCountTowardsTimeout(t *testing.T) {
	f := newFixture(t)
	encPath := filepath.Join(f.home, "keys", "id_enc")
	encKey := writeEncryptedKey(t, encPath)
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, encKey, hostKey).start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
	hc := HostConfig{
		HostName: "127.0.0.1", Port: srv.port, User: "alice",
		IdentityFiles: []string{encPath}, UserKnownHostsFiles: []string{f.khPath},
	}
	client, err := Dial(testCtx(t), nil, hc, DialOptions{
		Timeout: time.Second,
		Passphrase: func(PassphraseRequest) ([]byte, error) {
			time.Sleep(2 * time.Second)
			return []byte(testPassphrase), nil
		},
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer client.Close()
	runEcho(t, client, "patient")
}

func TestDialCancelDuringPassphrase(t *testing.T) {
	f := newFixture(t)
	encPath := filepath.Join(f.home, "keys", "id_enc")
	encKey := writeEncryptedKey(t, encPath)
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, encKey, hostKey).start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
	hc := HostConfig{
		HostName: "127.0.0.1", Port: srv.port, User: "alice",
		IdentityFiles: []string{encPath}, UserKnownHostsFiles: []string{f.khPath},
	}
	release := make(chan struct{})
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	prompted := make(chan struct{})
	start := time.Now()
	go func() {
		<-prompted
		cancel()
	}()
	_, err := Dial(ctx, nil, hc, DialOptions{
		Passphrase: func(PassphraseRequest) ([]byte, error) {
			close(prompted)
			<-release // the user never answers
			return nil, errors.New("closed")
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Dial error = %v, want context.Canceled", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Dial took %v after cancel", d)
	}
}

func TestDialAuthRejected(t *testing.T) {
	f := newFixture(t)
	_, hostKey := newEd25519Signer(t)
	_, otherUser := newEd25519Signer(t)
	srv := newTestServer(t, otherUser.PublicKey(), hostKey).start()
	writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
	cfg := f.parse(t, f.hostBlock("srv", srv))

	_, err := dialAlias(t, cfg, "srv", DialOptions{})
	if err == nil {
		t.Fatal("Dial succeeded with an unauthorized key")
	}
	var noID *NoIdentityError
	if errors.As(err, &noID) {
		t.Fatalf("Dial error = %v, want an authentication failure", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "authentication as alice@127.0.0.1:"+strconv.Itoa(srv.port)) || !strings.Contains(msg, f.keyPath) {
		t.Errorf("message does not name the user and the offered key: %s", msg)
	}
}

func TestDialNoIdentity(t *testing.T) {
	home := t.TempDir()
	_, hostKey := newEd25519Signer(t)
	srv := newTestServer(t, nil, hostKey).start()
	writeFile(t, filepath.Join(home, ".ssh", "known_hosts"), knownHostsLine(srv.addr, hostKey.PublicKey()))
	const sentinel = "SENTINEL-NOT-A-KEY-7f3a"
	writeFile(t, filepath.Join(home, ".ssh", "id_rsa"), "-----BEGIN OPENSSH PRIVATE KEY-----", sentinel, "-----END OPENSSH PRIVATE KEY-----")
	cfg, err := ParseConfig(strings.NewReader(fmt.Sprintf("IdentityAgent none\nHost srv\n  HostName 127.0.0.1\n  Port %d\n", srv.port)), home)
	if err != nil {
		t.Fatal(err)
	}

	_, err = dialAlias(t, cfg, "srv", DialOptions{})
	var noID *NoIdentityError
	if !errors.As(err, &noID) {
		t.Fatalf("Dial error = %v, want *NoIdentityError", err)
	}
	want := []TriedIdentity{
		{filepath.Join(home, ".ssh", "id_ed25519"), reasonNotFound},
		{filepath.Join(home, ".ssh", "id_ecdsa"), reasonNotFound},
		{filepath.Join(home, ".ssh", "id_rsa"), reasonInvalid},
	}
	if !reflect.DeepEqual(noID.Tried, want) {
		t.Errorf("Tried = %+v, want %+v", noID.Tried, want)
	}
	if strings.Contains(err.Error(), sentinel) {
		t.Error("error message quotes the key file's contents")
	}
}

func TestDialProxyJump(t *testing.T) {
	f := newFixture(t)
	newServer := func(forward bool) (*testServer, string) {
		_, hostKey := newEd25519Signer(t)
		s := newTestServer(t, f.userKey, hostKey)
		s.forward = forward
		s.start()
		return s, knownHostsLine(s.addr, hostKey.PublicKey())
	}

	t.Run("each hop uses its own HostKeyAlias", func(t *testing.T) {
		jump, jumpLine := newServer(true)
		target, targetLine := newServer(false)
		jumpLine = strings.Replace(jumpLine, "[127.0.0.1]:"+strconv.Itoa(jump.port), "jump.key", 1)
		targetLine = strings.Replace(targetLine, "[127.0.0.1]:"+strconv.Itoa(target.port), "target.key", 1)
		writeFile(t, f.khPath, jumpLine, targetLine)
		cfg := f.parse(t, f.hostBlock("jump", jump, "HostKeyAlias JUMP.KEY")+
			f.hostBlock("target", target, "HostKeyAlias TARGET.KEY", "ProxyJump jump"))
		client, err := dialAlias(t, cfg, "target", DialOptions{})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		runEcho(t, client, "independent aliases")
		if n := jump.forwardCount(); n != 1 {
			t.Errorf("jump host forwarded %d connections, want 1", n)
		}
	})

	t.Run("alias hop", func(t *testing.T) {
		jump, jumpLine := newServer(true)
		target, targetLine := newServer(false)
		writeFile(t, f.khPath, jumpLine, targetLine)
		// The jump host's own ProxyJump must be ignored.
		cfg := f.parse(t, f.hostBlock("jump", jump, "ProxyJump nowhere.invalid")+
			f.hostBlock("target", target, "ProxyJump jump"))
		client, err := dialAlias(t, cfg, "target", DialOptions{})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		runEcho(t, client, "through the jump")
		if n := jump.forwardCount(); n != 1 {
			t.Errorf("jump host forwarded %d connections, want 1", n)
		}
		client.Close()
		target.waitClosed(t, 1)
		jump.waitClosed(t, 1)
	})

	t.Run("user@host:port hop", func(t *testing.T) {
		jump, jumpLine := newServer(true)
		target, targetLine := newServer(false)
		writeFile(t, f.khPath, jumpLine, targetLine)
		cfg := f.parse(t, fmt.Sprintf("Host target\n  HostName 127.0.0.1\n  Port %d\n  ProxyJump bob@127.0.0.1:%d\n"+
			"Host *\n  User alice\n  IdentityFile %q\n  UserKnownHostsFile %q\n",
			target.port, jump.port, f.keyPath, f.khPath))
		client, err := dialAlias(t, cfg, "target", DialOptions{})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		runEcho(t, client, "explicit hop")
		if got := jump.authenticatedUsers(); !reflect.DeepEqual(got, []string{"bob"}) {
			t.Errorf("jump users = %q, want [bob]", got)
		}
		if got := target.authenticatedUsers(); !reflect.DeepEqual(got, []string{"alice"}) {
			t.Errorf("target users = %q, want [alice]", got)
		}
	})

	t.Run("two hops", func(t *testing.T) {
		jump1, line1 := newServer(true)
		jump2, line2 := newServer(true)
		target, targetLine := newServer(false)
		writeFile(t, f.khPath, line1, line2, targetLine)
		cfg := f.parse(t, f.hostBlock("j1", jump1)+f.hostBlock("j2", jump2)+
			f.hostBlock("target", target, "ProxyJump j1,j2"))
		client, err := dialAlias(t, cfg, "target", DialOptions{})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		runEcho(t, client, "two hops")
		if jump1.forwardCount() != 1 || jump2.forwardCount() != 1 {
			t.Errorf("forwards = %d, %d; want 1, 1", jump1.forwardCount(), jump2.forwardCount())
		}
		client.Close()
		target.waitClosed(t, 1)
		jump2.waitClosed(t, 1)
		jump1.waitClosed(t, 1)
	})

	t.Run("unknown jump host key", func(t *testing.T) {
		jump, _ := newServer(true)
		target, targetLine := newServer(false)
		writeFile(t, f.khPath, targetLine)
		cfg := f.parse(t, f.hostBlock("jump", jump)+f.hostBlock("target", target, "ProxyJump jump"))
		_, err := dialAlias(t, cfg, "target", DialOptions{})
		var unknown *UnknownHostError
		if !errors.As(err, &unknown) || unknown.Host != "[127.0.0.1]:"+strconv.Itoa(jump.port) {
			t.Fatalf("Dial error = %v, want *UnknownHostError for the jump host", err)
		}
		if !strings.Contains(err.Error(), "jump host 1 of 1 (jump)") {
			t.Errorf("message does not name the jump host: %v", err)
		}
		if n := jump.forwardCount(); n != 0 {
			t.Errorf("jump host forwarded %d connections, want 0", n)
		}
	})

	t.Run("target going away drops the jumps", func(t *testing.T) {
		jump, jumpLine := newServer(true)
		target, targetLine := newServer(false)
		writeFile(t, f.khPath, jumpLine, targetLine)
		cfg := f.parse(t, f.hostBlock("jump", jump)+f.hostBlock("target", target, "ProxyJump jump"))
		client, err := dialAlias(t, cfg, "target", DialOptions{})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		target.dropConns()
		waitDone(t, client)
		jump.waitClosed(t, 1)
	})
}

// waitDone waits for the client's connection to end.
func waitDone(t *testing.T, client *ssh.Client) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		client.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("client still connected")
	}
}

func TestDialKeepAlive(t *testing.T) {
	f := newFixture(t)

	t.Run("unanswered keepalives close the client", func(t *testing.T) {
		_, hostKey := newEd25519Signer(t)
		srv := newTestServer(t, f.userKey, hostKey)
		srv.dropGlobal = true
		srv.start()
		writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
		cfg := f.parse(t, f.hostBlock("srv", srv, "ServerAliveCountMax 2"))
		client, err := dialAlias(t, cfg, "srv", DialOptions{KeepAlive: 50 * time.Millisecond})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		waitDone(t, client)
		srv.waitClosed(t, 1)
	})

	t.Run("answered keepalives keep the client", func(t *testing.T) {
		_, hostKey := newEd25519Signer(t)
		srv := newTestServer(t, f.userKey, hostKey).start()
		writeFile(t, f.khPath, knownHostsLine(srv.addr, hostKey.PublicKey()))
		cfg := f.parse(t, f.hostBlock("srv", srv))
		client, err := dialAlias(t, cfg, "srv", DialOptions{KeepAlive: 100 * time.Millisecond})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		time.Sleep(700 * time.Millisecond)
		runEcho(t, client, "still here")
	})
}

// A server whose connection closes during the version exchange, as a proxy
// on the path does when it cannot reach the host, is a *HandshakeError
// wrapping io.EOF; callers retry on it (nothing was offered).
func TestDialHandshakeEOF(t *testing.T) {
	f := newFixture(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			// Read the client's version line first: closing with unread
			// data would reset the connection instead.
			c.Write([]byte("SSH-2.0-closing\r\n"))
			bufio.NewReader(c).ReadString('\n')
			c.(*net.TCPConn).CloseWrite()
			io.Copy(io.Discard, c)
			c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	hc := HostConfig{
		HostName: "127.0.0.1", Port: p, User: "alice",
		IdentityFiles: []string{f.keyPath}, UserKnownHostsFiles: []string{f.khPath},
	}
	_, err = Dial(testCtx(t), nil, hc, DialOptions{})
	var hs *HandshakeError
	if !errors.As(err, &hs) || !errors.Is(err, io.EOF) {
		t.Fatalf("Dial error = %v, want a *HandshakeError wrapping io.EOF", err)
	}
	if want := "ssh: handshake with 127.0.0.1:" + port + " failed: EOF"; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
}

func stalledHost(t *testing.T, f *fixture) HostConfig {
	t.Helper()
	host, port, _ := net.SplitHostPort(stallListener(t))
	p, _ := strconv.Atoi(port)
	return HostConfig{
		HostName: host, Port: p, User: "alice",
		IdentityFiles: []string{f.keyPath}, UserKnownHostsFiles: []string{f.khPath},
	}
}

func TestDialContextCancel(t *testing.T) {
	f := newFixture(t)
	hc := stalledHost(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, err := Dial(ctx, nil, hc, DialOptions{Timeout: time.Minute})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Dial error = %v, want context.Canceled", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Dial took %v", d)
	}
}

func TestDialTimeout(t *testing.T) {
	f := newFixture(t)
	hc := stalledHost(t, f)
	start := time.Now()
	_, err := Dial(context.Background(), nil, hc, DialOptions{Timeout: 200 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("Dial error = %v, want a timeout", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Dial took %v", d)
	}

	// ConnectTimeout applies when DialOptions.Timeout is zero.
	hc.ConnectTimeout = 200 * time.Millisecond
	if _, err := Dial(context.Background(), nil, hc, DialOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Dial with ConnectTimeout error = %v, want a timeout", err)
	}
}

func TestDialRefusals(t *testing.T) {
	ctx := testCtx(t)
	hops := slices.Repeat([]string{"h"}, MaxJumpHosts+1)
	tests := []struct {
		name    string
		hc      HostConfig
		wantErr string
	}{
		{"ProxyCommand", HostConfig{HostName: "x", ProxyCommand: "nc %h %p"}, "ProxyCommand is not supported"},
		{"too many hops", HostConfig{HostName: "x", ProxyJump: strings.Join(hops, ",")}, "at most 8"},
		{"bad hop", HostConfig{HostName: "x", ProxyJump: "@x"}, "bad ProxyJump"},
		{"no host", HostConfig{}, "no host name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Dial(ctx, nil, tt.hc, DialOptions{})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Dial error = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}
