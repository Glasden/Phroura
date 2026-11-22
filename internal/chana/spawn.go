package chana

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"phroura/internal/proto"
	"phroura/internal/spawnrules"
)

type (
	SpawnPreset   = spawnrules.SpawnPreset
	SpawnPlace    = spawnrules.SpawnPlace
	SpawnSettings = spawnrules.SpawnSettings
	SpawnRow      = spawnrules.SpawnRow
	SpawnState    = spawnrules.SpawnState
	Spawner       = spawnrules.Spawner
)

func (s *session) agentSpawn(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "agent spawn"
	settings := s.a.opts.Spawner.Settings()
	if settings.Off {
		return nil, summary, spawnrules.SpawnOff()
	}
	var p proto.AgentSpawnParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "invalid spawn parameters")
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	a := s.a
	for _, c := range p.Children {
		if a.containsToken(c.Prompt) || a.containsToken(c.CWD) || a.containsToken(c.Name) || a.containsToken(c.Resume) ||
			slices.ContainsFunc(c.Writes, a.containsToken) || slices.ContainsFunc(c.Checks, a.containsToken) {
			return nil, summary, proto.Errorf(proto.CodeInvalidParams, "spawn parameters contain protected channel data")
		}
	}
	owner, revision := a.resolvePermissionSession(s.identity)
	pane := ""
	if s.identity.Tmux != nil {
		pane = s.identity.Tmux.Pane
	}
	parent, err := a.opts.SpawnState.Parent(owner, pane)
	if err != nil {
		return nil, summary, err
	}
	presets := settings.ForCaller(parent.AgentKind)
	rows := make([]SpawnRow, len(p.Children))
	for i, c := range p.Children {
		preset, err := spawnrules.FindSpawnPreset(presets, c.Kind, c.PresetName())
		if err != nil {
			return nil, summary, err
		}
		// The card redacts what it shows, and what runs is not redacted: refused, so
		// that the two stay the same.
		if a.SpawnPresetContainsToken(*preset) {
			return nil, summary, proto.Errorf(proto.CodeInvalidParams, "spawn preset contains protected channel data")
		}
		rows[i], err = spawnrules.ResolveSpawnRow(c, preset)
		if err != nil {
			return nil, summary, err
		}
		if c.Prev != "" {
			previous, err := a.opts.SpawnState.Previous(parent, c.Prev, c.Name)
			if err != nil {
				return nil, summary, err
			}
			if previous != nil {
				rows[i].Replace = &proto.SpawnReplace{TmuxID: previous.ID, Created: previous.Created}
				rows[i].PrevSession = previous.Name
				rows[i].RecentInput = spawnrules.SpawnRecentInput(previous.Name, func(string) time.Time {
					return a.spawnLastInput(ctx, previous)
				})
			}
		}
	}
	for i, c := range p.Children {
		checked, err := a.opts.Spawner.CheckCwd(ctx, proto.AgentCheckCwdParams{CWD: c.CWD, ParentCWD: parent.CWD})
		if err != nil {
			if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
				return nil, summary, proto.Errorf(proto.CodeNotFound, "spawn directory does not exist")
			}
			return nil, summary, spawnrules.SpawnError(err)
		}
		// Repo, optional, is checked as parentCwd is: absolute, without NUL.
		if err := (&proto.AgentCheckCwdParams{CWD: checked.CWD, ParentCWD: checked.Repo}).Validate(); err != nil {
			return nil, summary, proto.Errorf(proto.CodeNotReady, "invalid checked directory")
		}
		if a.containsToken(checked.CWD) || a.containsToken(checked.Repo) {
			return nil, summary, proto.Errorf(proto.CodeInvalidParams, "checked directory contains protected channel data")
		}
		rows[i].CWD, rows[i].Repo, rows[i].SameRepo, rows[i].Worktree, rows[i].Others = checked.CWD, checked.Repo, checked.SameRepo, checked.Worktree, slices.Clone(checked.Sessions)
		rows[i].Allowed = spawnrules.SpawnPlaceAllowed(rows[i], settings.Places)
	}
	if err := a.opts.SpawnState.PrepareNames(parent, rows, settings.MaxRunning); err != nil {
		return nil, summary, err
	}
	for _, row := range rows {
		hash := sha256.Sum256([]byte(row.Prompt))
		summary += fmt.Sprintf(" [preset=%s kind=%s cwd=%q prompt_bytes=%d sha256=%x", row.Preset, row.Kind, row.CWD, len(row.Prompt), hash[:6])
		if row.Round > 0 {
			summary += fmt.Sprintf(" delegation=%s round=%d checks=%d", row.Name, row.Round, len(row.Checks))
		}
		summary += "]"
	}
	cardJSON, _ := json.Marshal(rows)
	var cardRows []SpawnRow
	if json.Unmarshal([]byte(a.safeText(string(cardJSON))), &cardRows) != nil {
		return nil, summary, proto.Errorf(proto.CodeInternalError, "cannot prepare spawn card")
	}
	offer := a.spawnOffer(s.identity, parent, p)
	situationOf := func(owner *proto.SessionInfo) Situation {
		current, err := a.opts.SpawnState.Parent(owner, parent.Pane)
		return Situation{Spawn: cardRows, SpawnParentCWD: a.safeText(parent.CWD), SpawnCaller: parent.AgentKind, spawnOffer: offer, SpawnRouteValid: err == nil && spawnrules.SameSpawnParent(parent, current) && revision == a.opts.Policy.revision}
	}
	origin := s.origin
	result, err := s.authorizeWith(ctx, req, situationOf, p.Wait, summary, "", func(ctx context.Context, approved *proto.SessionInfo, _ any) (result any, runErr error) {
		outcome := &SpawnEvent{}
		defer func() {
			a.emit(Event{Time: time.Now(), Method: proto.MethodAgentSpawn, Origin: origin, Session: approved, Summary: summary, Err: runErr, Spawn: outcome})
		}()
		// Generate randomness before taking either lock.
		ids, err := spawnrules.NewSpawnIDs(len(rows))
		if err != nil {
			return nil, err
		}
		// LastInputFor can call serve. Collect it before resolving the route
		// again and taking the policy lock for the final check.
		inputs := a.spawnInputsNow(ctx, parent, rows)
		// Resolve again after a possibly long confirmation; no callback under locks.
		currentOwner, currentRevision := a.resolvePermissionSession(s.identity)
		// The session's name goes into the prompt file's first line (§6.12).
		if currentOwner != nil && a.containsToken(currentOwner.Name) {
			return nil, proto.Errorf(proto.CodeInvalidParams, "spawn parameters contain protected channel data")
		}
		auto := ctx.Value(autoApproved{}) != nil
		a.opts.Policy.mu.Lock()
		// The settings as they are now, not as the level was computed from them:
		// disabling wins over a card already waiting, and what no card approved
		// must still be allowed without one (§5.3). Read under the lock settings are
		// published under, so that none take effect between this and the reservation.
		settingsNow := a.opts.Spawner.Settings()
		if settingsNow.Off {
			a.opts.Policy.mu.Unlock()
			return nil, spawnrules.SpawnOff()
		}
		levelsNow := spawnrules.SpawnLevelsNow(rows, settingsNow.ForCaller(parent.AgentKind), settingsNow.Places, func(session string) time.Time { return inputs[session] })
		switch level := EffectiveLevel(proto.MethodAgentSpawn, Situation{Spawn: levelsNow, SpawnRouteValid: true}, a.opts.Policy.levels[proto.MethodAgentSpawn]); {
		case level == Disabled:
			a.opts.Policy.mu.Unlock()
			return nil, proto.Errorf(proto.CodePolicyDenied, "this method or preset is disabled")
		case auto && level != Auto:
			a.opts.Policy.mu.Unlock()
			return nil, proto.Errorf(proto.CodePolicyDenied, "the permission level changed; ask again")
		}
		if !spawnrules.SpawnRouteHolds(auto, approved, currentOwner, revision, currentRevision, a.opts.Policy.revision) {
			a.opts.Policy.mu.Unlock()
			return nil, spawnrules.SpawnDenied(proto.SpawnCauseUnresolved)
		}
		params, err := a.opts.SpawnState.Reserve(parent, currentOwner, rows, a.opts.Spawner, ids, auto, settingsNow.MaxRunning)
		a.opts.Policy.mu.Unlock()
		if err != nil {
			return nil, err
		}
		out := proto.AgentSpawnResult{Children: make([]proto.SpawnedChild, 0, len(params)), Wait: proto.CoordinatorWaitOf(parent.AgentKind)}
		for i, p := range params {
			outcome.Parent, outcome.ParentName = p.Parent, p.ParentName
			_, err := a.opts.Spawner.Launch(ctx, p)
			child := proto.SpawnedChild{Name: p.Name}
			if err != nil {
				a.opts.SpawnState.Failed(p.ID)
				e := spawnrules.SpawnError(err)
				child.Error = &proto.SpawnChildError{Reason: proto.ReasonOf(e.Code), Message: e.Message}
				if outcome.Failed == 0 {
					outcome.Reason = child.Error.Reason
				}
				outcome.Failed++
			} else {
				a.opts.SpawnState.Started(p.ID)
				child.ID, child.Session, child.Mode = p.ID, p.Session, p.Mode
				child.PresetFp, child.Model, child.Effort = rows[i].Fp, rows[i].Model, rows[i].Effort
				outcome.Started = append(outcome.Started, p.Name)
				if !rows[i].NoSplit {
					outcome.Children = append(outcome.Children, child)
				}
			}
			out.Children = append(out.Children, child)
		}
		return out, nil
	})
	return result, summary, err
}

