package fsx

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"
)

// WriteFile writes data to the server file p, replacing a file there: it
// writes a temporary file beside it, then renames it over p, so that a
// reader never sees a partial file. p must be absolute with a nonempty base
// name other than "." or "..". Its parent must already be a directory.
// A directory at p is rejected; a symlink at p is replaced, not followed.
// Both the temporary file and the resulting file have mode 0600.
// If POSIX rename is unsupported, removing p before renaming leaves a brief
// window with no file at p. Any failure or cancellation removes the temporary
// file using a fresh session and an independent, bounded context.
func (c *Client) WriteFile(ctx context.Context, p string, data []byte) error {
	_, name := path.Split(p)
	if !path.IsAbs(p) || name == "" || name == "." || name == ".." || strings.ContainsRune(p, '\x00') {
		return safeError(fs.ErrInvalid)
	}
	p = path.Clean(p)
	s, err := c.acquire(ctx)
	if err != nil {
		return safeError(err)
	}
	defer c.release(s)
	// Finish our I/O before cleanup, including an OPEN interrupted by cancellation.
	stop := context.AfterFunc(ctx, func() {
		c.mu.Lock()
		c.retireLocked(s)
		c.mu.Unlock()
	})
	defer stop()
	var tmp string
	var opened bool
	err = func() error {
		dir := path.Dir(p)
		fi, err := s.sc.Stat(dir)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return ErrNotDir
		}
		if err := writeTarget(s.sc, p); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		tmp = path.Join(dir, ".phroura.tmp-"+rand.Text())
		remote, err := s.sc.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err != nil {
			if uploadConflict(s.sc, tmp, err) || !uploadOpenMayHaveCreated(ctx, err) {
				tmp = "" // A conflict or explicitly denied OPEN created nothing.
			}
			return err
		}
		opened = true
		if _, err := copyUpload(ctx, remote, func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(data)), nil
		}, 0, nil); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		err = s.sc.PosixRename(tmp, p)
		var status *sftp.StatusError
		if !errors.As(err, &status) || status.FxCode() != sftp.ErrSSHFxOpUnsupported {
			return err
		}
		// Check again: Remove can also remove an empty directory.
		if err := writeTarget(s.sc, p); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.sc.Remove(p); err != nil && safeError(err) != ErrNotFound {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return s.sc.Rename(tmp, p)
	}()
	c.mu.Lock()
	// A rename that succeeded wrote the file, whatever ended after it.
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	} else if err != nil && c.current != s {
		err = ErrClosed
	}
	if errors.Is(safeError(err), ErrClosed) || ctx.Err() != nil {
		c.retireLocked(s)
	}
	c.mu.Unlock()
	if err != nil && tmp != "" {
		c.cleanupUpload(nil, tmp, !opened)
	}
	return safeError(err)
}

func writeTarget(sc *sftp.Client, p string) error {
	fi, err := sc.Lstat(p)
	if safeError(err) == ErrNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return ErrNotRegular
	}
	return nil
}
