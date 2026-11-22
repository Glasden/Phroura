package spawnrules

import (
	"fmt"
	"path"
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
)

// Reservation tests only provide the memory-only session name allocator.
type nameSpawner struct{ Spawner }

func (nameSpawner) SessionName(cwd string, taken func(string) bool) string {
	for n := 1; ; n++ {
		name := fmt.Sprintf("ph-%s-%d", path.Base(cwd), n)
		if !taken(name) {
			return name
		}
	}
}

func spawnSnapshot() proto.TmuxSnapshot {
	return proto.TmuxSnapshot{Socket: "/tmp/tmux-1000/default", Sessions: []proto.TmuxSession{{Name: "ph-test-1", ID: "$3", Created: "2026-11-04T09:00:00Z", Path: "/srv/parent", Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{ID: "%3", Active: true, CWD: "/srv/parent/pane"}}}}}}}
}

// wantCode fails unless err is a *proto.Error with code.
func wantCode(t *testing.T, err error, code int) *proto.Error {
	t.Helper()
	e, ok := proto.AsError(err)
	if !ok {
		t.Fatalf("error %v, want %s", err, proto.ReasonOf(code))
	}
	if e.Code != code {
		t.Fatalf("error %v, want %s", e, proto.ReasonOf(code))
	}
	return e
}

func TestSpawnLevels(t *testing.T) {
	for _, method := range []Level{"", Auto, Confirm, Disabled} {
		for _, first := range []Level{"", Auto, Confirm, Disabled} {
			for _, second := range []Level{"", Auto, Confirm, Disabled} {
				for _, same := range []bool{false, true} {
					for _, route := range []bool{false, true} {
						rows := []SpawnRow{{Level: first, SameRepo: same}, {Level: second, SameRepo: true}}
						want := Auto
						base := method
						if base == "" {
							base = Confirm
						}
						for _, r := range rows {
							level := r.Level
							if level == "" {
								level = base
							}
							if level == Disabled {
								want = Disabled
								break
							}
							if level == Confirm || !r.SameRepo || !route {
								want = Confirm
							}
						}
						if method == Disabled {
							want = Disabled
						}
						got := EffectiveLevel(rows, route, method)
						if got != want {
							t.Fatalf("method=%s presets=%s,%s same=%v route=%v: %s != %s", method, first, second, same, route, got, want)
						}
					}
				}
			}
		}
	}
}

