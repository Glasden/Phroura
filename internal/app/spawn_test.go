package app

import (
	"context"
	"io"
	"net"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func appSpawnSnapshot() proto.TmuxSnapshot {
	return proto.TmuxSnapshot{Socket: "/tmp/tmux/default", Sessions: []proto.TmuxSession{{Name: "ph-app-1", ID: "$3", Created: "2026-11-04T09:00:00Z", Path: "/srv/parent", Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{ID: "%3", CWD: "/srv/parent/pane", Active: true}}}}}}}
}

func TestSpawnPresetSettingsAndSessionNames(t *testing.T) {
	h := newHarness(t)
	h.a.m.Settings.Subagents.Presets = []view.Preset{{Name: "exec", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec, Command: "my-local-codex", Resume: "my-local-resume {id}", Level: "auto"}, {Name: "custom", Kind: proto.AgentPi, Mode: proto.SpawnModeExec, Command: "local-pi"}}
	h.a.agent(proto.AgentCodex).Command = "custom interactive"
	h.a.syncSettings()
	spawner := connectionSpawner{app: h.a}
	presets := spawner.Settings().Presets
	find := func(kind, name string) *chana.SpawnPreset {
		t.Helper()
		for i := range presets {
			if presets[i].Kind == kind && presets[i].Name == name {
				return &presets[i]
			}
		}
		return nil
	}
	if p := find(proto.AgentCodex, "exec"); p == nil || p.Command != "my-local-codex" || p.Level != chana.Auto {
		t.Fatal("user preset did not override built in")
	}
	if p := find(proto.AgentCodex, "default"); p == nil || p.Mode != proto.SpawnModeTUI || p.Command != "custom interactive" {
		t.Fatal("default stopped being interactive")
	}
	if p := find(proto.AgentClaude, "exec"); p == nil || p.Command != `claude -p --output-format json < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"` || p.Resume != `claude -p --output-format json --resume {id} < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"` {
		t.Fatal("exec did not come from AgentInfo")
	}
	if find(proto.AgentPi, "exec") != nil || find(proto.AgentPi, "custom") == nil {
		t.Fatal("invented exec capability or lost custom preset")
	}
	// A kind without the tui adapter is not offered a tui default.
	for _, spec := range proto.Agents {
		if got := find(spec.Kind, proto.DefaultSpawnPreset) != nil; got != (spec.Spawn && view.AgentInfoOf(spec.Kind).Command != "") {
			t.Fatalf("%s: default preset listed = %v, adapter = %v", spec.Kind, got, spec.Spawn)
		}
	}
	presets[0].Command = "mutated"
	if spawner.Settings().Presets[0].Command == "mutated" {
		t.Fatal("presets alias published configuration")
	}
	taken := map[string]bool{"ph-a_b-1": true}
	name := spawner.SessionName("/srv/a:b", func(s string) bool { return taken[s] })
	if name != "ph-a_b-2" || !proto.ValidSessionName(name) {
		t.Fatal("session name not sanitized or unique")
	}
}

