package sshx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Dial defaults.
const (
	DefaultTimeout   = 15 * time.Second
	DefaultKeepAlive = 15 * time.Second
	// MaxJumpHosts is the longest ProxyJump list Dial accepts.
	MaxJumpHosts = 8
)

// PassphraseRequest is one ask for an encrypted identity file's passphrase.
type PassphraseRequest struct {
	File    string // the key file's local path
	Target  string // user@host:port of the hop
	Attempt int    // 1 for the first ask; 2 and 3 after an incorrect passphrase
}

// DialOptions are the per-connection settings that do not come from
// ssh_config.
type DialOptions struct {
	// Passphrase returns the passphrase of an encrypted identity file. It
	// runs on a goroutine of its own (never the UI thread; the calls of one
	// Dial never overlap) while the handshake timeout is suspended.
	// Returning an error or an empty passphrase cancels use of the key. The
	// returned slice is zeroed after use. When the dial's ctx is done, Dial
	// returns without waiting for the answer. Nil skips encrypted files.
	// Accessible public keys are offered first; canceling an accepted key
	// aborts with PassphraseError. Old PEM without .pub prompts during loading
	// instead, and cancellation skips that file. Incorrect answers get up to
	// three attempts.
	Passphrase func(PassphraseRequest) ([]byte, error)
	// Keys optionally retains decrypted encrypted keys across dials. Nil disables
	// caching. Share one cache across the initial dial and reconnects.
	Keys *KeyCache
	// HostKeyCallback replaces the known_hosts check on every hop. For
	// tests only.
	HostKeyCallback ssh.HostKeyCallback
	// Timeout bounds the TCP connect plus the SSH handshake of each hop;
	// loading key files, including waiting for Passphrase, does not count.
	// Zero means the hop's ConnectTimeout, else DefaultTimeout.
	Timeout time.Duration
	// KeepAlive is the keepalive interval. Zero means ServerAliveInterval,
	// else DefaultKeepAlive; negative disables keepalives.
	KeepAlive time.Duration
}

