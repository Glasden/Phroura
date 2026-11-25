package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/conn"
	"phroura/internal/localsettings"
	"phroura/internal/proto"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
)

type settingsRecorder struct {
	value  localsettings.Snapshot
	sets   int
	closed bool
}

func (r *settingsRecorder) Snapshot() localsettings.Snapshot { return r.value }

// Set keeps, as the store does, the servers it is not given (ADR-0086).
func (r *settingsRecorder) Set(v localsettings.Snapshot) {
	if v.Servers != nil || v.ServersRead || r.value.ServersRead {
		servers := maps.Clone(r.value.Servers)
		if servers == nil {
			servers = map[string]localsettings.Server{}
		}
		maps.Copy(servers, v.Servers)
		v.Servers, v.ServersRead = servers, true
	}
	r.value = v
	r.sets++
}
func (r *settingsRecorder) Close(context.Context) error { r.closed = true; return nil }

func TestSettingsDefaultsAndProjection(t *testing.T) {
	s := defaultSettings()
	if s.UIFontSize != theme.DefaultUIFontSize || s.MonoFontSize != view.DefaultMonoFontSize || s.LineHeight != view.DefaultLineHeight {
		t.Fatal("model has non-default appearance")
	}
	empty := settingsProjection(s)
	if empty.Appearance != (localsettings.Appearance{}) || empty.Quick != nil {
		t.Fatal("defaults became overrides")
	}
	for _, a := range empty.Agents {
		if a.Command.Present || a.Resume.Present || a.Roots != nil {
			t.Fatal("agent defaults became overrides")
		}
	}
	if !reflect.DeepEqual(s, settingsFromDisk(localsettings.Snapshot{})) {
		t.Fatal("missing overrides changed defaults")
	}
	s.Agents[0].Command = "custom"
	s.Agents[0].Resume = "custom resume {id}"
	s.Agents[0].Roots = "  ~/.claude \n\n ~/.claude-work  \n"
	s.Quick = []string{}
	s.UIFontSize = 14
	s.MonoFontSize = 15
	s.LineHeight = 2
	s.ColorMode = 2
	s.Language = 1
	s.Motion = 2
	s.SystemAccent = true
	s.Ligatures = true
	s.AllMonoFonts = true
	s.UIFont = "Segoe UI"
	s.MonoFont = "Cascadia Mono"
	projected := settingsProjection(s)
	if !reflect.DeepEqual(projected.Agents[proto.AgentClaude].Roots, []string{"~/.claude", "~/.claude-work"}) {
		t.Fatal("roots were not trimmed")
	}
	loaded := settingsFromDisk(projected)
	s.Agents[0].Roots = "~/.claude\n~/.claude-work"
	if !reflect.DeepEqual(s, loaded) {
		t.Fatal("appearance, agent or explicit empty quick round trip differs")
	}
	s.Agents[0].Command = "  claude  "
	s.Agents[0].Resume = "claude --resume {id}"
	s.Agents[0].Roots = " \n ~/.claude  \n ~/.claude-profiles/*\n"
	a := settingsProjection(s).Agents[proto.AgentClaude]
	if a.Command.Present || a.Resume.Present || a.Roots != nil {
		t.Fatal("equivalent agent defaults not omitted")
	}
}

func TestShellSettingsLoadedBeforeStartupAndCarriedToConnect(t *testing.T) {
	o := shellOptions(t)
	store := &settingsRecorder{value: localsettings.Snapshot{Appearance: localsettings.Appearance{Language: localsettings.Of("en"), UIFontSize: localsettings.Of(16)}, Agents: map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("custom")}}, Quick: []string{view.QuickShell, proto.AgentCodex}}}
	// Both hosts have the same settings of their own (ADR-0086).
	store.value.ServersRead = true
	store.value.Servers = map[string]localsettings.Server{"explicit": store.value.TopServer(), "another": store.value.TopServer()}
	o.Settings = store
	o.SettingsFile = "display/settings.json"
	o.Host = "explicit"
	s, _ := testShell(t, o)
	want := s.Model().Settings
	if want.UIFontSize != 16 || want.Language != 2 || want.File != o.SettingsFile || want.Agents[0].Command != "custom" || want.Quick[0] != view.QuickShell {
		t.Fatal("idle model did not load settings")
	}
	// Which server the page names differs; the settings do not.
	want.Server, want.Servers = "", nil
	s.Start()
	if s.app == nil {
		t.Fatal("no startup connection")
	}
	// The page names the host.
	got := s.app.Model().Settings
	if got.Server != "explicit" {
		t.Fatalf("settings name %q", got.Server)
	}
	got.Server, got.Servers = "", nil
	if !reflect.DeepEqual(got, want) {
		t.Fatal("explicit startup connection lost settings")
	}
	s.AfterFrame()
	if store.sets != 0 {
		t.Fatal("loading settings caused a rewrite")
	}
	s.Connect("another")
	got = s.Model().Settings
	got.Server, got.Servers = "", nil
	if !reflect.DeepEqual(got, want) {
		t.Fatal("host switch lost settings")
	}
}

