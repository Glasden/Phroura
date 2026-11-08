package delegation

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitFactsIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		factsWorkMu.Lock()
		count := factsWorkCount
		factsWorkMu.Unlock()
		if count == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d facts workers did not finish", count)
		}
		time.Sleep(time.Millisecond)
	}
}
func setFactsWorkLimit(t *testing.T, limit int) {
	t.Helper()
	waitFactsIdle(t)
	factsWorkMu.Lock()
	old := factsWorkLimit
	factsWorkLimit = limit
	factsWorkMu.Unlock()
	t.Cleanup(func() { waitFactsIdle(t); factsWorkMu.Lock(); factsWorkLimit = old; factsWorkMu.Unlock() })
}

func TestFactsWorkQuotaReturnsPartial(t *testing.T) {
	r := newFactsRepo(t)
	r.write("dirty", "content\n")
	base := r.snapshot()
	end := r.snapshot()
	setFactsWorkLimit(t, 1)
	release, started, returned := make(chan struct{}), make(chan struct{}), make(chan bool, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, ok := withinBudget(ctx, func() int { close(started); <-release; return 1 }); returned <- ok }()
	<-started
	cancel()
	if <-returned {
		t.Fatal("abandoned work was delivered")
	}
	defer func() { close(release); waitFactsIdle(t) }()
	start := time.Now()
	s := r.git.Snapshot(context.Background(), r.dir, time.Now())
	if !s.Partial || s.Error != "" || time.Since(start) > time.Second {
		t.Fatalf("quota snapshot: %+v after %v", s, time.Since(start))
	}
	start = time.Now()
	g, err := r.git.Compare(context.Background(), base, end, r.dir, nil)
	if err != nil || g == nil || !g.Partial || time.Since(start) > time.Second {
		t.Fatalf("quota compare: %+v %v after %v", g, err, time.Since(start))
	}
	if len(g.DirtyAtStart) != 1 || g.DirtyAtStart[0] != "dirty" {
		t.Fatalf("lost known starting paths: %+v", g)
	}
	factsWorkMu.Lock()
	count := factsWorkCount
	factsWorkMu.Unlock()
	if count != 1 {
		t.Fatalf("caller released abandoned worker slot: %d", count)
	}
}

func TestFactsAbandonedReadersStayBounded(t *testing.T) {
	r := newFactsRepo(t)
	r.write("file", "content\n")
	setFactsWorkLimit(t, 3)
	original := readContent
	release := make(chan struct{})
	var readers atomic.Int32
	readContent = func(*os.Root, string) ([]byte, error) { readers.Add(1); <-release; return []byte("late"), nil }
	defer func() { readContent = original; close(release); waitFactsIdle(t) }()
	for i := 0; i < 16; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		s := r.git.Snapshot(ctx, r.dir, time.Now())
		cancel()
		if !s.Partial && s.Error != "timed out" {
			t.Fatalf("snapshot %d was not partial: %+v", i, s)
		}
	}
	if got := readers.Load(); got != 3 {
		t.Fatalf("blocked readers=%d, quota=3", got)
	}
	factsWorkMu.Lock()
	count := factsWorkCount
	factsWorkMu.Unlock()
	if count != 3 {
		t.Fatalf("in-flight workers=%d, quota=3", count)
	}
}

func TestFactsLateOpenRootIsClosed(t *testing.T) {
	for _, operation := range []string{"snapshot", "compare"} {
		t.Run(operation, func(t *testing.T) {
			r := newFactsRepo(t)
			r.write("file", "content\n")
			base := r.snapshot()
			end := r.snapshot()
			setFactsWorkLimit(t, 2)
			original := openFactsRoot
			release := make(chan struct{})
			var releaseOnce sync.Once
			releaseRoot := func() { releaseOnce.Do(func() { close(release) }) }
			opened := make(chan *os.Root, 1)
			openFactsRoot = func(dir string) (*os.Root, error) {
				root, err := original(dir)
				if err == nil {
					opened <- root
				}
				<-release
				return root, err
			}
			defer func() { openFactsRoot = original; releaseRoot(); waitFactsIdle(t) }()
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			start := time.Now()
			if operation == "snapshot" {
				s := r.git.Snapshot(ctx, r.dir, time.Now())
				if s.Error != "timed out" || s.Root != "" {
					t.Fatalf("root timeout snapshot=%+v", s)
				}
			} else {
				g, err := r.git.Compare(ctx, base, end, r.dir, nil)
				if err == nil || !strings.Contains(err.Error(), "timed out") || g != nil {
					t.Fatalf("root timeout compare=%+v %v", g, err)
				}
			}
			if time.Since(start) > time.Second {
				t.Fatalf("OpenRoot exceeded caller budget: %v", time.Since(start))
			}
			var root *os.Root
			select {
			case root = <-opened:
			default:
				t.Fatal("OpenRoot was not started")
			}
			// Release now, then wait for cleanup before inspecting the returned handle.
			releaseRoot()
			waitFactsIdle(t)
			if _, err := root.Stat("."); !errors.Is(err, os.ErrClosed) {
				root.Close()
				t.Fatalf("late Root was not closed: %v", err)
			}
		})
	}
}

func TestWithinBudgetReadyThenCancelledCleanup(t *testing.T) {
	setFactsWorkLimit(t, 1)
	dir := t.TempDir()
	var cleaned atomic.Int32
	for i := 0; i < 32; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := withinBudget(ctx, func() *os.Root { cancel(); return root }, func(late *os.Root) { cleaned.Add(1); late.Close() })
		cancel()
		if ok || got != nil {
			t.Fatal("cancelled result was delivered")
		}
		waitFactsIdle(t)
		if _, err := root.Stat("."); !errors.Is(err, os.ErrClosed) {
			root.Close()
			t.Fatalf("offered result leaked: %v", err)
		}
	}
	if got := cleaned.Load(); got != 32 {
		t.Fatalf("cleanup count=%d want 32", got)
	}
}

func TestWithinBudgetAcceptedResultKeepsOwnership(t *testing.T) {
	setFactsWorkLimit(t, 1)
	var cleaned atomic.Int32
	root, ok := withinBudget(context.Background(), func() *os.Root {
		r, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Error(err)
		}
		return r
	}, func(late *os.Root) {
		cleaned.Add(1)
		if late != nil {
			late.Close()
		}
	})
	if !ok || root == nil {
		t.Fatal("result not delivered")
	}
	defer root.Close()
	waitFactsIdle(t)
	if _, err := root.Stat("."); err != nil {
		t.Fatalf("delivered root closed: %v", err)
	}
	if cleaned.Load() != 0 {
		t.Fatal("cleanup ran for delivered value")
	}
	// With a quota of one, a completed delivery must immediately free its slot.
	if value, ok := withinBudget(context.Background(), func() int { return 7 }); !ok || value != 7 {
		t.Fatalf("completed worker retained quota: %d %v", value, ok)
	}
}
