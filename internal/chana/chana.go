package chana

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"phroura/internal/proto"
)

// Previewer shows a page without taking the keyboard focus or changing the
// chosen tab. ShowPreview runs on a channel goroutine; implementations switch
// to the UI thread themselves and must return when ctx ends.
type Previewer interface {
	ShowPreview(ctx context.Context, p Preview) (warnings []string, err error)
}

// Preview describes a resolved preview request. Title is untrusted text.
type Preview struct {
	ID            string
	URL           string
	AgentURL      string
	Title         string
	Reload        bool
	Remote, Local int
	TunnelID      string
	Origin        proto.Origin
	Session       *proto.SessionInfo
}

// Tunnels supplies connection-owned tunnels. Channel.Close does not close them.
type Tunnels interface {
	Ensure(ctx context.Context, host string, port int, portWait time.Duration) (proto.TunnelInfo, []string, error)
}

// Options configure Start. Session, OnStatus and OnEvent run on channel
// goroutines.
type Options struct {
	// Policy survives reconnects; nil uses defaults without shared grants.
	Policy *Policy
	// SSHAlias is the connection's settings key for persistent grants.
	SSHAlias string
	// OnRequest must enqueue presentation without blocking on the user.
	OnRequest   func(PendingRequest)
	SecretStore func(context.Context, *proto.SessionInfo, proto.SecretRequestParams, *SecretSubmission) (proto.SecretRequestResult, error)
	FileOpener  FileOpener
	DiffOpener  DiffOpener
	Downloader  FileDownloader
	Notifier    Notifier
	Previewer   Previewer
	Tunnels     Tunnels // required when Previewer is set
	// AgentTunnels offers tunnel.open, tunnel.list and tunnel.close.
	AgentTunnels AgentTunnels
	Spawner      Spawner
	SpawnState   *SpawnState
	SpawnPhone   SpawnPhone // optional relay for confirmation cards (§5.8)
	// Picks offers file.pick, with OnRequest: the card of its request
	// uploads what the user chose, then submits a proto.FilePickResult,
	// or a *proto.Error to end the request with.
	Picks bool
	// Copies offers clipboard.write, with OnRequest: the card of its
	// request writes the clipboard as the user clicks Copy, then submits
	// ClipboardCopied (§5.5).
	Copies bool
	// Shots offers preview.screenshot, with Previewer.
	Shots Screenshotter
	// Browser offers browser.attach and browser.handoff, with OnRequest
	// (ADR-0035). The methods are offered while browser control is off
	// too: they say so (§5.3).
	Browser Browser
	Session func(o proto.Origin) *proto.SessionInfo // verified routes only; no display fallback
	// SessionIdentity returns the current snapshot identity of a session, or
	// zero if absent. Like Session, it is called outside Policy's lock.
	SessionIdentity func(name string) SessionIdentity
	// SessionByIdentity finds a browser endpoint's current session by its
	// verified tmux identity. It is called outside Policy's lock.
	SessionByIdentity func(SessionIdentity) *proto.SessionInfo
	// RoutesReady reports whether Session can resolve yet: the terminal
	// knows no session before channel B's first tmux snapshot. Reports
	// that resolve to no session then fail with not_ready instead of being
	// dropped, so the helper caches nothing and reports again (§5.5). Nil
	// is always ready.
	RoutesReady func() bool
	RunDir      string // relative to the remote home; proto.RunDir when empty
	// Server names the server in this process (ADR-0088), the same for
	// each of its connections whatever address it reached: with RunDir it
	// keys the lock that holds a connection's setup apart from the last
	// one's cleanup. Another server's set up meanwhile does not wait.
	Server string
	// OnStatus takes a session.status whose origin resolved to a session
	// (§5.5); without it the method is not offered.
	OnStatus func(Status)
	// OnModel takes an agent.model whose origin resolved to a session, as
	// OnStatus does a status (ADR-0037).
	OnModel func(Model)
	// OnContext receives display-only compaction settings for a resolved session.
	OnContext func(Context)
	OnEvent   func(Event)
	Logf      func(format string, args ...any)
}

// Status is a session.status for Session, as a hook or the CLI reported it.
// Its params are the agent's claims, checked by Validate only: text to
// show as untrusted, an agent session ID to check before it is used.
type Status struct {
	Origin  proto.Origin
	Session proto.SessionInfo
	Params  proto.SessionStatusParams
}

// Model is an agent.model whose origin resolved to a session (§5.5).
type Model struct {
	Origin  proto.Origin
	Session proto.SessionInfo
	Params  proto.AgentModelParams
}

// Event is a request's activity entry. Summary is safe for log lines.
type Event struct {
	Time    time.Time
	Method  string
	Origin  proto.Origin // zero before a successful hello
	Session *proto.SessionInfo
	Err     error
	Summary string // no URL userinfo, query or fragment
	Files   *FileEvent
	Preview *PreviewEvent
	Tunnel  *TunnelEvent
	Spawn   *SpawnEvent
}

