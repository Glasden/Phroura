package chana

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The tests of this file drive the server side of channel A's setup and
// cleanup through an in-process SFTP server that serves this machine's
// files, with a temporary directory as the home directory.

// testHome returns a new short directory, removed at the end of the test,
// to serve as the home directory: Unix socket paths are short.
func testHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("", "phlink")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	return home
}

// sftpClient returns a client of an in-process SFTP server whose working
// directory is home, so that RealPath(".") reports home.
func sftpClient(t *testing.T, home string) *sftp.Client {
	t.Helper()
	cc, sconn := net.Pipe()
	srv, err := sftp.NewServer(sconn, sftp.WithServerWorkingDirectory(home))
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	sc, err := sftp.NewClientPipe(cc, cc)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sc.Close()
		srv.Close()
	})
	return sc
}

// testPaths returns channel A's paths for the RunDir rel under sc's home.
func testPaths(t *testing.T, sc *sftp.Client, rel string) serverPaths {
	t.Helper()
	clean, err := runDirOf(rel)
	if err != nil {
		t.Fatal(err)
	}
	p, err := serverPathsOf(sc, clean)
	if err != nil {
		t.Fatalf("serverPathsOf: %v", err)
	}
	if len(p.socket) > 100 {
		t.Skipf("socket path %s is too long for a Unix socket", p.socket)
	}
	return p
}

// mustToken returns a new token; tests never print it.
func mustToken(t *testing.T) string {
	t.Helper()
	tok, err := newToken()
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// listenUnixAt returns a listen function for claimRunDir that listens on
// the local socket p and leaves the file behind on Close, as sshd does.
func listenUnixAt(p string) func() (net.Listener, error) {
	return func() (net.Listener, error) {
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: p, Net: "unix"})
		if err != nil {
			return nil, err
		}
		l.SetUnlinkOnClose(false)
		return l, nil
	}
}

// checkUnlocked fails the test when the lock of the RunDir rel is held.
func checkUnlocked(t *testing.T, rel string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	unlock, err := lockRunDir(ctx, rel)
	if err != nil {
		t.Fatalf("the lock of %s is still held", rel)
	}
	unlock()
}

// holdLock takes the lock of the RunDir rel until the end of the test.
func holdLock(t *testing.T, rel string) {
	t.Helper()
	unlock, err := lockRunDir(context.Background(), rel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unlock)
}

// checkPerm fails the test unless p exists with permissions perm.
func checkPerm(t *testing.T, p string, perm fs.FileMode) {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Errorf("%s: %v", p, err)
		return
	}
	if fi.Mode().Perm() != perm {
		t.Errorf("%s: mode %v, want %v", p, fi.Mode(), perm)
	}
}

// checkGone fails the test while p exists.
func checkGone(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v, want it removed", p, err)
	}
}

func TestLockRunDir(t *testing.T) {
	unlock, err := lockRunDir(context.Background(), "lock-test")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := lockRunDir(ctx, "lock-test"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second lock of a held run directory: %v, want a deadline error", err)
	}
	other, err := lockRunDir(context.Background(), "lock-test-other")
	if err != nil {
		t.Fatalf("another run directory: %v", err)
	}
	other()
	got := make(chan struct{})
	go func() {
		u, err := lockRunDir(context.Background(), "lock-test")
		if err == nil {
			u()
		}
		close(got)
	}()
	unlock()
	unlock() // a second call releases nothing more
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("a waiter did not get the released lock")
	}
	checkUnlocked(t, "lock-test")
}

func TestReserveListen(t *testing.T) {
	c1, c2 := new(ssh.Client), new(ssh.Client) // only their addresses matter
	release, ok := reserveListen(c1, "/h/.phroura/run/phroura.sock")
	if !ok {
		t.Fatal("first reservation refused")
	}
	if _, ok := reserveListen(c1, "/h/.phroura/run/phroura.sock"); ok {
		t.Error("second reservation of a socket on one client accepted")
	}
	r2, ok := reserveListen(c2, "/h/.phroura/run/phroura.sock")
	if !ok {
		t.Error("the same socket on another client refused")
	} else {
		r2()
	}
	r3, ok := reserveListen(c1, "/h/other/phroura.sock")
	if !ok {
		t.Error("another socket on one client refused")
	} else {
		r3()
	}
	release()
	release() // a second call frees nothing more
	r4, ok := reserveListen(c1, "/h/.phroura/run/phroura.sock")
	if !ok {
		t.Fatal("reservation refused after release")
	}
	r4()
}

