package fsx

import (
	"bytes"
	"context"
	"errors"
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
