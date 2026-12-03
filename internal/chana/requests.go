package chana

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"

	"phroura/internal/localsettings"
	"phroura/internal/proto"
	"phroura/internal/spawnrules"
)

// Decision is a user's action on a pending request.
type Decision int

const (
	Allow Decision = iota
	AllowAlways
	// AllowAlwaysAll remembers a grant for all verified sessions on this server.
	AllowAlwaysAll
	Deny
	Cancel
)

func (d Decision) allows() bool { return d == Allow || d == AllowAlways || d == AllowAlwaysAll }

// EndReason is a cleanup action competing for a pending request's first outcome.
type EndReason string

const (
	EndConnectionLost   EndReason = "connection_lost"
	EndSessionClosed    EndReason = "session_closed"
	EndSpawnOff         EndReason = "spawn_off"
	EndPresetGone       EndReason = "preset_gone"
	EndMethodDisabled   EndReason = "method_disabled"
	EndPhoneAllowed     EndReason = "phone_allowed"
	EndPhoneDenied      EndReason = "phone_denied"
	EndPhoneHandled     EndReason = "phone_handled"
	EndSpawnClaimFailed EndReason = "spawn_claim_failed"
	// EndBrowserOff ends browser.* requests when browser control is turned
	// off (§5.3); EndTabClosed a handoff whose tab the user closed.
	EndBrowserOff EndReason = "browser_off"
	EndTabClosed  EndReason = "tab_closed"
)

// Resolution describes why a card closed. Reason is a protocol reason, or
// connection_lost when its SSH connection ended, or session_closed when its
// verified tmux session disappeared. Spawn requests can also end when settings
// turn spawning off, disable the method or remove a visible preset.
type Resolution struct {
	Decision Decision
	Reason   string
	// Deferred means the card closed before the request's result arrived.
	Deferred bool
	// AlwaysAllowed is the server grant added by this decision, for the app
	// to persist as part of handling the click.
	AlwaysAllowed localsettings.AlwaysAllowed
}

// autoApproved marks the context of a spawn's run that no card approved: what
// allowed it is a level computed from the situation, which may have changed by
// then. A card's approval rests on what the user saw instead.
type autoApproved struct{}

// PendingRequest is immutable presentation data shared with the app. Decide
// accepts a decision for arbitration; I/O always runs on a channel worker.
// Wait for Closed before reading a decision's resolution.
// Closed closes when the card should disappear. Secret input stays open until
// storage succeeds so a failed submission can be retried.
type PendingRequest struct {
	ID, Kind, Method, Target, GrantKey string
	// Params is the validated method input, for method-specific card adapters.
	Size int64 // server file size established before presenting the card
	// Spawn is the resolved batch; SpawnParentCWD is the verified caller pane.
	Spawn          []SpawnRow
	SpawnParentCWD string
	SpawnCaller    string
	// BrowserTab is the tab browser.handoff is about, for its card.
	BrowserTab *BrowserTab
	// Tunnel is the tunnel tunnel.close would close, for its card.
	Tunnel  *proto.TunnelEntry
	Params  json.RawMessage
	Origin  proto.Origin
	Session *proto.SessionInfo
	// CurrentSession returns a copy after any session rename, without a callback.
	CurrentSession   func() *proto.SessionInfo
	Arrived, Expires time.Time
	Decide           func(Decision) bool
	// Submit transfers method-specific input to the worker. It is never logged
	// or retained with the result; the method controls its result's contents.
	Submit func(any) bool
	Closed <-chan struct{}
	// Completed closes after the final result, possibly later than Closed.
	Completed  <-chan struct{}
	Resolution func() Resolution
	// End atomically claims a cleanup outcome, or returns the existing winner.
	End func(EndReason) Resolution
}

type pendingRequest struct {
	info              PendingRequest
	key               string
	originKey         string // Raw origin, unchanged by route updates or session renames.
	grantIdentity     SessionIdentity
	run               func(context.Context, *proto.SessionInfo, any) (any, error)
	allowOnce         func() // endpoint-scoped permission from a plain Allow
	cardClosed, done  chan struct{}
	resolution        Resolution
	deferred          *Resolution
	running, finished bool
	retryInput        bool
	inputCancel       context.CancelFunc
	result            any
	err               error
	expiry, retention *time.Timer
	phone             *spawnPhoneRequest
}

