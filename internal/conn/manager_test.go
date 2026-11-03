package conn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"phroura/internal/sshx"
)

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}
type fakeTimer struct {
	clock   *fakeClock
	at      time.Time
	ch      chan time.Time
	stopped bool
}

func newClock() *fakeClock          { return &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }
func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) NewTimer(d time.Duration) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{clock: c, at: c.now.Add(d), ch: make(chan time.Time, 1)}
	c.timers = append(c.timers, t)
	if d <= 0 {
		t.ch <- c.now
		t.stopped = true
	}
	return t
}
func (t *fakeTimer) C() <-chan time.Time { return t.ch }
func (t *fakeTimer) Stop()               { t.clock.mu.Lock(); defer t.clock.mu.Unlock(); t.stopped = true }
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for _, t := range c.timers {
		if !t.stopped && !t.at.After(c.now) {
			t.stopped = true
			t.ch <- c.now
		}
	}
}

type pendingDial struct {
	ctx       context.Context
	reconnect bool
	answer    chan dialResult
}
type harness struct {
	t         *testing.T
	clock     *fakeClock
	m         *Manager
	states    chan State
	calls     chan pendingDial
	connected chan bool
}

func newHarness(t *testing.T, settings *Settings, random func() float64) *harness {
	t.Helper()
	h := &harness{t: t, clock: newClock(), states: make(chan State, 100), calls: make(chan pendingDial, 100), connected: make(chan bool, 100)}
	h.m = New(Options{
		Clock: h.clock, Settings: settings, Random: random,
		Dial: func(ctx context.Context, reconnect bool) (*ssh.Client, error) {
			p := pendingDial{ctx: ctx, reconnect: reconnect, answer: make(chan dialResult, 1)}
			h.calls <- p
			select {
			case r := <-p.answer:
				return r.client, r.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		OnState:     func(s State) { h.states <- s },
		OnConnected: func(_ *ssh.Client, r bool) { h.connected <- r },
	})
	t.Cleanup(func() { h.m.Close(); receive(t, h.m.Done()) })
	return h
}
func receive[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case x := <-c:
		return x
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for manager")
		var zero T
		return zero
	}
}
func (h *harness) state(kind Kind) State {
	h.t.Helper()
	for {
		s := receive(h.t, h.states)
		if s.Kind == kind {
			return s
		}
	}
}
func (h *harness) waiting(kind Kind) State {
	h.t.Helper()
	for {
		s := h.state(kind)
		if !s.NextRetry.IsZero() {
			return s
		}
	}
}
func (h *harness) call(reconnect bool) pendingDial {
	h.t.Helper()
	p := receive(h.t, h.calls)
	if p.reconnect != reconnect {
		h.t.Fatalf("reconnect=%v, want %v", p.reconnect, reconnect)
	}
	return p
}
func transient() error { return &sshx.ConnectError{Addr: "test:22", Err: io.EOF} }

// A minimal ssh.Conn supplies a real *ssh.Client while exposing remote loss.
// Embedding the unused methods makes unexpected SSH I/O fail loudly in tests.
type fakeConn struct {
	ssh.Conn
	once sync.Once
	done chan struct{}
}

func (c *fakeConn) Close() error { c.once.Do(func() { close(c.done) }); return nil }
func (c *fakeConn) Wait() error  { <-c.done; return io.EOF }
func fakeClient() (*ssh.Client, *fakeConn) {
	c := &fakeConn{done: make(chan struct{})}
	channels := make(chan ssh.NewChannel)
	close(channels)
	requests := make(chan *ssh.Request)
	close(requests)
	return ssh.NewClient(c, channels, requests), c
}
func (h *harness) connectAndDrop() {
	h.t.Helper()
	p := h.call(false)
	c, transport := fakeClient()
	p.answer <- dialResult{client: c}
	h.state(Connected)
	if receive(h.t, h.connected) {
		h.t.Fatal("initial connection marked reconnect")
	}
	// An immediate request in Connected is ignored. Settings delivery is a
	// barrier via the next reconnect state, which also checks the live settings.
	transport.Close()
}

func TestInitialPolicy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		attempts int
	}{
		{"handshake", fmt.Errorf("jump: %w", &sshx.HandshakeError{Err: io.EOF}), 4},
		{"TCP", transient(), 1},
		{"authentication", &sshx.AuthenticationError{}, 1},
		{"canceled", context.Canceled, 1},
		{"unknown", errors.New("bad config"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil, func() float64 { return .5 })
			for i := 1; i <= tc.attempts; i++ {
				p := h.call(false)
				p.answer <- dialResult{err: tc.err}
				if i < tc.attempts {
					s := h.waiting(Connecting)
					want := time.Second << (i - 1)
					if d := s.NextRetry.Sub(h.clock.Now()); d != want || s.Attempts != i {
						t.Fatalf("retry state=%+v delay=%v want %v", s, d, want)
					}
					h.clock.advance(want)
				}
			}
			s := h.state(Disconnected)
			if s.Reason != Failure || !errors.Is(s.Err, tc.err) || s.Attempts != tc.attempts {
				t.Fatalf("state=%+v", s)
			}
		})
	}
}

