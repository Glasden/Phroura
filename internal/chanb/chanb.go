// Package chanb runs the terminal's channel B client (protocol §6).
// RPC contexts should allow at least CallTimeout. A UI's shorter deadline must
// abandon waiting and discard the result without canceling the RPC: cancellation
// closes the serial serve connection and restarts all subscriptions.
package chanb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/proto"
	"phroura/internal/version"
)

// Options configure Start. Callbacks run on channel goroutines, serially in
// delivery order, including Logf. They must return promptly and must not call
// Close, call RPC methods synchronously, or wait for another callback. Hello is
// safe inside callbacks. UI users post back to their UI thread.
type Options struct {
	HelperPath      string
	TmuxSocket      string
	TmuxIntervalMs  int
	PortsIntervalMs int
	OnHello         func(proto.ServeHelloResult)
	OnTmux          func(proto.TmuxSnapshot)
	// OnPorts enables ports.subscribe and receives complete snapshots.
	OnPorts    func(proto.PortsSnapshot)
	OnChatRows func(proto.ChatRowsParams)
	// OnSubagents takes a subagents.changed event (§6.25).
	OnSubagents func(proto.SubagentsChangedParams)
	// OnSwarmPosts takes a swarm.posts event (§6.38).
	OnSwarmPosts func(proto.SwarmPostsParams)
	// OnStats takes a stats.changed event (§6.36).
	OnStats func(proto.StatsChangedParams)
	// OnTurns takes a turns.changed event (§6.22).
	OnTurns func(proto.TurnsChangedParams)
	OnFS    func(FSEvent)
	// OnGitJob receives git.job: a write's end (ADR-0031).
	OnGitJob func(proto.GitJob)
	// OnFSJob receives filesystem job progress and completion (§6.24).
	OnFSJob func(proto.FSJob)
	// OnShellJob receives Chat quick shell output and completion (§6.41).
	OnShellJob func(proto.ShellJob)
	OnState    func(State)
	Logf       func(format string, args ...any)
	// Dial replaces SSH exec in tests. It must honor ctx; closing its returned
	// stream must unblock reads and writes. It owns no shared SSH connection.
	Dial    func(ctx context.Context) (io.ReadWriteCloser, error)
	Backoff func(attempt int) time.Duration
}

// StateKind describes the lifecycle of serve.
type StateKind int

const (
	Starting StateKind = iota
	Ready
	Restarting
	Failed
)

// State is delivered on startup, readiness, retry, or an unrecoverable error.
// Failed is reserved for protocol mismatches that require redeployment.
type State struct {
	Kind StateKind
	Err  error
	// Chat, on Ready, makes Chat's calls on the serve that is ready.
	Chat *ChatCalls
}

// CallTimeout is the minimum deadline callers should allow for an RPC.
const CallTimeout = 15 * time.Second

const setupTimeout = CallTimeout

// stableAfter is the lifetime after which a healthy serve resets backoff.
var stableAfter = 30 * time.Second

// Client owns one serve at a time and restores its subscription after a restart.
type Client struct {
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu         sync.Mutex
	conn       *proto.Conn
	hello      proto.ServeHelloResult
	ready      bool
	helloReady bool // launch settings may publish while subscriptions are starting
	fs         *fsServe
	// watches preserves registration order across serve restarts, under mu.
	watches   []*fsWatch
	nextWatch uint64

	// callbacks serializes all callbacks, independently of the state lock.
	// Notifications and subscribe results also use it to order snapshots.
	callbacks sync.Mutex

	// lingering counts, under mu, the readers of serves given up whose
	// peer has not answered the close yet (see serve); lingerGone hears
	// when one ends.
	lingering  int
	lingerGone chan struct{}
}

// maxLingering bounds the serves given up but still holding their SSH
// channel and goroutines: a peer that ignores closes would otherwise
// gather one per restart until the SSH connection closes.
const maxLingering = 3

// Start returns immediately and starts serve in the background. The SSH client
// remains owned by the caller. Backoff attempts start at zero.
func Start(ctx context.Context, client *ssh.Client, o Options) *Client {
	ctx, cancel := context.WithCancel(ctx)
	c := &Client{opts: o, ctx: ctx, cancel: cancel, done: make(chan struct{}), lingerGone: make(chan struct{}, 1)}
	if c.opts.Dial == nil {
		c.opts.Dial = func(ctx context.Context) (io.ReadWriteCloser, error) {
			return c.dialSSH(ctx, client)
		}
	}
	if c.opts.Backoff == nil {
		c.opts.Backoff = defaultBackoff
	}
	go c.run()
	return c
}