// Dial connects and authenticates to the host described by hc, through the
// jump hosts of hc.ProxyJump (resolved with cfg, which may be nil), and
// starts the keepalive. Closing the returned client also closes the jump
// connections. Host keys are checked on every hop (see UnknownHostError and
// HostKeyMismatchError). ctx bounds the dial only: once Dial returns, its
// cancellation no longer affects the connection.
//
// Dial blocks on network I/O: never call it on the UI thread.
func Dial(ctx context.Context, cfg *Config, hc HostConfig, opts DialOptions) (*ssh.Client, error) {
	hc = normalize(hc)
	if hc.Port < 1 || hc.Port > 65535 {
		return nil, fmt.Errorf("ssh: invalid port %d for %s (want 1-65535)", hc.Port, hc.HostName)
	}
	if hc.HostName == "" {
		return nil, errors.New("ssh: no host name")
	}
	if hc.ProxyCommand != "" && !strings.EqualFold(hc.ProxyCommand, "none") {
		return nil, fmt.Errorf("ssh: %s: ProxyCommand is not supported; use ProxyJump", hc.Alias)
	}
	home := ""
	if cfg != nil {
		home = cfg.home
	}
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("ssh: %w", err)
		}
		home = h
	}

	var hops []HostConfig
	if hc.ProxyJump != "" && !strings.EqualFold(hc.ProxyJump, "none") {
		specs, err := parseJumpList(hc.ProxyJump)
		if err != nil {
			return nil, err
		}
		if len(specs) > MaxJumpHosts {
			return nil, fmt.Errorf("ssh: ProxyJump has %d hosts; at most %d are supported", len(specs), MaxJumpHosts)
		}
		for _, s := range specs {
			// A hop's own ProxyJump is ignored: only the target's list
			// counts, which rules out loops.
			h := normalize(cfg.lookup(s.host, s.user, s.port))
			if h.ProxyCommand != "" && !strings.EqualFold(h.ProxyCommand, "none") {
				return nil, fmt.Errorf("ssh: jump host %s: ProxyCommand is not supported; use ProxyJump", h.Alias)
			}
			h.ProxyJump = ""
			hops = append(hops, h)
		}
	}

	// A server closing the connection after a passphrase unlocked a key
	// is most likely sshd's LoginGraceTime (2 minutes by default, often
	// less) running out while the user typed. The key is in the KeyCache
	// now: one more dial asks for nothing, as if the user had been quick.
	hop := func(via *ssh.Client, h HostConfig, jump string) (ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request, error) {
		conn, chans, reqs, err := dialHop(ctx, via, h, jump, home, opts)
		var auth *AuthenticationError
		if errors.As(err, &auth) && auth.unlocked {
			return dialHop(ctx, via, h, jump, home, opts)
		}
		return conn, chans, reqs, err
	}

	var jumps []*ssh.Client
	closeJumps := func() {
		for i := len(jumps) - 1; i >= 0; i-- {
			jumps[i].Close()
		}
	}
	var via *ssh.Client
	for i, h := range hops {
		conn, chans, reqs, err := hop(via, h, h.Alias)
		if err != nil {
			closeJumps()
			return nil, fmt.Errorf("ssh: jump host %d of %d (%s): %w", i+1, len(hops), h.Alias, err)
		}
		via = ssh.NewClient(conn, chans, reqs)
		jumps = append(jumps, via)
	}
	conn, chans, reqs, err := hop(via, hc, "")
	if err != nil {
		closeJumps()
		return nil, err
	}

	if len(jumps) > 0 {
		cc := &chainConn{Conn: conn, jumps: jumps}
		go func() {
			// The target went away on its own: drop the jump connections.
			cc.Conn.Wait()
			cc.closeJumps()
		}()
		conn = cc
	}
	client := ssh.NewClient(conn, chans, reqs)

	interval := opts.KeepAlive
	if interval == 0 {
		interval = hc.ServerAliveInterval
	}
	if interval == 0 {
		interval = DefaultKeepAlive
	}
	if interval > 0 {
		startKeepAlive(client, interval, hc.ServerAliveCountMax)
	}
	return client, nil
}

// normalize fills the defaults Lookup would have filled, for a HostConfig
// built by hand.
func normalize(hc HostConfig) HostConfig {
	if hc.HostName == "" {
		hc.HostName = hc.Alias
	}
	if hc.Alias == "" {
		hc.Alias = hc.HostName
	}
	if hc.User == "" {
		hc.User = localUser()
	}
	if hc.Port == 0 {
		hc.Port = DefaultPort
	}
	if hc.ServerAliveCountMax <= 0 {
		hc.ServerAliveCountMax = DefaultServerAliveCountMax
	}
	return hc
}

