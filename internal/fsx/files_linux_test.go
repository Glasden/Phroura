package fsx

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"syscall"
	"testing"
	"time"
)

func TestFilesAndLinks(t *testing.T) {
	f := newFixture(t)
	file := path.Join(f.home, "file")
	if err := os.WriteFile(file, []byte("abcdefghij"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := path.Join(f.home, "dir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"file-link": "file", "dir-link": "dir", "missing-link": "missing"} {
		if err := os.Symlink(target, path.Join(f.home, name)); err != nil {
			t.Fatal(err)
		}
	}
	c := f.client(t, 0)
	ctx := context.Background()
	for _, tt := range []struct {
		name    string
		kind    Kind
		target  Kind
		missing bool
	}{
		{"file", File, Other, false}, {"dir", Dir, Other, false},
		{"file-link", Symlink, File, false}, {"dir-link", Symlink, Dir, false}, {"missing-link", Symlink, Other, true},
	} {
		info, err := c.Stat(ctx, path.Join(f.home, tt.name))
		if err != nil || info.Kind != tt.kind || info.TargetKind != tt.target || info.Name != tt.name {
			t.Fatalf("Stat(%s): %+v, %v", tt.name, info, err)
		}
		if tt.kind == Symlink && info.Target == "" {
			t.Fatal("missing link text")
		}
		if tt.missing && !errors.Is(info.TargetErr, ErrNotFound) {
			t.Fatalf("missing target: %v", info.TargetErr)
		}
	}
	entries, total, err := c.ReadDir(ctx, f.home, 0)
	if err != nil || total != 5 || len(entries) != 5 {
		t.Fatalf("ReadDir: %v, %d, %v", entries, total, err)
	}
	for _, info := range entries {
		if info.Kind == Symlink && info.Target == "" {
			t.Fatalf("link missing metadata: %+v", info)
		}
		if info.Name == "missing-link" && !errors.Is(info.TargetErr, ErrNotFound) {
			t.Fatal(info.TargetErr)
		}
	}
	for _, tt := range []struct {
		max  int64
		tail bool
		want string
		cut  bool
	}{{4, false, "abcd", true}, {10, false, "abcdefghij", false}, {20, false, "abcdefghij", false},
		{4, true, "ghij", true}, {10, true, "abcdefghij", false}, {20, true, "abcdefghij", false}} {
		got, err := c.ReadFile(ctx, path.Join(f.home, "./file-link"), ReadOptions{Max: tt.max, Tail: tt.tail})
		if err != nil || string(got.Data) != tt.want || got.Truncated != tt.cut || got.Info.Kind != File || got.Info.Path != path.Join(f.home, "file-link") {
			t.Fatalf("ReadFile(%+v): %+v, %v", tt, got, err)
		}
	}
	if _, err := c.ReadFile(ctx, dir, ReadOptions{Max: 10}); !errors.Is(err, ErrNotRegular) {
		t.Fatal(err)
	}
	if _, err := c.Stat(ctx, path.Join(f.home, "missing")); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(f.home, "empty"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := c.ReadFile(ctx, path.Join(f.home, "empty"), ReadOptions{Max: 1}); err != nil || len(got.Data) != 0 || got.Truncated {
		t.Fatalf("empty: %+v, %v", got, err)
	}
}

func TestFIFOIsNeverOpened(t *testing.T) {
	f := newFixture(t)
	p := path.Join(f.home, "pipe")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	// The server really stats a FIFO. Its open hook is observable and would
	// block forever without cleanup, so both the type check and no-open matter.
	f.hooks = &handlers{stat: os.Stat, block: func(method, _ string) {
		if method == "Open" {
			<-f.stop
		}
	}}
	c := f.client(t, 0)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := c.ReadFile(ctx, p, ReadOptions{Max: 10})
	var nr *NotRegularError
	if !errors.Is(err, ErrNotRegular) || !errors.As(err, &nr) || nr.Kind != FIFO {
		t.Fatalf("FIFO: %v", err)
	}
	if f.hooks.opens.Load() != 0 {
		t.Fatal("opened FIFO")
	}
}

func TestKind(t *testing.T) {
	for mode, want := range map[fs.FileMode]Kind{0: File, fs.ModeDir: Dir, fs.ModeSymlink: Symlink, fs.ModeNamedPipe: FIFO, fs.ModeDevice: Device, fs.ModeDevice | fs.ModeCharDevice: Device, fs.ModeSocket: Socket, fs.ModeIrregular: Other} {
		if got := kind(mode); got != want {
			t.Errorf("kind(%v) = %v, want %v", mode, got, want)
		}
	}
}
