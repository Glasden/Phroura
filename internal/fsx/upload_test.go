package fsx

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func uploadSource(name, data string) UploadFile {
	return UploadFile{Name: name, Open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(data)), nil
	}}
}

func assertUploadContents(t *testing.T, p, want string) {
	t.Helper()
	got, err := os.ReadFile(p)
	if err != nil || string(got) != want {
		t.Fatalf("content at %q: %q, %v; want %q", p, got, err, want)
	}
}

func assertUploadNames(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	if !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Fatalf("directory contains %v, want %v", got, want)
	}
}

func TestUploadContentProgressAndModes(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, time.Millisecond)
	data := []string{strings.Repeat("content", 20000), "second", ""}
	var files []UploadFile
	closed := make([]bool, len(data))
	for i, text := range data {
		name := fmt.Sprintf("file-%d", i)
		files = append(files, UploadFile{Name: name, Open: func() (io.ReadCloser, error) {
			// Check before writing: chmod after creation would be too late.
			fi, err := os.Stat(path.Join(f.home, name))
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("creation mode: %v, %v", fi, err)
			}
			return &uploadCloseReader{Reader: strings.NewReader(text), close: func() { closed[i] = true }}, nil
		}})
	}
	last := make([]int64, len(files))
	calls := make([]int, len(files))
	lastIndex := 0
	got, err := c.Upload(t.Context(), f.home, files, func(i int, done int64) {
		if i < lastIndex || done <= last[i] || done > int64(len(data[i])) {
			t.Errorf("non-monotonic progress: (%d, %d), last %v", i, done, last)
		}
		lastIndex, last[i] = i, done
		calls[i]++
	})
	if err != nil || len(got) != len(files) {
		t.Fatalf("Upload: %+v, %v", got, err)
	}
	for i, file := range got {
		if file.Name != files[i].Name || file.Path != path.Join(f.home, file.Name) || file.Size != int64(len(data[i])) || last[i] != file.Size || !closed[i] {
			t.Fatalf("file %d: %+v, progress %d, closed %v", i, file, last[i], closed[i])
		}
		assertUploadContents(t, file.Path, data[i])
	}
	if calls[0] < 2 {
		t.Fatal("large file did not report chunk progress")
	}
}

type uploadCloseReader struct {
	io.Reader
	close func()
}

func (r *uploadCloseReader) Close() error { r.close(); return nil }

func TestUploadConflictsNeverOverwrite(t *testing.T) {
	for _, tc := range []struct{ name, next, next2 string }{
		{"design.png", "design-1.png", "design-2.png"},
		{"Makefile", "Makefile-1", "Makefile-2"},
		{".env", ".env-1", ".env-2"},
		{"a.tar.gz", "a.tar-1.gz", "a.tar-2.gz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			for _, name := range []string{tc.name, tc.next} {
				if err := os.WriteFile(path.Join(f.home, name), []byte("original"), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			got, err := f.client(t, 0).Upload(t.Context(), f.home, []UploadFile{uploadSource(tc.name, "new")}, nil)
			if err != nil || len(got) != 1 || got[0].Name != tc.next2 {
				t.Fatalf("collision: %+v, %v", got, err)
			}
			for _, name := range []string{tc.name, tc.next} {
				p := path.Join(f.home, name)
				assertUploadContents(t, p, "original")
				fi, err := os.Stat(p)
				if err != nil || fi.Mode().Perm() != 0o640 {
					t.Fatalf("existing mode changed: %v, %v", fi, err)
				}
			}
			assertUploadContents(t, got[0].Path, "new")
		})
	}
}