func newRequestID() string {
	var random [16]byte
	rand.Read(random[:])
	return "rq_" + hex.EncodeToString(random[:])
}

func copySession(owner *proto.SessionInfo) *proto.SessionInfo {
	if owner == nil {
		return nil
	}
	result := *owner
	if result.Tab != nil {
		tab := *result.Tab
		result.Tab = &tab
	}
	return &result
}

// resolvePermissionSession invokes the external resolver without requestsMu.
// Callers recheck the revision while claiming the resolved origin.
func (a *Channel) resolvePermissionSession(origin proto.Origin) (*proto.SessionInfo, uint64) {
	revision := a.opts.Policy.routeRevision()
	var owner *proto.SessionInfo
	if a.opts.Session != nil {
		owner = copySession(a.opts.Session(origin))
	}
	return owner, revision
}

func sessionName(s *proto.SessionInfo) string {
	if s == nil {
		return ""
	}
	return s.Name
}

// SessionIdentity binds a verified session to its tmux server and creation.
type SessionIdentity struct{ Socket, ID, Created string }

func (id SessionIdentity) valid() bool { return id.Socket != "" && id.ID != "" && id.Created != "" }

type grantSession struct {
	owner    *proto.SessionInfo
	identity SessionIdentity
	revision uint64
}

// grantBinding is the session identity that originally authorized the worker.
type grantBinding struct{}

func (a *Channel) resolveGrantSession(origin proto.Origin) grantSession {
	owner, revision := a.resolvePermissionSession(origin)
	return a.grantSessionOf(owner, revision)
}

func (a *Channel) grantSessionOf(owner *proto.SessionInfo, revision uint64) grantSession {
	route := grantSession{owner: owner, revision: revision}
	if owner != nil && a.opts.SessionIdentity != nil {
		route.identity = a.opts.SessionIdentity(owner.Name)
	}
	return route
}

func (a *Channel) recheckGrantSession(origin proto.Origin, expected SessionIdentity) grantSession {
	route := a.resolveGrantSession(origin)
	if !expected.valid() || expected != route.identity {
		route.owner = nil
	}
	return route
}

// currentLocked discards a result overtaken by a change in permission routes.
func (r grantSession) currentLocked(p *Policy) *proto.SessionInfo {
	if r.revision != p.revision {
		return nil
	}
	return r.owner
}

// authorize is the shared permission gate. Validation must precede it and every
// side effect must be inside run. Approved work uses the channel's context,
// independent of the CLI connection (§5.4).
func (s *session) authorize(ctx context.Context, req *proto.Request, situation Situation, wait int, target, grantKey string,
	run func(context.Context, *proto.SessionInfo, any) (any, error)) (any, error) {
	return s.authorizeWith(ctx, req, func(*proto.SessionInfo) Situation { return situation }, wait, target, grantKey, run)
}

