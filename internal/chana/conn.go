package chana

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"glaterm/internal/proto"
	"glaterm/internal/version"
)

// Longest method name, helper version and URL an Event or a log line holds.
const (
	maxMethodLen  = 64
	maxHelperLen  = 64
	maxSummaryURL = 200
)

// session is the state of one connection to channel A. proto.Conn serves
// its requests one at a time, in order, so the fields hello sets need no
// lock; mu guards what the idle timer and serveConn read.
type session struct {
	a    *Channel
	conn *proto.Conn

	helloed bool
	origin  proto.Origin
	session *proto.SessionInfo
	preview *PreviewEvent

	mu    sync.Mutex
	cond  *sync.Cond // signalled when busy turns false
	busy  bool       // a request is being served
	ended bool       // the connection is closed: serve no more requests
	timer *time.Timer
}

// serveConn serves the requests that come on nc until it is closed: by the
// other end, by the idle timer, after a refused hello or by Close. It
// returns once the request being served, if any, has been answered.
func (a *Channel) serveConn(nc net.Conn) {
	s := &session{a: a}
	s.cond = sync.NewCond(&s.mu)
	// First: whatever comes before hello, request or not, is refused and
	// closes the connection (§5.1); dispatch checks the hello itself.
	s.conn = proto.NewConn(nc, proto.ConnOptions{Handler: s.handle, First: proto.MethodHello})
	if !a.track(s.conn) {
		s.conn.Close()
		return
	}
	defer a.untrack(s.conn)
	s.timer = time.AfterFunc(a.idle, s.onIdle)
	if err := s.conn.Run(); err != nil && !a.isClosed() {
		a.logf("channel A: connection: %v", err)
	}
	s.end()
}

// onIdle closes the connection unless a request is being served (§5.1).
func (s *session) onIdle() {
	s.mu.Lock()
	busy := s.busy
	s.mu.Unlock()
	if !busy {
		s.conn.Close()
	}
}

// enter marks a request as being served, which stops the idle timer. It
// returns false once the connection has ended.
func (s *session) enter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return false
	}
	s.busy = true
	s.timer.Stop()
	return true
}

// leave marks the request as answered, which restarts the idle timer.
func (s *session) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	if !s.ended {
		s.timer.Reset(s.a.idle)
	}
	s.cond.Broadcast()
}

// end stops serving requests and waits for the one being served.
func (s *session) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = true
	s.timer.Stop()
	for s.busy {
		s.cond.Wait()
	}
}

// handle is the proto.Handler of the connection. Every request it serves
// adds an Event.
func (s *session) handle(ctx context.Context, req *proto.Request) (any, error) {
	if !s.enter() {
		return nil, proto.ErrClosed
	}
	defer s.leave()
	s.preview = nil
	result, summary, err := s.dispatch(ctx, req)
	err = s.a.safeError(err)
	s.a.emit(Event{
		Time:    time.Now(),
		Method:  clip(req.Method, maxMethodLen),
		Origin:  s.origin,
		Session: s.session,
		Preview: s.preview,
		Summary: summary,
		Err:     err,
	})
	return result, err
}

// dispatch serves a request, returning its result or error and the summary
// of its Event. The first request must be a hello that succeeds (§5.1).
func (s *session) dispatch(ctx context.Context, req *proto.Request) (any, string, error) {
	if req.Method == proto.MethodHello {
		if s.helloed {
			return nil, "", proto.Errorf(proto.CodeInvalidRequest, "hello was already sent")
		}
		return s.hello(req)
	}
	if !s.helloed {
		req.CloseAfterReply()
		return nil, "", proto.Errorf(proto.CodeUnauthorized, "send hello first")
	}
	switch req.Method {
	case proto.MethodPing:
		return proto.PingResult{Time: time.Now().UTC().Format(time.RFC3339)}, "", nil
	case proto.MethodPreviewOpen:
		return s.previewOpen(ctx, req)
	case proto.MethodSessionStatus:
		if s.a.opts.OnStatus != nil {
			return s.sessionStatus(req)
		}
		fallthrough
	default:
		return nil, "", proto.Errorf(proto.CodeMethodNotFound, "unknown method %s", clip(req.Method, maxMethodLen))
	}
}

