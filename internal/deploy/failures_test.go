package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

type executorFunc func(context.Context, string, int) ([]byte, error)

func (f executorFunc) Run(ctx context.Context, cmd string, limit int) ([]byte, error) {
	return f(ctx, cmd, limit)
}

func TestEnsureOperationTimeouts(t *testing.T) {
	oldUname, oldSetup, oldVersion := unameTimeout, sftpSetupTimeout, versionTimeout
	unameTimeout, sftpSetupTimeout, versionTimeout = 100*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	defer func() { unameTimeout, sftpSetupTimeout, versionTimeout = oldUname, oldSetup, oldVersion }()
	for _, stage := range []string{"uname", "sftp setup", "version"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			f.o.Builds = nil
			ex := executorFunc(func(ctx context.Context, cmd string, limit int) ([]byte, error) {
				if stage == "uname" || stage == "version" && cmd != "uname -s -m" {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return f.ex.Run(ctx, cmd, limit)
			})
			open := func(ctx context.Context) (*sftp.Client, func(), error) {
				if stage == "sftp setup" {
					<-ctx.Done()
					return nil, nil, ctx.Err()
				}
				return f.sc, func() { f.sc.Close() }, nil
			}
			_, err := ensure(context.Background(), ex, open, f.o)
			if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				t.Fatalf("timeout: %v", err)
			}
		})
	}
}

func TestEnsureIdleTimeout(t *testing.T) {
	old := idleTimeout
	idleTimeout = 150 * time.Millisecond
	defer func() { idleTimeout = old }()
	for _, stage := range []string{"RealPath", "upload"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			sc, blocked, closeSFTP := blockedClient(t, f.home)
			f.sc, f.closeSFTP = sc, closeSFTP
			if stage == "RealPath" {
				blocked.block.Store(true)
			} else {
				f.o.Builds["amd64"] = []byte(strings.Repeat("x", 3<<20))
				f.o.Progress = func(p Progress) {
					if p.Sent == 0 {
						blocked.block.Store(true)
					}
				}
			}
			// The parent stays alive; the error must come from the watchdog.
			start := time.Now()
			done := make(chan error, 1)
			go func() { _, err := f.run(context.Background()); done <- err }()
			defer closeSFTP()
			select {
			case <-blocked.reached:
			case <-time.After(2 * time.Second):
				t.Fatal("server did not block")
			}
			select {
			case err := <-done:
				elapsed := time.Since(start)
				if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
					t.Fatalf("watchdog error %v", err)
				}
				if elapsed < 100*time.Millisecond || elapsed > time.Second {
					t.Fatalf("timeout took %s", elapsed)
				}
				t.Logf("%s watchdog returned in %s", stage, elapsed)
			case <-time.After(2 * time.Second):
				t.Fatal("watchdog did not interrupt SFTP")
			}
		})
	}
}

func TestIdleWatchdogProgressAndPause(t *testing.T) {
	expired := make(chan struct{}, 1)
	w := newIdleWatchdog(80*time.Millisecond, func() { expired <- struct{}{} })
	defer w.pause()
	for i := 0; i < 5; i++ {
		w.touch()
		select {
		case <-expired:
			t.Fatal("timed out despite progress")
		case <-time.After(25 * time.Millisecond):
		}
	}
	w.pause()
	select {
	case <-expired:
		t.Fatal("watchdog fired while paused")
	case <-time.After(100 * time.Millisecond):
	}
	w.touch()
	select {
	case <-expired:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not resume")
	}
}

// renameFailure injects failure into the second step of the fallback,
// leaving the rollback request free to succeed.
type renameFailure struct {
	sftp.FileCmder
	renames    int
	backupName string
}

func (f *renameFailure) Filecmd(r *sftp.Request) error {
	if r.Method == "Rename" {
		f.renames++
		if strings.HasPrefix(path.Base(r.Target), oldPrefix) {
			f.backupName = path.Base(r.Target)
		}
		if strings.HasPrefix(path.Base(r.Filepath), tempPrefix) {
			return sftp.ErrSSHFxPermissionDenied
		}
	}
	return f.FileCmder.Filecmd(r)
}

func TestRenameFallbackRollsBack(t *testing.T) {
	if err := sftp.SetSFTPExtensions(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sftp.SetSFTPExtensions("hardlink@openssh.com", "posix-rename@openssh.com", "statvfs@openssh.com"); err != nil {
			t.Error(err)
		}
	})
	handlers := sftp.InMemHandler()
	failure := &renameFailure{FileCmder: handlers.FileCmd}
	handlers.FileCmd = failure
	cc, conn := net.Pipe()
	srv := sftp.NewRequestServer(conn, handlers)
	go srv.Serve()
	sc, err := sftp.NewClientPipe(cc, cc)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	defer func() { sc.Close(); srv.Close() }()
	write := func(name, content string) {
		t.Helper()
		f, err := sc.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	const target = "/glaterm"
	const tmp = "/.glaterm.tmp-test"
	write(target, "original helper")
	write(tmp, "replacement")
	serverNow := time.Unix(1800000000, 0)
	err = replace(sc, tmp, target, serverNow, func() {})
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("lost original rename error: %v", err)
	}
	if prefix := oldPrefix + fmt.Sprint(serverNow.Unix()) + "-"; !strings.HasPrefix(failure.backupName, prefix) || len(strings.TrimPrefix(failure.backupName, prefix)) != 16 {
		t.Fatalf("backup name %q", failure.backupName)
	}
	if failure.renames != 3 {
		t.Fatalf("rename calls %d, want backup, failure, rollback", failure.renames)
	}
	f, err := sc.Open(target)
	if err != nil {
		t.Fatalf("old helper is missing: %v", err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "original helper" {
		t.Fatalf("old helper %q: %v", b, err)
	}
	entries, err := sc.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	for _, fi := range entries {
		if strings.HasPrefix(fi.Name(), oldPrefix) {
			t.Fatalf("backup not restored: %s", fi.Name())
		}
	}
}

func TestCleanupUsesServerTime(t *testing.T) {
	f := newFixture(t)
	// Model a server clock a day behind the terminal. Relative to that
	// clock, this temporary file is only thirty minutes old.
	now := time.Now().Add(-24 * time.Hour)
	dir := path.Join(f.home, "bin")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{tempPrefix + "own", tempPrefix + "recent", oldPrefix + "recent"} {
		mustWrite(t, path.Join(dir, name), "keep", 0o600)
		past := now.Add(-30 * time.Minute)
		if name == tempPrefix+"own" {
			past = now.Add(-2 * time.Hour)
		}
		if err := os.Chtimes(path.Join(dir, name), past, past); err != nil {
			t.Fatal(err)
		}
	}
	if err := cleanStale(f.sc, dir, tempPrefix+"own", now, nil, func() {}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 {
		t.Fatalf("clock skew removed fresh files: %v %v", entries, err)
	}
}
