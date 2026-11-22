package fsx

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

// UploadFile is one local file to upload.
type UploadFile struct {
	// Name is the file name wanted on the server: a base name, never a path.
	Name string
	// Open opens the local content. Upload closes what it returns.
	Open func() (io.ReadCloser, error)
}

// Uploaded is a file Upload created: its name on the server, which may
// carry a suffix, its absolute path and the bytes written.
type Uploaded struct {
	Name, Path string
	Size       int64
}

// Upload creates each of files in dir, in order, with mode 0600 and exclusive
// creation. dir must be an existing absolute directory and names must be base
// names. Conflicts try suffixes -1 through -1000 before the extension. Each
// written chunk calls progress with the file index and its cumulative bytes.
// Each candidate is checked with Lstat before exclusive OPEN; without conflicts,
// this adds one Lstat per file to the successful upload path.
// Any failure or cancellation removes all files this call created, including
// partial files, using a fresh session and an independent, bounded context.
func (c *Client) Upload(ctx context.Context, dir string, files []UploadFile, progress func(i int, done int64)) ([]Uploaded, error) {
	return c.upload(ctx, dir, files, progress, "")
}

// UploadInto is Upload for a folder of the user's own files, as the file
// browser's (ADR-0059): the files are created with the mode the server's
// umask leaves of 0666, as its other programs make theirs, not 0600.
func (c *Client) UploadInto(ctx context.Context, dir string, files []UploadFile, progress func(i int, done int64)) ([]Uploaded, error) {
	return c.upload(ctx, dir, files, progress, umaskCreation)
}

func (c *Client) upload(ctx context.Context, dir string, files []UploadFile, progress func(i int, done int64), mark string) ([]Uploaded, error) {
	dir, err := absolute(dir)
	if err != nil {
		return nil, safeError(err)
	}
	for _, file := range files {
		if file.Name == "" || file.Name == "." || file.Name == ".." || strings.ContainsAny(file.Name, "/\x00") {
			return nil, safeError(fs.ErrInvalid)
		}
	}
	s, err := c.acquire(ctx)
	if err != nil {
		return nil, safeError(err)
	}
	defer c.release(s)
	// Wait for our own I/O to finish so cleanup cannot race a late creation or
	// a progress callback. Retiring the session interrupts blocked SFTP calls.
	stop := context.AfterFunc(ctx, func() {
		c.mu.Lock()
		c.retireLocked(s)
		c.mu.Unlock()
	})
	defer stop()
	created := make([]Uploaded, 0, len(files))
	var possible string
	err = func() error {
		fi, err := s.sc.Stat(dir)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return ErrNotDir
		}
		for i, file := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			remote, name, err := createUpload(ctx, s.sc, dir, file.Name, mark)
			if err != nil {
				if name != "" {
					possible = path.Join(dir, name)
				}
				return err
			}
			created = append(created, Uploaded{Name: name, Path: path.Join(dir, name)})
			size, err := copyUpload(ctx, remote, file.Open, i, progress)
			created[len(created)-1].Size = size
			if err != nil {
				return err
			}
		}
		return nil
	}()
	c.mu.Lock()
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if c.current != s {
		err = ErrClosed
	}
	if errors.Is(safeError(err), ErrClosed) || ctx.Err() != nil {
		c.retireLocked(s)
	}
	c.mu.Unlock()
	if err != nil {
		c.cleanupUpload(created, possible, true)
		return nil, safeError(err)
	}
	return created, nil
}