// SpawnPresetContainsToken is shared by dispatch and the presets publisher.
func (a *Channel) SpawnPresetContainsToken(p SpawnPreset) bool {
	return slices.ContainsFunc([]string{
		p.Kind, p.Name, p.Mode, string(p.Level), p.Description, p.Command, p.Resume,
		p.DelegateCommand, p.DelegateResume, p.System, p.SystemPayload, p.Fp, p.Model, p.Effort,
	}, a.containsToken)
}

func (a *Channel) spawnLastInput(ctx context.Context, session *proto.TmuxSession) time.Time {
	if spawner, ok := a.opts.Spawner.(interface {
		LastInputFor(context.Context, proto.TmuxLastInputParams) time.Time
	}); ok && !a.containsToken(session.Name) {
		return spawner.LastInputFor(ctx, proto.TmuxLastInputParams{Session: session.Name, ID: session.ID, Created: session.Created})
	}
	return a.opts.Spawner.LastInput(session.Name)
}

func (a *Channel) spawnInputsNow(ctx context.Context, parent spawnrules.SpawnParent, rows []SpawnRow) map[string]time.Time {
	inputs := make(map[string]time.Time)
	for _, row := range rows {
		if row.Replace == nil {
			continue
		}
		previous, err := a.opts.SpawnState.Previous(parent, row.Prev, row.Name)
		if err == nil && previous != nil && previous.ID == row.Replace.TmuxID && previous.Created == row.Replace.Created {
			inputs[row.PrevSession] = a.spawnLastInput(ctx, previous)
		} else {
			inputs[row.PrevSession] = a.opts.Spawner.LastInput(row.PrevSession)
		}
	}
	return inputs
}

