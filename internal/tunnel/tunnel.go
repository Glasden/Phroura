package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/proto"
)

// Dialer opens connections from the server's end. *ssh.Client is one: its
// Dial opens a direct-tcpip channel. Tests use a fake.
type Dialer interface {
	Dial(network, addr string) (net.Conn, error)
}

// target is a normalized server host and port, independent of the local port.
type target struct {
	host string
	port int
}

// NormalizeHost validates a remote forwarding target without resolving DNS:
// a literal IP or a host name, "0.0.0.0" and "::" standing for loopback.
func NormalizeHost(host string) (string, error) { return normalizeHost(host) }

func normalizeHost(host string) (string, error) {
	h, err := proto.NormalizeHost(host)
	if err != nil {
		return "", err
	}
	return h, nil
}

// portRetry is how often a port that is not listening yet is tried again
// (protocol §5.5, preview.open 4).
const portRetry = 500 * time.Millisecond

// dialWait bounds a channel open when the server does not answer it.
const dialWait = 10 * time.Second

// Manager owns local loopback listeners, one per normalized server host and port.
type Manager struct {
	d        Dialer
	logf     func(format string, args ...any)
	retry    time.Duration
	dialWait time.Duration

	done chan struct{} // closed by Close: ends waits for ports
	wg   sync.WaitGroup

	mu      sync.Mutex
	byPort  map[target]*tunnel
	nextID  int
	closed  bool
	waits   map[target]map[*pending]struct{}
	changed func()
}

// tunnel forwards connections to its local listeners to remoteAddr on the
// server. Its session is guarded by Manager.mu; fields below mu by its own lock.
type tunnel struct {
	n          int    // the number in id
	id         string // "tn_<n>"
	remotePort int
	remoteHost string
	source     Source
	session    string
	orphaned   bool // its session is gone: Tag gives it no other
	ctx        context.Context
	cancel     context.CancelFunc
	changed    func()
	localPort  int
	preferred  int // the local port asked for
	listeners  []net.Listener

	mu         sync.Mutex
	active     int    // accepted local connections; remote halves do not count
	remoteAddr string // as dialed on the server: 127.0.0.1:<port> or [::1]:<port>
	conns      map[net.Conn]struct{}
	closed     bool
}

// New returns a manager forwarding through d. A nil logf disables logging.
func New(d Dialer, logf func(format string, args ...any)) *Manager {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Manager{
		d:        d,
		logf:     logf,
		retry:    portRetry,
		dialWait: dialWait,
		done:     make(chan struct{}),
		byPort:   map[target]*tunnel{},
		waits:    map[target]map[*pending]struct{}{},
	}
}

// Ensure returns the tunnel to remotePort on the server, which it opens
// unless one is open, with the warnings preview.open adds for it. It waits
// up to portWait for the port to listen: one try when portWait is 0. The
// port is tried when a tunnel is open too, so that a server that is still
// starting gets its portWait.
// Channel A uses this entry point; app callers use EnsureFrom to name a source.
func (ts *Manager) Ensure(ctx context.Context, host string, remotePort int, portWait time.Duration) (proto.TunnelInfo, []string, error) {
	return ts.EnsureFrom(ctx, host, remotePort, portWait, Agent, "")
}

// EnsureFrom records the first creator atomically with publishing a new tunnel.
func (ts *Manager) EnsureFrom(ctx context.Context, host string, remotePort int, portWait time.Duration, source Source, session string) (proto.TunnelInfo, []string, error) {
	return ts.Open(ctx, Request{Host: host, RemotePort: remotePort, PortWait: portWait, Source: source, Session: session})
}

// Request describes a tunnel to open or reuse.
type Request struct {
	Host       string
	RemotePort int
	// LocalPort is the local port to try first, the remote port's number
	// when 0; a taken one gives way to a port the system picks, with a
	// warning (protocol §5.5 tunnel.open).
	LocalPort int
	PortWait  time.Duration
	Source    Source
	Session   string
	// Remote lets an agent's tunnel reach past the server's loopback,
	// which only tunnel.open's confirmation by the user allows (§5.3).
	Remote bool
}

