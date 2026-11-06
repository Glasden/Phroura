package chana

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

// SpawnPreset is local configuration, never accepted from channel A.
type SpawnPreset struct {
	Name, Kind, Mode, Command, Resume, Description string
	Level                                          Level
	System, SystemPayload                          string
	NoSplit                                        bool
}

// SpawnSettings is what the user set for sub-agents (ADR-0018), published whole.
type SpawnSettings struct {
	Off        bool
	Presets    []SpawnPreset       // only those enabled
	Visible    map[string][]string // caller's kind -> "kind/name" it may see; a kind absent sees all
	MaxRunning int                 // 0 is proto.MaxSpawnRunning; never above it
}

// ForCaller returns the enabled presets visible to the verified caller's kind.
func (s SpawnSettings) ForCaller(kind string) []SpawnPreset {
	out := make([]SpawnPreset, 0, len(s.Presets))
	for _, p := range s.Presets {
		if s.Sees(kind, p.Kind, p.Name) {
			out = append(out, p)
		}
	}
	return out
}

// Sees reports whether the caller's visibility rule includes a preset.
func (s SpawnSettings) Sees(caller, kind, name string) bool {
	visible, configured := s.Visible[caller]
	return caller == "" || !configured || slices.Contains(visible, kind+"/"+name)
}

// SpawnRow contains resolved, immutable card data. Prompt and System are private;
// they must not be copied into activity records.
type SpawnRow struct {
	Name, Kind, Preset, Mode, Command, CWD, Worktree, Resume, Prompt string
	System                                                           string
	SystemPayload                                                    string `json:"-"`
	NoSplit                                                          bool   `json:"-"`
	Others                                                           []string
	Level                                                            Level
	SameRepo                                                         bool
}

// Spawner bridges local settings and channel B. Settings and SessionName are
// memory-only; Settings runs outside SpawnState's lock, and may run under
// Policy's, whose lock its publisher takes first (Policy.Publish). SessionName
// runs under SpawnState's lock and must not call back.
// CheckCwd and Launch run on channel workers, never on the UI thread.
type Spawner interface {
	Settings() SpawnSettings
	SessionName(cwd string, taken func(string) bool) string
	CheckCwd(context.Context, proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error)
	Launch(context.Context, proto.AgentLaunchParams) (proto.AgentLaunchResult, error)
}

// spawnReserveTTL is how long a started child may take to show in a snapshot.
// Past it the child is taken as gone: closed before any snapshot saw it, or
// started on a connection that ended. It would otherwise count against the
// limits until the terminal exits.
const spawnReserveTTL = 30 * time.Second

type spawnParent struct{ ID, Created, Socket, Name, CWD, Pane, AgentKind string }
type spawnReservation struct {
	Parent        spawnParent
	Name, Session string
	// Started is zero while the launch runs: a slow launch is not a lost one.
	Started time.Time
}

// SpawnState belongs to the App, like Policy: reconnects must not reset rate
// or forget successful launches whose snapshot has not arrived yet. The latest
// snapshot and reservations share one lock so checking and reserving is atomic.
// No method performs I/O. The zero value is ready for its first snapshot.
type SpawnState struct {
	mu       sync.Mutex
	snapshot proto.TmuxSnapshot
	reserved map[string]spawnReservation
	starts   map[string]time.Time
}

// Update publishes an immutable snapshot. The caller must not mutate its slices.
func (s *SpawnState) Update(snapshot proto.TmuxSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot = snapshot
	for _, ts := range snapshot.Sessions {
		if ts.Spawn != nil {
			delete(s.reserved, ts.Spawn.ID)
		}
	}
	s.pruneLocked(time.Now())
}

func (s *SpawnState) pruneLocked(now time.Time) {
	for id, r := range s.reserved {
		if !r.Started.IsZero() && now.Sub(r.Started) > spawnReserveTTL {
			delete(s.reserved, id)
		}
	}
}

func newSpawnIDs(n int) ([]string, error) {
	ids := make([]string, n)
	for i := range ids {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "cannot create child identity")
		}
		ids[i] = "sp_" + hex.EncodeToString(random[:])
	}
	return ids, nil
}

func spawnOff() *proto.Error {
	return proto.Errorf(proto.CodePolicyDenied, "%s", proto.SpawnOffMessage).With("cause", proto.SpawnCauseOff)
}

