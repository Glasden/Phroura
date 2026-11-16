package fsx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/pkg/sftp"
)

type SaveOptions struct {
	// Expect is the SHA-256 of the content the caller last read or wrote.
	// A mismatch returns ErrChanged without writing; absence is ErrNotFound.
	// nil overwrites the current regular file, creating it when absent.
	Expect *[sha256.Size]byte
	// Max bounds comparison reads and must be positive when Expect is set.
	// Files larger than Max return ErrChanged without being read.
	Max int64
}

// SaveFile writes data over the regular file at p, in place, following symlinks
// and retaining the existing inode and permissions. p follows entryPath's rules.
// New files request 0666, narrowed by the server's umask. There is a small window
// between comparing Expect and opening for writing. Errors after a successful
// write OPEN match ErrPartial: the file may be truncated or partly written.
// A lost OPEN response also matches ErrPartial if creation/truncation is uncertain.
// After writing and closing successfully, a failed final stat returns
// Info{Size: -1}, nil: the save succeeded but its new state is unknown.
func (c *Client) SaveFile(ctx context.Context, p string, data []byte, o SaveOptions) (Info, error) {
	p, err := entryPath(p)
	if err != nil || (o.Expect != nil && o.Max <= 0) {
		return Info{}, safeError(fs.ErrInvalid)
	}
	s, err := c.acquire(ctx)
	if err != nil {
		return Info{}, safeError(err)
	}
	defer c.release(s)
	stop := context.AfterFunc(ctx, func() {
		c.mu.Lock()
		c.retireLocked(s)
		c.mu.Unlock()
	})
	defer stop()
	opened := false
	info := Info{Size: -1}
	var statErr error
	err = func() error {
		if o.Expect != nil {
			if err := compareSave(s.sc, p, o); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		remote, mayWrite, err := openSave(ctx, s.sc, p, o.Expect == nil)
		opened = mayWrite
		if err != nil {
			return err
		}
		defer remote.Close()
		fi, err := remote.Stat()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return &NotRegularError{Kind: kind(fi.Mode())}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Write advances the offset and writes all chunks (pkg/sftp may send
		// them concurrently). O_TRUNC ensures no old suffix survives.
		n, err := remote.Write(data)
		if err != nil {
			return err
		}
		if n != len(data) {
			return io.ErrShortWrite
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := remote.Close(); err != nil {
			return err
		}
		fi, statErr = s.sc.Lstat(p)
		if statErr == nil {
			candidate := linkInfo(s, fileInfo(p, fi))
			if errors.Is(candidate.TargetErr, ErrClosed) || ctx.Err() != nil {
				statErr = ErrClosed
			} else {
				info = candidate
			}
		}
		return nil
	}()
	c.mu.Lock()
	// Once CLOSE succeeded, later cancellation/stat failure cannot undo saving.
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	} else if err != nil && c.current != s {
		err = ErrClosed
	}
	if errors.Is(safeError(err), ErrClosed) || errors.Is(safeError(statErr), ErrClosed) || ctx.Err() != nil {
		c.retireLocked(s)
	}
	c.mu.Unlock()
	if err != nil {
		if opened {
			err = fmt.Errorf("%w: %w", ErrPartial, safeError(err))
		}
		return Info{}, safeError(err)
	}
	return info, nil
}

func openSave(ctx context.Context, sc *sftp.Client, p string, create bool) (*sftp.File, bool, error) {
	fi, err := sc.Stat(p)
	if err == nil {
		if !fi.Mode().IsRegular() {
			return nil, false, &NotRegularError{Kind: kind(fi.Mode())}
		}
		// As in ReadFile, a replacement FIFO can block OPEN; cancellation
		// retires the SFTP session, and the handle is checked before writing.
		remote, err := sc.OpenFile(p, os.O_WRONLY|os.O_TRUNC)
		return remote, err == nil || uploadOpenMayHaveCreated(ctx, err), err
	}
	if !create || safeError(err) != ErrNotFound {
		return nil, false, err
	}
	remote, err := sc.OpenFile(umaskCreation+p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil && uploadConflict(sc, p, err) {
		// Another actor created it first. Retry the existing-file path once.
		return openSave(ctx, sc, p, false)
	}
	return remote, err == nil || uploadOpenMayHaveCreated(ctx, err), err
}

func compareSave(sc *sftp.Client, p string, o SaveOptions) error {
	fi, err := sc.Stat(p)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return &NotRegularError{Kind: kind(fi.Mode())}
	}
	if fi.Size() > o.Max {
		return ErrChanged
	}
	remote, err := sc.Open(p)
	if err != nil {
		return err
	}
	defer remote.Close()
	fi, err = remote.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return &NotRegularError{Kind: kind(fi.Mode())}
	}
	if fi.Size() > o.Max {
		return ErrChanged
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(remote, o.Max))
	if err != nil {
		return err
	}
	if n == o.Max {
		var probe [1]byte
		n, err := remote.Read(probe[:])
		if err != nil && err != io.EOF {
			return err
		}
		if n != 0 {
			return ErrChanged
		}
	}
	if err := remote.Close(); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), o.Expect[:]) {
		return ErrChanged
	}
	return nil
}
