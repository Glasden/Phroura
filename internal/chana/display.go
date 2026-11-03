package chana

import (
	"context"
	"strconv"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

// Notifier shows an agent's notification (protocol §5.5 notify) without
// taking the focus, choosing between the window and the system by whether
// the session shows, and returns where it went (proto.ShownInApp, …).
// Params are the agent's words, the channel token already redacted.
type Notifier interface {
	Notify(context.Context, proto.NotifyParams, proto.Origin, *proto.SessionInfo) (string, error)
}

// ClipboardWriter puts an agent's text on this computer's clipboard and
// tells the user (protocol §5.5 clipboard.write). The text must never be
// logged, shown or kept (AGENTS.md invariant 3); the label is the agent's
// words, the channel token already redacted.
type ClipboardWriter interface {
	WriteClipboard(context.Context, proto.ClipboardWriteParams, proto.Origin, *proto.SessionInfo) error
}

// notify passes a notification on (§5.5). Its Event's summary holds
// neither its title nor its body.
func (s *session) notify(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "notify"
	var p proto.NotifyParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	// Notifications reach the activity stream and Windows' notification
	// center: a peer copying the token into them must not put it there.
	p.Title, p.Body = s.a.safeText(p.Title), s.a.safeText(p.Body)
	target := p.Body
	if p.Title != "" {
		target = p.Title + ": " + p.Body
	}
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, 0, target, "", func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
		shown, err := s.a.opts.Notifier.Notify(ctx, p, origin, owner)
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodNotify, Origin: origin, Session: owner, Summary: summary, Err: err})
		if err != nil {
			return nil, err
		}
		return proto.NotifyResult{Shown: shown}, nil
	})
	return result, summary, err
}

// clipboardWrite writes the clipboard (§5.5). Neither its Event nor the
// card of a confirmation holds the text: only its length and the label.
func (s *session) clipboardWrite(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "clipboard"
	var p proto.ClipboardWriteParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "invalid clipboard parameters")
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	p.Label = s.a.safeText(p.Label)
	chars := utf8.RuneCountInString(p.Text)
	summary = "clipboard " + strconv.Itoa(chars) + " characters"
	origin, identity := s.origin, s.identity
	// A write the limit would refuse asks no one.
	session, _ := s.a.resolvePermissionSession(identity)
	if err := s.a.clipboardTake(OriginKey(identity, session), false); err != nil {
		return nil, summary, err
	}
	result, err := s.authorize(ctx, req, Situation{}, 0, p.Label, "", func(ctx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
		err := s.a.clipboardTake(OriginKey(identity, owner), true)
		if err == nil {
			err = s.a.opts.Clipboard.WriteClipboard(ctx, p, origin, owner)
		}
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodClipboardWrite, Origin: origin, Session: owner, Summary: summary, Err: err})
		if err != nil {
			return nil, err
		}
		return proto.ClipboardWriteResult{}, nil
	})
	return result, summary, err
}

// clipboardRate is clipboard.write's own limit per origin key (§5.5).
const clipboardRate = proto.ClipboardRateLimit * time.Second

// clipboardTake enforces clipboardRate for key on every way a write goes
// ahead, auto, granted or confirmed: the limit counts on its own, apart
// from the display limit (§5.5). take records a write that goes ahead.
func (a *Channel) clipboardTake(key string, take bool) error {
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	now := time.Now()
	if last, ok := a.clipboards[key]; ok {
		if wait := last.Add(clipboardRate).Sub(now); wait > 0 {
			retry := int((wait + time.Second - 1) / time.Second)
			return proto.Errorf(proto.CodeRateLimited, "one clipboard write every %d seconds", proto.ClipboardRateLimit).With("retryAfter", retry)
		}
	}
	if take {
		a.clipboards[key] = now
	}
	return nil
}