func TestShellIdleSettingsSaveAndPageStateIgnored(t *testing.T) {
	o := shellOptions(t)
	// No server has settings yet: the window's are the top level's.
	store := &settingsRecorder{value: localsettings.Snapshot{ServersRead: true}}
	o.Settings = store
	s, _ := testShell(t, o)
	s.Model().Settings.Agents[0].Command = "custom"
	s.AfterFrame()
	if store.sets != 1 || store.value.Agents[proto.AgentClaude].Command != localsettings.Of("custom") {
		t.Fatal("idle settings were not saved")
	}
	s.Model().Settings.Group = 4
	s.Model().Settings.File = "display only"
	s.Model().Settings.UIFonts = nil
	s.Model().Settings.MonoFonts = nil
	s.AfterFrame()
	if store.sets != 1 {
		t.Fatal("page-only change caused a save")
	}
	s.Model().Settings.Quick = []string{}
	s.AfterFrame()
	if store.sets != 2 || store.value.Quick == nil {
		t.Fatal("explicit quick clearing lost")
	}
	s.Shutdown()
	s.Teardown(time.Second)
	if !store.closed {
		t.Fatal("settings store not closed without Start")
	}
}

func TestShellSettingsDiskContainsOnlyOverridesAndTeardownCapturesLastEdit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store, err := localsettings.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	o := shellOptions(t)
	o.Settings = store
	s, _ := testShell(t, o)
	s.Model().Settings.Agents[0].Command = "custom-command"
	s.AfterFrame()
	// No frame after this final edit: teardown must still collect it.
	s.Model().Settings.Language = 1
	s.Shutdown()
	s.Teardown(8 * time.Second) // as the app gives it: a write can take a while
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	// "servers": the first run's copy, with no host known (ADR-0086 §5).
	want := map[string]any{"version": float64(1), "appearance": map[string]any{"language": "zh-Hans"}, "agents": map[string]any{"claude": map[string]any{"command": "custom-command"}}, "servers": map[string]any{}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("disk contains defaults, page state, or lost the last edit")
	}
}

// TestSettingsBackToDefaultLeavesTheFile sets a method's level and a
// shortcut, puts both back, and finds neither in the file: the store merges
// these maps by key, so a default must be given as absent. A key of a
// newer build stays.
func TestSettingsBackToDefaultLeavesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"permissions":{"future.method":"disabled"},"servers":{},"shortcuts":{"launchRocket":"Ctrl+Alt+P"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := localsettings.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	o := shellOptions(t)
	o.Settings = store
	s, _ := testShell(t, o)
	st := &s.Model().Settings
	method := slices.IndexFunc(st.Permissions, func(p view.Permission) bool { return p.Method == "secret.request" })
	st.Permissions[method].Level = 1
	st.Shortcuts[view.ShortcutNewSession] = view.KeyCombo{Mods: ui.Ctrl | ui.Alt, Key: ui.KeyN}
	s.AfterFrame()
	if snap := store.Snapshot(); snap.Permissions["secret.request"] != localsettings.Of("disabled") || snap.Shortcuts[view.ShortcutNewSession] != localsettings.Of("Ctrl+Alt+N") {
		t.Fatalf("not set: %v %v", snap.Permissions, snap.Shortcuts)
	}
	st.Permissions[method].Level = st.Permissions[method].Default
	st.Shortcuts = view.DefaultShortcuts()
	s.Shutdown()
	s.Teardown(time.Second)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"version": float64(1), "permissions": map[string]any{"future.method": "disabled"}, "servers": map[string]any{}, "shortcuts": map[string]any{"launchRocket": "Ctrl+Alt+P"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("file %s", data)
	}
}