// SpawnEvent is what an agent.spawn started: display names and how many
// failed, never a prompt or a command.
type SpawnEvent struct {
	Started []string
	// Children are the successfully started children eligible for automatic splits
	// (NoSplit is false). Started includes all successes. Parent is the caller's
	// tmux id and ParentName its name, for the terminal's layout (ADR-0017).
	Children           []proto.SpawnedChild
	Parent, ParentName string
	Failed             int
	// Reason is the first failure's protocol reason.
	Reason string
}

// PreviewEvent describes decoded preview.open params, including failed requests.
type PreviewEvent struct {
	ID    string // empty until ShowPreview is called
	URL   string // parsed agent URL without userinfo; empty if it did not parse
	Title string
}

// TunnelEvent is the tunnel tunnel.open opened or tunnel.close closed, or
// would have: its ID and local port are unknown when the open failed.
type TunnelEvent struct {
	ID        string
	Target    string // the remote host and port, normalized
	LocalPort int
}

// Timeouts of channel A.
const (
	// idleTimeout closes a connection that sends no hello, or no next
	// request after a response, for this long (§5.1).
	idleTimeout = 5 * time.Second
	// loadTimeout is how long preview.open waits for the page (§5.5).
	loadTimeout = 15 * time.Second
	// cleanupTimeout bounds Close's removal of the socket and the token,
	// including its wait for the run directory's lock.
	cleanupTimeout = 3 * time.Second
	// setupLockWait bounds Start's wait for the run directory's
	// lock, which an earlier channel's setup or cleanup may hold.
	setupLockWait = 30 * time.Second
)

// Channel is the terminal's end of channel A (protocol §5): it listens on
// the server's Unix socket through the SSH connection and serves the
// connections agents make to it.
type Channel struct {
	requestCtx                      context.Context
	requestCancel                   context.CancelFunc
	requestsMu                      sync.Mutex
	requests                        map[string]*pendingRequest
	busy                            map[string]*pendingRequest
	rates                           map[string][]time.Time
	requestWG                       sync.WaitGroup
	confirmTTL, inputTTL, resultTTL time.Duration
	opts                            Options
	token                           string // never logged, never in an error or an Event
	home                            string
	socketPath                      string
	idle                            time.Duration
	loadTimeout                     time.Duration
	// cleanup removes the socket and the token from the server, giving up
	// on the run directory's lock when ctx ends; nil when there is no
	// server, as in tests.
	cleanup func(ctx context.Context) error
	// unreserve frees the socket for another channel A on the same client
	// (see reserveListen) once the listener is closed; nil in tests.
	unreserve func()

	closeOnce sync.Once
	closeErr  error

	wg sync.WaitGroup // the accept loop and the connections

	mu       sync.Mutex
	listener net.Listener
	conns    map[*proto.Conn]struct{}
	closed   bool
}