// On an ambiguous OPEN failure, createUpload returns the candidate name only
// when preflight Lstat confirmed absence, so the caller can clean up a file
// whose HANDLE response may have been lost. Another actor can still create an
// empty file between Lstat and OPEN; cleanup cannot distinguish that file.
func createUpload(ctx context.Context, sc *sftp.Client, dir, name, mark string) (*sftp.File, string, error) {
	ext := path.Ext(name)
	if ext == name { // A lone leading dot belongs to the base name.
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	for suffix := 0; suffix <= 1000; suffix++ {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		candidate := name
		if suffix != 0 {
			candidate = base + "-" + strconv.Itoa(suffix) + ext
		}
		p := path.Join(dir, candidate)
		_, statErr := sc.Lstat(p)
		if statErr == nil {
			continue // Includes dangling symlinks; do not OPEN an occupied name.
		}
		absent := safeError(statErr) == ErrNotFound
		// mark is umaskCreation or nothing (upload_permissions.go).
		file, err := sc.OpenFile(mark+p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if err == nil {
			return file, candidate, nil
		}
		if !uploadConflict(sc, p, err) {
			if absent && uploadOpenMayHaveCreated(ctx, err) {
				return nil, candidate, err
			}
			return nil, "", err
		}
	}
	return nil, "", errIO
}

func uploadOpenMayHaveCreated(ctx context.Context, err error) bool {
	if ctx.Err() != nil || errors.Is(safeError(err), ErrClosed) {
		return true
	}
	// pkg/sftp normalizes these explicit STATUS refusals to stdlib errors.
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
		return false
	}
	var status *sftp.StatusError
	return !errors.As(err, &status)
}

func uploadConflict(sc *sftp.Client, p string, err error) bool {
	if errors.Is(err, fs.ErrExist) {
		return true
	}
	var status *sftp.StatusError
	if errors.As(err, &status) {
		switch status.Code {
		case 11: // SSH_FX_FILE_ALREADY_EXISTS
			return true
		case 4: // SFTP v3 (including OpenSSH) uses SSH_FX_FAILURE for EEXIST.
			_, statErr := sc.Lstat(p) // A dangling symlink also occupies the name.
			return statErr == nil
		}
	}
	return false
}

func copyUpload(ctx context.Context, remote *sftp.File, open func() (io.ReadCloser, error), i int, progress func(int, int64)) (done int64, err error) {
	defer func() {
		if closeErr := remote.Close(); err == nil {
			err = closeErr
		}
	}()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if open == nil {
		return 0, ErrLocalRead
	}
	local, openErr := open()
	if local != nil {
		closeLocal := sync.OnceValue(local.Close)
		// Closing the content lets readers such as a pipe wake on cancellation.
		stop := context.AfterFunc(ctx, func() { _ = closeLocal() })
		defer stop()
		defer func() {
			if closeErr := closeLocal(); closeErr != nil && err == nil {
				err = ErrLocalRead
			}
		}()
	}
	if openErr != nil || local == nil {
		return 0, ErrLocalRead
	}
	buf := make([]byte, 32<<10)
	for {
		if err := ctx.Err(); err != nil {
			return done, err
		}
		n, readErr := local.Read(buf)
		if n > 0 {
			written, writeErr := (ctxWriter{ctx, remote}).Write(buf[:n])
			done += int64(written)
			if written > 0 && progress != nil {
				progress(i, done)
			}
			if writeErr != nil {
				return done, writeErr
			}
			if written != n {
				return done, io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			return done, nil
		}
		if readErr != nil {
			return done, ErrLocalRead
		}
	}
}

// cleanupUpload also checks a possible creation after a lost OPEN response.
// Preflight absence makes an empty regular upload file likely ours, but another
// actor can create it between preflight Lstat and OPEN, replace it with an empty
// file, or change it between cleanup Lstat and Remove. WriteFile only allows a
// nonempty temporary file (emptyOnly is false) after OPEN returned its HANDLE.
func (c *Client) cleanupUpload(created []Uploaded, possible string, emptyOnly bool) {
	if len(created) == 0 && possible == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The upload session may have been retired, or Client itself closed.
	cleanup := New(nil, c.o)
	defer cleanup.Close()
	paths := make([]string, len(created))
	for i, file := range created {
		paths[i] = file.Path
	}
	if err := cleanup.Remove(ctx, paths...); err != nil && c.o.Logf != nil {
		c.o.Logf("upload cleanup: %v", safeError(err))
	}
	if possible != "" {
		_, err := run(ctx, cleanup, func(s *session) (struct{}, error) {
			fi, err := s.sc.Lstat(possible)
			if err != nil {
				return struct{}{}, err
			}
			if !fi.Mode().IsRegular() || (emptyOnly && fi.Size() != 0) {
				return struct{}{}, nil
			}
			if err := ctx.Err(); err != nil {
				return struct{}{}, err
			}
			return struct{}{}, s.sc.Remove(possible)
		})
		if err != nil && c.o.Logf != nil {
			c.o.Logf("upload cleanup: %v", safeError(err))
		}
	}
}

// MkdirAll creates dir and its missing parents with mode 0700, as the
// default upload directory needs; an existing directory is fine.
func (c *Client) MkdirAll(ctx context.Context, dir string) error {
	dir, err := absolute(dir)
	if err != nil {
		return safeError(err)
	}
	_, err = run(ctx, c, func(s *session) (struct{}, error) {
		return struct{}{}, mkdirTree(ctx, s.sc, dir, "")
	})
	return safeError(err)
}

// mkdirTree creates dir and its missing parents: private ones, mode 0700,
// for mark "", or with the server's umask for mark umaskCreation
// (upload_permissions.go). The directories that were there are left alone.
func mkdirTree(ctx context.Context, sc *sftp.Client, dir, mark string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fi, err := sc.Stat(dir)
	if err == nil {
		if !fi.IsDir() {
			return ErrNotDir
		}
		return nil
	}
	if safeError(err) != ErrNotFound || dir == "/" {
		return err
	}
	if err := mkdirTree(ctx, sc, path.Dir(dir), mark); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := sc.Mkdir(mark + dir); err != nil {
		// Another caller may have created the same directory in the meantime.
		if fi, statErr := sc.Stat(dir); statErr == nil && fi.IsDir() {
			return nil
		}
		return err
	}
	if mark != "" {
		return nil
	}
	// Some servers (including pkg/sftp's) ignore MKDIR's mode attribute.
	// Only change directories we created, before putting any content in them.
	return sc.Chmod(dir, 0o700)
}

// Remove removes the files at paths, best effort, returning the first error.
func (c *Client) Remove(ctx context.Context, paths ...string) error {
	var first error
	for _, p := range paths {
		p, err := absolute(p)
		if err == nil {
			_, err = run(ctx, c, func(s *session) (struct{}, error) {
				return struct{}{}, s.sc.Remove(p)
			})
		}
		if first == nil {
			first = safeError(err)
		}
	}
	return safeError(first)
}