func TestQuickNormalization(t *testing.T) {
	s := settingsFromDisk(localsettings.Snapshot{Quick: []string{"", view.QuickShell, view.QuickShell, "future", "claude", "codex", "pi"}})
	if !reflect.DeepEqual(s.Quick, []string{"shell", "future", "claude"}) {
		t.Fatal("quick is not ordered, unique and bounded")
	}
}

// TestChatRingSetting: what the context ring's full circle stands for is saved
// only when it is not the model's window, and an unknown value is the default
// (ADR-0038).
func TestChatRingSetting(t *testing.T) {
	if d := defaultSettings(); d.ChatRing != view.ChatRingModel || !reflect.DeepEqual(settingsProjection(d).Chat, localsettings.Chat{}) {
		t.Fatal("the model window is not the unsaved default")
	}
	for want, ring := range map[int]string{view.ChatRingModel: "model", view.ChatRingCompact: "compact"} {
		s := settingsFromDisk(localsettings.Snapshot{Chat: localsettings.Chat{ContextRing: localsettings.Of(ring)}})
		if s.ChatRing != want {
			t.Fatal(ring, s.ChatRing)
		}
		if got := settingsProjection(s).Chat.ContextRing; want == view.ChatRingModel && got.Present || want != view.ChatRingModel && got != localsettings.Of(ring) {
			t.Fatal(ring, got)
		}
	}
	if s := settingsFromDisk(localsettings.Snapshot{Chat: localsettings.Chat{ContextRing: localsettings.Of("half")}}); s.ChatRing != view.ChatRingModel {
		t.Fatal("an unknown ring setting changed the default")
	}
	s := defaultSettings()
	s.ChatRing = 9
	if settingsProjection(s).Chat.ContextRing.Present {
		t.Fatal("an out-of-range ring setting was saved")
	}
}

func TestChatBarSettingsProjection(t *testing.T) {
	settings := settingsFromDisk(localsettings.Snapshot{})
	if !settings.ChatBar.IsDefault() || !settings.Bar().Equal(view.DefaultChatBar()) || settingsProjection(settings).Chat.Bar.Present {
		t.Fatal("absent bar did not use the unsaved default")
	}
	settings.ChatBar = view.DefaultChatBar()
	if settingsProjection(settings).Chat.Bar.Present {
		t.Fatal("explicit default was projected to disk")
	}

	disk := localsettings.Snapshot{Chat: localsettings.Chat{Bar: localsettings.ChatBar{
		Present: true, Left: []string{"cost", "future-item", "cost", "turn"}, Right: []string{"turn", "ttft"},
	}}}
	settings = settingsFromDisk(disk)
	want := view.ChatBar{Left: []string{"cost", "turn"}, Right: []string{"ttft"}}
	if !settings.Bar().Equal(want) {
		t.Fatalf("bar not cleaned: %+v", settings.ChatBar)
	}
	projected := settingsProjection(settings)
	bar := projected.Chat.Bar
	if !bar.Present || !slices.Equal(bar.Left, want.Left) || !slices.Equal(bar.Right, want.Right) {
		t.Fatalf("bar projection: %+v", bar)
	}
	settings.ChatBar.Left[0] = "ring"
	if bar.Left[0] != "cost" {
		t.Fatal("the projection retained a settings slice")
	}

	disk.Chat.Bar.Left, disk.Chat.Bar.Right = []string{}, []string{}
	settings = settingsFromDisk(disk)
	bar = settingsProjection(settings).Chat.Bar
	if settings.ChatBar.IsDefault() || !bar.Present || bar.Left == nil || bar.Right == nil || len(bar.Left)+len(bar.Right) != 0 {
		t.Fatalf("empty bar became the default: %+v", bar)
	}
}