// newChannel returns a channel that is not listening yet.
func newChannel(opts Options, token string) *Channel {
	if opts.SpawnState == nil {
		opts.SpawnState = &SpawnState{}
	}
	if opts.Policy == nil {
		opts.Policy = &Policy{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Channel{
		requestCtx: ctx, requestCancel: cancel, requests: map[string]*pendingRequest{}, busy: map[string]*pendingRequest{}, rates: map[string][]time.Time{},
		confirmTTL: 10 * time.Minute, inputTTL: 30 * time.Minute, resultTTL: 10 * time.Minute,
		opts:        opts,
		token:       token,
		idle:        idleTimeout,
		loadTimeout: loadTimeout,
		conns:       map[*proto.Conn]struct{}{},
	}
}

// Start sets up channel A on the server (protocol §5.1, terminal
// side) and starts serving it: it makes the run directory (0700), writes a
// new token (0600), removes a stale socket and listens on the socket
// through client. A channel A that replaces an earlier one for the same
// RunDir (a reconnect) may start while the earlier one's Close is still
// running: within this process the two take turns on the server's files, so
// the earlier Close cannot remove the newer channel's socket and token.
// Start waits up to 30 s for that turn; the earlier cleanup's SFTP
// requests end when they are answered or when its SSH client is closed. On
// one client, close a Channel before starting another for the same RunDir:
// Start refuses while one is open (see reserveListen). It does
// blocking I/O: call it off the UI thread. An error means channel A is
// unavailable; the rest of the connection is unaffected.
func Start(client *ssh.Client, opts Options) (*Channel, error) {
	if client == nil {
		return nil, fmt.Errorf("channel A is unavailable: no SSH connection")
	}
	rel, err := runDirOf(opts.RunDir)
	if err != nil {
		return nil, err
	}
	token, err := newToken()
	if err != nil {
		return nil, fmt.Errorf("channel A setup: token: %w", err)
	}
	if opts.Previewer != nil && opts.Tunnels == nil {
		return nil, fmt.Errorf("channel A setup: Previewer requires Tunnels")
	}
	a := newChannel(opts, token)

	// One SFTP session for the setup only: sshd allows few sessions
	// (MaxSessions 10).
	sc, err := sftp.NewClient(client)
	if err != nil {
		return nil, fmt.Errorf("channel A setup: sftp: %w", err)
	}
	defer sc.Close()
	paths, err := serverPathsOf(sc, rel)
	if err != nil {
		return nil, fmt.Errorf("channel A setup: %w", err)
	}
	paths.server = opts.Server
	a.logf("channel A: home %s, run directory %s", paths.home, paths.runDir)
	unreserve, ok := reserveListen(client, paths.socket)
	if !ok {
		return nil, fmt.Errorf("channel A is unavailable: a channel A on this connection already listens on %s; close it first", paths.socket)
	}
	ctx, cancel := context.WithTimeout(context.Background(), setupLockWait)
	defer cancel()
	l, err := claimRunDir(ctx, sc, paths, token, func() (net.Listener, error) {
		l, err := client.ListenUnix(paths.socket)
		if err != nil {
			return nil, fmt.Errorf("channel A is unavailable: the server refused to listen on %s (is AllowStreamLocalForwarding off?): %w", paths.socket, err)
		}
		return l, nil
	})
	if err != nil {
		unreserve()
		return nil, err
	}
	a.home, a.socketPath = paths.home, paths.socket
	a.cleanup = func(ctx context.Context) error { return removeOurs(ctx, client, paths, token) }
	a.unreserve = unreserve
	a.start(l)
	a.logf("channel A: listening on %s", paths.socket)
	return a, nil
}

// start serves the connections l accepts.
func (a *Channel) start(l net.Listener) {
	a.mu.Lock()
	a.listener = l
	a.mu.Unlock()
	a.wg.Add(1)
	go a.acceptLoop(l)
}

func (a *Channel) acceptLoop(l net.Listener) {
	defer a.wg.Done()
	for {
		c := accept(l, a.isClosed, a.logf, "channel A")
		if c == nil {
			return
		}
		a.wg.Add(1) // the loop's own count keeps the counter above zero
		go func() {
			defer a.wg.Done()
			a.serveConn(c)
		}()
	}
}

// SocketPath returns the absolute path of the socket on the server.
func (a *Channel) SocketPath() string { return a.socketPath }

// Home returns the absolute path of the home directory on the server.
func (a *Channel) Home() string { return a.home }

// Close stops listening and closes the live connections, and
// then removes the socket and the token from the server, best effort and
// only while the token there is still this channel's (a newer one may have
// replaced both). The check and the removal take turns with the setup of a
// newer channel A for the same RunDir in this process (see Start),
// so Close may run concurrently with it. Close returns once the channel's
// goroutines have ended, so ShowPreview must return when its context ends;
// it waits at most 3 s more for the removal, which, if its SSH requests are
// stuck, goes on in the background until they end. It does blocking I/O:
// call it off the UI thread. It is safe to call more than once.
func (a *Channel) Close() error {
	a.closeOnce.Do(func() { a.closeErr = a.close() })
	return a.closeErr
}

func (a *Channel) close() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	l := a.listener
	conns := make([]*proto.Conn, 0, len(a.conns))
	for c := range a.conns {
		conns = append(conns, c)
	}
	a.mu.Unlock()

	var err error
	if l != nil {
		err = l.Close()
	}
	if a.unreserve != nil {
		a.unreserve()
	}
	for _, c := range conns {
		c.Close()
	}
	a.closeRequests()
	a.wg.Wait()

	if a.cleanup != nil {
		ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- a.cleanup(ctx) }()
		select {
		case cerr := <-done:
			if cerr != nil {
				a.logf("channel A: cleanup: %v", cerr)
			}
		case <-ctx.Done():
			a.logf("channel A: cleanup: gave up after %v", cleanupTimeout)
		}
	}
	return err
}

func (a *Channel) isClosed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

// track adds a live connection, unless a is closed.
func (a *Channel) track(c *proto.Conn) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false
	}
	a.conns[c] = struct{}{}
	return true
}

func (a *Channel) untrack(c *proto.Conn) {
	a.mu.Lock()
	delete(a.conns, c)
	a.mu.Unlock()
}

func (a *Channel) emit(e Event) {
	err := a.safeError(e.Err)
	e.Err = nil
	b, _ := json.Marshal(e)
	var clean Event
	if json.Unmarshal([]byte(a.safeText(string(b))), &clean) != nil {
		return
	}
	clean.Err = err
	e = clean
	if a.opts.OnEvent != nil {
		a.opts.OnEvent(e)
	}
}

func (a *Channel) logf(format string, args ...any) {
	if a.opts.Logf != nil {
		a.opts.Logf("%s", a.safeText(fmt.Sprintf(format, args...)))
	}
}

// Context is agent.context resolved through its origin (protocol §5.5).
type Context struct {
	Origin  proto.Origin
	Session proto.SessionInfo
	Params  proto.AgentContextParams
}