func TestSpawnAllowedPlaceFloors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		preset Level
		method Level
		recent bool
		route  bool
		want   Level
	}{
		{"allowed", Auto, Auto, false, true, Auto},
		{"preset confirm", Confirm, Auto, false, true, Confirm},
		{"recent input", Auto, Auto, true, true, Confirm},
		{"method disabled", Auto, Disabled, false, true, Disabled},
		{"preset disabled", Disabled, Auto, false, true, Disabled},
		{"route invalid", Auto, Auto, false, false, Confirm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := SpawnRow{Allowed: true, Level: tc.preset, RecentInput: tc.recent}
			if got := EffectiveLevel([]SpawnRow{row}, tc.route, tc.method); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestSpawnPlaceExactMatch(t *testing.T) {
	for _, tc := range []struct {
		row   SpawnRow
		place SpawnPlace
		want  bool
	}{
		{SpawnRow{Repo: "/r/.git", CWD: "/r/sub"}, SpawnPlace{Repo: "/r/.git"}, true},
		{SpawnRow{Repo: "/r/.git", CWD: "/r/sub"}, SpawnPlace{Dir: "/r/sub"}, true},
		{SpawnRow{Repo: "/r/.git", CWD: "/r/sub"}, SpawnPlace{Dir: "/r"}, false},
		{SpawnRow{}, SpawnPlace{}, false},
		{SpawnRow{CWD: "/scratch"}, SpawnPlace{}, false},
		{SpawnRow{Repo: "/r/.git/other"}, SpawnPlace{Repo: "/r/.git"}, false},
		{SpawnRow{CWD: "/scratch"}, SpawnPlace{Dir: "/scratch"}, true},
		{SpawnRow{CWD: "/scratch/sub"}, SpawnPlace{Dir: "/scratch"}, false},
		{SpawnRow{CWD: "/scratch"}, SpawnPlace{Repo: "/scratch"}, false},
	} {
		if got := SpawnPlaceAllowed(tc.row, []SpawnPlace{tc.place}); got != tc.want {
			t.Errorf("row %+v place %+v: %v", tc.row, tc.place, got)
		}
	}
}

func TestSpawnAtomicReservationsAndRateWindow(t *testing.T) {
	state := &SpawnState{}
	state.Update(spawnSnapshot())
	owner := &proto.SessionInfo{Name: "ph-test-1"}
	parent, _ := state.Parent(owner, "")
	rows := make([]SpawnRow, proto.MaxSpawnChildren)
	for i := range rows {
		rows[i] = SpawnRow{Name: fmt.Sprintf("child-%d", i), Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local", CWD: "/srv/work", Prompt: "private"}
	}
	// Both requests pass their first check against the same snapshot.
	other := []SpawnRow{{Name: "other", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local", CWD: "/srv/work", Prompt: "private"}}
	if err := state.PrepareNames(parent, rows, 0); err != nil {
		t.Fatal(err)
	}
	if err := state.PrepareNames(parent, other, 0); err != nil {
		t.Fatal(err)
	}
	ids, err := NewSpawnIDs(len(rows))
	if err != nil {
		t.Fatal(err)
	}
	params, err := state.Reserve(parent, owner, rows, &nameSpawner{}, ids, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	otherIDs, _ := NewSpawnIDs(1)
	_, err = state.Reserve(parent, owner, other, &nameSpawner{}, otherIDs, false, 0)
	if e := wantCode(t, err, proto.CodeLimitReached); e.Data["limit"] != proto.SpawnLimitRunning {
		t.Fatal("concurrent batch bypassed reservation")
	}
	snapshot := spawnSnapshot()
	for _, p := range params {
		state.Started(p.ID)
		snapshot.Sessions = append(snapshot.Sessions, proto.TmuxSession{Name: p.Session, Spawn: &proto.TmuxSpawn{ID: p.ID, Parent: parent.ID, Name: p.Name, State: proto.SpawnStateExited}})
	}
	state.Update(snapshot)
	// Eight exited rows leave four alive slots. Old reservations must not be
	// counted a second time once the snapshot has caught up.
	state.mu.Lock()
	if err := state.limitLocked(4, time.Now(), 0, nil); err != nil {
		t.Fatal("snapshot double-counted successful reservations")
	}
	if len(state.starts) != 8 {
		t.Fatal("snapshot cleared rate")
	}
	// Closing every session changes alive/running, never the rolling rate.
	state.snapshot = spawnSnapshot()
	now := time.Now()
	for n := range proto.MaxSpawnRate {
		state.starts[fmt.Sprintf("rate-%d", n)] = now
	}
	e := wantCode(t, state.limitLocked(1, now, 0, nil), proto.CodeLimitReached)
	if e.Data["limit"] != proto.SpawnLimitRate {
		t.Fatal("wrong rate limit")
	}
	if err := state.limitLocked(1, now.Add(time.Minute+time.Second), 0, nil); err != nil {
		t.Fatal("expired rate window did not clear")
	}
	// An in-flight launch is still reserved even if its RPC takes a minute.
	state.starts["pending"] = time.Time{}
	if err := state.limitLocked(1, now.Add(2*time.Minute), 0, nil); err != nil || len(state.starts) != 1 {
		t.Fatal("in-flight rate reservation expired")
	}
	state.mu.Unlock()
}

// A started child that no snapshot ever shows, closed at once or on a connection
// that ended, must not count against the limits until the terminal exits; a
// launch still running must.
func TestSpawnReservationsExpireOnceStarted(t *testing.T) {
	s := &SpawnState{reserved: map[string]spawnReservation{
		"launching": {},
		"lost":      {Started: time.Now().Add(-spawnReserveTTL - time.Second)},
		"recent":    {Started: time.Now()},
	}}
	s.Update(proto.TmuxSnapshot{})
	if _, lost := s.reserved["lost"]; lost || len(s.reserved) != 2 {
		t.Fatalf("reservations after a snapshot: %+v", s.reserved)
	}
	s.reserved["lost"] = spawnReservation{Started: time.Now().Add(-spawnReserveTTL - time.Second)}
	if err := s.limitLocked(proto.MaxSpawnRunning-2, time.Now(), 0, nil); err != nil {
		t.Fatalf("an expired reservation still counts: %v", err)
	}
	if err := s.limitLocked(proto.MaxSpawnRunning-1, time.Now(), 0, nil); err == nil {
		t.Fatal("a running launch does not count")
	}
}

// A card's approval survives the routes changing while it waits; one no card
// gave rests on the route it was checked against.
func TestSpawnRouteHolds(t *testing.T) {
	one, other := &proto.SessionInfo{Name: "a"}, &proto.SessionInfo{Name: "b"}
	for _, tc := range []struct {
		auto                   bool
		approved, current      *proto.SessionInfo
		checked, resolved, now uint64
		want                   bool
	}{
		{auto: true, approved: one, current: one, checked: 1, resolved: 1, now: 1, want: true},
		{auto: true, approved: one, current: one, checked: 1, resolved: 2, now: 2, want: false},
		{auto: false, approved: one, current: one, checked: 1, resolved: 2, now: 2, want: true},
		{auto: false, approved: one, current: one, checked: 1, resolved: 2, now: 3, want: false},
		{auto: false, approved: one, current: other, checked: 1, resolved: 1, now: 1, want: false},
		{auto: false, approved: nil, current: one, checked: 1, resolved: 1, now: 1, want: false},
		{auto: false, approved: one, current: nil, checked: 1, resolved: 1, now: 1, want: false},
	} {
		if got := SpawnRouteHolds(tc.auto, tc.approved, tc.current, tc.checked, tc.resolved, tc.now); got != tc.want {
			t.Errorf("%+v: %v", tc, got)
		}
	}
}

// sameRepo was checked from the caller's pane: moved since, a run no card
// approved does not start, and one the user approved does.
func TestSpawnAutoNeedsThePaneWhereItWasChecked(t *testing.T) {
	owner := &proto.SessionInfo{Name: "ph-test-1"}
	rows := func() []SpawnRow {
		return []SpawnRow{{Name: "a", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "x", CWD: "/srv/work", Prompt: "p"}}
	}
	state := &SpawnState{}
	state.Update(spawnSnapshot())
	parent, err := state.Parent(owner, "%3")
	if err != nil {
		t.Fatal(err)
	}
	moved := spawnSnapshot()
	moved.Sessions[0].Windows[0].Panes[0].CWD = "/srv/elsewhere"
	state.Update(moved)
	_, err = state.Reserve(parent, owner, rows(), &nameSpawner{}, []string{"sp_0123456789abcdef"}, true, 0)
	wantCode(t, err, proto.CodePolicyDenied)
	if _, err := state.Reserve(parent, owner, rows(), &nameSpawner{}, []string{"sp_0123456789abcdef"}, false, 0); err != nil {
		t.Fatal(err)
	}
}

func TestSpawnSettingsVisibility(t *testing.T) {
	all := []SpawnPreset{{Kind: "codex", Name: "exec"}, {Kind: "codex", Name: "default"}, {Kind: "claude", Name: "exec"}}
	for _, tc := range []struct {
		name, caller string
		visible      map[string][]string
		want         []SpawnPreset
	}{
		{"unset", "claude", nil, all},
		{"unconfigured", "gemini", map[string][]string{"claude": {}}, all},
		{"no agent", "", map[string][]string{"": {}}, all},
		{"none", "claude", map[string][]string{"claude": {}}, []SpawnPreset{}},
		{"selected", "claude", map[string][]string{"claude": {"codex/exec", "missing/key"}}, all[:1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := SpawnSettings{Presets: all, Visible: tc.visible}
			if got := s.ForCaller(tc.caller); !slices.Equal(got, tc.want) {
				t.Fatal(got)
			}
			for _, p := range all {
				if got := s.Sees(tc.caller, p.Kind, p.Name); got != slices.Contains(tc.want, p) {
					t.Fatalf("Sees(%s/%s) = %v", p.Kind, p.Name, got)
				}
			}
		})
	}
}

func TestSpawnCallerKindLookup(t *testing.T) {
	for _, tc := range []struct {
		name, owner, pane, want string
		child                   bool
	}{
		{"requesting pane", "ph-test-1", "%3", "claude", false},
		{"active pane", "ph-test-1", "", "codex", false},
		{"child session", "ph-test-1", "%3", "claude", true},
		{"missing pane", "ph-test-1", "%404", "", false},
		{"missing owner", "gone", "%3", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap := spawnSnapshot()
			panes := &snap.Sessions[0].Windows[0].Panes
			(*panes)[0].Active = false
			(*panes)[0].Agent = &proto.PaneAgent{Kind: proto.AgentClaude}
			*panes = append(*panes, proto.TmuxPane{ID: "%4", Active: true, Agent: &proto.PaneAgent{Kind: proto.AgentCodex}})
			if tc.child {
				snap.Sessions[0].Spawn = &proto.TmuxSpawn{ID: "sp_0123456789abcdef"}
			}
			s := &SpawnState{}
			s.Update(snap)
			if got := s.CallerKind(&proto.SessionInfo{Name: tc.owner}, tc.pane); got != tc.want {
				t.Fatalf("kind = %q, want %q", got, tc.want)
			}
			if got := s.CallerKind(nil, tc.pane); got != "" {
				t.Fatal("unknown owner had a kind")
			}
		})
	}
}

func TestSpawnSnapshotRetiresReservationAndKeepsRate(t *testing.T) {
	state := &SpawnState{}
	state.Update(spawnSnapshot())
	owner := &proto.SessionInfo{Name: "ph-test-1"}
	parent, _ := state.Parent(owner, "")
	rows := []SpawnRow{{Name: "one", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local-command", CWD: "/srv/work", Prompt: "private"}}
	f := &nameSpawner{}
	params, err := state.Reserve(parent, owner, rows, f, []string{"sp_0123456789abcdef"}, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.Reserve(parent, owner, rows, f, []string{"sp_0123456789abcdef"}, false, 0); err == nil {
		t.Fatal("reserved display name reused")
	}
	state.Started(params[0].ID)
	snap := spawnSnapshot()
	snap.Sessions = append(snap.Sessions, proto.TmuxSession{Name: params[0].Session, Spawn: &proto.TmuxSpawn{ID: params[0].ID, Parent: parent.ID, Name: "one", State: proto.SpawnStateRunning}})
	state.Update(snap)
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.reserved) != 0 || len(state.starts) != 1 {
		t.Fatal("snapshot failed to retire reservation or lost rate")
	}
	state.snapshot = spawnSnapshot()
	if len(state.starts) != 1 {
		t.Fatal("closing child reset rate")
	}
}

func TestSpawnFailedReleasesReservation(t *testing.T) {
	state := &SpawnState{}
	state.Update(spawnSnapshot())
	owner := &proto.SessionInfo{Name: "ph-test-1"}
	parent, err := state.Parent(owner, "")
	if err != nil {
		t.Fatal(err)
	}
	rows := []SpawnRow{
		{Name: "one", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local-command", CWD: "/srv/work", Prompt: "private"},
		{Name: "two", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local-command", CWD: "/srv/work", Prompt: "private"},
	}
	ids, err := NewSpawnIDs(len(rows))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.Reserve(parent, owner, rows, nameSpawner{}, ids, false, 0); err != nil {
		t.Fatal(err)
	}
	state.Failed(ids[0])
	state.Started(ids[1])
	if len(state.reserved) != 1 || len(state.starts) != 1 {
		t.Fatal("failed child kept reservation")
	}
}
