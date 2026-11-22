package helper

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
	"time"

	"phroura/internal/proto"
)

// spawnClaimAge is how old a claim file gets before the stand-in clears it
// (protocol §5.8).
const spawnClaimAge = time.Hour

// openSpawnClaims opens ~/.phroura/run/claims, made 0700 when missing. Every
// directory on the way must be the user's own, 0700 and not a symlink.
func (c *cli) openSpawnClaims() (*statuslineCache, error) {
	home, err := c.env.homeDir()
	if err != nil {
		return nil, err
	}
	parent, err := openDirectory(home)
	if err != nil {
		return nil, err
	}
	uid := 0
	if c.env.Getuid != nil {
		uid = c.env.Getuid()
	}
	for _, name := range []string{".phroura", "run", "claims"} {
		child, err := privateDir(int(parent.Fd()), name, uid, true)
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = child
	}
	return &statuslineCache{File: parent, uid: uid}, nil
}

// claimSpawn claims the batch requestID names for by (spawnClaimPhone or
// spawnClaimDesktop), recording allow (§5.8). claimed is whether this
// call made the claim; when it did not, existing is what the other side
// recorded, nil when unreadable. An error means no claim could be made at
// all: the caller neither launches nor denies (fail closed).
func (c *cli) claimSpawn(requestID, by string, allow bool) (claimed bool, existing *spawnClaim, err error) {
	if !proto.ValidRequestID(requestID) || by != spawnClaimPhone && by != spawnClaimDesktop {
		return false, nil, errors.New("invalid claim")
	}
	dir, err := c.openSpawnClaims()
	if err != nil {
		return false, nil, err
	}
	defer dir.Close()
	fd, err := syscall.Openat(int(dir.Fd()), requestID, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if errors.Is(err, syscall.EEXIST) {
		return false, readSpawnClaim(dir, requestID), nil
	}
	if err != nil {
		return false, nil, err
	}
	claim := spawnClaim{By: by, Allow: allow, At: c.env.now().UTC().Format(time.RFC3339)}
	if err := writeSpawnClaim(os.NewFile(uintptr(fd), requestID), claim); err != nil {
		// Keep the exclusive file after a failure so neither side can claim again.
		return false, nil, err
	}
	return true, nil, nil
}

func writeSpawnClaim(f interface {
	io.WriteCloser
	Chmod(os.FileMode) error
}, claim spawnClaim) (err error) {
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	data, _ := json.Marshal(claim)
	line := append(data, '\n')
	n, err := f.Write(line)
	if err == nil && n != len(line) {
		return io.ErrShortWrite
	}
	return err
}

func readSpawnClaim(dir *statuslineCache, name string) *spawnClaim {
	f, err := dir.open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSpawnClaim+1))
	var record struct {
		By    string `json:"by"`
		Allow *bool  `json:"allow"`
		At    string `json:"at"`
	}
	if err != nil || len(b) == 0 || len(b) > maxSpawnClaim || b[len(b)-1] != '\n' ||
		json.Unmarshal(b, &record) != nil || record.Allow == nil ||
		record.By != spawnClaimPhone && record.By != spawnClaimDesktop {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, record.At); err != nil {
		return nil
	}
	return &spawnClaim{By: record.By, Allow: *record.Allow, At: record.At}
}

// cleanSpawnClaims removes the claim files older than spawnClaimAge.
func (c *cli) cleanSpawnClaims() {
	dir, err := c.openSpawnClaims()
	if err != nil {
		return
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return
	}
	cutoff := c.env.now().Add(-spawnClaimAge)
	for _, name := range names {
		if !proto.ValidRequestID(name) {
			continue
		}
		// O_PATH|O_NOFOLLOW: a symlink is opened as itself and skipped below.
		// (syscall.Fstatat does not exist on linux/amd64.)
		fd, err := syscall.Openat(int(dir.Fd()), name, fsOPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		var st syscall.Stat_t
		err = syscall.Fstat(fd, &st)
		syscall.Close(fd)
		if err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG {
			continue
		}
		if time.Unix(st.Mtim.Unix()).Before(cutoff) {
			_ = syscall.Unlinkat(int(dir.Fd()), name)
		}
	}
}
