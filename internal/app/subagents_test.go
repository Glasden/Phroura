package app

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/localsettings"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestSubagentsSettingsRoundTrip(t *testing.T) {
	s := defaultSettings()
	s.Subagents = view.Subagents{
		Off: true, Visibility: map[string][]string{"claude": {}, "codex": {"claude/default"}},
		VisibilityKept: map[string][]string{"pi": {"codex/custom"}},
		HideFooter:     map[string]bool{"claude": true, "codex": true}, SystemPrompt: "shared\nsystem", MaxRunning: 3, AutoClose: 15 * time.Minute,
		KeepEndedTabs: true,
		Presets: []view.Preset{{Name: "custom", Kind: proto.AgentCodex, Mode: proto.SpawnModeTUI,
			Command: "raw", Resume: "raw resume {id}", Description: "description", Level: "confirm", Base: "wrapper",
			Model: "model", Effort: "high", Tier: "fast", Permission: "read-only", System: "private\nsystem", Args: "--arg", Disabled: true, Split: "skip"}},
	}
	for _, duration := range []time.Duration{0, 5 * time.Minute, 15 * time.Minute, time.Hour} {
		s.Subagents.AutoClose = duration
		got := settingsFromDisk(settingsProjection(s))
		if !reflect.DeepEqual(got.Subagents, s.Subagents) {
			t.Fatalf("round trip: %+v", got.Subagents)
		}
	}
	v := settingsProjection(defaultSettings())
	if !v.Subagents.Equal(localsettings.Subagents{}) || v.Presets == nil || len(v.Presets) != 0 {
		t.Fatalf("default overrides: %+v", v)
	}
	if settingsFromDisk(localsettings.Snapshot{}).Subagents.KeepEndedTabs {
		t.Fatal("a child's tab stays by default")
	}
	for _, maxRunning := range []int{0, 8} {
		s := defaultSettings()
		s.Subagents.MaxRunning = maxRunning
		s.Subagents.HideFooter = map[string]bool{"claude": false}
		s.Subagents.Visibility = map[string][]string{}
		v := settingsProjection(s)
		if !v.Subagents.Equal(localsettings.Subagents{}) {
			t.Fatal("equivalent defaults became overrides")
		}
	}
	for _, limit := range []int{-1, 0, 9} {
		got := settingsFromDisk(localsettings.Snapshot{Subagents: localsettings.Subagents{
			MaxRunning: localsettings.Of(limit), AutoClose: localsettings.Of("off"), Enabled: localsettings.Of(true),
		}})
		if got.Subagents.MaxRunning != 0 || got.Subagents.AutoClose != 0 || got.Subagents.Off {
			t.Fatal("invalid or off defaults loaded incorrectly")
		}
	}
	// Projection owns its maps and presets, including an explicit empty rule.
	projected := settingsProjection(s)
	s.Subagents.Visibility["codex"][0] = "mutated"
	s.Subagents.Presets[0].System = "mutated"
	if projected.Subagents.Visibility["codex"][0] == "mutated" || projected.Presets[0].System == "mutated" {
		t.Fatal("projection aliases model")
	}
}

func TestSubagentsShellBaselineAndCurrentSettings(t *testing.T) {
	o := shellOptions(t)
	store := &settingsRecorder{value: localsettings.Snapshot{Presets: []localsettings.SpawnPreset{{Kind: proto.AgentCodex, Name: "custom", Mode: proto.SpawnModeExec, Command: "original"}},
		Subagents: localsettings.Subagents{Visibility: map[string][]string{"claude": {}}, AutoClose: localsettings.Of("off")}, ServersRead: true}}
	o.Settings = store
	s, _ := testShell(t, o)
	s.AfterFrame()
	if store.sets != 0 {
		t.Fatal("startup rewrote settings")
	}
	s.Model().Settings.Subagents.Presets[0].Command = "edited before connecting"
	s.Model().Settings.Subagents.MaxRunning = 2
	s.Connect("another")
	settings := (connectionSpawner{app: s.app}).Settings()
	if settings.MaxRunning != 2 || !slices.ContainsFunc(settings.Presets, func(p chana.SpawnPreset) bool { return p.Command == "edited before connecting" }) {
		t.Fatal("connection read an old disk snapshot")
	}
}

