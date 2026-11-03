package fsx

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func TestWriteFileCreatesAndReplaces(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	p := path.Join(f.home, "shot.png")
	for _, data := range []string{strings.Repeat("PNG", 30000), "replacement", ""} {
		if err := c.WriteFile(t.Context(), p, []byte(data)); err != nil {
			t.Fatal(err)
		}
		assertUploadContents(t, p, data)
		assertUploadNames(t, f.home, "shot.png")
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("result mode: %v, %v", fi, err)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWriteFileReplacesSymlink(t *testing.T) {
	for _, target := range []string{"file", "dir", "missing"} {
		t.Run(target, func(t *testing.T) {
			f := newFixture(t)
			if err := os.WriteFile(path.Join(f.home, "file"), []byte("original"), 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path.Join(f.home, "dir"), 0o700); err != nil {
				t.Fatal(err)
			}
			p := path.Join(f.home, "shot.png")
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
			if err := f.client(t, 0).WriteFile(t.Context(), p, []byte("new")); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Lstat(p)
			if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
				t.Fatalf("replacement: %v, %v", fi, err)
			}
			assertUploadContents(t, p, "new")
			assertUploadContents(t, path.Join(f.home, "file"), "original")
			assertUploadNames(t, path.Join(f.home, "dir"))
			assertUploadNames(t, f.home, "dir", "file", "shot.png")
		})
	}
}

func TestWriteFileValidatesPaths(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	for _, p := range []string{"", ".", "..", "relative", "C:\\shot.png", "/", "/dir/", "/dir/.", "/dir/..", "/nul\x00name"} {
		if err := c.WriteFile(t.Context(), p, nil); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("WriteFile(%q): %v", p, err)
		}
	}
	if f.dials.Load() != 0 {
		t.Fatal("invalid paths dialed SFTP")
	}
	p := path.Join(f.home, "file")
	if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		p    string
		want error
	}{
		{f.home, ErrNotRegular},
		{path.Join(f.home, "missing", "shot.png"), ErrNotFound},
		{path.Join(p, "shot.png"), ErrNotDir},
	} {
		err := c.WriteFile(t.Context(), tc.p, []byte("new"))
		if !errors.Is(err, tc.want) || strings.Contains(err.Error(), f.home) {
			t.Fatalf("WriteFile(%q): %v, want %v", tc.p, err, tc.want)
		}
	}
	assertUploadContents(t, p, "original")
	assertUploadNames(t, f.home, "file")
	link := path.Join(f.home, "link")
	if err := os.Symlink(f.home, link); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteFile(t.Context(), path.Join(link, "shot.png"), []byte("new")); err != nil {
		t.Fatal(err)
	}
	assertUploadContents(t, path.Join(f.home, "shot.png"), "new")
}

// writeHandlers uses real files and SFTP packets, with deterministic failures.
type writeHandlers struct {
	t         *testing.T
	open      func(*sftp.Request) (io.WriterAt, error)
	lstat     func(*sftp.Request) (sftp.ListerAt, error)
	write     func(*os.File, []byte, int64) (int, error)
	closeErr  error
	posixErr  error
	renameErr error
	mu        sync.Mutex
	commands  []string
}

func (h *writeHandlers) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	fi, err := os.Stat(r.Filepath)
	return infoList{fi}, err
}

func (h *writeHandlers) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	if h.lstat != nil {
		return h.lstat(r)
	}
	fi, err := os.Lstat(r.Filepath)
	return infoList{fi}, err
}

func (h *writeHandlers) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	if h.open != nil {
		return h.open(r)
	}
	if r.Pflags() != (sftp.FileOpenFlags{Write: true, Creat: true, Excl: true}) || !strings.HasPrefix(path.Base(r.Filepath), ".phroura.tmp-") {
		h.t.Errorf("unexpected temporary OPEN: %q, %+v", r.Filepath, r.Pflags())
	}
	// RequestServer keeps OPEN's pflags in Flags, losing the attribute flags;
	// Attributes() therefore cannot decode this OPEN. The raw mode is preserved.
	if len(r.Attrs) != 4 || binary.BigEndian.Uint32(r.Attrs) != 0o600 {
		h.t.Errorf("temporary OPEN lacks mode 0600: %x", r.Attrs)
		return nil, sftp.ErrSSHFxFailure
	}
	f, err := os.OpenFile(r.Filepath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fs.FileMode(binary.BigEndian.Uint32(r.Attrs)))
	if err != nil {
		return nil, err
	}
	// Check at creation: a chmod after writing would leave private data exposed.
	if fi, err := f.Stat(); err != nil || fi.Mode().Perm() != 0o600 {
		h.t.Errorf("temporary creation mode: %v, %v", fi, err)
	}
	return &writeHandle{File: f, h: h}, nil
}

type writeHandle struct {
	*os.File
	h *writeHandlers
}

func (f *writeHandle) WriteAt(p []byte, off int64) (int, error) {
	if f.h.write != nil {
		return f.h.write(f.File, p, off)
	}
	return f.File.WriteAt(p, off)
}