// hello checks the protocol version and the token (§5.2). A refused hello
// closes the connection once it is answered.
func (s *session) hello(req *proto.Request) (any, string, error) {
	var p proto.HelloParams
	err := req.Decode(&p)
	summary := "helper " + clip(p.Helper, maxHelperLen)
	switch {
	case err != nil:
		req.CloseAfterReply()
		return nil, summary, err
	case p.Protocol != proto.Version:
		req.CloseAfterReply()
		return nil, summary, proto.Errorf(proto.CodeProtocolMismatch,
			"protocol %d is not supported; the terminal speaks %d", p.Protocol, proto.Version).With("expected", proto.Version)
	case subtle.ConstantTimeCompare([]byte(p.Token), []byte(s.a.token)) != 1:
		req.CloseAfterReply()
		return nil, summary, proto.Errorf(proto.CodeUnauthorized, "bad token")
	}
	s.helloed = true
	// The origin only of a hello that passed: a refused one may claim
	// anything, and the activity log must not attribute it (§8).
	s.origin = shownOrigin(p.Origin)
	methods := []string{proto.MethodPing}
	if s.a.opts.Previewer != nil {
		methods = append(methods, proto.MethodPreviewOpen)
	}
	if s.a.opts.OnStatus != nil {
		methods = append(methods, proto.MethodSessionStatus)
	}
	if s.a.opts.Session != nil {
		s.session = s.a.opts.Session(p.Origin)
	}
	return proto.HelloResult{
		Protocol: proto.Version,
		Terminal: version.Version,
		Methods:  methods,
		Session:  s.session,
	}, summary, nil
}

// sessionStatus passes a session.status on for the session the origin
// resolved to (§5.5); one without a session succeeds doing nothing. Hooks
// report every tool use, so its Event has no summary to log.
func (s *session) sessionStatus(req *proto.Request) (any, string, error) {
	var p proto.SessionStatusParams
	if err := req.Decode(&p); err != nil {
		return nil, "", err
	}
	if err := p.Validate(); err != nil {
		return nil, "", err
	}
	if s.session != nil {
		s.a.opts.OnStatus(Status{Origin: s.origin, Session: *s.session, Params: p})
	}
	return struct{}{}, "", nil
}

// previewOpen opens a page of the server's loopback in the preview pane
// through a tunnel (§5.5). Other hosts need a confirmation this build does
// not have, so it refuses them (AGENTS.md invariant 4).
func (s *session) previewOpen(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "preview"
	var p proto.PreviewOpenParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	s.preview = &PreviewEvent{Title: p.Title}
	if parsed, err := url.Parse(p.URL); err == nil {
		parsed.User = nil
		s.preview.URL = parsed.String()
	}
	u, verr := p.Validate()
	if verr != nil {
		return nil, summary, verr
	}
	su := *u
	su.User, su.RawQuery, su.Fragment, su.RawFragment, su.ForceQuery = nil, "", "", "", false
	summary = "preview " + clip(su.String(), maxSummaryURL)
	if !proto.IsLoopbackHost(u.Hostname()) {
		return nil, summary, proto.Errorf(proto.CodeUnsupported,
			"previews of non-loopback hosts need a confirmation, which this build does not have yet")
	}
	host := s.a.opts.Previewer
	if host == nil {
		return nil, summary, proto.Errorf(proto.CodeNotReady, "the preview pane is not available")
	}
	remotePort, perr := portOfURL(u)
	if perr != nil {
		return nil, summary, perr
	}

	tun, warnings, err := s.a.opts.Tunnels.Ensure(ctx, u.Hostname(), remotePort, time.Duration(p.PortWait)*time.Second)
	if err != nil {
		return nil, summary, err
	}
	summary += fmt.Sprintf(" (tunnel remote:%d -> local:%d)", tun.RemotePort, tun.LocalPort)
	localURL := localURLOf(u, tun.LocalPort)
	previewID := "pv_" + strconv.FormatInt(s.a.previews.Add(1), 10)

	s.preview.ID = previewID
	lctx, cancel := context.WithTimeout(ctx, s.a.loadTimeout)
	defer cancel()
	hostWarnings, err := host.ShowPreview(lctx, Preview{
		ID: previewID, URL: localURL, AgentURL: s.preview.URL, Title: p.Title,
		Reload: p.ReloadOrDefault(), Remote: tun.RemotePort, Local: tun.LocalPort,
		TunnelID: tun.ID, Origin: s.origin, Session: s.session,
	})
	result := proto.PreviewOpenResult{
		PreviewID: previewID,
		LocalURL:  localURL,
		Tunnel:    &tun,
		Warnings:  append(append([]string{}, warnings...), hostWarnings...),
	}
	switch {
	case ctx.Err() != nil:
		return nil, summary, ctx.Err()
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded):
		result.Warnings = append(result.Warnings, "page still loading")
	default:
		if e, ok := proto.AsError(err); ok {
			return nil, summary, e
		}
		return nil, summary, proto.Errorf(proto.CodeLoadFailed, "the page did not load").With("detail", err.Error())
	}
	return result, summary, nil
}