// TestStatusUsageSettingsProjection: the status bar's windows are every one
// by default, unsaved; a choice read is cleaned and saved as it is, an empty
// one too; the old switch off reads as none chosen and goes as the file is
// next saved (ADR-0114).
func TestStatusUsageSettingsProjection(t *testing.T) {
	settings := settingsFromDisk(localsettings.Snapshot{})
	if settings.StatusUsage != nil || !settings.UsageOn() || settingsProjection(settings).UsageItems != nil {
		t.Fatal("absent choice did not use the unsaved default")
	}
	settings.StatusUsage = view.DefaultStatusUsage()
	if settingsProjection(settings).UsageItems != nil {
		t.Fatal("explicit default was projected to disk")
	}

	disk := localsettings.Snapshot{UsageItems: []string{"codex.7d", "future.5h", "codex.7d", "claude.5h"}}
	settings = settingsFromDisk(disk)
	if want := []string{"codex.7d", "claude.5h"}; !slices.Equal(settings.StatusUsage, want) {
		t.Fatalf("choice not cleaned: %v", settings.StatusUsage)
	}
	projected := settingsProjection(settings).UsageItems
	if !slices.Equal(projected, []string{"codex.7d", "claude.5h"}) {
		t.Fatalf("choice projection: %v", projected)
	}
	settings.StatusUsage[0] = "agy.7d"
	if projected[0] != "codex.7d" {
		t.Fatal("the projection retained a settings slice")
	}

	for name, disk := range map[string]localsettings.Snapshot{
		"emptied":    {UsageItems: []string{}},
		"switch off": {General: localsettings.General{StatusUsage: localsettings.Of(false)}},
		"both":       {UsageItems: []string{}, General: localsettings.General{StatusUsage: localsettings.Of(true)}},
	} {
		settings = settingsFromDisk(disk)
		v := settingsProjection(settings)
		if settings.StatusUsage == nil || settings.UsageOn() || v.UsageItems == nil || len(v.UsageItems) != 0 || v.General.StatusUsage.Present {
			t.Fatalf("%s: settings %#v, saved %#v, switch %+v", name, settings.StatusUsage, v.UsageItems, v.General.StatusUsage)
		}
	}
	settings = settingsFromDisk(localsettings.Snapshot{General: localsettings.General{StatusUsage: localsettings.Of(true)}})
	if v := settingsProjection(settings); settings.StatusUsage != nil || v.UsageItems != nil || v.General.StatusUsage.Present {
		t.Fatalf("switch on: settings %#v, saved %#v", settings.StatusUsage, v.UsageItems)
	}
}

// TestChatCardLevelSettings: native subagents' cards are one line by default and
// delegations' compact, neither saved; the other levels are, and come back; an
// unknown or out-of-range one is the default, and delegations' are never hidden
// (ADR-0060).
func TestChatCardLevelSettings(t *testing.T) {
	d := defaultSettings()
	if d.AgentCards() != view.ChatCardsLine || d.DelegationCards() != view.ChatCardsCompact || !reflect.DeepEqual(settingsProjection(d).Chat, localsettings.Chat{}) {
		t.Fatal("the levels' defaults are wrong, or saved")
	}
	for want, level := range map[view.ChatCards]string{view.ChatCardsHidden: "hidden", view.ChatCardsLine: "line", view.ChatCardsCompact: "compact", view.ChatCardsFull: "full"} {
		s := settingsFromDisk(localsettings.Snapshot{Chat: localsettings.Chat{AgentCards: localsettings.Of(level)}})
		if s.AgentCards() != want {
			t.Fatal(level, s.AgentCards())
		}
		if got := settingsProjection(s).Chat.AgentCards; (want == view.ChatCardsLine) == got.Present || got.Present && got != localsettings.Of(level) {
			t.Fatal(level, got)
		}
	}
	for want, level := range map[view.ChatCards]string{view.ChatCardsLine: "line", view.ChatCardsCompact: "compact", view.ChatCardsFull: "full"} {
		s := settingsFromDisk(localsettings.Snapshot{Chat: localsettings.Chat{DelegationCards: localsettings.Of(level)}})
		if s.DelegationCards() != want {
			t.Fatal(level, s.DelegationCards())
		}
		if got := settingsProjection(s).Chat.DelegationCards; (want == view.ChatCardsCompact) == got.Present || got.Present && got != localsettings.Of(level) {
			t.Fatal(level, got)
		}
	}
	s := settingsFromDisk(localsettings.Snapshot{Chat: localsettings.Chat{AgentCards: localsettings.Of("some"), DelegationCards: localsettings.Of("hidden")}})
	if s.AgentCards() != view.ChatCardsLine || s.DelegationCards() != view.ChatCardsCompact {
		t.Fatal("an unknown level changed the default")
	}
	s.ChatAgentCards, s.ChatDelegationCards = 9, -1
	if c := settingsProjection(s).Chat; c.AgentCards.Present || c.DelegationCards.Present {
		t.Fatal("an out-of-range level was saved")
	}
	if s.AgentCards() != view.ChatCardsLine || s.DelegationCards() != view.ChatCardsCompact {
		t.Fatal("an out-of-range level is not the default")
	}
}