// dialHop opens the transport to hc, directly (via == nil) or through via,
// and runs the SSH handshake on it.
func dialHop(ctx context.Context, via *ssh.Client, hc HostConfig, jump, home string, opts DialOptions) (ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request, error) {
	// known_hosts names are lower case (OpenSSH lowercases host names).
	addr := net.JoinHostPort(strings.ToLower(hc.HostName), strconv.Itoa(hc.Port))
	keyAddr := addr
	if hc.HostKeyAlias != "" {
		// OpenSSH uses the alias without the dialed port. Port 22 makes
		// knownhosts.Normalize retain that name without adding a port.
		keyAddr = net.JoinHostPort(strings.ToLower(hc.HostKeyAlias), "22")
	}
	target := hc.User + "@" + addr

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = hc.ConnectTimeout
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	hostKey := &hostKeyCheck{callback: opts.HostKeyCallback}
	if hostKey.callback == nil {
		files := hc.UserKnownHostsFiles
		if len(files) == 0 {
			files = defaultKnownHostsFiles(home)
		}
		var err error
		if hostKey, err = newHostKeyCheck(keyAddr, files); err != nil {
			return nil, nil, nil, err
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, nil, nil, fmt.Errorf("ssh: connect to %s: %w", addr, err)
	}
	deadline := time.Now().Add(timeout)
	dctx, cancel := context.WithDeadline(ctx, deadline)
	var conn net.Conn
	var err error
	if via == nil {
		var d net.Dialer
		conn, err = d.DialContext(dctx, "tcp", addr)
	} else {
		conn, err = via.DialContext(dctx, "tcp", addr)
	}
	cancel()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, nil, fmt.Errorf("ssh: connect to %s: %w", addr, ctxErr)
		}
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return nil, nil, nil, &ConnectError{Addr: addr, Timeout: true, Duration: timeout, Err: errors.Join(context.DeadlineExceeded, err)}
		}
		if networkDialError(err, via != nil) {
			return nil, nil, nil, &ConnectError{Addr: addr, Err: err}
		}
		return nil, nil, nil, fmt.Errorf("ssh: connect to %s: %w", addr, err)
	}

	closeConn := conn.Close
	if via != nil {
		closeConn = func() error {
			// A channel close needs the jump's reply to unblock reads.
			// Drop the transport first, before a channel write can block.
			via.Close()
			return conn.Close()
		}
	}
	handshakeCtx, stopHandshake := context.WithCancel(ctx)
	defer stopHandshake()
	guard := newHandshakeGuard(ctx, func() error {
		stopHandshake() // Agent I/O must stop along with the SSH transport.
		return closeConn()
	}, time.Until(deadline))
	files := hc.IdentityFiles
	if len(files) == 0 {
		files = defaultIdentityFiles(home)
	}
	ids := &identities{
		ctx:            handshakeCtx,
		agentPath:      identityAgentPath(hc.IdentityAgent),
		identitiesOnly: hc.IdentitiesOnly,
		target:         target,
		files:          files,
		passphrase:     opts.Passphrase,
		keys:           opts.Keys,
		pause:          guard.pause,
		resume:         guard.resume,
	}
	defer ids.closeAgent()
	// Rekeys run on x/crypto's transport goroutine, even while authentication
	// is returning an error. All accesses to this progress record need the lock.
	var hostMu sync.Mutex
	var hostErr error
	var authStarted bool
	config := &ssh.ClientConfig{
		User:         hc.User,
		AuthCallback: ids.nextAuth,
		HostKeyCallback: func(_ string, remote net.Addr, key ssh.PublicKey) error {
			err := hostKey.callback(keyAddr, remote, key)
			var unknown *UnknownHostError
			var mismatch *HostKeyMismatchError
			switch {
			case errors.As(err, &unknown):
				// A callback may reuse its error, so copy it first.
				detail := *unknown
				if hc.HostKeyAlias != "" {
					// Keep the configured route in the suggested command,
					// including ProxyJump.
					detail.SSHAlias = hc.Alias
				}
				if opts.HostKeyCallback != nil {
					detail.File = ""
				}
				detail.Jump = jump
				detail.Strict = strings.EqualFold(hc.StrictHostKeyChecking, "yes")
				err = &detail
			case errors.As(err, &mismatch):
				detail := *mismatch
				detail.Jump = jump
				err = &detail
			}
			hostMu.Lock()
			if err != nil && hostErr == nil {
				hostErr = err
			}
			if err == nil {
				// Conservative boundary: the first key exchange has passed
				// host verification; "none" authentication can follow.
				authStarted = true
			}
			hostMu.Unlock()
			return err
		},
		HostKeyAlgorithms: hostKey.algorithms,
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	timedOut, canceled := guard.finish()
	if err == nil && (timedOut || canceled) {
		// The guard fired just as the handshake completed and closed the
		// connection under it.
		c.Close()
		err = errors.New("closed")
	}
	if err == nil {
		return c, chans, reqs, nil
	}
	conn.Close()

	hostMu.Lock()
	keyErr, started := hostErr, authStarted
	hostMu.Unlock()
	var noID *NoIdentityError
	var passphrase *PassphraseError
	switch {
	case canceled:
		return nil, nil, nil, fmt.Errorf("ssh: connect to %s: %w", addr, ctx.Err())
	case keyErr != nil:
		return nil, nil, nil, keyErr
	case timedOut:
		return nil, nil, nil, &ConnectError{Addr: addr, Timeout: true, Duration: timeout, AuthStarted: started, Err: errors.Join(context.DeadlineExceeded, unwrapHandshake(err))}
	case errors.As(ids.err, &passphrase):
		return nil, nil, nil, passphrase
	case errors.As(ids.err, &noID):
		return nil, nil, nil, noID
	case ids.err != nil:
		return nil, nil, nil, fmt.Errorf("ssh: connect to %s: %w", addr, ids.err)
	case started:
		return nil, nil, nil, &AuthenticationError{Target: target, Files: ids.used, Err: unwrapHandshake(err), unlocked: ids.unlocked && closedByServer(err)}
	default:
		return nil, nil, nil, &HandshakeError{Addr: addr, Err: unwrapHandshake(err)}
	}
}

