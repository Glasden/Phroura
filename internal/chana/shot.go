package chana

import (
	"context"
	"encoding/json"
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
	// URL is the page's URL now; its host decides loopback (§5.5).
	URL string
	// Session is the session whose agent opened the tab, "" for a tab
	// the user opened or one no session could tell (§5.5 "opened by this
	// session").
	Session string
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
	// Right before it captures, check takes the page's URL then; its
	// error ends the screenshot.
	Screenshot(ctx context.Context, target ShotTarget, delay time.Duration, out string, check func(url string) error) (proto.PreviewScreenshotResult, error)
}

// shotSituation is a screenshot's security facts (§5.3): whether the tab is
// the verified session's agent's own, and the page's host as it is now.
func shotSituation(target ShotTarget, owner *proto.SessionInfo) (Situation, string) {
	host := ""
	if u, err := url.Parse(target.URL); err == nil {
		host = strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	}
	situation := Situation{Host: host, Owned: target.Session != "" && owner != nil && target.Session == owner.Name}
	if proto.IsLoopbackHost(host) {
		situation.Host = "localhost"
	}
	return situation, host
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
	target, err := s.a.opts.Shots.FindPreview(p.PreviewID, sessionName(s.session))
	if err != nil {
		return nil, summary, err
	}
	summary += " " + target.PreviewID
	shown := target.URL
	if u, err := url.Parse(target.URL); err == nil {
		u.User = nil
		shown = u.String()
	}
	situationOf := func(owner *proto.SessionInfo) Situation {
		situation, _ := shotSituation(target, owner)
		return situation
	}
	_, grantKey := shotSituation(target, nil)
	origin := s.origin
	result, err := s.authorizeWith(ctx, req, situationOf, p.Wait, shown, grantKey,
		func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			return s.a.screenshot(ctx, origin, owner, target, p, summary)
		})
	return result, summary, err
}

// screenshot runs a capture the user's policy allowed and records it. What
// was allowed is the page on its host then: a page that went to another host
// since, as a loopback page redirecting to a site the user is signed in to,
// is captured only when its new host needs no one either (§5.5 "the page's
// actual URL when captured").
func (a *Channel) screenshot(ctx context.Context, origin proto.Origin, owner *proto.SessionInfo, target ShotTarget,
	p proto.PreviewScreenshotParams, summary string) (any, error) {
	_, allowed := shotSituation(target, owner)
	check := func(now string) error {
		moved := target
		moved.URL = now
		situation, host := shotSituation(moved, owner)
		if host == allowed {
			return nil
		}
		policy := a.opts.Policy
		policy.mu.Lock()
		level := EffectiveLevel(proto.MethodPreviewScreenshot, situation, policy.levels[proto.MethodPreviewScreenshot])
		policy.mu.Unlock()
		if level == Auto {
			return nil
		}
		return proto.Errorf(proto.CodePolicyDenied, "the page went to another host before the screenshot; ask again")
	}
	res, err := a.opts.Shots.Screenshot(ctx, target, time.Duration(p.Delay())*time.Millisecond, p.Out, check)
	shot := &PreviewEvent{ID: target.PreviewID, URL: target.URL}
	if err == nil {
		shot.URL = res.URL
	}
	a.emit(Event{Time: time.Now(), Method: proto.MethodPreviewScreenshot, Origin: origin, Session: owner, Summary: summary, Preview: shot, Err: err})
	if err != nil {
		return nil, err
	}
	return res, nil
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
			situation, grantKey := shotSituation(target, owner)
			if denied := s.a.allowedNow(identity, owner, proto.MethodPreviewScreenshot, situation, grantKey); denied != nil {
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
				Preview: &PreviewEvent{ID: r.PreviewID, URL: target.URL}, Err: err})
			return nil, err
		}
		return s.a.screenshot(ctx, origin, owner, target, p, summary)
	})
}

// errNeedsUser is allowedNow's error for a method that asks the user.
var errNeedsUser = proto.Errorf(proto.CodePolicyDenied, "this needs the user's confirmation")

// allowedNow reports whether method may run in situation without the user:
// its level is auto, within the rate limit, or confirm with this session's
// grant. A level that asks the user fails with errNeedsUser: the caller
// asks again for a request of its own.
func (a *Channel) allowedNow(identity proto.Origin, owner *proto.SessionInfo, method string, situation Situation, grantKey string) *proto.Error {
	_, revision := a.resolvePermissionSession(identity)
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	policy := a.opts.Policy
	policy.mu.Lock()
	defer policy.mu.Unlock()
	if revision != policy.revision {
		owner = nil
	}
	switch level := EffectiveLevel(method, situation, policy.levels[method]); {
	case level == Auto:
		if err := a.rateLocked(OriginKey(identity, owner), method); err != nil {
			pe, _ := proto.AsError(err)
			return pe
		}
		return nil
	case level == Confirm && sessionName(owner) != "" && grantKey != "" && policy.grants[grant{sessionName(owner), method, grantKey}]:
		return nil
	case level == Disabled:
		return proto.Errorf(proto.CodePolicyDenied, "this method is disabled")
	}
	return errNeedsUser
}
