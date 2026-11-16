//go:build linux

package helper

import (
	"context"
	"errors"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// A temporary copy is the job's only while its name still holds the inode
// the job made. Something else moved to the name meanwhile is neither
// removed when the job stops, nor published as the copy.
func TestFSCopyTempReplacedIsNotRemovedOrPublished(t *testing.T) {
	for _, stop := range []bool{true, false} {
		name := "published"
		if stop {
			name = "canceled"
		}
		t.Run(name, func(t *testing.T) {
			s, root, _ := fsRunFixture(t)
			to := t.TempDir()
			source := path.Join(root, "large")
			writeTestFile(t, source, strings.Repeat("a", 512*1024))
			temp := path.Join(to, ".phroura-copy-fj_1-1")
			other := path.Join(root, "other")
			writeTestFile(t, path.Join(other, "keep"), "kept")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			swapped := false
			s.fsConfig.copyBlock = func() {
				if swapped {
					return
				}
				swapped = true
				// Another process moves the copy away and a directory of its
				// own to the name.
				if err := os.Rename(temp, path.Join(root, "moved")); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(other, temp); err != nil {
					t.Fatal(err)
				}
				if stop {
					cancel()
				}
			}
			e := fsCopyExecute(t, s, ctx, to, false, nil, proto.FSItem{Path: source, Kind: "file"})
			if stop {
				if e.State != "canceled" {
					t.Fatalf("event %+v", e)
				}
			} else if e.State != "failed" || e.Failed != 1 || e.Failures[0].Reason != proto.FSFailChanged || len(e.Made) != 0 {
				t.Fatalf("event %+v", e)
			}
			fsCopyCheckFile(t, path.Join(temp, "keep"), "kept")
			fsRunExists(t, path.Join(to, "large"), false)
		})
	}
}

// The same for a directory being copied: the tree moved to its temporary
// name is not gone into by the cleanup.
func TestFSCopyTempDirectoryReplacedIsNotRemoved(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	to := t.TempDir()
	tree := path.Join(root, "tree")
	writeTestFile(t, path.Join(tree, "a"), "a")
	writeTestFile(t, path.Join(tree, "b"), "b")
	temp := path.Join(to, ".phroura-copy-fj_1-1")
	other := path.Join(root, "other")
	writeTestFile(t, path.Join(other, "sub/keep"), "kept")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.fsConfig.beforeUse = func(absolute string) {
		// At the first child: the temporary directory is made by then.
		if path.Dir(absolute) != tree || ctx.Err() != nil {
			return
		}
		if err := os.Rename(temp, path.Join(root, "moved")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(other, temp); err != nil {
			t.Fatal(err)
		}
		cancel()
	}
	if e := fsCopyExecute(t, s, ctx, to, false, nil, proto.FSItem{Path: tree, Kind: "dir"}); e.State != "canceled" {
		t.Fatalf("event %+v", e)
	}
	fsCopyCheckFile(t, path.Join(temp, "sub/keep"), "kept")
}

// The destination moved into the tree being copied after the job began is
// not gone into: the copy would copy itself without end.
func TestFSCopyDestinationMovedIntoSource(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	source := path.Join(root, "source")
	writeTestFile(t, path.Join(source, "a"), "a")
	writeTestFile(t, path.Join(source, "deep/b"), "b")
	to := path.Join(root, "to")
	if err := os.Mkdir(to, 0o700); err != nil {
		t.Fatal(err)
	}
	inside := path.Join(source, "deep/child")
	moved := false
	s.fsConfig.beforeUse = func(string) {
		if moved {
			return
		}
		moved = true
		if err := os.Rename(to, inside); err != nil {
			t.Fatal(err)
		}
	}
	s.fsConfig.timeout = 5 * time.Second
	e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: source, Kind: "dir"})
	if e.State != "failed" || e.Reason != "" || e.Failed != 1 || e.Failures[0].Reason != proto.FSFailInside || e.Failures[0].Path != inside {
		t.Fatalf("event %+v", e)
	}
	fsCopyNoTemps(t, inside)
	fsRunExists(t, path.Join(inside, "source"), false)
}

// A job registered whose reply never ended, as when the connection closed
// under it, has no worker: stopping releases it at once and waits for none.
func TestFSRunUnstartedJobReleasedAtShutdown(t *testing.T) {
	s, _, _ := fsRunFixture(t)
	dir, err := fsOpenDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &fsJob{id: "fj_9", p: proto.FSRunParams{Op: proto.FSRunCopy}, ctx: ctx, cancel: cancel, to: dir,
		done: make(chan struct{}), abandon: make(chan struct{})}
	s.fsMu.Lock()
	s.fsJobs = map[string]*fsJob{j.id: j}
	s.fsMu.Unlock()
	start := time.Now()
	s.stopFSJobs()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("waited %v for a job without a worker", elapsed)
	}
	select {
	case <-j.done:
	default:
		t.Fatal("done was not closed")
	}
	s.fsMu.Lock()
	left, dropped := len(s.fsJobs), j.dropped
	s.fsMu.Unlock()
	if left != 0 || !dropped || ctx.Err() == nil {
		t.Fatalf("%d jobs left, dropped %v", left, dropped)
	}
	if _, err := dir.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("the destination stayed open: %v", err)
	}
}