// Open returns the tunnel to r's host and port on the server, opening one
// unless one is open, with its warnings; as Ensure, it tries the port
// first, for up to r.PortWait.
func (ts *Manager) Open(ctx context.Context, r Request) (proto.TunnelInfo, []string, error) {
	host, remotePort, source, session := r.Host, r.RemotePort, r.Source, r.Session
	// Only the user's own tunnels and the ones an agent had the user
	// confirm reach past the server's loopback (protocol §5.3); ports found
	// listening are the server's own. One definition of loopback for
	// preview.open and tunnels (§5.5), on the host as given.
	if source != User && !(source == Agent && r.Remote) && !proto.IsLoopbackHost(host) {
		return proto.TunnelInfo{}, nil, proto.Errorf(proto.CodeInvalidParams, "host must be loopback")
	}
	host, err := normalizeHost(host)
	if err != nil {
		return proto.TunnelInfo{}, nil, err
	}
	if remotePort < 1 || remotePort > 65535 {
		return proto.TunnelInfo{}, nil, proto.Errorf(proto.CodeInvalidParams, "invalid port")
	}
	preferred := r.LocalPort
	if preferred == 0 {
		preferred = remotePort
	}
	if preferred < 1 || preferred > 65535 {
		return proto.TunnelInfo{}, nil, proto.Errorf(proto.CodeInvalidParams, "invalid local port")
	}
	if source != Agent && source != User && source != Auto {
		return proto.TunnelInfo{}, nil, proto.Errorf(proto.CodeInvalidParams, "invalid source")
	}
	if source != Agent {
		session = ""
	}
	key := target{host, remotePort}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := &pending{cancel: cancel, session: session}
	ts.mu.Lock()
	if ts.closed {
		ts.mu.Unlock()
		return proto.TunnelInfo{}, nil, errTunnelsClosed()
	}
	if ts.waits[key] == nil {
		ts.waits[key] = map[*pending]struct{}{}
	}
	ts.waits[key][w] = struct{}{}
	ts.mu.Unlock()
	defer func() {
		ts.mu.Lock()
		delete(ts.waits[key], w)
		if len(ts.waits[key]) == 0 {
			delete(ts.waits, key)
		}
		ts.mu.Unlock()
	}()
	remoteAddr, err := ts.probe(ctx, host, remotePort, r.PortWait)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return proto.TunnelInfo{}, nil, err
	}

	ts.mu.Lock()
	defer func() { ts.mu.Unlock(); ts.notify() }()
	if ts.closed || ctx.Err() != nil {
		return proto.TunnelInfo{}, nil, errTunnelsClosed()
	}
	if t, ok := ts.byPort[key]; ok {
		// The server may have moved between 127.0.0.1 and ::1 (a dev
		// server restarted): follow where it listens now.
		t.mu.Lock()
		if t.remoteAddr != remoteAddr {
			ts.logf("tunnel %s: remote %s -> %s", t.id, t.remoteAddr, remoteAddr)
			t.remoteAddr = remoteAddr
		}
		t.mu.Unlock()
		warnings := t.warnings()
		if r.LocalPort != 0 && r.LocalPort != t.localPort {
			warnings = append(warnings, fmt.Sprintf("reused tunnel %s, which listens on local port %d", t.id, t.localPort))
		}
		return t.info(false), warnings, nil
	}
	ls, localPort, err := listenLocal(preferred)
	if err != nil {
		return proto.TunnelInfo{}, nil, proto.Errorf(proto.CodeTunnelFailed, "cannot listen on a local port: %v", err)
	}
	ts.nextID++
	tunnelCtx, tunnelCancel := context.WithCancel(context.Background())
	t := &tunnel{
		n:          ts.nextID,
		id:         "tn_" + strconv.Itoa(ts.nextID),
		remotePort: remotePort,
		remoteHost: host,
		source:     source,
		session:    w.session, // as sessions changed while it waited
		orphaned:   w.orphaned,
		ctx:        tunnelCtx,
		cancel:     tunnelCancel,
		changed:    ts.notify,
		remoteAddr: remoteAddr,
		localPort:  localPort,
		preferred:  preferred,
		listeners:  ls,
		conns:      map[net.Conn]struct{}{},
	}
	ts.byPort[key] = t
	for _, l := range ls {
		ts.wg.Add(1)
		go ts.acceptLoop(t, l)
	}
	ts.logf("tunnel %s: local %s -> remote %s", t.id, listenAddrs(ls), remoteAddr)
	return t.info(true), t.warnings(), nil
}

// probe returns the address the server listens on for port, trying
// 127.0.0.1 and then ::1, again every ts.retry until wait has passed.
func (ts *Manager) probe(ctx context.Context, host string, port int, wait time.Duration) (string, error) {
	p := strconv.Itoa(port)
	addrs := []string{net.JoinHostPort(host, p)}
	if host == "localhost" {
		addrs = []string{net.JoinHostPort("127.0.0.1", p), net.JoinHostPort("::1", p)}
	}
	deadline := time.Now().Add(wait)
	for {
		for _, addr := range addrs {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			select {
			case <-ts.done:
				return "", errTunnelsClosed()
			default:
			}
			later := time.Now().Add(ts.dialWait)
			if deadline.After(later) {
				later = deadline
			}
			dialCtx, cancel := context.WithDeadline(ctx, later)
			c, err := ts.dial(dialCtx, addr)
			cancel()
			if err == nil {
				c.Close()
				return addr, nil
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			select {
			case <-ts.done:
				return "", errTunnelsClosed()
			default:
			}
			if errors.Is(dialCtx.Err(), context.DeadlineExceeded) {
				return "", proto.Errorf(proto.CodeTunnelFailed, "the server did not answer the port forwarding request")
			}
			if prohibited(err) {
				return "", proto.Errorf(proto.CodeTunnelFailed, "the server refused to forward ports (direct-tcpip)")
			}
		}
		left := time.Until(deadline)
		if left <= 0 {
			return "", proto.Errorf(proto.CodePortNotListening, "remote port %d is not listening", port)
		}
		timer := time.NewTimer(min(ts.retry, left))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-ts.done:
			timer.Stop()
			return "", errTunnelsClosed()
		}
	}
}

