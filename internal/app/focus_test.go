package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/conn"
	"phroura/internal/sshx"
	"phroura/internal/ui/view"
)

// Manager timers never fire: only a focus event can interrupt backoff.
type focusClock struct{ now time.Time }
type focusTimer struct{ ch chan time.Time }

func (c focusClock) Now() time.Time                  { return c.now }
func (focusClock) NewTimer(time.Duration) conn.Timer { return focusTimer{make(chan time.Time)} }
func (t focusTimer) C() <-chan time.Time             { return t.ch }
func (focusTimer) Stop()                             {}

func TestWindowFocusRetriesWaiting(t *testing.T) {
	a, p, _ := deployApp(t, nil)
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	var ticks []*fakeTimer
	a.after = func(d time.Duration, fn func()) func() {
		timer := &fakeTimer{d: d, fn: fn}
		ticks = append(ticks, timer)
		return func() { timer.stopped = true }
	}
	var calls atomic.Int32
	canceled := make(chan struct{}, 10)
	a.manager = conn.New(conn.Options{
		Clock: focusClock{now}, Random: func() float64 { return 0.5 },
		Dial: func(ctx context.Context, _ bool) (*ssh.Client, error) {
			switch calls.Add(1) {
			case 1:
				return nil, &sshx.AuthenticationError{}
			case 2:
				return nil, &sshx.ConnectError{}
			default:
				<-ctx.Done()
				canceled <- struct{}{}
				return nil, ctx.Err()
			}
		},
		OnState: func(s conn.State) { p.Post(func() { a.onState(s) }) },
	})
	until(t, p.drain, func() bool { return a.m.Host.State == view.ConnDisconnected })
	a.do(view.Action{Kind: view.DoRetryConnection})
	until(t, p.drain, func() bool { return a.m.Host.State == view.ConnReconnecting && a.m.Host.RetryIn > 0 })
	tick := ticks[len(ticks)-1]
	s := shellOf(a)
	for range 10 {
		s.WindowFocused()
	}
	if !tick.stopped || a.m.Host.RetryIn != 0 {
		t.Fatal("focus did not consume the pending wait")
	}
	// Even a countdown callback already queued before focus cannot rearm it.
	tick.fn()
	if a.m.Host.RetryIn != 0 || len(ticks) != 1 {
		t.Fatal("queued countdown restored the consumed wait")
	}
	until(t, p.drain, func() bool { return calls.Load() == 3 && a.m.Host.RetryIn == 0 })
	for range 10 {
		s.WindowFocused()
	}
	select {
	case <-canceled:
		t.Fatal("repeated focus canceled the active reconnect dial")
	case <-time.After(25 * time.Millisecond):
	}
	if calls.Load() != 3 {
		t.Fatalf("focus started %d dials, want 3 including setup", calls.Load())
	}
}

func TestWindowFocusIgnoresOtherStates(t *testing.T) {
	a, p, _ := deployApp(t, nil)
	var calls atomic.Int32
	a.manager = conn.New(conn.Options{
		Dial: func(context.Context, bool) (*ssh.Client, error) {
			calls.Add(1)
			return nil, &sshx.AuthenticationError{}
		},
		OnState: func(s conn.State) { p.Post(func() { a.onState(s) }) },
	})
	until(t, p.drain, func() bool { return a.m.Host.State == view.ConnDisconnected })
	for _, state := range []view.ConnState{view.ConnDisconnected, view.ConnConnected, view.ConnConnecting, view.ConnIdle, view.ConnReconnecting} {
		a.m.Host.State, a.m.Host.RetryIn = state, 0
		a.WindowFocused()
	}
	// A missing manager, a shut-down app and a closed/idle shell are harmless.
	(&App{}).WindowFocused()
	(&Shell{}).WindowFocused()
	a.m.Host.State, a.m.Host.RetryIn = view.ConnReconnecting, time.Second
	down := shellOf(a)
	down.shutdown = true
	down.WindowFocused()
	a.Shutdown()
	a.WindowFocused()
	time.Sleep(25 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("focus retried outside a reconnect wait: %d dials", calls.Load())
	}
}
