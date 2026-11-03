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

// ClipboardCopied is what the host submits for a clipboard.write request
// once the user clicked Copy on its card and the text is on the clipboard
// (protocol §5.5).
type ClipboardCopied struct{}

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

// clipboardWrite offers the text on a copy card (§5.5): the host writes the
// clipboard as the user clicks Copy, then submits ClipboardCopied; a
// failed write keeps the card for another click. Neither the Event nor the
// card's target holds the text: only its length and the label.
func (s *session) clipboardWrite(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "clipboard"
	var p proto.ClipboardWriteParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "invalid clipboard parameters")
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	// The card shows the text, which the user may paste anywhere.
	if s.a.containsToken(p.Text) {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "text contains protected channel data")
	}
	chars := utf8.RuneCountInString(p.Text)
	summary = "clipboard " + strconv.Itoa(chars) + " characters"
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, p.Wait, p.Label, "", func(_ context.Context, owner *proto.SessionInfo, input any) (any, error) {
		var err error
		switch v := input.(type) {
		case ClipboardCopied:
		case *proto.Error:
			err = v
		default:
			err = proto.Errorf(proto.CodeInternalError, "invalid clipboard submission")
		}
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodClipboardWrite, Origin: origin, Session: owner, Summary: summary, Err: err})
		if err != nil {
			return nil, err
		}
		return proto.ClipboardWriteResult{}, nil
	})
	return result, summary, err
}
