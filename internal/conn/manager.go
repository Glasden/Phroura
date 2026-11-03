// Package conn manages SSH connection lifetimes without depending on a UI.
// When automatic reconnect is disabled, a manual RetryNow from Disconnected
// authorizes just one dial; a failure never schedules another attempt.
package conn

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
	"phroura/internal/sshx"
)

// Kind is the connection's current phase.
type Kind string

const (
	Connecting   Kind = "connecting"
	Connected    Kind = "connected"
	Reconnecting Kind = "reconnecting"
	Disconnected Kind = "disconnected"
)

// Reason explains why the manager stopped trying.
type Reason string

const (
	Failure      Reason = "failure" // terminal error, or initial attempts exhausted
	GaveUp       Reason = "gave_up"
	AutoDisabled Reason = "auto_disabled"
	UserClosed   Reason = "user_closed"
)

// State is a value snapshot delivered on the manager goroutine.
type State struct {
	Kind Kind
	// Attempts counts dials started in this initial connection/reconnect round.
	Attempts int
	// NextRetry is zero during a dial, or when no retry is scheduled.
	NextRetry time.Time
	Reason    Reason
	Err       error // most recent failure; may be nil on a clean remote close
}

// Settings can be replaced while the manager runs. MaxInterval is clamped to
// 5–300 seconds (zero selects 30 seconds). GiveUp accepts 5m, 30m, 2h or zero
// (forever); other values select 30m. Use DefaultSettings for the defaults.
type Settings struct {
	AutoReconnect bool
	MaxInterval   time.Duration
	GiveUp        time.Duration
}

// DefaultSettings enables reconnect with a 30s cap and a 30m deadline.
func DefaultSettings() Settings {
	return Settings{AutoReconnect: true, MaxInterval: 30 * time.Second, GiveUp: 30 * time.Minute}
}

func (s Settings) normalized() Settings {
	if s.MaxInterval == 0 {
		s.MaxInterval = 30 * time.Second
	}
	s.MaxInterval = max(5*time.Second, min(s.MaxInterval, 300*time.Second))
	switch s.GiveUp {
	case 0, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour:
	default:
		s.GiveUp = 30 * time.Minute
	}
	return s
}

// Timer and Clock allow deterministic tests. NewTimer must behave like
// time.NewTimer, including for nonpositive durations. Stop must not block.
type Timer interface {
	C() <-chan time.Time
	Stop()
}
type Clock interface {
	Now() time.Time
	NewTimer(time.Duration) Timer
}

type wallClock struct{}
type wallTimer struct{ *time.Timer }

func (wallClock) Now() time.Time                 { return time.Now() }
func (wallClock) NewTimer(d time.Duration) Timer { return wallTimer{time.NewTimer(d)} }
func (t wallTimer) C() <-chan time.Time          { return t.Timer.C }
func (t wallTimer) Stop()                        { t.Timer.Stop() }

// Options injects dialing, timing, randomness and notifications.
type Options struct {
	// Dial must honor cancellation and return promptly after ctx is canceled.
	// It transfers ownership of a successful client to the manager. reconnect
	// is false for every initial attempt and true for every later round.
	Dial     func(ctx context.Context, reconnect bool) (*ssh.Client, error)
	Settings *Settings      // nil selects DefaultSettings
	Clock    Clock          // nil selects the wall clock
	Random   func() float64 // nil selects rand.Float64; result must be in [0,1]
	// Callbacks run serially on the manager goroutine and must return promptly.
	// They may call public methods; UI users must dispatch to the UI thread.
	OnState func(State)
	// OnConnected runs after the Connected state notification. Recovery of
	// helper, serve, channel A, tmux and tunnels belongs to the caller.
	OnConnected func(client *ssh.Client, reconnect bool)
}

// Manager owns a connection and its retries. Public methods never wait for
// network I/O or callbacks. Close is asynchronous; observe Done for cleanup.
type Manager struct {
	cancel       context.CancelFunc
	done         chan struct{}
	retry        chan struct{} // wakeup only; it never carries a request
	retryMu      sync.Mutex
	retryPending bool
	retryWaiting bool // RetryWaiting's request: acted on only while a retry waits
	updated      chan struct{}
	settings     atomic.Pointer[Settings]
}

// New starts the initial connection asynchronously. A nil Dial is a programmer
// error and panics. The manager runs until Close, including while disconnected.
func New(opts Options) *Manager {
	if opts.Dial == nil {
		panic("conn: nil Dial")
	}
	if opts.Clock == nil {
		opts.Clock = wallClock{}
	}
	if opts.Random == nil {
		opts.Random = rand.Float64
	}
	s := DefaultSettings()
	if opts.Settings != nil {
		s = *opts.Settings
	}
	s = s.normalized()
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{cancel: cancel, done: make(chan struct{}), retry: make(chan struct{}, 1), updated: make(chan struct{}, 1)}
	m.settings.Store(&s)
	go m.run(ctx, opts)
	return m
}