func TestClaimRunDir(t *testing.T) {
	home := testHome(t)
	sc := sftpClient(t, home)
	p := testPaths(t, sc, ".phroura-claim/run")
	if p.home != home || p.runDir != path.Join(home, ".phroura-claim/run") {
		t.Fatalf("paths %+v under home %s", p, home)
	}
	// What an earlier connection left: a token and a socket nobody serves.
	if err := os.MkdirAll(p.runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.token, []byte(mustToken(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	makeStaleSocket(t, p.socket)

	tok := mustToken(t)
	listened := false
	l, err := claimRunDir(context.Background(), sc, p, tok, func() (net.Listener, error) {
		listened = true
		if _, err := os.Lstat(p.socket); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the stale socket is still there when listening: %v", err)
		}
		if readToken(t, p.runDir) != tok {
			t.Error("listening before the new token is in place")
		}
		return listenUnixAt(p.socket)()
	})
	if err != nil {
		t.Fatalf("claimRunDir: %v", err)
	}
	defer l.Close()
	if !listened {
		t.Fatal("claimRunDir did not listen")
	}
	checkPerm(t, path.Dir(p.runDir), 0o700)
	checkPerm(t, p.runDir, 0o700)
	checkPerm(t, p.token, 0o600)
	entries, err := os.ReadDir(p.runDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("temporary file %s left behind", e.Name())
		}
	}
	checkUnlocked(t, p.lockKey())
}

func TestClaimRunDirListenFails(t *testing.T) {
	home := testHome(t)
	sc := sftpClient(t, home)
	p := testPaths(t, sc, ".phroura-listen/run")
	refused := errors.New("refused")
	_, err := claimRunDir(context.Background(), sc, p, mustToken(t), func() (net.Listener, error) {
		return nil, refused
	})
	if !errors.Is(err, refused) {
		t.Fatalf("claimRunDir: %v, want the listen error", err)
	}
	checkGone(t, p.token)
	checkUnlocked(t, p.lockKey())
}

func TestClaimRunDirWaitsForLock(t *testing.T) {
	home := testHome(t)
	sc := sftpClient(t, home)
	p := testPaths(t, sc, ".phroura-wait/run")
	holdLock(t, p.lockKey())
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := claimRunDir(ctx, sc, p, mustToken(t), func() (net.Listener, error) {
		t.Error("listened without the lock")
		return nil, errors.New("unexpected")
	})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "channel A is unavailable") {
		t.Fatalf("claimRunDir under a held lock: %v", err)
	}
	checkGone(t, p.token)
}

func TestReleaseRunDir(t *testing.T) {
	home := testHome(t)
	sc := sftpClient(t, home)
	claim := func(t *testing.T, p serverPaths, tok string) {
		t.Helper()
		l, err := claimRunDir(context.Background(), sc, p, tok, listenUnixAt(p.socket))
		if err != nil {
			t.Fatalf("claimRunDir: %v", err)
		}
		l.Close() // the file stays, as sshd leaves it
	}

	t.Run("ours", func(t *testing.T) {
		p := testPaths(t, sc, ".phroura-release/ours")
		tok := mustToken(t)
		claim(t, p, tok)
		if err := releaseRunDir(context.Background(), sc, p, tok); err != nil {
			t.Fatalf("releaseRunDir: %v", err)
		}
		checkGone(t, p.socket)
		checkGone(t, p.token)
		checkUnlocked(t, p.lockKey())
	})

	t.Run("newer channel's", func(t *testing.T) {
		// A newer channel claimed the run directory after this one.
		p := testPaths(t, sc, ".phroura-release/newer")
		tokOld, tokNew := mustToken(t), mustToken(t)
		claim(t, p, tokOld)
		claim(t, p, tokNew)
		if err := releaseRunDir(context.Background(), sc, p, tokOld); err != nil {
			t.Fatalf("releaseRunDir: %v", err)
		}
		if readToken(t, p.runDir) != tokNew {
			t.Error("the older channel's cleanup changed the newer channel's token")
		}
		if _, err := os.Lstat(p.socket); err != nil {
			t.Errorf("the older channel's cleanup removed the newer channel's socket: %v", err)
		}
	})

	t.Run("lock held", func(t *testing.T) {
		p := testPaths(t, sc, ".phroura-release/held")
		tok := mustToken(t)
		claim(t, p, tok)
		holdLock(t, p.lockKey())
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		if err := releaseRunDir(ctx, sc, p, tok); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("releaseRunDir under a held lock: %v", err)
		}
		if _, err := os.Lstat(p.token); err != nil {
			t.Errorf("token removed without the lock: %v", err)
		}
		if _, err := os.Lstat(p.socket); err != nil {
			t.Errorf("socket removed without the lock: %v", err)
		}
	})
}

