package chana

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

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
						got := EffectiveLevel(proto.MethodAgentSpawn, Situation{Spawn: rows, SpawnRouteValid: route}, method)
						if got != want {
							t.Fatalf("method=%s presets=%s,%s same=%v route=%v: %s != %s", method, first, second, same, route, got, want)
						}
					}
				}
			}
		}
	}
}

type fakeSpawner struct {
	mu         sync.Mutex
	presets    []SpawnPreset
	settings   SpawnSettings
	onSettings func(int, *SpawnSettings)
	calls      int
	// onPresets sees each call's presets, numbered from 1, and may change them.
	onPresets func(call int, presets []SpawnPreset)
	launched  []proto.AgentLaunchParams
	check     func(proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error)
	launch    func(context.Context, proto.AgentLaunchParams) error
	inputs    map[string]time.Time // LastInput by session
}

func (f *fakeSpawner) Settings() SpawnSettings {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	presets := slices.Clone(f.presets)
	if f.onPresets != nil {
		f.onPresets(f.calls, presets)
	}
	settings := f.settings
	settings.Presets = presets
	if f.onSettings != nil {
		f.onSettings(f.calls, &settings)
	}
	return settings
}
func (f *fakeSpawner) SessionName(cwd string, taken func(string) bool) string {
	for n := 1; ; n++ {
		name := fmt.Sprintf("ph-%s-%d", path.Base(cwd), n)
		if !taken(name) {
			return name
		}
	}
}
func (f *fakeSpawner) CheckCwd(_ context.Context, p proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
	if f.check != nil {
		return f.check(p)
	}
	return proto.AgentCheckCwdResult{CWD: path.Clean(p.CWD), SameRepo: true, Worktree: "/srv/work", Sessions: []string{"other"}}, nil
}
func (f *fakeSpawner) Launch(ctx context.Context, p proto.AgentLaunchParams) (proto.AgentLaunchResult, error) {
	f.mu.Lock()
	f.launched = append(f.launched, p)
	f.mu.Unlock()
	if f.launch != nil {
		if err := f.launch(ctx, p); err != nil {
			return proto.AgentLaunchResult{}, err
		}
	}
	return proto.AgentLaunchResult{ID: p.ID, Session: p.Session, TmuxID: "$7", Created: "2026-11-04T10:00:00Z"}, nil
}
func (f *fakeSpawner) LastInput(session string) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inputs[session]
}
func (f *fakeSpawner) launches() []proto.AgentLaunchParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.launched)
}
func spawnSnapshot() proto.TmuxSnapshot {
	return proto.TmuxSnapshot{Socket: "/tmp/tmux-1000/default", Sessions: []proto.TmuxSession{{Name: "ph-test-1", ID: "$3", Created: "2026-11-04T09:00:00Z", Path: "/srv/parent", Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{ID: "%3", Active: true, CWD: "/srv/parent/pane"}}}}}}}
}
func spawnHarness(t *testing.T, tweak func(*Channel, *fakeSpawner)) (*harness, <-chan PendingRequest, *fakeSpawner) {
	f := &fakeSpawner{presets: []SpawnPreset{{Name: "exec", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec, Command: "local-command", Resume: "local-resume {id}"}, {Name: "default", Kind: proto.AgentCodex, Mode: proto.SpawnModeTUI, Command: "local-tui"}}}
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.Spawner = f
		a.opts.SpawnState.Update(spawnSnapshot())
		if tweak != nil {
			tweak(a, f)
		}
	})
	return h, cards, f
}
func spawnParams(n int) proto.AgentSpawnParams {
	p := proto.AgentSpawnParams{}
	for range n {
		p.Children = append(p.Children, proto.AgentSpawnChild{Kind: proto.AgentCodex, Preset: "exec", CWD: "/srv/work/../work", Prompt: "PRIVATE_PROMPT_SENTINEL_71ac"})
	}
	return p
}
func waitSpawn(t *testing.T, c *proto.Conn, id string) proto.AgentSpawnResult {
	t.Helper()
	var result proto.AgentSpawnResult
	if err := call(t, c, proto.MethodRequestWait, waitParams(id, 2), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

// TestSpawnTUILaunchesItsMode: the default preset of a kind with the adapter
// reaches the server as tui, with the local command and nothing from the agent.
func TestSpawnTUILaunchesItsMode(t *testing.T) {
	h, cards, f := spawnHarness(t, nil)
	c := h.helloed(t)
	params := spawnParams(1)
	params.Children[0].Preset = ""
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodAgentSpawn, params, &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if len(r.Spawn) != 1 || r.Spawn[0].Mode != proto.SpawnModeTUI || r.Spawn[0].Command != "local-tui" {
		t.Fatalf("card: %+v", r.Spawn)
	}
	if !r.Decide(Allow) {
		t.Fatal("decision rejected")
	}
	result := waitSpawn(t, c, r.ID)
	if len(result.Children) != 1 || result.Children[0].Error != nil || result.Children[0].Mode != proto.SpawnModeTUI {
		t.Fatalf("result: %+v", result)
	}
	launches := f.launches()
	if len(launches) != 1 || launches[0].Mode != proto.SpawnModeTUI || launches[0].Input != "local-tui" {
		t.Fatalf("launches: %+v", launches)
	}
}

func TestSpawnBatchPrivateAndLocalCommands(t *testing.T) {
	h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
		f.check = func(p proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
			if p.ParentCWD != "/srv/parent/pane" {
				t.Error("parent cwd did not come from snapshot")
			}
			return proto.AgentCheckCwdResult{CWD: "/srv/work", SameRepo: true, Worktree: "/srv/work", Sessions: []string{"other"}}, nil
		}
		f.launch = func(_ context.Context, p proto.AgentLaunchParams) error {
			if p.Name == "codex-1" {
				return proto.Errorf(proto.CodeInternalError, "PRIVATE_PROMPT_SENTINEL_71ac")
			}
			return nil
		}
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	params := spawnParams(2)
	// An unrecognized input field can never supply the launch command.
	raw, _ := json.Marshal(params)
	var untrusted map[string]any
	_ = json.Unmarshal(raw, &untrusted)
	untrusted["input"] = "ATTACK_COMMAND"
	if err := call(t, c, proto.MethodAgentSpawn, untrusted, &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if r.GrantKey != "" || len(r.Spawn) != 2 || r.Spawn[0].Command != "local-command" || r.Spawn[0].CWD != "/srv/work" || r.Spawn[0].Worktree != "/srv/work" || len(r.Spawn[0].Others) != 1 {
		t.Fatal("incomplete resolved spawn card")
	}
	if len(f.launches()) != 0 {
		t.Fatal("started before approval")
	}
	c.Close()
	if !r.Decide(AllowAlways) {
		t.Fatal("decision rejected")
	}
	c = h.helloed(t)
	result := waitSpawn(t, c, r.ID)
	if len(result.Children) != 2 || result.Children[0].Error == nil || result.Children[0].ID != "" || result.Children[0].Mode != "" || result.Children[1].Error != nil || !proto.ValidSpawnID(result.Children[1].ID) {
		t.Fatalf("bad partial result: %+v", result)
	}
	if len(h.a.opts.Policy.Grants()) != 0 {
		t.Fatal("spawn granted always allow")
	}
	launches := f.launches()
	if len(launches) != 2 || launches[0].Session == launches[1].Session || launches[0].Input != "local-command" || launches[0].Parent != "$3" || launches[0].ParentSocket != "/tmp/tmux-1000/default" {
		t.Fatal("launch did not use local command and verified identity")
	}
	b, _ := json.Marshal(result)
	if strings.Contains(string(b), params.Children[0].Prompt) {
		t.Fatal("result leaked prompt")
	}
	checkNoSecrets(t, h.rec, params.Children[0].Prompt)
	h.a.opts.SpawnState.mu.Lock()
	defer h.a.opts.SpawnState.mu.Unlock()
	if len(h.a.opts.SpawnState.reserved) != 1 || len(h.a.opts.SpawnState.starts) != 1 {
		t.Fatal("failed child kept reservation")
	}
}
func TestSpawnCallerAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tweak  func(*Channel, *fakeSpawner)
		params func() proto.AgentSpawnParams
		code   int
		cause  string
	}{
		{name: "unresolved", tweak: func(a *Channel, _ *fakeSpawner) {
			a.opts.Session = func(proto.Origin) *proto.SessionInfo { return nil }
		}, code: proto.CodePolicyDenied, cause: proto.SpawnCauseUnresolved},
		{name: "recursion", tweak: func(a *Channel, _ *fakeSpawner) {
			snap := spawnSnapshot()
			snap.Sessions[0].Spawn = &proto.TmuxSpawn{ID: "sp_0123456789abcdef", State: proto.SpawnStateRunning}
			a.opts.SpawnState.Update(snap)
		}, code: proto.CodePolicyDenied, cause: proto.SpawnCauseRecursion},
		{name: "token_prompt", params: func() proto.AgentSpawnParams { p := spawnParams(1); p.Children[0].Prompt = testToken; return p }, code: proto.CodeInvalidParams},
		{name: "token_cwd", params: func() proto.AgentSpawnParams { p := spawnParams(1); p.Children[0].CWD = "/srv/" + testToken; return p }, code: proto.CodeInvalidParams},
		{name: "unknown_preset", params: func() proto.AgentSpawnParams { p := spawnParams(1); p.Children[0].Preset = "missing"; return p }, code: proto.CodeNotFound},
		{name: "tui_unsupported", tweak: func(_ *Channel, f *fakeSpawner) {
			f.presets = append(f.presets, SpawnPreset{Name: "mine", Kind: proto.AgentPi, Mode: proto.SpawnModeTUI, Command: "local-pi"})
		}, params: func() proto.AgentSpawnParams {
			p := spawnParams(1)
			p.Children[0].Kind, p.Children[0].Preset = proto.AgentPi, "mine"
			return p
		}, code: proto.CodeUnsupported},
		{name: "mode_unknown", tweak: func(_ *Channel, f *fakeSpawner) { f.presets[0].Mode = "server" }, code: proto.CodeUnsupported},
		{name: "resume_missing", tweak: func(_ *Channel, f *fakeSpawner) { f.presets[0].Resume = "" }, params: func() proto.AgentSpawnParams { p := spawnParams(1); p.Children[0].Resume = "01234567-abcd"; return p }, code: proto.CodeInvalidParams},
		{name: "cwd_missing", tweak: func(_ *Channel, f *fakeSpawner) {
			f.check = func(proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
				return proto.AgentCheckCwdResult{}, proto.Errorf(proto.CodeNotFound, "missing")
			}
		}, code: proto.CodeNotFound},
		{name: "not_ready", tweak: func(_ *Channel, f *fakeSpawner) {
			f.check = func(proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
				return proto.AgentCheckCwdResult{}, proto.Errorf(proto.CodeNotReady, "offline")
			}
		}, code: proto.CodeNotReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, cards, f := spawnHarness(t, tc.tweak)
			c := h.helloed(t)
			p := spawnParams(1)
			if tc.params != nil {
				p = tc.params()
			}
			err := call(t, c, proto.MethodAgentSpawn, p, nil)
			e := wantCode(t, err, tc.code)
			if tc.cause != "" && e.Data["cause"] != tc.cause {
				t.Fatal("wrong policy cause")
			}
			if len(cards) != 0 || len(f.launches()) != 0 {
				t.Fatal("invalid request reached confirmation or launch")
			}
		})
	}
}
func TestSpawnRouteChangesCannotUseAuto(t *testing.T) {
	for _, mode := range []string{"revision", "nil_owner", "different_owner"} {
		t.Run(mode, func(t *testing.T) {
			h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
				a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Auto)
				f.check = func(proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
					if mode == "revision" {
						a.opts.Policy.InvalidateRoutes()
					}
					if mode == "nil_owner" {
						a.opts.Session = func(proto.Origin) *proto.SessionInfo {
							a.opts.Policy.InvalidateRoutes()
							return &proto.SessionInfo{Name: "ph-test-1"}
						}
					}
					if mode == "different_owner" {
						a.opts.Session = func(proto.Origin) *proto.SessionInfo { return &proto.SessionInfo{Name: "other"} }
						snap := spawnSnapshot()
						snap.Sessions = append(snap.Sessions, proto.TmuxSession{Name: "other", ID: "$4", Created: "2026-11-04T10:00:00Z"})
						a.opts.SpawnState.Update(snap)
					}
					return proto.AgentCheckCwdResult{CWD: "/srv/work", SameRepo: true}, nil
				}
			})
			c := h.helloed(t)
			var pending proto.PendingResult
			if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &pending); err != nil {
				t.Fatal(err)
			}
			r := receiveCard(t, cards)
			if len(f.launches()) != 0 {
				t.Fatal("stale check used auto")
			}
			r.Decide(Allow)
			if mode == "revision" {
				waitSpawn(t, c, r.ID)
				return
			}
			err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 2), nil)
			e := wantCode(t, err, proto.CodePolicyDenied)
			if e.Data["cause"] != proto.SpawnCauseUnresolved {
				t.Fatal("wrong route failure")
			}
			if len(f.launches()) != 0 {
				t.Fatal("changed owner launched")
			}
		})
	}
}
func TestSpawnPresetsNeverExposeCommands(t *testing.T) {
	h, _, _ := spawnHarness(t, nil)
	c := h.dial(t)
	helloResult, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(helloResult.Methods, proto.MethodAgentSpawn) || !slices.Contains(helloResult.Methods, proto.MethodAgentPresets) {
		t.Fatal("spawn capability not advertised")
	}
	var raw json.RawMessage
	if err := call(t, c, proto.MethodAgentPresets, struct{}{}, &raw); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"command", "local-command", "local-resume", "local-tui"} {
		if strings.Contains(string(raw), text) {
			t.Fatal("presets exposed command")
		}
	}
	var result proto.AgentPresetsResult
	_ = json.Unmarshal(raw, &result)
	if len(result.Presets) != 2 || result.Presets[0].Level != "confirm" {
		t.Fatal("presets omitted effective level")
	}
}
func TestSpawnLimitsAndSnapshotReservations(t *testing.T) {
	for _, limit := range []string{proto.SpawnLimitAlive, proto.SpawnLimitRunning, proto.SpawnLimitRate} {
		t.Run(limit, func(t *testing.T) {
			h, cards, _ := spawnHarness(t, func(a *Channel, _ *fakeSpawner) {
				state := a.opts.SpawnState
				snap := spawnSnapshot()
				if limit == proto.SpawnLimitRate {
					state.starts = map[string]time.Time{}
					for n := range proto.MaxSpawnRate {
						state.starts[fmt.Sprint(n)] = time.Now()
					}
				} else {
					count, st := proto.MaxSpawnAlive, proto.SpawnStateExited
					if limit == proto.SpawnLimitRunning {
						count, st = proto.MaxSpawnRunning, proto.SpawnStateRunning
					}
					for n := range count {
						snap.Sessions = append(snap.Sessions, proto.TmuxSession{Name: fmt.Sprintf("child-%d", n), Spawn: &proto.TmuxSpawn{ID: fmt.Sprint(n), State: st}})
					}
					state.Update(snap)
				}
			})
			c := h.helloed(t)
			e := wantCode(t, call(t, c, proto.MethodAgentSpawn, spawnParams(1), nil), proto.CodeLimitReached)
			if e.Data["limit"] != limit || limit == proto.SpawnLimitRate && e.Data["retryAfter"] == nil {
				t.Fatal("wrong limit data")
			}
			max := map[string]int{proto.SpawnLimitAlive: proto.MaxSpawnAlive, proto.SpawnLimitRunning: proto.MaxSpawnRunning, proto.SpawnLimitRate: proto.MaxSpawnRate}[limit]
			if e.Data["max"] != float64(max) || !strings.Contains(e.Message, fmt.Sprintf("at most %d", max)) {
				t.Fatal("limit omitted its effective maximum", e)
			}
			if len(cards) != 0 {
				t.Fatal("limit showed card")
			}
		})
	}
	h, cards, f := spawnHarness(t, nil)
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	// Occupy the last running slots after the first check but before approval.
	snap := spawnSnapshot()
	for n := range proto.MaxSpawnRunning {
		snap.Sessions = append(snap.Sessions, proto.TmuxSession{Spawn: &proto.TmuxSpawn{ID: fmt.Sprint(n), State: proto.SpawnStateWaiting}})
	}
	h.a.opts.SpawnState.Update(snap)
	r.Decide(Allow)
	e := wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(r.ID, 2), nil), proto.CodeLimitReached)
	if e.Data["limit"] != proto.SpawnLimitRunning || len(f.launches()) != 0 {
		t.Fatal("second check did not stop launch")
	}
}
func TestSpawnReservationsSurviveReconnect(t *testing.T) {
	state := &SpawnState{}
	state.Update(spawnSnapshot())
	owner := &proto.SessionInfo{Name: "ph-test-1"}
	parent, _ := state.parent(owner, "")
	rows := []SpawnRow{{Name: "one", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local-command", CWD: "/srv/work", Prompt: "private"}}
	f := &fakeSpawner{}
	params, err := state.reserve(parent, owner, rows, f, []string{"sp_0123456789abcdef"}, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.reserve(parent, owner, rows, f, []string{"sp_0123456789abcdef"}, false, 0); err == nil {
		t.Fatal("reserved display name reused")
	}
	state.started(params[0].ID)
	// A replacement channel shares the App-owned state, including rate.
	a := newChannel(Options{SpawnState: state}, "unused")
	defer a.Close()
	snap := spawnSnapshot()
	snap.Sessions = append(snap.Sessions, proto.TmuxSession{Name: params[0].Session, Spawn: &proto.TmuxSpawn{ID: params[0].ID, Parent: parent.ID, Name: "one", State: proto.SpawnStateRunning}})
	a.opts.SpawnState.Update(snap)
	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.reserved) != 0 || len(state.starts) != 1 {
		t.Fatal("snapshot failed to retire reservation or reconnect lost rate")
	}
	state.snapshot = spawnSnapshot()
	if len(state.starts) != 1 {
		t.Fatal("closing child reset rate")
	}
}

func TestSpawnAutoBatchSurvivesCLIClose(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	h, _, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
		a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Auto)
		f.launch = func(ctx context.Context, p proto.AgentLaunchParams) error {
			if p.Name == "codex-1" {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if p.Name == "codex-2" {
				close(finished)
			}
			return nil
		}
	})
	c := h.helloed(t)
	done := make(chan error, 1)
	go func() { done <- c.Call(t.Context(), proto.MethodAgentSpawn, spawnParams(2), nil) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("auto launch never started")
	}
	c.Close()
	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("CLI disconnection cancelled batch")
	}
	<-done
	if len(f.launches()) != 2 {
		t.Fatal("batch stopped halfway")
	}
}

