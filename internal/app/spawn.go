package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/chana"
	"phroura/internal/chanb"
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

func (s connectionSpawner) Settings() chana.SpawnSettings {
	s.app.spawnMu.Lock()
	defer s.app.spawnMu.Unlock()
	settings := s.app.spawnSettings
	settings.Places = slices.Clone(settings.Places)
	settings.Presets = slices.Clone(settings.Presets)
	settings.Visible = maps.Clone(settings.Visible)
	for kind, visible := range settings.Visible {
		settings.Visible[kind] = slices.Clone(visible)
	}
	return settings
}

func (s connectionSpawner) LastInput(session string) time.Time {
	s.app.spawnMu.Lock()
	defer s.app.spawnMu.Unlock()
	return s.app.inputAt[session]
}

// LastInputFor is called on a channel worker with the previous round's verified
// tmux identity. The local input clock is read after the RPC to include typing
// that happened during it.
func (s connectionSpawner) LastInputFor(ctx context.Context, p proto.TmuxLastInputParams) time.Time {
	var remote time.Time
	if serve := s.c.serveClient(); serve != nil && s.c.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(ctx, chanb.CallTimeout)
		defer cancel()
		if result, err := serve.TmuxLastInput(ctx, p); err == nil {
			remote, _ = time.Parse(time.RFC3339, result.At)
		}
	}
	local := s.LastInput(p.Session)
	if remote.After(local) {
		return remote
	}
	return local
}

const inputHistoryTTL = 10 * time.Minute

// The first terminal input of every terminalInputInterval goes to serve; after
// a failed report the next one waits terminalInputRetry, so that a serve that
// keeps refusing gets one call a second at most, not one per key (§6.31).
const (
	terminalInputInterval = 10 * time.Second
	terminalInputRetry    = time.Second
)

// noteInput records local terminal or Chat input for the delegation card
// (§5.3). It can run on the UI thread or the terminal's writer.
func (a *App) noteInput(session string) {
	if session == "" {
		return
	}
	a.spawnMu.Lock()
	defer a.spawnMu.Unlock()
	if a.inputAt == nil {
		a.inputAt = map[string]time.Time{}
	}
	now := time.Now()
	a.inputAt[session] = now
	a.notePresence(now)
	// Bounded: entries past the floor say nothing any more.
	for name, at := range a.inputAt {
		if now.Sub(at) > inputHistoryTTL {
			delete(a.inputAt, name)
		}
	}
}

// notePresence tells the phone that the user is at the desktop, so that its
// spawn offers stay quiet (ADR-0093): any key in a terminal does, typing or not.
func (a *App) notePresence(now time.Time) {
	if a.o.desktopInput != nil {
		a.o.desktopInput.Store(now.UnixNano())
	}
}

// terminalInputReport is a session's last report to serve: serve, as the
// connection may restart it, so that one serve's report never stands for
// another's.
type terminalInputReport struct {
	at       time.Time
	inFlight bool
	serve    *chanb.Client
}

// noteTerminalInput also reports the first input in each reporting interval to
// serve (§6.31). Reservation and completion share the connection's mutex.
func (a *App) noteTerminalInput(c *connection, session string) {
	a.noteInput(session)
	if session == "" || c == nil || c.ctx.Err() != nil {
		return
	}
	serve := c.serveClient()
	if serve == nil {
		return
	}
	if _, ready := serve.Hello(); !ready {
		return
	}
	now := a.now()
	c.mu.Lock()
	if c.serve != serve {
		c.mu.Unlock()
		return
	}
	// A previous serve's entries, in flight or not, say nothing about this one.
	for name, report := range c.inputReports {
		if report.serve != serve || !report.inFlight && now.Sub(report.at) > inputHistoryTTL {
			delete(c.inputReports, name)
		}
	}
	if last, reported := c.inputReports[session]; reported && (last.inFlight || now.Sub(last.at) < terminalInputInterval) {
		c.mu.Unlock()
		return
	}
	if c.inputReports == nil {
		c.inputReports = make(map[string]terminalInputReport)
	}
	reservation := terminalInputReport{at: now, inFlight: true, serve: serve}
	c.inputReports[session] = reservation
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		err := serve.TmuxNoteInput(ctx, proto.TmuxNoteInputParams{Session: session})
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.inputReports[session] != reservation {
			return // dropped with its serve, and maybe reserved again since
		}
		if err != nil {
			c.inputReports[session] = terminalInputReport{at: a.now().Add(terminalInputRetry - terminalInputInterval), serve: serve}
		} else {
			c.inputReports[session] = terminalInputReport{at: now, serve: serve}
		}
	}()
}

// presetFingerprint is §5.5's presetFp: what a preset compiles to, so that a
// change of any setting, the agent's own defaults included, shows.
func presetFingerprint(p view.ResolvedPreset) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{p.Kind, p.Mode, p.DelegateCommand, p.DelegateResume, p.SystemPayload}, "\x00")))
	return hex.EncodeToString(sum[:8])
}

