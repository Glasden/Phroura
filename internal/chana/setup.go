package chana

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path" // server paths are POSIX (AGENTS.md invariant 1)
	"strings"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"phroura/internal/proto"
)

// serverPaths are the paths of channel A on the server.
type serverPaths struct {
	rel string // the run directory relative to home; keys its lock
	// server is Options.Server, which keys the lock with rel: another
	// server's channel A is set up apart (ADR-0088).
	server string
	home   string
	runDir string
	socket string
	token  string
}

// runDirOf returns rel cleaned, proto.RunDir when it is "". It must name a
// directory inside the home directory.
func runDirOf(rel string) (string, error) {
	if rel == "" {
		rel = proto.RunDir
	}
	clean := path.Clean(rel)
	if path.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("channel A setup: RunDir %q is not a directory inside the home directory", rel)
	}
	return clean, nil
}

// newToken returns 32 random bytes in base64url (§5.1).
func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// serverPathsOf returns channel A's paths for the run directory rel, which
// runDirOf cleaned, under the home directory that sc reports.
func serverPathsOf(sc *sftp.Client, rel string) (serverPaths, error) {
	home, err := sc.RealPath(".") // ListenUnix does not expand ~
	if err != nil {
		return serverPaths{}, fmt.Errorf("home directory: %w", err)
	}
	p := serverPaths{rel: rel, home: home, runDir: path.Join(home, rel)}
	p.socket = path.Join(p.runDir, proto.SocketName)
	p.token = path.Join(p.runDir, proto.TokenName)
	return p, nil
}

// Run directory locks. In this process, setting up a channel A (from
// writing its token to binding its socket) and cleaning one up (from reading
// the token file to removing the socket and the token) take turns per run
// directory. Without them, an older channel's cleanup that has just found
// its own token could remove the socket and the token that a newer channel,
// on another SSH connection, made in the meantime: a reconnect that replaces
// a connection that is still up. The lock is keyed by the RunDir, not by the
// server, so channels to two servers with the same RunDir also take turns;
// each turn is a few SFTP round trips. Another process (a second terminal on
// the same server) is not covered; the token check only narrows that window.
var (
	runDirLocksMu sync.Mutex
	runDirLocks   = map[string]chan struct{}{} // RunDir -> a one-slot semaphore
)

// lockKey is the key of p's lock in runDirLocks: its run directory on its
// server. A connection's cleanup and the next one's setup, whatever
// address each reached, share it.
func (p serverPaths) lockKey() string { return p.server + "\x00" + p.rel }

// lockRunDir takes the lock of the run directory rel, waiting until ctx ends
// at most, and returns the function that releases it.
func lockRunDir(ctx context.Context, rel string) (unlock func(), err error) {
	runDirLocksMu.Lock()
	sem := runDirLocks[rel]
	if sem == nil {
		sem = make(chan struct{}, 1)
		runDirLocks[rel] = sem
	}
	runDirLocksMu.Unlock()
	select {
	case sem <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-sem }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Sockets listened on, per SSH client. x/crypto/ssh tells forwards apart by
// their address only: a second ListenUnix on the same path through the same
// client gets no connections (they go to the first listener), and closing it
// ends the first listener's Accept instead of its own, so its channel's Close
// would wait forever. Start hence refuses a second live channel A
// for one socket on one client.
var (
	listensMu sync.Mutex
	listens   = map[listenKey]struct{}{}
)

type listenKey struct {
	client *ssh.Client
	socket string
}

// reserveListen marks socket as listened on through client and returns the
// function that unmarks it; ok is false when it already is marked.
func reserveListen(client *ssh.Client, socket string) (release func(), ok bool) {
	k := listenKey{client, socket}
	listensMu.Lock()
	defer listensMu.Unlock()
	if _, taken := listens[k]; taken {
		return nil, false
	}
	listens[k] = struct{}{}
	var once sync.Once
	return func() {
		once.Do(func() {
			listensMu.Lock()
			delete(listens, k)
			listensMu.Unlock()
		})
	}, true
}

// claimRunDir sets up channel A's files in p for token and then listens on
// its socket with listen, holding the run directory's lock throughout (see
// runDirLocks): it makes the run directory (0700), writes the token (0600)
// and removes a stale socket. After a failure it removes the token again,
// while it is still token. The lock wait ends with ctx.
func claimRunDir(ctx context.Context, sc *sftp.Client, p serverPaths, token string, listen func() (net.Listener, error)) (net.Listener, error) {
	unlock, err := lockRunDir(ctx, p.lockKey())
	if err != nil {
		return nil, fmt.Errorf("channel A is unavailable: another channel A for %s is still being set up or cleaned up: %w", p.runDir, err)
	}
	defer unlock()
	if err := makeRunDir(sc, p); err != nil {
		return nil, fmt.Errorf("channel A setup: %w", err)
	}
	if err := writeToken(sc, p, token); err != nil {
		return nil, fmt.Errorf("channel A setup: token: %w", err)
	}
	// sshd's default StreamLocalBindUnlink no fails to bind over a socket
	// file left by an earlier connection.
	var l net.Listener
	err = sc.Remove(p.socket)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("channel A setup: remove stale socket: %w", err)
	} else {
		l, err = listen()
	}
	if err != nil {
		if rmErr := removeIfOurs(sc, p, token); rmErr != nil {
			err = fmt.Errorf("%w (removing the token failed too: %v)", err, rmErr)
		}
		return nil, err
	}
	return l, nil
}

