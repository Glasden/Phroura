package app

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

type permissionCard struct {
	connection    *connection
	request       chana.PendingRequest
	previous      widget.SessionState
	secretScope   string
	closedModel   *view.Request
	userClosed    bool
	allowPlaces   []view.SpawnPlace
	phoneActivity *view.Confirm // archived while the phone's final reply is outstanding
	// picking is set while a file request's dialog shows or its upload
	// runs, and picked holds what it uploaded once submitted.
	picking    bool
	picked     []proto.PickedFile
	pickFailed string // the error reason the host ended the request with
}

// presentRequest changes only request data. The view chooses how cards appear;
// no selection, focus, drawer preference or window layout changes here.
func (a *App) presentRequest(c *connection, r chana.PendingRequest) {
	a.o.Platform.Post(func() {
		if !a.live(c) {
			return
		}
		if a.permissionCards == nil {
			a.permissionCards = map[string]*permissionCard{}
		}
		card := &permissionCard{connection: c, request: r, previous: widget.SessionShell}
		a.permissionCards[r.ID] = card
		model := permissionSubject(r)
		model.ID, model.Dir, model.Arrived, model.Expires = r.ID, r.Origin.CWD, r.Arrived, r.Expires
		if r.Method == proto.MethodAgentSpawn {
			model.Dir = r.SpawnParentCWD
		}
		owner := r.Session
		if r.CurrentSession != nil {
			owner = r.CurrentSession()
		}
		if owner != nil {
			model.Session = owner.Name
		}
		if r.Origin.Agent != nil {
			model.Agent = view.AgentInfoOf(r.Origin.Agent.Kind).Name
		}
		if model.Confirm != nil && model.Session != "" {
			model.Confirm.Grant = r.GrantKey
		}
		if model.Secret != nil {
			model.Secret.SessionUnavailable = owner == nil || owner.Name == ""
			if f := model.Secret.File; f != nil {
				if serve := c.serveClient(); serve != nil {
					if hello, ok := serve.Hello(); ok {
						f.Path = homePath(hello.Home, f.Path)
					}
				}
			}
		}
		a.m.Pending = append(a.m.Pending, model)
		if model.Secret != nil {
			a.loadRequestSecrets(c, r)
		}
		// A queued card may already have ended while a snapshot retired its
		// session. Archive it in this post, before the next frame can show it
		// against a replacement with the same name.
		select {
		case <-r.Closed:
			a.resolveCard(r.ID, c, r.Resolution(), false)
			return
		default:
		}
		// Presentation may have been queued before settings invalidated the
		// request. Finish it here too, even if settings have not changed again.
		reason := chana.EndReason("")
		if a.spawnSettingsVersion != 0 {
			reason = spawnCardEnd(r, a.spawnSettings)
		}
		if reason == "" && a.permissions.Level(r.Method, chana.Situation{}) == chana.Disabled {
			reason = chana.EndMethodDisabled
		}
		if isBrowserMethod(r.Method) && !a.m.Settings.BrowserControl {
			reason = chana.EndBrowserOff
		}
		if reason != "" {
			a.resolveCard(r.ID, c, r.End(reason), false)
			return
		}
		if a.m.Settings.NotifyRequests && a.outOfSight(model.Session) {
			target := r.Method
			if model.Confirm != nil && model.Confirm.Target != "" {
				target = model.Confirm.Target
			}
			if model.Pick != nil {
				target = model.Pick.Why
			}
			if model.Handoff != nil {
				target = model.Handoff.Why
			}
			if model.Copy != nil {
				// The label, never the text (DESIGN §9.6).
				target = model.Copy.Label
				if target == "" {
					target = locales.In(i18n.Locale()).CardCopyTitle()
				}
			}
			a.notifySession(model.Session, locales.In(i18n.Locale()).NotifyRequestBody(textsafe.Line(target, 80)))
		}
		a.markPending()
		a.syncIcon()
	})
	a.worker(func() {
		select {
		case <-r.Closed:
		case <-c.ctx.Done():
		}
		resolution := r.Resolution()
		if c.ctx.Err() != nil {
			resolution = r.End(chana.EndConnectionLost)
		}
		a.o.Platform.Post(func() { a.resolveCard(r.ID, c, resolution, false) })
		if resolution.Deferred && r.Completed != nil {
			select {
			case <-r.Completed:
			case <-c.ctx.Done():
			}
			final := r.Resolution()
			if c.ctx.Err() != nil {
				final = r.End(chana.EndConnectionLost)
			}
			a.o.Platform.Post(func() { a.resolveCard(r.ID, c, final, false) })
		}
	})
}