func defaultBackoff(attempt int) time.Duration {
	if attempt >= 5 {
		return 30 * time.Second
	}
	return time.Second << max(0, attempt)
}

func (c *Client) run() {
	defer close(c.done)
	defer c.cancel()
	if c.ctx.Err() != nil {
		return
	}
	c.state(Starting, nil)
	for attempt := 0; c.ctx.Err() == nil; attempt++ {
		for c.tooManyLingering() {
			select {
			case <-c.ctx.Done():
				return
			case <-c.lingerGone:
			}
		}
		err, stable := c.serve()
		if c.ctx.Err() != nil {
			return
		}
		if e, ok := proto.AsError(err); ok && e.Code == proto.CodeProtocolMismatch {
			c.state(Failed, e)
			return
		}
		if err == nil {
			err = io.EOF
		}
		c.state(Restarting, err)
		if stable {
			attempt = 0
		}
		timer := time.NewTimer(c.opts.Backoff(attempt))
		select {
		case <-c.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *Client) serve() (err error, stable bool) {
	rwc, err := c.opts.Dial(c.ctx)
	if err != nil {
		return err, false
	}
	started := time.Now()
	var notifications uint64
	ports := portsSubscription{onSnapshot: c.opts.OnPorts}
	fs := &fsServe{retry: make(chan struct{}, 1)}
	// retired, under callbacks, silences a reader this serve no longer
	// waits for (see the deferred cleanup).
	retired := false
	conn := proto.NewConn(rwc, proto.ConnOptions{OnNotify: func(method string, params json.RawMessage) {
		c.callbacks.Lock()
		defer c.callbacks.Unlock()
		if retired || c.ctx.Err() != nil {
			return
		}
		if method == proto.NotifyChatRows {
			c.chatRows(params)
			return
		}
		if method == proto.NotifySubagentsChanged {
			c.subagentsChanged(params)
			return
		}
		if method == proto.NotifySwarmPosts {
			c.swarmPosts(params)
			return
		}
		if method == proto.NotifyStatsChanged {
			c.statsChanged(params)
			return
		}
		if method == proto.NotifyTurnsChanged {
			c.turnsChanged(params)
			return
		}
		if method == proto.NotifyFSChanged {
			c.fsChanged(fs, params)
			return
		}
		if method == proto.NotifyFSJob {
			c.fsJob(params)
			return
		}
		if method == proto.NotifyGitJob {
			c.gitJob(params)
			return
		}
		if method == proto.NotifyShellJob {
			c.shellJob(params)
			return
		}
		if method == proto.NotifyPortsChanged && c.opts.OnPorts != nil {
			if !ports.changed(params) && c.opts.Logf != nil {
				c.opts.Logf("channel B: invalid ports.changed params")
			}
			return
		}
		if method != proto.NotifyTmuxChanged {
			return
		}
		var snapshot proto.TmuxSnapshot
		valid := json.Unmarshal(params, &snapshot) == nil && snapshot.Sessions != nil
		if !valid {
			// Do not log remote params or decoding errors that may echo them.
			if c.opts.Logf != nil {
				c.opts.Logf("channel B: invalid tmux.changed params")
			}
			return
		}
		notifications++
		if c.opts.OnTmux != nil {
			c.opts.OnTmux(snapshot)
		}
	}})
	fs.conn = conn
	c.mu.Lock()
	c.fs = fs
	c.mu.Unlock()
	var runErr error
	readDone := make(chan struct{})
	lingered := false // under c.mu, with readDone's closing
	go func() {
		runErr = conn.Run()
		c.mu.Lock()
		close(readDone)
		if lingered {
			c.lingering--
			select {
			case c.lingerGone <- struct{}{}:
			default:
			}
		}
		c.mu.Unlock()
	}()
	stop := closeOnCancel(c.ctx, conn)
	defer func() {
		conn.Close()
		c.mu.Lock()
		c.conn, c.ready, c.helloReady = nil, false, false
		c.fs = nil
		select {
		case <-readDone:
		default:
			lingered = true
			c.lingering++
		}
		c.mu.Unlock()
		// Closing an SSH session ends a pending read on its stdout only
		// once the peer answers the close, or the SSH connection closes
		// (x/crypto/ssh; deploy has the same limit). Nothing waits for an
		// unresponsive peer: the reader is retired instead, so that no
		// callback comes from it, and it ends with the SSH connection.
		c.callbacks.Lock()
		retired = true
		c.callbacks.Unlock()
		stop()
	}()

	var hello proto.ServeHelloResult
	err = setupCall(c.ctx, conn, proto.MethodHello, proto.ServeHelloParams{
		Protocol: proto.Version, Terminal: version.Version,
	}, &hello)
	if err != nil {
		return err, false
	}
	if hello.Protocol != proto.Version {
		return proto.Errorf(proto.CodeProtocolMismatch, "serve protocol is incompatible").With("expected", proto.Version), false
	}
	c.mu.Lock()
	c.hello = hello
	c.conn = conn
	c.helloReady = true
	c.mu.Unlock()
	c.callbacks.Lock()
	if c.opts.OnHello != nil {
		c.opts.OnHello(hello)
	}
	c.callbacks.Unlock()

	if hello.Tmux.Available {
		c.callbacks.Lock()
		before := notifications
		c.callbacks.Unlock()
		var snapshot proto.TmuxSnapshot
		err = setupCall(c.ctx, conn, proto.MethodTmuxSubscribe,
			proto.TmuxSubscribeParams{IntervalMs: c.opts.TmuxIntervalMs}, &snapshot)
		if err != nil {
			return err, false
		}
		// Call and OnNotify race after the response is read. A notification
		// delivered since Call began supersedes its older initial snapshot.
		// Only callbacks run under this lock; no I/O or state lock is held.
		c.callbacks.Lock()
		if notifications == before && c.opts.OnTmux != nil {
			c.opts.OnTmux(snapshot)
		}
		c.callbacks.Unlock()
	}
	if c.opts.OnPorts != nil {
		var snapshot proto.PortsSnapshot
		err = setupCall(c.ctx, conn, proto.MethodPortsSubscribe,
			proto.PortsSubscribeParams{IntervalMs: c.opts.PortsIntervalMs}, &snapshot)
		if err != nil {
			return err, false
		}
		c.callbacks.Lock()
		ports.initial(snapshot)
		c.callbacks.Unlock()
	}
	if err := c.restoreWatches(fs); err != nil {
		return err, false
	}
	if c.ctx.Err() != nil {
		return c.ctx.Err(), false
	}
	select {
	case <-readDone:
		return runErr, false
	case <-conn.Done():
		return proto.ErrClosed, false
	default:
	}
	if err := c.readyWithWatches(fs); err != nil {
		return err, false
	}
	c.report(State{Kind: Ready, Chat: &ChatCalls{conn: conn}})
	err = c.waitServe(fs, readDone)
	if err == nil {
		err = runErr // readDone has closed, publishing runErr.
	}
	return err, time.Since(started) >= stableAfter
}

func (c *Client) tooManyLingering() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lingering >= maxLingering
}

// closeOnCancel closes conn when ctx ends, so that its pending calls return.
// Its stop function joins the watcher before returning.
func closeOnCancel(ctx context.Context, conn *proto.Conn) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			conn.Close()
		case <-stop:
		}
	}()
	return func() { close(stop); <-done }
}

