package chana

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path" // server paths are POSIX (AGENTS.md invariant 1)
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"phroura/internal/proto"
	"phroura/internal/tunnel"
)

// TestIntegration runs channel A, a tunnel and a PTY against the real sshd
// of this machine, which is the server: the test reads the server's files
// directly. PHROURA_IT_SSH=1 turns it on; PHROURA_IT_KEY names the private
// key (default ~/.ssh/phroura_test_ed25519), which ~/.ssh/authorized_keys
// must accept for $USER; ~/.ssh/known_hosts must know 127.0.0.1.
func TestIntegration(t *testing.T) {
	if os.Getenv("PHROURA_IT_SSH") != "1" {
		t.Skip("set PHROURA_IT_SSH=1 to run against the sshd on 127.0.0.1:22")
	}
	pid := strconv.Itoa(os.Getpid())
	client := dialTestSSH(t)
	rec := &recorder{}
	host := &fakeHost{}
	base := ".phroura-it-" + pid
	tunnels := tunnel.New(client, rec.logf)
	defer tunnels.Close()
	opts := Options{
		Previewer: host,
		Tunnels:   tunnels,
		RunDir:    base + "/run",
		Session:   func(proto.Origin) *proto.SessionInfo { return &proto.SessionInfo{Name: "ph-it-1"} },
		OnEvent:   rec.event,
		Logf:      rec.logf,
	}

	a1, err := Start(client, opts)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer a1.Close() // closed in the first subtest; this covers its failing early
	home := a1.Home()
	removeRemoteDir(t, client, home, base)
	runDir := path.Join(home, base, "run")
	sock := path.Join(runDir, proto.SocketName)
	if a1.SocketPath() != sock {
		t.Fatalf("SocketPath %s, want %s", a1.SocketPath(), sock)
	}
	checkModes(t, runDir)
	tok1 := readToken(t, runDir)
	var tokens []string // every token of the test, for the scan at its end
	tokens = append(tokens, tok1)
	defer func() { checkNoSecrets(t, rec, tokens...) }()

	t.Run("newer channel keeps its files", func(t *testing.T) {
		// A second connection takes the socket over, as a reconnect does
		// while the old connection is still up; closing the old channel
		// must leave the new one's socket and token alone.
		a2, err := Start(dialTestSSH(t), opts)
		if err != nil {
			t.Fatalf("second Start: %v", err)
		}
		tok2 := readToken(t, runDir)
		tokens = append(tokens, tok2)
		if tok2 == tok1 {
			t.Fatal("the token was not regenerated")
		}
		a1.Close()
		if got := readToken(t, runDir); got != tok2 {
			t.Fatal("closing the older channel changed the token file")
		}
		checkModes(t, runDir)
		c := dialSocket(t, sock)
		if m := c.hello(t, tok2, proto.Version); m.Error != nil {
			t.Fatalf("hello on the newer channel: %v", m.Error)
		}
		if m := c.call(t, proto.MethodPing, struct{}{}); m.Error != nil {
			t.Fatalf("ping on the newer channel: %v", m.Error)
		}
		a2.Close()
		for _, p := range []string{sock, path.Join(runDir, proto.TokenName)} {
			if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s after Close: %v, want it removed", p, err)
			}
		}
	})

	t.Run("close racing a newer channel", func(t *testing.T) {
		// The older channel's Close has found its own token when a newer
		// channel starts on another connection: the newer one must wait
		// for the removal, and then own working files. Both connections
		// are the subtest's own, whatever other subtests ran.
		aOld, err := Start(dialTestSSH(t), opts)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		tokens = append(tokens, readToken(t, runDir))
		client2 := dialTestSSH(t)
		var (
			aNew   *Channel
			newErr error
		)
		newDone := make(chan struct{})
		var started atomic.Bool // the hook runs once, in aOld's cleanup
		testHookOwned = func() {
			if !started.CompareAndSwap(false, true) {
				return
			}
			go func() {
				defer close(newDone)
				aNew, newErr = Start(client2, opts)
			}()
			select {
			case <-newDone:
				t.Error("the newer channel started while the older Close was between its check and its removal")
			case <-time.After(time.Second):
			}
		}
		defer func() { testHookOwned = nil }() // also when the test fails early
		aOld.Close()
		select {
		case <-newDone:
		case <-time.After(10 * time.Second):
			t.Fatal("the newer channel did not start (or the older Close did not find its token)")
		}
		testHookOwned = nil
		if newErr != nil {
			t.Fatalf("newer Start: %v", newErr)
		}
		defer aNew.Close()
		tokNew := readToken(t, runDir)
		tokens = append(tokens, tokNew)
		checkModes(t, runDir)
		c := dialSocket(t, sock)
		if m := c.hello(t, tokNew, proto.Version); m.Error != nil {
			t.Fatalf("hello on the newer channel: %v", m.Error)
		}
		if m := c.call(t, proto.MethodPing, struct{}{}); m.Error != nil {
			t.Fatalf("ping on the newer channel: %v", m.Error)
		}
		aNew.Close()
		for _, p := range []string{sock, path.Join(runDir, proto.TokenName)} {
			if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s after Close: %v, want it removed", p, err)
			}
		}
	})

	// A stale socket file nobody listens on, as a dead connection leaves.
	// a1 is closed already unless its subtest was filtered out.
	a1.Close()
	makeStaleSocket(t, sock)
	a, err := Start(client, opts)
	if err != nil {
		t.Fatalf("Start over a stale socket: %v", err)
	}
	defer a.Close()
	checkModes(t, runDir)
	tok := readToken(t, runDir)
	tokens = append(tokens, tok)

	t.Run("second channel on one connection", func(t *testing.T) {
		// x/crypto/ssh would route a's connections to one of the two
		// listeners and close the wrong one: refused, a left alone.
		if a2, err := Start(client, opts); err == nil {
			a2.Close()
			t.Fatal("a second channel A on one connection started")
		} else if !strings.Contains(err.Error(), "already listens") {
			t.Errorf("second Start: %v", err)
		}
		if readToken(t, runDir) != tok {
			t.Error("the refused Start changed the token file")
		}
		checkModes(t, runDir)
		c := dialSocket(t, sock)
		if m := c.hello(t, tok, proto.Version); m.Error != nil {
			t.Fatalf("hello after the refused Start: %v", m.Error)
		}
	})

	t.Run("wrong token", func(t *testing.T) {
		c := dialSocket(t, sock)
		wantError(t, c.hello(t, wrongToken, proto.Version), proto.CodeUnauthorized)
		c.wantEOF(t)
	})

	t.Run("ping and preview", func(t *testing.T) {
		c := dialSocket(t, sock)
		m := c.hello(t, tok, proto.Version)
		if m.Error != nil {
			t.Fatalf("hello: %v", m.Error)
		}
		var hr proto.HelloResult
		if err := json.Unmarshal(m.Result, &hr); err != nil || hr.Session == nil || hr.Session.Name != "ph-it-1" {
			t.Errorf("hello result %s", m.Result)
		}
		m = c.call(t, proto.MethodPing, struct{}{})
		if m.Error != nil {
			t.Fatalf("ping: %v", m.Error)
		}

		// The page server listens on this machine, the server: the page
		// goes through streamlocal, direct-tcpip and the local tunnel.
		srv := pageServer(t)
		port := srv.Listener.Addr().(*net.TCPAddr).Port
		m = c.call(t, proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: fmt.Sprintf("http://localhost:%d/it?x=1", port)})
		if m.Error != nil {
			t.Fatalf("preview.open: %v", m.Error)
		}
		var res proto.PreviewOpenResult
		if err := json.Unmarshal(m.Result, &res); err != nil {
			t.Fatal(err)
		}
		t.Logf("preview: %s, tunnel %+v, warnings %q", res.LocalURL, res.Tunnel, res.Warnings)
		if res.Tunnel == nil || res.Tunnel.RemotePort != port || !res.Tunnel.Created {
			t.Errorf("tunnel %+v", res.Tunnel)
		}
		if _, bodies := host.snapshot(); len(bodies) != 1 || bodies[0] != "page /it?x=1" {
			t.Errorf("bodies %q", bodies)
		}
	})

}

