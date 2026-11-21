// Package cdpgate is the terminal's CDP gateway for browser control
// (ADR-0035, protocol §5.7). agent-browser on the server connects to an
// endpoint through an SSH remote forward; the gateway shows it a browser
// that has only the endpoint's tabs, lets its commands through method by
// method, applies the terminal's address rules, and holds its commands and
// events while the user drives a tab. The browser itself is WebView2's
// DevTools port on this machine's loopback, which never leaves it.
//
// An endpoint's token is the only door to it: it never goes into a log, an
// error message or anything else the gateway writes (AGENTS.md invariant 3).
package cdpgate

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Limits of an endpoint (protocol §5.7).
const (
	MaxConns = 8 // client connections at a time
	MaxTabs  = 8
)

// callTimeout bounds the gateway's own commands to the browser and the
// Host's work for one command.
const callTimeout = 15 * time.Second

// pathPrefix is where endpoints are, followed by the token.
const pathPrefix = "/devtools/browser/"

// Control says who drives a tab.
type Control int

const (
	Agent Control = iota // the client's commands reach the tab
	User                 // they fail, and the tab's events are not sent
)

func (c Control) String() string {
	if c == User {
		return "user"
	}
	return "agent"
}

// Host is what the gateway needs of the terminal. Its methods run on the
// gateway's goroutines, never the UI thread, and may block up to the
// context's deadline.
type Host interface {
	// Upstream returns the WebSocket URL of the whole browser: WebView2's
	// DevTools port on loopback.
	Upstream(ctx context.Context) (string, error)
	// NewTab makes a tab in the right pane for ep, without showing it
	// (protocol §5.6), loads load (a URL CheckURL returned, or "" for a
	// blank page) and returns the tab's target ID.
	NewTab(ctx context.Context, ep *Endpoint, load string) (targetID string, err error)
	// CloseTab closes a tab of ep.
	CloseTab(ep *Endpoint, targetID string)
	// CheckURL applies §5.7's address rules to a URL a client's command
	// gives, and returns the URL to load: a loopback one goes through a
	// tunnel and may change port. Its error's message is what the client
	// is told and must start with "Phroura: ".
	CheckURL(ctx context.Context, ep *Endpoint, raw string) (load string, err error)
	// Reachable reports whether ep's tabs may reach raw without asking:
	// the rules navigations outside commands follow (a loopback port only
	// when it is a tunnel's, a local network host only once allowed). It
	// must not block: it decides the requests whose bodies and events the
	// gateway keeps from the client.
	Reachable(ep *Endpoint, raw string) bool
}

// Gateway serves the endpoints of one SSH connection on its forward.
type Gateway struct {
	host Host
	logf func(format string, args ...any)

	mu        sync.Mutex
	endpoints []*Endpoint
	closed    bool
}

// New returns a gateway whose tabs host makes. logf may be nil.
func New(host Host, logf func(format string, args ...any)) *Gateway {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Gateway{host: host, logf: logf}
}

// ErrClosed is returned for a gateway or an endpoint that is closed.
var ErrClosed = errors.New("cdpgate: closed")

// NewEndpoint makes an endpoint with a new token. owner is the terminal's
// name for whose it is, for its own bookkeeping and log lines.
func (g *Gateway) NewEndpoint(owner string) (*Endpoint, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	e := &Endpoint{
		g:     g,
		token: base64.RawURLEncoding.EncodeToString(b[:]),
		owner: owner,
		tabs:  map[string]*tab{},
		conns: map[*relay]struct{}{},
		done:  make(chan struct{}),
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, ErrClosed
	}
	g.endpoints = append(g.endpoints, e)
	return e, nil
}

// Close closes every endpoint. Serve returns once its listener closes.
func (g *Gateway) Close() {
	g.mu.Lock()
	g.closed = true
	eps := append([]*Endpoint(nil), g.endpoints...)
	g.mu.Unlock()
	for _, e := range eps {
		e.Close()
	}
}

func (g *Gateway) remove(e *Endpoint) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, x := range g.endpoints {
		if x == e {
			g.endpoints = append(g.endpoints[:i], g.endpoints[i+1:]...)
			return
		}
	}
}

// lookup finds the endpoint of path, comparing every token in constant
// time.
func (g *Gateway) lookup(path string) *Endpoint {
	token, ok := strings.CutPrefix(path, pathPrefix)
	if !ok || token == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var found *Endpoint
	for _, e := range g.endpoints {
		if subtle.ConstantTimeCompare([]byte(token), []byte(e.token)) == 1 {
			found = e
		}
	}
	return found
}

// Serve accepts clients on l until it closes: the listener of the SSH
// connection's tcpip-forward.
func (g *Gateway) Serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go g.accept(c)
	}
}

