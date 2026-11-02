package conn

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"
	"phroura/internal/sshx"
)

func TestRetryNowDoesNotCrossConnectingFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for i := 0; i < 32; i++ {
			dialRelease := make(chan struct{})
			stateRelease := make(chan struct{})
			states := make(chan State, 10)
			var calls atomic.Int32
			m := New(Options{
				Dial: func(context.Context, bool) (*ssh.Client, error) {
					calls.Add(1)
					<-dialRelease
					return nil, errors.New("terminal failure")
				},
				OnState: func(s State) {
					states <- s
					if s.Kind == Connecting {
						<-stateRelease
					}
				},
			})
			receive(t, states) // manager is blocked in Connecting's callback
			m.RetryNow()
			close(dialRelease)
			synctest.Wait() // both the retry request and terminal dial result are queued
			close(stateRelease)
			synctest.Wait()
			if n := calls.Load(); n != 1 {
				t.Errorf("RetryNow from Connecting caused %d dials", n)
			}
			m.Close()
			receive(t, m.Done())
		}
	})
}

func TestManualReconnectWithAutoDisabledTriesOnce(t *testing.T) {
	for _, err := range []error{transient(), errors.New("terminal")} {
		t.Run(fmt.Sprintf("%T", err), func(t *testing.T) {
			settings := DefaultSettings()
			settings.AutoReconnect = false
			h := newHarness(t, &settings, func() float64 { return .5 })
			h.connectAndDrop()
			h.state(Disconnected)
			h.m.RetryNow()
			p := h.call(true)
			p.answer <- dialResult{err: err}
			s := h.state(Disconnected)
			if s.Reason != Failure || s.Attempts != 1 || !s.NextRetry.IsZero() || !errors.Is(s.Err, err) {
				t.Fatalf("state=%+v", s)
			}
			h.clock.advance(24 * time.Hour)
			h.m.Close()
			receive(t, h.m.Done())
			if len(h.calls) != 0 {
				t.Fatal("manual failure scheduled another dial while auto reconnect was off")
			}
		})
	}
}

func TestRealSSHPasswordOnlyDoesNotRetry(t *testing.T) {
	_, hc := newLocalServer(t, func(config *ssh.ServerConfig) {
		config.PublicKeyCallback = nil
		config.PasswordCallback = func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, errors.New("denied") }
	})
	clock := newClock()
	states := make(chan State, 10)
	var calls atomic.Int32
	m := New(Options{
		Clock: clock,
		Dial: func(ctx context.Context, _ bool) (*ssh.Client, error) {
			calls.Add(1)
			return sshx.Dial(ctx, nil, hc, sshx.DialOptions{Timeout: 5 * time.Second, KeepAlive: -1})
		},
		OnState: func(s State) { states <- s },
	})
	t.Cleanup(func() { m.Close(); receive(t, m.Done()) })
	for {
		s := receive(t, states)
		if !s.NextRetry.IsZero() {
			t.Fatalf("password-only server scheduled a retry: %+v", s)
		}
		if s.Kind == Disconnected {
			if s.Reason != Failure {
				t.Fatalf("state=%+v", s)
			}
			break
		}
	}
	clock.advance(24 * time.Hour)
	m.Close()
	receive(t, m.Done())
	if n := calls.Load(); n != 1 {
		t.Fatalf("password-only server caused %d initial dials", n)
	}
}

func TestRetryNowDiscardsPreviousStateEpoch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t, nil, nil)
		p := h.call(false)
		p.answer <- dialResult{err: errors.New("terminal")}
		h.state(Disconnected)
		// Simulate the late wakeup of an old request after a Kind change.
		// The discarded registration must not be recreated by that wakeup.
		sendRetrySignal(h.m.retry)
		synctest.Wait()
		if len(h.calls) != 0 {
			t.Fatal("request from a previous state started a dial")
		}
		h.m.Close()
		receive(t, h.m.Done())
	})
}

func TestManualReconnectSettingsUpdateKeepsAttempt(t *testing.T) {
	settings := DefaultSettings()
	settings.AutoReconnect = false
	h := newHarness(t, &settings, nil)
	h.connectAndDrop()
	h.state(Disconnected)
	h.m.RetryNow()
	p := h.call(true)
	settings.MaxInterval = 5 * time.Second
	h.m.UpdateSettings(settings)
	client, _ := fakeClient()
	p.answer <- dialResult{client: client}
	h.state(Connected)
	if !receive(t, h.connected) {
		t.Fatal("manual connection not marked reconnect")
	}
}

// A zero uint64 is the original Connecting epoch; after the fix an empty
// signal represents only a late wakeup for the discarded request. Keeping
// this injection generic lets the same regression run against both versions.
func sendRetrySignal[T any](ch chan T) {
	var signal T
	ch <- signal
}

func TestRetryNowFromOnStateSurvivesLateOldSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		var m *Manager
		requested := false
		m = New(Options{
			Dial: func(ctx context.Context, reconnect bool) (*ssh.Client, error) {
				if calls.Add(1) == 1 {
					<-release
					return nil, errors.New("terminal initial failure")
				}
				if !reconnect {
					t.Error("manual retry was not marked reconnect")
				}
				<-ctx.Done()
				return nil, ctx.Err()
			},
			OnState: func(s State) {
				if s.Kind == Disconnected && s.Reason == Failure && !requested {
					requested = true
					// An old call resumes after the state transition and fills the
					// wake channel before the new state's synchronous RetryNow calls.
					sendRetrySignal(m.retry)
					for i := 0; i < 4; i++ {
						m.RetryNow()
					}
				}
			},
		})
		defer func() { m.Close(); receive(t, m.Done()) }()
		close(release)
		synctest.Wait()
		if n := calls.Load(); n != 2 {
			t.Fatalf("new-state RetryNow was lost or not coalesced: dials=%d, want 2", n)
		}
	})
}

func TestManualReconnectStaysSingleAttemptAfterEnablingAuto(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		settings := DefaultSettings()
		settings.AutoReconnect = false
		h := newHarness(t, &settings, nil)
		h.connectAndDrop()
		h.state(Disconnected)
		h.m.RetryNow()
		p := h.call(true)
		settings.AutoReconnect = true
		h.m.UpdateSettings(settings)
		synctest.Wait() // process the setting update before the dial fails
		err := transient()
		p.answer <- dialResult{err: err}
		synctest.Wait()
		var last State
		for len(h.states) > 0 {
			last = <-h.states
		}
		if last.Kind != Disconnected || last.Reason != Failure || last.Attempts != 1 || !last.NextRetry.IsZero() || !errors.Is(last.Err, err) {
			t.Errorf("single manual attempt expanded after enabling auto reconnect: %+v", last)
		}
		h.clock.advance(24 * time.Hour)
		synctest.Wait()
		if len(h.calls) != 0 {
			t.Error("manual failure started another dial after enabling auto reconnect")
		}
		h.m.Close()
		receive(t, h.m.Done())
	})
}