// HandshakeError is a failure of the SSH handshake before authentication
// can begin: the connection closed or reset during the version or initial key
// exchange, or the two sides share no algorithm. It is never used after the
// first successful host key check, even when the publickey callback was never
// called: the server may already have received "none" authentication. Retrying
// a HandshakeError therefore cannot count as a failed login on the failed hop.
type HandshakeError struct {
	Addr string // host:port of the hop
	Err  error
}

func (e *HandshakeError) Error() string {
	return fmt.Sprintf("ssh: handshake with %s failed: %v", e.Addr, e.Err)
}

func (e *HandshakeError) Unwrap() error { return e.Err }

// closedByServer reports a transport that ended without an SSH reason, as
// when sshd exits on LoginGraceTime. A rejection or a disconnect message
// (such as too many authentication failures) is not one.
func closedByServer(err error) bool {
	var op *net.OpError
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &op)
}

// unwrapHandshake strips x/crypto's "ssh: handshake failed:" prefix, which
// the callers' messages already convey.
func unwrapHandshake(err error) error {
	if strings.HasPrefix(err.Error(), "ssh: handshake failed: ") {
		if inner := errors.Unwrap(err); inner != nil {
			return inner
		}
	}
	return err
}

// networkDialError admits only recognized transport failures. A channel-open
// policy/resource rejection or a malformed address needs intervention, not retry.
func networkDialError(err error, via bool) bool {
	var addr *net.AddrError
	var parse *net.ParseError
	if errors.As(err, &addr) || errors.As(err, &parse) {
		return false
	}
	if via {
		var channel *ssh.OpenChannelError
		if errors.As(err, &channel) {
			return channel.Reason == ssh.ConnectionFailed
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
			return true
		}
		var op *net.OpError
		return errors.As(err, &op) && (op.Op == "read" || op.Op == "write")
	}
	var dns *net.DNSError
	var op *net.OpError
	return errors.As(err, &dns) || (errors.As(err, &op) && op.Op == "dial")
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// handshakeGuard closes the connection when the handshake overruns its
// budget or ctx is done. Channel connections from a jump host do not support
// deadlines, so the guard closes instead of setting one. The budget can be
// suspended while the user is asked for a passphrase.
type handshakeGuard struct {
	closeConn func() error
	stopCtx   func() bool

	mu        sync.Mutex
	deadline  time.Time
	remaining time.Duration
	timer     *time.Timer
	gen       int
	paused    bool
	done      bool
	timedOut  bool
	canceled  bool
}

func newHandshakeGuard(ctx context.Context, closeConn func() error, budget time.Duration) *handshakeGuard {
	g := &handshakeGuard{closeConn: closeConn}
	g.mu.Lock()
	g.arm(budget)
	g.mu.Unlock()
	g.stopCtx = context.AfterFunc(ctx, g.cancel)
	return g
}

// arm starts a fresh timer; mu must be held. A timer from an earlier arming
// that fires late is ignored thanks to gen.
func (g *handshakeGuard) arm(budget time.Duration) {
	g.gen++
	gen := g.gen
	g.deadline = time.Now().Add(budget)
	g.timer = time.AfterFunc(max(budget, 0), func() { g.expire(gen) })
}

func (g *handshakeGuard) expire(gen int) {
	g.mu.Lock()
	if g.done || g.paused || gen != g.gen || g.timedOut || g.canceled {
		g.mu.Unlock()
		return
	}
	g.timedOut = true
	g.mu.Unlock()
	g.closeConn()
}

func (g *handshakeGuard) cancel() {
	g.mu.Lock()
	if g.done || g.timedOut || g.canceled {
		g.mu.Unlock()
		return
	}
	g.canceled = true
	g.mu.Unlock()
	g.closeConn()
}

func (g *handshakeGuard) pause() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.done || g.paused || g.timedOut || g.canceled {
		return
	}
	g.paused = true
	g.timer.Stop()
	g.remaining = time.Until(g.deadline)
}