// authorizeWith is authorize for a situation that depends on the verified
// session the call resolves to, as whether a tunnel is the caller's own.
// situation runs under the policy's lock and must not block.
func (s *session) authorizeWith(ctx context.Context, req *proto.Request, situationOf func(*proto.SessionInfo) Situation, wait int, target, grantKey string,
	run func(context.Context, *proto.SessionInfo, any) (any, error)) (any, error) {
	a := s.a
	route := a.resolveGrantSession(s.identity)
	a.requestsMu.Lock()
	policy := a.opts.Policy
	policy.mu.Lock()
	unlock := func() { policy.mu.Unlock(); a.requestsMu.Unlock() }
	if a.requestCtx.Err() != nil {
		unlock()
		return nil, proto.ErrClosed
	}
	if b := a.opts.Browser; b != nil && isBrowserRequest(req.Method) {
		if err := browserReady(b); err != nil {
			unlock()
			return nil, err
		}
	}
	owner := route.currentLocked(policy)
	s.session = owner
	situation := situationOf(owner)
	level := EffectiveLevel(req.Method, situation, policy.levels[req.Method])
	if level == Disabled {
		unlock()
		return nil, proto.Errorf(proto.CodePolicyDenied, "this method is disabled")
	}
	if owner != nil && route.identity.valid() {
		next := run
		run = func(ctx context.Context, owner *proto.SessionInfo, input any) (any, error) {
			return next(context.WithValue(ctx, grantBinding{}, route.identity), owner, input)
		}
	}
	if level == Auto {
		if err := a.rateLocked(OriginKey(s.identity, s.session), req.Method); err != nil {
			unlock()
			return nil, err
		}
		unlock()
		s.noEvent = true
		if req.Method == proto.MethodAgentSpawn {
			ctx = context.WithValue(a.requestCtx, autoApproved{}, true)
		}
		return run(ctx, s.session, nil)
	}
	if policy.grantAllowedLocked(level, a.opts.SSHAlias, route, req.Method, grantKey) {
		unlock()
		s.noEvent = true
		if req.Method == proto.MethodAgentSpawn {
			ctx = a.requestCtx
		}
		return run(ctx, s.session, nil)
	}
	r, err := a.newPendingLocked(req.Method, req.Params, level, situation, target, grantKey, s.identity, s.origin, s.session, run)
	if err != nil {
		unlock()
		return nil, err
	}
	if owner != nil {
		r.grantIdentity = route.identity
	}
	info := r.info
	unlock()
	s.noEvent = true
	// Even if the CLI vanished during Notify, present and retain its request.
	notifyErr := req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: info.ID, Kind: info.Kind, Method: req.Method})
	a.opts.OnRequest(info)
	a.relaySpawn(r, req)
	if notifyErr != nil {
		return nil, notifyErr
	}
	return a.waitRequest(ctx, r, time.Duration(wait)*time.Second)
}

// newPendingLocked registers a request that waits for the user (§5.4),
// for the caller to present with OnRequest once it unlocked. identity is
// the raw origin, shown the one cards show. The caller holds requestsMu
// and the policy's lock.
func (a *Channel) newPendingLocked(method string, params json.RawMessage, level Level, situation Situation, target, grantKey string, identity, shown proto.Origin, owner *proto.SessionInfo,
	run func(context.Context, *proto.SessionInfo, any) (any, error)) (*pendingRequest, error) {
	if a.opts.OnRequest == nil {
		return nil, proto.Errorf(proto.CodeNotReady, "request confirmation is unavailable")
	}
	now := time.Now()
	r := &pendingRequest{key: OriginKey(identity, owner), originKey: OriginKey(identity, nil),
		run: run, cardClosed: make(chan struct{}), done: make(chan struct{})}
	ttl := a.confirmTTL
	kind := proto.RequestConfirm
	if level == Input {
		kind = proto.RequestInput
		ttl = a.inputTTL
	}
	info := PendingRequest{ID: newRequestID(), Kind: kind, Method: method,
		Size: situation.Size, Tunnel: situation.Tunnel, Spawn: situation.Spawn, SpawnParentCWD: situation.SpawnParentCWD, SpawnCaller: situation.SpawnCaller, BrowserTab: situation.BrowserTab, Target: a.safeText(target), GrantKey: grantKey, Params: append(json.RawMessage(nil), params...), Origin: shown, Session: owner, Arrived: now, Expires: now.Add(ttl), Closed: r.cardClosed, Completed: r.done}
	info.Decide = func(d Decision) bool {
		if kind == proto.RequestInput && d.allows() {
			return false
		}
		return a.decide(r, d, "", nil)
	}
	if kind == proto.RequestInput {
		info.Submit = func(input any) bool {
			if method == proto.MethodSecretRequest && a.opts.SecretStore != nil {
				return a.submitSecret(r, input)
			}
			return a.decide(r, Allow, "", input)
		}
	}
	info.CurrentSession = func() *proto.SessionInfo {
		a.requestsMu.Lock()
		defer a.requestsMu.Unlock()
		return copySession(r.info.Session)
	}
	info.Resolution = func() Resolution { a.requestsMu.Lock(); defer a.requestsMu.Unlock(); return r.resolution }
	info.End = func(reason EndReason) Resolution {
		a.requestsMu.Lock()
		defer a.requestsMu.Unlock()
		a.endPendingLocked(r, reason)
		return r.resolution
	}
	r.retryInput = method == proto.MethodSecretRequest && a.opts.SecretStore != nil
	r.info = info
	if situation.spawnOffer != nil {
		p := *situation.spawnOffer
		p.RequestID = info.ID
		r.phone = &spawnPhoneRequest{offer: p}
	}
	if old := a.busy[r.key]; old != nil {
		return nil, proto.Errorf(proto.CodeBusy, "this origin already has a pending request").With("requestId", old.info.ID)
	}
	a.requests[info.ID] = r
	a.busy[r.key] = r
	r.expiry = time.AfterFunc(ttl, func() { a.decide(r, Cancel, "expired", nil) })
	return r, nil
}