func setupCall(ctx context.Context, conn *proto.Conn, method string, params, result any) error {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	return callCtx(ctx, conn, method, params, result)
}

// callCtx returns once ctx ends, even when the request is stuck writing to
// a peer that stopped reading: closing an SSH session does not end that
// write (see serve). Its conn is closed then, so the client gives this
// serve up and starts another; the stuck write ends with the SSH
// connection. result is only written when callCtx returns nil.
func callCtx(ctx context.Context, conn *proto.Conn, method string, params, result any) error {
	var raw json.RawMessage
	done := make(chan error, 1)
	go func() { done <- conn.Call(ctx, method, params, &raw) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		// An answer that came as ctx ended still counts.
		select {
		case err = <-done:
		default:
			err = ctx.Err()
		}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		// No answer in time, however the wait ended: serve answers one
		// request at a time, so a stuck one would hold every call after.
		conn.Close()
		return err
	}
	if err != nil || result == nil {
		return err
	}
	if err := json.Unmarshal(raw, result); err != nil {
		return fmt.Errorf("chanb: result of %s: %w", method, err)
	}
	return nil
}

// callNoClose is call for a request nothing waits on: when ctx ends first it
// gives the answer up and leaves the connection open. serve answers one
// request at a time, so such a request queued behind a long one (chat.send
// waits up to 20 seconds for an image) is no stuck serve, and closing would
// take that call down with it (§6.31). Unlike callCtx it returns only once
// the request is written: a peer that stopped reading holds its caller, which
// reports again only after it returns, until the SSH connection ends, instead
// of leaving one more blocked write behind at every timeout.
func callNoClose(ctx context.Context, conn *proto.Conn, method string, params any) error {
	err := conn.Call(ctx, method, params, nil)
	if e, ok := proto.AsError(err); ok {
		return e
	}
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, proto.ErrTooLarge) {
		return err
	}
	// Transport and decoder errors must not echo the request or remote text.
	return proto.ErrClosed
}