// dialTestSSH connects to the sshd on 127.0.0.1:22 as $USER, with the test
// key and the host key checked against ~/.ssh/known_hosts.
func dialTestSSH(t *testing.T) *ssh.Client {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := os.Getenv("PHROURA_IT_KEY")
	if keyPath == "" {
		keyPath = filepath.Join(home, ".ssh", "phroura_test_ed25519")
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read the key file %s: %v", keyPath, err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		t.Fatalf("parse the key file %s: %v", keyPath, err)
	}
	hostKeys, err := knownhosts.New(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		t.Fatalf("known_hosts: %v", err)
	}
	client, err := ssh.Dial("tcp", "127.0.0.1:22", &ssh.ClientConfig{
		User:            os.Getenv("USER"),
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: hostKeys,
		Timeout:         10 * time.Second,
	})
	if err != nil {
		t.Fatalf("ssh: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

// removeRemoteDir removes home/base from the server at the end of the test.
func removeRemoteDir(t *testing.T, client *ssh.Client, home, base string) {
	dir := path.Join(home, base)
	if home == "" || home == "/" || !strings.HasPrefix(base, ".phroura-it-") || path.Dir(dir) != home {
		t.Fatalf("refusing to remove %q", dir)
	}
	t.Cleanup(func() {
		if out, err := runRemote(client, "rm -rf -- '"+dir+"'"); err != nil {
			t.Errorf("remove %s: %v %s", dir, err, out)
		}
	})
}

// checkModes checks the modes of channel A's files (protocol §2).
func checkModes(t *testing.T, runDir string) {
	t.Helper()
	for _, c := range []struct {
		path string
		typ  fs.FileMode
		perm fs.FileMode
	}{
		{path.Dir(runDir), fs.ModeDir, 0o700},
		{runDir, fs.ModeDir, 0o700},
		{path.Join(runDir, proto.TokenName), 0, 0o600},
		{path.Join(runDir, proto.SocketName), fs.ModeSocket, 0o600},
	} {
		fi, err := os.Lstat(c.path)
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		if fi.Mode().Type() != c.typ || fi.Mode().Perm() != c.perm {
			t.Errorf("%s: mode %v, want type %v perm %v", c.path, fi.Mode(), c.typ, c.perm)
		}
	}
}

// readToken returns the token file's content, checking its form only.
func readToken(t *testing.T, runDir string) string {
	t.Helper()
	b, err := os.ReadFile(path.Join(runDir, proto.TokenName))
	if err != nil {
		t.Fatalf("read the token file: %v", err)
	}
	if len(b) != 43 || bytes.ContainsAny(b, "+/=\n") {
		t.Fatalf("the token file holds %d bytes, not 32 bytes in unpadded base64url", len(b))
	}
	return string(b)
}

// makeStaleSocket leaves a socket file at p that nobody listens on.
func makeStaleSocket(t *testing.T, p string) {
	t.Helper()
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: p, Net: "unix"})
	if err != nil {
		t.Fatalf("make a stale socket: %v", err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
	if fi, err := os.Lstat(p); err != nil || fi.Mode().Type() != fs.ModeSocket {
		t.Fatalf("stale socket: %v", err)
	}
	if c, err := net.Dial("unix", p); err == nil {
		c.Close()
		t.Fatal("the stale socket accepts connections")
	}
}

// dialSocket connects a rawClient to channel A's socket, which the test
// reaches directly since the server is this machine.
func dialSocket(t *testing.T, sock string) *rawClient {
	t.Helper()
	nc, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatalf("connect %s: %v", sock, err)
	}
	return newRawClient(t, nc)
}

// runRemote runs cmd on the server in an exec session.
func runRemote(client *ssh.Client, cmd string) (string, error) {
	s, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	out, err := s.CombinedOutput(cmd)
	return string(out), err
}