// permissionSubject is the method-specific card adapter; lifecycle code above
// also handles input cards without knowing their fields or submission values.
func permissionSubject(r chana.PendingRequest) view.Request {
	if r.Method == proto.MethodAgentSpawn {
		return spawnSubject(r)
	}
	if r.Method == proto.MethodSecretRequest {
		return secretSubject(r)
	}
	if r.Method == proto.MethodTunnelOpen || r.Method == proto.MethodTunnelClose {
		return tunnelSubject(r)
	}
	if r.Method == proto.MethodFilePick {
		return pickSubject(r)
	}
	if r.Method == proto.MethodClipboardWrite {
		return copySubject(r)
	}
	if isBrowserMethod(r.Method) {
		return browserSubject(r)
	}
	if r.Method == proto.MethodFileDownload {
		var p proto.FileDownloadParams
		_ = json.Unmarshal(r.Params, &p)
		method := view.ConfirmDownload
		if p.Open {
			method = view.ConfirmDownloadOpen
		}
		if chana.ExecutableDownload(p.Path) {
			method = view.ConfirmExecutable
		}
		return view.Request{Kind: view.ReqConfirm, Confirm: &view.Confirm{Method: method, Target: r.Target, Size: r.Size}}
	}
	method := view.ConfirmPreview
	switch r.Method {
	case proto.MethodFileOpen:
		method = view.ConfirmFileOpen
	case proto.MethodDiffOpen:
		method = view.ConfirmDiffOpen
	case proto.MethodNotify:
		method = view.ConfirmNotify
	case proto.MethodPreviewScreenshot:
		method = view.ConfirmScreenshot
	case proto.MethodTunnelList:
		method = view.ConfirmTunnelList
	}
	return view.Request{Kind: view.ReqConfirm, Confirm: &view.Confirm{Method: method, Target: r.Target}}
}

func (a *App) permissionAction(action view.Action) {
	card := a.permissionCards[action.Request]
	if card == nil || !a.live(card.connection) {
		return
	}
	if isBrowserMethod(card.request.Method) && !a.m.Settings.BrowserControl {
		a.resolveCard(action.Request, card.connection, card.request.End(chana.EndBrowserOff), false)
		return
	}
	if action.Kind == view.DoSaveSecret {
		a.saveRequestSecret(card)
		return
	}
	decision := chana.Allow
	var places []view.SpawnPlace
	switch action.Kind {
	case view.DoAllowAlways:
		if card.request.Method == proto.MethodAgentSpawn {
			places = spawnPlaces(card.request.Spawn)
		} else {
			decision = chana.AllowAlways
		}
	case view.DoAllowAlwaysAll:
		decision = chana.AllowAlwaysAll
	case view.DoDeny:
		decision = chana.Deny
	case view.DoCancel:
		decision = chana.Cancel
	}
	if card.request.Decide(decision) {
		card.userClosed = true
		card.allowPlaces = places
		select {
		case <-card.request.Closed:
			r := card.request.Resolution()
			a.resolveCard(action.Request, card.connection, r, true)
			if g := r.AlwaysAllowed; g.Host != "" {
				// Apply the winning decision in this UI action, before a
				// settings edit can revoke it or another frame republish.
				if a.onAlwaysAllowed != nil {
					a.onAlwaysAllowed(view.AlwaysAllowed(g))
				} else {
					a.addAlwaysAllowed(view.AlwaysAllowed(g))
				}
			}
		default:
			// A relayed spawn is still arbitrating ownership on a worker.
		}
	}
}

func (a *App) rememberSpawnPlaces(places []view.SpawnPlace) {
	for _, p := range places {
		p.Host = a.o.Host
		if !slices.Contains(a.m.Settings.Subagents.Places, p) {
			a.m.Settings.Subagents.Places = append(a.m.Settings.Subagents.Places, p)
		}
	}
	a.syncSpawnSettings()
}

func (a *App) addAlwaysAllowed(g view.AlwaysAllowed) {
	if !slices.Contains(a.m.Settings.AlwaysAllowed, g) {
		a.m.Settings.AlwaysAllowed = append(a.m.Settings.AlwaysAllowed, g)
	}
	a.syncAlwaysAllowed()
}