func TestSpawnSessionRowsAndGrouping(t *testing.T) {
	snapshot := appSpawnSnapshot()
	// Names deliberately sort before the parent; grouping must use tmux ID,
	// and survive the parent's rename and a child's different worktree.
	snapshot.Sessions[0].Name = "z-parent"
	child := proto.TmuxSession{Name: "a-child", ID: "$7", Path: "/srv/worktree", Spawn: &proto.TmuxSpawn{ID: "sp_0123456789abcdef", Parent: "$3", Name: "auth", State: proto.SpawnStateStarting}}
	snapshot.Sessions = append(snapshot.Sessions, child, proto.TmuxSession{Name: "another", ID: "$8", Path: "/srv/parent"})
	groups := groupSessions(snapshot, "", nil, false, nil, localstate.Projects{List: []localstate.Project{{Dir: "/srv/parent"}}}, nil)
	if len(groups) != 1 || len(groups[0].Sessions) != 3 || groups[0].Sessions[1].Name != "z-parent" || groups[0].Sessions[2].Name != "a-child" || groups[0].Sessions[2].Parent != "z-parent" || groups[0].Sessions[2].Child != "auth" {
		t.Fatalf("child did not follow parent: %+v", groups)
	}
	for _, tc := range []struct {
		state, reason string
		want          widget.SessionState
		updated       bool
		note          widget.SessionNote
	}{
		{proto.SpawnStateStarting, "", widget.SessionRunning, false, widget.SessionNoteNone},
		{proto.SpawnStateRunning, "", widget.SessionRunning, false, widget.SessionNoteNone},
		{proto.SpawnStateWaiting, "", widget.SessionWaiting, false, widget.SessionNoteNone},
		{proto.SpawnStateExited, "", widget.SessionIdle, true, widget.SessionNoteNone},
		{proto.SpawnStateExited, proto.SpawnReasonChildError, widget.SessionError, true, widget.SessionNoteChildError},
		{proto.SpawnStateStarting, proto.SpawnReasonNoSignal, widget.SessionWaiting, false, widget.SessionNoteNoSignal},
		{proto.SpawnStateFailed, proto.SpawnReasonLaunchFailed, widget.SessionError, false, widget.SessionNoteLaunchFailed},
		// A tui child: a turn over is news like an exit, a failed one an error,
		// and Esc in the pane the user's own doing.
		{proto.SpawnStateIdle, "", widget.SessionIdle, true, widget.SessionNoteNone},
		{proto.SpawnStateIdle, proto.SpawnReasonTurnFailed, widget.SessionError, true, widget.SessionNoteTurnFailed},
		{proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted, widget.SessionIdle, false, widget.SessionNoteNone},
		{proto.SpawnStateRunning, proto.SpawnReasonSuspended, widget.SessionRunning, false, widget.SessionNoteNone},
	} {
		child.Spawn.State, child.Spawn.Reason = tc.state, tc.reason
		row := sessionRow(child)
		if row.State != tc.want || row.Updated != tc.updated || row.Note != tc.note {
			t.Fatalf("state=%s reason=%s got=%+v", tc.state, tc.reason, row)
		}
	}
	// "Updated" follows the change: another round of the same idle is no news,
	// and neither is a finished turn the user has already seen.
	before := []view.Group{{Sessions: []widget.Session{{Name: "a-child", Child: "auth", State: widget.SessionRunning}}}}
	one := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{child}}
	one.Sessions[0].Spawn = &proto.TmuxSpawn{ID: child.Spawn.ID, Parent: "$3", Name: "auth", State: proto.SpawnStateIdle}
	turned := groupSessions(one, "", before, false, nil, localstate.Projects{}, nil)
	if !turned[0].Sessions[0].Updated {
		t.Fatal("a child's finished turn is not news")
	}
	turned[0].Sessions[0].Updated = false
	if again := groupSessions(one, "", turned, false, nil, localstate.Projects{}, nil); again[0].Sessions[0].Updated {
		t.Fatal("the same idle again counted as news")
	}
	snapshot.Sessions = []proto.TmuxSession{child}
	groups = groupSessions(snapshot, "", nil, false, nil, localstate.Projects{}, nil)
	if len(groups) != 1 || !groups[0].Other || groups[0].Folders[child.Name] != "worktree" || groups[0].Sessions[0].Parent != "" {
		t.Fatal("orphan did not return to own directory")
	}
	// A stale exec SessionStart must not override the authoritative state.
	child.Spawn.State, child.Spawn.Reason = proto.SpawnStateFailed, proto.SpawnReasonLaunchFailed
	row := sessionRow(child)
	h := newHarness(t)
	h.a.showStatus(&row, agentStatus{state: proto.StateIdle, kind: proto.AgentCodex})
	if row.State != widget.SessionError {
		t.Fatal("hook overrode snapshot state")
	}
}