// TestChatCardSettings: the Chat's cards (ADR-0039) are on by default, which isn't
// saved; off is, and comes back off.
func TestChatCardSettings(t *testing.T) {
	if d := defaultSettings(); !d.ChatChanges || !d.ChatImages {
		t.Fatal("cards off by default")
	}
	s := defaultSettings()
	s.ChatChanges, s.ChatImages = false, false
	saved := settingsProjection(s).Chat
	if saved.ChangeSummary != localsettings.Of(false) || saved.ReadImages != localsettings.Of(false) {
		t.Fatalf("saved %+v", saved)
	}
	if back := settingsFromDisk(localsettings.Snapshot{Chat: saved}); back.ChatChanges || back.ChatImages {
		t.Fatal("came back on")
	}
}

func TestPreviewOpenInSettingsProjection(t *testing.T) {
	if defaultSettings().OpenIn != view.OpenInAsk {
		t.Fatal("opening location defaults to asking")
	}
	for _, where := range []string{"ask", "right", "center", "unknown"} {
		v := localsettings.Snapshot{Preview: localsettings.Preview{OpenIn: localsettings.Of(where)}}
		got := settingsFromDisk(v)
		switch where {
		case "right", "center":
			if got.OpenIn != where || settingsProjection(got).Preview.OpenIn != v.Preview.OpenIn {
				t.Fatalf("%q did not round trip", where)
			}
		default:
			if got.OpenIn != view.OpenInAsk || settingsProjection(got).Preview.OpenIn.Present {
				t.Fatalf("%q did not normalize to the default", where)
			}
		}
	}
}

func TestTerminalSettingsDefaultsMappingAndInvalidCursor(t *testing.T) {
	defaults := defaultSettings()
	if defaults.Cursor != 0 || !defaults.HoverHints {
		t.Fatal("wrong terminal defaults")
	}
	if settingsProjection(defaults).Terminal != (localsettings.Terminal{}) {
		t.Fatal("terminal defaults became overrides")
	}
	for index, cursor := range []string{"block", "bar", "underline"} {
		s := settingsFromDisk(localsettings.Snapshot{Terminal: localsettings.Terminal{Cursor: localsettings.Of(cursor), HoverHints: localsettings.Of(false)}})
		if s.Cursor != index || s.HoverHints || terminalCursor(s) != terminal.CursorStyle(index) {
			t.Fatal(cursor, s.Cursor, s.HoverHints)
		}
		projected := settingsProjection(s).Terminal
		if projected.HoverHints != localsettings.Of(false) || index == 0 && projected.Cursor.Present || index > 0 && projected.Cursor != localsettings.Of(cursor) {
			t.Fatal(projected)
		}
		if re := settingsFromDisk(settingsProjection(s)); re.Cursor != s.Cursor || re.HoverHints != s.HoverHints {
			t.Fatal("terminal preferences did not round trip")
		}
	}
	invalid := settingsFromDisk(localsettings.Snapshot{Terminal: localsettings.Terminal{Cursor: localsettings.Of("unknown")}})
	if invalid.Cursor != 0 || !invalid.HoverHints {
		t.Fatal("invalid terminal settings changed defaults")
	}
	for _, cursor := range []int{-1, 3, 999} {
		s := defaults
		s.Cursor = cursor
		if settingsProjection(s).Terminal.Cursor.Present || terminalCursor(s) != terminal.CursorBlock {
			t.Fatal("invalid cursor did not fall back")
		}
	}
}

func TestNewTerminalUsesSelectedCursor(t *testing.T) {
	peer := newReconnectSSH(t)
	h := newReconnectApp(t, peer.dial)
	h.a.Model().Settings.Cursor = 1
	h.a.Start()
	h.ready(t, nil, "one")
	first := <-h.terms
	if first.Cursor != terminal.CursorBar {
		t.Fatal(first.Cursor)
	}
	h.a.Model().Settings.Cursor = 2
	h.a.openSession("second")
	h.ready(t, nil, "one", "second")
	next := <-h.terms
	if next.Cursor != terminal.CursorUnderline || first.Cursor != terminal.CursorBar {
		t.Fatal("cursor was not captured for each new terminal")
	}
}