func (f *writeHandle) Close() error {
	err := f.File.Close()
	if f.h.closeErr != nil {
		return f.h.closeErr
	}
	return err
}

func (h *writeHandlers) record(method string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.commands = append(h.commands, method)
}

func (h *writeHandlers) PosixRename(r *sftp.Request) error {
	h.record("PosixRename")
	if h.posixErr != nil {
		return h.posixErr
	}
	return os.Rename(r.Filepath, r.Target)
}

func (h *writeHandlers) Filecmd(r *sftp.Request) error {
	h.record(r.Method)
	switch r.Method {
	case "Remove":
		return os.Remove(r.Filepath)
	case "Rename":
		if h.renameErr != nil {
			return h.renameErr
		}
		// Require removal even though os.Rename itself would overwrite.
		if _, err := os.Lstat(r.Target); !errors.Is(err, fs.ErrNotExist) {
			return sftp.ErrSSHFxFailure
		}
		return os.Rename(r.Filepath, r.Target)
	default:
		return sftp.ErrSSHFxOpUnsupported
	}
}

func writeRequestClient(t *testing.T, f *fixture, h *writeHandlers, logf func(string, ...any)) *Client {
	t.Helper()
	c := New(nil, Options{Logf: logf, Dial: func(context.Context) (*sftp.Client, func(), error) {
		f.dials.Add(1)
		cc, peer := net.Pipe()
		srv := sftp.NewRequestServer(peer, sftp.Handlers{FilePut: h, FileCmd: h, FileList: h})
		finished := make(chan struct{})
		go func() { defer close(finished); defer peer.Close(); _ = srv.Serve() }()
		sc, err := NewClientPipe(cc, cc)
		if err != nil {
			cc.Close()
			peer.Close()
			return nil, nil, err
		}
		var once sync.Once
		cleanup := func() { once.Do(func() { cc.Close(); sc.Close() }) }
		t.Cleanup(func() {
			cleanup()
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Error("write SFTP server did not stop")
			}
		})
		return sc, cleanup, err
	}})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestWriteFileRenameAndCreationModes(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, target := range []string{"missing", "file", "link"} {
			t.Run(fmt.Sprintf("fallback=%v/%s", fallback, target), func(t *testing.T) {
				f := newFixture(t)
				h := &writeHandlers{t: t}
				if fallback {
					h.posixErr = sftp.ErrSSHFxOpUnsupported
				}
				p := path.Join(f.home, "shot.png")
				if err := os.WriteFile(path.Join(f.home, "original"), []byte("original"), 0o644); err != nil {
					t.Fatal(err)
				}
				if target == "file" {
					if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
						t.Fatal(err)
					}
				} else if target == "link" {
					if err := os.Symlink("original", p); err != nil {
						t.Fatal(err)
					}
				}
				if err := writeRequestClient(t, f, h, nil).WriteFile(t.Context(), p, []byte("new")); err != nil {
					t.Fatal(err)
				}
				assertUploadContents(t, p, "new")
				assertUploadContents(t, path.Join(f.home, "original"), "original")
				assertUploadNames(t, f.home, "original", "shot.png")
				fi, err := os.Lstat(p)
				if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
					t.Fatalf("result mode: %v, %v", fi, err)
				}
				h.mu.Lock()
				commands := append([]string(nil), h.commands...)
				h.mu.Unlock()
				want := []string{"PosixRename"}
				if fallback {
					want = append(want, "Remove", "Rename")
					if target == "missing" {
						// pkg/sftp.Remove also tries Rmdir after a missing Remove.
						want = []string{"PosixRename", "Remove", "Rmdir", "Rename"}
					}
				}
				if !reflect.DeepEqual(commands, want) {
					t.Fatalf("rename commands: %v, want %v", commands, want)
				}
			})
		}
	}
}

func TestWriteFileCancelCleansBeforeReturning(t *testing.T) {
	for _, end := range []string{"cancel", "close client"} {
		t.Run(end, func(t *testing.T) {
			f := newFixture(t)
			blocked, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			h := &writeHandlers{t: t, write: func(file *os.File, p []byte, off int64) (int, error) {
				if off != 0 {
					close(blocked)
					<-release
					return 0, sftp.ErrSSHFxFailure
				}
				return file.WriteAt(p, off)
			}}
			c := writeRequestClient(t, f, h, nil)
			t.Cleanup(unblock)
			p := path.Join(f.home, "shot.png")
			if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- c.WriteFile(ctx, p, bytes.Repeat([]byte("x"), 96<<10)) }()
			await(t, blocked)
			entries, err := os.ReadDir(f.home)
			if err != nil || len(entries) != 2 {
				t.Fatalf("partial write entries: %v, %v", entries, err)
			}
			fi, err := entries[0].Info()
			if err != nil || !strings.HasPrefix(fi.Name(), ".phroura.tmp-") || fi.Size() == 0 || fi.Mode().Perm() != 0o600 {
				t.Fatalf("partial file: %v, %v", fi, err)
			}
			want := error(context.Canceled)
			if end == "cancel" {
				cancel()
			} else {
				_ = c.Close()
				want = ErrClosed
			}
			awaitError(t, done, want)
			assertUploadContents(t, p, "original")
			assertUploadNames(t, f.home, "shot.png")
			if f.dials.Load() != 2 {
				t.Fatalf("cleanup did not use fresh session: %d dials", f.dials.Load())
			}
			unblock()
		})
	}
}