// resolveCard closes the card id and records how it ended; user is set
// when the user's click on the card closed it. UI thread.
func (a *App) resolveCard(id string, c *connection, r chana.Resolution, user bool) {
	card := a.permissionCards[id]
	if card == nil || card.connection != c {
		return
	}
	select {
	case <-card.request.Closed:
	default:
		// An end request may still be waiting for an offer or a claim.
		return
	}
	// An asynchronous claim or phone result can finish between End returning
	// and this post running. Read the winning resolution after closure.
	if card.request.Method == proto.MethodAgentSpawn {
		r = card.request.Resolution()
	}
	i := slices.IndexFunc(a.m.Pending, func(p view.Request) bool { return p.ID == id })
	var model view.Request
	if i >= 0 {
		model = a.m.Pending[i]
		clearSecret(model.Secret)
		a.m.Pending = slices.Delete(a.m.Pending, i, i+1)
		a.editSession(model.Session, func(row *widget.Session) {
			if row.State == widget.SessionPending {
				row.State = card.previous
			}
			if st, ok := a.statuses[model.Session]; ok {
				a.showStatus(row, st)
			}
		})
		a.syncIcon()
	} else if card.closedModel != nil {
		model = *card.closedModel
	} else {
		return
	}
	card.userClosed = card.userClosed || user
	awaitingPhone := r.Deferred && r.Reason == string(chana.EndPhoneHandled)
	if r.Deferred {
		card.closedModel = &model
		a.markPending()
		if !awaitingPhone || card.phoneActivity != nil {
			return
		}
	} else {
		delete(a.permissionCards, id)
		// Only a local approval grants places, after a successful claim
		// when the request was relayed (ADR-0066).
		if r.Decision == chana.Allow && r.Reason == "" && len(card.allowPlaces) > 0 {
			a.rememberSpawnPlaces(card.allowPlaces)
		}
	}
	user = card.userClosed
	outcome := view.OutcomeAllowed
	switch r.Reason {
	case "denied":
		outcome = view.OutcomeDenied
	case "cancelled":
		outcome = view.OutcomeCancelled
		if user {
			outcome = view.OutcomeUserCancelled
		}
	case "session_closed":
		outcome = view.OutcomeSessionClosed
	case "expired":
		outcome = view.OutcomeExpired
	case "connection_lost":
		outcome = view.OutcomeDisconnected
	case "spawn_off", "preset_gone", "method_disabled", "browser_off":
		outcome = view.OutcomeSettingsOff
	case "tab_closed":
		outcome = view.OutcomeCancelled
	case string(chana.EndPhoneAllowed):
		outcome = view.OutcomePhoneAllowed
	case string(chana.EndPhoneDenied):
		outcome = view.OutcomePhoneDenied
	case string(chana.EndPhoneHandled):
		outcome = view.OutcomePhoneHandled
	case string(chana.EndSpawnClaimFailed):
		outcome = view.OutcomeSpawnClaimFailed
	}
	allowed := outcome == view.OutcomeAllowed || outcome == view.OutcomePhoneAllowed
	if card.phoneActivity != nil {
		// Replace the provisional outcome in the same activity row.
		for i := range a.m.Activity {
			if act := &a.m.Activity[i]; act.Request == card.phoneActivity {
				act.Outcome, act.Allowed, act.Error = outcome, allowed, r.Reason
				break
			}
		}
		return
	}
	// Archive a copy: the pending card may contain a query, fragment or userinfo.
	if model.Confirm != nil && (model.Confirm.Method == view.ConfirmPreview || model.Confirm.Method == view.ConfirmScreenshot) {
		subject := *model.Confirm
		subject.Target = activityURL(subject.Target)
		model.Confirm = &subject
	}
	model.Confirm = redactSpawnConfirm(model.Confirm)
	if awaitingPhone {
		card.phoneActivity = model.Confirm
	}
	now := a.now()
	if model.Secret != nil {
		names := make([]string, len(model.Secret.Names))
		for i, n := range model.Secret.Names {
			names[i] = n.Name
		}
		scope := model.Session
		if model.Secret.Global {
			scope = "global"
		}
		if card.secretScope != "" {
			scope = card.secretScope
		}
		a.m.Activity = append(a.m.Activity, view.Activity{Time: now, Session: model.Session, Kind: view.ActSecret, Detail: strings.Join(names, ", "), Title: scope, Count: len(names), Outcome: outcome, Error: r.Reason})
	} else if model.Pick != nil {
		a.m.Activity = append(a.m.Activity, pickActivity(now, model, card.picked, card.pickFailed, outcome, r.Reason))
	} else if model.Copy != nil {
		// The label and the length only: the text is never kept (AGENTS.md
		// invariant 3).
		a.m.Activity = append(a.m.Activity, view.Activity{Time: now, Session: model.Session, Kind: view.ActClipboard,
			Title: model.Copy.Label, Count: model.Copy.Count, Outcome: outcome, Error: r.Reason})
	} else if model.Handoff != nil {
		// The page's host, not its address, nor the agent's words.
		a.m.Activity = append(a.m.Activity, view.Activity{Time: now, Session: model.Session, Kind: view.ActHandoff,
			Title: model.Handoff.Host, Outcome: outcome, Error: r.Reason})
	} else {
		a.m.Activity = append(a.m.Activity, view.Activity{Time: now, Session: model.Session, Kind: view.ActDecided,
			Request: model.Confirm, Allowed: allowed, Outcome: outcome, Decided: now, Error: r.Reason})
	}
	if outcome == view.OutcomeExpired && !user {
		// The card stays in the stream, dimmed (DESIGN §9.3), unless the
		// user had already acted on it, as by saving.
		a.m.Activity[len(a.m.Activity)-1].Card = expiredCard(model)
	}
	if len(a.m.Activity) > 200 {
		a.m.Activity = slices.Clone(a.m.Activity[len(a.m.Activity)-200:])
	}
	a.markPending()
}