func (g *Gateway) accept(c net.Conn) {
	br := newReader(c)
	h, err := readHandshake(c, br)
	if err != nil {
		c.Close()
		return
	}
	e := g.lookup(h.path)
	if e == nil || h.key == "" {
		refuse(c, http.StatusNotFound)
		return
	}
	r, err := e.admit()
	if err != nil {
		refuse(c, http.StatusServiceUnavailable)
		return
	}
	defer e.release(r)
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	up, err := g.host.Upstream(ctx)
	cancel()
	if err != nil {
		g.logf("cdpgate: %s: browser: %v", e.owner, err)
		refuse(c, http.StatusServiceUnavailable)
		return
	}
	bc, err := dialWS(up, callTimeout)
	if err != nil {
		g.logf("cdpgate: %s: browser: %v", e.owner, err)
		refuse(c, http.StatusServiceUnavailable)
		return
	}
	cc, err := upgrade(c, br, h.key)
	if err != nil {
		bc.Close()
		return
	}
	r.mu.Lock()
	r.client, r.browser = cc, bc
	closing := r.closing
	r.mu.Unlock()
	if closing { // the endpoint closed meanwhile
		cc.Close()
		bc.Close()
		return
	}
	g.logf("cdpgate: %s: client connected", e.owner)
	r.run()
	g.logf("cdpgate: %s: client gone", e.owner)
}

// Endpoint is one session's view of the browser (protocol §5.7).
type Endpoint struct {
	g     *Gateway
	token string
	owner string

	mu     sync.Mutex
	tabs   map[string]*tab // by target ID
	making int             // tabs being made
	last   string          // the tab that last got a client's command
	conns  map[*relay]struct{}
	closed bool
	done   chan struct{}
}

type tab struct{ control Control }

// Token returns the endpoint's token, for the URL browser.attach returns.
// It must go nowhere else.
func (e *Endpoint) Token() string { return e.token }

// Path returns the request path clients connect to, which holds the token.
func (e *Endpoint) Path() string { return pathPrefix + e.token }

// Owner returns the name NewEndpoint was given.
func (e *Endpoint) Owner() string { return e.owner }

// Done is closed once the endpoint is.
func (e *Endpoint) Done() <-chan struct{} { return e.done }

// Close revokes the endpoint: its clients are disconnected and its token
// stops working. Its tabs stay with the terminal, which gives them to the
// user (protocol §5.7).
func (e *Endpoint) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	close(e.done)
	conns := make([]*relay, 0, len(e.conns))
	for r := range e.conns {
		conns = append(conns, r)
	}
	e.mu.Unlock()
	e.g.remove(e)
	// Its relays take no command from now on (fromClient); closing their
	// connections writes to them, which can stall, so it runs apart and
	// Close returns at once (protocol §5.3).
	for _, r := range conns {
		go r.close()
	}
}

func (e *Endpoint) admit() (*relay, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, ErrClosed
	}
	if len(e.conns) >= MaxConns {
		return nil, errors.New("cdpgate: too many clients")
	}
	r := newRelay(e)
	e.conns[r] = struct{}{}
	return r, nil
}

func (e *Endpoint) release(r *relay) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.conns, r)
}

func (e *Endpoint) relays() []*relay {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]*relay, 0, len(e.conns))
	for r := range e.conns {
		out = append(out, r)
	}
	return out
}

// Tabs returns the endpoint's tabs and who drives each.
func (e *Endpoint) Tabs() map[string]Control {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[string]Control, len(e.tabs))
	for id, t := range e.tabs {
		out[id] = t.control
	}
	return out
}

// LastTab returns the tab that most recently got a client's command, ""
// when there is none (browser.handoff's tab).
func (e *Endpoint) LastTab() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.last
}

// Forget drops a tab the terminal closed.
func (e *Endpoint) Forget(targetID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.tabs, targetID)
	if e.last == targetID {
		e.last = ""
	}
}

func (e *Endpoint) own(targetID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tabs[targetID] == nil {
		e.tabs[targetID] = &tab{}
	}
	e.last = targetID
}

func (e *Endpoint) owns(targetID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return targetID != "" && e.tabs[targetID] != nil
}

// reserve claims room for a new tab, or reports that there is none; made
// gives the room back, with the tab when targetID is not "".
func (e *Endpoint) reserve() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || len(e.tabs)+e.making >= MaxTabs {
		return false
	}
	e.making++
	return true
}

func (e *Endpoint) made(targetID string) {
	e.mu.Lock()
	e.making--
	e.mu.Unlock()
	if targetID != "" {
		e.own(targetID)
	}
}

func (e *Endpoint) touch(targetID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tabs[targetID] != nil {
		e.last = targetID
	}
}

func (e *Endpoint) control(targetID string) Control {
	e.mu.Lock()
	defer e.mu.Unlock()
	if t := e.tabs[targetID]; t != nil {
		return t.control
	}
	return Agent
}

// ErrNoTab is returned for a target ID that is not the endpoint's.
var ErrNoTab = errors.New("cdpgate: no such tab")

// SetControl hands a tab to who. Giving it to the user turns off the
// request interception and the network log the clients had on it, so that
// nothing they started stalls the user's pages or records what the user
// sends; giving it back turns them on again as the clients had them.
func (e *Endpoint) SetControl(targetID string, who Control) error {
	e.mu.Lock()
	t := e.tabs[targetID]
	if t == nil {
		e.mu.Unlock()
		return ErrNoTab
	}
	changed := t.control != who
	t.control = who
	e.mu.Unlock()
	if !changed {
		return nil
	}
	for _, r := range e.relays() {
		r.controlChanged(targetID, who)
	}
	e.g.logf("cdpgate: %s: a tab is now driven by the %s", e.owner, who)
	return nil
}
