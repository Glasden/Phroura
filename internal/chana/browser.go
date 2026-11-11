package chana

import (
	"context"
	"encoding/json"
	"time"

	"phroura/internal/proto"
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
	Session  *proto.SessionInfo
	Identity proto.Origin
	Origin   proto.Origin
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

func (s *session) browserCaller(owner *proto.SessionInfo) BrowserCaller {
	return BrowserCaller{Session: owner, Identity: s.identity, Origin: s.origin}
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
	owner, _ := s.a.resolvePermissionSession(s.identity)
	if owner == nil {
		return nil, summary, browserUnresolved()
	}
	if result, ok := b.Endpoint(s.browserCaller(owner)); ok {
		s.session = owner
		s.noEvent = true
		return result, summary, nil
	}
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, p.Wait, "", browserGrantKey, func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
		var result any
		var err error
		switch {
		case owner == nil:
			err = browserUnresolved()
		case browserReady(b) != nil:
			err = browserReady(b)
		default:
			result, err = b.Attach(ctx, s.browserCaller(owner))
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
	owner, _ := s.a.resolvePermissionSession(s.identity)
	if owner == nil {
		return nil, summary, browserUnresolved()
	}
	tab, ok := b.HandoffTab(s.browserCaller(owner))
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

// BrowserHostAllowed reports whether the user allowed the session's tabs to
// go to a host on their local network for the rest of the session (§5.7).
// It does not block.
func (a *Channel) BrowserHostAllowed(owner *proto.SessionInfo, host string) bool {
	return a.opts.Policy.allowed(sessionName(owner), proto.MethodBrowserNavigate, host)
}

// AskBrowserHost raises the card for a session's agent tabs to go to a host
// on the user's local network (§5.7): a pending request with no CLI call,
// which the agent collects with phroura wait. allowed runs once the user
// allowed it, for the terminal to let the session's tabs go there; "always
// allow" also remembers it as a grant (BrowserHostAllowed). It returns the
// request's ID, or busy with the session's pending request in data.
func (a *Channel) AskBrowserHost(c BrowserCaller, host string, allowed func()) (string, error) {
	if c.Session == nil {
		return "", browserUnresolved()
	}
	params, _ := json.Marshal(proto.BrowserNavigateResult{Host: host})
	a.requestsMu.Lock()
	policy := a.opts.Policy
	policy.mu.Lock()
	if a.requestCtx.Err() != nil {
		policy.mu.Unlock()
		a.requestsMu.Unlock()
		return "", proto.ErrClosed
	}
	level := EffectiveLevel(proto.MethodBrowserNavigate, Situation{}, policy.levels[proto.MethodBrowserNavigate])
	if level == Disabled {
		policy.mu.Unlock()
		a.requestsMu.Unlock()
		return "", proto.Errorf(proto.CodePolicyDenied, "this method is disabled")
	}
	r, err := a.newPendingLocked(proto.MethodBrowserNavigate, params, level, Situation{Host: host}, host, host, c.Identity, c.Origin, copySession(c.Session),
		func(_ context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			if allowed != nil {
				allowed()
			}
			a.emit(Event{Time: time.Now(), Method: proto.MethodBrowserNavigate, Origin: c.Origin, Session: owner, Summary: "browser host " + host})
			return proto.BrowserNavigateResult{Host: host}, nil
		})
	policy.mu.Unlock()
	a.requestsMu.Unlock()
	if err != nil {
		return "", err
	}
	a.opts.OnRequest(r.info)
	return r.info.ID, nil
}