func (g *handshakeGuard) resume() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.paused {
		return
	}
	g.paused = false
	if g.done || g.timedOut || g.canceled {
		return
	}
	// Leave the server a moment to answer after a long prompt.
	g.arm(max(g.remaining, 2*time.Second))
}

// finish stops the guard and reports whether it fired.
func (g *handshakeGuard) finish() (timedOut, canceled bool) {
	g.mu.Lock()
	g.done = true
	g.timer.Stop()
	timedOut, canceled = g.timedOut, g.canceled
	g.mu.Unlock()
	g.stopCtx()
	return timedOut, canceled
}

// chainConn is the target connection of a ProxyJump chain: closing it also
// closes the jump connections, last hop first.
type chainConn struct {
	ssh.Conn
	jumps []*ssh.Client
	once  sync.Once
}

func (c *chainConn) Close() error {
	err := c.Conn.Close()
	c.closeJumps()
	return err
}

func (c *chainConn) closeJumps() {
	c.once.Do(func() {
		for i := len(c.jumps) - 1; i >= 0; i-- {
			c.jumps[i].Close()
		}
	})
}

// jumpSpec is one ProxyJump hop: "[user@]host[:port]" or ssh://... .
type jumpSpec struct {
	user string
	host string
	port int
}

// parseJumpList parses a comma-separated ProxyJump value.
func parseJumpList(s string) ([]jumpSpec, error) {
	var specs []jumpSpec
	for _, part := range strings.Split(s, ",") {
		spec, err := parseJump(strings.TrimSpace(part))
		if err != nil {
			return nil, fmt.Errorf("bad ProxyJump %q: %w", s, err)
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func parseJump(s string) (jumpSpec, error) {
	var spec jumpSpec
	s = strings.TrimPrefix(s, "ssh://")
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		spec.user, s = s[:i], s[i+1:]
		if spec.user == "" {
			return spec, errors.New("empty user")
		}
	}
	port := ""
	switch {
	case strings.HasPrefix(s, "["):
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return spec, errors.New("missing ]")
		}
		spec.host, s = s[1:end], s[end+1:]
		if s != "" {
			if !strings.HasPrefix(s, ":") {
				return spec, errors.New("garbage after ]")
			}
			port = s[1:]
		}
	case strings.Count(s, ":") == 1:
		spec.host, port, _ = strings.Cut(s, ":")
	default:
		// No port, or a bare IPv6 address.
		spec.host = s
	}
	if spec.host == "" {
		return spec, errors.New("empty host")
	}
	if port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return spec, fmt.Errorf("bad port %q", port)
		}
		spec.port = p
	}
	return spec, nil
}