func (a *Channel) decide(r *pendingRequest, d Decision, reason string, input any) bool {
	a.requestsMu.Lock()
	var run func()
	defer func() { a.unlockRequests(run) }()
	if r.running && (!r.retryInput || d.allows()) || r.finished || a.requestCtx.Err() != nil {
		return false
	}
	if reason == "" && !time.Now().Before(r.info.Expires) {
		reason = "expired"
		d = Cancel
	}
	if d < Allow || d > Cancel {
		return false
	}
	if d == AllowAlwaysAll {
		g := a.persistentGrant(r)
		if r.info.Kind != proto.RequestConfirm || !r.grantIdentity.valid() || !g.Valid() || a.urlHasToken(g.Key) {
			d = Allow
		}
	}
	if r.phone != nil {
		return a.queueSpawnDecisionLocked(r, Resolution{Decision: d, Reason: reason})
	}
	accepted, run := a.decideLocked(r, d, reason, input)
	return accepted
}

func (a *Channel) decideLocked(r *pendingRequest, d Decision, reason string, input any) (bool, func()) {
	if r.running {
		resolution := Resolution{Decision: d, Reason: reason}
		if resolution.Reason == "" {
			if d == Deny {
				resolution.Reason = "denied"
			} else {
				resolution.Reason = "cancelled"
			}
		}
		return deferSecretEndLocked(r, resolution), nil
	}
	r.expiry.Stop()
	a.releaseBusyLocked(r)
	r.resolution = Resolution{Decision: d, Reason: reason}
	if reason == "" {
		switch d {
		case Deny:
			r.resolution.Reason = "denied"
		case Cancel:
			r.resolution.Reason = "cancelled"
		}
	}
	if d.allows() {
		switch d {
		case AllowAlways:
			a.opts.Policy.remember(sessionName(r.info.Session), r.info.Method, r.info.GrantKey)
		case AllowAlwaysAll:
			g := a.persistentGrant(r)
			a.opts.Policy.rememberAlwaysAllowed(g)
			r.resolution.AlwaysAllowed = g
		}
		r.closeCardLocked()
		r.running = true
		owner := r.info.Session
		a.requestWG.Add(1)
		return true, func() {
			defer a.requestWG.Done()
			var result any
			var err error
			// A method panic is an internal error, as on the synchronous path.
			func() {
				defer func() {
					if recover() != nil {
						err = proto.Errorf(proto.CodeInternalError, "internal error")
					}
				}()
				if d == Allow && r.allowOnce != nil {
					r.allowOnce()
				}
				result, err = r.run(a.requestCtx, owner, input)
			}()
			a.requestsMu.Lock()
			defer a.requestsMu.Unlock()
			if !r.finished {
				a.finishRequest(r, result, a.safeError(err))
			}
		}
	}
	r.closeCardLocked()
	a.finishRequest(r, nil, resolutionError(r.resolution))
	return true, nil
}

func (a *Channel) persistentGrant(r *pendingRequest) localsettings.AlwaysAllowed {
	return localsettings.AlwaysAllowed{Host: a.opts.SSHAlias, Method: r.info.Method, Key: r.info.GrantKey}
}

// A decision registers its worker under requestsMu, then starts it unlocked.
func (a *Channel) unlockRequests(run func()) {
	a.requestsMu.Unlock()
	if run != nil {
		go run()
	}
}

