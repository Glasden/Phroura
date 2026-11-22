// Package spawnrules implements the shared rules for agent.spawn and agent.presets.
package spawnrules

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	// Fp fingerprints what the preset compiles to; Model and Effort are what
	// it says (§5.5). A delegation's next round reports their changes.
	Fp, Model, Effort string
	// DelegateCommand and DelegateResume are what a delegation runs instead,
	// with the question dialog turned off (ADR-0027); empty means the same.
	DelegateCommand, DelegateResume string
}

// SpawnPlace identifies an allowed repository or an exact directory.
type SpawnPlace struct{ Repo, Dir string }

// SpawnSettings is what the user set for sub-agents (ADR-0018), published whole.
type SpawnSettings struct {
	Off        bool
	Places     []SpawnPlace        // only this connection's host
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

// FindSpawnPreset looks up a requested preset among the caller's visible presets.
func FindSpawnPreset(presets []SpawnPreset, kind, name string) (*SpawnPreset, error) {
	for i := range presets {
		if presets[i].Kind == kind && presets[i].Name == name {
			return &presets[i], nil
		}
	}
	return nil, proto.Errorf(proto.CodeNotFound, "spawn preset not found; run phroura presets")
}

// ResolveSpawnRow applies a preset's launch mode and command, including delegation and resume.
func ResolveSpawnRow(c proto.AgentSpawnChild, preset *SpawnPreset) (SpawnRow, error) {
	// tui mode tells turns through the agent's hooks; exec needs none (ADR-0016).
	if preset.Mode != proto.SpawnModeExec {
		if spec, known := proto.LookupAgent(c.Kind); preset.Mode != proto.SpawnModeTUI || !known || !spec.Spawn {
			return SpawnRow{}, proto.Errorf(proto.CodeUnsupported, "this agent cannot run in tui mode; use a preset with mode exec")
		}
	}
	command, resume := preset.Command, preset.Resume
	if c.Round > 0 && preset.DelegateCommand != "" {
		command, resume = preset.DelegateCommand, preset.DelegateResume
	}
	if c.Resume != "" {
		if resume == "" || !proto.ValidAgentSessionID(c.Resume) {
			return SpawnRow{}, proto.Errorf(proto.CodeInvalidParams, "preset cannot resume this conversation")
		}
		command = strings.ReplaceAll(resume, "{id}", c.Resume)
	}
	if command == "" || !proto.ValidInputLine(command) {
		return SpawnRow{}, proto.Errorf(proto.CodeInvalidParams, "preset has no usable command")
	}
	return SpawnRow{Name: c.Name, Kind: c.Kind, Preset: c.PresetName(), Mode: preset.Mode, Command: command, Resume: c.Resume, Prompt: c.Prompt, Level: preset.Level, System: preset.System, SystemPayload: preset.SystemPayload, NoSplit: preset.NoSplit,
		Round: c.Round, Prev: c.Prev, MsgKey: c.MsgKey, Writes: slices.Clone(c.Writes), Checks: slices.Clone(c.Checks), Fp: preset.Fp, Model: preset.Model, Effort: preset.Effort}, nil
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
	Repo                                                             string
	Allowed                                                          bool
	// A delegation's round (ADR-0027). PrevSession is the session the card says
	// closes first; RecentInput that the user typed in it lately, which raises
	// the level (§5.3).
	Round          int
	PrevSession    string
	RecentInput    bool
	Writes, Checks []string
	Prev, MsgKey   string              `json:"-"`
	Replace        *proto.SpawnReplace `json:"-"`
	Fp, Model      string              `json:"-"`
	Effort         string              `json:"-"`
}

// Spawner provides settings, session naming and launch operations. Settings and
// SessionName are memory-only. Settings runs outside SpawnState's lock and may
// run under the caller's policy lock, which its publisher takes first. SessionName
// runs under SpawnState's lock and must not call back.
// CheckCwd and Launch can perform I/O and run on workers.
type Spawner interface {
	Settings() SpawnSettings
	SessionName(cwd string, taken func(string) bool) string
	CheckCwd(context.Context, proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error)
	Launch(context.Context, proto.AgentLaunchParams) (proto.AgentLaunchResult, error)
	// LastInput is when the user last typed into the session's terminal or sent
	// from its Chat; zero when never. Memory-only, like Settings.
	LastInput(session string) time.Time
}

// spawnInputFloor is how recent the user's input in a delegation's previous
// session makes its next round need a card (§5.3): someone may be taking over.
const spawnInputFloor = 120 * time.Second

// spawnReserveTTL is how long a started child may take to show in a snapshot.
// Past it the child is taken as gone: closed before any snapshot saw it, or
// Started on a connection that ended. It would otherwise count against the
// limits until the terminal exits.
const spawnReserveTTL = 30 * time.Second

// SpawnParent identifies the verified parent tmux session and requesting pane.
type SpawnParent struct{ ID, Created, Socket, Name, CWD, Pane, AgentKind string }
type spawnReservation struct {
	Parent        SpawnParent
	Name, Session string
	// Started is zero while the launch runs: a slow launch is not a lost one.
	Started time.Time
}

// SpawnState is shared by successive connections so reconnects preserve the
// rate and successful launches whose snapshot has not arrived yet. The latest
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

// NewSpawnIDs generates one child identity per row before reserving a batch.
func NewSpawnIDs(n int) ([]string, error) {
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

// SpawnOff returns the denial for the sub-agent settings switch.
func SpawnOff() *proto.Error {
	return proto.Errorf(proto.CodePolicyDenied, "%s", proto.SpawnOffMessage).With("cause", proto.SpawnCauseOff)
}

// SpawnDenied returns a caller denial with the supplied protocol cause.
func SpawnDenied(cause string) *proto.Error {
	return proto.Errorf(proto.CodePolicyDenied, "caller cannot spawn children (%s)", cause).With("cause", cause)
}

func (s *SpawnState) parentLocked(owner *proto.SessionInfo, pane string) (SpawnParent, error) {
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
			parent := SpawnParent{ID: ts.ID, Created: ts.Created, Socket: s.snapshot.Socket, Name: ts.Name, CWD: cwd, Pane: pane, AgentKind: kind}
			if ts.Spawn != nil {
				return parent, SpawnDenied(proto.SpawnCauseRecursion)
			}
			return parent, nil
		}
	}
	return SpawnParent{}, SpawnDenied(proto.SpawnCauseUnresolved)
}