// makeRunDir makes the run directory and its parents, and makes it and its
// parent (unless that is the home directory) 0700 (§2).
func makeRunDir(sc *sftp.Client, p serverPaths) error {
	if err := sc.MkdirAll(p.runDir); err != nil {
		return fmt.Errorf("make %s: %w", p.runDir, err)
	}
	fi, err := sc.Lstat(p.runDir)
	if err != nil {
		return fmt.Errorf("stat %s: %w", p.runDir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", p.runDir)
	}
	if parent := path.Dir(p.runDir); parent != p.home {
		if err := sc.Chmod(parent, 0o700); err != nil {
			return fmt.Errorf("chmod %s: %w", parent, err)
		}
	}
	if err := sc.Chmod(p.runDir, 0o700); err != nil {
		return fmt.Errorf("chmod %s: %w", p.runDir, err)
	}
	return nil
}

// writeToken replaces the token file atomically: it writes a new file,
// made 0600 before the token goes in, and renames it over the old one.
func writeToken(sc *sftp.Client, p serverPaths, token string) error {
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path.Join(p.runDir, proto.TokenName+".tmp-"+hex.EncodeToString(suffix))
	f, err := sc.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return fmt.Errorf("create %s: %w", tmp, err)
	}
	done := false
	defer func() {
		if !done {
			sc.Remove(tmp)
		}
	}()
	if err := sc.Chmod(tmp, 0o600); err != nil {
		f.Close()
		return fmt.Errorf("chmod %s: %w", tmp, err)
	}
	if _, err := f.Write([]byte(token)); err != nil {
		f.Close()
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp, err)
	}
	if err := sc.PosixRename(tmp, p.token); err != nil {
		// A server without posix-rename@openssh.com: plain rename fails
		// when the target exists.
		if err := sc.Remove(p.token); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", p.token, err)
		}
		if err := sc.Rename(tmp, p.token); err != nil {
			return fmt.Errorf("rename %s: %w", tmp, err)
		}
	}
	done = true
	return nil
}

// removeOurs is releaseRunDir over a new SFTP session on client, which it
// closes when done.
func removeOurs(ctx context.Context, client *ssh.Client, p serverPaths, token string) error {
	sc, err := sftp.NewClient(client)
	if err != nil {
		return fmt.Errorf("sftp: %w", err)
	}
	defer sc.Close()
	return releaseRunDir(ctx, sc, p, token)
}

// releaseRunDir removes the socket and the token from the server while the
// token file still holds token (otherwise a newer channel A owns both),
// holding the run directory's lock (see runDirLocks). It gives up, removing
// nothing, when ctx ends before it gets the lock.
func releaseRunDir(ctx context.Context, sc *sftp.Client, p serverPaths, token string) error {
	unlock, err := lockRunDir(ctx, p.lockKey())
	if err != nil {
		return fmt.Errorf("wait for %s: %w", p.runDir, err)
	}
	defer unlock()
	return removeIfOurs(sc, p, token)
}

// testHookOwned, when a test sets it, runs in removeIfOurs after the token
// file was found to hold the channel's token and before anything is removed.
var testHookOwned func()

// removeIfOurs removes the socket and the token while the token file holds
// token. The caller holds the run directory's lock.
func removeIfOurs(sc *sftp.Client, p serverPaths, token string) error {
	f, err := sc.Open(p.token)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", p.token, err)
	}
	got, err := io.ReadAll(io.LimitReader(f, 1024))
	f.Close()
	if err != nil {
		return fmt.Errorf("read %s: %w", p.token, err)
	}
	if subtle.ConstantTimeCompare(got, []byte(token)) != 1 {
		return nil
	}
	if testHookOwned != nil {
		testHookOwned()
	}
	if err := sc.Remove(p.socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", p.socket, err)
	}
	if err := sc.Remove(p.token); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", p.token, err)
	}
	return nil
}