// portOfURL returns the port of u: its own, or the scheme's.
func portOfURL(u *url.URL) (int, *proto.Error) {
	ps := u.Port()
	if ps == "" {
		if u.Scheme == "https" {
			return 443, nil
		}
		return 80, nil
	}
	port, err := strconv.Atoi(ps)
	if err != nil || port < 1 || port > 65535 {
		return 0, proto.Errorf(proto.CodeInvalidParams, "url has an invalid port")
	}
	return port, nil
}

// localURLOf returns u on localhost:localPort, without user info; the host
// stays "localhost" so that cookies and the origin keep their meaning
// (§5.5).
func localURLOf(u *url.URL, localPort int) string {
	lu := *u
	lu.User = nil
	lu.Host = net.JoinHostPort("localhost", strconv.Itoa(localPort))
	if lu.Path == "" && lu.RawPath == "" {
		lu.Path = "/"
	}
	return lu.String()
}

// clip returns a string the other end sent made safe for an Event or a log
// line: control and format characters (newlines, escapes, bidi overrides)
// as "?", so that it cannot forge lines of the activity log, cut to at most
// n runes, marked with "…" when cut.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = append(r[:n-1], '…')
	}
	for i, c := range r {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == utf8.RuneError {
			r[i] = '?'
		}
	}
	return string(r)
}

// shownOrigin is the origin a hello claims, as Events show it: the agent's
// kind one of the known ones (§5.2), else "other".
func shownOrigin(o proto.Origin) proto.Origin {
	if o.Agent != nil {
		a := *o.Agent
		switch a.Kind {
		case proto.AgentClaude, proto.AgentCodex, proto.AgentGemini:
		default:
			a.Kind = proto.AgentOther
		}
		o.Agent = &a
	}
	return o
}

// safeText also covers a peer deliberately copying the channel token into
// another field. Tokens are base64url, so they are literal inside JSON strings.
func (a *Channel) safeText(s string) string {
	if a.token == "" {
		return s
	}
	return strings.ReplaceAll(s, a.token, "[redacted]")
}

func (a *Channel) safeError(err error) error {
	if err == nil {
		return nil
	}
	if e, ok := proto.AsError(err); ok {
		b, merr := json.Marshal(e)
		if merr != nil {
			return proto.Errorf(proto.CodeInternalError, "internal error")
		}
		var clean proto.Error
		if json.Unmarshal([]byte(a.safeText(string(b))), &clean) != nil {
			return proto.Errorf(proto.CodeInternalError, "internal error")
		}
		return &clean
	}
	if strings.Contains(err.Error(), a.token) && a.token != "" {
		return errors.New(a.safeText(err.Error()))
	}
	return err
}
