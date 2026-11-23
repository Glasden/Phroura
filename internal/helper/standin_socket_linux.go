package helper

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"syscall"

	"phroura/internal/proto"
)

func (c *cli) standinRunDir(create bool) (*statuslineCache, error) {
	base, err := c.launchDir(create)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	run, err := privateDir(int(base.Fd()), "run", base.uid, create)
	if err != nil {
		return nil, err
	}
	return &statuslineCache{File: run, uid: base.uid}, nil
}

func (c *cli) publishedChannelToken(name string) string {
	dir, err := c.standinRunDir(false)
	if err != nil {
		return ""
	}
	defer dir.Close()
	f, err := dir.open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTokenFile+1))
	if err != nil || len(b) > maxTokenFile {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (c *cli) openStandinSocket(socketName, tokenName string) (*standinSocket, error) {
	return c.publishStandinSocket(socketName, tokenName, nil)
}

// publishStandinSocket returns nil without changing the published files
// when the optional peer check succeeds under the publication lock.
func (c *cli) publishStandinSocket(socketName, tokenName string, peerCurrent func() bool) (*standinSocket, error) {
	home, err := c.env.homeDir()
	if err != nil {
		return nil, err
	}
	dir, err := c.standinRunDir(true)
	if err != nil {
		return nil, err
	}
	release := true
	defer func() {
		if release {
			dir.Close()
		}
	}()
	// Competing serve processes serialize publishing and cleanup on the same run directory.
	if err := (&launchDirectory{File: dir.File}).lock(); err != nil {
		return nil, err
	}
	defer syscall.Flock(int(dir.Fd()), syscall.LOCK_UN)
	name := path.Join(fdPath(dir.File), socketName)
	old, err := os.Lstat(name)
	if err == nil {
		if old.Mode()&os.ModeSocket == 0 || !processOwnedBy(old, c.env) {
			return nil, os.ErrPermission
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if old != nil && peerCurrent != nil && peerCurrent() {
		return nil, nil
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	if err := writeStandinFile(dir.File, tokenName, []byte(token)); err != nil {
		return nil, err
	}
	defer func() {
		if release {
			_ = syscall.Unlinkat(int(dir.Fd()), tokenName)
		}
	}()
	if old != nil {
		if err := syscall.Unlinkat(int(dir.Fd()), socketName); err != nil {
			return nil, err
		}
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// net.UnixListener's default unlink would otherwise delete a successor's entry.
	listener.SetUnlinkOnClose(false)
	defer func() {
		if release {
			listener.Close()
			_ = syscall.Unlinkat(int(dir.Fd()), socketName)
		}
	}()
	if err := os.Chmod(name, 0600); err != nil {
		return nil, err
	}
	info, err := os.Lstat(name)
	if err != nil || info.Mode() != os.ModeSocket|0600 || !processOwnedBy(info, c.env) {
		return nil, os.ErrPermission
	}
	socket := &standinSocket{listener: listener, name: path.Join(home, proto.RunDir, socketName), tokenName: tokenName, info: info, dir: dir.File, token: token}
	if !socket.current() {
		return nil, errors.New("stand-in directory changed")
	}
	release = false
	return socket, nil
}

func (sock *standinSocket) close() {
	sock.listener.Close()
	defer sock.dir.Close()
	if err := (&launchDirectory{File: sock.dir}).lock(); err != nil {
		return
	}
	if sock.current() {
		_ = syscall.Unlinkat(int(sock.dir.Fd()), path.Base(sock.name))
		_ = syscall.Unlinkat(int(sock.dir.Fd()), sock.tokenName)
	}
}

func (c *cli) standinClaim(id string) (*spawnClaim, error) {
	if !proto.ValidRequestID(id) {
		return nil, errors.New("invalid spawn claim identity")
	}
	dir, err := c.openSpawnClaims()
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if _, err := os.Lstat(path.Join(fdPath(dir.File), id)); os.IsNotExist(err) {
		return nil, nil
	}
	if claim := readSpawnClaim(dir, id); claim != nil {
		return claim, nil
	}
	return nil, errors.New("spawn claim is unreadable")
}
