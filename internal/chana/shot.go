package chana

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
)

// previewSeq numbers previews across the process's channels: an ID from a
// connection that ended never names a tab of the next one (§5.5
// preview.screenshot).
var previewSeq atomic.Int64

// ShotTarget is the preview a screenshot would capture, as the host found it.
type ShotTarget struct {
	// Tab is the host's handle of the preview's tab.
	Tab string
	// PreviewID is the ID the capture is named after: the one asked for,
	// or one that names the tab.
	PreviewID string
	// URL is the page's URL now.
	URL string
	// Session is the session whose agent opened the tab, while the page
	// is still on the origin the agent opened: "" for a tab the user
	// opened, one no session could tell, or a page that went to another
	// origin since (§5.5 "opened by this session").
	Session string
	// Tunneled is set while URL is on a local port of one of the
	// connection's tunnels: the page is the server's. A loopback URL
	// elsewhere is a service of the user's own computer (§5.5 "loopback").
	Tunneled bool
}

// Screenshotter captures previews for agents (§5.5 preview.screenshot).
// Its methods run on channel goroutines.
type Screenshotter interface {
	// FindPreview returns the open preview previewID names, or with ""
	// the latest preview session's agent opened or reused; not_found
	// when there is none.
	FindPreview(previewID, session string) (ShotTarget, error)
	// Screenshot captures target once its page has loaded and delay has
	// passed, and writes the PNG to out on the server: an absolute path
	// whose directory exists, or "" for the default shots directory.
	// check takes the page as it is right before the capture and again
	// right after it; its error ends the screenshot, and no image is
	// written. The result's URL is the page's after the capture.
	Screenshot(ctx context.Context, target ShotTarget, delay time.Duration, out string, check func(now ShotTarget) error) (proto.PreviewScreenshotResult, error)
}

// shotSituation is a screenshot's security facts (§5.3) and the key of its
// grants: whether the tab is the verified session's agent's own, and
// whether the page is the server's, on a tunnel. The key is the page's
// normalized host, with the port for a loopback one, which may be any
// service of the user's computer.
func shotSituation(target ShotTarget, owner *proto.SessionInfo) (Situation, string) {
	situation := Situation{Owned: target.Session != "" && owner != nil && target.Session == owner.Name}
	u, err := url.Parse(target.URL)
	if err != nil {
		return situation, ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	key := host
	// The host as given decides loopback, as for preview.open: no trailing
	// dot (§5.5).
	if proto.IsLoopbackHost(u.Hostname()) {
		port := u.Port()
		if port == "" {
			port = map[string]string{"http": "80", "https": "443"}[strings.ToLower(u.Scheme)]
		}
		key = net.JoinHostPort(host, port)
		if target.Tunneled {
			situation.Host = "localhost"
		}
	}
	return situation, key
}

// previewScreenshot captures a preview (§5.5). A url opens it first as
// preview.open does, under preview.open's permission.
func (s *session) previewScreenshot(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "screenshot"
	var p proto.PreviewScreenshotParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	if s.a.containsToken(p.Out) {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "out contains protected channel data")
	}
	if p.URL != "" {
		return s.screenshotURL(ctx, req, p)
	}
	// The latest preview is the session's the origin resolves to now.
	session, _ := s.a.resolvePermissionSession(s.identity)
	target, err := s.a.opts.Shots.FindPreview(p.PreviewID, sessionName(session))
	if err != nil {
		return nil, summary, err
	}
	summary += " " + target.PreviewID
	shown := s.a.pageURL(target.URL)
	situationOf := func(owner *proto.SessionInfo) Situation {
		situation, _ := shotSituation(target, owner)
		return situation
	}
	_, grantKey := shotSituation(target, nil)
	origin, identity := s.origin, s.identity
	result, err := s.authorizeWith(ctx, req, situationOf, p.Wait, shown, grantKey,
		func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			return s.a.screenshot(ctx, identity, origin, owner, target, p, summary)
		})
	return result, summary, err
}

