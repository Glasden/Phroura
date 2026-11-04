package app

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// connectionSpawner never attaches a child or changes the displayed session.
// Channel workers perform its RPCs; posted tmux snapshots add the left rows.
type connectionSpawner struct {
	app *App
	c   *connection
}

func (s connectionSpawner) Presets() []chana.SpawnPreset {
	s.app.spawnMu.Lock()
	defer s.app.spawnMu.Unlock()
	return slices.Clone(s.app.spawnPresets)
}
func (s connectionSpawner) SessionName(cwd string, taken func(string) bool) string {
	return view.SessionName(path.Base(cwd), taken)
}
func (s connectionSpawner) CheckCwd(ctx context.Context, p proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
	if s.c.ctx.Err() != nil {
		return proto.AgentCheckCwdResult{}, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	serve := s.c.serveClient()
	if serve == nil {
		return proto.AgentCheckCwdResult{}, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	return serve.AgentCheckCwd(ctx, p)
}
func (s connectionSpawner) Launch(ctx context.Context, p proto.AgentLaunchParams) (proto.AgentLaunchResult, error) {
	if s.c.ctx.Err() != nil {
		return proto.AgentLaunchResult{}, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	serve := s.c.serveClient()
	if serve == nil {
		return proto.AgentLaunchResult{}, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	return serve.AgentLaunch(ctx, p)
}

// syncSpawnSettings publishes local commands on the UI thread, so workers do
// not touch Model. No editor exists yet: persistent presets come from Store.
// It runs every frame: it only does anything once the agents' settings change.
func (a *App) syncSpawnSettings() {
	if a.spawnPresets != nil && slices.Equal(a.appliedSpawnAgents, a.m.Settings.Agents) {
		return
	}
	a.appliedSpawnAgents = slices.Clone(a.m.Settings.Agents)
	presets := []chana.SpawnPreset{}
	for _, spec := range proto.Agents {
		info := view.AgentInfoOf(spec.Kind)
		defaults := view.Agent{Kind: spec.Kind}
		command, resume := defaults.LaunchCommand(), defaults.ResumeCommand()
		if ag := a.agent(spec.Kind); ag != nil {
			command, resume = ag.LaunchCommand(), ag.ResumeCommand()
		}
		// tui mode needs the helper's adapter (ADR-0016): a kind without it is not
		// offered one, and its own tui presets are refused before any card.
		if command != "" && spec.Spawn {
			presets = append(presets, chana.SpawnPreset{Name: proto.DefaultSpawnPreset, Kind: spec.Kind, Mode: proto.SpawnModeTUI, Command: command, Resume: resume})
		}
		if info.ExecCommand != "" {
			presets = append(presets, chana.SpawnPreset{Name: proto.SpawnExecPreset, Kind: spec.Kind, Mode: proto.SpawnModeExec, Command: info.ExecCommand, Resume: info.ExecResume})
		}
	}
	for _, p := range a.o.SpawnPresets {
		entry := chana.SpawnPreset{Name: p.Name, Kind: p.Kind, Mode: p.Mode, Command: p.Command, Resume: p.Resume, Description: p.Description, Level: chana.Level(p.Level)}
		index := slices.IndexFunc(presets, func(old chana.SpawnPreset) bool { return old.Kind == p.Kind && old.Name == p.Name })
		if index >= 0 {
			presets[index] = entry
		} else {
			presets = append(presets, entry)
		}
	}
	slices.SortFunc(presets, func(a, b chana.SpawnPreset) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
	a.spawnMu.Lock()
	a.spawnPresets = presets
	a.spawnMu.Unlock()
}

func spawnSubject(r chana.PendingRequest) view.Request {
	rows := make([]view.SpawnRow, len(r.Spawn))
	for i, p := range r.Spawn {
		rows[i] = view.SpawnRow{Name: p.Name, Kind: p.Kind, Preset: p.Preset, Mode: p.Mode, Command: p.Command, CWD: p.CWD, Worktree: p.Worktree, Others: slices.Clone(p.Others), Resume: p.Resume, Prompt: p.Prompt}
	}
	return view.Request{Kind: view.ReqConfirm, Confirm: &view.Confirm{Method: view.ConfirmSpawn, Target: r.Target, Spawn: rows}}
}

// Archived cards must not retain prompts (including expired cards). The
// channel's Event summary separately records length and hash, never text.
func redactSpawnConfirm(q *view.Confirm) *view.Confirm {
	if q == nil || q.Method != view.ConfirmSpawn {
		return q
	}
	archived := *q
	archived.Spawn = slices.Clone(q.Spawn)
	for i := range archived.Spawn {
		archived.Spawn[i].Prompt = ""
		archived.Spawn[i].Command = ""
	}
	return &archived
}

// spawnEvent records what an agent.spawn did: the children's names, and how
// many did not start. The decision on its card, if it had one, has its own
// entry, as a tunnel's has.
func (a *App) spawnEvent(e chana.Event) {
	act := view.Activity{Time: e.Time, Kind: view.ActSpawn}
	if e.Session != nil {
		act.Session = e.Session.Name
	}
	if s := e.Spawn; s != nil {
		act.Count, act.Failed, act.Detail = len(s.Started), s.Failed, strings.Join(s.Started, ", ")
		if act.Count == 0 {
			act.Error = s.Reason
		}
	}
	if e.Err != nil {
		act.Error = errorReason(e.Err)
	}
	a.addActivity(act)
}
