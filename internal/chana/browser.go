package chana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
	"phroura/internal/textsafe/urltext"
)

// Browser is browser control's terminal side (ADR-0035, protocol §5.7): the
// CDP endpoints of one connection and the agent tabs they drive. Its
// methods run on request goroutines; Attach may block up to ctx, the rest
// must not block.
type Browser interface {
	// State says whether browser control is on and working (§5.3).
	State() BrowserState
	// Endpoint returns the live endpoint of the caller's session on this
	// connection, with Created false.
	Endpoint(c BrowserCaller) (proto.BrowserAttachResult, bool)
	// Attach makes the session's endpoint, asking sshd for the connection's
	// forward first when there is none yet; or returns the one there is.
	// It returns proto.BrowserNoForwardMessage as unsupported when sshd
	// refuses the forward.
	Attach(ctx context.Context, c BrowserCaller) (proto.BrowserAttachResult, error)
	// HandoffTab returns the session's tab browser.handoff is about: its
	// agent tab that last got a client's command (§5.5).
	HandoffTab(c BrowserCaller) (BrowserTab, bool)
}

// BrowserState is whether browser control works (§5.3).
type BrowserState int

const (
	BrowserOn      BrowserState = iota
	BrowserOff                  // the switch is off
	BrowserRestart              // on, but WebView2 runs without a debugging port
)

// BrowserCaller is whom a browser.* call is for: the verified session, the
// raw origin that keys its requests and the origin its cards show.
type BrowserCaller struct {
	Session         *proto.SessionInfo
	SessionIdentity SessionIdentity
	Identity        proto.Origin
	Origin          proto.Origin
}

// BrowserTab is an agent tab as a handoff card shows it.
type BrowserTab struct {
	ID   string // the terminal's tab ID
	Host string // its page's host, "" for a blank page
	User bool   // the user drives it already
}

// BrowserHandedBack is what the host submits for a browser.handoff request
// once the user handed its tab back (§5.5). A *proto.Error ends the
// request with it instead.
type BrowserHandedBack struct{}

// browserGrantKey is browser.attach's grantKey: one per session, not per
// site (§5.5).
const browserGrantKey = "*"

func browserOff() *proto.Error {
	return proto.Errorf(proto.CodePolicyDenied, "%s", proto.BrowserOffMessage).With("cause", proto.SpawnCauseOff)
}

func browserUnresolved() *proto.Error {
	return proto.Errorf(proto.CodePolicyDenied, "browser control needs the caller's Phroura session (unresolved)").With("cause", proto.SpawnCauseUnresolved)
}

// browserReady is the switch's answer, before any other check (§5.3).
func browserReady(b Browser) *proto.Error {
	switch b.State() {
	case BrowserOn:
		return nil
	case BrowserRestart:
		return proto.Errorf(proto.CodeNotReady, "%s", proto.BrowserRestartMessage)
	}
	return browserOff()
}

func isBrowserRequest(method string) bool {
	return method == proto.MethodBrowserAttach || method == proto.MethodBrowserHandoff || method == proto.MethodBrowserNavigate
}

// EndBrowserRequests also ends cards the app has not presented yet.
func (a *Channel) EndBrowserRequests() {
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	for _, r := range a.requests {
		if isBrowserRequest(r.info.Method) {
			a.endPendingLocked(r, EndBrowserOff)
		}
	}
}

func (s *session) browserCaller(owner *proto.SessionInfo, binding SessionIdentity) BrowserCaller {
	return BrowserCaller{Session: owner, SessionIdentity: binding, Identity: s.identity, Origin: s.origin}
}

// browserAttach returns the session's CDP endpoint (§5.5). Every command of
// phroura browser calls it, so a session with an endpoint gets it back with
// neither a card nor an Event. Neither the Event nor any error holds the
// endpoint's URL.
func (s *session) browserAttach(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "browser attach"
	b := s.a.opts.Browser
	if err := browserReady(b); err != nil {
		return nil, summary, err
	}
	var p proto.BrowserAttachParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	route := s.a.resolveGrantSession(s.identity)
	owner := route.owner
	if owner == nil {
		return nil, summary, browserUnresolved()
	}
	if result, ok := b.Endpoint(s.browserCaller(owner, route.identity)); ok {
		s.session = owner
		s.noEvent = true
		return result, summary, nil
	}
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, p.Wait, "", browserGrantKey, func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
		var result any
		var err error
		binding, _ := ctx.Value(grantBinding{}).(SessionIdentity)
		switch {
		case owner == nil:
			err = browserUnresolved()
		case browserReady(b) != nil:
			err = browserReady(b)
		default:
			result, err = b.Attach(ctx, s.browserCaller(owner, binding))
		}
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodBrowserAttach, Origin: origin, Session: owner, Summary: summary, Err: err})
		if err != nil {
			return nil, err
		}
		return result, nil
	})
	return result, summary, err
}