func (s *session) agentPresets(ctx context.Context, req *proto.Request) (any, string, error) {
	if s.a.opts.Spawner.Settings().Off {
		return nil, "agent presets", spawnrules.SpawnOff()
	}
	var p struct{}
	if err := req.Decode(&p); err != nil {
		return nil, "agent presets", proto.Errorf(proto.CodeInvalidParams, "invalid presets parameters")
	}
	result, err := s.authorize(ctx, req, Situation{}, 0, "presets", "", func(_ context.Context, owner *proto.SessionInfo, _ any) (result any, runErr error) {
		defer func() {
			s.a.emit(Event{Time: time.Now(), Method: proto.MethodAgentPresets, Origin: s.origin, Session: owner, Summary: "agent presets", Err: runErr})
		}()
		settings := s.a.opts.Spawner.Settings()
		if settings.Off {
			return nil, spawnrules.SpawnOff()
		}
		pane := ""
		if s.identity.Tmux != nil {
			pane = s.identity.Tmux.Pane
		}
		caller := s.a.opts.SpawnState.CallerKind(owner, pane)
		out := proto.AgentPresetsResult{Presets: []proto.AgentPreset{}}
		for _, p := range settings.ForCaller(caller) {
			level := s.a.opts.Policy.Level(proto.MethodAgentSpawn, Situation{Spawn: []SpawnRow{{Level: p.Level, SameRepo: true}}, SpawnRouteValid: true})
			out.Presets = append(out.Presets, proto.AgentPreset{Name: p.Name, Kind: p.Kind, Mode: p.Mode, Description: s.a.safeText(p.Description), Level: string(level)})
		}
		return out, nil
	})
	return result, "agent presets", err
}