func TestSpawnNeverChangesLayoutByDefault(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(map[bool]string{false: "auto", true: "confirm"}[confirm], func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			h.a.connections = []*connection{c}
			snapshot := appSpawnSnapshot()
			launches := make(chan proto.AgentLaunchParams, 1)
			checks := make(chan proto.AgentCheckCwdParams, 1)
			h.a.o.ServeDial = func(context.Context) (io.ReadWriteCloser, error) {
				client, server := net.Pipe()
				peer := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, req *proto.Request) (any, error) {
					switch req.Method {
					case proto.MethodHello:
						return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: true}}, nil
					case proto.MethodTmuxSubscribe:
						return snapshot, nil
					case proto.MethodPortsSubscribe:
						return proto.PortsSnapshot{Ports: []proto.Port{}}, nil
					case proto.MethodSessionsList:
						return proto.SessionsListResult{Sessions: []proto.AgentSession{}}, nil
					case proto.MethodSecretList:
						return proto.SecretListResult{}, nil
					case proto.MethodAgentCheckCwd:
						var p proto.AgentCheckCwdParams
						if err := req.Decode(&p); err != nil {
							return nil, err
						}
						checks <- p
						return proto.AgentCheckCwdResult{CWD: path.Clean(p.CWD), SameRepo: true}, nil
					case proto.MethodAgentLaunch:
						var p proto.AgentLaunchParams
						if err := req.Decode(&p); err != nil {
							return nil, err
						}
						launches <- p
						return proto.AgentLaunchResult{ID: p.ID, Session: p.Session, TmuxID: "$7", Created: "2026-11-04T10:00:00Z"}, nil
					}
					return nil, proto.Errorf(proto.CodeUnsupported, "unsupported")
				}})
				go peer.Run()
				return client, nil
			}
			h.a.startServe(c, "/helper")
			readyFileServe(t, h.p, c)
			h.a.m.Shown = "ph-app-1"
			h.a.m.Mounted = []string{"ph-app-1"}
			layout := panes.New([]string{"ph-app-1", "other"}, "ph-app-1")
			layout.Split("other", "s1", panes.Right)
			layout.SetFocus("s1")
			h.a.m.RestoreTabs(layout, layout.Members(), "ph-app-1")
			h.a.m.Terminal = func(ctx *ui.Context, slot ui.Element, session string) ui.Element {
				var terminal ui.Element
				slot.Children(func() { terminal = ui.Box(ctx).Fill().Label("spawn terminal").Focusable() })
				return terminal
			}
			h.frame()
			h.frame()
			if !h.tt.Focused("spawn terminal") {
				t.Fatal("terminal did not start focused")
			}
			shown, mounted, columns, drawer := h.a.m.Shown, slices.Clone(h.a.m.Mounted), h.a.m.Panes, h.a.m.Drawer
			spawner := h.a.channelOptions(c).Spawner
			awaitAgentFile(t, h.p, func() error {
				_, err := spawner.CheckCwd(t.Context(), proto.AgentCheckCwdParams{CWD: "/srv/work/../work", ParentCWD: "/srv/parent/pane"})
				return err
			})
			if got := <-checks; got.ParentCWD != "/srv/parent/pane" {
				t.Fatal("check cwd changed verified parent")
			}
			if confirm {
				r, _ := testPermission(t, h, "rq_spawn", "ph-app-1")
				r.Method = proto.MethodAgentSpawn
				r.GrantKey = ""
				r.SpawnParentCWD = "/srv/parent/pane"
				r.Origin.CWD = "/untrusted"
				r.Spawn = []chana.SpawnRow{{Name: "auth", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local-command", CWD: "/srv/work", Worktree: "/srv/work", Others: []string{"other"}, Prompt: "task"}}
				h.a.channelOptions(c).OnRequest(r)
				h.frame()
				model := h.a.m.Pending[0]
				if model.Dir != "/srv/parent/pane" || model.Confirm.Method != view.ConfirmSpawn || model.Confirm.Grant != "" || model.Confirm.Spawn[0].Prompt != "task" {
					t.Fatal("spawn card adapter lost fields or used untrusted cwd")
				}
				h.a.permissionAction(view.Action{Kind: view.DoAllow, Request: r.ID})
				h.frame()
			}
			awaitAgentFile(t, h.p, func() error {
				_, err := spawner.Launch(t.Context(), proto.AgentLaunchParams{ID: "sp_0123456789abcdef", Session: "ph-work-1", CWD: "/srv/work", Name: "auth", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec, Input: "local-command", Prompt: "task"})
				return err
			})
			if got := <-launches; got.Input != "local-command" || got.Session != "ph-work-1" {
				t.Fatal("launch changed command")
			}
			after := appSpawnSnapshot()
			after.Sessions = append(after.Sessions, proto.TmuxSession{Name: "ph-work-1", ID: "$7", Path: "/srv/work", Spawn: &proto.TmuxSpawn{ID: "sp_0123456789abcdef", Parent: "$3", Name: "auth", State: proto.SpawnStateRunning}})
			h.a.applyTmux(after)
			h.frame()
			if !panes.Equal(layout, h.a.m.Layout) || h.a.m.Shown != shown || !slices.Equal(h.a.m.Mounted, mounted) || !reflect.DeepEqual(h.a.m.Panes, columns) || !reflect.DeepEqual(h.a.m.Drawer, drawer) || !h.tt.Focused("spawn terminal") || h.a.terminals["ph-work-1"] != nil {
				t.Fatal("spawn changed focus, tabs or layout, or attached child")
			}
			if row := h.a.row(t, "ph-work-1"); row.Parent != "ph-app-1" || row.Child != "auth" {
				t.Fatal("child row missing")
			}
		})
	}
}