func TestUploadExclusiveConflictStatus(t *testing.T) {
	f := newFixture(t)
	p := path.Join(f.home, "existing")
	if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	sc, cleanup, err := f.dial(t)(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	_, err = sc.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	var status *sftp.StatusError
	if !errors.As(err, &status) || status.Code != 4 {
		t.Fatalf("exclusive conflict: %T %v, want SSH_FX_FAILURE (4)", err, err)
	}
	if errors.Is(err, fs.ErrExist) {
		t.Fatal("pkg/sftp unexpectedly normalized FAILURE to ErrExist")
	}
	if !uploadConflict(sc, p, err) || uploadConflict(sc, path.Join(f.home, "missing"), err) {
		t.Fatal("FAILURE must be confirmed with Lstat")
	}
	for _, e := range []error{fs.ErrExist, &sftp.StatusError{Code: 11}} {
		if !uploadConflict(nil, p, e) {
			t.Fatalf("unrecognized explicit collision: %v", e)
		}
	}
	for _, e := range []error{fs.ErrPermission, &sftp.StatusError{Code: 3}, errors.New("already exists: UNTRUSTED")} {
		if uploadConflict(sc, p, e) {
			t.Fatalf("non-collision retried: %v", e)
		}
	}
	assertUploadContents(t, p, "original")
}

func TestUploadSameBatchNames(t *testing.T) {
	f := newFixture(t)
	got, err := f.client(t, 0).Upload(t.Context(), f.home, []UploadFile{
		uploadSource("same", "first"), uploadSource("same", "second"),
	}, nil)
	if err != nil || len(got) != 2 || got[0].Name != "same" || got[1].Name != "same-1" {
		t.Fatalf("same names: %+v, %v", got, err)
	}
	assertUploadContents(t, got[0].Path, "first")
	assertUploadContents(t, got[1].Path, "second")
}

func TestUploadInvalidArgumentsDoNothing(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	for _, name := range []string{"", ".", "..", "a/b", "/absolute", "nul\x00name"} {
		got, err := c.Upload(t.Context(), f.home, []UploadFile{uploadSource("valid", "first"), uploadSource(name, "bad")}, nil)
		if !errors.Is(err, fs.ErrInvalid) || got != nil {
			t.Fatalf("name %q: %+v, %v", name, got, err)
		}
	}
	for _, dir := range []string{"", ".", "relative", "C:\\dir"} {
		if _, err := c.Upload(t.Context(), dir, []UploadFile{uploadSource("valid", "data")}, nil); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal(err)
		}
		if err := c.MkdirAll(t.Context(), dir); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if f.dials.Load() != 0 {
		t.Fatal("invalid arguments dialed SFTP")
	}
	assertUploadNames(t, f.home)
}

func TestUploadDirectoryValidationAndLinks(t *testing.T) {
	f := newFixture(t)
	p := path.Join(f.home, "file")
	if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := f.client(t, 0)
	for _, tc := range []struct {
		dir string
		err error
	}{{path.Join(f.home, "missing"), ErrNotFound}, {p, ErrNotDir}} {
		if got, err := c.Upload(t.Context(), tc.dir, []UploadFile{uploadSource("new", "data")}, nil); !errors.Is(err, tc.err) || got != nil || strings.Contains(err.Error(), f.home) {
			t.Fatalf("directory %s: %+v, %v", tc.dir, got, err)
		}
	}
	assertUploadNames(t, f.home, "file")
	link := path.Join(f.home, "link")
	if err := os.Symlink(f.home, link); err != nil {
		t.Fatal(err)
	}
	got, err := c.Upload(t.Context(), link, []UploadFile{uploadSource("new", "data")}, nil)
	if err != nil || len(got) != 1 || got[0].Path != path.Join(link, "new") {
		t.Fatalf("directory symlink: %+v, %v", got, err)
	}
	assertUploadContents(t, path.Join(f.home, "new"), "data")
}

func TestUploadOccupiedSymlinkAndDirectory(t *testing.T) {
	f := newFixture(t)
	if err := os.Symlink("missing", path.Join(f.home, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path.Join(f.home, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := f.client(t, 0).Upload(t.Context(), f.home, []UploadFile{uploadSource("link", "new"), uploadSource("dir", "new")}, nil)
	if err != nil || len(got) != 2 || got[0].Name != "link-1" || got[1].Name != "dir-1" {
		t.Fatalf("occupied names: %+v, %v", got, err)
	}
	if target, err := os.Readlink(path.Join(f.home, "link")); err != nil || target != "missing" {
		t.Fatal("replaced existing symlink")
	}
}

func TestUploadLocalFailureRollsBack(t *testing.T) {
	for _, failure := range []string{"open", "read", "close", "nil open", "nil reader"} {
		t.Run(failure, func(t *testing.T) {
			f := newFixture(t)
			c := f.client(t, 0)
			if err := os.WriteFile(path.Join(f.home, "first"), []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			bad := UploadFile{Name: "bad"}
			var closes atomic.Int32
			switch failure {
			case "open":
				bad.Open = func() (io.ReadCloser, error) { return nil, errors.New("PRIVATE LOCAL PATH AND ERROR") }
			case "read", "close":
				bad.Open = func() (io.ReadCloser, error) {
					return &failedUploadReader{readFail: failure == "read", closes: &closes}, nil
				}
			case "nil reader":
				bad.Open = func() (io.ReadCloser, error) { return nil, nil }
			}
			got, err := c.Upload(t.Context(), f.home, []UploadFile{uploadSource("first", "new"), bad}, nil)
			if !errors.Is(err, ErrLocalRead) || got != nil || strings.Contains(err.Error(), "PRIVATE") || strings.Contains(err.Error(), f.home) {
				t.Fatalf("local failure: %+v, %v", got, err)
			}
			if (failure == "read" || failure == "close") && closes.Load() != 1 {
				t.Fatal("local reader not closed exactly once")
			}
			assertUploadNames(t, f.home, "first")
			assertUploadContents(t, path.Join(f.home, "first"), "original")
			if f.dials.Load() != 2 {
				t.Fatalf("cleanup did not use a fresh session: %d dials", f.dials.Load())
			}
		})
	}
}

type failedUploadReader struct {
	readFail bool
	closes   *atomic.Int32
}

func (r *failedUploadReader) Read([]byte) (int, error) {
	if r.readFail {
		return 0, errors.New("PRIVATE LOCAL READ ERROR")
	}
	return 0, io.EOF
}

func (r *failedUploadReader) Close() error {
	r.closes.Add(1)
	return errors.New("PRIVATE LOCAL CLOSE ERROR")
}

type blockedUploadReader struct {
	reads   int
	blocked chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func (r *blockedUploadReader) Read(p []byte) (int, error) {
	r.reads++
	if r.reads == 1 {
		return copy(p, "partial"), nil
	}
	close(r.blocked)
	<-r.closed
	return 0, errors.New("PRIVATE CLOSED LOCAL READER")
}

func (r *blockedUploadReader) Close() error {
	r.once.Do(func() { close(r.closed) })
	return nil
}

func TestUploadCancelRollsBackBeforeReturning(t *testing.T) {
	for _, end := range []string{"cancel", "deadline", "close client"} {
		t.Run(end, func(t *testing.T) {
			f := newFixture(t)
			c := f.client(t, 0)
			r := &blockedUploadReader{blocked: make(chan struct{}), closed: make(chan struct{})}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := error(context.Canceled)
			var expire context.CancelFunc
			if end == "deadline" {
				ctx, expire = context.WithTimeout(ctx, 100*time.Millisecond)
				defer expire()
				want = context.DeadlineExceeded
			}
			done := make(chan error, 1)
			go func() {
				got, err := c.Upload(ctx, f.home, []UploadFile{uploadSource("complete", "complete"), {Name: "partial", Open: func() (io.ReadCloser, error) { return r, nil }}}, nil)
				if got != nil {
					t.Error("failure returned partial results")
				}
				done <- err
			}()
			await(t, r.blocked)
			assertUploadContents(t, path.Join(f.home, "complete"), "complete")
			assertUploadContents(t, path.Join(f.home, "partial"), "partial")
			if end == "cancel" {
				cancel()
			} else if end == "close client" {
				// Local readers are owned by the caller's context; closing the
				// transport alone cannot interrupt an arbitrary local Read.
				_ = c.Close()
				cancel()
			}
			awaitError(t, done, want)
			assertUploadNames(t, f.home)
			await(t, r.closed)
			if f.dials.Load() != 2 {
				t.Fatalf("canceled upload cleanup: %d dials", f.dials.Load())
			}
		})
	}
}

func TestUploadMkdirAllAndRemove(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	dir := path.Join(f.home, "one", "two", "three")
	for range 2 {
		if err := c.MkdirAll(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{path.Dir(path.Dir(dir)), path.Dir(dir), dir} {
		fi, err := os.Stat(p)
		if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Fatalf("directory mode: %v, %v", fi, err)
		}
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := c.MkdirAll(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir)
	if err != nil || fi.Mode().Perm() != 0o750 {
		t.Fatal("changed existing directory permissions")
	}
	got, err := c.Upload(t.Context(), dir, []UploadFile{uploadSource("one", "1"), uploadSource("two", "2")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.MkdirAll(t.Context(), got[0].Path); !errors.Is(err, ErrNotDir) {
		t.Fatalf("mkdir over file: %v", err)
	}
	if err := c.MkdirAll(t.Context(), path.Join(got[0].Path, "child")); err == nil || strings.Contains(err.Error(), dir) {
		t.Fatalf("mkdir with file parent: %v", err)
	}
	// A missing path and an invalid path must not prevent later removals.
	err = c.Remove(t.Context(), path.Join(dir, "missing"), got[0].Path, "relative", got[1].Path)
	if !errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), dir) {
		t.Fatalf("Remove first error: %v", err)
	}
	assertUploadNames(t, dir)
	if err := c.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(t.Context(), "relative"); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestUploadSuffixLimitRollsBack(t *testing.T) {
	f := newFixture(t)
	for i := 0; i <= 1000; i++ {
		name := "busy.txt"
		if i != 0 {
			name = fmt.Sprintf("busy-%d.txt", i)
		}
		if err := os.WriteFile(path.Join(f.home, name), []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.client(t, 0).Upload(t.Context(), f.home, []UploadFile{uploadSource("first", "new"), uploadSource("busy.txt", "new")}, nil)
	if !errors.Is(err, errIO) || got != nil {
		t.Fatalf("suffix exhaustion: %+v, %v", got, err)
	}
	if _, err := os.Stat(path.Join(f.home, "first")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("earlier file not removed")
	}
	if _, err := os.Stat(path.Join(f.home, "busy-1001.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("tried more than 1000 suffixes")
	}
	assertUploadContents(t, path.Join(f.home, "busy.txt"), "original")
}

func TestUploadCleanupFailureIsSafe(t *testing.T) {
	f := newFixture(t)
	var log bytes.Buffer
	c := New(nil, Options{Dial: f.dial(t), Logf: func(format string, args ...any) { fmt.Fprintf(&log, format, args...) }})
	t.Cleanup(func() { _ = c.Close() })
	bad := UploadFile{Name: "bad", Open: func() (io.ReadCloser, error) {
		if err := os.Remove(path.Join(f.home, "first")); err != nil {
			t.Error(err)
		}
		return nil, errors.New("PRIVATE LOCAL ERROR")
	}}
	_, err := c.Upload(t.Context(), f.home, []UploadFile{uploadSource("first", "new"), bad}, nil)
	if !errors.Is(err, ErrLocalRead) || log.Len() == 0 || strings.Contains(log.String(), "PRIVATE") || strings.Contains(log.String(), f.home) {
		t.Fatalf("cleanup error: %v, log %q", err, log.String())
	}
	assertUploadNames(t, f.home)
	for _, known := range []error{ErrNotDir, ErrLocalRead} {
		if got := safeError(fmt.Errorf("PRIVATE: %w", known)); got != known {
			t.Fatalf("unsafe sentinel: %v", got)
		}
	}
}

type uploadPacketBuffer struct{ bytes.Buffer }

func (*uploadPacketBuffer) Close() error { return nil }

func TestUploadPermissionsOnSplitPackets(t *testing.T) {
	for _, tc := range []struct {
		typ   byte
		flags uint32
		mode  uint32
	}{{3, 2 | 8 | 32, 0o600}, {14, 0, 0o700}, {3, 1, 0}} {
		t.Run(fmt.Sprint(tc.typ, tc.flags), func(t *testing.T) {
			p := make([]byte, 0, 32)
			p = binary.BigEndian.AppendUint32(p, 0)
			p = append(p, tc.typ)
			p = binary.BigEndian.AppendUint32(p, 1)
			p = binary.BigEndian.AppendUint32(p, 2)
			p = append(p, '/', 'x')
			if tc.typ == 3 {
				p = binary.BigEndian.AppendUint32(p, tc.flags)
			}
			p = binary.BigEndian.AppendUint32(p, 0)
			binary.BigEndian.PutUint32(p, uint32(len(p)-4))
			out := &uploadPacketBuffer{}
			w := &directoryWriter{WriteCloser: out, budget: &directoryBudget{}}
			// pkg/sftp may split the header and payload into separate writes.
			for _, b := range p {
				if n, err := w.Write([]byte{b}); n != 1 || err != nil {
					t.Fatalf("Write: %d, %v", n, err)
				}
			}
			got := out.Bytes()
			if tc.mode == 0 {
				if !bytes.Equal(got, p) {
					t.Fatal("changed read-only open")
				}
			} else if len(got) != len(p)+4 || int(binary.BigEndian.Uint32(got)) != len(got)-4 || binary.BigEndian.Uint32(got[len(got)-8:]) != 4 || binary.BigEndian.Uint32(got[len(got)-4:]) != tc.mode {
				t.Fatalf("creation attributes: %x", got)
			}
		})
	}
}