func TestReconnectBackoffAndSettings(t *testing.T) {
	h := newHarness(t, nil, func() float64 { return .5 })
	h.connectAndDrop()
	for i, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second} {
		s := h.waiting(Reconnecting)
		if d := s.NextRetry.Sub(h.clock.Now()); d != want || s.Attempts != i {
			t.Fatalf("state=%+v delay=%v want %v", s, d, want)
		}
		h.clock.advance(want)
		p := h.call(true)
		p.answer <- dialResult{err: transient()}
	}
	// A live cap change applies when the next interval is calculated.
	s := h.waiting(Reconnecting)
	settings := DefaultSettings()
	settings.MaxInterval = 5 * time.Second
	h.m.UpdateSettings(settings)
	h.clock.advance(s.NextRetry.Sub(h.clock.Now()))
	p := h.call(true)
	p.answer <- dialResult{err: transient()}
	s = h.waiting(Reconnecting)
	if d := s.NextRetry.Sub(h.clock.Now()); d != 5*time.Second {
		t.Fatalf("updated cap delay=%v", d)
	}
}

func TestJitterAndCap(t *testing.T) {
	for _, r := range []float64{0, .25, .5, .75, 1} {
		t.Run(fmt.Sprint(r), func(t *testing.T) {
			settings := DefaultSettings()
			settings.MaxInterval = 5 * time.Second
			h := newHarness(t, &settings, func() float64 { return r })
			h.connectAndDrop()
			base := time.Second
			for i := 0; i < 6; i++ {
				s := h.waiting(Reconnecting)
				delay := s.NextRetry.Sub(h.clock.Now())
				if delay < time.Duration(float64(base)*.8) || delay > time.Duration(float64(base)*1.2) || delay > settings.MaxInterval {
					t.Fatalf("base=%v delay=%v", base, delay)
				}
				h.clock.advance(delay)
				p := h.call(true)
				p.answer <- dialResult{err: transient()}
				base = min(2*base, settings.MaxInterval)
			}
		})
	}
}

func TestGiveUpIncludingInFlightDial(t *testing.T) {
	for _, duringDial := range []bool{false, true} {
		t.Run(fmt.Sprint(duringDial), func(t *testing.T) {
			settings := DefaultSettings()
			settings.GiveUp = 5 * time.Minute
			h := newHarness(t, &settings, func() float64 { return .5 })
			h.connectAndDrop()
			h.waiting(Reconnecting)
			var p pendingDial
			if duringDial {
				h.clock.advance(time.Second)
				p = h.call(true)
			}
			h.clock.advance(5 * time.Minute)
			s := h.state(Disconnected)
			if s.Reason != GaveUp {
				t.Fatalf("state=%+v", s)
			}
			if duringDial {
				receive(t, p.ctx.Done())
			}
			// A disconnected manual retry starts a new budget, even after expiry.
			h.m.RetryNow()
			p = h.call(true)
			p.answer <- dialResult{err: transient()}
			s = h.waiting(Reconnecting)
			if s.Attempts != 1 || s.NextRetry.Sub(h.clock.Now()) != time.Second {
				t.Fatalf("fresh round=%+v", s)
			}
		})
	}
}