func TestSubagentsPublishLiveAndFilter(t *testing.T) {
	h := newHarness(t)
	a := h.a
	a.m.Settings.Subagents = view.Subagents{
		Off: true, MaxRunning: 2, Visibility: map[string][]string{"claude": {"codex/custom"}, "codex": {}},
		SystemPrompt: "common\nsystem",
		Presets: []view.Preset{
			{Kind: proto.AgentCodex, Name: "custom", Mode: proto.SpawnModeExec, System: "local", Split: "skip"},
			{Kind: proto.AgentCodex, Name: "disabled", Mode: proto.SpawnModeExec, Disabled: true},
			{Kind: proto.AgentCodex, Name: "invalid", Mode: proto.SpawnModeExec, Effort: "invalid"},
		},
	}
	a.syncSettings()
	spawner := connectionSpawner{app: a}
	got := spawner.Settings()
	if !got.Off || got.MaxRunning != 2 || len(got.ForCaller("codex")) != 0 || len(got.ForCaller("claude")) != 1 {
		t.Fatalf("settings not published: %+v", got)
	}
	custom := got.ForCaller("claude")[0]
	if custom.System != "common\nsystem\n\nlocal" || custom.SystemPayload != "\"common\\nsystem\\n\\nlocal\"" || !custom.NoSplit {
		t.Fatalf("system or split lost: %+v", custom)
	}
	if slices.ContainsFunc(got.Presets, func(p chana.SpawnPreset) bool { return p.Name == "disabled" || p.Name == "invalid" }) {
		t.Fatal("unusable preset published")
	}
	got.Visible["claude"][0] = "mutated"
	got.Visible["codex"] = []string{"mutated"}
	got.Presets[0].Command = "mutated"
	if next := spawner.Settings(); next.Visible["claude"][0] != "codex/custom" || len(next.Visible["codex"]) != 0 || next.Presets[0].Command == "mutated" {
		t.Fatal("published settings aliased")
	}
	first := &a.spawnSettings.Presets[0]
	a.syncSettings()
	if &a.spawnSettings.Presets[0] != first {
		t.Fatal("unchanged settings rebuilt presets")
	}
	a.m.Settings.Subagents.Presets[0].Model = "new-model"
	a.m.Settings.Subagents.Off = false
	a.syncSettings()
	if p := spawner.Settings().ForCaller("claude")[0]; !strings.Contains(p.Command, "new-model") || spawner.Settings().Off {
		t.Fatal("preset edit requires reconnect")
	}
}