func TestSentinelSpawnArchivedCards(t *testing.T) {
	for _, outcome := range []string{"allow", "deny", "expired", "connection_lost", "spawn_off", "preset_gone", "method_disabled"} {
		t.Run(outcome, func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			logs := recordAppSentinels(t, h.a, h.p)
			r, finish := testPermission(t, h, "rq_spawn", "ph-app-1")
			r.Method = proto.MethodAgentSpawn
			r.GrantKey = ""
			prompt := "PRIVATE_SPAWN_PROMPT_SENTINEL_72a9"
			r.Spawn = []chana.SpawnRow{{Name: "auth", Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec, Command: "local-command", CWD: "/srv/work", Prompt: prompt, System: "PRIVATE_SPAWN_SYSTEM_SENTINEL_83b0"}}
			h.a.presentRequest(c, r)
			h.p.drain()
			if len(h.a.m.Pending) != 1 || h.a.m.Pending[0].Confirm.Spawn[0].Prompt != prompt {
				t.Fatal("pending card omitted prompt")
			}
			switch outcome {
			case "allow":
				h.a.permissionAction(view.Action{Kind: view.DoAllow, Request: r.ID})
			case "deny":
				h.a.permissionAction(view.Action{Kind: view.DoDeny, Request: r.ID})
			default:
				finish(chana.Resolution{Decision: chana.Cancel, Reason: outcome})
				h.a.resolveCard(r.ID, c, r.Resolution(), false)
			}
			h.a.onEvent(chana.Event{Method: proto.MethodAgentSpawn, Summary: "agent spawn [preset=exec kind=codex cwd=/srv/work prompt_bytes=42 sha256=abc]"})
			h.p.drain()
			checkAppSentinels(t, h.a, logs, prompt, "PRIVATE_SPAWN_SYSTEM_SENTINEL_83b0")
			for _, act := range h.a.m.Activity {
				if act.Request != nil {
					for _, row := range act.Request.Spawn {
						if row.Prompt != "" || row.System != "" || strings.Contains(row.Command, prompt) {
							t.Fatal("archive retained prompt")
						}
					}
				}
			}
		})
	}
}

// The activity log says which children started, from the event, and how many
// did not. agent.presets, only a read, leaves no entry.
func TestSpawnEventActivity(t *testing.T) {
	h := newHarness(t)
	session := &proto.SessionInfo{Name: "ph-app-1"}
	h.a.connectionEvent(nil, chana.Event{Method: proto.MethodAgentPresets, Session: session, Summary: "agent presets"})
	h.a.spawnEvent(&connection{ctx: h.a.ctx}, chana.Event{Method: proto.MethodAgentSpawn, Session: session, Spawn: &chana.SpawnEvent{Started: []string{"auth", "billing"}, Failed: 1, Reason: "not_ready"}})
	h.a.spawnEvent(&connection{ctx: h.a.ctx}, chana.Event{Method: proto.MethodAgentSpawn, Session: session, Spawn: &chana.SpawnEvent{Failed: 2, Reason: "not_ready"}})
	h.a.spawnEvent(&connection{ctx: h.a.ctx}, chana.Event{Method: proto.MethodAgentSpawn, Session: session, Err: proto.Errorf(proto.CodeLimitReached, "x")})
	h.frame()
	var acts []view.Activity
	for _, a := range h.a.m.Activity {
		if a.Kind == view.ActSpawn || a.Kind == view.ActDecided {
			acts = append(acts, a)
		}
	}
	if len(acts) != 3 {
		t.Fatalf("activity %+v", acts)
	}
	if a := acts[0]; a.Kind != view.ActSpawn || a.Session != "ph-app-1" || a.Count != 2 || a.Failed != 1 || a.Detail != "auth, billing" || a.Error != "" {
		t.Fatalf("partial %+v", a)
	}
	if a := acts[1]; a.Count != 0 || a.Failed != 2 || a.Error != "not_ready" {
		t.Fatalf("none started %+v", a)
	}
	if a := acts[2]; a.Error != "limit_reached" {
		t.Fatalf("refused %+v", a)
	}
}