func spawnDenied(cause string) *proto.Error {
	return proto.Errorf(proto.CodePolicyDenied, "caller cannot spawn children (%s)", cause).With("cause", cause)
}
func (s *SpawnState) parentLocked(owner *proto.SessionInfo, pane string) (spawnParent, error) {
	if owner != nil {
		for _, ts := range s.snapshot.Sessions {
			if ts.Name != owner.Name {
				continue
			}
			if !proto.ValidTmuxSessionID(ts.ID) || ts.Created == "" {
				break
			}
			cwd, kind, found := "", "", pane == ""
			for _, w := range ts.Windows {
				for _, p := range w.Panes {
					if pane != "" && p.ID == pane || pane == "" && w.Active && p.Active {
						found = true
						cwd = p.CWD
						if p.Agent != nil {
							kind = p.Agent.Kind
						}
					}
				}
			}
			if !found {
				break
			}
			parent := spawnParent{ID: ts.ID, Created: ts.Created, Socket: s.snapshot.Socket, Name: ts.Name, CWD: cwd, Pane: pane, AgentKind: kind}
			if ts.Spawn != nil {
				return parent, spawnDenied(proto.SpawnCauseRecursion)
			}
			return parent, nil
		}
	}
	return spawnParent{}, spawnDenied(proto.SpawnCauseUnresolved)
}
func (s *SpawnState) parent(owner *proto.SessionInfo, pane string) (spawnParent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.parentLocked(owner, pane)
}

// callerKind also works for child sessions; listing presets need not permit spawning.
func (s *SpawnState) callerKind(owner *proto.SessionInfo, pane string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	parent, _ := s.parentLocked(owner, pane)
	return parent.AgentKind
}

func sameSpawnParent(a, b spawnParent) bool {
	return a.ID == b.ID && a.Created == b.Created && a.Socket == b.Socket
}

func (s *SpawnState) limitLocked(n int, now time.Time, maxRunning int) error {
	if maxRunning <= 0 || maxRunning > proto.MaxSpawnRunning {
		maxRunning = proto.MaxSpawnRunning
	}
	s.pruneLocked(now)
	alive, running := len(s.reserved), len(s.reserved)
	for _, ts := range s.snapshot.Sessions {
		if ts.Spawn != nil {
			alive++
			if proto.SpawnRunning(ts.Spawn.State) {
				running++
			}
		}
	}
	for id, at := range s.starts {
		if !at.IsZero() && !at.After(now.Add(-time.Minute)) {
			delete(s.starts, id)
		}
	}
	limit, max, message := "", 0, ""
	switch {
	case alive+n > proto.MaxSpawnAlive:
		limit, max, message = proto.SpawnLimitAlive, proto.MaxSpawnAlive, "at most %d child sessions can stay alive"
	case running+n > maxRunning:
		limit, max, message = proto.SpawnLimitRunning, maxRunning, "at most %d can run at once"
	case len(s.starts)+n > proto.MaxSpawnRate:
		limit, max, message = proto.SpawnLimitRate, proto.MaxSpawnRate, "at most %d can start per minute"
	}
	if limit == "" {
		return nil
	}
	e := proto.Errorf(proto.CodeLimitReached, "child agent limit reached (%s): %s", limit, fmt.Sprintf(message, max)).With("limit", limit).With("max", max)
	if limit == proto.SpawnLimitRate {
		times := make([]time.Time, 0, len(s.starts))
		for _, at := range s.starts {
			if at.IsZero() {
				at = now
			}
			times = append(times, at)
		}
		slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })
		// Wait until enough entries expire for the whole batch.
		at := times[len(times)+n-proto.MaxSpawnRate-1]
		e.With("retryAfter", int(at.Add(time.Minute).Sub(now)/time.Second)+1)
	}
	return e
}
func (s *SpawnState) namesLocked(parent spawnParent) map[string]bool {
	names := map[string]bool{}
	for _, ts := range s.snapshot.Sessions {
		if ts.Spawn != nil && ts.Spawn.Parent == parent.ID {
			names[ts.Spawn.Name] = true
		}
	}
	for _, r := range s.reserved {
		if sameSpawnParent(r.Parent, parent) {
			names[r.Name] = true
		}
	}
	return names
}
func (s *SpawnState) prepareNames(parent spawnParent, rows []SpawnRow, maxRunning int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := s.namesLocked(parent)
	// Reserve explicit names within the batch before choosing defaults.
	for _, row := range rows {
		if row.Name == "" {
			continue
		}
		if names[row.Name] {
			return proto.Errorf(proto.CodeInvalidParams, "child name is already in use")
		}
		names[row.Name] = true
	}
	for i := range rows {
		if rows[i].Name != "" {
			continue
		}
		for n := 1; ; n++ {
			name := fmt.Sprintf("%s-%d", rows[i].Kind, n)
			if !names[name] {
				rows[i].Name = name
				names[name] = true
				break
			}
		}
	}
	return s.limitLocked(len(rows), time.Now(), maxRunning)
}

