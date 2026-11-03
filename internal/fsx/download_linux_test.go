package fsx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestDownloadStreamsAndFollowsLinks(t *testing.T) {
	f := newFixture(t)
	data := strings.Repeat("large content\n", 100000)
	name := path.Join(f.home, "file")
	if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	link := path.Join(f.home, "link")
	if err := os.Symlink("file", link); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	info, err := f.client(t, 0).Download(context.Background(), link, &out)
	if err != nil || out.String() != data || info.Kind != File || info.Size != int64(len(data)) || info.Path != link {
		t.Fatalf("download: %+v, %v, bytes %d", info, err, out.Len())
	}
}

func TestDownloadRejectsSpecialFilesBeforeOpen(t *testing.T) {
	for _, mode := range []fs.FileMode{fs.ModeDir, fs.ModeNamedPipe, fs.ModeDevice, fs.ModeSocket} {
		t.Run(mode.String(), func(t *testing.T) {
			f := newFixture(t)
			f.hooks = &handlers{stat: func(string) (fs.FileInfo, error) { return fakeInfo{name: "special", mode: mode}, nil }}
			_, err := f.client(t, 0).Download(context.Background(), "/special", io.Discard)
			var nr *NotRegularError
			if !errors.Is(err, ErrNotRegular) || !errors.As(err, &nr) || nr.Kind != kind(mode) || f.hooks.opens.Load() != 0 {
				t.Fatalf("rejected file: %v, opens=%d", err, f.hooks.opens.Load())
			}
		})
	}
	f := newFixture(t)
	fifo := path.Join(f.home, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	link := path.Join(f.home, "link")
	if err := os.Symlink("pipe", link); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client(t, 0).Download(context.Background(), link, io.Discard); !errors.Is(err, ErrNotRegular) {
		t.Fatal(err)
	}
}

func TestDownloadCancelAndIdle(t *testing.T) {
	for _, method := range []string{"Stat", "Open", "Read"} {
		t.Run(method, func(t *testing.T) {
			f := newFixture(t)
			reached := make(chan struct{})
			var once sync.Once
			f.hooks = &handlers{block: func(m, _ string) {
				if m == method {
					once.Do(func() { close(reached) })
					<-f.stop
				}
			}}
			c := f.client(t, 5*time.Millisecond)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var out bytes.Buffer
			done := make(chan error, 1)
			go func() { _, err := c.Download(ctx, "/blocked", &out); done <- err }()
			await(t, reached)
			time.Sleep(20 * time.Millisecond)
			if f.closes.Load() != 0 {
				t.Fatal("active download closed as idle")
			}
			cancel()
			awaitError(t, done, context.Canceled)
			if out.Len() != 0 {
				t.Fatal("canceled read wrote output")
			}
		})
	}
}

type failedDownloadWriter struct{}

func (failedDownloadWriter) Write([]byte) (int, error) { return 0, errors.New("PRIVATE WRITER ERROR") }

func TestDownloadValidatesHandleAndWriter(t *testing.T) {
	f := newFixture(t)
	f.hooks = &handlers{}
	c := f.client(t, 0)
	ctx := context.Background()
	for _, p := range []string{"", "relative"} {
		if _, err := c.Download(ctx, p, io.Discard); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if f.dials.Load() != 0 {
		t.Fatal("invalid paths dialed")
	}
	if _, err := c.Download(ctx, "/file", failedDownloadWriter{}); err == nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("writer failure: %v", err)
	}
	f.hooks.swap.Store(true)
	f.hooks.opened.Store(false)
	before := f.hooks.readBytes.Load()
	if _, err := c.Download(ctx, "/swapped", io.Discard); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("handle swap: %v", err)
	}
	if f.hooks.readBytes.Load() != before {
		t.Fatal("read special handle")
	}
}

func TestDownloadExpectRejectsChangedFile(t *testing.T) {
	for _, change := range []string{"size", "mtime", "symlink"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t)
			p := path.Join(f.home, "report")
			if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			c := f.client(t, 0)
			expected, err := c.StatFollow(t.Context(), p)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "size":
				if err := os.WriteFile(p, []byte("replacement"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "mtime":
				if err := os.Chtimes(p, expected.ModTime.Add(time.Second), expected.ModTime.Add(time.Second)); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := path.Join(f.home, "replacement")
				if err := os.WriteFile(target, []byte("replacement"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			_, err = c.DownloadExpect(t.Context(), p, &out, expected.Size, expected.ModTime)
			if !errors.Is(err, ErrFileChanged) || out.Len() != 0 {
				t.Fatalf("changed file: %v, wrote %d bytes", err, out.Len())
			}
		})
	}
}

func TestDownloadExpectChecksOpenedHandle(t *testing.T) {
	for _, special := range []bool{false, true} {
		f := newFixture(t)
		f.hooks = &handlers{}
		f.hooks.stat = func(string) (fs.FileInfo, error) {
			info := fakeInfo{name: "file", size: 10}
			if f.hooks.opened.Load() {
				if special {
					info.mode = fs.ModeNamedPipe
				} else {
					info.size++
				}
			}
			return info, nil
		}
		var out bytes.Buffer
		_, err := f.client(t, 0).DownloadExpect(t.Context(), "/file", &out, 10, time.Unix(100, 0))
		if !errors.Is(err, ErrFileChanged) || out.Len() != 0 || f.hooks.opens.Load() != 1 || f.hooks.readBytes.Load() != 0 {
			t.Fatal("changed handle was not rejected before reading")
		}
	}
}

type growingDownloadWriter struct {
	bytes.Buffer
	grow func()
	once sync.Once
}

func (w *growingDownloadWriter) Write(p []byte) (int, error) {
	w.once.Do(w.grow)
	return w.Buffer.Write(p)
}

func TestDownloadExpectBoundsGrowingFile(t *testing.T) {
	// Exercise both the short-file and concurrent WriteTo paths, including a
	// final chunk that straddles the confirmation's byte limit.
	for _, size := range []int{19, 96*1024 + 17} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f := newFixture(t)
			p := path.Join(f.home, "log")
			original := strings.Repeat("a", size)
			if err := os.WriteFile(p, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			c := f.client(t, 0)
			expected, err := c.StatFollow(t.Context(), p)
			if err != nil {
				t.Fatal(err)
			}
			out := &growingDownloadWriter{grow: func() {
				file, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0)
				if err != nil {
					t.Error(err)
					return
				}
				defer file.Close()
				if _, err := io.WriteString(file, strings.Repeat("b", 128*1024)); err != nil {
					t.Error(err)
				}
			}}
			info, err := c.DownloadExpect(t.Context(), p, out, expected.Size, expected.ModTime)
			if err != nil || out.String() != original || info.Size != expected.Size {
				t.Fatalf("bounded copy: %v, size %d, wrote %d", err, info.Size, out.Len())
			}
			var full bytes.Buffer
			if _, err := c.Download(t.Context(), p, &full); err != nil || full.Len() != size+128*1024 {
				t.Fatal("ordinary Download no longer copies the whole file")
			}
		})
	}
}
