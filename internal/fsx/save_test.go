package fsx

import (
	"context"
	"crypto/sha256"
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

func TestSaveFileInPlace(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	p := path.Join(f.home, "file")
	if err := os.WriteFile(p, []byte("original contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	alias := path.Join(f.home, "alias")
	if err := os.Link(p, alias); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"short", strings.Repeat("long", 40<<10), ""} {
		info, err := c.SaveFile(t.Context(), p, []byte(data), SaveOptions{})
		if err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(p)
		if err != nil || !os.SameFile(before, after) || after.Mode().Perm() != 0o640 || after.Size() != int64(len(data)) {
			t.Fatalf("inode, permissions or size changed: %v, %v", after, err)
		}
		assertUploadContents(t, p, data)
		assertUploadContents(t, alias, data)
		want, err := c.Stat(t.Context(), p)
		if err != nil || !reflect.DeepEqual(info, want) {
			t.Fatalf("saved info: %+v, want %+v (%v)", info, want, err)
		}
	}
}

func TestSaveFileSymlinks(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	p := path.Join(f.home, "link")
	target := path.Join(f.home, "target")
	if err := os.WriteFile(target, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", p); err != nil {
		t.Fatal(err)
	}
	expect := sha256.Sum256([]byte("old"))
	info, err := c.SaveFile(t.Context(), p, []byte("new"), SaveOptions{Expect: &expect, Max: 3})
	if err != nil {
		t.Fatal(err)
	}
	assertUploadContents(t, target, "new")
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 || info.Kind != Symlink || info.Target != "target" || info.TargetKind != File {
		t.Fatalf("link changed or metadata missing: %+v, %v", info, err)
	}
	want, err := c.Stat(t.Context(), p)
	if err != nil || !reflect.DeepEqual(info, want) {
		t.Fatalf("symlink info: %+v, want %+v (%v)", info, want, err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveFile(t.Context(), p, nil, SaveOptions{Expect: &expect, Max: 3}); !errors.Is(err, ErrNotFound) || errors.Is(err, ErrPartial) {
		t.Fatalf("dangling link: %v", err)
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = c.SaveFile(t.Context(), p, nil, SaveOptions{})
	var nr *NotRegularError
	if !errors.As(err, &nr) || nr.Kind != Dir || errors.Is(err, ErrPartial) {
		t.Fatalf("link to directory: %v", err)
	}
}

func TestSaveFileExpect(t *testing.T) {
	for _, tc := range []struct {
		name, old, expected string
		max                 int64
		missing             bool
		want                error
	}{
		{name: "match", old: "old", expected: "old", max: 3},
		{name: "empty", old: "", expected: "", max: 1},
		{name: "different", old: "old", expected: "bad", max: 3, want: ErrChanged},
		{name: "larger", old: "old", expected: "old", max: 2, want: ErrChanged},
		{name: "missing", expected: "old", max: 3, missing: true, want: ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			p := path.Join(f.home, "file")
			if !tc.missing {
				if err := os.WriteFile(p, []byte(tc.old), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			expect := sha256.Sum256([]byte(tc.expected))
			_, err := f.client(t, 0).SaveFile(t.Context(), p, []byte("new"), SaveOptions{Expect: &expect, Max: tc.max})
			if !errors.Is(err, tc.want) || errors.Is(err, ErrPartial) {
				t.Fatalf("save: %v, want %v", err, tc.want)
			}
			if tc.missing {
				if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("missing file was created: %v", err)
				}
			} else if tc.want != nil {
				assertUploadContents(t, p, tc.old)
			} else {
				assertUploadContents(t, p, "new")
			}
		})
	}
}

func TestSaveFileComparisonReadBounds(t *testing.T) {
	for _, size := range []int64{0, 10, 11} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f := newFixture(t)
			f.hooks = &handlers{statSize: size}
			expect := sha256.Sum256([]byte("abcdefghij"))
			_, err := f.client(t, 0).SaveFile(t.Context(), "/file", nil, SaveOptions{Expect: &expect, Max: 9})
			if !errors.Is(err, ErrChanged) || errors.Is(err, ErrPartial) {
				t.Fatalf("comparison: %v", err)
			}
			if n := f.hooks.readBytes.Load(); n > 10 || (size > 9 && n != 0) {
				t.Fatalf("comparison read %d bytes with declared size %d", n, size)
			}
		})
	}
	f := newFixture(t)
	f.hooks = &handlers{}
	f.hooks.swap.Store(true)
	expect := sha256.Sum256(nil)
	_, err := f.client(t, 0).SaveFile(t.Context(), "/swapped", nil, SaveOptions{Expect: &expect, Max: 10})
	var nr *NotRegularError
	if !errors.As(err, &nr) || nr.Kind != FIFO || errors.Is(err, ErrPartial) || f.hooks.readBytes.Load() != 0 {
		t.Fatalf("comparison handle type: %v", err)
	}
}

func TestSaveFileCreateAndCreationRace(t *testing.T) {
	for _, race := range []bool{false, true} {
		t.Run(fmt.Sprint(race), func(t *testing.T) {
			f := newFixture(t)
			p := path.Join(f.home, "file")
			var once sync.Once
			c := entryPacketClient(t, f, func(packet []byte) {
				if len(packet) < 17 || packet[4] != 3 {
					return
				}
				name, ok := packetString(packet[9:])
				if !ok || name != p || binary.BigEndian.Uint32(packet[13+len(name):]) != 2|8|32 {
					return
				}
				once.Do(func() {
					if race {
						if err := os.WriteFile(p, []byte("raced"), 0o640); err != nil {
							t.Error(err)
						}
					}
				})
			})
			info, err := c.SaveFile(t.Context(), p, []byte("new"), SaveOptions{})
			if err != nil || info.Size != 3 {
				t.Fatalf("create: %+v, %v", info, err)
			}
			assertUploadContents(t, p, "new")
			control := path.Join(f.home, "control")
			if err := c.CreateFile(t.Context(), control); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			other, err := os.Stat(control)
			if err != nil {
				t.Fatal(err)
			}
			want := other.Mode().Perm()
			if race {
				want = 0o640
			}
			if fi.Mode().Perm() != want {
				t.Fatalf("creation mode: %v, want %v", fi.Mode().Perm(), want)
			}
		})
	}
}

// saveWriteClient reuses the real-file request fixture, replacing its temporary
// creation hook with the in-place OPEN used by SaveFile.
func saveWriteClient(t *testing.T, f *fixture, h *writeHandlers) *Client {
	t.Helper()
	if h.open == nil {
		h.open = func(r *sftp.Request) (io.WriterAt, error) {
			if r.Pflags() != (sftp.FileOpenFlags{Write: true, Trunc: true}) {
				t.Errorf("unexpected save OPEN: %+v", r.Pflags())
			}
			file, err := os.OpenFile(r.Filepath, os.O_WRONLY|os.O_TRUNC, 0)
			if err != nil {
				return nil, err
			}
			return &writeHandle{File: file, h: h}, nil
		}
	}
	return writeRequestClient(t, f, h, nil)
}

func TestSaveFilePartialFailuresAndSanitization(t *testing.T) {
	for _, failure := range []string{"open", "write", "close", "handle stat"} {
		t.Run(failure, func(t *testing.T) {
			f := newFixture(t)
			p := path.Join(f.home, "file")
			if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			h := &writeHandlers{t: t}
			switch failure {
			case "open":
				h.open = func(*sftp.Request) (io.WriterAt, error) { return nil, sftp.ErrSSHFxPermissionDenied }
			case "write":
				h.write = func(file *os.File, data []byte, off int64) (int, error) {
					_, err := file.WriteAt(data[:1], off)
					if err != nil {
						t.Error(err)
					}
					return 1, sftp.ErrSSHFxPermissionDenied
				}
			case "close":
				h.closeErr = errors.New("PRIVATE REMOTE MESSAGE")
			case "handle stat":
				h.open = func(r *sftp.Request) (io.WriterAt, error) {
					file, err := os.OpenFile(r.Filepath, os.O_WRONLY|os.O_TRUNC, 0)
					if err != nil {
						return nil, err
					}
					if err := os.Remove(r.Filepath); err != nil {
						t.Error(err)
					}
					return &writeHandle{File: file, h: h}, nil
				}
			}
			_, err := saveWriteClient(t, f, h).SaveFile(t.Context(), p, []byte("new"), SaveOptions{})
			want := ErrPermission
			if failure == "close" {
				want = errIO
			}
			if failure == "handle stat" {
				want = ErrNotFound
			}
			if !errors.Is(err, want) || errors.Is(err, ErrPartial) != (failure != "open") || strings.Contains(err.Error(), "PRIVATE") || strings.Contains(err.Error(), f.home) {
				t.Fatalf("failure: %v, want cause %v, partial=%v", err, want, failure != "open")
			}
			if failure == "open" {
				assertUploadContents(t, p, "original")
			}
			if failure == "write" {
				assertUploadContents(t, p, "n")
			}
			if failure == "close" {
				assertUploadContents(t, p, "new")
			}
		})
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, ErrPermission, &NotRegularError{Kind: FIFO}, errors.New("PRIVATE")} {
		err := safeError(fmt.Errorf("PRIVATE: %w: %w", ErrPartial, cause))
		want := safeError(cause)
		if !errors.Is(err, ErrPartial) || !errors.Is(err, want) || strings.Contains(err.Error(), "PRIVATE") {
			// NotRegularError is reconstructed; check its category instead.
			if !errors.Is(want, ErrNotRegular) || !errors.Is(err, ErrNotRegular) || !errors.Is(err, ErrPartial) || strings.Contains(err.Error(), "PRIVATE") {
				t.Errorf("unsafe partial error: %v", err)
			}
		}
	}
}

func TestSaveFileFinalStatFailureIsSuccessful(t *testing.T) {
	f := newFixture(t)
	p := path.Join(f.home, "file")
	if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &writeHandlers{t: t, lstat: func(*sftp.Request) (sftp.ListerAt, error) {
		return nil, sftp.ErrSSHFxPermissionDenied
	}}
	info, err := saveWriteClient(t, f, h).SaveFile(t.Context(), p, []byte("new"), SaveOptions{})
	if err != nil || info.Size != -1 {
		t.Fatalf("post-save stat failure: %+v, %v", info, err)
	}
	assertUploadContents(t, p, "new")
}

func TestSaveFileLostOpenResponse(t *testing.T) {
	for _, create := range []bool{false, true} {
		t.Run(fmt.Sprint(create), func(t *testing.T) {
			f := newFixture(t)
			p := path.Join(f.home, "file")
			if !create {
				if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			blocked, release := make(chan struct{}), make(chan struct{})
			h := &writeHandlers{t: t, open: func(r *sftp.Request) (io.WriterAt, error) {
				flags := os.O_WRONLY | os.O_TRUNC
				if create {
					flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
				}
				file, err := os.OpenFile(r.Filepath, flags, 0o666)
				if err != nil {
					return nil, err
				}
				close(blocked)
				<-release
				return file, nil
			}}
			c := saveWriteClient(t, f, h)
			defer close(release)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := c.SaveFile(ctx, p, []byte("new"), SaveOptions{}); done <- err }()
			await(t, blocked)
			assertUploadContents(t, p, "")
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrPartial) {
					t.Fatalf("unconfirmed OPEN: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("save did not cancel promptly")
			}
		})
	}
}

func TestSaveFileCancelDuringFinalStatIsSuccessful(t *testing.T) {
	f := newFixture(t)
	p := path.Join(f.home, "file")
	if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	blocked, release := make(chan struct{}), make(chan struct{})
	h := &writeHandlers{t: t, lstat: func(*sftp.Request) (sftp.ListerAt, error) {
		close(blocked)
		<-release
		return nil, sftp.ErrSSHFxFailure
	}}
	c := saveWriteClient(t, f, h)
	defer close(release)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type result struct {
		info Info
		err  error
	}
	done := make(chan result, 1)
	go func() { info, err := c.SaveFile(ctx, p, []byte("new"), SaveOptions{}); done <- result{info, err} }()
	await(t, blocked)
	cancel()
	select {
	case got := <-done:
		if got.err != nil || got.info.Size != -1 {
			t.Fatalf("completed save: %+v, %v", got.info, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("save did not cancel promptly")
	}
	assertUploadContents(t, p, "new")
}

func TestSaveFileCancelRetiresSession(t *testing.T) {
	for _, afterOpen := range []bool{false, true} {
		t.Run(fmt.Sprint(afterOpen), func(t *testing.T) {
			f := newFixture(t)
			p := path.Join(f.home, "file")
			if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			blocked, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			var blockedOnce atomic.Bool
			unblock := func() { once.Do(func() { close(release) }) }
			h := &writeHandlers{t: t}
			var c *Client
			if afterOpen {
				h.write = func(file *os.File, data []byte, off int64) (int, error) {
					close(blocked)
					<-release
					return 0, sftp.ErrSSHFxFailure
				}
				c = saveWriteClient(t, f, h)
			} else {
				f.hooks = &handlers{block: func(m, _ string) {
					if m == "Stat" && blockedOnce.CompareAndSwap(false, true) {
						close(blocked)
						<-release
					}
				}}
				c = f.client(t, 0)
			}
			defer unblock()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := c.SaveFile(ctx, p, []byte("new"), SaveOptions{}); done <- err }()
			await(t, blocked)
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) || errors.Is(err, ErrPartial) != afterOpen {
					t.Fatalf("cancel: %v, partial=%v", err, afterOpen)
				}
			case <-time.After(time.Second):
				t.Fatal("save did not cancel promptly")
			}
			if _, err := c.Stat(t.Context(), p); err != nil || f.dials.Load() != 2 {
				t.Fatalf("session not replaced: %v, dials %d", err, f.dials.Load())
			}
			unblock()
		})
	}
}

func TestSaveFileValidatesArguments(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	for _, p := range []string{"", ".", "..", "relative", "/", "/dir/", "/dir/.", "/dir/..", "/nul\x00name"} {
		if _, err := c.SaveFile(t.Context(), p, nil, SaveOptions{}); !errors.Is(err, fs.ErrInvalid) || errors.Is(err, ErrPartial) {
			t.Errorf("SaveFile(%q): %v", p, err)
		}
	}
	expect := sha256.Sum256(nil)
	for _, max := range []int64{0, -1} {
		if _, err := c.SaveFile(t.Context(), "/file", nil, SaveOptions{Expect: &expect, Max: max}); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Max=%d: %v", max, err)
		}
	}
	if f.dials.Load() != 0 {
		t.Fatal("invalid arguments dialed SFTP")
	}
}