// Parent resolves the verified session and pane and rejects recursive spawns.
func (s *SpawnState) Parent(owner *proto.SessionInfo, pane string) (SpawnParent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.parentLocked(owner, pane)
}

// CallerKind also works for child sessions; listing presets need not permit spawning.
func (s *SpawnState) CallerKind(owner *proto.SessionInfo, pane string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	parent, _ := s.parentLocked(owner, pane)
	return parent.AgentKind
}

// SameSpawnParent compares tmux session identity across snapshots.
func SameSpawnParent(a, b SpawnParent) bool {
	return a.ID == b.ID && a.Created == b.Created && a.Socket == b.Socket
}

func (s *SpawnState) limitLocked(n int, now time.Time, maxRunning int, replacing map[string]bool) error {
	if maxRunning <= 0 || maxRunning > proto.MaxSpawnRunning {
		maxRunning = proto.MaxSpawnRunning
	}
	s.pruneLocked(now)
	alive, running := len(s.reserved), len(s.reserved)
	for _, ts := range s.snapshot.Sessions {
		if ts.Spawn != nil && !replacing[ts.Spawn.ID] {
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

func (s *SpawnState) namesLocked(parent SpawnParent, replacing map[string]bool) map[string]bool {
	names := map[string]bool{}
	for _, ts := range s.snapshot.Sessions {
		if ts.Spawn != nil && ts.Spawn.Parent == parent.ID && !replacing[ts.Spawn.ID] {
			names[ts.Spawn.Name] = true
		}
	}
	for _, r := range s.reserved {
		if SameSpawnParent(r.Parent, parent) {
			names[r.Name] = true
		}
	}
	return names
}

// spawnReplacing is the previous rounds a batch continues (§5.5): their
// sessions close first, so neither their names nor their places count.
func spawnReplacing(rows []SpawnRow) map[string]bool {
	replacing := map[string]bool{}
	for _, row := range rows {
		if row.Prev != "" {
			replacing[row.Prev] = true
		}
	}
	return replacing
}

// Previous finds a delegation's previous round in the snapshot (§5.5): nil when
// it is gone, an error when it is not the caller's child of that name.
func (s *SpawnState) Previous(parent SpawnParent, prev, name string) (*proto.TmuxSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.snapshot.Sessions {
		ts := &s.snapshot.Sessions[i]
		if ts.Spawn == nil || ts.Spawn.ID != prev {
			continue
		}
		if ts.Spawn.Parent != parent.ID || ts.Spawn.Name != name || !proto.ValidTmuxSessionID(ts.ID) || ts.Created == "" {
			return nil, proto.Errorf(proto.CodeInvalidParams, "prev is not this caller's delegation of that name")
		}
		session := *ts
		return &session, nil
	}
	return nil, nil
}

// PrepareNames assigns default names and checks the batch against current limits.
func (s *SpawnState) PrepareNames(parent SpawnParent, rows []SpawnRow, maxRunning int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	replacing := spawnReplacing(rows)
	names := s.namesLocked(parent, replacing)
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
	return s.limitLocked(len(rows), time.Now(), maxRunning, replacing)
}

// Reserve claims the rows' places. sameDir is for a run no card approved, whose
// level rests on sameRepo: the caller's pane must still be where it was checked.
func (s *SpawnState) Reserve(parent SpawnParent, owner *proto.SessionInfo, rows []SpawnRow, spawner Spawner, ids []string, sameDir bool, maxRunning int) ([]proto.AgentLaunchParams, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.parentLocked(owner, parent.Pane)
	if !SameSpawnParent(parent, current) || sameDir && current.CWD != parent.CWD {
		return nil, SpawnDenied(proto.SpawnCauseUnresolved)
	}
	if err != nil {
		return nil, err
	}
	replacing := spawnReplacing(rows)
	if err := s.limitLocked(len(rows), time.Now(), maxRunning, replacing); err != nil {
		return nil, err
	}
	names := s.namesLocked(parent, replacing)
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
			Mode: row.Mode, Input: row.Command, Prompt: row.Prompt, System: row.SystemPayload, Parent: parent.ID, ParentSocket: parent.Socket,
			ParentName: current.Name, Resume: row.Resume, Name: row.Name,
			Round: row.Round, Prev: row.Prev, MsgKey: row.MsgKey, Writes: row.Writes, Checks: row.Checks}
		if row.Round > 0 {
			params[i].PresetFp, params[i].Model, params[i].Effort, params[i].Replace = row.Fp, row.Model, row.Effort, row.Replace
		}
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

// Started records a successful launch and starts its reservation timeout.
func (s *SpawnState) Started(id string) {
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

// Failed releases both the child and rate reservations for a failed launch.
func (s *SpawnState) Failed(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.reserved, id)
	delete(s.starts, id)
}

// SpawnRouteHolds reports whether a run may still act for the session it was
// approved for. resolved is the revision current was resolved at, now the
// policy's. A run no card approved also needs the route its level was computed
// from, checked: sameRepo and the caller's identity hold only for that route.
func SpawnRouteHolds(auto bool, approved, current *proto.SessionInfo, checked, resolved, now uint64) bool {
	if approved == nil || current == nil || approved.Name != current.Name || resolved != now {
		return false
	}
	return !auto || resolved == checked
}

// SpawnPlaceAllowed reports whether a place covers row (ADR-0066): a repository
// by the common dir agent.checkCwd gave, a folder by its canonical path alone,
// never its subfolders. A folder's does not rest on git's answer, so a query
// that failed or timed out widens nothing; an empty value matches nothing.
func SpawnPlaceAllowed(row SpawnRow, places []SpawnPlace) bool {
	return slices.ContainsFunc(places, func(p SpawnPlace) bool {
		return row.Repo != "" && p.Repo == row.Repo || p.Dir != "" && p.Dir == row.CWD
	})
}

// SpawnLevelsNow is rows with the levels their presets have now; one whose preset
// is gone can no longer run.
func SpawnLevelsNow(rows []SpawnRow, presets []SpawnPreset, places []SpawnPlace, lastInput func(string) time.Time) []SpawnRow {
	now := slices.Clone(rows)
	for i := range now {
		now[i].Allowed = SpawnPlaceAllowed(now[i], places)
		now[i].RecentInput = SpawnRecentInput(now[i].PrevSession, lastInput)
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

// SpawnRecentInput reports whether the user typed into session within
// spawnInputFloor (§5.3).
func SpawnRecentInput(session string, lastInput func(string) time.Time) bool {
	if session == "" {
		return false
	}
	at := lastInput(session)
	return !at.IsZero() && time.Since(at) < spawnInputFloor
}

// SpawnError retains stable codes but never the server's arbitrary error text:
// a failed launch may echo its prompt, even when a buggy helper is installed.
func SpawnError(err error) *proto.Error {
	if e, ok := proto.AsError(err); ok {
		return proto.Errorf(e.Code, "spawn operation failed (%s)", proto.ReasonOf(e.Code))
	}
	return proto.Errorf(proto.CodeNotReady, "spawn operation is unavailable")
}