func TestSpawnAtomicReservationsAndRateWindow(t *testing.T) {
	state := &SpawnState{}
	state.Update(spawnSnapshot())
	owner := &proto.SessionInfo{Name: "ph-test-1"}
	parent, _ := state.parent(owner, "")
	rows := make([]SpawnRow, proto.MaxSpawnChildren)
	for i := range rows {
		rows[i] = SpawnRow{Name: fmt.Sprintf("child-%d", i), Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local", CWD: "/srv/work", Prompt: "private"}
	}
	// Both requests pass their first check against the same snapshot.
	other := []SpawnRow{{Name: "other", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local", CWD: "/srv/work", Prompt: "private"}}
	if err := state.prepareNames(parent, rows, 0); err != nil {
		t.Fatal(err)
	}
	if err := state.prepareNames(parent, other, 0); err != nil {
		t.Fatal(err)
	}
	ids, err := newSpawnIDs(len(rows))
	if err != nil {
		t.Fatal(err)
	}
	params, err := state.reserve(parent, owner, rows, &fakeSpawner{}, ids, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	otherIDs, _ := newSpawnIDs(1)
	_, err = state.reserve(parent, owner, other, &fakeSpawner{}, otherIDs, false, 0)
	if e := wantCode(t, err, proto.CodeLimitReached); e.Data["limit"] != proto.SpawnLimitRunning {
		t.Fatal("concurrent batch bypassed reservation")
	}
	snapshot := spawnSnapshot()
	for _, p := range params {
		state.started(p.ID)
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

func TestSpawnNamedConflictResumeAndTokenName(t *testing.T) {
	h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
		a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Auto)
		f.presets[0].Command = "new {id}"
	})
	c := h.helloed(t)
	p := spawnParams(1)
	p.Children[0].Resume = "01234567-abcd"
	var result proto.AgentSpawnResult
	if err := call(t, c, proto.MethodAgentSpawn, p, &result); err != nil {
		t.Fatal(err)
	}
	launch := f.launches()[0]
	if launch.Input != "local-resume 01234567-abcd" {
		t.Fatal("resume did not substitute the validated id")
	}
	p.Children[0].Resume = ""
	p.Children[0].Name = "unique"
	if err := call(t, c, proto.MethodAgentSpawn, p, &result); err != nil {
		t.Fatal(err)
	}
	wantCode(t, call(t, c, proto.MethodAgentSpawn, p, nil), proto.CodeInvalidParams)
	if len(cards) != 0 {
		t.Fatal("duplicate name opened card")
	}
	// The short token fits the display-name validator, so this reaches the
	// token guard instead of failing the length check.
	h2, _, _ := spawnHarness(t, func(a *Channel, _ *fakeSpawner) { a.token = "protected" })
	c2 := h2.dial(t)
	if _, err := hello(t, c2, "protected", proto.Version); err != nil {
		t.Fatal(err)
	}
	p = spawnParams(1)
	p.Children[0].Name = "protected"
	wantCode(t, call(t, c2, proto.MethodAgentSpawn, p, nil), proto.CodeInvalidParams)
}

func TestSpawnParentCwdUsesVerifiedRequestingPane(t *testing.T) {
	h, cards, _ := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
		snap := spawnSnapshot()
		snap.Sessions[0].Windows[0].Panes[0].Active = false
		snap.Sessions[0].Windows[0].Panes[0].CWD = "/srv/caller"
		snap.Sessions[0].Windows[0].Panes = append(snap.Sessions[0].Windows[0].Panes, proto.TmuxPane{ID: "%4", Active: true, CWD: "/srv/other-repo"})
		a.opts.SpawnState.Update(snap)
		f.check = func(p proto.AgentCheckCwdParams) (proto.AgentCheckCwdResult, error) {
			if p.ParentCWD != "/srv/caller" {
				t.Error("used active pane instead of verified caller pane")
			}
			return proto.AgentCheckCwdResult{CWD: "/srv/work", SameRepo: false}, nil
		}
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if r.SpawnParentCWD != "/srv/caller" {
		t.Fatal("card did not use verified pane cwd")
	}
	r.Decide(Deny)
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

// The event says what started, for the activity log, and nothing of the prompt.
func TestSpawnEventSaysWhatStarted(t *testing.T) {
	h, cards, _ := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
		f.launch = func(_ context.Context, p proto.AgentLaunchParams) error {
			if p.Name == "codex-1" {
				return proto.Errorf(proto.CodeNotReady, "PRIVATE_PROMPT_SENTINEL_71ac")
			}
			return nil
		}
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(3), &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if !r.Decide(Allow) {
		t.Fatal("decision rejected")
	}
	waitSpawn(t, c, r.ID)
	events, _ := h.rec.snapshot()
	var spawn *SpawnEvent
	for _, e := range events {
		if e.Method == proto.MethodAgentSpawn && e.Spawn != nil {
			spawn = e.Spawn
		}
	}
	if spawn == nil || !slices.Equal(spawn.Started, []string{"codex-2", "codex-3"}) || spawn.Failed != 1 || spawn.Reason != "not_ready" ||
		len(spawn.Children) != 2 || spawn.Children[0].Session == spawn.Children[1].Session || spawn.Parent == "" || spawn.ParentName == "" {
		t.Fatalf("event %+v", spawn)
	}
	checkNoSecrets(t, h.rec, "PRIVATE_PROMPT_SENTINEL_71ac")
}

// Disabling the method wins over a card already waiting: allowing it starts
// nothing.
func TestSpawnDisabledWhileCardWaits(t *testing.T) {
	var policy *Policy
	h, cards, f := spawnHarness(t, func(a *Channel, _ *fakeSpawner) { policy = a.opts.Policy })
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	policy.SetLevel(proto.MethodAgentSpawn, Disabled)
	if !r.Decide(Allow) {
		t.Fatal("decision rejected")
	}
	wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(r.ID, 2), nil), proto.CodePolicyDenied)
	if len(f.launches()) != 0 {
		t.Fatal("started a child after the method was disabled")
	}
}

// The prompt file's first line names the parent session, so its name is checked
// for the token like every other field that ends up in a prompt.
func TestSpawnParentNameCannotCarryToken(t *testing.T) {
	h, cards, f := spawnHarness(t, func(a *Channel, _ *fakeSpawner) {
		a.token = "ph-test-1"
		a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Auto)
	})
	c := h.dial(t)
	if _, err := hello(t, c, "ph-test-1", proto.Version); err != nil {
		t.Fatal(err)
	}
	wantCode(t, call(t, c, proto.MethodAgentSpawn, spawnParams(1), nil), proto.CodeInvalidParams)
	if len(cards) != 0 || len(f.launches()) != 0 {
		t.Fatal("went on with the token in the parent's name")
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
		if got := spawnRouteHolds(tc.auto, tc.approved, tc.current, tc.checked, tc.resolved, tc.now); got != tc.want {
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
	parent, err := state.parent(owner, "%3")
	if err != nil {
		t.Fatal(err)
	}
	moved := spawnSnapshot()
	moved.Sessions[0].Windows[0].Panes[0].CWD = "/srv/elsewhere"
	state.Update(moved)
	_, err = state.reserve(parent, owner, rows(), &fakeSpawner{}, []string{"sp_0123456789abcdef"}, true, 0)
	wantCode(t, err, proto.CodePolicyDenied)
	if _, err := state.reserve(parent, owner, rows(), &fakeSpawner{}, []string{"sp_0123456789abcdef"}, false, 0); err != nil {
		t.Fatal(err)
	}
}

// What no card approved must still be allowed without one when it starts, and
// nothing runs that has been switched off since: the second call to Settings is the
// run reading them again, after the level was computed.
func TestSpawnReadsTheLevelsAgainBeforeStarting(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Channel, []SpawnPreset)
		starts bool
	}{
		"nothing changed": {func(*Channel, []SpawnPreset) {}, true},
		// The hook runs inside the last check, which holds the policy's lock: it
		// writes what SetLevel would have, just before the check reads it.
		"method to confirm": {func(a *Channel, _ []SpawnPreset) { a.opts.Policy.levels[proto.MethodAgentSpawn] = Confirm }, false},
		"method disabled":   {func(a *Channel, _ []SpawnPreset) { a.opts.Policy.levels[proto.MethodAgentSpawn] = Disabled }, false},
		"preset to confirm": {func(_ *Channel, p []SpawnPreset) { p[0].Level = Confirm }, false},
		"preset disabled":   {func(_ *Channel, p []SpawnPreset) { p[0].Level = Disabled }, false},
		"preset gone":       {func(_ *Channel, p []SpawnPreset) { p[0].Name = "other" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
				a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Auto)
				f.onPresets = func(call int, presets []SpawnPreset) {
					if call == 2 {
						tc.change(a, presets)
					}
				}
			})
			err := call(t, h.helloed(t), proto.MethodAgentSpawn, spawnParams(1), nil)
			if len(cards) != 0 {
				t.Fatal("a card came")
			}
			if tc.starts {
				if err != nil || len(f.launches()) != 1 {
					t.Fatalf("%v, %d started", err, len(f.launches()))
				}
				return
			}
			wantCode(t, err, proto.CodePolicyDenied)
			if len(f.launches()) != 0 {
				t.Fatal("a child started")
			}
		})
	}
}

