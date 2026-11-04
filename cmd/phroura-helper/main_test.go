//go:build unix

package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const hookTestProcess = "PHROURA_HOOK_TEST_PROCESS"

func TestMain(m *testing.M) {
	if os.Getenv(hookTestProcess) == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestHookProcess(t *testing.T) {
	const claudeJSON = `{"hook_event_name":"SessionStart","session_id":"test","cwd":"/tmp"}`
	const largePrefix = `{"hook_event_name":"SessionStart","session_id":"test","padding":"`
	largeJSON := largePrefix + strings.Repeat("x", (1<<20)-len(largePrefix)-2) + `"}`
	for _, tc := range []struct {
		name        string
		args        []string
		stdin       string
		openStdin   bool
		missingHome bool
		socket      string
	}{
		{name: "stdin_never_closes", args: []string{"hook", "claude"}, openStdin: true},
		{name: "stdin_1MiB_JSON", args: []string{"hook", "claude"}, stdin: largeJSON},
		{name: "stdin_malformed_JSON", args: []string{"hook", "claude"}, stdin: `{"hook_event_name":`},
		{name: "stdin_empty", args: []string{"hook", "claude"}},
		{name: "codex_JSON_argument", args: []string{"hook", "codex", `{"type":"agent-turn-complete","thread-id":"test","cwd":"/tmp"}`}},
		{name: "codex_malformed_argument", args: []string{"hook", "codex", `{"type":`}},
		{name: "socket_never_replies", args: []string{"hook", "claude"}, stdin: claudeJSON, socket: "silent"},
		{name: "socket_closes_at_once", args: []string{"hook", "claude"}, stdin: claudeJSON, socket: "closing"},
		{name: "socket_stale", args: []string{"hook", "claude"}, stdin: claudeJSON, socket: "stale"},
		{name: "socket_is_regular_file", args: []string{"hook", "claude"}, stdin: claudeJSON, socket: "file"},
		// An unset HOME is not tested: the helper then falls back to the
		// passwd entry (user.Current), which is the developer's real home.
		{name: "HOME_missing", args: []string{"hook", "claude"}, stdin: claudeJSON, missingHome: true},
		{name: "unknown_subcommand", args: []string{"hook", "--bogus"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Never inherit a developer's PHROURA_SOCK, tokens or other
			// settings, and always give a HOME, so that nothing reaches the
			// real ~/.phroura.
			home := shortTempDir(t)
			// GORACE: a -race build otherwise sleeps 1s before it exits.
			env := []string{"PATH=" + os.Getenv("PATH"), hookTestProcess + "=1", "HOME=" + home, "GORACE=atexit_sleep_ms=0"}
			if tc.missingHome {
				env[2] = "HOME=" + filepath.Join(home, "missing")
			} else if tc.socket != "" {
				runDir := filepath.Join(home, proto.RunDir)
				if err := os.MkdirAll(runDir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(runDir, proto.TokenName), []byte(strings.Repeat("a", 64)), 0o600); err != nil {
					t.Fatal(err)
				}
				sock := filepath.Join(runDir, proto.SocketName)
				switch tc.socket {
				case "silent":
					listen(t, sock, false)
				case "closing":
					listen(t, sock, true)
				case "stale":
					staleSocket(t, sock)
				case "file":
					if err := os.WriteFile(sock, []byte("not a socket"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}

			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], tc.args...)
			cmd.Env = env
			if tc.openStdin {
				reader, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				defer writer.Close() // Keep the writer open and idle until the child exits.
				cmd.Stdin = reader
			} else {
				cmd.Stdin = strings.NewReader(tc.stdin)
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			start := time.Now()
			err := cmd.Run()
			elapsed := time.Since(start)
			if err != nil {
				t.Errorf("AGENTS.md invariant 6 / protocol section 7.5: hook must exit 0; got %v (deadline: %v)", err, ctx.Err())
			}
			if stdout.Len() != 0 || stderr.Len() != 0 {
				t.Errorf("AGENTS.md invariant 6 / protocol section 7.5: hook must be silent; stdout=%d bytes, stderr=%d bytes", stdout.Len(), stderr.Len())
			}
			if elapsed > time.Second {
				t.Errorf("AGENTS.md invariant 6 / protocol section 7.5: hook took %v; limit is 1s", elapsed)
			}
		})
	}
}

// Use a short path regardless of TMPDIR or the test name to fit Unix sun_path.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ph-hook-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

// listen serves sock: it accepts connections and never replies, or, with
// closing, closes each one at once.
func listen(t *testing.T, sock string, closing bool) {
	t.Helper()
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var connections []net.Conn
		defer func() {
			for _, conn := range connections {
				conn.Close()
			}
		}()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			if closing {
				conn.Close()
				continue
			}
			connections = append(connections, conn)
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-done
	})
}

// staleSocket leaves a socket file nobody listens on, as a terminal that
// went away without cleaning up does: connecting fails with ECONNREFUSED.
func staleSocket(t *testing.T, sock string) {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sock); err != nil {
		t.Fatalf("the stale socket is gone: %v", err)
	}
}

func TestSpawnSignalProcess(t *testing.T) {
	for _, args := range [][]string{{"__spawn"}, {"__spawn", "../bad", "started"}, {"__spawn", "sp_0123456789abcdef", "started"}, {"__spawn", "sp_0123456789abcdef", "exited", "0"}, {"__spawn", "sp_0123456789abcdef", "exited", "invalid"}, {"__spawn", "--help"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			home := shortTempDir(t)
			dir := filepath.Join(home, proto.SpawnDir, "sp_0123456789abcdef")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, proto.SpawnMetaFile), []byte(`{"id":"sp_0123456789abcdef","mode":"exec"}`), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], args...)
			cmd.Env = []string{hookTestProcess + "=1", "HOME=" + home, "GORACE=atexit_sleep_ms=0"}
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			start := time.Now()
			if err := cmd.Run(); err != nil || time.Since(start) >= time.Second || stdout.Len() != 0 || stderr.Len() != 0 {
				t.Fatalf("signal: %v stdout=%q stderr=%q elapsed=%s", err, stdout.String(), stderr.String(), time.Since(start))
			}
		})
	}
}
