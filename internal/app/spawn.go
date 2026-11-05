package app

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// connectionSpawner never attaches a child or changes the displayed session: only
// the user's setting does, once the batch is out (autoSplit).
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
func (a *App) spawnEvent(c *connection, e chana.Event) {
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
	// A connection gone since says nothing of the window's layout.
	if a.live(c) {
		a.autoSplit(e.Spawn)
	}
}

// spawnRoundGrace is how long a stack opened for a session's children waits for a
// snapshot to show one of them, which comes after the launch. One that never does
// ended at once.
const spawnRoundGrace = 30 * time.Second

// spawnRound marks the stack opened for a session's children (ADR-0017). A round lasts
// while the session has children alive, as the snapshots tell, and no longer than
// this App, which is one host's.
type spawnRound struct {
	stack string
	// closed is the user having closed the stack: this round opens no other.
	closed bool
	// batch is the spawn ids of the latest batch, seen a snapshot having shown one of
	// them, and born when it came: until then a snapshot may just be from before it.
	batch []string
	seen  bool
	born  time.Time
}

// autoSplit shows what a batch started as the setting says: once for the batch, so
// that it resizes the terminals once. It runs after the launches, so that a failed
// one takes no place, and only the user's setting decides (ADR-0017): nothing the
// agent says comes into it.
func (a *App) autoSplit(s *chana.SpawnEvent) {
	v, on := a.m.Settings.AutoSplit.View()
	if !on || s == nil || s.Parent == "" {
		return
	}
	names, batch, seen := a.spawnedNow(s.Children)
	if len(names) == 0 {
		return
	}
	a.watchSpawnRounds()
	// Nothing changing sends no snapshot, for a round whose children went unseen to end by.
	if a.tmux != nil {
		a.endSpawnRounds(*a.tmux)
	}
	if r := a.spawnRounds[s.Parent]; r != nil {
		r.batch, r.seen, r.born = batch, seen, a.now()
		if r.closed || !a.m.JoinStack(r.stack, names) {
			return
		}
	} else {
		// The session as the latest snapshot has it, which a rename may have overtaken
		// the request's name: one no longer there has no place to open beside, whoever
		// has its name now.
		parent := s.ParentName
		if a.tmux != nil {
			i := slices.IndexFunc(a.tmux.Sessions, func(ts proto.TmuxSession) bool { return ts.ID == s.Parent })
			if i < 0 {
				return
			}
			parent = a.tmux.Sessions[i].Name
		}
		id, ok := a.m.OpenBeside(parent, names, v)
		if !ok {
			return
		}
		if a.spawnRounds == nil {
			a.spawnRounds = map[string]*spawnRound{}
		}
		a.spawnRounds[s.Parent] = &spawnRound{stack: id, batch: batch, seen: seen, born: a.now()}
	}
	for _, name := range names {
		a.addSession(name)
	}
	a.attachNew(names)
	a.o.Platform.Post(func() {})
}

// spawnedNow is a batch's children as the latest snapshot has them: the names they go
// by now, a rename having overtaken the launch, their ids, and whether it shows any.
// Names go by the same check as any session's.
func (a *App) spawnedNow(children []proto.SpawnedChild) (names, ids []string, seen bool) {
	for _, child := range children {
		name := child.Session
		if a.tmux != nil && child.ID != "" {
			if i := slices.IndexFunc(a.tmux.Sessions, func(ts proto.TmuxSession) bool {
				return ts.Spawn != nil && ts.Spawn.ID == child.ID
			}); i >= 0 {
				name, seen = a.tmux.Sessions[i].Name, true
			}
		}
		if validSession(name) {
			names, ids = append(names, name), append(ids, child.ID)
		}
	}
	return names, ids, seen
}

// attachNew opens terminals for tabs already in the layout. Their order is the
// order of the tabs; the server can refuse the last (ADR-0015 shows that on the tab).
// They only attach: a child that ended since the launch shows as ended, where opening
// a terminal the usual way would make a shell of that name.
func (a *App) attachNew(names []string) {
	c := a.current
	// A connection unit tests make has no SSH client to open a PTY on.
	if c == nil || c.client == nil || c.ctx.Err() != nil {
		return
	}
	for _, name := range names {
		if a.terminals[name] == nil {
			a.startTerminal(c, name, a.nextTab("t", &a.nextTerminal), true)
		}
	}
}

// watchSpawnRounds notes a stack the user closed, as it goes: a stack's id can come
// back on another later.
func (a *App) watchSpawnRounds() {
	for _, r := range a.spawnRounds {
		if !r.closed {
			var stands bool
			r.stack, stands = a.m.StackNow(r.stack)
			r.closed = !stands
		}
	}
}

// endSpawnRounds ends the rounds of the sessions with no child left alive.
func (a *App) endSpawnRounds(s proto.TmuxSnapshot) {
	alive := map[string]bool{}
	for _, ts := range s.Sessions {
		if ts.Spawn == nil {
			continue
		}
		alive[ts.Spawn.Parent] = true
		if r := a.spawnRounds[ts.Spawn.Parent]; r != nil && slices.Contains(r.batch, ts.Spawn.ID) {
			r.seen = true
		}
	}
	for parent, r := range a.spawnRounds {
		if !alive[parent] && (r.seen || a.now().Sub(r.born) > spawnRoundGrace) {
			delete(a.spawnRounds, parent)
		}
	}
}