func TestForeverAndLiveGiveUp(t *testing.T) {
	settings := DefaultSettings()
	settings.GiveUp = 0
	h := newHarness(t, &settings, func() float64 { return .5 })
	h.connectAndDrop()
	h.waiting(Reconnecting)
	h.clock.advance(24 * time.Hour)
	p := h.call(true)
	// A setting change uses the original round start, canceling an overdue dial.
	settings.GiveUp = 5 * time.Minute
	h.m.UpdateSettings(settings)
	s := h.state(Disconnected)
	if s.Reason != GaveUp {
		t.Fatalf("state=%+v", s)
	}
	receive(t, p.ctx.Done())
}

func TestTerminalReconnectErrors(t *testing.T) {
	for _, err := range []error{&sshx.AuthenticationError{}, &sshx.UnknownHostError{}, &sshx.HostKeyMismatchError{}, &sshx.NoIdentityError{}, &sshx.ConnectError{AuthStarted: true}, errors.New("unknown"), context.Canceled} {
		t.Run(fmt.Sprintf("%T-%v", err, err), func(t *testing.T) {
			h := newHarness(t, nil, func() float64 { return .5 })
			h.connectAndDrop()
			h.waiting(Reconnecting)
			h.clock.advance(time.Second)
			p := h.call(true)
			p.answer <- dialResult{err: err}
			s := h.state(Disconnected)
			if s.Reason != Failure || !errors.Is(s.Err, err) {
				t.Fatalf("state=%+v", s)
			}
			h.clock.advance(time.Hour)
			// Close/Done is a synchronization barrier: no further dial may start.
			h.m.Close()
			receive(t, h.m.Done())
			if len(h.calls) != 0 {
				t.Fatal("dialed again after terminal error")
			}
		})
	}
}

func TestAutoReconnectDisabled(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprint(live), func(t *testing.T) {
			s := DefaultSettings()
			s.AutoReconnect = live
			h := newHarness(t, &s, func() float64 { return .5 })
			h.connectAndDrop()
			if live {
				h.waiting(Reconnecting)
				s.AutoReconnect = false
				h.m.UpdateSettings(s)
			}
			state := h.state(Disconnected)
			if state.Reason != AutoDisabled {
				t.Fatalf("state=%+v", state)
			}
			h.m.RetryNow() // explicit user action still works
			p := h.call(true)
			client, _ := fakeClient()
			p.answer <- dialResult{client: client}
			h.state(Connected)
			if !receive(t, h.connected) {
				t.Fatal("manual connection not marked reconnect")
			}
		})
	}
}

func TestRetryNowResetsBackoff(t *testing.T) {
	h := newHarness(t, nil, func() float64 { return .5 })
	h.connectAndDrop()
	h.waiting(Reconnecting)
	h.clock.advance(time.Second)
	p := h.call(true)
	p.answer <- dialResult{err: transient()}
	s := h.waiting(Reconnecting)
	if s.NextRetry.Sub(h.clock.Now()) != 2*time.Second {
		t.Fatal(s)
	}
	h.m.RetryNow()
	p = h.call(true)
	p.answer <- dialResult{err: transient()}
	s = h.waiting(Reconnecting)
	if s.NextRetry.Sub(h.clock.Now()) != time.Second || s.Attempts != 2 {
		t.Fatal(s)
	}
	// The replaced timer must not also dial.
	h.clock.advance(time.Second)
	p = h.call(true)
	client, _ := fakeClient()
	p.answer <- dialResult{client: client}
	h.state(Connected)
	receive(t, h.connected)
	h.clock.advance(time.Hour)
	h.m.Close()
	receive(t, h.m.Done())
	if len(h.calls) != 0 {
		t.Fatal("old retry timer fired")
	}
}

func TestRetryNowIgnoredWhileConnectingOrConnected(t *testing.T) {
	h := newHarness(t, nil, nil)
	p := h.call(false)
	h.m.RetryNow()
	// A second request after connection must also be ignored.
	client, _ := fakeClient()
	p.answer <- dialResult{client: client}
	h.state(Connected)
	receive(t, h.connected)
	h.m.RetryNow()
	h.m.Close()
	receive(t, h.m.Done())
	if len(h.calls) != 0 {
		t.Fatal("unexpected additional dial")
	}
}