// dial lets a canceled request (or Close) stop waiting even while the SSH
// server has not answered the channel open. A late connection is closed.
func (ts *Manager) dial(ctx context.Context, addr string) (net.Conn, error) {
	type result struct {
		conn net.Conn
		err  error
	}
	ready := make(chan result)
	go func() {
		c, err := ts.d.Dial("tcp", addr)
		select {
		case ready <- result{c, err}:
		case <-ctx.Done():
			if c != nil {
				c.Close()
			}
		case <-ts.done:
			if c != nil {
				c.Close()
			}
		}
	}()
	select {
	case r := <-ready:
		return r.conn, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-ts.done:
		return nil, errTunnelsClosed()
	}
}

// prohibited reports whether the server refused a direct-tcpip channel as
// a matter of policy (AllowTcpForwarding no), not because nothing listens.
func prohibited(err error) bool {
	var oce *ssh.OpenChannelError
	return errors.As(err, &oce) && oce.Reason == ssh.Prohibited
}

func errTunnelsClosed() *proto.Error {
	return proto.Errorf(proto.CodeTunnelFailed, "tunnels are closed")
}

// listenLocal listens on loopback addresses only (AGENTS.md invariant 5):
// on 127.0.0.1 and, when this machine has IPv6 loopback, on ::1, both on
// port, or both on a port the system picks when port is taken on either.
// "localhost" resolves to both addresses, so a port free on 127.0.0.1 but
// taken on ::1 by another program could send the preview to that program.
// It returns the listeners and their port.
func listenLocal(port int) ([]net.Listener, int, error) {
	v6 := hasIPv6Loopback()
	if ls, err := listenPair(port, v6); err == nil {
		return ls, portOf(ls[0]), nil
	}
	var err error
	for range 5 { // a port free on 127.0.0.1 may be taken on ::1
		var ls []net.Listener
		if ls, err = listenPair(0, v6); err == nil {
			return ls, portOf(ls[0]), nil
		}
	}
	l, err4 := listenLoopback("tcp4", "127.0.0.1", 0)
	if err4 != nil {
		return nil, 0, err
	}
	return []net.Listener{l}, portOf(l), nil
}

// listenPair listens on port on 127.0.0.1 and, when v6, on the same port on
// ::1. Port 0 takes the port the system picks for 127.0.0.1.
func listenPair(port int, v6 bool) ([]net.Listener, error) {
	l4, err := listenLoopback("tcp4", "127.0.0.1", port)
	if err != nil {
		return nil, err
	}
	if !v6 {
		return []net.Listener{l4}, nil
	}
	l6, err := listenLoopback("tcp6", "::1", portOf(l4))
	if err != nil {
		l4.Close()
		return nil, err
	}
	return []net.Listener{l4, l6}, nil
}

// hasIPv6Loopback reports whether this machine can listen on ::1.
func hasIPv6Loopback() bool {
	l, err := listenLoopback("tcp6", "::1", 0)
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// listenLoopback listens on host, which must be a loopback address.
func listenLoopback(network, host string, port int) (net.Listener, error) {
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("refusing to listen on non-loopback address %s", host)
	}
	return net.Listen(network, net.JoinHostPort(host, strconv.Itoa(port)))
}

func portOf(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }

func listenAddrs(ls []net.Listener) string {
	s := ""
	for i, l := range ls {
		if i > 0 {
			s += ", "
		}
		s += l.Addr().String()
	}
	return s
}

// acceptLoop forwards the connections l accepts until l is closed.
func (ts *Manager) acceptLoop(t *tunnel, l net.Listener) {
	defer ts.wg.Done()
	for {
		c := accept(l, t.isClosed, ts.logf, "tunnel "+t.id)
		if c == nil {
			return
		}
		if !t.track(c, true) {
			c.Close()
			continue
		}
		ts.wg.Add(1) // the loop's own count keeps the counter above zero
		go ts.forward(t, c)
	}
}