func spawnChildrenSnapshot(state string) proto.TmuxSnapshot {
	s := appSpawnSnapshot()
	for i, name := range []string{"ph-child-1", "ph-child-2"} {
		s.Sessions = append(s.Sessions, proto.TmuxSession{Name: name, ID: "$" + string(rune('7'+i)), Path: "/srv/parent",
			Spawn: &proto.TmuxSpawn{ID: "sp_0123456789abcde" + string(rune('0'+i)), Parent: "$3", Name: name, State: state}})
	}
	return s
}

// A child that finishes in front of the user is no news; one elsewhere is,
// with children's turns asked for (ADR-0084).
func TestSpawnFinishedInFrontIsNoNews(t *testing.T) {
	h := newHarness(t)
	h.p.focused = true
	h.a.m.Settings.NotifySubagents = true
	snapshot := spawnChildrenSnapshot
	row := func(name string) widget.Session {
		t.Helper()
		for _, g := range h.a.m.Groups {
			for _, s := range g.Sessions {
				if s.Name == name {
					return s
				}
			}
		}
		t.Fatalf("no row %q in %+v", name, h.a.m.Groups)
		return widget.Session{}
	}
	h.a.applyTmux(snapshot(proto.SpawnStateRunning))
	h.a.m.Shown = "ph-child-1"
	h.a.applyTmux(snapshot(proto.SpawnStateExited))
	if row("ph-child-1").Updated {
		t.Fatal("the shown child is marked as updated")
	}
	if !row("ph-child-2").Updated {
		t.Fatal("a child finishing elsewhere is not marked")
	}
}

// TestSpawnFinishedQuietByDefault: a child's own finished turn marks nothing,
// in the left column or on the taskbar, until the user asks for children's
// turns; turned off again, it takes back what they marked (ADR-0084).
func TestSpawnFinishedQuietByDefault(t *testing.T) {
	h := newHarness(t)
	h.p.focused = false
	updated := func() bool {
		t.Helper()
		for _, g := range h.a.m.Groups {
			for _, s := range g.Sessions {
				if s.Name == "ph-child-2" {
					return s.Updated
				}
			}
		}
		t.Fatalf("no child row in %+v", h.a.m.Groups)
		return false
	}
	h.a.applyTmux(spawnChildrenSnapshot(proto.SpawnStateRunning))
	h.a.applyTmux(spawnChildrenSnapshot(proto.SpawnStateIdle))
	if updated() || h.a.iconState() != IconIdle {
		t.Fatal("a child's finished turn marked its row or the taskbar by default")
	}
	h.a.m.Settings.NotifySubagents = true
	h.a.AfterFrame()
	h.a.applyTmux(spawnChildrenSnapshot(proto.SpawnStateIdle))
	if updated() {
		t.Fatal("turning the switch on marked a turn that ended before it")
	}
	h.a.applyTmux(spawnChildrenSnapshot(proto.SpawnStateRunning))
	h.a.applyTmux(spawnChildrenSnapshot(proto.SpawnStateExited))
	if !updated() || h.a.iconState() != IconUpdated {
		t.Fatal("the sub-agent switch was ignored")
	}
	h.a.m.Settings.NotifySubagents = false
	h.a.AfterFrame()
	if updated() || h.a.iconState() != IconIdle {
		t.Fatal("turning the switch off left what children marked")
	}
}