// callUnqueued is call for git.changes and git.worktrees, which serve
// answers out of order (§6.8): such a request holds up nothing behind it, so
// when ctx ends after it was written, only its answer is given up and the
// connection stays open. A slow answer means a loaded server, where
// restarting serve would throw away all of its work and start it again. A
// request not even written by then is a peer that stopped reading: as with
// callCtx, the connection is closed and serve restarted. result is only
// written when callUnqueued returns nil.
// unqueuedWriteGrace is how long callUnqueued waits, once ctx ended, for a
// write that may have just finished.
const unqueuedWriteGrace = time.Second

func callUnqueued[T any](ctx context.Context, conn *proto.Conn, method string, params any, result *T) error {
	var raw json.RawMessage
	written := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- conn.CallWritten(ctx, method, params, &raw, func() { close(written) }) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		select {
		case err = <-done:
		case <-written:
			// The call returns as soon as it sees ctx end.
			err = <-done
		default:
			// The write may have just ended, its goroutine not yet run on:
			// give it a moment before deciding serve stopped reading.
			grace := time.NewTimer(unqueuedWriteGrace)
			select {
			case err = <-done:
			case <-written:
				err = <-done
			case <-grace.C:
				conn.Close()
				err = ctx.Err()
			}
			grace.Stop()
		}
	}
	if err == nil {
		var decoded T
		if json.Unmarshal(raw, &decoded) != nil {
			// Decoder errors must not echo remote text.
			return proto.ErrClosed
		}
		*result = decoded
		return nil
	}
	if e, ok := proto.AsError(err); ok {
		return e
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, proto.ErrTooLarge) {
		return err
	}
	// Transport errors must not echo the request or remote text.
	return proto.ErrClosed
}

// Hello returns this serve's hello only while it is ready.
func (c *Client) Hello() (proto.ServeHelloResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ready || c.ctx.Err() != nil || connClosed(c.conn) {
		return proto.ServeHelloResult{}, false
	}
	return c.hello, true
}

func connClosed(conn *proto.Conn) bool {
	if conn == nil {
		return true
	}
	select {
	case <-conn.Done():
		return true
	default:
		return false
	}
}

func (c *Client) current() (*proto.Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ready || c.ctx.Err() != nil || connClosed(c.conn) {
		return nil, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	return c.conn, nil
}

// NewSession forwards params without logging input or environment values.
// A disconnection during a call returns proto.ErrClosed;
// an unavailable serve returns not_ready. Remote *proto.Error values pass through.
func (c *Client) NewSession(ctx context.Context, p proto.TmuxNewSessionParams) (proto.TmuxNewSessionResult, error) {
	conn, err := c.current()
	if err != nil {
		return proto.TmuxNewSessionResult{}, err
	}
	var result proto.TmuxNewSessionResult
	err = call(ctx, conn, proto.MethodTmuxNewSession, p, &result)
	return result, err
}

// LaunchSet publishes effective launch settings without logging commands.
// Unlike other RPCs it is available just after hello, alongside subscriptions.
func (c *Client) LaunchSet(ctx context.Context, p proto.LaunchSetParams) (proto.LaunchSetResult, error) {
	conn, err := c.afterHello()
	if err != nil {
		return proto.LaunchSetResult{}, err
	}
	var result proto.LaunchSetResult
	err = call(ctx, conn, proto.MethodLaunchSet, p, &result)
	return result, err
}

// LaunchStart starts or resumes an agent session without logging commands.
// Its readiness and error semantics match NewSession.
func (c *Client) LaunchStart(ctx context.Context, p proto.LaunchStartParams) (proto.LaunchStartResult, error) {
	var result proto.LaunchStartResult
	if err := p.Validate(); err != nil {
		return result, err
	}
	conn, err := c.current()
	if err != nil {
		return result, err
	}
	err = call(ctx, conn, proto.MethodLaunchStart, p, &result)
	return result, err
}

func (c *Client) afterHello() (*proto.Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.helloReady || c.ctx.Err() != nil || connClosed(c.conn) {
		return nil, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	return c.conn, nil
}

// AgentModels reads kind's models on the server for the preset editor
// (§6.27). Its response may come after those of later calls.
func (c *Client) AgentModels(ctx context.Context, kind string) (proto.AgentModelsResult, error) {
	conn, err := c.current()
	if err != nil {
		return proto.AgentModelsResult{}, err
	}
	var result proto.AgentModelsResult
	err = call(ctx, conn, proto.MethodAgentModels, proto.AgentModelsParams{Agent: kind}, &result)
	return result, err
}

// KillSession removes a session. Its error semantics match NewSession.
func (c *Client) KillSession(ctx context.Context, name string) error {
	conn, err := c.current()
	if err != nil {
		return err
	}
	return call(ctx, conn, proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: name}, nil)
}

// KillSessionIdentity ends the session with this ID and creation time, from a
// snapshot, whatever holds its name now.
func (c *Client) KillSessionIdentity(ctx context.Context, name, id, created string) error {
	conn, err := c.current()
	if err != nil {
		return err
	}
	return call(ctx, conn, proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: name, ID: id, Created: created}, nil)
}