// browserHandoff asks the user to take over the session's tab (§5.5). The
// card hands the tab to the user and back itself, then submits
// BrowserHandedBack. The Event holds neither why nor the page's address.
func (s *session) browserHandoff(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "browser handoff"
	b := s.a.opts.Browser
	if err := browserReady(b); err != nil {
		return nil, summary, err
	}
	var p proto.BrowserHandoffParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	route := s.a.resolveGrantSession(s.identity)
	owner := route.owner
	if owner == nil {
		return nil, summary, browserUnresolved()
	}
	tab, ok := b.HandoffTab(s.browserCaller(owner, route.identity))
	if !ok {
		return nil, summary, proto.Errorf(proto.CodeNotFound, "%s", proto.BrowserNoTabMessage)
	}
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{BrowserTab: &tab}, p.Wait, p.Why, "", func(_ context.Context, owner *proto.SessionInfo, input any) (any, error) {
		var err error
		switch v := input.(type) {
		case BrowserHandedBack:
		case *proto.Error:
			err = v
		default:
			err = proto.Errorf(proto.CodeInternalError, "invalid handoff submission")
		}
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodBrowserHandoff, Origin: origin, Session: owner, Summary: summary, Err: err})
		if err != nil {
			return nil, err
		}
		return proto.BrowserHandoffResult{HandedBack: true}, nil
	})
	return result, summary, err
}

// BrowserHostAllowed reports whether a remembered grant lets the session's
// tabs go to a host on the user's local network (§5.7).
// It does not block.
func (a *Channel) BrowserHostAllowed(c BrowserCaller, host string) bool {
	route := a.browserGrantSession(c)
	policy := a.opts.Policy
	policy.mu.Lock()
	defer policy.mu.Unlock()
	// No browser, or one not ready: no tab goes anywhere on a grant.
	if b := a.opts.Browser; b == nil || browserReady(b) != nil {
		return false
	}
	method := proto.MethodBrowserNavigate
	level := EffectiveLevel(method, Situation{}, policy.levels[method])
	return policy.grantAllowedLocked(level, a.opts.SSHAlias, route, method, host)
}

func (a *Channel) browserGrantSession(c BrowserCaller) grantSession {
	if !c.SessionIdentity.valid() || a.opts.SessionByIdentity == nil {
		return grantSession{}
	}
	// The endpoint keeps its identity through both a rename and pane loss.
	revision := a.opts.Policy.routeRevision()
	owner := copySession(a.opts.SessionByIdentity(c.SessionIdentity))
	return grantSession{owner: owner, identity: c.SessionIdentity, revision: revision}
}

// AskBrowserHost raises the card for a session's agent tabs to go to a host
// on the user's local network (§5.7): a pending request with no CLI call,
// which the agent collects with phroura wait. allowOnce remembers the host
// on this endpoint for a plain approval. Both "always allow" decisions
// use the corresponding grant (BrowserHostAllowed). It returns the
// request's ID, or busy with the session's pending request in data.
func (a *Channel) AskBrowserHost(c BrowserCaller, host string, allowOnce func()) (string, error) {
	route := a.browserGrantSession(c)
	params, _ := json.Marshal(proto.BrowserNavigateResult{Host: host})
	a.requestsMu.Lock()
	policy := a.opts.Policy
	policy.mu.Lock()
	if a.requestCtx.Err() != nil {
		policy.mu.Unlock()
		a.requestsMu.Unlock()
		return "", proto.ErrClosed
	}
	if b := a.opts.Browser; b != nil {
		if err := browserReady(b); err != nil {
			policy.mu.Unlock()
			a.requestsMu.Unlock()
			return "", err
		}
	}
	owner := route.currentLocked(policy)
	if owner == nil {
		policy.mu.Unlock()
		a.requestsMu.Unlock()
		return "", browserUnresolved()
	}
	level := EffectiveLevel(proto.MethodBrowserNavigate, Situation{}, policy.levels[proto.MethodBrowserNavigate])
	if level == Disabled {
		policy.mu.Unlock()
		a.requestsMu.Unlock()
		return "", proto.Errorf(proto.CodePolicyDenied, "this method is disabled")
	}
	r, err := a.newPendingLocked(proto.MethodBrowserNavigate, params, level, Situation{Host: host}, host, host, c.Identity, c.Origin, owner,
		func(_ context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			a.emit(Event{Time: time.Now(), Method: proto.MethodBrowserNavigate, Origin: c.Origin, Session: owner, Summary: "browser host " + host})
			return proto.BrowserNavigateResult{Host: host}, nil
		})
	if err != nil {
		policy.mu.Unlock()
		a.requestsMu.Unlock()
		return "", err
	}
	r.allowOnce = allowOnce
	r.grantIdentity = route.identity
	info := r.info
	policy.mu.Unlock()
	a.requestsMu.Unlock()
	a.opts.OnRequest(info)
	return info.ID, nil
}