// syncSpawnSettings runs every frame: it builds the presets only when they
// could have changed.
func TestSpawnPresetsRebuildOnlyOnChange(t *testing.T) {
	h := newHarness(t)
	h.a.syncSettings()
	first := &h.a.spawnSettings.Presets[0]
	h.a.syncSettings()
	if &h.a.spawnSettings.Presets[0] != first {
		t.Fatal("rebuilt with nothing changed")
	}
	h.a.agent(proto.AgentCodex).Command = "changed"
	h.a.syncSettings()
	if i := slices.IndexFunc(h.a.spawnSettings.Presets, func(p chana.SpawnPreset) bool {
		return p.Kind == proto.AgentCodex && p.Name == proto.DefaultSpawnPreset && p.Command == "changed"
	}); i < 0 {
		t.Fatalf("did not follow the setting: %+v", h.a.spawnSettings.Presets)
	}
}

// A parent's children go in the order they started, not by the sessions' names:
// those come from their directories.
func TestSpawnChildrenInStartOrder(t *testing.T) {
	h := newHarness(t)
	s := appSpawnSnapshot()
	for i, c := range []struct{ name, child, created string }{
		{"ph-aaa-1", "last", "2026-11-04T10:00:09Z"},
		{"ph-zzz-1", "first", "2026-11-04T10:00:01Z"},
		{"ph-mmm-1", "batch-b", "2026-11-04T10:00:05Z"},
		{"ph-nnn-1", "batch-a", "2026-11-04T10:00:05Z"},
	} {
		s.Sessions = append(s.Sessions, proto.TmuxSession{Name: c.name, ID: "$" + string(rune('5'+i)), Path: "/srv/parent", Created: c.created,
			Spawn: &proto.TmuxSpawn{ID: "sp_0123456789abcde" + string(rune('0'+i)), Parent: "$3", Name: c.child, State: proto.SpawnStateRunning}})
	}
	h.a.applyTmux(s)
	var got []string
	for _, g := range h.a.m.Groups {
		for _, row := range g.Sessions {
			if row.Child != "" {
				got = append(got, row.Child)
			}
		}
	}
	if want := []string{"first", "batch-a", "batch-b", "last"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// A sort needs an order: compareNames used to go round (x2 < x10 < x1a < x2) and
// take ph-p-1 and ph-p-01 for one name, which let a child part from its parent.
func TestSessionRowsHaveAnOrder(t *testing.T) {
	names := []string{"ph-p-1", "ph-p-01", "ph-p-2", "ph-p-10", "x", "x2", "x10", "x1a", "a-1", "a1", "ph-p-1234567890"}
	for _, a := range names {
		for _, b := range names {
			if ab, ba := compareNames(a, b), compareNames(b, a); ab != -ba || (ab == 0) != (a == b) {
				t.Errorf("%q and %q compare %d, %d", a, b, ab, ba)
			}
			for _, c := range names {
				if compareNames(a, b) < 0 && compareNames(b, c) < 0 && compareNames(a, c) >= 0 {
					t.Errorf("%q < %q < %q, but not %q < %q", a, b, c, a, c)
				}
			}
		}
	}
	if compareNames("ph-web-2", "ph-web-10") >= 0 {
		t.Error("the numbers are not compared as numbers")
	}
	parent := widget.Session{Name: "ph-p-1"}
	other := widget.Session{Name: "ph-p-01"}
	child := widget.Session{Name: "ph-p-3", Parent: "ph-p-1", Child: "c", Created: "2026-11-04T10:00:00Z"}
	for _, rows := range [][]widget.Session{{child, other, parent}, {parent, other, child}, {other, child, parent}, {child, parent, other}} {
		slices.SortFunc(rows, compareSessionRows)
		i := slices.IndexFunc(rows, func(s widget.Session) bool { return s.Name == parent.Name })
		if i+1 >= len(rows) || rows[i+1].Name != child.Name {
			t.Errorf("the child is not right after its parent: %v, %v, %v", rows[0].Name, rows[1].Name, rows[2].Name)
		}
	}
}
