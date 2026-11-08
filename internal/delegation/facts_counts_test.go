package delegation

import (
	"context"
	"fmt"
	"os"
	"path"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestFactsLineCountsIgnoreChangesAfterEnd(t *testing.T) {
	r := newFactsRepo(t)
	for _, p := range []string{"tracked", "other", "deleted"} {
		r.write(p, "before\n")
	}
	r.commit()
	base := r.snapshot()
	r.write("tracked", "child\nextra\n")
	r.write("other", "child other\n")
	r.write("new-changed", "child new\n")
	r.write("new-stable", "child stable\n")
	if err := os.Remove(path.Join(r.dir, "deleted")); err != nil {
		t.Fatal(err)
	}
	end := r.snapshot()
	// Simulate a check which rewrites content after the immutable end snapshot.
	r.write("tracked", "check output\n")
	r.write("new-changed", "check output\n")
	r.write("deleted", "check recreated\n")
	g := r.compare(base, end, r.dir, nil)
	if g.Partial || len(g.Changed) != 5 {
		t.Fatalf("facts=%+v", g)
	}
	for _, p := range []string{"tracked", "new-changed", "deleted"} {
		c := findChange(t, g, p)
		if c.Added != nil || c.Deleted != nil {
			t.Fatalf("late content counted for %s: %+v", p, c)
		}
	}
	assertCounts(t, findChange(t, g, "other"), 1, 1)
	assertCounts(t, findChange(t, g, "new-stable"), 1, 0)
	if c := findChange(t, g, "deleted"); c.Status != "D" {
		t.Fatalf("change itself was altered: %+v", c)
	}
}

func TestFactsUnknownAddedAndDeleted(t *testing.T) {
	r := newFactsRepo(t)
	base := r.snapshot()
	end := base
	end.Partial = true
	end.Dirty = map[string]string{"large": proto.FactsUnknown}
	for _, tt := range []struct {
		base, end proto.FactsSnapshot
		want      string
	}{{base, end, "A"}, {end, base, "D"}} {
		g, err := r.git.Compare(context.Background(), tt.base, tt.end, r.dir, nil)
		if err != nil || g == nil || !g.Partial || len(g.Changed) != 1 || g.Changed[0].Status != tt.want {
			t.Fatalf("unknown %s: %+v %v", tt.want, g, err)
		}
	}
}

func TestFactsUnreadableCurrentOnlyClearsCounts(t *testing.T) {
	r := newFactsRepo(t)
	r.write("file", "before\n")
	r.commit()
	base := r.snapshot()
	r.write("file", "end\n")
	end := r.snapshot()
	original := readContent
	readContent = func(*os.Root, string) ([]byte, error) { return nil, os.ErrPermission }
	defer func() { readContent = original }()
	g, err := r.git.Compare(context.Background(), base, end, r.dir, nil)
	if err != nil || g == nil || g.Partial || len(g.Changed) != 1 || g.Changed[0].Added != nil || g.Changed[0].Deleted != nil {
		t.Fatalf("read failure facts=%+v err=%v", g, err)
	}
}

func TestFactsLineCountValidationHonorsBudget(t *testing.T) {
	r := newFactsRepo(t)
	r.write("file", "before\n")
	r.commit()
	base := r.snapshot()
	r.write("file", "end\n")
	end := r.snapshot()
	original := readContent
	release := make(chan struct{})
	started := make(chan time.Time, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	readContent = func(*os.Root, string) ([]byte, error) {
		started <- time.Now()
		// Start the cancellation clock at the operation under test, not during Git
		// setup, which can legitimately take over 100ms under concurrent race runs.
		timer := time.AfterFunc(100*time.Millisecond, cancel)
		defer timer.Stop()
		<-release
		return []byte("end\n"), nil
	}
	defer func() {
		readContent = original
		close(release)
		waitFactsIdle(t)
	}()
	g, err := r.git.Compare(ctx, base, end, r.dir, nil)
	var readStarted time.Time
	select {
	case readStarted = <-started:
	default:
	}
	if err != nil || g == nil || !g.Partial || len(g.Changed) != 1 || g.Changed[0].Added != nil || readStarted.IsZero() || time.Since(readStarted) > time.Second {
		t.Fatalf("validation budget=%+v %v", g, err)
	}
}

func TestFactsCommittedAdditionWithoutNumstatUsesGoCounts(t *testing.T) {
	r := newFactsRepo(t)
	r.write("seed", "before\n")
	r.commit()
	base := r.snapshot()
	r.write("new-file", "one\ntwo\nthree")
	r.commit()
	end := r.snapshot()
	r.command("rm", "--cached", "--", "new-file")
	if out := r.command("diff", "--numstat", "--no-renames", base.Head, "--", "new-file"); out != "" {
		t.Fatalf("fixture still has numstat: %s", out)
	}
	g := r.compare(base, end, r.dir, nil)
	c := findChange(t, g, "new-file")
	if g.Partial || g.Head.Commits != 1 || c.Status != "A" {
		t.Fatalf("added file facts=%+v", g)
	}
	assertCounts(t, c, 3, 0)
}

func TestFactsNumstatRevalidatesContent(t *testing.T) {
	r := newFactsRepo(t)
	r.write("changed", "before\n")
	r.write("stable", "before\n")
	r.commit()
	base := r.snapshot()
	r.write("changed", "child\nmore\n")
	r.write("stable", "child stable\n")
	end := r.snapshot()
	dir := t.TempDir()
	wrapper, marker := path.Join(dir, "git"), path.Join(dir, "numstat-ran")
	script := fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do
 if [ "$arg" = '--numstat' ]; then
  printf 'after validation\nextra\nlines\n' > '%s'
  printf ran > '%s'
 fi
done
exec '%s' "$@"
`, path.Join(r.dir, "changed"), marker, r.git.Path)
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	g := r.git
	g.Path = wrapper
	facts, err := g.Compare(context.Background(), base, end, r.dir, nil)
	if err != nil || facts == nil || facts.Partial {
		t.Fatalf("post-numstat facts=%+v %v", facts, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("numstat wrapper did not run")
	}
	c := findChange(t, facts, "changed")
	if c.Added != nil || c.Deleted != nil {
		t.Fatalf("stale numstat escaped: %+v", c)
	}
	assertCounts(t, findChange(t, facts, "stable"), 1, 1)
}

func TestFactsPostNumstatValidationHonorsBudget(t *testing.T) {
	r := newFactsRepo(t)
	r.write("file", "before\n")
	r.commit()
	base := r.snapshot()
	r.write("file", "end\n")
	end := r.snapshot()
	original := readContent
	release := make(chan struct{})
	started := make(chan time.Time, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var reads atomic.Int32
	readContent = func(root *os.Root, p string) ([]byte, error) {
		if reads.Add(1) == 1 {
			return original(root, p)
		}
		started <- time.Now()
		timer := time.AfterFunc(100*time.Millisecond, cancel)
		defer timer.Stop()
		<-release
		return []byte("end\n"), nil
	}
	defer func() { readContent = original; close(release); waitFactsIdle(t) }()
	g, err := r.git.Compare(ctx, base, end, r.dir, nil)
	var postStarted time.Time
	select {
	case postStarted = <-started:
	default:
	}
	if err != nil || g == nil || !g.Partial || len(g.Changed) != 1 || g.Changed[0].Added != nil || g.Changed[0].Deleted != nil || postStarted.IsZero() || time.Since(postStarted) > time.Second {
		t.Fatalf("post-numstat budget=%+v %v", g, err)
	}
}