// BrowserHosts is what an endpoint was allowed beyond the session's grants:
// Allowed reports a local network host the user allowed once for it, and
// Allow adds one as the user allows it (§5.7). Both must not block.
type BrowserHosts interface {
	Allowed(host string) bool
	Allow(host string)
}

// BrowserLoad applies §5.7's address rules to the URL of a CDP command for
// caller's tabs (Target.createTarget, Page.navigate) and returns the URL to
// load: a loopback one through a tunnel of this connection, tun then being
// that tunnel. A local network host neither allowed nor granted raises the
// user's card and fails with its request ID. Its errors' messages are for
// the CDP client and start with "Phroura: ".
func (a *Channel) BrowserLoad(ctx context.Context, c BrowserCaller, hosts BrowserHosts, raw string) (load string, tun *proto.TunnelInfo, err error) {
	if raw == "about:blank" {
		return raw, nil, nil
	}
	orig, perr := url.Parse(raw)
	display, derr := urltext.Parse(raw)
	if perr != nil || derr != nil || (display.Scheme != "http" && display.Scheme != "https") {
		return "", nil, errors.New("Phroura: only http and https pages can be opened")
	}
	if a.urlHasToken(raw) || a.containsToken(display.String()) {
		return "", nil, errors.New("Phroura: the address contains protected channel data")
	}
	u, _ := url.Parse(display.String())
	port, pe := portOfURL(u)
	if pe != nil {
		return "", nil, errors.New("Phroura: the address has an invalid port")
	}
	// Only the literal host qualifies as loopback (§5.5), as for preview.open.
	if proto.IsLoopbackHost(orig.Hostname()) {
		if a.opts.Tunnels == nil {
			return "", nil, errors.New("Phroura: tunnels are not available")
		}
		t, _, err := a.opts.Tunnels.Ensure(ctx, orig.Hostname(), port, 0)
		if err != nil {
			reason := "error"
			if e, ok := proto.AsError(err); ok {
				reason = e.Reason()
			}
			return "", nil, fmt.Errorf("Phroura: cannot open a tunnel to the server's port %d (%s)", port, reason)
		}
		return localURLOf(u, t.LocalPort), &t, nil
	}
	host := browserHostKey(u.Hostname())
	if !proto.IsLocalNetworkHost(host) || hosts.Allowed(host) || a.BrowserHostAllowed(c, host) {
		return display.String(), nil, nil
	}
	id, err := a.AskBrowserHost(c, host, func() { hosts.Allow(host) })
	if err != nil {
		if e, ok := proto.AsError(err); ok && e.Code == proto.CodeBusy {
			return "", nil, fmt.Errorf("Phroura: %s is on the user's local network; the user has another request of this session to answer first (%v)", host, e.Data["requestId"])
		}
		return "", nil, fmt.Errorf("Phroura: %s is on the user's local network, and the user cannot be asked now", host)
	}
	return "", nil, fmt.Errorf("Phroura: %s is on the user's local network; asked the user (%s): run phroura wait %s then open it again", host, id, id)
}

// BrowserReachable reports whether caller's tabs may reach raw without
// asking (§5.7): the rule navigations outside commands follow, and the
// requests whose responses the gateway keeps from the client. A loopback
// address is reachable on a tunnel's local port only, as tunnelPort says;
// a local network host once allowed or granted. Schemes that reach no
// network (data:, blob:, about:) are reachable, and so are public hosts.
// It does not block.
func (a *Channel) BrowserReachable(c BrowserCaller, hosts BrowserHosts, raw string, tunnelPort func(int) bool) bool {
	u, err := url.Parse(raw)
	if err != nil || a.urlHasToken(raw) {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "data", "blob", "about":
		return true
	case "http", "https", "ws", "wss":
	default:
		return false
	}
	host := u.Hostname()
	if proto.IsLoopbackHost(host) {
		port := u.Port()
		if port == "" {
			port = "80"
			if s := strings.ToLower(u.Scheme); s == "https" || s == "wss" {
				port = "443"
			}
		}
		n, err := strconv.Atoi(port)
		return err == nil && tunnelPort(n)
	}
	key := browserHostKey(host)
	if proto.IsLocalNetworkHost(key) {
		return hosts.Allowed(key) || a.BrowserHostAllowed(c, key)
	}
	return !strings.Contains(host, "%") && host != ""
}

// browserHostKey is a host as grants keep it, as preview.open's grantKey.
func browserHostKey(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}