// The same for a card: its approval does not outlive the preset being switched off.
func TestSpawnPresetDisabledWhileCardWaits(t *testing.T) {
	h, cards, f := spawnHarness(t, func(_ *Channel, f *fakeSpawner) {
		f.onPresets = func(call int, presets []SpawnPreset) {
			if call == 2 {
				presets[0].Level = Disabled
			}
		}
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if !r.Decide(Allow) {
		t.Fatal("decision rejected")
	}
	wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(r.ID, 2), nil), proto.CodePolicyDenied)
	if len(f.launches()) != 0 {
		t.Fatal("a child started")
	}
}

func TestSpawnOffPrecedesOtherErrors(t *testing.T) {
	for _, method := range []string{proto.MethodAgentSpawn, proto.MethodAgentPresets} {
		for _, scenario := range []string{"recursion", "unresolved", "not_found", "invalid_params"} {
			t.Run(method+"/"+scenario, func(t *testing.T) {
				h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
					f.settings.Off = true
					if scenario == "recursion" {
						snap := spawnSnapshot()
						snap.Sessions[0].Spawn = &proto.TmuxSpawn{ID: "sp_0123456789abcdef"}
						a.opts.SpawnState.Update(snap)
					}
					if scenario == "unresolved" {
						a.opts.Session = func(proto.Origin) *proto.SessionInfo { return nil }
					}
				})
				var params any = spawnParams(1)
				if scenario == "not_found" {
					p := spawnParams(1)
					p.Children[0].Preset = "missing"
					params = p
				}
				if scenario == "invalid_params" {
					params = []string{"not an object"}
				}
				e := wantCode(t, call(t, h.helloed(t), method, params, nil), proto.CodePolicyDenied)
				if e.Data["cause"] != proto.SpawnCauseOff || !strings.Contains(e.Message, proto.SpawnOffMessage) {
					t.Fatal(e)
				}
				if len(cards) != 0 || len(f.launches()) != 0 {
					t.Fatal("disabled spawning reached a card or launch")
				}
			})
		}
	}
}