// screenshot runs a capture the user's policy allowed and records it. What
// was allowed is the page where it was then: a page that went elsewhere
// since, as a loopback page redirecting to a site the user is signed in to,
// or to a service of the user's computer, is captured only when where it
// went needs no one either, auto or a remembered grant (§5.5 "check the
// host again"). check runs right before the capture and right after it.
func (a *Channel) screenshot(ctx context.Context, identity, origin proto.Origin, owner *proto.SessionInfo, target ShotTarget,
	p proto.PreviewScreenshotParams, summary string) (any, error) {
	allowed, allowedKey := shotSituation(target, owner)
	binding, _ := ctx.Value(grantBinding{}).(SessionIdentity)
	check := func(now ShotTarget) error {
		route := a.recheckGrantSession(identity, binding)
		policy := a.opts.Policy
		policy.mu.Lock()
		defer policy.mu.Unlock()
		situation, key := shotSituation(now, route.currentLocked(policy))
		if key == allowedKey && situation.Host == allowed.Host && situation.Owned == allowed.Owned {
			return nil
		}
		level := EffectiveLevel(proto.MethodPreviewScreenshot, situation, policy.levels[proto.MethodPreviewScreenshot])
		granted := policy.grantAllowedLocked(level, a.opts.SSHAlias, route, proto.MethodPreviewScreenshot, key)
		if level == Auto || granted {
			return nil
		}
		return proto.Errorf(proto.CodePolicyDenied, "the page went to another address before the screenshot; ask again")
	}
	res, err := a.opts.Shots.Screenshot(ctx, target, time.Duration(p.Delay())*time.Millisecond, p.Out, check)
	shot := &PreviewEvent{ID: target.PreviewID, URL: a.pageURL(target.URL)}
	if err == nil {
		res.URL = a.pageURL(res.URL)
		shot.URL = res.URL
	}
	a.emit(Event{Time: time.Now(), Method: proto.MethodPreviewScreenshot, Origin: origin, Session: owner, Summary: summary, Preview: shot, Err: err})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// pageURL is a page's URL as an agent or a card may see it (invariant 3):
// without userinfo; when it holds the channel's token, percent-encoded or
// not, without the query and fragment, then the path; empty when even
// scheme and host do.
func (a *Channel) pageURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User = nil
	if a.urlHasToken(u.String()) {
		u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
		if a.urlHasToken(u.String()) {
			u.Path, u.RawPath = "/", ""
			if a.urlHasToken(u.String()) {
				return ""
			}
		}
	}
	return u.String()
}

// screenshotURL opens url as preview.open does, reloading it and not
// waiting for its port, then captures the preview. The open takes its own
// permission; the capture then goes without the user when its own allows
// that (auto, or a grant), as for the session's own tab; otherwise the
// agent is told to ask for the preview's screenshot, which confirms then,
// one card at a time.
func (s *session) screenshotURL(ctx context.Context, req *proto.Request, p proto.PreviewScreenshotParams) (any, string, error) {
	reload := true
	params, err := json.Marshal(proto.PreviewOpenParams{URL: p.URL, Reload: &reload, Wait: p.Wait})
	if err != nil {
		return nil, "screenshot", proto.Errorf(proto.CodeInternalError, "internal error")
	}
	open := *req
	open.Method, open.Params = proto.MethodPreviewOpen, params
	identity, origin := s.identity, s.origin
	return s.previewOpenThen(ctx, &open, func(ctx context.Context, owner *proto.SessionInfo, opened any) (any, error) {
		r, ok := opened.(proto.PreviewOpenResult)
		if !ok {
			return opened, nil
		}
		summary := "screenshot " + r.PreviewID
		target, err := s.a.opts.Shots.FindPreview(r.PreviewID, sessionName(owner))
		if err == nil {
			situationOf := func(owner *proto.SessionInfo) Situation {
				situation, _ := shotSituation(target, owner)
				return situation
			}
			_, grantKey := shotSituation(target, nil)
			var denied *proto.Error
			binding, _ := ctx.Value(grantBinding{}).(SessionIdentity)
			owner, denied = s.a.allowedNow(identity, binding, proto.MethodPreviewScreenshot, situationOf, grantKey)
			if denied != nil {
				// The CLI prints the message, not the data: the ID is in
				// both.
				if denied == errNeedsUser {
					denied = proto.Errorf(proto.CodePolicyDenied,
						"the page opened as %s; its screenshot needs the user's confirmation: run it again for %s", r.PreviewID, r.PreviewID)
				}
				err = denied.With("previewId", r.PreviewID)
			}
		}
		if err != nil {
			s.a.emit(Event{Time: time.Now(), Method: proto.MethodPreviewScreenshot, Origin: origin, Session: owner, Summary: summary,
				Preview: &PreviewEvent{ID: r.PreviewID, URL: s.a.pageURL(target.URL)}, Err: err})
			return nil, err
		}
		return s.a.screenshot(ctx, identity, origin, owner, target, p, summary)
	})
}

// errNeedsUser is allowedNow's error for a method that asks the user.
var errNeedsUser = proto.Errorf(proto.CodePolicyDenied, "this needs the user's confirmation")

// allowedNow reports whether method may run without the user, as
// authorizeWith would decide for identity now: its level in the situation
// of the session identity resolves to, past a route change none, is auto,
// within the rate limit, or confirm with a remembered grant. It returns
// that session. A level that asks the user fails with errNeedsUser: the
// caller asks again for a request of its own.
func (a *Channel) allowedNow(identity proto.Origin, binding SessionIdentity, method string, situationOf func(*proto.SessionInfo) Situation,
	grantKey string) (*proto.SessionInfo, *proto.Error) {
	route := a.recheckGrantSession(identity, binding)
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	policy := a.opts.Policy
	policy.mu.Lock()
	defer policy.mu.Unlock()
	owner := route.currentLocked(policy)
	switch level := EffectiveLevel(method, situationOf(owner), policy.levels[method]); {
	case level == Auto:
		if err := a.rateLocked(OriginKey(identity, owner), method); err != nil {
			pe, _ := proto.AsError(err)
			return owner, pe
		}
		return owner, nil
	case policy.grantAllowedLocked(level, a.opts.SSHAlias, route, method, grantKey):
		return owner, nil
	case level == Disabled:
		return owner, proto.Errorf(proto.CodePolicyDenied, "this method is disabled")
	}
	return owner, errNeedsUser
}