func TestSettingsNewGroupsRoundTrip(t *testing.T) {
	def := defaultSettings()
	if !def.ConnectLast || def.CloseAction != view.CloseAsk || def.AutoCollapseRight || def.AutoSplit != view.AutoSplitOff || !def.AutoReconnect || def.MaxRetry != 30 || def.GiveUp != 1 ||
		!def.NotifyWaiting || !def.NotifyTurnEnd || !def.NotifyRequests || !def.NotifyMerge || def.NotifySubagents || def.Version == "" || def.Protocol != proto.Version {
		t.Fatal("new defaults differ")
	}
	p := settingsProjection(def)
	if p.General != (localsettings.General{}) || p.Notifications != (localsettings.Notifications{}) || p.Ports != (localsettings.Ports{}) {
		t.Fatal("new defaults became overrides")
	}
	if !def.AutoBrowse || !def.AutoChanges || !def.BrowseTree || !def.DiffTree || def.PreviewWrap || def.AutoZoomImage || p.Preview != (localsettings.Preview{}) {
		t.Fatal("preview defaults differ or became overrides")
	}
	// Methods and actions at their defaults are given as absent, which
	// takes them out of the file (TestSettingsBackToDefaultLeavesTheFile).
	for _, m := range [](map[string]localsettings.Value[string]){p.Permissions, p.Shortcuts} {
		for k, v := range m {
			if v.Present {
				t.Fatalf("%s became an override", k)
			}
		}
	}
	if len(p.Permissions) != len(def.Permissions) || len(p.Shortcuts) != len(view.ShortcutActions) {
		t.Fatal("a default method or action not given as absent")
	}
	for _, giveUp := range []int{0, 1, 2, 3} {
		for _, retry := range []int{5, 30, 300} {
			s := defaultSettings()
			s.ConnectLast, s.AutoCollapseRight, s.AutoReconnect = false, true, false
			s.CloseAction = view.CloseToTray
			s.AutoSplit = view.AutoSplitOverview
			s.MaxRetry, s.GiveUp = retry, giveUp
			s.NotifyWaiting, s.NotifyTurnEnd, s.NotifyRequests, s.NotifyMerge = false, false, false, false
			s.NotifySubagents = true
			s.AutoBrowse, s.AutoChanges, s.PreviewWrap, s.AutoZoomImage = false, false, true, true
			s.BrowseTree, s.DiffTree = false, false
			for i := range s.Permissions {
				if s.Permissions[i].Input {
					s.Permissions[i].Level = 1
				} else {
					s.Permissions[i].Level = view.LevelDisabled
				}
			}
			for i, action := range view.ShortcutActions {
				k, ok := view.ParseKeyCombo(fmt.Sprintf("Ctrl+Alt+F%d", i+1))
				if !ok {
					t.Fatal("invalid test shortcut")
				}
				s.Shortcuts[action] = k
			}
			if got := settingsFromDisk(settingsProjection(s)); !reflect.DeepEqual(got, s) {
				t.Fatal("new settings did not round trip")
			}
		}
	}
	s := defaultSettings()
	s.Grants = []view.Grant{{Session: "session", Method: "file.open", Key: "key"}}
	s.Secrets = view.Secrets{State: view.SecretsReady, List: []view.SavedSecret{{Name: "metadata", Why: "private reason"}}, Deleting: "scope/name"}
	s.Version, s.Protocol = "display-only", 99
	if !settingsProjection(s).Equal(p) {
		t.Fatal("page state became persistent")
	}
}