func TestSpawnSettingsEndPending(t *testing.T) {
	for _, reason := range []EndReason{EndSpawnOff, EndMethodDisabled, EndPresetGone} {
		t.Run(string(reason), func(t *testing.T) {
			h, cards, f := spawnHarness(t, nil)
			c := h.helloed(t)
			answer := make(chan error, 1)
			go func() {
				p := spawnParams(1)
				p.Wait = 2
				answer <- call(t, c, proto.MethodAgentSpawn, p, nil)
			}()
			r := receiveCard(t, cards)
			if got := r.End(reason); got.Reason != string(reason) {
				t.Fatal(got)
			}
			select {
			case err := <-answer:
				e := wantCode(t, err, proto.CodePolicyDenied)
				if reason == EndSpawnOff && (e.Data["cause"] != proto.SpawnCauseOff || !strings.Contains(e.Message, proto.SpawnOffMessage)) {
					t.Fatal(e)
				}
				if reason != EndSpawnOff && e.Message != "this method or preset is disabled" {
					t.Fatal(e)
				}
			case <-time.After(time.Second):
				t.Fatal("original call did not end immediately")
			}
			select {
			case <-r.Closed:
			default:
				t.Fatal("card stayed open")
			}
			if r.Decide(Allow) || len(f.launches()) != 0 {
				t.Fatal("ended request launched")
			}
		})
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
			if got := s.callerKind(&proto.SessionInfo{Name: tc.owner}, tc.pane); got != tc.want {
				t.Fatalf("kind = %q, want %q", got, tc.want)
			}
			if got := s.callerKind(nil, tc.pane); got != "" {
				t.Fatal("unknown owner had a kind")
			}
		})
	}
}