// endPendingLocked leaves already-started storage alone except on connection
// loss. A deferred end closes presentation; the worker decides the final result.
func (a *Channel) endPendingLocked(r *pendingRequest, reason EndReason) {
	if r.finished || r.running && !r.retryInput {
		return
	}
	if r.running && reason != EndConnectionLost {
		deferSecretEndLocked(r, Resolution{Decision: Cancel, Reason: string(reason)})
		return
	}
	if r.phone != nil && reason != EndConnectionLost {
		if reason == EndSessionClosed {
			r.phone.sessionClosed = true
		}
		a.queueSpawnDecisionLocked(r, Resolution{Decision: Cancel, Reason: string(reason)})
		return
	}
	r.expiry.Stop()
	if reason == EndConnectionLost && r.inputCancel != nil {
		r.inputCancel()
	}
	a.releaseBusyLocked(r)
	r.resolution = Resolution{Decision: Cancel, Reason: string(reason)}
	r.closeCardLocked()
	a.finishRequest(r, nil, resolutionError(r.resolution))
}

func (a *Channel) releaseBusyLocked(r *pendingRequest) {
	if a.busy[r.key] == r {
		delete(a.busy, r.key)
	}
}

// All card and result transitions hold requestsMu.
func (r *pendingRequest) closeCardLocked() {
	select {
	case <-r.cardClosed:
	default:
		close(r.cardClosed)
	}
}
func deferSecretEndLocked(r *pendingRequest, resolution Resolution) bool {
	if r.deferred != nil {
		return false
	}
	r.deferred = &resolution
	r.resolution = resolution
	r.resolution.Deferred = true
	r.expiry.Stop()
	r.closeCardLocked()
	return true
}
func resolutionError(r Resolution) error {
	switch EndReason(r.Reason) {
	case EndSpawnOff:
		return spawnrules.SpawnOff()
	case EndBrowserOff:
		return browserOff()
	case EndTabClosed:
		return proto.Errorf(proto.CodeCancelled, "the tab was closed").With("cause", proto.BrowserCauseTabClosed)
	case EndMethodDisabled, EndPresetGone:
		return proto.Errorf(proto.CodePolicyDenied, "this method or preset is disabled")
	case EndPhoneDenied:
		return proto.Errorf(proto.CodeDenied, "request denied")
	case EndPhoneHandled:
		return proto.Errorf(proto.CodeCancelled, "request handled on the phone")
	case EndSpawnClaimFailed:
		return proto.Errorf(proto.CodeInternalError, "cannot establish spawn request ownership")
	}
	if r.Reason == "connection_lost" {
		return proto.ErrClosed
	}
	if r.Reason == "session_closed" {
		return proto.Errorf(proto.CodeCancelled, "session closed").With("cause", "session_closed")
	}
	code := proto.CodeCancelled
	if r.Reason == "expired" {
		code = proto.CodeExpired
	} else if r.Reason == "denied" {
		code = proto.CodeDenied
	}
	return proto.Errorf(code, "request %s", r.Reason)
}

// finishRequest requires requestsMu. Only finalized results have retention timers.
func (a *Channel) finishRequest(r *pendingRequest, result any, err error) {
	r.finished = true
	r.result = result
	r.err = err
	close(r.done)
	if a.requests[r.info.ID] == r {
		r.retention = time.AfterFunc(a.resultTTL, func() { a.requestsMu.Lock(); delete(a.requests, r.info.ID); a.requestsMu.Unlock() })
	}
}

func (a *Channel) waitRequest(ctx context.Context, r *pendingRequest, timeout time.Duration) (any, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.done:
	case <-timer.C:
	}
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	if r.finished {
		return r.result, r.err
	}
	return proto.PendingResult{Pending: true, RequestID: r.info.ID}, nil
}

func (s *session) findRequest(id string) (*pendingRequest, error) {
	a := s.a
	owner, revision := a.resolvePermissionSession(s.identity)
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	policy := a.opts.Policy
	policy.mu.Lock()
	defer policy.mu.Unlock()
	if revision != policy.revision {
		owner = nil
	}
	s.session = owner
	originKey := OriginKey(s.identity, nil)
	ownerName := sessionName(owner)
	matches := func(r *pendingRequest) bool {
		return r.originKey == originKey || ownerName != "" && ownerName == sessionName(r.info.Session)
	}
	var r *pendingRequest
	if id != "" {
		candidate := a.requests[id]
		if candidate != nil && matches(candidate) {
			r = candidate
		}
	} else {
		for _, candidate := range a.requests {
			if matches(candidate) && !candidate.finished && (r == nil || candidate.info.Arrived.After(r.info.Arrived)) {
				r = candidate
			}
		}
	}
	if r == nil {
		return nil, proto.Errorf(proto.CodeNotFound, "request not found")
	}
	return r, nil
}

