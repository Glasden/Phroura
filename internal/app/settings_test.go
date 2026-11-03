package app

import (
	"context"
	"encoding/json"
	"github.com/egoist/mygo/plugins/terminal"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"phroura/internal/localsettings"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
)

type settingsRecorder struct {
	value  localsettings.Snapshot
	sets   int
	closed bool
}

func (r *settingsRecorder) Snapshot() localsettings.Snapshot { return r.value }
func (r *settingsRecorder) Set(v localsettings.Snapshot)     { r.value = v; r.sets++ }
func (r *settingsRecorder) Close(context.Context) error      { r.closed = true; return nil }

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
	if !reflect.DeepEqual(projected.Agents[view.AgentClaude].Roots, []string{"~/.claude", "~/.claude-work"}) {
		t.Fatal("roots were not trimmed")
	}
	loaded := settingsFromDisk(projected)
	s.Agents[0].Roots = "~/.claude\n~/.claude-work"
	if !reflect.DeepEqual(s, loaded) {
		t.Fatal("appearance, agent or explicit empty quick round trip differs")
	}
	s.Agents[0].Command = "  claude  "
	s.Agents[0].Resume = "claude --resume {id}"
	s.Agents[0].Roots = " \n ~/.claude  \n"
	a := settingsProjection(s).Agents[view.AgentClaude]
	if a.Command.Present || a.Resume.Present || a.Roots != nil {
		t.Fatal("equivalent agent defaults not omitted")
	}
}

func TestShellSettingsLoadedBeforeStartupAndCarriedToConnect(t *testing.T) {
	o := shellOptions(t)
	store := &settingsRecorder{value: localsettings.Snapshot{Appearance: localsettings.Appearance{Language: localsettings.Of("en"), UIFontSize: localsettings.Of(16)}, Agents: map[string]localsettings.Agent{view.AgentClaude: {Command: localsettings.Of("custom")}}, Quick: []string{view.QuickShell, view.AgentCodex}}}
	o.Settings = store
	o.SettingsFile = "display/settings.json"
	o.Host = "explicit"
	s, _ := testShell(t, o)
	want := s.Model().Settings
	if want.UIFontSize != 16 || want.Language != 2 || want.File != o.SettingsFile || want.Agents[0].Command != "custom" || want.Quick[0] != view.QuickShell {
		t.Fatal("idle model did not load settings")
	}
	s.Start()
	if s.app == nil || !reflect.DeepEqual(s.app.Model().Settings, want) {
		t.Fatal("explicit startup connection lost settings")
	}
	s.AfterFrame()
	if store.sets != 0 {
		t.Fatal("loading settings caused a rewrite")
	}
	s.Connect("another")
	if !reflect.DeepEqual(s.Model().Settings, want) {
		t.Fatal("host switch lost settings")
	}
}

func TestShellIdleSettingsSaveAndPageStateIgnored(t *testing.T) {
	o := shellOptions(t)
	store := &settingsRecorder{}
	o.Settings = store
	s, _ := testShell(t, o)
	s.Model().Settings.Agents[0].Command = "custom"
	s.AfterFrame()
	if store.sets != 1 || store.value.Agents[view.AgentClaude].Command != localsettings.Of("custom") {
		t.Fatal("idle settings were not saved")
	}
	s.Model().Settings.Group = 3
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
	s.Teardown(time.Second)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"version": float64(1), "appearance": map[string]any{"language": "zh-Hans"}, "agents": map[string]any{"claude": map[string]any{"command": "custom-command"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("disk contains defaults, page state, or lost the last edit")
	}
}

func TestQuickNormalization(t *testing.T) {
	s := settingsFromDisk(localsettings.Snapshot{Quick: []string{"", view.QuickShell, view.QuickShell, "future", "claude", "codex", "pi"}})
	if !reflect.DeepEqual(s.Quick, []string{"shell", "future", "claude"}) {
		t.Fatal("quick is not ordered, unique and bounded")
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