func TestWriteFileLostOpenResponse(t *testing.T) {
	for _, replacement := range []string{"empty", "nonempty", "directory", "symlink", "missing"} {
		t.Run(replacement, func(t *testing.T) {
			f := newFixture(t)
			c, opened, release := stalledOpenClient(t, f)
			defer release()
			p := path.Join(f.home, "shot.png")
			if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- c.WriteFile(ctx, p, []byte("new")) }()
			tmp := awaitOpenPath(t, opened)
			if !strings.HasPrefix(path.Base(tmp), ".phroura.tmp-") {
				t.Fatalf("unexpected temporary path: %q", tmp)
			}
			if replacement != "empty" {
				if err := os.Remove(tmp); err != nil {
					t.Fatal(err)
				}
			}
			switch replacement {
			case "nonempty":
				if err := os.WriteFile(tmp, []byte("partial temporary content"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(tmp, 0o700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink("shot.png", tmp); err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			awaitError(t, done, context.Canceled)
			assertUploadContents(t, p, "original")
			fi, err := os.Lstat(tmp)
			switch replacement {
			case "empty", "missing":
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("temporary file not removed: %v, %v", fi, err)
				}
			case "nonempty":
				assertUploadContents(t, tmp, "partial temporary content")
			case "directory":
				if err != nil || !fi.IsDir() {
					t.Fatalf("replacement directory removed: %v, %v", fi, err)
				}
			case "symlink":
				if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
					t.Fatalf("replacement symlink removed: %v, %v", fi, err)
				}
			}
			if f.dials.Load() != 2 {
				t.Fatalf("cleanup did not use fresh session: %d dials", f.dials.Load())
			}
		})
	}
}

func TestWriteFileOpenPermissionDeniedPreservesCandidate(t *testing.T) {
	f := newFixture(t)
	var tmp string
	h := &writeHandlers{t: t, open: func(r *sftp.Request) (io.WriterAt, error) {
		tmp = r.Filepath
		if err := os.WriteFile(tmp, nil, 0o600); err != nil {
			t.Error(err)
		}
		return nil, sftp.ErrSSHFxPermissionDenied
	}}
	c := writeRequestClient(t, f, h, nil)
	p := path.Join(f.home, "shot.png")
	if err := c.WriteFile(t.Context(), p, []byte("new")); !errors.Is(err, ErrPermission) {
		t.Fatalf("OPEN denial: %v", err)
	}
	assertUploadContents(t, tmp, "")
	if f.dials.Load() != 1 {
		t.Fatal("explicit OPEN denial unnecessarily dialed cleanup")
	}
	assertUploadNames(t, f.home, path.Base(tmp))
}

func TestWriteFileFailuresCleanTemporaryFile(t *testing.T) {
	for _, failure := range []string{"write", "close", "posix rename", "fallback rename", "cleanup"} {
		t.Run(failure, func(t *testing.T) {
			f := newFixture(t)
			h := &writeHandlers{t: t}
			private := errors.New("PRIVATE REMOTE MESSAGE")
			var log bytes.Buffer
			switch failure {
			case "write", "cleanup":
				h.write = func(file *os.File, _ []byte, _ int64) (int, error) {
					if failure == "cleanup" {
						if err := os.Remove(file.Name()); err != nil {
							t.Error(err)
						}
					}
					return 0, private
				}
			case "close":
				h.closeErr = private
			case "posix rename":
				h.posixErr = sftp.ErrSSHFxPermissionDenied
			case "fallback rename":
				h.posixErr, h.renameErr = sftp.ErrSSHFxOpUnsupported, private
			}
			c := writeRequestClient(t, f, h, func(format string, args ...any) { fmt.Fprintf(&log, format, args...) })
			p := path.Join(f.home, "shot.png")
			if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			err := c.WriteFile(t.Context(), p, []byte("new"))
			want := errIO
			if failure == "posix rename" {
				want = ErrPermission
			}
			if !errors.Is(err, want) || strings.Contains(err.Error(), "PRIVATE") || strings.Contains(err.Error(), f.home) {
				t.Fatalf("failure: %v, want %v", err, want)
			}
			if failure == "fallback rename" {
				assertUploadNames(t, f.home)
			} else {
				assertUploadContents(t, p, "original")
				assertUploadNames(t, f.home, "shot.png")
			}
			if f.dials.Load() != 2 {
				t.Fatalf("cleanup did not use fresh session: %d dials", f.dials.Load())
			}
			if failure == "cleanup" && log.Len() == 0 {
				t.Fatal("cleanup failure was not logged")
			}
			if strings.Contains(log.String(), "PRIVATE") || strings.Contains(log.String(), f.home) {
				t.Fatalf("unsafe cleanup log: %q", log.String())
			}
		})
	}
}