// expiredCard is what the card of model, which expired, keeps in the
// stream (DESIGN §9.3): where it came from and what it asked, built anew
// field by field so that no value comes along: no secret, no clipboard
// text, no file being uploaded (AGENTS.md invariant 3). A preview's or a
// screenshot's URL comes as the activity has it, without its query.
func expiredCard(model view.Request) *view.Request {
	card := &view.Request{ID: model.ID, Kind: model.Kind, Session: model.Session, Agent: model.Agent, Dir: model.Dir,
		Arrived: model.Arrived, Expires: model.Expires, Expired: true}
	switch {
	case model.Confirm != nil:
		subject := *model.Confirm
		card.Confirm = &subject
	case model.Secret != nil:
		names := make([]view.SecretName, len(model.Secret.Names))
		for i, n := range model.Secret.Names {
			names[i] = view.SecretName{Name: n.Name}
		}
		card.Secret = &view.Secret{Names: names}
	case model.Pick != nil:
		card.Pick = &view.Pick{Why: model.Pick.Why}
	case model.Copy != nil:
		card.Copy = &view.Copy{Label: model.Copy.Label, Count: model.Copy.Count}
	case model.Handoff != nil:
		card.Handoff = &view.Handoff{Why: model.Handoff.Why, Host: model.Handoff.Host}
	}
	return card
}

func (a *App) markPending() {
	for _, p := range a.m.Pending {
		card := a.permissionCards[p.ID]
		if card == nil {
			continue
		}
		a.editSession(p.Session, func(row *widget.Session) {
			if row.State != widget.SessionPending {
				card.previous = row.State
			}
			row.State = widget.SessionPending
		})
	}
}

func (a *App) closePermissionCards(c *connection) {
	for id, card := range a.permissionCards {
		if card.connection == c {
			a.resolveCard(id, c, card.request.End(chana.EndConnectionLost), false)
		}
	}
}

func (a *App) reconcilePermissions(changes map[string]string) {
	if len(changes) == 0 {
		return
	}
	var channel *chana.Channel
	if c := a.current; c != nil {
		c.mu.Lock()
		channel = c.channel
		c.mu.Unlock()
		// Which session created an agent's tunnel follows the same
		// changes: a new session with a gone one's name owns none of
		// its tunnels (protocol §5.5 tunnel.close).
		if c.tunnels != nil {
			c.tunnels.ReconcileSessions(changes)
		}
	}
	// So does which session's agent opened a preview, whose tabs stay
	// under the name: a gone session's are no session's, for screenshots
	// as for "latest" (protocol §5.5 preview.screenshot). Renames follow
	// as the tabs' owner does (renameView).
	for _, rt := range a.rightTabs {
		if t, ok := rt.(*previewTab); ok && t.agentOpened {
			if name, changed := changes[t.owner]; changed && name == "" {
				t.agentOpened = false
			}
		}
	}
	if channel != nil {
		channel.ReconcileSessions(changes)
	} else {
		a.permissions.ReconcileSessions(changes)
	}
	for id, card := range a.permissionCards {
		i := slices.IndexFunc(a.m.Pending, func(p view.Request) bool { return p.ID == id })
		if i < 0 {
			continue
		}
		name := a.m.Pending[i].Session
		if destination, changed := changes[name]; changed && destination == "" {
			a.resolveCard(id, card.connection, card.request.End(chana.EndSessionClosed), false)
		}
	}
}

func (a *App) forgetPermissions(name string) { a.reconcilePermissions(map[string]string{name: ""}) }