func TestSettingsInvalidNewOverrides(t *testing.T) {
	v := localsettings.Snapshot{
		General:     localsettings.General{MaxIntervalSeconds: localsettings.Of(301), GiveUp: localsettings.Of("unknown")},
		Permissions: map[string]localsettings.Value[string]{"unknown": localsettings.Of("disabled"), "preview.open": localsettings.Of("invalid"), "file.download": localsettings.Of("auto"), "secret.request": localsettings.Of("auto"), "file.pick": localsettings.Of("confirm")},
		Shortcuts:   map[string]localsettings.Value[string]{"unknown": localsettings.Of("Ctrl+Shift+Z"), view.ShortcutToggleLeft: localsettings.Of("wrong"), view.ShortcutToggleRight: localsettings.Of("Ctrl+Shift+B"), view.ShortcutNewSession: localsettings.Of("Ctrl+Shift+C"), view.ShortcutBrowse: localsettings.Of("B")},
	}
	got := settingsFromDisk(v)
	def := defaultSettings()
	if got.MaxRetry != def.MaxRetry || got.GiveUp != def.GiveUp || !reflect.DeepEqual(got.Permissions, def.Permissions) || !reflect.DeepEqual(got.Shortcuts, def.Shortcuts) {
		t.Fatal("invalid settings did not fall back to defaults")
	}
	for _, retry := range []int{-1, 0, 4, 301, 999} {
		v.General.MaxIntervalSeconds = localsettings.Of(retry)
		if settingsFromDisk(v).MaxRetry != def.MaxRetry {
			t.Fatal("invalid retry interval accepted")
		}
	}
	// Confirm and disabled use different indexes for input and ordinary methods.
	v.Permissions = map[string]localsettings.Value[string]{"preview.open": localsettings.Of("confirm"), "secret.request": localsettings.Of("disabled")}
	got = settingsFromDisk(v)
	for _, p := range got.Permissions {
		if p.Method == "preview.open" && p.Level != view.LevelConfirm || p.Method == "secret.request" && p.Level != 1 {
			t.Fatal("permission index differs")
		}
	}
}

func TestPermissionSettingsApplyAndReset(t *testing.T) {
	a := New(Options{Platform: &fakePlatform{}})
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
	a.m.Settings.Grants = []view.Grant{{Session: "old", Method: "preview.open", Key: "example.com"}}
	a.AfterFrame()
	if len(a.m.Settings.Grants) != 0 {
		t.Fatal("first frame did not clear grants from previous App")
	}
	for i := range a.m.Settings.Permissions {
		p := &a.m.Settings.Permissions[i]
		if p.Input {
			p.Level = 1
		} else {
			p.Level = view.LevelDisabled
		}
	}
	a.AfterFrame()
	for _, p := range a.m.Settings.Permissions {
		if a.permissions.Level(p.Method, chana.Situation{}) != chana.Disabled {
			t.Fatal("settings level not applied")
		}
	}
	// Mutating the existing slice must still be detected on the next frame.
	a.m.Settings.Permissions[0].Level = view.LevelConfirm
	a.AfterFrame()
	if a.permissions.Level("preview.open", chana.Situation{Host: "localhost"}) != chana.Confirm {
		t.Fatal("in-place permission change not applied")
	}
	a.m.Settings.Permissions = defaultSettings().Permissions
	a.AfterFrame()
	for _, p := range a.m.Settings.Permissions {
		if a.permissions.Level(p.Method, chana.Situation{Host: "localhost", Owned: true}) != permissionLevel(p) {
			t.Fatal("reset did not remove override")
		}
	}
}

func TestReconnectSettingsAtStartAndAfterFrame(t *testing.T) {
	for _, disableAtStart := range []bool{true, false} {
		t.Run(fmt.Sprint(disableAtStart), func(t *testing.T) {
			peer := newReconnectSSH(t)
			h := newReconnectApp(t, peer.dial)
			a := h.a
			a.m.Settings.AutoReconnect = !disableAtStart
			a.m.Settings.MaxRetry, a.m.Settings.GiveUp = 5, 3
			a.Start()
			h.ready(t, nil, "one")
			if a.appliedReconnect != (conn.Settings{AutoReconnect: !disableAtStart, MaxInterval: 5 * time.Second, GiveUp: 0}) {
				t.Fatal("startup ignored carried settings")
			}
			if !disableAtStart {
				peer.drop()
				until(t, h.p.drain, func() bool { return a.m.Host.State == view.ConnReconnecting })
				a.m.Settings.AutoReconnect = false
				a.m.Settings.MaxRetry, a.m.Settings.GiveUp = 300, 0
				a.AfterFrame()
				if a.appliedReconnect != (conn.Settings{MaxInterval: 300 * time.Second, GiveUp: 5 * time.Minute}) {
					t.Fatal("changed reconnect settings not applied")
				}
			} else {
				peer.drop()
			}
			until(t, h.p.drain, func() bool { return a.m.Host.State == view.ConnDisconnected })
		})
	}
}