func (s *session) requestWait(ctx context.Context, req *proto.Request) (any, string, error) {
	var p proto.RequestWaitParams
	if err := req.Decode(&p); err != nil {
		return nil, "", err
	}
	if err := p.Validate(); err != nil {
		return nil, "", err
	}
	r, err := s.findRequest(p.RequestID)
	if err != nil {
		return nil, "", err
	}
	result, err := s.a.waitRequest(ctx, r, time.Duration(p.Seconds())*time.Second)
	return result, "", err
}
func (s *session) requestCancel(req *proto.Request) (any, string, error) {
	var p proto.RequestCancelParams
	if err := req.Decode(&p); err != nil {
		return nil, "", err
	}
	r, err := s.findRequest(p.RequestID)
	if err != nil {
		return nil, "", err
	}
	s.a.decide(r, Cancel, "", nil)
	return struct{}{}, "", nil
}

// closeRequests is called only after the channel refuses new connections.
func (a *Channel) closeRequests() {
	a.requestsMu.Lock()
	a.requestCancel()
	for _, r := range a.requests {
		a.endPendingLocked(r, EndConnectionLost)
		if r.expiry != nil {
			r.expiry.Stop()
		}
		if r.retention != nil {
			r.retention.Stop()
		}
		if !r.finished {
			r.finished = true
			r.err = proto.ErrClosed
			close(r.done)
		}
	}
	a.requests = map[string]*pendingRequest{}
	a.busy = map[string]*pendingRequest{}
	a.requestsMu.Unlock()
	a.requestWG.Wait()
}

// ReconcileSessions moves or retires connection-owned requests in one update.
// It never invokes an external callback while requestsMu is held.
func (a *Channel) ReconcileSessions(changes map[string]string) {
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	a.opts.Policy.ReconcileSessions(changes)
	for id, r := range a.requests {
		name, changed := changes[sessionName(r.info.Session)]
		if !changed {
			continue
		}
		if a.busy[r.key] == r {
			delete(a.busy, r.key)
		}
		if name == "" {
			a.endPendingLocked(r, EndSessionClosed)
			if r.expiry != nil {
				r.expiry.Stop()
			}
			if r.retention != nil {
				r.retention.Stop()
			}
			delete(a.requests, id)
		} else {
			r.info.Session = copySession(r.info.Session)
			r.info.Session.Name = name
			r.key = OriginKey(r.info.Origin, r.info.Session)
		}
	}
	// Rebuild after all renames, so swaps and name reuse cannot overwrite slots.
	for _, r := range a.requests {
		if !r.finished && (!r.running || r.retryInput) {
			a.busy[r.key] = r
		}
	}
	// A renamed session keeps its display requests' count: a rename does
	// not reset the limit (§5.3). A gone session's stays with its name, at
	// worst delaying a new one's.
	a.rates = renameSessionKeys(a.rates, changes)
}

// renameSessionKeys moves the values m keeps per session origin key
// (OriginKey) to the sessions' new names; swaps move both ways.
func renameSessionKeys[V any](m map[string]V, changes map[string]string) map[string]V {
	key := func(name string) string { return OriginKey(proto.Origin{}, &proto.SessionInfo{Name: name}) }
	to := map[string]string{}
	for old, name := range changes {
		if name != "" && name != old {
			to[key(old)] = key(name)
		}
	}
	if len(to) == 0 {
		return m
	}
	moved := make(map[string]V, len(m))
	for k, v := range m {
		if _, renamed := to[k]; !renamed {
			moved[k] = v
		}
	}
	for k, v := range m {
		if n, renamed := to[k]; renamed {
			moved[n] = v
		}
	}
	return moved
}

// RenameSession publishes the caller's route update outside requestsMu.
func (a *Channel) RenameSession(old, name string, publish func()) {
	if old != name {
		a.ReconcileSessions(map[string]string{old: name})
	}
	if publish != nil {
		publish()
	}
}

func (a *Channel) ForgetSession(name string) { a.ReconcileSessions(map[string]string{name: ""}) }