func TestCloseCancelsAndJoins(t *testing.T) {
	for _, phase := range []string{"dial", "connected", "waiting", "reconnect dial", "disconnected"} {
		t.Run(phase, func(t *testing.T) {
			h := newHarness(t, nil, func() float64 { return .5 })
			p := h.call(false)
			var transport *fakeConn
			switch phase {
			case "connected", "waiting", "reconnect dial":
				client, c := fakeClient()
				transport = c
				p.answer <- dialResult{client: client}
				h.state(Connected)
				receive(t, h.connected)
				if phase != "connected" {
					c.Close()
					h.waiting(Reconnecting)
				}
				if phase == "reconnect dial" {
					h.clock.advance(time.Second)
					p = h.call(true)
				}
			case "disconnected":
				p.answer <- dialResult{err: errors.New("stop")}
				h.state(Disconnected)
			}
			h.m.Close()
			h.m.Close()
			receive(t, h.m.Done())
			s := h.state(Disconnected)
			if s.Reason != UserClosed {
				t.Fatalf("state=%+v", s)
			}
			receive(t, p.ctx.Done())
			if transport != nil {
				receive(t, transport.done)
			}
			h.clock.mu.Lock()
			defer h.clock.mu.Unlock()
			for _, timer := range h.clock.timers {
				if !timer.stopped {
					t.Fatal("timer left running")
				}
			}
		})
	}
}

func TestSettingsNormalization(t *testing.T) {
	for _, test := range []struct{ max, give, wantMax, wantGive time.Duration }{
		{0, 0, 30 * time.Second, 0},
		{time.Second, time.Second, 5 * time.Second, 30 * time.Minute},
		{time.Hour, 2 * time.Hour, 300 * time.Second, 2 * time.Hour},
		{30 * time.Second, 5 * time.Minute, 30 * time.Second, 5 * time.Minute},
	} {
		got := (Settings{MaxInterval: test.max, GiveUp: test.give}).normalized()
		if got.MaxInterval != test.wantMax || got.GiveUp != test.wantGive {
			t.Fatal(got)
		}
	}
}

func TestRetryNowDuringReconnectDial(t *testing.T) {
	h := newHarness(t, nil, func() float64 { return .5 })
	h.connectAndDrop()
	h.waiting(Reconnecting)
	for _, delay := range []time.Duration{time.Second, 2 * time.Second} {
		h.clock.advance(delay)
		p := h.call(true)
		p.answer <- dialResult{err: transient()}
		h.waiting(Reconnecting)
	}
	h.clock.advance(4 * time.Second)
	p := h.call(true)
	h.state(Reconnecting) // consume the active-dial notification before RetryNow
	// An immediate request cancels an active attempt and starts a new one.
	h.m.RetryNow()
	receive(t, p.ctx.Done())
	p = h.call(true)
	p.answer <- dialResult{err: transient()}
	s := h.waiting(Reconnecting)
	if d := s.NextRetry.Sub(h.clock.Now()); d != time.Second {
		t.Fatalf("reset delay=%v", d)
	}
}

func TestInitialRetrySucceeds(t *testing.T) {
	h := newHarness(t, nil, func() float64 { return .5 })
	p := h.call(false)
	p.answer <- dialResult{err: &sshx.HandshakeError{Err: io.EOF}}
	h.waiting(Connecting)
	h.clock.advance(time.Second)
	p = h.call(false)
	client, _ := fakeClient()
	p.answer <- dialResult{client: client}
	h.state(Connected)
	if receive(t, h.connected) {
		t.Fatal("initial retry marked as reconnect")
	}
}