// reserve claims the rows' places. sameDir is for a run no card approved, whose
// level rests on sameRepo: the caller's pane must still be where it was checked.
func (s *SpawnState) reserve(parent spawnParent, owner *proto.SessionInfo, rows []SpawnRow, spawner Spawner, ids []string, sameDir bool, maxRunning int) ([]proto.AgentLaunchParams, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.parentLocked(owner, parent.Pane)
	if !sameSpawnParent(parent, current) || sameDir && current.CWD != parent.CWD {
		return nil, spawnDenied(proto.SpawnCauseUnresolved)
	}
	if err != nil {
		return nil, err
	}
	if err := s.limitLocked(len(rows), time.Now(), maxRunning); err != nil {
		return nil, err
	}
	names := s.namesLocked(parent)
	taken := map[string]bool{}
	for _, ts := range s.snapshot.Sessions {
		taken[ts.Name] = true
	}
	for _, r := range s.reserved {
		taken[r.Session] = true
	}
	params := make([]proto.AgentLaunchParams, len(rows))
	for i, row := range rows {
		if names[row.Name] {
			return nil, proto.Errorf(proto.CodeInvalidParams, "child name is already in use")
		}
		names[row.Name] = true
		session := spawner.SessionName(row.CWD, func(name string) bool { return taken[name] })
		taken[session] = true

		params[i] = proto.AgentLaunchParams{ID: ids[i], Session: session, CWD: row.CWD, Kind: row.Kind, Preset: row.Preset,
			Mode: row.Mode, Input: row.Command, Prompt: row.Prompt, System: row.SystemPayload, Parent: parent.ID, ParentCreated: parent.Created, ParentSocket: parent.Socket,
			ParentName: current.Name, Resume: row.Resume, Name: row.Name}
		if err := params[i].Validate(); err != nil {
			return nil, err
		}
	}
	if s.reserved == nil {
		s.reserved = map[string]spawnReservation{}
	}
	if s.starts == nil {
		s.starts = map[string]time.Time{}
	}
	for _, p := range params {
		s.reserved[p.ID] = spawnReservation{Parent: parent, Name: p.Name, Session: p.Session}
		s.starts[p.ID] = time.Time{}
	}
	return params, nil
}
func (s *SpawnState) started(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.starts[id] = now
	// A snapshot may already have seen it and released the reservation.
	if r, ok := s.reserved[id]; ok {
		r.Started = now
		s.reserved[id] = r
	}
}

func (s *SpawnState) failed(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.reserved, id)
	delete(s.starts, id)
}

// spawnRouteHolds reports whether a run may still act for the session it was
// approved for. resolved is the revision current was resolved at, now the
// policy's. A run no card approved also needs the route its level was computed
// from, checked: sameRepo and the caller's identity hold only for that route.
func spawnRouteHolds(auto bool, approved, current *proto.SessionInfo, checked, resolved, now uint64) bool {
	if approved == nil || current == nil || approved.Name != current.Name || resolved != now {
		return false
	}
	return !auto || resolved == checked
}

// spawnLevelsNow is rows with the levels their presets have now; one whose preset
// is gone can no longer run.
func spawnLevelsNow(rows []SpawnRow, presets []SpawnPreset) []SpawnRow {
	now := slices.Clone(rows)
	for i := range now {
		now[i].Level = Disabled
		for _, preset := range presets {
			if preset.Kind == now[i].Kind && preset.Name == now[i].Preset {
				now[i].Level = preset.Level
				break
			}
		}
	}
	return now
}