func TestSubagentsSettingsEndCardsWithoutTakingOver(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*App)
	}{
		{"off", "spawn_off", func(a *App) { a.m.Settings.Subagents.Off = true }},
		{"deleted", "preset_gone", func(a *App) { a.m.Settings.Subagents.Presets = nil }},
		{"hidden", "preset_gone", func(a *App) { a.m.Settings.Subagents.Visibility = map[string][]string{"claude": {}} }},
		{"disabled", "method_disabled", func(a *App) {
			for i := range a.m.Settings.Permissions {
				if a.m.Settings.Permissions[i].Method == proto.MethodAgentSpawn {
					a.m.Settings.Permissions[i].Level = view.LevelDisabled
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			a, p := h.a, h.p
			c := permissionConnection(t, h)
			a.m.Settings.NotifyRequests = false
			a.m.Settings.Subagents.Presets = []view.Preset{{Kind: proto.AgentCodex, Name: "custom", Mode: proto.SpawnModeExec, Command: "custom"}}
			layout := panes.New([]string{"ph-app-1", "other"}, "ph-app-1")
			layout.Split("other", "s1", panes.Right)
			a.m.RestoreTabs(layout, layout.Members(), "ph-app-1")
			a.m.Terminal = func(ctx *ui.Context, slot ui.Element, session string) ui.Element {
				var terminal ui.Element
				slot.Children(func() { terminal = ui.Box(ctx).Fill().Label("settings terminal").Focusable() })
				return terminal
			}
			a.syncSettings()
			h.frame()
			h.frame()
			r, _ := testPermission(t, h, "spawn", "ph-app-1")
			r.Method, r.SpawnCaller = proto.MethodAgentSpawn, proto.AgentClaude
			r.Spawn = []chana.SpawnRow{{Kind: proto.AgentCodex, Preset: "custom"}}
			other, _ := testPermission(t, h, "preview", "other")
			a.presentRequest(c, r)
			a.presentRequest(c, other)
			p.drain()
			h.frame()
			if !h.tt.Focused("settings terminal") {
				t.Fatal("initial terminal focus missing")
			}
			shown, mounted, beforeLayout := a.m.Shown, slices.Clone(a.m.Mounted), a.m.Layout.Clone()
			columns, drawer := a.m.Panes, a.m.Drawer
			tc.change(a)
			a.syncSettings()
			h.frame()
			if len(a.m.Pending) != 1 || a.m.Pending[0].ID != other.ID || r.Resolution().Reason != tc.reason {
				t.Fatalf("wrong requests ended: %+v, %+v", a.m.Pending, r.Resolution())
			}
			if len(a.m.Activity) != 1 || a.m.Activity[0].Outcome != view.OutcomeSettingsOff || a.m.Activity[0].Error != tc.reason {
				t.Fatalf("wrong outcome: %+v", a.m.Activity)
			}
			if shown != a.m.Shown || !slices.Equal(mounted, a.m.Mounted) || !panes.Equal(beforeLayout, a.m.Layout) ||
				!reflect.DeepEqual(columns, a.m.Panes) || !reflect.DeepEqual(drawer, a.m.Drawer) || !h.tt.Focused("settings terminal") || p.activations != 0 {
				t.Fatal("settings took over focus or layout")
			}
		})
	}
}

func TestSubagentsDisablingOtherMethodEndsOnlyItsCards(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.syncSettings()
	spawn, _ := testPermission(t, h, "spawn", "ph-app-1")
	spawn.Method = proto.MethodAgentSpawn
	spawn.Spawn = []chana.SpawnRow{{Kind: proto.AgentCodex, Preset: "exec"}}
	preview, _ := testPermission(t, h, "preview", "other")
	h.a.presentRequest(c, spawn)
	h.a.presentRequest(c, preview)
	h.p.drain()
	for i := range h.a.m.Settings.Permissions {
		if h.a.m.Settings.Permissions[i].Method == proto.MethodPreviewOpen {
			h.a.m.Settings.Permissions[i].Level = view.LevelDisabled
		}
	}
	h.a.syncSettings()
	if len(h.a.m.Pending) != 1 || h.a.m.Pending[0].ID != spawn.ID || preview.Resolution().Reason != "method_disabled" {
		t.Fatal("disabled method ended another method's card")
	}
}

func TestSubagentsOffPreventsAutoSplit(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.m.Settings.Subagents.Off = true
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	if h.a.m.Layout != nil || !slices.Equal(h.a.m.Mounted, []string{"ph-app-1"}) || !h.tt.Focused("term ph-app-1") {
		t.Fatal("off allowed an automatic split or changed focus")
	}
}

func TestSubagentsSettingsEndQueuedCards(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.syncSettings()
	r, _ := testPermission(t, h, "queued", "ph-app-1")
	r.Method = proto.MethodAgentSpawn
	r.Spawn = []chana.SpawnRow{{Kind: proto.AgentCodex, Preset: "exec"}}
	h.a.presentRequest(c, r)
	// Change settings before the platform presents the request.
	h.a.m.Settings.Subagents.Off = true
	h.a.syncSettings()
	h.p.drain()
	if len(h.a.m.Pending) != 0 || r.Resolution().Reason != "spawn_off" ||
		len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Outcome != view.OutcomeSettingsOff || len(h.p.notifications) != 0 {
		t.Fatal("queued card outlived disabled settings")
	}
}