// RetryNow resets reconnect backoff and requests an immediate dial. An active
// reconnect dial is canceled and replaced; its late result is discarded.
// From Disconnected it starts a fresh reconnect round when auto reconnect is
// on. When it is off, it authorizes only one attempt: any dial failure returns
// to Disconnected(Failure). Connecting, Connected and a closed manager ignore
// it. Requests pending across a change of Kind are discarded.
func (m *Manager) RetryNow() {
	// Registration and Kind transitions share the same lock. A delayed old
	// wakeup cannot occupy the new state's request slot or restore a request
	// that a transition discarded. No callback or I/O runs under this lock.
	m.retryMu.Lock()
	m.retryPending = true
	m.retryMu.Unlock()
	select {
	case m.retry <- struct{}{}:
	default:
	}
}

// RetryWaiting is RetryNow for a reconnect waiting for its next attempt, as
// when the user comes back to the window (ADR-0005): it resets backoff and
// dials at once. In any other state, a reconnect dial in flight and
// Disconnected included, it does nothing. The manager judges the state as it
// handles the request, so a caller's view of it a moment old cannot cancel a
// dial that has just started or begin a round the manager has just given up.
func (m *Manager) RetryWaiting() {
	m.retryMu.Lock()
	m.retryWaiting = true
	m.retryMu.Unlock()
	select {
	case m.retry <- struct{}{}:
	default:
	}
}

// UpdateSettings replaces all settings; concurrent calls are safe. A waiting
// interval is retained, and the next computed interval uses the new cap.
// GiveUp is always measured from the round's original disconnection time.
// Disabling auto reconnect during a reconnect round stops that round.
func (m *Manager) UpdateSettings(s Settings) {
	s = s.normalized()
	m.settings.Store(&s)
	select {
	case m.updated <- struct{}{}:
	default:
	}
}

// Close requests cancellation and closes the connection on the manager goroutine.
// It is idempotent and safe to call from a callback.
func (m *Manager) Close() { m.cancel() }

// Done closes after dialing, connection monitoring and cleanup have all stopped.
func (m *Manager) Done() <-chan struct{} { return m.done }

type dialResult struct {
	id     uint64
	client *ssh.Client
	err    error
}