func TestSpawnSettingsRecheckedBeforeLaunch(t *testing.T) {
	for _, method := range []string{proto.MethodAgentSpawn, proto.MethodAgentPresets} {
		t.Run(method, func(t *testing.T) {
			h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
				a.opts.Policy.SetLevel(method, Confirm)
				f.onSettings = func(n int, s *SpawnSettings) {
					if n == 2 {
						s.Off = true
					}
				}
			})
			c := h.helloed(t)
			var pending proto.PendingResult
			var params any = spawnParams(1)
			if method == proto.MethodAgentPresets {
				params = struct{}{}
			}
			if err := call(t, c, method, params, &pending); err != nil {
				t.Fatal(err)
			}
			r := receiveCard(t, cards)
			if !r.Decide(Allow) {
				t.Fatal("decision rejected")
			}
			e := wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(r.ID, 2), nil), proto.CodePolicyDenied)
			if e.Data["cause"] != proto.SpawnCauseOff || len(f.launches()) != 0 {
				t.Fatal(e)
			}
			events, _ := h.rec.snapshot()
			found := false
			for _, event := range events {
				if event.Method == method && event.Err != nil {
					found = true
				}
			}
			if !found {
				t.Fatal("settings recheck failure lost its activity event")
			}
		})
	}
}