func TestCallbacksCanClose(t *testing.T) {
	// Block the dial so the variable assignment completes before the callback.
	release := make(chan struct{})
	var m *Manager
	m = New(Options{
		Dial: func(ctx context.Context, _ bool) (*ssh.Client, error) {
			select {
			case <-release:
				client, _ := fakeClient()
				return client, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		OnConnected: func(*ssh.Client, bool) { m.Close(); m.RetryNow(); m.UpdateSettings(DefaultSettings()) },
	})
	close(release)
	receive(t, m.Done())
}

func TestCloseDisposesLateSuccessfulDial(t *testing.T) {
	started := make(chan struct{})
	returned := make(chan *fakeConn, 1)
	m := New(Options{Dial: func(ctx context.Context, _ bool) (*ssh.Client, error) {
		close(started)
		<-ctx.Done()
		client, c := fakeClient()
		returned <- c
		return client, nil // completion raced with cancellation
	}})
	receive(t, started)
	m.Close()
	receive(t, m.Done())
	c := receive(t, returned)
	receive(t, c.done)
}

func TestConcurrentPublicMethods(t *testing.T) {
	h := newHarness(t, nil, nil)
	h.call(false)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Go(func() {
			for j := 0; j < 30; j++ {
				h.m.RetryNow()
				h.m.UpdateSettings(DefaultSettings())
			}
			h.m.Close()
		})
	}
	wg.Wait()
	receive(t, h.m.Done())
}

func TestDisableAutoReconnectCancelsDial(t *testing.T) {
	h := newHarness(t, nil, func() float64 { return .5 })
	h.connectAndDrop()
	h.waiting(Reconnecting)
	h.clock.advance(time.Second)
	p := h.call(true)
	settings := DefaultSettings()
	settings.AutoReconnect = false
	h.m.UpdateSettings(settings)
	state := h.state(Disconnected)
	if state.Reason != AutoDisabled {
		t.Fatal(state)
	}
	receive(t, p.ctx.Done())
}

func TestLiveGiveUpCanBeExtendedOrRemoved(t *testing.T) {
	for _, duration := range []time.Duration{30 * time.Minute, 2 * time.Hour, 0} {
		t.Run(duration.String(), func(t *testing.T) {
			settings := DefaultSettings()
			settings.GiveUp = 5 * time.Minute
			h := newHarness(t, &settings, func() float64 { return .5 })
			h.connectAndDrop()
			h.waiting(Reconnecting)
			settings.GiveUp = duration
			h.m.UpdateSettings(settings)
			h.clock.advance(5 * time.Minute)
			p := h.call(true)
			client, _ := fakeClient()
			p.answer <- dialResult{client: client}
			h.state(Connected)
			if !receive(t, h.connected) {
				t.Fatal("missing reconnect")
			}
		})
	}
}

// consumed waits until the manager has taken RetryWaiting's request.
func (h *harness) consumed() {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.m.retryMu.Lock()
		w := h.m.retryWaiting
		h.m.retryMu.Unlock()
		if !w {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatal("RetryWaiting's request not handled")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRetryWaitingDialsWhileWaiting(t *testing.T) {
	h := newHarness(t, nil, func() float64 { return .5 })
	h.connectAndDrop()
	h.waiting(Reconnecting)
	h.clock.advance(time.Second)
	p := h.call(true)
	p.answer <- dialResult{err: transient()}
	if s := h.waiting(Reconnecting); s.NextRetry.Sub(h.clock.Now()) != 2*time.Second {
		t.Fatal(s)
	}
	// It dials at once, without the clock moving, and resets backoff.
	h.m.RetryWaiting()
	p = h.call(true)
	p.answer <- dialResult{err: transient()}
	if s := h.waiting(Reconnecting); s.NextRetry.Sub(h.clock.Now()) != time.Second || s.Attempts != 2 {
		t.Fatal(s)
	}
}

// A request that finds a dial in flight, the round given up, or the first
// connection or a connected one does nothing: no dial is canceled or
// started. The manager's Done joins its dial workers, so a dial it started
// would be in calls by then.
func TestRetryWaitingIgnoredOutsideTheWait(t *testing.T) {
	for _, when := range []string{"dialing", "gave up", "connecting", "connected"} {
		t.Run(when, func(t *testing.T) {
			settings := DefaultSettings()
			settings.GiveUp = 5 * time.Minute
			h := newHarness(t, &settings, func() float64 { return .5 })
			var p pendingDial
			switch when {
			case "connecting":
				p = h.call(false)
			case "connected":
				p = h.call(false)
				client, _ := fakeClient()
				p.answer <- dialResult{client: client}
				h.state(Connected)
				receive(t, h.connected)
			default:
				h.connectAndDrop()
				h.waiting(Reconnecting)
				if when == "dialing" {
					h.clock.advance(time.Second)
					p = h.call(true)
					h.state(Reconnecting) // the dial's own notification
				} else {
					h.clock.advance(5 * time.Minute)
					if s := h.state(Disconnected); s.Reason != GaveUp {
						t.Fatalf("state=%+v", s)
					}
				}
			}
			h.m.RetryWaiting()
			h.consumed()
			if (when == "dialing" || when == "connecting") && p.ctx.Err() != nil {
				t.Fatal("the dial in flight was canceled")
			}
			h.m.Close()
			receive(t, h.m.Done())
			if len(h.calls) != 0 {
				t.Fatal("RetryWaiting started a dial")
			}
		})
	}
}
