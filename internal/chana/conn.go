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

	"phroura/internal/proto"
	"phroura/internal/textsafe/urltext"
	"phroura/internal/version"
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

	helloed    bool
	origin     proto.Origin
	identity   proto.Origin
	noEvent    bool
	session    *proto.SessionInfo
	filesEvent *FileEvent
	preview    *PreviewEvent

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
	s.filesEvent = nil
	s.noEvent = false
	if s.helloed && s.a.opts.Session != nil {
		s.session = s.a.opts.Session(s.identity)
	}
	result, summary, err := s.dispatch(ctx, req)
	err = s.a.safeError(err)
	if errors.Is(err, proto.ErrClosed) {
		s.conn.Close()
	}
	if !s.noEvent {
		s.a.emit(Event{
			Time:    time.Now(),
			Method:  clip(req.Method, maxMethodLen),
			Origin:  s.origin,
			Session: s.session,
			Files:   s.filesEvent,
			Preview: s.preview,
			Summary: summary,
			Err:     err,
		})
	}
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
	case proto.MethodAgentSpawn, proto.MethodAgentPresets:
		if s.a.opts.Spawner == nil {
			break
		}
		if req.Method == proto.MethodAgentSpawn {
			return s.agentSpawn(ctx, req)
		}
		return s.agentPresets(ctx, req)
	case proto.MethodPing:
		return proto.PingResult{Time: time.Now().UTC().Format(time.RFC3339)}, "", nil
	case proto.MethodFileOpen, proto.MethodDiffOpen, proto.MethodFileDownload:
		return s.files(ctx, req)
	case proto.MethodPreviewOpen:
		return s.previewOpen(ctx, req)
	case proto.MethodPreviewScreenshot:
		if s.a.opts.Shots == nil || s.a.opts.Previewer == nil {
			break
		}
		return s.previewScreenshot(ctx, req)
	case proto.MethodSecretRequest:
		return s.secretRequest(ctx, req)
	case proto.MethodNotify:
		if s.a.opts.Notifier == nil {
			break
		}
		return s.notify(ctx, req)
	case proto.MethodClipboardWrite:
		if !s.a.opts.Copies || s.a.opts.OnRequest == nil {
			break
		}
		return s.clipboardWrite(ctx, req)
	case proto.MethodTunnelOpen, proto.MethodTunnelList, proto.MethodTunnelClose:
		if s.a.opts.AgentTunnels == nil {
			break
		}
		switch req.Method {
		case proto.MethodTunnelOpen:
			return s.tunnelOpen(ctx, req)
		case proto.MethodTunnelList:
			return s.tunnelList(ctx, req)
		}
		return s.tunnelClose(ctx, req)
	case proto.MethodFilePick:
		if !s.a.opts.Picks || s.a.opts.OnRequest == nil {
			break
		}
		return s.filePick(ctx, req)
	case proto.MethodRequestWait:
		return s.requestWait(ctx, req)
	case proto.MethodRequestCancel:
		return s.requestCancel(req)
	case proto.MethodSessionStatus:
		if s.a.opts.OnStatus != nil {
			return s.sessionStatus(ctx, req)
		}
	case proto.MethodAgentContext:
		if s.a.opts.OnContext != nil {
			return s.agentContext(ctx, req)
		}
	case proto.MethodAgentModel:
		if s.a.opts.OnModel != nil {
			return s.agentModel(ctx, req)
		}
	case proto.MethodBrowserAttach, proto.MethodBrowserHandoff:
		if s.a.opts.Browser == nil || s.a.opts.OnRequest == nil {
			break
		}
		if req.Method == proto.MethodBrowserAttach {
			return s.browserAttach(ctx, req)
		}
		return s.browserHandoff(ctx, req)
	}
	// Unknown, or not offered by this terminal (hello's methods).
	return nil, "", proto.Errorf(proto.CodeMethodNotFound, "unknown method %s", clip(req.Method, maxMethodLen))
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
	s.identity = p.Origin
	s.origin = shownOrigin(p.Origin)
	methods := []string{proto.MethodPing, proto.MethodRequestWait, proto.MethodRequestCancel}
	if s.a.opts.Previewer != nil {
		methods = append(methods, proto.MethodPreviewOpen)
	}
	for _, capability := range []struct {
		method    string
		available bool
	}{
		{proto.MethodAgentSpawn, s.a.opts.Spawner != nil},
		{proto.MethodAgentPresets, s.a.opts.Spawner != nil},
		{proto.MethodFileOpen, s.a.opts.FileOpener != nil},
		{proto.MethodDiffOpen, s.a.opts.DiffOpener != nil},
		{proto.MethodFileDownload, s.a.opts.Downloader != nil},
		{proto.MethodNotify, s.a.opts.Notifier != nil},
		{proto.MethodClipboardWrite, s.a.opts.Copies && s.a.opts.OnRequest != nil},
		{proto.MethodTunnelOpen, s.a.opts.AgentTunnels != nil},
		{proto.MethodTunnelList, s.a.opts.AgentTunnels != nil},
		{proto.MethodTunnelClose, s.a.opts.AgentTunnels != nil},
		{proto.MethodFilePick, s.a.opts.Picks && s.a.opts.OnRequest != nil},
		{proto.MethodPreviewScreenshot, s.a.opts.Shots != nil && s.a.opts.Previewer != nil},
		{proto.MethodBrowserAttach, s.a.opts.Browser != nil && s.a.opts.OnRequest != nil},
		{proto.MethodBrowserHandoff, s.a.opts.Browser != nil && s.a.opts.OnRequest != nil},
	} {
		if capability.available {
			methods = append(methods, capability.method)
		}
	}
	if s.a.opts.SecretStore != nil && s.a.opts.OnRequest != nil {
		methods = append(methods, proto.MethodSecretRequest)
	}
	if s.a.opts.OnStatus != nil {
		methods = append(methods, proto.MethodSessionStatus)
	}
	if s.a.opts.OnContext != nil {
		methods = append(methods, proto.MethodAgentContext)
	}
	if s.a.opts.OnModel != nil {
		methods = append(methods, proto.MethodAgentModel)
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
func (s *session) sessionStatus(ctx context.Context, req *proto.Request) (any, string, error) {
	var p proto.SessionStatusParams
	if err := req.Decode(&p); err != nil {
		return nil, "", err
	}
	if err := p.Validate(); err != nil {
		return nil, "", err
	}
	// The message is shown in the session's tooltip and system
	// notifications, which Windows keeps: a peer copying the token into it
	// must not put it there (invariant 3).
	p.Message = s.a.safeText(p.Message)
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, 0, "", "", func(_ context.Context, owner *proto.SessionInfo, _ any) (any, error) {
		if owner == nil && !s.a.routesReady() {
			return nil, errRoutesNotReady
		}
		if owner != nil {
			s.a.opts.OnStatus(Status{Origin: origin, Session: *owner, Params: p})
		}
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodSessionStatus, Origin: origin, Session: owner})
		return struct{}{}, nil
	})
	return result, "", err
}