func TestSpawnVisibilityUsesVerifiedPane(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		visible    map[string][]string
		count      int
	}{
		{"verified claude", proto.AgentClaude, map[string][]string{"claude": {"codex/default"}, "codex": {"codex/exec"}}, 1},
		{"unconfigured kind", proto.AgentGemini, map[string][]string{"claude": {}}, 2},
		{"empty selection", proto.AgentClaude, map[string][]string{"claude": {}}, 0},
		{"no agent", "", map[string][]string{"codex": {}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
				f.settings.Visible = tc.visible
				snap := spawnSnapshot()
				if tc.kind != "" {
					snap.Sessions[0].Windows[0].Panes[0].Agent = &proto.PaneAgent{Kind: tc.kind}
				}
				a.opts.SpawnState.Update(snap)
			})
			c := dialRequestOrigin(t, h, proto.Origin{Tmux: &proto.TmuxOrigin{Pane: "%3", Socket: "/tmp/tmux-1000/default"}, Agent: &proto.AgentOrigin{Kind: proto.AgentCodex}})
			var listed proto.AgentPresetsResult
			if err := call(t, c, proto.MethodAgentPresets, struct{}{}, &listed); err != nil {
				t.Fatal(err)
			}
			if len(listed.Presets) != tc.count {
				t.Fatal(listed)
			}
			if tc.count == 1 && listed.Presets[0].Name != "default" {
				t.Fatal("hello kind overrode snapshot kind")
			}
			p := spawnParams(1)
			if tc.count < 2 {
				hidden := wantCode(t, call(t, c, proto.MethodAgentSpawn, p, nil), proto.CodeNotFound)
				p.Children[0].Preset, p.Children[0].Resume = "missing", "01234567-abcd"
				missing := wantCode(t, call(t, c, proto.MethodAgentSpawn, p, nil), proto.CodeNotFound)
				if hidden.Message != missing.Message || hidden.Message != "spawn preset not found; run phroura presets" {
					t.Fatal(hidden, missing)
				}
				if len(cards) != 0 || len(f.launches()) != 0 {
					t.Fatal("hidden preset reached confirmation")
				}
				return
			}
			var pending proto.PendingResult
			if err := call(t, c, proto.MethodAgentSpawn, p, &pending); err != nil {
				t.Fatal(err)
			}
			r := receiveCard(t, cards)
			if r.SpawnCaller != tc.kind {
				t.Fatalf("caller = %q", r.SpawnCaller)
			}
			r.Decide(Deny)
		})
	}
}