// validOr is s when valid says so, else "": a raw preset's model is not checked.
func validOr(s string, valid func(string) bool) string {
	if s != "" && valid(s) {
		return s
	}
	return ""
}

func (s connectionSpawner) SessionName(cwd string, taken func(string) bool) string {
	return proto.SessionName(path.Base(cwd), taken)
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

// syncSpawnSettings publishes a whole immutable setting on the UI thread.
// Unchanged frames compare the settings without rebuilding commands.
func (a *App) syncSpawnSettings() {
	settings := a.m.Settings
	if a.spawnSettingsVersion != 0 && slices.Equal(a.appliedSpawnAgents, settings.Agents) && a.appliedSubagents.Equal(settings.Subagents) {
		return
	}
	a.appliedSpawnAgents = slices.Clone(settings.Agents)
	a.appliedSubagents = settings.Subagents.Clone()
	published := chana.SpawnSettings{Off: settings.Subagents.Off, Visible: a.appliedSubagents.Visibility, MaxRunning: settings.Subagents.MaxRunning}
	for _, p := range settings.Subagents.Places {
		if p.Host == a.o.Host {
			published.Places = append(published.Places, chana.SpawnPlace{Repo: p.Repo, Dir: p.Dir})
		}
	}
	for _, p := range view.ResolvePresets(settings.Agents, settings.Subagents) {
		if !p.Usable() || p.Disabled {
			continue
		}
		published.Presets = append(published.Presets, chana.SpawnPreset{
			Name: p.Name, Kind: p.Kind, Mode: p.Mode, Command: p.Command, Resume: p.Resume,
			Description: p.Description, Level: chana.Level(p.Level), System: p.System,
			SystemPayload: p.SystemPayload, NoSplit: p.NoSplit,
			Fp: presetFingerprint(p), Model: validOr(p.Entry.Model, proto.ValidPresetModel), Effort: validOr(p.Entry.Effort, proto.ValidPresetEffort),
			DelegateCommand: p.DelegateCommand, DelegateResume: p.DelegateResume,
		})
	}
	a.permissions.Publish(func() {
		a.spawnMu.Lock()
		a.spawnSettings = published
		a.spawnMu.Unlock()
	})
	a.spawnSettingsVersion++
	a.endSpawnCards(published)
}

func spawnCardEnd(r chana.PendingRequest, settings chana.SpawnSettings) chana.EndReason {
	if r.Method != proto.MethodAgentSpawn {
		return ""
	}
	if settings.Off {
		return chana.EndSpawnOff
	}
	for _, row := range r.Spawn {
		if !settings.Sees(r.SpawnCaller, row.Kind, row.Preset) ||
			!slices.ContainsFunc(settings.Presets, func(p chana.SpawnPreset) bool { return p.Kind == row.Kind && p.Name == row.Preset }) {
			return chana.EndPresetGone
		}
	}
	return ""
}

func (a *App) endSpawnCards(settings chana.SpawnSettings) {
	for id, card := range a.permissionCards {
		if reason := spawnCardEnd(card.request, settings); reason != "" {
			a.resolveCard(id, card.connection, card.request.End(reason), false)
		}
	}
}

func spawnSubject(r chana.PendingRequest) view.Request {
	rows := make([]view.SpawnRow, len(r.Spawn))
	for i, p := range r.Spawn {
		rows[i] = view.SpawnRow{Name: p.Name, Kind: p.Kind, Preset: p.Preset, Mode: p.Mode, Command: p.Command, CWD: p.CWD, Worktree: p.Worktree, Others: slices.Clone(p.Others), Resume: p.Resume, Prompt: p.Prompt, System: p.System,
			Round: p.Round, Replaces: p.PrevSession, RecentInput: p.RecentInput, Outside: !p.SameRepo && !p.Allowed,
			Writes: slices.Clone(p.Writes), Checks: slices.Clone(p.Checks)}
	}
	return view.Request{Kind: view.ReqConfirm, Confirm: &view.Confirm{Method: view.ConfirmSpawn, Target: r.Target, Spawn: rows, Places: spawnPlaces(r.Spawn)}}
}

// spawnPlaces uses only the checked rows that still need directory permission.
// Host is filled in by the App only after an accepted user decision.
func spawnPlaces(rows []chana.SpawnRow) []view.SpawnPlace {
	var places []view.SpawnPlace
	for _, row := range rows {
		if row.SameRepo || row.Allowed {
			continue
		}
		p := view.SpawnPlace{Repo: row.Repo}
		if p.Repo == "" {
			p.Dir = row.CWD
		}
		if !slices.Contains(places, p) {
			places = append(places, p)
		}
	}
	return places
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
		archived.Spawn[i].System = ""
		archived.Spawn[i].Command = ""
		archived.Spawn[i].Checks = nil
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
	if a.m.Settings.Subagents.Off || !on || s == nil || s.Parent == "" {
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