// agentModel passes an agent.model on for the session the origin resolved to
// (§5.5), as sessionStatus does a status. A status line refreshes every few
// seconds and phroura statusline reports only changes: no summary to log.
func (s *session) agentModel(ctx context.Context, req *proto.Request) (any, string, error) {
	var p proto.AgentModelParams
	if err := req.Decode(&p); err != nil {
		return nil, "", err
	}
	if err := p.Validate(); err != nil {
		return nil, "", err
	}
	// The Chat shows the name: a peer copying the token into it must not put it
	// on screen (invariant 3). An ID that carries it is no model's.
	if s.a.containsToken(p.Model.ID) {
		p.Model.ID = ""
	}
	p.Model.Name = s.a.safeText(p.Model.Name)
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, 0, "", "", func(_ context.Context, owner *proto.SessionInfo, _ any) (any, error) {
		if owner == nil && !s.a.routesReady() {
			return nil, errRoutesNotReady
		}
		if owner != nil && p.Model.Valid() {
			s.a.opts.OnModel(Model{Origin: origin, Session: *owner, Params: p})
		}
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodAgentModel, Origin: origin, Session: owner})
		return struct{}{}, nil
	})
	return result, "", err
}

// errRoutesNotReady answers a report that resolved to no session before the
// terminal knows its sessions: that says nothing about the session, and a
// success would let the helper cache a report the terminal dropped (§5.5).
var errRoutesNotReady = proto.Errorf(proto.CodeNotReady, "the terminal does not know its sessions yet")

func (a *Channel) routesReady() bool {
	return a.opts.RoutesReady == nil || a.opts.RoutesReady()
}

// containsToken also rejects case variants before URL normalization can expose them.
func (a *Channel) containsToken(text string) bool {
	return a.token != "" && strings.Contains(strings.ToLower(text), strings.ToLower(a.token))
}

// urlHasToken reports whether the URL s holds the channel's token as it is
// or percent-decoded, encoded more than once, or beside an escape that does
// not decode.
func (a *Channel) urlHasToken(s string) bool {
	for range 4 {
		if a.containsToken(s) {
			return true
		}
		decoded := unescapeValid(s)
		if decoded == s {
			return false
		}
		s = decoded
	}
	return a.containsToken(s)
}