// RenameSession renames a session. Its error semantics match NewSession.
func (c *Client) RenameSession(ctx context.Context, name, newName string) error {
	conn, err := c.current()
	if err != nil {
		return err
	}
	return call(ctx, conn, proto.MethodTmuxRename, proto.TmuxRenameParams{Name: name, NewName: newName}, nil)
}

// TmuxSearch finds in a session's pane history, in its copy-mode (protocol
// §6.5). Its error semantics match NewSession.
func (c *Client) TmuxSearch(ctx context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
	conn, err := c.current()
	if err != nil {
		return proto.TmuxSearchResult{}, err
	}
	var r proto.TmuxSearchResult
	err = call(ctx, conn, proto.MethodTmuxSearch, p, &r)
	return r, err
}

// SessionsList lists the agents' conversations on the server (protocol
// §6.7). Their titles and IDs are the server's: untrusted.
func (c *Client) SessionsList(ctx context.Context, p proto.SessionsListParams) ([]proto.AgentSession, error) {
	conn, err := c.current()
	if err != nil {
		return nil, err
	}
	var r proto.SessionsListResult
	if err := call(ctx, conn, proto.MethodSessionsList, p, &r); err != nil {
		return nil, err
	}
	return r.Sessions, nil
}

// call is callCtx with errors that are safe to show.
func call(ctx context.Context, conn *proto.Conn, method string, params, result any) error {
	err := callCtx(ctx, conn, method, params, result)
	if e, ok := proto.AsError(err); ok {
		return e
	}
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, proto.ErrTooLarge) {
		return err
	}
	// Transport and decoder errors must not echo the request or remote text.
	return proto.ErrClosed
}

// Close stops serve and retries, and waits for channel goroutines and callbacks.
// Call it off the UI thread and outside callbacks. It is safe to repeat.
func (c *Client) Close() error {
	c.cancel()
	<-c.done
	return nil
}

// Done closes after shutdown has joined the channel goroutines.
func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) state(kind StateKind, err error) {
	c.report(State{Kind: kind, Err: scrub(err)})
}

func (c *Client) report(s State) {
	c.callbacks.Lock()
	defer c.callbacks.Unlock()
	if c.opts.OnState != nil {
		c.opts.OnState(s)
	}
}

// scrub keeps a *proto.Error's code and drops its text and data, which
// serve wrote, but a protocol mismatch's expected version, a number.
func scrub(err error) error {
	e, ok := proto.AsError(err)
	if !ok {
		return err
	}
	s := proto.Errorf(e.Code, "channel B: %s", proto.ReasonOf(e.Code))
	if v, ok := e.Data["expected"].(int); ok && e.Code == proto.CodeProtocolMismatch {
		s = s.With("expected", v)
	} else if v, ok := e.Data["expected"].(float64); ok && e.Code == proto.CodeProtocolMismatch && v == float64(int(v)) {
		s = s.With("expected", int(v))
	}
	return s
}

func (c *Client) logf(format string, args ...any) {
	c.callbacks.Lock()
	defer c.callbacks.Unlock()
	if c.opts.Logf != nil {
		c.opts.Logf(format, args...)
	}
}
