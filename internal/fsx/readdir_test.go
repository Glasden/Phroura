package fsx

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReadDirSizePreflight(t *testing.T) {
	for _, tt := range []struct {
		name string
		size int64
		want error
	}{
		{"below", maxDirectorySize - 1, nil},
		{"equal", maxDirectorySize, nil},
		{"above", maxDirectorySize + 1, ErrTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.hooks = &handlers{statSize: tt.size}
			c := f.client(t, 0)
			entries, total, err := c.ReadDir(context.Background(), "/dir", 2)
			if !errors.Is(err, tt.want) {
				t.Fatalf("ReadDir: %v, want %v", err, tt.want)
			}
			if tt.want != nil {
				if entries != nil || total != 0 || f.hooks.lists.Load() != 0 || f.hooks.stats.Load() != 1 {
					t.Fatalf("oversized directory listed: %d/%d, lists %d, stats %d", len(entries), total, f.hooks.lists.Load(), f.hooks.stats.Load())
				}
			} else if len(entries) != 2 || total != 2005 || f.hooks.lists.Load() != 1 || f.hooks.stats.Load() != 2 {
				t.Fatalf("listing/count changed: %d/%d, lists %d, stats %d", len(entries), total, f.hooks.lists.Load(), f.hooks.stats.Load())
			}
		})
	}
	for p, want := range map[string]error{"/missing": ErrNotFound, "/denied": ErrPermission} {
		t.Run(p, func(t *testing.T) {
			f := newFixture(t)
			f.hooks = &handlers{}
			c := f.client(t, 0)
			if _, _, err := c.ReadDir(context.Background(), p, 1); !errors.Is(err, want) {
				t.Fatalf("preflight: %v, want %v", err, want)
			}
			if f.hooks.lists.Load() != 0 {
				t.Fatal("listed after failed preflight")
			}
		})
	}
}

func TestReadDirTimeoutClosesSession(t *testing.T) {
	for _, parentCancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "independent deadline", true: "parent cancellation"}[parentCancel], func(t *testing.T) {
			f := newFixture(t)
			reached := make(chan struct{})
			f.hooks = &handlers{block: func(method, _ string) {
				if method == "List" {
					close(reached)
					<-f.stop
				}
			}}
			c := f.client(t, 0)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				entries, total, err := c.ReadDir(ctx, "/dir", 2)
				if entries != nil || total != 0 {
					t.Errorf("partial listing returned: %d/%d", len(entries), total)
				}
				done <- err
			}()
			await(t, reached)
			if parentCancel {
				cancel()
				awaitError(t, done, context.Canceled)
			} else {
				// Exercise the production limit, so the test cannot pass merely
				// because its caller supplied a shorter deadline.
				select {
				case err := <-done:
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("listing timeout: %v", err)
					}
				case <-time.After(readDirTimeout + 2*time.Second):
					t.Fatal("listing did not enforce its own deadline")
				}
			}
			eventually(t, func() bool { return f.closes.Load() == 1 })
			if _, err := c.Stat(context.Background(), "/ok"); err != nil || f.dials.Load() != 2 {
				t.Fatalf("session not reopened after timeout/cancellation: %v, dials %d", err, f.dials.Load())
			}
		})
	}
}