func TestSpawnVisibilityRecheckKeepsRequestCaller(t *testing.T) {
	h, cards, f := spawnHarness(t, func(a *Channel, _ *fakeSpawner) {
		snap := spawnSnapshot()
		snap.Sessions[0].Windows[0].Panes[0].Agent = &proto.PaneAgent{Kind: proto.AgentClaude}
		a.opts.SpawnState.Update(snap)
	})
	c := h.helloed(t)
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), nil); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if r.SpawnCaller != proto.AgentClaude {
		t.Fatal("card lost caller kind")
	}
	f.mu.Lock()
	f.settings.Visible = map[string][]string{"claude": {}}
	f.mu.Unlock()
	snap := spawnSnapshot()
	snap.Sessions[0].Windows[0].Panes[0].Agent = &proto.PaneAgent{Kind: proto.AgentCodex}
	h.a.opts.SpawnState.Update(snap)
	if !r.Decide(Allow) {
		t.Fatal("decision rejected")
	}
	wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(r.ID, 2), nil), proto.CodePolicyDenied)
	if len(f.launches()) != 0 {
		t.Fatal("changed caller kind bypassed visibility recheck")
	}
}

func TestSpawnConfiguredRunningLimit(t *testing.T) {
	for _, max := range []int{4, 0, proto.MaxSpawnRunning + 1} {
		t.Run(fmt.Sprint(max), func(t *testing.T) {
			h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
				f.settings.MaxRunning = max
				if max != 4 {
					snap := spawnSnapshot()
					for i := range proto.MaxSpawnRunning - 4 {
						snap.Sessions = append(snap.Sessions, proto.TmuxSession{Spawn: &proto.TmuxSpawn{ID: fmt.Sprint(i), State: proto.SpawnStateRunning}})
					}
					a.opts.SpawnState.Update(snap)
				}
			})
			wantMax := max
			if wantMax != 4 {
				wantMax = proto.MaxSpawnRunning
			}
			c := h.helloed(t)
			e := wantCode(t, call(t, c, proto.MethodAgentSpawn, spawnParams(5), nil), proto.CodeLimitReached)
			if e.Data["limit"] != proto.SpawnLimitRunning || e.Data["max"] != float64(wantMax) || e.Message != fmt.Sprintf("child agent limit reached (running): at most %d can run at once", wantMax) {
				t.Fatal(e)
			}
			if len(cards) != 0 || len(f.launches()) != 0 {
				t.Fatal("over-limit batch reached confirmation or launch")
			}
			if err := call(t, c, proto.MethodAgentSpawn, spawnParams(4), nil); err != nil {
				t.Fatal(err)
			}
			r := receiveCard(t, cards)
			if !r.Decide(Allow) {
				t.Fatal("decision rejected")
			}
			waitSpawn(t, c, r.ID)
			if len(f.launches()) != 4 {
				t.Fatal("batch at the running limit did not launch")
			}
		})
	}
}