// unescapeValid decodes each well-formed %XX of s and keeps the rest as it
// is, where url's decoders fail on the whole.
func unescapeValid(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// previewOpen validates before entering the shared permission gate (§5.3).
func (s *session) previewOpen(ctx context.Context, req *proto.Request) (any, string, error) {
	return s.previewOpenThen(ctx, req, nil)
}

// previewOpenThen is previewOpen, then, once the page opened, then with its
// result, as the work the permission allowed: preview.screenshot's url
// (§5.5). A nil then returns the result.
func (s *session) previewOpenThen(ctx context.Context, req *proto.Request,
	then func(context.Context, *proto.SessionInfo, any) (any, error)) (any, string, error) {
	summary := "preview"
	var p proto.PreviewOpenParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	if s.a.urlHasToken(p.URL) {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "url contains protected channel data")
	}
	s.preview = &PreviewEvent{Title: p.Title}
	if parsed, e := url.Parse(p.URL); e == nil {
		parsed.User = nil
		s.preview.URL = parsed.String()
	}
	u, err := p.Validate()
	if err != nil {
		return nil, summary, err
	}
	// urltext supplies a browser-compatible load address, never the security
	// classification: only the original literal host can qualify as loopback.
	loopback := proto.IsLoopbackHost(u.Hostname())
	agentURL := *u
	agentURL.User = nil
	s.preview.URL = agentURL.String()
	display, parseErr := urltext.Parse(p.URL)
	if parseErr != nil {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "url is not a supported browser URL")
	}
	if s.a.containsToken(display.String()) {
		s.preview = nil
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "url contains protected channel data")
	}
	u, _ = url.Parse(display.String())
	if _, perr := portOfURL(u); perr != nil {
		return nil, summary, perr
	}
	summary = "preview " + clip(display.Activity(), maxSummaryURL)
	if s.a.opts.Previewer == nil {
		return nil, summary, proto.Errorf(proto.CodeNotReady, "the preview pane is not available")
	}
	securityHost := ""
	if loopback {
		securityHost = "localhost"
	}
	grantKey := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	origin, preview := s.origin, *s.preview
	result, runErr := s.authorize(ctx, req, Situation{Host: securityHost}, p.Wait, display.String(), grantKey,
		func(runCtx context.Context, owner *proto.SessionInfo, _ any) (any, error) {
			event := Event{Time: time.Now(), Method: proto.MethodPreviewOpen, Origin: origin, Session: owner, Summary: summary}
			result, detail, opened, e := s.a.openPreview(runCtx, p, u, loopback, origin, owner, preview)
			event.Time = time.Now()
			event.Summary += detail
			event.Preview = &opened
			event.Err = e
			s.a.emit(event)
			if e != nil || then == nil {
				return result, e
			}
			return then(runCtx, owner, result)
		})
	return result, summary, runErr
}

func (a *Channel) openPreview(ctx context.Context, p proto.PreviewOpenParams, u *url.URL, loopback bool,
	origin proto.Origin, owner *proto.SessionInfo, preview PreviewEvent) (any, string, PreviewEvent, error) {
	var tun *proto.TunnelInfo
	warnings := []string{}
	localURL, detail := u.String(), ""
	if loopback {
		remotePort, _ := portOfURL(u)
		t, w, err := a.opts.Tunnels.Ensure(ctx, u.Hostname(), remotePort, time.Duration(p.PortWait)*time.Second)
		if err != nil {
			return nil, detail, preview, err
		}
		tun = &t
		warnings = append(warnings, w...)
		localURL = localURLOf(u, t.LocalPort)
		detail = fmt.Sprintf(" (tunnel remote:%d -> local:%d)", t.RemotePort, t.LocalPort)
	}
	preview.ID = "pv_" + strconv.FormatInt(previewSeq.Add(1), 10)
	load := Preview{ID: preview.ID, URL: localURL, AgentURL: preview.URL, Title: p.Title, Reload: p.ReloadOrDefault(), Origin: origin, Session: owner}
	if tun != nil {
		load.Remote, load.Local, load.TunnelID = tun.RemotePort, tun.LocalPort, tun.ID
	}
	lctx, cancel := context.WithTimeout(ctx, a.loadTimeout)
	defer cancel()
	hostWarnings, err := a.opts.Previewer.ShowPreview(lctx, load)
	result := proto.PreviewOpenResult{PreviewID: preview.ID, LocalURL: localURL, Tunnel: tun, Warnings: append(warnings, hostWarnings...)}
	switch {
	case ctx.Err() != nil:
		return nil, detail, preview, ctx.Err()
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded):
		result.Warnings = append(result.Warnings, "page still loading")
	default:
		if e, ok := proto.AsError(err); ok {
			return nil, detail, preview, e
		}
		return nil, detail, preview, proto.Errorf(proto.CodeLoadFailed, "the page did not load").With("detail", err.Error())
	}
	return result, detail, preview, nil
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
		a.Kind = proto.ShownAgentKind(a.Kind)
		o.Agent = &a
	}
	return o
}

// SafeText applies channel token redaction to server metadata recorded by the app.
func (a *Channel) SafeText(s string) string { return a.safeText(s) }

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

func (s *session) agentContext(ctx context.Context, req *proto.Request) (any, string, error) {
	var p proto.AgentContextParams
	if err := req.Decode(&p); err != nil {
		return nil, "", err
	}
	if err := p.Validate(); err != nil {
		return nil, "", err
	}
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, 0, "", "", func(_ context.Context, owner *proto.SessionInfo, _ any) (any, error) {
		if owner == nil && !s.a.routesReady() {
			return nil, errRoutesNotReady
		}
		if owner != nil {
			s.a.opts.OnContext(Context{Origin: origin, Session: *owner, Params: p})
		}
		s.a.emit(Event{Time: time.Now(), Method: proto.MethodAgentContext, Origin: origin, Session: owner})
		return struct{}{}, nil
	})
	return result, "", err
}