func (m *Manager) run(ctx context.Context, o Options) {
	var workers sync.WaitGroup
	var client *ssh.Client
	var cancelDial context.CancelFunc
	var retryTimer, giveUpTimer Timer
	var retryC, giveUpC <-chan time.Time
	var waitC <-chan error
	results := make(chan dialResult, 1)
	state := State{Kind: Connecting}
	var roundStart time.Time
	backoff := time.Second
	var id uint64
	inFlight := false
	singleAttempt := false
	setState := func(next State) {
		m.retryMu.Lock()
		if next.Kind != state.Kind {
			m.retryPending, m.retryWaiting = false, false
		}
		state = next
		m.retryMu.Unlock()
	}

	stopRetry := func() {
		if retryTimer != nil {
			retryTimer.Stop()
		}
		retryC = nil
		state.NextRetry = time.Time{}
	}
	stopGiveUp := func() {
		if giveUpTimer != nil {
			giveUpTimer.Stop()
		}
		giveUpC = nil
	}
	emit := func() {
		if o.OnState != nil {
			o.OnState(state)
		}
	}
	stop := func(reason Reason) {
		stopRetry()
		stopGiveUp()
		if cancelDial != nil {
			cancelDial()
		}
		id++ // discard a canceled dial's late result
		inFlight = false
		next := state
		next.Kind, next.Reason = Disconnected, reason
		setState(next)
		emit()
	}
	expired := func() bool {
		s := m.settings.Load()
		return state.Kind == Reconnecting && s.GiveUp > 0 && !o.Clock.Now().Before(roundStart.Add(s.GiveUp))
	}
	armGiveUp := func() {
		stopGiveUp()
		if d := m.settings.Load().GiveUp; d > 0 {
			giveUpTimer = o.Clock.NewTimer(roundStart.Add(d).Sub(o.Clock.Now()))
			giveUpC = giveUpTimer.C()
		}
	}
	startDial := func() {
		stopRetry()
		state.Attempts++
		id++
		thisID := id
		dctx, cancel := context.WithCancel(ctx)
		cancelDial = cancel
		inFlight = true
		reconnect := state.Kind == Reconnecting
		workers.Go(func() {
			c, err := o.Dial(dctx, reconnect)
			if err == nil && c == nil {
				err = errors.New("conn: Dial returned nil client")
			}
			if dctx.Err() != nil {
				if c != nil {
					c.Close()
				}
				return
			}
			select {
			case results <- dialResult{thisID, c, err}:
			case <-dctx.Done():
				if c != nil {
					c.Close()
				}
			}
		})
		emit()
	}
	schedule := func(d time.Duration) {
		stopRetry()
		state.NextRetry = o.Clock.Now().Add(d)
		retryTimer = o.Clock.NewTimer(d)
		retryC = retryTimer.C()
		emit()
	}
	scheduleReconnect := func() {
		cap := m.settings.Load().MaxInterval
		base := min(backoff, cap)
		d := min(time.Duration(float64(base)*(0.8+0.4*o.Random())), cap)
		backoff = min(base*2, 300*time.Second)
		schedule(d)
	}
	beginRound := func(immediate bool) {
		setState(State{Kind: Reconnecting, Err: state.Err})
		singleAttempt = !m.settings.Load().AutoReconnect
		roundStart = o.Clock.Now()
		backoff = time.Second
		armGiveUp()
		if immediate {
			startDial()
		} else {
			scheduleReconnect()
		}
	}

	defer func() {
		stopRetry()
		stopGiveUp()
		if cancelDial != nil {
			cancelDial()
		}
		if client != nil {
			client.Close()
		}
		workers.Wait()
		// Workers can have transferred ownership just before cancellation.
		close(results)
		for r := range results {
			if r.client != nil {
				r.client.Close()
			}
		}
		close(m.done)
	}()
	startDial()
	for {
		if ctx.Err() != nil {
			stop(UserClosed)
			return
		}
		select {
		case <-ctx.Done():
			stop(UserClosed)
			return
		case <-m.updated:
			if state.Kind == Reconnecting {
				if !m.settings.Load().AutoReconnect && !singleAttempt {
					stop(AutoDisabled)
				} else if expired() {
					stop(GaveUp)
				} else {
					armGiveUp()
				}
			}
		case <-m.retry:
			m.retryMu.Lock()
			pending, waiting := m.retryPending, m.retryWaiting
			m.retryPending, m.retryWaiting = false, false
			m.retryMu.Unlock()
			// RetryWaiting's request counts only while a retry is scheduled
			// and no dial is in flight; RetryNow's, alongside it, wins.
			if !pending && (!waiting || state.Kind != Reconnecting || inFlight || retryC == nil) {
				continue
			}
			switch state.Kind {
			case Disconnected:
				beginRound(true)
			case Reconnecting:
				if expired() {
					stop(GaveUp)
					continue
				}
				backoff = time.Second
				if inFlight {
					cancelDial()
				}
				startDial()
			}
		case <-giveUpC:
			// A setting update may have extended or removed this deadline
			// before its notification was handled. Consult the latest value.
			if expired() {
				stop(GaveUp)
			} else {
				armGiveUp()
			}
		case <-retryC:
			if expired() {
				stop(GaveUp)
			} else {
				startDial()
			}
		case err := <-waitC:
			client.Close()
			client, waitC = nil, nil
			state.Err = err
			if m.settings.Load().AutoReconnect {
				beginRound(false)
			} else {
				stop(AutoDisabled)
			}
		case r := <-results:
			if r.id != id {
				if r.client != nil {
					r.client.Close()
				}
				continue
			}
			inFlight = false
			cancelDial()
			if expired() {
				if r.client != nil {
					r.client.Close()
				}
				stop(GaveUp)
				continue
			}
			if r.err != nil {
				if r.client != nil {
					r.client.Close()
				}
				state.Err = r.err
				if state.Kind == Connecting {
					var hs *sshx.HandshakeError
					if state.Attempts < 4 && errors.As(r.err, &hs) && sshx.Retryable(r.err) {
						schedule(time.Second << (state.Attempts - 1))
					} else {
						stop(Failure)
					}
				} else if !singleAttempt && m.settings.Load().AutoReconnect && sshx.Retryable(r.err) {
					scheduleReconnect()
				} else {
					stop(Failure)
				}
				continue
			}
			reconnect := state.Kind == Reconnecting
			stopGiveUp()
			client = r.client
			ch := make(chan error, 1)
			waitC = ch
			workers.Go(func() { ch <- r.client.Wait() })
			setState(State{Kind: Connected})
			emit()
			if o.OnConnected != nil {
				o.OnConnected(client, reconnect)
			}
		}
	}
}
