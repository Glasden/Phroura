package fsx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/pkg/sftp"
)

func TestValidName(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"", false}, {".", false}, {"..", false}, {"/", false}, {"a/b", false},
		{"nul\x00name", false}, {"tab\t", false}, {"line\n", false}, {"\x7f", false},
		{"\u0085", false}, {"\u009f", false}, {"\xff", false},
		{"file", true}, {".config", true}, {"a\\b", true}, {"文件", true},
		{" spaced ", true}, {" ", true}, {"\u00a0", true}, {"\u200b", true},
		{strings.Repeat("a", 255), true}, {strings.Repeat("a", 256), false},
		{strings.Repeat("文", 85), true}, {strings.Repeat("文", 86), false},
	} {
		if got := ValidName(tc.name); got != tc.want {
			t.Errorf("ValidName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCreateEntries(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	file, dir := path.Join(f.home, "new file"), path.Join(f.home, "new folder")
	if err := c.CreateFile(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(file); err != nil || !fi.Mode().IsRegular() || fi.Size() != 0 {
		t.Fatalf("new empty regular file: %v, %v", fi, err)
	}
	if err := c.Mkdir(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("new directory: %v, %v", fi, err)
	}
	for _, create := range []func(context.Context, string) error{c.CreateFile, c.Mkdir} {
		if err := create(t.Context(), path.Join(f.home, "missing", "child")); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing parent: %v", err)
		}
	}
}

// TestMkdirParents makes a folder and the missing ones above it, then
// again, which is fine; never over a file or under one, nor a path that is
// not absolute.
func TestMkdirParents(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	dir := path.Join(f.home, "one", "two", "three")
	for range 2 {
		if err := c.MkdirParents(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{path.Dir(path.Dir(dir)), path.Dir(dir), dir} {
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			t.Fatalf("%s: %v, %v", p, fi, err)
		}
	}
	file := path.Join(f.home, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.MkdirParents(t.Context(), file); !errors.Is(err, ErrNotDir) {
		t.Fatalf("over a file: %v", err)
	}
	if err := c.MkdirParents(t.Context(), path.Join(file, "child")); err == nil || strings.Contains(err.Error(), f.home) {
		t.Fatalf("under a file: %v", err)
	}
	for _, p := range []string{"relative", path.Join(f.home, "nul\x00name")} {
		if err := c.MkdirParents(t.Context(), p); err == nil {
			t.Fatalf("%q: made", p)
		}
	}
}

func TestEntryConflictsPreserveBothEntries(t *testing.T) {
	for _, op := range []string{"CreateFile", "Mkdir", "Rename"} {
		for _, target := range []string{"file", "directory", "dangling symlink"} {
			t.Run(op+"/"+target, func(t *testing.T) {
				f := newFixture(t)
				c := f.client(t, 0)
				p, from := path.Join(f.home, "target"), path.Join(f.home, "source")
				if err := os.WriteFile(from, []byte("source content"), 0o600); err != nil {
					t.Fatal(err)
				}
				switch target {
				case "file":
					if err := os.WriteFile(p, []byte("target content"), 0o640); err != nil {
						t.Fatal(err)
					}
				case "directory":
					if err := os.Mkdir(p, 0o750); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path.Join(p, "child"), []byte("child content"), 0o600); err != nil {
						t.Fatal(err)
					}
				case "dangling symlink":
					if err := os.Symlink("missing", p); err != nil {
						t.Fatal(err)
					}
				}
				before, err := os.Lstat(p)
				if err != nil {
					t.Fatal(err)
				}
				switch op {
				case "CreateFile":
					err = c.CreateFile(t.Context(), p)
				case "Mkdir":
					err = c.Mkdir(t.Context(), p)
				case "Rename":
					err = c.Rename(t.Context(), from, p)
				}
				if !errors.Is(err, ErrExists) || strings.Contains(err.Error(), f.home) {
					t.Fatalf("occupied target: %v", err)
				}
				after, err := os.Lstat(p)
				if err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
					t.Fatalf("changed target identity or mode: %v, %v", after, err)
				}
				assertUploadContents(t, from, "source content")
				switch target {
				case "file":
					assertUploadContents(t, p, "target content")
				case "directory":
					assertUploadContents(t, path.Join(p, "child"), "child content")
				case "dangling symlink":
					if dest, err := os.Readlink(p); err != nil || dest != "missing" {
						t.Fatalf("changed symlink: %q, %v", dest, err)
					}
				}
			})
		}
	}
}

func TestRenameEntries(t *testing.T) {
	for _, typ := range []string{"file", "directory", "symlink"} {
		t.Run(typ, func(t *testing.T) {
			f := newFixture(t)
			c := f.client(t, 0)
			from := path.Join(f.home, "old")
			switch typ {
			case "file":
				if err := os.WriteFile(from, []byte("content"), 0o640); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(from, 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path.Join(from, "child"), []byte("content"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink("missing", from); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Lstat(from)
			if err != nil {
				t.Fatal(err)
			}
			for _, to := range []string{path.Join(f.home, "renamed"), path.Join(f.home, "other", "moved")} {
				if path.Base(to) == "moved" {
					if err := os.Mkdir(path.Dir(to), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := c.Rename(t.Context(), from, to); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(from); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("source still exists: %v", err)
				}
				if fi, err := os.Lstat(to); err != nil || !os.SameFile(before, fi) || fi.Mode() != before.Mode() {
					t.Fatalf("renamed type/identity/mode: %v, %v", fi, err)
				}
				from = to
			}
			if err := c.Rename(t.Context(), from, from); !errors.Is(err, ErrExists) {
				t.Fatalf("same path: %v", err)
			}
			for _, to := range []string{from, path.Join(f.home, "absent"), path.Join(f.home, "missing")} {
				if err := c.Rename(t.Context(), path.Join(f.home, "missing"), to); !errors.Is(err, ErrNotFound) {
					t.Fatalf("missing source: %v", err)
				}
			}
			if err := c.Rename(t.Context(), from, path.Join(f.home, "absent", "child")); !errors.Is(err, ErrNotFound) {
				t.Fatalf("missing destination parent: %v", err)
			}
			if typ == "file" {
				assertUploadContents(t, from, "content")
			} else if typ == "directory" {
				assertUploadContents(t, path.Join(from, "child"), "content")
			} else if dest, err := os.Readlink(from); err != nil || dest != "missing" {
				t.Fatalf("renamed symlink: %q, %v", dest, err)
			}
		})
	}
}

func TestChmodEntries(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	file, dir := path.Join(f.home, "file"), path.Join(f.home, "dir")
	if err := os.WriteFile(file, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, special := range []fs.FileMode{0, fs.ModeSetgid, fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky} {
		if err := os.Chmod(dir, special|0o750); err != nil {
			t.Fatal(err)
		}
		if err := c.Chmod(t.Context(), dir, 0o705); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Lstat(dir); err != nil || fi.Mode() != fs.ModeDir|special|0o705 {
			t.Fatalf("directory special bits: %v, %v", fi, err)
		}
	}
	if err := c.Chmod(t.Context(), file, 0o640); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(file); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o640 {
		t.Fatalf("regular file chmod: %v, %v", fi, err)
	}
	for _, target := range []string{"file", "missing"} {
		link := path.Join(f.home, "link-"+target)
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if err := c.Chmod(t.Context(), link, 0o777); !errors.Is(err, ErrLink) {
			t.Fatalf("symlink chmod: %v", err)
		}
		if fi, err := os.Lstat(link); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			t.Fatalf("symlink changed: %v, %v", fi, err)
		}
	}
	if fi, err := os.Lstat(file); err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("symlink target permissions changed: %v, %v", fi, err)
	}
	if err := c.Chmod(t.Context(), path.Join(f.home, "missing"), 0o600); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing chmod: %v", err)
	}
	assertUploadContents(t, file, "content")
}

func TestEntryInvalidArgumentsDoNotDial(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	for _, p := range []string{"", ".", "relative", "C:\\file", "/", "/dir/", "/dir/.", "/dir/..", "/nul\x00name"} {
		for _, op := range []func() error{
			func() error { return c.CreateFile(t.Context(), p) },
			func() error { return c.Mkdir(t.Context(), p) },
			func() error { return c.Rename(t.Context(), p, "/valid") },
			func() error { return c.Rename(t.Context(), "/valid", p) },
			func() error { return c.Chmod(t.Context(), p, 0o600) },
		} {
			if err := op(); !errors.Is(err, fs.ErrInvalid) {
				t.Fatalf("invalid path %q: %v", p, err)
			}
		}
	}
	for _, mode := range []fs.FileMode{0o1000, 0o4000, fs.ModeSetgid, fs.ModeSetuid, fs.ModeSticky, fs.ModeDir, ^fs.FileMode(0)} {
		if err := c.Chmod(t.Context(), "/file", mode); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("invalid chmod mode %v: %v", mode, err)
		}
	}
	if f.dials.Load() != 0 {
		t.Fatal("invalid arguments dialed SFTP")
	}
}

func TestEntryCancelAndClose(t *testing.T) {
	for _, op := range []string{"CreateFile", "Mkdir", "Rename", "Chmod"} {
		for _, closeClient := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/close=%v", op, closeClient), func(t *testing.T) {
				f := newFixture(t)
				blocked, release := make(chan struct{}), make(chan struct{})
				// Dial registers its cleanup asynchronously, so release before
				// any test cleanups try to close a client with a blocked writer.
				defer close(release)
				h := &writeHandlers{t: t}
				block := func() { close(blocked); <-release }
				if op == "CreateFile" {
					h.open = func(*sftp.Request) (io.WriterAt, error) { block(); return nil, sftp.ErrSSHFxFailure }
				} else if op == "Mkdir" {
					// Block the transport at MKDIR below; this handler is unused.
				} else {
					h.lstat = func(*sftp.Request) (sftp.ListerAt, error) { block(); return nil, sftp.ErrSSHFxFailure }
				}
				var c *Client
				if op == "Mkdir" {
					c = entryPacketClient(t, f, func(p []byte) {
						if p[4] == 14 {
							block()
						}
					})
				} else {
					c = writeRequestClient(t, f, h, nil)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					p := path.Join(f.home, "entry")
					switch op {
					case "CreateFile":
						done <- c.CreateFile(ctx, p)
					case "Mkdir":
						done <- c.Mkdir(ctx, p)
					case "Rename":
						done <- c.Rename(ctx, p, path.Join(f.home, "to"))
					case "Chmod":
						done <- c.Chmod(ctx, p, 0o600)
					}
				}()
				await(t, blocked)
				want := error(context.Canceled)
				if closeClient {
					_ = c.Close()
					want = ErrClosed
				} else {
					cancel()
				}
				awaitError(t, done, want)
			})
		}
	}
}

func TestEntrySafeErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want error
	}{
		{fmt.Errorf("PRIVATE PATH: %w", ErrExists), ErrExists},
		{fmt.Errorf("PRIVATE PATH: %w", ErrLink), ErrLink},
		{&fs.PathError{Op: "create", Path: "PRIVATE PATH", Err: fs.ErrExist}, ErrExists},
		{&sftp.StatusError{Code: 11}, ErrExists},
		{&fs.PathError{Op: "chmod", Path: "PRIVATE PATH", Err: fs.ErrPermission}, ErrPermission},
	} {
		if got := safeError(tc.err); got != tc.want {
			t.Errorf("safeError: %v, want %v", got, tc.want)
		}
	}
}