func TestSpawnRunningLimitRecheckedAfterApproval(t *testing.T) {
	h, cards, f := spawnHarness(t, nil)
	c := h.helloed(t)
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(2), nil); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	f.mu.Lock()
	f.settings.MaxRunning = 1
	f.mu.Unlock()
	if !r.Decide(Allow) {
		t.Fatal("decision rejected")
	}
	e := wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(r.ID, 2), nil), proto.CodeLimitReached)
	if e.Data["limit"] != proto.SpawnLimitRunning || e.Data["max"] != float64(1) || len(f.launches()) != 0 {
		t.Fatal(e)
	}
}

func TestSpawnSettingsEndLeavesRunningBatch(t *testing.T) {
	for _, reason := range []EndReason{EndSpawnOff, EndMethodDisabled, EndPresetGone} {
		t.Run(string(reason), func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			h, cards, f := spawnHarness(t, func(_ *Channel, f *fakeSpawner) {
				f.launch = func(ctx context.Context, p proto.AgentLaunchParams) error {
					if p.Name == "codex-1" {
						f.mu.Lock()
						f.settings.Off = true
						f.mu.Unlock()
						close(started)
						select {
						case <-release:
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					return nil
				}
			})
			c := h.helloed(t)
			if err := call(t, c, proto.MethodAgentSpawn, spawnParams(2), nil); err != nil {
				t.Fatal(err)
			}
			r := receiveCard(t, cards)
			if !r.Decide(Allow) {
				t.Fatal("decision rejected")
			}
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("launch did not begin")
			}
			if got := r.End(reason); got.Decision != Allow || got.Reason != "" {
				t.Fatal(got)
			}
			unblock()
			result := waitSpawn(t, c, r.ID)
			if len(f.launches()) != 2 || len(result.Children) != 2 || result.Children[1].Error != nil {
				t.Fatal("started batch was interrupted")
			}
		})
	}
}

func TestSpawnSystemAndNoSplit(t *testing.T) {
	const system = "PRIVATE_SYSTEM_SENTINEL_8e13\nsecond line"
	const payload = "ENCODED_SYSTEM_SENTINEL_c9a2"
	h, cards, f := spawnHarness(t, func(_ *Channel, f *fakeSpawner) {
		f.presets[0].System, f.presets[0].SystemPayload, f.presets[0].NoSplit = system, payload, true
	})
	c := h.helloed(t)
	p := spawnParams(2)
	p.Children[1].Preset = proto.DefaultSpawnPreset
	if err := call(t, c, proto.MethodAgentSpawn, p, nil); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	for i, row := range r.Spawn {
		if i == 0 && !strings.Contains(row.System, system) || row.SystemPayload != "" || row.NoSplit {
			t.Fatal("card lost system or retained launch-only fields")
		}
	}
	if !r.Decide(Allow) {
		t.Fatal("decision rejected")
	}
	result := waitSpawn(t, c, r.ID)
	if len(result.Children) != 2 || len(f.launches()) != 2 {
		t.Fatal("children did not launch")
	}
	for i, launch := range f.launches() {
		want := ""
		if i == 0 {
			want = payload
		}
		if launch.System != want {
			t.Fatal("encoded system did not reach launch")
		}
	}
	events, _ := h.rec.snapshot()
	found := false
	for _, event := range events {
		if event.Spawn != nil {
			found = true
			if len(event.Spawn.Started) != 2 || len(event.Spawn.Children) != 1 || event.Spawn.Children[0].Name != result.Children[1].Name {
				t.Fatal(event.Spawn)
			}
		}
	}
	if !found {
		t.Fatal("missing spawn event")
	}
	checkNoSecrets(t, h.rec, system, payload, testToken)
}

// The card redacts the token, so a preset holding it would run something other than
// what the card showed. Such a preset is refused whole, before any card.
func TestSpawnPresetHoldingTokenRefused(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*SpawnPreset)
	}{
		{"command", func(p *SpawnPreset) { p.Command = "run protected" }},
		{"resume", func(p *SpawnPreset) { p.Resume = "resume protected {id}" }},
		{"system", func(p *SpawnPreset) { p.System = "keep protected" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, cards, f := spawnHarness(t, func(a *Channel, f *fakeSpawner) {
				a.token = "protected"
				tc.change(&f.presets[0])
			})
			c := h.dial(t)
			if _, err := hello(t, c, "protected", proto.Version); err != nil {
				t.Fatal(err)
			}
			wantCode(t, call(t, c, proto.MethodAgentSpawn, spawnParams(1), nil), proto.CodeInvalidParams)
			if len(cards) != 0 || len(f.launches()) != 0 {
				t.Fatal("a preset holding the token got a card or ran")
			}
		})
	}
}

// The settings the last check reads and the slots it takes are one step: a change of
// settings published in between must wait, so the lock is held when they are read.
func TestSpawnSettingsReadUnderPolicyLock(t *testing.T) {
	var a *Channel
	held := atomic.Int32{}
	h, cards, _ := spawnHarness(t, func(channel *Channel, f *fakeSpawner) {
		a = channel
		a.opts.Policy.SetLevel(proto.MethodAgentSpawn, Confirm)
		f.onSettings = func(n int, _ *SpawnSettings) {
			if n >= 2 && a.opts.Policy.mu.TryLock() {
				a.opts.Policy.mu.Unlock()
				held.Store(-1)
			} else if n >= 2 && held.Load() == 0 {
				held.Store(1)
			}
		}
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodAgentSpawn, spawnParams(1), &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if !r.Decide(Allow) {
		t.Fatal("decision rejected")
	}
	waitSpawn(t, c, r.ID)
	if held.Load() != 1 {
		t.Fatalf("settings read outside the lock (%d)", held.Load())
	}
}
