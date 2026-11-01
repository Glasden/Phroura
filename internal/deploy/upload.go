package deploy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"

	"glaterm/internal/proto"
	"glaterm/internal/version"
)

const (
	tempPrefix = ".glaterm.tmp-"
	oldPrefix  = ".glaterm.old-"
)

func upload(ctx context.Context, sc *sftp.Client, home, dir string, build []byte, arch string, o Options, touch func()) error {
	err := sc.MkdirAll(dir)
	touch()
	if err != nil {
		return err
	}
	if parent := path.Dir(dir); parent != home {
		err := sc.Chmod(parent, 0o700)
		touch()
		if err != nil {
			return err
		}
	}
	return writeAtomic(sc, dir, proto.HelperName, 0o755, func(f *sftp.File, fi os.FileInfo) error {
		if err := cleanStale(sc, dir, fi.Name(), fi.ModTime(), o.Logf, touch); err != nil {
			return err
		}
		return transfer(ctx, f, build, arch, o.Progress, touch)
	}, touch)
}

func cleanStale(sc *sftp.Client, dir, own string, now time.Time, logf func(string, ...any), touch func()) error {
	entries, err := sc.ReadDir(dir)
	touch()
	if err != nil {
		return err
	}
	for _, fi := range entries {
		if fi.Name() != own && fi.Mode().IsRegular() &&
			(strings.HasPrefix(fi.Name(), tempPrefix) || strings.HasPrefix(fi.Name(), oldPrefix)) &&
			staleTime(fi).Before(now.Add(-time.Hour)) {
			err := sc.Remove(path.Join(dir, fi.Name()))
			touch()
			if err != nil && logf != nil {
				logf("helper stale temporary file cleanup failed (%T)", err)
			}
		}
	}
	return nil
}

// A rename preserves the old inode's mtime, so backup age comes from its
// name. Legacy or malformed names fall back to the inode's modification time.
func staleTime(fi os.FileInfo) time.Time {
	if rest, ok := strings.CutPrefix(fi.Name(), oldPrefix); ok {
		if split := strings.LastIndexByte(rest, '-'); split > 0 {
			stamp, suffix := rest[:split], rest[split+1:]
			_, hexErr := hex.DecodeString(suffix)
			seconds, err := strconv.ParseInt(stamp, 10, 64)
			if err == nil && hexErr == nil && len(suffix) == 16 {
				return time.Unix(seconds, 0)
			}
		}
	}
	return fi.ModTime()
}

func randomName(dir, prefix string) (string, error) {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", err
	}
	return path.Join(dir, prefix+hex.EncodeToString(suffix[:])), nil
}

func writeAtomic(sc *sftp.Client, dir, name string, mode os.FileMode, write func(*sftp.File, os.FileInfo) error, touch func()) error {
	tmp, err := randomName(dir, tempPrefix)
	if err != nil {
		return err
	}
	f, err := sc.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	touch()
	if err != nil {
		return err
	}
	defer func() { sc.Remove(tmp); touch() }()
	// Capture the server clock before uploading changes this inode's mtime.
	fi, err := f.Stat()
	touch()
	if err == nil {
		err = write(f, fi)
	}
	closeErr := f.Close()
	touch()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	err = sc.Chmod(tmp, mode)
	touch()
	if err != nil {
		return err
	}
	return replace(sc, tmp, path.Join(dir, name), fi.ModTime(), touch)
}

func replace(sc *sftp.Client, tmp, target string, serverNow time.Time, touch func()) error {
	if _, ok := sc.HasExtension("posix-rename@openssh.com"); ok {
		err := sc.PosixRename(tmp, target)
		touch()
		return err
	}
	fi, err := sc.Lstat(target)
	touch()
	if errors.Is(err, fs.ErrNotExist) {
		err = sc.Rename(tmp, target)
		touch()
		return err
	}
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return errors.New("helper target is a directory")
	}
	old, err := randomName(path.Dir(target), oldPrefix+strconv.FormatInt(serverNow.Unix(), 10)+"-")
	if err != nil {
		return err
	}
	err = sc.Rename(target, old)
	touch()
	if err != nil {
		return err
	}
	err = sc.Rename(tmp, target)
	touch()
	if err != nil {
		// Keep the original failure even if restoring the backup also fails.
		_ = sc.Rename(old, target)
		touch()
		return err
	}
	// The new helper is in place: a backup that stays behind goes with a
	// later deployment's cleanup, an hour on, and fails nothing now.
	_ = sc.Remove(old)
	touch()
	return nil
}

const (
	uploadWorkers   = 64
	uploadChunkSize = 32 << 10 // At most pkg/sftp's default maxPacket.
)

// writeChunks counts only successful replies. All workers finish before the
// caller can close the file; pkg/sftp WriteAt is safe with other WriteAt calls,
// but not with Close. The mutex also stops new work after the first error.
func writeChunks(ctx context.Context, f io.WriterAt, build []byte, confirmed *atomic.Int64) error {
	var mu sync.Mutex
	var next int
	var firstErr error
	var workers sync.WaitGroup
	for i := 0; i < min(uploadWorkers, (len(build)+uploadChunkSize-1)/uploadChunkSize); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				mu.Lock()
				if firstErr != nil || ctx.Err() != nil || next >= len(build) {
					mu.Unlock()
					return
				}
				off := next
				end := min(off+uploadChunkSize, len(build))
				next = end
				mu.Unlock()
				n, err := f.WriteAt(build[off:end], int64(off))
				if err == nil && n != end-off {
					err = io.ErrShortWrite
				}
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					return
				}
				confirmed.Add(int64(n))
			}
		}()
	}
	workers.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// Progress callbacks stay on Ensure's goroutine. Sampling acknowledged bytes
// keeps both progress and the idle watchdog independent of queued requests.
func transfer(ctx context.Context, f *sftp.File, build []byte, arch string, progress func(Progress), touch func()) error {
	total := int64(len(build))
	report := func(sent int64) {
		if progress != nil {
			progress(Progress{Arch: arch, Version: version.Version, Sent: sent, Total: total})
		}
	}
	report(0)
	var confirmed atomic.Int64
	done := make(chan error, 1)
	go func() { done <- writeChunks(ctx, f, build, &confirmed) }()
	ticker := time.NewTicker(min(100*time.Millisecond, idleTimeout/4))
	defer ticker.Stop()
	var lastSent int64
	advance := func() {
		sent := confirmed.Load()
		if sent > lastSent {
			touch()
			lastSent = sent
			if sent < total {
				report(sent)
			}
		}
	}
	for {
		select {
		case err := <-done:
			advance()
			if err == nil {
				report(total)
			}
			return err
		case <-ticker.C:
			advance()
		case <-ctx.Done():
			// Ensure's cancellation closes SFTP to unblock WriteAt. Join every
			// worker before writeAtomic closes the file or removes its temporary.
			<-done
			return ctx.Err()
		}
	}
}
