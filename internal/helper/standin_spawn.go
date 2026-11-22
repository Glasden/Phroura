package helper

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
	"phroura/internal/spawnrules"
)

type standinPreset struct {
	proto.PublishedPreset
	execFp string
}

type standinBatch struct {
	origin  proto.Origin
	parent  spawnrules.SpawnParent
	rows    []spawnrules.SpawnRow
	presets []standinPreset
}

const unattendedConfirmationMessage = "no Phroura device is online to approve this spawn; only presets that start without a card can run until the desktop or phone connects"

func unattendedConfirmationRequired() *proto.Error {
	return proto.Errorf(proto.CodePolicyDenied, "%s", unattendedConfirmationMessage).With("cause", proto.SpawnCauseUnattended)
}

func (st *standin) readPresets() (proto.PresetsSetParams, *proto.Error) {
	file, err := st.serve.readPublishedPresets()
	if st.unattended && (st.closing.Load() || err != nil || unattendedOffIn(file)) {
		return file, proto.Errorf(proto.CodeNotReady, "the unattended stand-in is off")
	}
	return file, err
}

// turnedOff decides whether the file has turned this stand-in off. It refuses
// hellos before its last look: a presets.set that turns it back on and
// returns before a check's hello is seen by that look, and one after it finds
// this stand-in refusing, so the check starts another (§5.9).
func (st *standin) turnedOff() bool {
	if _, err := st.readPresets(); err == nil {
		return false
	}
	st.closing.Store(true)
	if file, err := st.serve.readPublishedPresets(); err == nil && !unattendedOffIn(file) {
		st.closing.Store(false)
		return false
	}
	return true
}

// unattendedOffIn: the file turns the unattended stand-in off with the master
// switch, the method level or its own switch (ADR-0097 §2).
func unattendedOffIn(file proto.PresetsSetParams) bool {
	return file.Off || file.Disabled || file.UnattendedOff
}

func (st *standin) mode() string {
	if st.unattended {
		return "unattended"
	}
	return "phone"
}

func (st *standin) settingsLocked(file proto.PresetsSetParams) (spawnrules.SpawnSettings, []standinPreset) {
	settings := spawnrules.SpawnSettings{Off: file.Off, Visible: file.Visibility}
	if file.MaxRunning != nil {
		settings.MaxRunning = *file.MaxRunning
	}
	// The desktop's published places and the phone's own (ADR-0097).
	for _, place := range slices.Concat(file.Places, st.accept.Places) {
		if place.Repo != nil {
			settings.Places = append(settings.Places, spawnrules.SpawnPlace{Repo: *place.Repo})
		} else {
			settings.Places = append(settings.Places, spawnrules.SpawnPlace{Dir: *place.Dir})
		}
	}
	presets := make([]standinPreset, 0, len(file.Presets))
	for _, p := range file.Presets {
		fp := proto.SpawnExecFp(p.Kind, p.Mode, p.Command, p.Resume, p.DelegateCommand, p.DelegateResume, p.SystemPayload)
		// The published level decides (ADR-0097): only channel B writes the
		// file, and an agent that could change it could replace the helper.
		level := spawnrules.Confirm
		if p.Level == string(spawnrules.Auto) {
			level = spawnrules.Auto
		}
		presets = append(presets, standinPreset{PublishedPreset: p, execFp: fp})
		settings.Presets = append(settings.Presets, spawnrules.SpawnPreset{
			Name: p.Name, Kind: p.Kind, Mode: p.Mode, Command: p.Command, Resume: p.Resume, Description: p.Description,
			Level: level, System: p.System, SystemPayload: p.SystemPayload, Fp: p.PresetFp, Model: p.Model, Effort: p.Effort,
			DelegateCommand: p.DelegateCommand, DelegateResume: p.DelegateResume,
		})
	}
	return settings, presets
}

