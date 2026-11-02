package fsx

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func TestDeadlineClosesSession(t *testing.T) {
	f := newFixture(t)
	reached := make(chan struct{})
	var once sync.Once
	f.hooks = &handlers{block: func(_, _ string) {
		once.Do(func() { close(reached) })
		<-f.stop
	}}
	c := f.client(t, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Home(ctx); done <- err }()
	await(t, reached)
	awaitError(t, done, context.DeadlineExceeded)
	eventually(t, func() bool { return f.closes.Load() == 1 })
}

func TestHomeCacheEndsWithSession(t *testing.T) {
	f := newFixture(t)
	f.hooks = &handlers{}
	c := f.client(t, 20*time.Millisecond)
	for i := int32(1); i <= 2; i++ {
		for range 2 {
			if home, err := c.Home(context.Background()); err != nil || home != "/home/test" {
				t.Fatalf("Home: %q, %v", home, err)
			}
		}
		if f.hooks.homes.Load() != i {
			t.Fatal("home cache outlived session or was not reused")
		}
		eventually(t, func() bool { return f.closes.Load() == i })
	}
}

func TestLateDialIsClosed(t *testing.T) {
	f := newFixture(t)
	dial := f.dial(t)
	reached, release, delivered := make(chan struct{}), make(chan struct{}), make(chan struct{})
	c := New(nil, Options{Dial: func(ctx context.Context) (*sftp.Client, func(), error) {
		// Even a test Dial that ignores cancellation cannot hold Close or
		// keep the late session alive once it finally returns.
		close(reached)
		<-release
		sc, cleanup, err := dial(ctx)
		close(delivered)
		return sc, cleanup, err
	}})
	defer c.Close()
	done := make(chan error, 1)
	go func() { _, err := c.Home(context.Background()); done <- err }()
	await(t, reached)
	closed := make(chan error, 1)
	go func() { closed <- c.Close() }()
	awaitError(t, closed, nil)
	awaitError(t, done, ErrClosed)
	close(release)
	await(t, delivered)
	eventually(t, func() bool { return f.closes.Load() == 1 })
}

func TestFailedDialCanRetry(t *testing.T) {
	f := newFixture(t)
	dial := f.dial(t)
	attempt := 0
	c := New(nil, Options{Dial: func(ctx context.Context) (*sftp.Client, func(), error) {
		attempt++
		if attempt == 1 {
			return nil, nil, ErrNoSession
		}
		return dial(ctx)
	}})
	defer c.Close()
	if _, err := c.Home(context.Background()); !errors.Is(err, ErrNoSession) {
		t.Fatalf("first dial: %v", err)
	}
	if _, err := c.Home(context.Background()); err != nil {
		t.Fatalf("retry dial: %v", err)
	}
}

func TestDialFinishesWithoutWaiters(t *testing.T) {
	for _, outcome := range []string{"reuse", "idle", "failure"} {
		t.Run(outcome, func(t *testing.T) {
			f := newFixture(t)
			f.hooks = &handlers{}
			dial := f.dial(t)
			reached, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			var attempts atomic.Int32
			idle := time.Minute
			if outcome == "idle" {
				idle = 20 * time.Millisecond
			}
			c := New(nil, Options{IdleTimeout: idle, Dial: func(ctx context.Context) (*sftp.Client, func(), error) {
				if attempts.Add(1) == 1 {
					close(reached)
					<-release
					if ctx.Err() != nil {
						return nil, nil, ctx.Err()
					}
					if outcome == "failure" {
						return nil, nil, ErrNoSFTP
					}
				}
				return dial(ctx)
			}})
			defer c.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := c.Home(ctx); done <- err }()
			await(t, reached)
			cancel()
			awaitError(t, done, context.Canceled)
			unblock()
			if outcome == "failure" {
				if _, err := c.Home(context.Background()); !errors.Is(err, ErrNoSFTP) {
					t.Fatalf("lost late failure: %v", err)
				}
				if attempts.Load() != 1 {
					t.Fatal("redialed before reporting late failure")
				}
			} else if outcome == "idle" {
				eventually(t, func() bool { return f.closes.Load() == 1 })
			}
			if _, err := c.Home(context.Background()); err != nil {
				t.Fatalf("Home after dial: %v", err)
			}
			wantAttempts := int32(1)
			if outcome != "reuse" {
				wantAttempts = 2
			}
			if attempts.Load() != wantAttempts {
				t.Fatalf("dial attempts: %d, want %d", attempts.Load(), wantAttempts)
			}
		})
	}
}