// spawnError retains stable codes but never the server's arbitrary error text:
// a failed launch may echo its prompt, even when a buggy helper is installed.
func spawnError(err error) *proto.Error {
	if e, ok := proto.AsError(err); ok {
		return proto.Errorf(e.Code, "spawn operation failed (%s)", proto.ReasonOf(e.Code))
	}
	return proto.Errorf(proto.CodeNotReady, "spawn operation is unavailable")
}
func (s *session) agentSpawn(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "agent spawn"
	settings := s.a.opts.Spawner.Settings()
	if settings.Off {
		return nil, summary, spawnOff()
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
		if a.containsToken(c.Prompt) || a.containsToken(c.CWD) || a.containsToken(c.Name) || a.containsToken(c.Resume) {
			return nil, summary, proto.Errorf(proto.CodeInvalidParams, "spawn parameters contain protected channel data")
		}
	}
	owner, revision := a.resolvePermissionSession(s.identity)
	pane := ""
	if s.identity.Tmux != nil {
		pane = s.identity.Tmux.Pane
	}
	parent, err := a.opts.SpawnState.parent(owner, pane)
	if err != nil {
		return nil, summary, err
	}
	presets := settings.ForCaller(parent.AgentKind)
	rows := make([]SpawnRow, len(p.Children))
	for i, c := range p.Children {
		var preset *SpawnPreset
		for j := range presets {
			if presets[j].Kind == c.Kind && presets[j].Name == c.PresetName() {
				preset = &presets[j]
				break
			}
		}
		if preset == nil {
			return nil, summary, proto.Errorf(proto.CodeNotFound, "spawn preset not found; run phroura presets")
		}
		// The card redacts what it shows, and what runs is not redacted: refused, so
		// that the two stay the same.
		if a.containsToken(preset.Command) || a.containsToken(preset.Resume) || a.containsToken(preset.System) {
			return nil, summary, proto.Errorf(proto.CodeInvalidParams, "spawn preset contains protected channel data")
		}
		// tui mode tells turns through the agent's hooks; exec needs none (ADR-0016).
		if preset.Mode != proto.SpawnModeExec {
			if spec, known := proto.LookupAgent(c.Kind); preset.Mode != proto.SpawnModeTUI || !known || !spec.Spawn {
				return nil, summary, proto.Errorf(proto.CodeUnsupported, "this agent cannot run in tui mode; use a preset with mode exec")
			}
		}
		command := preset.Command
		if c.Resume != "" {
			if preset.Resume == "" || !proto.ValidAgentSessionID(c.Resume) {
				return nil, summary, proto.Errorf(proto.CodeInvalidParams, "preset cannot resume this conversation")
			}
			command = strings.ReplaceAll(preset.Resume, "{id}", c.Resume)
		}
		if command == "" || !proto.ValidInputLine(command) {
			return nil, summary, proto.Errorf(proto.CodeInvalidParams, "preset has no usable command")
		}
		rows[i] = SpawnRow{Name: c.Name, Kind: c.Kind, Preset: c.PresetName(), Mode: preset.Mode, Command: command, Resume: c.Resume, Prompt: c.Prompt, Level: preset.Level, System: preset.System, SystemPayload: preset.SystemPayload, NoSplit: preset.NoSplit}
	}
	for i, c := range p.Children {
		checked, err := a.opts.Spawner.CheckCwd(ctx, proto.AgentCheckCwdParams{CWD: c.CWD, ParentCWD: parent.CWD})
		if err != nil {
			if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
				return nil, summary, proto.Errorf(proto.CodeNotFound, "spawn directory does not exist")
			}
			return nil, summary, spawnError(err)
		}
		if err := (&proto.AgentCheckCwdParams{CWD: checked.CWD}).Validate(); err != nil {
			return nil, summary, proto.Errorf(proto.CodeNotReady, "invalid checked directory")
		}
		if a.containsToken(checked.CWD) {
			return nil, summary, proto.Errorf(proto.CodeInvalidParams, "checked directory contains protected channel data")
		}
		rows[i].CWD, rows[i].SameRepo, rows[i].Worktree, rows[i].Others = checked.CWD, checked.SameRepo, checked.Worktree, slices.Clone(checked.Sessions)
	}
	if err := a.opts.SpawnState.prepareNames(parent, rows, settings.MaxRunning); err != nil {
		return nil, summary, err
	}
	for _, row := range rows {
		hash := sha256.Sum256([]byte(row.Prompt))
		summary += fmt.Sprintf(" [preset=%s kind=%s cwd=%q prompt_bytes=%d sha256=%x]", row.Preset, row.Kind, row.CWD, len(row.Prompt), hash[:6])
	}
	cardJSON, _ := json.Marshal(rows)
	var cardRows []SpawnRow
	if json.Unmarshal([]byte(a.safeText(string(cardJSON))), &cardRows) != nil {
		return nil, summary, proto.Errorf(proto.CodeInternalError, "cannot prepare spawn card")
	}
	situationOf := func(owner *proto.SessionInfo) Situation {
		current, err := a.opts.SpawnState.parent(owner, parent.Pane)
		return Situation{Spawn: cardRows, SpawnParentCWD: a.safeText(parent.CWD), SpawnCaller: parent.AgentKind, SpawnRouteValid: err == nil && sameSpawnParent(parent, current) && revision == a.opts.Policy.revision}
	}
	origin := s.origin
	result, err := s.authorizeWith(ctx, req, situationOf, p.Wait, summary, "", func(ctx context.Context, approved *proto.SessionInfo, _ any) (result any, runErr error) {
		outcome := &SpawnEvent{}
		defer func() {
			a.emit(Event{Time: time.Now(), Method: proto.MethodAgentSpawn, Origin: origin, Session: approved, Summary: summary, Err: runErr, Spawn: outcome})
		}()
		// Generate randomness before taking either lock.
		ids, err := newSpawnIDs(len(rows))
		if err != nil {
			return nil, err
		}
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
			return nil, spawnOff()
		}
		levelsNow := spawnLevelsNow(rows, settingsNow.ForCaller(parent.AgentKind))
		switch level := EffectiveLevel(proto.MethodAgentSpawn, Situation{Spawn: levelsNow, SpawnRouteValid: true}, a.opts.Policy.levels[proto.MethodAgentSpawn]); {
		case level == Disabled:
			a.opts.Policy.mu.Unlock()
			return nil, proto.Errorf(proto.CodePolicyDenied, "this method or preset is disabled")
		case auto && level != Auto:
			a.opts.Policy.mu.Unlock()
			return nil, proto.Errorf(proto.CodePolicyDenied, "the permission level changed; ask again")
		}
		if !spawnRouteHolds(auto, approved, currentOwner, revision, currentRevision, a.opts.Policy.revision) {
			a.opts.Policy.mu.Unlock()
			return nil, spawnDenied(proto.SpawnCauseUnresolved)
		}
		params, err := a.opts.SpawnState.reserve(parent, currentOwner, rows, a.opts.Spawner, ids, auto, settingsNow.MaxRunning)
		a.opts.Policy.mu.Unlock()
		if err != nil {
			return nil, err
		}
		out := proto.AgentSpawnResult{Children: make([]proto.SpawnedChild, 0, len(params))}
		for i, p := range params {
			outcome.Parent, outcome.ParentName = p.Parent, p.ParentName
			_, err := a.opts.Spawner.Launch(ctx, p)
			child := proto.SpawnedChild{Name: p.Name}
			if err != nil {
				a.opts.SpawnState.failed(p.ID)
				e := spawnError(err)
				child.Error = &proto.SpawnChildError{Reason: proto.ReasonOf(e.Code), Message: e.Message}
				if outcome.Failed == 0 {
					outcome.Reason = child.Error.Reason
				}
				outcome.Failed++
			} else {
				a.opts.SpawnState.started(p.ID)
				child.ID, child.Session, child.Mode = p.ID, p.Session, p.Mode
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

func (s *session) agentPresets(ctx context.Context, req *proto.Request) (any, string, error) {
	if s.a.opts.Spawner.Settings().Off {
		return nil, "agent presets", spawnOff()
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
			return nil, spawnOff()
		}
		pane := ""
		if s.identity.Tmux != nil {
			pane = s.identity.Tmux.Pane
		}
		caller := s.a.opts.SpawnState.callerKind(owner, pane)
		out := proto.AgentPresetsResult{Presets: []proto.AgentPreset{}}
		for _, p := range settings.ForCaller(caller) {
			level := s.a.opts.Policy.Level(proto.MethodAgentSpawn, Situation{Spawn: []SpawnRow{{Level: p.Level, SameRepo: true}}, SpawnRouteValid: true})
			out.Presets = append(out.Presets, proto.AgentPreset{Name: p.Name, Kind: p.Kind, Mode: p.Mode, Description: s.a.safeText(p.Description), Level: string(level)})
		}
		return out, nil
	})
	return result, "agent presets", err
}