// TestReleaseRacesNewerClaim is the interleaving where an older channel's
// cleanup has found its own token when a newer channel, on another SSH
// connection, sets up for the same RunDir: the newer setup must wait for
// the removal, and then own working files.
func TestReleaseRacesNewerClaim(t *testing.T) {
	home := testHome(t)
	scOld, scNew := sftpClient(t, home), sftpClient(t, home)
	p := testPaths(t, scOld, ".phroura-race/run")
	tokOld, tokNew := mustToken(t), mustToken(t)
	lOld, err := claimRunDir(context.Background(), scOld, p, tokOld, listenUnixAt(p.socket))
	if err != nil {
		t.Fatalf("older claim: %v", err)
	}
	lOld.Close() // Close stops listening before it cleans up

	var (
		lNew   net.Listener
		newErr error
	)
	newDone := make(chan struct{})
	var started atomic.Bool // the hook runs once, in the older cleanup
	testHookOwned = func() {
		if !started.CompareAndSwap(false, true) {
			return
		}
		go func() {
			defer close(newDone)
			lNew, newErr = claimRunDir(context.Background(), scNew, p, tokNew, listenUnixAt(p.socket))
		}()
		select {
		case <-newDone:
			t.Error("the newer channel set up while the older cleanup was between its check and its removal")
		case <-time.After(300 * time.Millisecond):
		}
	}
	t.Cleanup(func() {
		if started.Load() {
			select {
			case <-newDone:
			case <-time.After(5 * time.Second):
			}
		}
		testHookOwned = nil
	})

	if err := releaseRunDir(context.Background(), scOld, p, tokOld); err != nil {
		t.Fatalf("older release: %v", err)
	}
	if !started.Load() {
		t.Fatal("the older cleanup did not find its token")
	}
	select {
	case <-newDone:
	case <-time.After(5 * time.Second):
		t.Fatal("the newer claim did not finish")
	}
	if newErr != nil {
		t.Fatalf("newer claim: %v", newErr)
	}
	defer lNew.Close()
	if readToken(t, p.runDir) != tokNew {
		t.Fatal("the token file does not hold the newer channel's token")
	}
	c, err := net.DialTimeout("unix", p.socket, time.Second)
	if err != nil {
		t.Fatalf("the newer channel's socket: %v", err)
	}
	c.Close()
	checkUnlocked(t, p.lockKey())
}

// TestRunDirLockIsPerServer checks that the run directory's lock is the
// server's (ADR-0088): one server's channel A held up in its setup leaves
// another's of the same run directory to go on.
func TestRunDirLockIsPerServer(t *testing.T) {
	a := serverPaths{server: "dev@10.0.0.1:22", rel: ".phroura/run"}
	b := serverPaths{server: "dev@10.0.0.2:22", rel: ".phroura/run"}
	holdLock(t, a.lockKey())
	checkUnlocked(t, b.lockKey())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := lockRunDir(ctx, serverPaths{server: a.server, rel: a.rel}.lockKey()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the same server's lock was not held: %v", err)
	}
}
