package pty

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"phroura/internal/sshx"
)

func TestIntegration(t *testing.T) {
	if os.Getenv("PHROURA_IT_SSH") != "1" {
		t.Skip("set PHROURA_IT_SSH=1")
	}
	testPTY(t, dialTestSSH(t), filepath.Join(t.TempDir(), "tmux.sock"))
}

// What a real sshd answers past MaxSessions is what the terminal reads as "no
// slot" (ADR-0015). The limit is per connection: this one is the test's own.
func TestIntegrationSessionLimit(t *testing.T) {
	if os.Getenv("PHROURA_IT_SSH") != "1" {
		t.Skip("set PHROURA_IT_SSH=1")
	}
	client := dialTestSSH(t)
	for i := range 256 {
		s, err := client.NewSession()
		if err != nil {
			if !sshx.SessionLimit(err) {
				t.Fatalf("session %d refused with %#v", i, err)
			}
			p, err := Open(client, "exit", 80, 24)
			if err == nil {
				p.Close()
				t.Fatal("Open succeeded past the limit")
			}
			if !sshx.SessionLimit(err) {
				t.Fatalf("Open past the limit: %v", err)
			}
			return
		}
		t.Cleanup(func() { s.Close() })
	}
	t.Skip("no limit within 256 sessions")
}

// testPTY attaches tmux on the private socket tmuxSock in a PTY, types a
// command and resizes the PTY.
func testPTY(t *testing.T, client *ssh.Client, tmuxSock string) {
	tmux := "tmux -S " + "'" + strings.ReplaceAll(tmuxSock, "'", "'\"'\"'") + "'"
	// Status bar off, as phroura runs tmux (ADR-0002): the window is then
	// as tall as the terminal.
	pty, err := Open(client, tmux+` -f /dev/null new-session -A -s ph-it-1 \; set-option status off`, 100, 30)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if out, err := runRemote(client, tmux+" kill-server"); err != nil {
			t.Logf("kill-server: %v %s", err, out)
		}
		pty.Close()
	})
	var out syncBuffer
	go io.Copy(&out, pty)

	size := func() string {
		s, err := runRemote(client, tmux+" display-message -p -t ph-it-1 '#{window_width}x#{window_height}'")
		if err != nil {
			return "error: " + err.Error()
		}
		return strings.TrimSpace(s)
	}
	if got := waitFor(5*time.Second, func() bool { return size() == "100x30" }); !got {
		t.Errorf("tmux window %s, want 100x30", size())
	}
	if _, err := pty.Write([]byte("echo phroura-$((6*7))\r")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if !waitFor(10*time.Second, func() bool { return strings.Contains(out.String(), "phroura-42") }) {
		t.Fatalf("no phroura-42 in the output; got %q", tail(out.String(), 400))
	}
	if err := pty.Resize(120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if !waitFor(5*time.Second, func() bool { return size() == "120x40" }) {
		t.Errorf("tmux window %s after Resize(120, 40)", size())
	}
	if err := pty.Resize(120, 40); err != nil { // unchanged: nothing sent
		t.Errorf("second Resize: %v", err)
	}
	if err := pty.Resize(0, 0); err != nil {
		t.Errorf("Resize(0, 0): %v", err)
	}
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

// waitFor polls cond every 100 ms until it holds or d has passed.
func waitFor(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

// syncBuffer is a bytes.Buffer safe for one writer and other readers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