func (p *standinPeer) agentPresets(ctx context.Context, req *proto.Request) (any, error) {
	file, err := p.readPresets()
	if err != nil {
		return nil, err
	}
	if file.Off {
		return nil, spawnrules.SpawnOff()
	}
	var params struct{}
	if err := req.Decode(&params); err != nil {
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid presets parameters")
	}
	out := proto.AgentPresetsResult{Presets: []proto.AgentPreset{}}
	if file.ListDisabled {
		return nil, standinDisabled()
	}
	if file.Disabled {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, standinIdle)
	defer cancel()
	snapshot, _ := p.serve.spawnSnapshot(ctx)
	owner := standinSession(snapshot, p.origin.Tmux)
	caller := ""
	if owner != nil {
		for _, w := range owner.Windows {
			for _, pane := range w.Panes {
				if pane.ID == p.origin.Tmux.Pane && pane.Agent != nil {
					caller = pane.Agent.Kind
				}
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.activeLocked() {
		return nil, proto.Errorf(proto.CodeNotReady, "%s stand-in is unavailable", p.mode())
	}
	now := p.serve.cli.env.now()
	key := newStandinSource(snapshot, owner, p.origin)
	if _, known := p.presetReads[key]; !known && len(p.presetReads) >= maxStandinPresetReads {
		p.prunePresetReadsLocked(now)
		if len(p.presetReads) >= maxStandinPresetReads {
			return nil, proto.Errorf(proto.CodeRateLimited, "too many requests").With("retryAfter", 60)
		}
	}
	recent := p.presetReads[key]
	first := 0
	for first < len(recent) && !recent[first].After(now.Add(-time.Minute)) {
		first++
	}
	recent = recent[first:]
	if len(recent) >= 30 {
		return nil, proto.Errorf(proto.CodeRateLimited, "too many requests").With("retryAfter", int(recent[0].Add(time.Minute).Sub(now)/time.Second)+1)
	}
	p.presetReads[key] = append(recent, now)
	settings, _ := p.settingsLocked(file)
	tokens := p.tokens()
	for _, preset := range settings.ForCaller(caller) {
		out.Presets = append(out.Presets, proto.AgentPreset{Name: tokens.safe(preset.Name), Kind: preset.Kind, Mode: preset.Mode, Description: tokens.safe(preset.Description), Level: string(preset.Level)})
	}
	return out, nil
}

func (p *standinPeer) agentSpawn(ctx context.Context, req *proto.Request) (any, error) {
	var offer proto.AgentSpawnOfferParams
	offered := req.Method == proto.MethodAgentSpawnOffer
	if offered {
		if err := req.Decode(&offer); err != nil {
			return nil, proto.Errorf(proto.CodeInvalidParams, "invalid spawn parameters")
		}
		if err := offer.Validate(); err != nil {
			return nil, err
		}
	}
	// The master switch answers first (§5.3).
	file, fileErr := p.readPresets()
	if fileErr != nil {
		return nil, fileErr
	}
	if file.Off {
		return nil, spawnrules.SpawnOff()
	}
	if file.Disabled {
		return nil, standinDisabled()
	}
	if offered {
		p.mu.Lock()
		spaceErr := p.checkRequestSpaceLocked(offer.RequestID)
		p.mu.Unlock()
		if spaceErr != nil {
			return nil, spaceErr
		}
		if offer.Parent == nil {
			return nil, spawnrules.SpawnDenied(proto.SpawnCauseUnresolved)
		}
	} else {
		if err := req.Decode(&offer.Params); err != nil {
			return nil, proto.Errorf(proto.CodeInvalidParams, "invalid spawn parameters")
		}
		if err := offer.Params.Validate(); err != nil {
			return nil, err
		}
		id, err := newStandinRequestID()
		if err != nil {
			return nil, err
		}
		offer.RequestID = id
	}
	tokens := p.tokens()
	if tokens.contains(standinJSON(offer)) {
		return nil, proto.Errorf(proto.CodeInvalidParams, "spawn parameters contain protected channel data")
	}
	prepareCtx, cancel := context.WithTimeout(ctx, standinIdle)
	defer cancel()
	batch, source, err := p.prepareSpawn(prepareCtx, p.origin, offer.Parent, offer.Params.Children, file, tokens)
	if err != nil {
		return nil, err
	}
	auto := spawnrules.EffectiveLevel(batch.rows, true, "") == spawnrules.Auto
	if p.unattended && !auto {
		p.logSpawn(batch.summary(), "confirmation_required", proto.SpawnEndedReasonDenied)
		return nil, unattendedConfirmationRequired()
	}
	r := &standinRequest{
		id: offer.RequestID, source: source, offered: offered, done: make(chan struct{}), batch: batch,
		expires: p.serve.cli.env.now().Add(standinRequestTTL), summary: batch.summary(),
	}
	err = p.admitSpawn(prepareCtx, req, r, auto, offer.Quiet, tokens)
	if err != nil {
		return nil, err
	}
	if auto {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.done:
			return r.result, r.err
		case <-prepareCtx.Done():
			return nil, proto.Errorf(proto.CodeNotReady, "spawn operation is unavailable")
		}
	}
	cancel()
	return p.waitRequest(ctx, r, time.Duration(offer.Params.Wait)*time.Second)
}

func (st *standin) prepareSpawn(ctx context.Context, origin proto.Origin, offeredParent *proto.SpawnParentRef, children []proto.AgentSpawnChild, file proto.PresetsSetParams, tokens standinTokens) (*standinBatch, standinSource, error) {
	var source standinSource
	if err := st.lockRoute(ctx); err != nil {
		return nil, source, spawnrules.SpawnError(err)
	}
	defer st.unlockRoute()
	snapshot, err := st.serve.spawnSnapshot(ctx)
	if err != nil {
		return nil, source, spawnrules.SpawnError(err)
	}
	owner := standinSession(snapshot, origin.Tmux)
	if owner == nil || offeredParent != nil && (owner.ID != offeredParent.ID || owner.Created != offeredParent.Created) {
		return nil, source, spawnrules.SpawnDenied(proto.SpawnCauseUnresolved)
	}
	state := &st.serve.standinSpawns
	state.Update(snapshot)
	parent, err := state.Parent(&proto.SessionInfo{Name: owner.Name}, origin.Tmux.Pane)
	if err != nil {
		return nil, source, err
	}
	if tokens.contains(parent.Name) {
		return nil, source, proto.Errorf(proto.CodeInvalidParams, "spawn parameters contain protected channel data")
	}
	st.mu.Lock()
	settings, presets := st.settingsLocked(file)
	st.mu.Unlock()
	visible := settings.ForCaller(parent.AgentKind)
	batch := &standinBatch{origin: origin, parent: parent, rows: make([]spawnrules.SpawnRow, len(children)), presets: make([]standinPreset, len(children))}
	for i, child := range children {
		preset, err := spawnrules.FindSpawnPreset(visible, child.Kind, child.PresetName())
		if err != nil {
			return nil, source, err
		}
		index := slices.IndexFunc(presets, func(p standinPreset) bool { return p.Kind == preset.Kind && p.Name == preset.Name })
		published := presets[index]
		if tokens.contains(standinJSON(published.PublishedPreset)) {
			return nil, source, proto.Errorf(proto.CodeInvalidParams, "spawn preset contains protected channel data")
		}
		row, err := spawnrules.ResolveSpawnRow(child, preset)
		if err != nil {
			return nil, source, err
		}
		if tokens.contains(row.Command) {
			return nil, source, proto.Errorf(proto.CodeInvalidParams, "spawn preset contains protected channel data")
		}
		batch.rows[i], batch.presets[i] = row, published
	}
	if _, err := st.previousInput(ctx, batch, batch.rows, false); err != nil {
		return nil, source, err
	}
	spawner := standinSpawner{serve: st.serve, settings: settings, tokens: tokens}
	for i := range batch.rows {
		row := &batch.rows[i]
		checked, err := spawner.CheckCwd(ctx, proto.AgentCheckCwdParams{CWD: children[i].CWD, ParentCWD: parent.CWD})
		if err != nil {
			return nil, source, err
		}
		row.CWD, row.Repo, row.SameRepo, row.Worktree, row.Others = checked.CWD, checked.Repo, checked.SameRepo, checked.Worktree, checked.Sessions
		row.Allowed = spawnrules.SpawnPlaceAllowed(*row, spawner.Settings().Places)
	}
	if err := state.PrepareNames(parent, batch.rows, spawner.Settings().MaxRunning); err != nil {
		return nil, source, err
	}
	return batch, newStandinSource(snapshot, owner, origin), nil
}

func (st *standin) previousInput(ctx context.Context, batch *standinBatch, rows []spawnrules.SpawnRow, recheck bool) (func(string) time.Time, error) {
	sessions := make([]proto.TmuxSession, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		if row.Prev == "" {
			continue
		}
		previous, err := st.serve.standinSpawns.Previous(batch.parent, row.Prev, row.Name)
		if err != nil {
			return nil, err
		}
		if previous == nil {
			row.Replace, row.PrevSession = nil, ""
			continue
		}
		replace := proto.SpawnReplace{TmuxID: previous.ID, Created: previous.Created}
		if recheck && (row.Replace == nil || *row.Replace != replace) {
			return nil, proto.Errorf(proto.CodePolicyDenied, "the permission level changed; ask again")
		}
		row.Replace, row.PrevSession = &replace, previous.Name
		sessions = append(sessions, *previous)
	}
	times := st.serve.lastInputTimes(ctx, sessions)
	last := func(name string) time.Time { return times[name] }
	for i := range rows {
		rows[i].RecentInput = spawnrules.SpawnRecentInput(rows[i].PrevSession, last)
	}
	return last, nil
}

func (s *serveState) standinCheckCwd(ctx context.Context, params proto.AgentCheckCwdParams, tokens standinTokens) (proto.AgentCheckCwdResult, error) {
	raw, err := s.checkSpawnCwd(ctx, params)
	if err != nil {
		if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
			return proto.AgentCheckCwdResult{}, proto.Errorf(proto.CodeNotFound, "spawn directory does not exist")
		}
		return proto.AgentCheckCwdResult{}, spawnrules.SpawnError(err)
	}
	checked := raw.(proto.AgentCheckCwdResult)
	if err := (&proto.AgentCheckCwdParams{CWD: checked.CWD, ParentCWD: checked.Repo}).Validate(); err != nil {
		return proto.AgentCheckCwdResult{}, proto.Errorf(proto.CodeNotReady, "invalid checked directory")
	}
	if tokens.contains(checked.CWD) || tokens.contains(checked.Repo) {
		return proto.AgentCheckCwdResult{}, proto.Errorf(proto.CodeInvalidParams, "checked directory contains protected channel data")
	}
	return checked, nil
}

func (st *standin) admitSpawn(ctx context.Context, req *proto.Request, r *standinRequest, auto, quiet bool, tokens standinTokens) error {
	var encoded json.RawMessage
	if !auto {
		payload := tokens.safe(standinJSON(r.batch.card(r, quiet, tokens)))
		encoded = json.RawMessage(payload)
		if err := proto.NewWriter(io.Discard).Write(&proto.Message{Method: proto.NotifySpawnsPending, Params: encoded}); err != nil {
			if errors.Is(err, proto.ErrTooLarge) {
				return proto.Errorf(proto.CodeTooLarge, "spawn card exceeds the message limit")
			}
			return proto.Errorf(proto.CodeInternalError, "cannot prepare spawn card")
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if ctx.Err() != nil || !st.activeLocked() {
		return proto.Errorf(proto.CodeNotReady, "%s stand-in is unavailable", st.mode())
	}
	if err := st.checkRequestSpaceLocked(r.id); err != nil {
		return err
	}
	if !auto {
		for _, existing := range st.requests {
			if existing.source == r.source && existing.waiting() {
				return proto.Errorf(proto.CodeBusy, "this session already has a pending request").With("requestId", existing.id)
			}
		}
	}
	if !auto || r.offered {
		st.requests[r.id] = r
		st.serve.standinIDs.add(r.id, st.serve.cli.env.now())
	}
	if auto {
		deadline, _ := ctx.Deadline()
		st.startLaunchLocked(r, true, deadline)
		return nil
	}
	// CLI disconnects do not withdraw a card. Publish the ID first for a caller
	// whose own command timeout may be shorter than the requested wait.
	_ = req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: r.id, Kind: proto.RequestConfirm, Method: proto.MethodAgentSpawn})
	if err := st.notify.Notify(proto.NotifySpawnsPending, encoded); err != nil {
		st.finishLocked(r, nil, proto.Errorf(proto.CodeInternalError, "cannot send spawn card"), proto.SpawnEndedReasonFailed)
		return r.err
	}
	r.card = true
	return nil
}

func (b *standinBatch) card(r *standinRequest, quiet bool, tokens standinTokens) proto.SpawnsPendingParams {
	out := proto.SpawnsPendingParams{
		RequestID: r.id, Session: b.parent.Name, Agent: b.parent.AgentKind, Offered: r.offered,
		Quiet: quiet, ExpiresAt: r.expires.UTC().Format(time.RFC3339Nano),
		Children: make([]proto.SpawnsPendingChild, len(b.rows)),
	}
	for i, row := range b.rows {
		preset := b.presets[i]
		system, systemCut := proto.CutSpawnCardText(tokens.safe(preset.System))
		payload, payloadCut := proto.CutSpawnCardText(tokens.safe(preset.SystemPayload))
		prompt, _ := proto.CutSpawnCardText(row.Prompt)
		out.Children[i] = proto.SpawnsPendingChild{
			Name: row.Name, Kind: row.Kind, Preset: row.Preset, Mode: row.Mode, Level: preset.Level, Fp: preset.execFp,
			Command: preset.Command, Resume: preset.Resume, DelegateCommand: preset.DelegateCommand,
			DelegateResume: preset.DelegateResume, SystemPayload: payload, System: system, SystemCut: systemCut || payloadCut,
			Run: row.Command, CWD: row.CWD, Worktree: row.Worktree, Repo: row.Repo, Others: append([]string{}, row.Others...),
			Prompt: prompt, PromptBytes: len(row.Prompt), Round: row.Round, Replaces: row.PrevSession,
			RecentInput: row.RecentInput, Outside: !row.SameRepo && !row.Allowed, Writes: row.Writes, Checks: row.Checks,
		}
	}
	return out
}

func (b *standinBatch) summary() string {
	var out strings.Builder
	for _, row := range b.rows {
		hash := sha256.Sum256([]byte(row.Prompt))
		fmt.Fprintf(&out, " [preset=%s kind=%s cwd=%q prompt_bytes=%d sha256=%x", row.Preset, row.Kind, row.CWD, len(row.Prompt), hash[:6])
		if row.Round > 0 {
			fmt.Fprintf(&out, " delegation=%s round=%d checks=%d", row.Name, row.Round, len(row.Checks))
		}
		out.WriteByte(']')
	}
	return out.String()
}

func (st *standin) logSpawn(summary, decision, reason string) {
	safeSummary := st.tokens().safe(summary)
	st.serve.logMu.Lock()
	defer st.serve.logMu.Unlock()
	st.serve.writeServeLog(fmt.Sprintf("agent spawn via=%s decision=%s outcome=%s%s", st.mode(), decision, reason, safeSummary))
}

func standinDisabled() *proto.Error {
	return proto.Errorf(proto.CodePolicyDenied, "this method or preset is disabled")
}

func checkStandinBatchPresets(batch *standinBatch, file proto.PresetsSetParams, fileErr *proto.Error) (string, error) {
	switch {
	case fileErr != nil:
		return proto.SpawnEndedReasonFailed, fileErr
	case file.Off:
		return proto.SpawnEndedReasonOff, spawnrules.SpawnOff()
	case file.Disabled:
		return proto.SpawnEndedReasonGone, standinDisabled()
	}
	settings := spawnrules.SpawnSettings{Visible: file.Visibility}
	for _, row := range batch.rows {
		if !settings.Sees(batch.parent.AgentKind, row.Kind, row.Preset) || !slices.ContainsFunc(file.Presets, func(p proto.PublishedPreset) bool {
			return p.Kind == row.Kind && p.Name == row.Preset
		}) {
			return proto.SpawnEndedReasonGone, standinDisabled()
		}
	}
	return "", nil
}

func (st *standin) startLaunchLocked(r *standinRequest, auto bool, deadline time.Time) {
	r.working = true
	if !st.serve.worker(st.ctx, func() {
		result, err, reason := st.runBatch(r, auto, deadline)
		st.mu.Lock()
		defer st.mu.Unlock()
		st.finishLocked(r, result, err, reason)
	}) {
		st.finishLocked(r, nil, cancelledSpawn("cancelled"), proto.SpawnEndedReasonCancelled)
	}
}

func (st *standin) runBatch(r *standinRequest, auto bool, deadline time.Time) (any, error, string) {
	ctx := st.ctx
	if !deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	if reason, err := st.existingClaim(r); err != nil {
		return nil, err, reason
	}
	check, cancel := context.WithTimeout(ctx, standinIdle)
	params, reason, err := st.reserveBatch(check, r, auto)
	cancel()
	if err != nil {
		if claimReason, claimErr := st.existingClaim(r); claimErr != nil {
			return nil, claimErr, claimReason
		}
		return nil, err, reason
	}
	out := proto.AgentSpawnResult{Children: make([]proto.SpawnedChild, 0, len(params)), Wait: proto.CoordinatorWaitOf(r.batch.parent.AgentKind)}
	reason = proto.SpawnEndedReasonAllowed
	state := &st.serve.standinSpawns
	spawner := standinSpawner{serve: st.serve}
	for i, p := range params {
		row := r.batch.rows[i]
		child := proto.SpawnedChild{Name: p.Name}
		err := st.beforeLaunch(ctx)
		if err == nil {
			_, err = spawner.Launch(ctx, p)
		}
		if err != nil {
			state.Failed(p.ID)
			e := spawnrules.SpawnError(err)
			child.Error = &proto.SpawnChildError{Reason: e.Reason(), Message: st.tokens().safe(e.Message)}
			reason = proto.SpawnEndedReasonFailed
		} else {
			state.Started(p.ID)
			child.ID, child.Session, child.Mode = p.ID, p.Session, p.Mode
			child.PresetFp, child.Model, child.Effort = row.Fp, row.Model, row.Effort
		}
		out.Children = append(out.Children, child)
	}
	st.serve.nudgeTmux()
	return out, nil, reason
}

func (st *standin) beforeLaunch(ctx context.Context) error {
	select {
	case <-st.stopped:
		// Stop prevents new launches while it finishes sending notifications.
		return context.Canceled
	default:
	}
	if ctx.Err() == nil && !st.socket.current() {
		st.serve.stopStandin(st, "replaced")
	}
	return ctx.Err()
}

func (st *standin) reserveBatch(ctx context.Context, r *standinRequest, auto bool) ([]proto.AgentLaunchParams, string, error) {
	failed := proto.SpawnEndedReasonFailed
	ids, err := spawnrules.NewSpawnIDs(len(r.batch.rows))
	if err != nil {
		return nil, failed, err
	}
	if err := st.lockRoute(ctx); err != nil {
		return nil, failed, spawnrules.SpawnError(err)
	}
	defer st.unlockRoute()
	snapshot, err := st.serve.spawnSnapshot(ctx)
	if err != nil {
		return nil, failed, spawnrules.SpawnError(err)
	}
	batch := r.batch
	owner := standinSession(snapshot, batch.origin.Tmux)
	if owner == nil || newStandinSource(snapshot, owner, batch.origin) != r.source {
		if auto {
			return nil, failed, spawnrules.SpawnDenied(proto.SpawnCauseUnresolved)
		}
		return nil, proto.SpawnEndedReasonSessionClosed, cancelledSpawn(proto.SpawnEndedReasonSessionClosed)
	}
	state := &st.serve.standinSpawns
	state.Update(snapshot)
	ownerInfo := &proto.SessionInfo{Name: owner.Name}
	current, err := state.Parent(ownerInfo, batch.parent.Pane)
	if err != nil {
		return nil, failed, err
	}
	if auto && (current.Name != batch.parent.Name || current.CWD != batch.parent.CWD || current.AgentKind != batch.parent.AgentKind) {
		return nil, failed, spawnrules.SpawnDenied(proto.SpawnCauseUnresolved)
	}
	tokens := st.tokens()
	if tokens.contains(current.Name) {
		return nil, failed, proto.Errorf(proto.CodeInvalidParams, "spawn parameters contain protected channel data")
	}
	rows := slices.Clone(batch.rows)
	for i := range rows {
		row := &rows[i]
		if tokens.contains(standinJSON(row)) || tokens.contains(row.SystemPayload) {
			return nil, failed, proto.Errorf(proto.CodeInvalidParams, "spawn parameters contain protected channel data")
		}
		checked, err := st.serve.standinCheckCwd(ctx, proto.AgentCheckCwdParams{CWD: row.CWD, ParentCWD: current.CWD}, tokens)
		if err != nil {
			return nil, failed, err
		}
		if checked.CWD != row.CWD || checked.Worktree != row.Worktree || checked.Repo != row.Repo {
			return nil, failed, proto.Errorf(proto.CodeNotReady, "spawn directory changed after it was checked")
		}
		row.SameRepo = checked.SameRepo
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	if ctx.Err() != nil {
		return nil, failed, spawnrules.SpawnError(ctx.Err())
	}
	if !st.activeLocked() {
		return nil, proto.SpawnEndedReasonCancelled, cancelledSpawn("cancelled")
	}
	// Read under st.mu: typing while this batch waited for it still counts as
	// recent input (§5.3). Not under the presets lock, which only ever waits
	// on short file writes, so a slow tmux does not hold up presets.set.
	last, err := st.previousInput(ctx, batch, rows, true)
	if err != nil {
		return nil, failed, err
	}
	if ctx.Err() != nil {
		return nil, failed, spawnrules.SpawnError(ctx.Err())
	}
	// The last check and publication share the presets lock (ADR-0066, 0018):
	// a presets.set that has returned is seen here, and one that starts now
	// waits until this batch is reserved. Taken after st.mu, so the lock is
	// never held while waiting on this stand-in, and presets.set takes nothing
	// else.
	config, err := st.serve.cli.launchDir(false)
	if err != nil {
		return nil, failed, proto.Errorf(proto.CodeNotReady, "preset settings are unavailable")
	}
	defer config.Close()
	if err := config.lock(); err != nil {
		return nil, failed, proto.Errorf(proto.CodeNotReady, "preset settings lock failed")
	}
	file, fileErr := st.readPresets()
	if reason, err := checkStandinBatchPresets(batch, file, fileErr); err != nil {
		return nil, reason, err
	}
	settings, presets := st.settingsLocked(file)
	spawner := standinSpawner{serve: st.serve, settings: settings, input: last, tokens: tokens}
	for _, old := range batch.presets {
		if !slices.ContainsFunc(presets, func(p standinPreset) bool { return p.Kind == old.Kind && p.Name == old.Name && p.execFp == old.execFp }) {
			if auto {
				return nil, failed, proto.Errorf(proto.CodePolicyDenied, "the permission level changed; ask again")
			}
			return nil, failed, proto.Errorf(proto.CodePolicyDenied, "the preset changed after the card was shown; ask again")
		}
	}
	if auto {
		levels := spawnrules.SpawnLevelsNow(rows, settings.ForCaller(batch.parent.AgentKind), settings.Places, spawner.LastInput)
		if spawnrules.EffectiveLevel(levels, true, "") != spawnrules.Auto {
			if st.unattended {
				return nil, proto.SpawnEndedReasonDenied, unattendedConfirmationRequired()
			}
			return nil, failed, proto.Errorf(proto.CodePolicyDenied, "the permission level changed; ask again")
		}
	}
	// Taken over while it waited: the new owner answers this card (§5.8).
	if ctx.Err() != nil {
		return nil, failed, spawnrules.SpawnError(ctx.Err())
	}
	if !st.activeLocked() {
		return nil, proto.SpawnEndedReasonCancelled, cancelledSpawn("cancelled")
	}
	params, err := state.Reserve(batch.parent, ownerInfo, rows, spawner, ids, auto, settings.MaxRunning)
	if err != nil {
		return nil, failed, err
	}
	if reason, err := st.claim(r, true); err != nil {
		for _, p := range params {
			state.Failed(p.ID)
		}
		return nil, reason, err
	}
	return params, "", nil
}

type standinSpawner struct {
	serve    *serveState
	settings spawnrules.SpawnSettings
	input    func(string) time.Time
	tokens   standinTokens
}

func (sp standinSpawner) Settings() spawnrules.SpawnSettings { return sp.settings }
func (sp standinSpawner) LastInput(session string) time.Time { return sp.input(session) }
func (sp standinSpawner) CheckCwd(ctx context.Context, p proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
	return sp.serve.standinCheckCwd(ctx, p, sp.tokens)
}
func (sp standinSpawner) Launch(ctx context.Context, p proto.AgentLaunchParams) (proto.AgentLaunchResult, error) {
	result, err := sp.serve.launchSpawn(ctx, p)
	if err != nil {
		return proto.AgentLaunchResult{}, err
	}
	return result.(proto.AgentLaunchResult), nil
}

func (standinSpawner) SessionName(cwd string, taken func(string) bool) string {
	return proto.SessionName(path.Base(cwd), taken)
}

func (st *standin) lockRoute(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case st.route <- struct{}{}:
		return nil
	}
}

func (st *standin) unlockRoute() { <-st.route }