// accept returns the next connection of l, going on after errors that leave
// l usable. It returns nil once l is closed or has ended.
func accept(l net.Listener, closed func() bool, logf func(string, ...any), name string) net.Conn {
	for {
		c, err := l.Accept()
		if err == nil {
			return c
		}
		if closed() {
			return nil
		}
		if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
			logf("%s: listener ended: %v", name, err)
			return nil
		}
		logf("%s: accept: %v", name, err)
		time.Sleep(100 * time.Millisecond)
	}
}

// forward joins local to a new connection to the tunnel's remote address.
func (ts *Manager) forward(t *tunnel, local net.Conn) {
	defer ts.wg.Done()
	defer t.untrack(local, true)
	t.mu.Lock()
	addr := t.remoteAddr
	t.mu.Unlock()
	remote, err := ts.dial(t.ctx, addr)
	if err != nil {
		local.Close()
		if !t.isClosed() {
			ts.logf("tunnel %s: dial %s: %v", t.id, addr, err)
		}
		return
	}
	if !t.track(remote, false) {
		remote.Close()
		local.Close()
		return
	}
	defer t.untrack(remote, false)
	join(local, remote)
}

// join copies a to b and b to a. When one direction ends cleanly it
// half-closes the other end's writing side, so that a request whose sender
// shut down writing still gets its response; when it fails, or the
// connection cannot half-close, it closes both. Both are closed when it
// returns.
func join(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	copyHalf := func(dst, src net.Conn) {
		defer wg.Done()
		_, err := io.Copy(dst, src)
		cw, ok := dst.(interface{ CloseWrite() error })
		if err != nil || !ok || cw.CloseWrite() != nil {
			a.Close()
			b.Close()
		}
	}
	go copyHalf(a, b)
	go copyHalf(b, a)
	wg.Wait()
	a.Close()
	b.Close()
}

// track adds a live connection, unless t is closed.
func (t *tunnel) track(c net.Conn, local bool) bool {
	t.mu.Lock()
	defer func() { t.mu.Unlock(); t.changed() }()
	if t.closed {
		return false
	}
	t.conns[c] = struct{}{}
	if local {
		t.active++
	}
	return true
}

func (t *tunnel) untrack(c net.Conn, local bool) {
	t.mu.Lock()
	delete(t.conns, c)
	if local {
		t.active--
	}
	t.mu.Unlock()
	t.changed()
}

func (t *tunnel) isClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

// close closes the listeners and the live connections.
func (t *tunnel) close() {
	t.mu.Lock()
	t.closed = true
	t.cancel()
	conns := make([]net.Conn, 0, len(t.conns))
	for c := range t.conns {
		conns = append(conns, c)
	}
	t.mu.Unlock()
	for _, l := range t.listeners {
		l.Close()
	}
	for _, c := range conns {
		c.Close()
	}
}

func (t *tunnel) info(created bool) proto.TunnelInfo {
	return proto.TunnelInfo{ID: t.id, RemotePort: t.remotePort, LocalPort: t.localPort, Created: created}
}

func (t *tunnel) warnings() []string {
	switch {
	case t.localPort == t.preferred:
		return nil
	case t.preferred == t.remotePort:
		return []string{fmt.Sprintf("local port differs from remote (%d -> %d); hard-coded callback URLs may break", t.remotePort, t.localPort)}
	}
	return []string{fmt.Sprintf("local port %d is taken; using %d", t.preferred, t.localPort)}
}

// List returns the open tunnels in the order they were opened, with
// Created false.
func (ts *Manager) List() []proto.TunnelInfo {
	ts.mu.Lock()
	all := make([]*tunnel, 0, len(ts.byPort))
	for _, t := range ts.byPort {
		all = append(all, t)
	}
	ts.mu.Unlock()
	sort.Slice(all, func(i, j int) bool { return all[i].n < all[j].n })
	infos := make([]proto.TunnelInfo, len(all))
	for i, t := range all {
		infos[i] = t.info(false)
	}
	return infos
}

// Close(ids...) closes those tunnels and cancels pending Ensure calls to their
// targets. Close() shuts down the manager and waits for all forwarding loops.
func (ts *Manager) Close(ids ...string) {
	if len(ids) > 0 {
		for _, id := range ids {
			ts.closeID(id)
		}
		return
	}
	ts.mu.Lock()
	if ts.closed {
		ts.mu.Unlock()
		ts.wg.Wait()
		return
	}
	ts.closed = true
	for _, waits := range ts.waits {
		for w := range waits {
			w.cancel()
		}
	}
	close(ts.done)
	all := make([]*tunnel, 0, len(ts.byPort))
	for _, t := range ts.byPort {
		all = append(all, t)
	}
	clear(ts.byPort)
	ts.mu.Unlock()
	ts.notify()
	for _, t := range all {
		t.close()
	}
	ts.wg.Wait()
}
