package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// fixPermissions is protocol §5.5's table as chana.Configurable gives it,
// tunnel.close set to ask and clipboard.write turned off.
func fixPermissions() []Permission {
	p := []Permission{
		{Method: "preview.open", ConfirmCase: true},
		{Method: "preview.screenshot", ConfirmCase: true},
		{Method: "file.open"},
		{Method: "diff.open"},
		{Method: "tunnel.open", ConfirmCase: true},
		{Method: "tunnel.list"},
		{Method: "tunnel.close"},
		{Method: "secret.request", Input: true},
		{Method: "file.pick", Input: true},
		{Method: "file.download", AlwaysConfirm: true, Level: LevelConfirm, Default: LevelConfirm},
		{Method: "clipboard.write"},
		{Method: "notify"},
		{Method: "agent.spawn", ConfirmCase: true, Level: LevelConfirm, Default: LevelConfirm},
		{Method: "agent.presets"},
		{Method: "browser.attach", AlwaysConfirm: true, Level: LevelConfirm, Default: LevelConfirm},
		{Method: "browser.handoff", Input: true},
	}
	p[6].Level = LevelConfirm
	p[10].Level = LevelDisabled
	return p
}

// settingsGroupModel is the settings page on group, as on the developer's
// machine connected to dev-hk: the reconnect defaults, ports ignored and
// muted along the way, two grants of this run, two secrets saved on the
// server, the new session's shortcut moved to Ctrl+Alt+N.
func settingsGroupModel(t testing.TB, l lang, now time.Time, group int) *Model {
	m := settingsModel(t, l, now)
	s := &m.Settings
	s.Group = group
	s.ConnectLast, s.AutoReconnect, s.MaxRetry, s.GiveUp = true, true, DefaultMaxRetry, DefaultGiveUp
	s.AutoBrowse, s.AutoChanges, s.BrowseTree, s.DiffTree = true, true, true, true
	s.NotifyWaiting, s.NotifyTurnEnd, s.NotifyRequests, s.NotifyMerge = true, true, true, true
	s.PromptPorts, s.IgnoredPorts, s.MutedPorts = true, []int{4000, 9229}, []int{5173, 8787}
	s.AgentTunnelCloseAfter = DefaultAgentTunnelCloseAfter
	s.Permissions = fixPermissions()
	s.Grants = []Grant{
		{Session: "ph-atlas-1", Method: "preview.open", Key: "staging.atlas.dev"},
		{Session: "ph-atlas-2", Method: "tunnel.open", Key: "10.0.3.12"},
	}
	s.Shortcuts = DefaultShortcuts()
	s.Shortcuts[ShortcutNewSession] = KeyCombo{ui.Ctrl | ui.Alt, ui.KeyN}
	s.Version, s.Protocol = "0.1.0-dev", 1
	s.Secrets = Secrets{State: SecretsReady, List: []SavedSecret{
		{Scope: "ph-atlas-1", Name: "OPENAI_API_KEY", Why: l.s("跑 e2e 测试要调用模型", "The e2e tests call the model"),
			Created: now.Add(-2 * time.Hour), Expires: now.Add(22 * time.Hour)},
		{Scope: "ph-atlas-2", Name: "STAGING_DB_URL", Why: l.s("迁移脚本要连预发库", "The migration connects to staging"),
			Created: now.Add(-50 * time.Minute), Expires: now.Add(10 * time.Minute)},
	}}
	m.Helper = Helper{State: HelperReady, Version: "0.1.0-dev", Arch: "arm64"}
	return m
}

// settingsScreens are the groups drawn in this round (§11.2), for
// TestReferenceScreens.
var settingsScreens = []screen{
	{name: "settings-general", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return settingsGroupModel(t, l, now, setGeneral) },
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsConnectLast(), tx.SettingsCloseAction(), tx.SettingsCloseAsk(), tx.CloseWindowTray(), tx.SettingsPreviewTitle(), tx.SettingsAutoBrowse(),
				tx.SettingsAutoChanges(), tx.PreviewWrap(), tx.SettingsAutoZoomImage(), tx.SettingsBrowseTree(), tx.SettingsDiffTree(), tx.SettingsLayoutTitle(), tx.SettingsAutoCollapseRight(),
				tx.SettingsAutoReconnect(), tx.SettingsSeconds(30), tx.SettingsGiveUpNever(), "16s", tx.SettingsRetryGiveUp(tx.SettingsGiveUpMinutes(30))}
		}},
	{name: "settings-permissions", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return settingsGroupModel(t, l, now, setPermissions) },
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsPermView(), "preview.open", tx.SettingsPermLoopbackNote(), tx.SettingsLevelInput(),
				tx.SettingsPermAlwaysConfirm(), tx.SettingsGrants(), "staging.atlas.dev", tx.SettingsGrantRevoke()}
		}},
	{name: "settings-notifications", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return settingsGroupModel(t, l, now, setNotifications)
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsNotifyWaiting(), tx.SettingsNotifyTurnEnd(), tx.SettingsNotifySubagents(), tx.SettingsNotifyMerge(), "ph-atlas-1",
				tx.NotifyMore(2), tx.SettingsNotifyTest()}
		}},
	{name: "settings-ports", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return settingsGroupModel(t, l, now, setPorts) },
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsPortPrompt(), tx.SettingsIgnoredPorts(), "9229", tx.SettingsPortAdd(),
				tx.SettingsMutedPorts(), "8787"}
		}},
	{name: "settings-secrets", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return settingsGroupModel(t, l, now, setSecrets) },
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsSecretsWhere(), "OPENAI_API_KEY", "ph-atlas-2", tx.SettingsSecretDelete(), tx.SetupRecheck()}
		}},
	{name: "settings-shortcuts", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return settingsGroupModel(t, l, now, setShortcuts) },
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsShortcutsWindow(), tx.ShortcutToggleLeft(), tx.ShortcutNewSession(), tx.ShortcutFocusNextPane(), tx.ShortcutFocusPrevPane(), "Alt",
				tx.SettingsResetAll(), tx.SettingsShortcutsFixed(), "Esc"}
		}},
	// Recording a shortcut, the key just pressed refused as the terminal's.
	{name: "settings-shortcuts-recording", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := settingsGroupModel(t, l, now, setShortcuts)
			m.Settings.recording = ShortcutBrowse
			m.Settings.recordNote = shortcutNote{reason: noteReserved, use: reservedCopy}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsShortcutPress(), tx.SettingsShortcutReserved(tx.ShortcutUseCopy()), tx.DialogCancel()}
		}},
	{name: "settings-about", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return settingsGroupModel(t, l, now, setAbout) },
		want: func(tx locales.Messages) []string {
			return []string{"Phroura", "0.1.0-dev", tx.AboutProtocol(), tx.AboutHelperReady(), "linux/arm64",
				tx.AboutRedeploy(), tx.AboutLicenses()}
		}},
	// The dev channel (ADR-0036): a newer build on the server, its notes,
	// and the button installing it.
	{name: "settings-about-update", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := settingsGroupModel(t, l, now, setAbout)
			m.Settings.Version = "0.1.0-main.498+fada49c"
			m.Update = Update{State: UpdateAvailable, Version: "0.1.0-main.512",
				Notes: "- 终端：开发通道的更新入口 (3c1d2e4)\n- helper：skill 里指明 agent-browser 命令参考的读法 (fada49c)\n- 文档：浏览器控制的真机试用 (ca2912f)"}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.UpdateTitle(), tx.UpdateAvailable("0.1.0-main.512"), tx.UpdateInstall()}
		}},
	{name: "update-status", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Update = Update{State: UpdateAvailable, Version: "0.1.0-main.512"}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.UpdateStatusAvailable("0.1.0-main.512")}
		}},
	{name: "close-confirm", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Closing = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.CloseWindowTitle(), tx.CloseWindowBody(), tx.CloseWindowRemember(), tx.DialogCancel(), tx.CloseWindowQuit(), tx.CloseWindowTray()}
		}},
}

func TestKeyComboText(t *testing.T) {
	for _, s := range []string{"Ctrl+Shift+B", "Ctrl+Alt+N", "Ctrl+Alt+Shift+F5", "Ctrl+Shift+=", "Ctrl+Shift+\\", "Ctrl+Alt+PageDown"} {
		k, ok := ParseKeyCombo(s)
		if !ok || k.String() != s {
			t.Errorf("%q: %v %v %q", s, k, ok, k.String())
		}
	}
	for _, s := range []string{"", "Shift+Ctrl+B", "Ctrl+Win+B", "Ctrl+Shift+", "Ctrl+Ctrl+B", "ctrl+shift+b", "Ctrl+Shift+Nope"} {
		if k, ok := ParseKeyCombo(s); ok {
			t.Errorf("%q parsed as %v", s, k)
		}
	}
}

func TestNormalizeShortcuts(t *testing.T) {
	cs, ca := ui.Ctrl|ui.Shift, ui.Ctrl|ui.Alt
	def := DefaultShortcuts()
	for _, tc := range []struct {
		name string
		in   map[string]KeyCombo
		want map[string]KeyCombo
	}{
		{"none", nil, def},
		{"kept", map[string]KeyCombo{ShortcutNewSession: {ca, ui.KeyN}}, with(def, ShortcutNewSession, KeyCombo{ca, ui.KeyN})},
		{"terminal's", map[string]KeyCombo{ShortcutNewSession: {cs, ui.KeyC}}, def},
		{"unusable", map[string]KeyCombo{ShortcutNewSession: {ui.Ctrl, ui.KeyN}}, def},
		{"another's default", map[string]KeyCombo{ShortcutNewSession: {cs, ui.KeyB}}, def},
		{"swapped", map[string]KeyCombo{ShortcutToggleLeft: {cs, ui.KeyJ}, ShortcutToggleRight: {cs, ui.KeyB}},
			with(with(def, ShortcutToggleLeft, KeyCombo{cs, ui.KeyJ}), ShortcutToggleRight, KeyCombo{cs, ui.KeyB})},
		{"one key twice", map[string]KeyCombo{ShortcutToggleLeft: {ca, ui.KeyX}, ShortcutBrowse: {ca, ui.KeyX}},
			with(def, ShortcutToggleLeft, KeyCombo{ca, ui.KeyX})},
		{"unknown action", map[string]KeyCombo{"launchRocket": {ca, ui.KeyP}}, def},
		{"palette and search too", map[string]KeyCombo{ShortcutPalette: {ca, ui.KeyP}, ShortcutSearch: {ca, ui.KeyF}},
			with(with(def, ShortcutPalette, KeyCombo{ca, ui.KeyP}), ShortcutSearch, KeyCombo{ca, ui.KeyF})},
	} {
		if got := NormalizeShortcuts(tc.in); !mapsEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func with(m map[string]KeyCombo, action string, k KeyCombo) map[string]KeyCombo {
	out := map[string]KeyCombo{}
	for a, v := range m {
		out[a] = v
	}
	out[action] = k
	return out
}

func mapsEqual(a, b map[string]KeyCombo) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// TestShortcutRecording records a new shortcut: the terminal's keys, keys
// without Ctrl and another action's are refused with why, Escape stops,
// and the window then takes the new one.
func TestShortcutRecording(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := settingsGroupModel(t, "en", now, setShortcuts)
		m.Settings.Shortcuts = DefaultShortcuts()
		return m
	})
	tt.Frame()
	if tt.HasText(tx.SettingsResetAll()) {
		t.Error("reset all offered with the defaults")
	}
	change := tx.SettingsShortcutChangeFor(tx.ShortcutToggleLeft())
	if err := tt.Click(change); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.SettingsShortcutRecording(tx.ShortcutToggleLeft())) {
		t.Fatal("the recording box does not take the keys")
	}
	for _, tc := range []struct {
		k    KeyCombo
		want string
	}{
		{KeyCombo{ui.Ctrl | ui.Shift, ui.KeyV}, tx.SettingsShortcutReserved(tx.ShortcutUsePaste())},
		{KeyCombo{ui.Ctrl, ui.KeyL}, tx.SettingsShortcutUnusable()},
		{KeyCombo{ui.Ctrl | ui.Shift, ui.KeyEnter}, tx.SettingsShortcutUnusable()},
		{KeyCombo{ui.Ctrl | ui.Shift, ui.KeyT}, tx.SettingsShortcutTaken(tx.ShortcutNewSession())},
		// Ctrl++ on most layouts: the window's, and it doesn't zoom while recording.
		{KeyCombo{ui.Ctrl | ui.Shift, ui.KeyEqual}, tx.SettingsShortcutZoom()},
	} {
		tt.Key(tc.k.Mods, tc.k.Key)
		tt.Frame()
		if !tt.HasText(tc.want) {
			t.Errorf("%v: no %q in %q", tc.k, tc.want, tt.Texts())
		}
		if m.Settings.ShortcutFor(ShortcutToggleLeft) != DefaultShortcuts()[ShortcutToggleLeft] {
			t.Fatalf("%v taken", tc.k)
		}
		if ZoomOf(m.Settings.Zoom) != DefaultZoom {
			t.Fatalf("%v zoomed while recording", tc.k)
		}
	}
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyL)
	tt.Frame()
	if got := m.Settings.ShortcutFor(ShortcutToggleLeft); got != (KeyCombo{ui.Ctrl | ui.Alt, ui.KeyL}) || m.Settings.recording != "" {
		t.Fatalf("recorded %v, recording %q", got, m.Settings.recording)
	}
	if !tt.HasText(tx.SettingsResetAll()) {
		t.Error("no reset all for a shortcut changed")
	}
	// Escape stops recording and keeps the shortcut.
	if err := tt.Click(change); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.SettingsShortcutRecording(tx.ShortcutToggleLeft())) {
		t.Fatalf("recording again, the box does not take the keys: page %v recording %q", m.Page, m.Settings.recording)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if m.Page != PageSettings || m.Settings.recording != "" || m.Settings.ShortcutFor(ShortcutToggleLeft) != (KeyCombo{ui.Ctrl | ui.Alt, ui.KeyL}) {
		t.Fatalf("after Escape: page %v, recording %q, %v", m.Page, m.Settings.recording, m.Settings.ShortcutFor(ShortcutToggleLeft))
	}
	// The main page takes the new key, not the old one.
	m.Page = PageMain
	tt.Frame()
	hidden := m.Panes.LeftHidden
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyB)
	tt.Frame()
	if m.Panes.LeftHidden != hidden {
		t.Error("the old shortcut still toggles the left column")
	}
	tt.Key(ui.Ctrl|ui.Alt, ui.KeyL)
	tt.Frame()
	if m.Panes.LeftHidden == hidden {
		t.Error("the new shortcut does not toggle the left column")
	}
	// Reset all puts the defaults back.
	m.Page = PageSettings
	tt.Frame()
	if err := tt.Click(tx.SettingsResetAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !mapsEqual(NormalizeShortcuts(m.Settings.Shortcuts), DefaultShortcuts()) {
		t.Errorf("after reset all %v", m.Settings.Shortcuts)
	}
}

// TestPermissionLevels sets a method's level on its segments; file.download
// cannot be set to Automatic (protocol §5.3), and input methods offer only
// Form and Off.
func TestPermissionLevels(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := settingsGroupModel(t, "en", now, setPermissions)
		m.Settings.Permissions = []Permission{
			{Method: "file.download", AlwaysConfirm: true, Level: LevelConfirm, Default: LevelConfirm},
			{Method: "secret.request", Input: true},
		}
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.SettingsLevelAuto()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := m.Settings.Permissions[0].Level; got != LevelConfirm {
		t.Errorf("file.download set to %d", got)
	}
	confirms := 0
	for _, s := range tt.Texts() {
		if s == tx.SettingsLevelConfirm() {
			confirms++
		}
	}
	if confirms != 1 {
		t.Errorf("the input method offers Confirm: %q", tt.Texts())
	}
	// secret.request comes first, under Input and transfer.
	if err := tt.Click(tx.SettingsLevelDisabled()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := m.Settings.Permissions[1].Level; got != 1 {
		t.Errorf("secret.request not turned off: %d", got)
	}
}

// TestGrantRevoke takes a grant out at once and has the app forget it.
func TestGrantRevoke(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := settingsGroupModel(t, "en", now, setPermissions)
		m.Settings.Permissions = nil // the grants in the window
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.SettingsGrantRevokeFor("10.0.3.12", "ph-atlas-2")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := Action{Kind: DoRevokeGrant, Session: "ph-atlas-2", Method: "tunnel.open", Name: "10.0.3.12"}
	if !slices.Equal(got, []Action{want}) || len(m.Settings.Grants) != 1 || m.Settings.Grants[0].Key != "staging.atlas.dev" {
		t.Errorf("actions %v, grants %v", got, m.Settings.Grants)
	}
	m.Settings.Grants = nil
	tt.Frame()
	if !tt.HasText(tx.SettingsGrantsEmpty()) {
		t.Error("no grants not said")
	}
}

// TestPortLists adds a port to the ignored ones, refuses what is not a
// port, and takes ports out of both lists.
func TestPortLists(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return settingsGroupModel(t, "en", now, setPorts) })
	tt.Frame()
	add := func(s string) {
		t.Helper()
		if err := tt.Click(tx.SettingsPortAdd()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Type(s)
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
	}
	add("70000")
	if !tt.HasText(tx.SettingsPortInvalid()) || !slices.Equal(m.Settings.IgnoredPorts, []int{4000, 9229}) {
		t.Fatalf("70000: %v %q", m.Settings.IgnoredPorts, tt.Texts())
	}
	m.Settings.portInput = ""
	add("8080")
	if tt.HasText(tx.SettingsPortInvalid()) || !slices.Equal(m.Settings.IgnoredPorts, []int{4000, 8080, 9229}) {
		t.Fatalf("8080: %v", m.Settings.IgnoredPorts)
	}
	for _, p := range []int{4000, 8787} {
		if err := tt.Click(tx.SettingsPortRemove(p)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if !slices.Equal(m.Settings.IgnoredPorts, []int{8080, 9229}) || !slices.Equal(m.Settings.MutedPorts, []int{5173}) {
		t.Errorf("after removing: %v %v", m.Settings.IgnoredPorts, m.Settings.MutedPorts)
	}
}

// TestSecretsGroup lists the server's secrets as the group opens, deletes
// one on its button, and says when there is no server.
func TestSecretsGroup(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := settingsGroupModel(t, "en", now, setGeneral)
		m.Settings.Secrets = Secrets{}
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.SettingsSecrets()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoSecretsLoad}}) || m.Settings.Secrets.State != SecretsLoading || !tt.HasText(tx.SettingsSecretsLoading()) {
		t.Fatalf("opening: %v %v", got, m.Settings.Secrets.State)
	}
	got = nil
	m.Settings.Secrets = settingsGroupModel(t, "en", time.Now(), setSecrets).Settings.Secrets
	tt.Frame()
	if err := tt.Click(tx.SettingsSecretDeleteFor("STAGING_DB_URL")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := Action{Kind: DoSecretDelete, Session: "ph-atlas-2", Name: "STAGING_DB_URL"}
	if !slices.Equal(got, []Action{want}) || m.Settings.Secrets.Deleting != "ph-atlas-2/STAGING_DB_URL" {
		t.Fatalf("deleting: %v %q", got, m.Settings.Secrets.Deleting)
	}
	// One at a time.
	if err := tt.Click(tx.SettingsSecretDeleteFor("OPENAI_API_KEY")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 {
		t.Errorf("a second delete while one runs: %v", got)
	}
	m.Settings.Secrets = Secrets{State: SecretsReady}
	tt.Frame()
	if !tt.HasText(tx.SettingsSecretsEmpty()) {
		t.Error("no secrets not said")
	}
	m.Host.State = ConnDisconnected
	tt.Frame()
	if !tt.HasText(tx.SettingsSecretsOffline()) || tt.HasText(tx.SetupRecheck()) {
		t.Errorf("offline: %q", tt.Texts())
	}
}

func TestSecretTimes(t *testing.T) {
	tx := locales.In("en")
	base := time.Date(2026, 11, 3, 14, 20, 0, 0, time.Local)
	for _, tc := range []struct {
		left time.Duration
		want string
	}{
		{-time.Minute, "expired"},
		{30 * time.Second, "1 minute"},
		{40 * time.Minute, "40 minutes"},
		{23 * time.Hour, "23 hours"},
		{47 * time.Hour, "47 hours"},
		{6 * 24 * time.Hour, "6 days"},
	} {
		got := secretTimes(tx, "en", SavedSecret{Created: base.Add(-time.Hour), Expires: base.Add(tc.left)}, base)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%v: %q", tc.left, got)
		}
	}
}

func TestRetryTimeline(t *testing.T) {
	for _, tc := range []struct {
		max  int
		want []int
	}{
		{5, []int{1, 2, 4, 5, 5}},
		{30, []int{1, 2, 4, 8, 16, 30, 30}},
		{300, []int{1, 2, 4, 8, 16, 32, 64, 128, 256, 300, 300}},
	} {
		if got := retryDelays(tc.max); !slices.Equal(got, tc.want) {
			t.Errorf("%d: %v", tc.max, got)
		}
	}
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return settingsGroupModel(t, "en", now, setGeneral) })
	tt.Frame()
	m.Settings.GiveUp = len(GiveUps) - 1
	tt.Frame()
	if !tt.HasText(tx.SettingsRetryForever()) {
		t.Error("never giving up not said")
	}
	m.Settings.AutoReconnect = false
	tt.Frame()
	if !tt.HasText(tx.SettingsRetryOff()) || tt.HasText("16s") {
		t.Errorf("off: %q", tt.Texts())
	}
}

// TestAboutEntry checks the helper's version at the right of the status
// bar (§11.2): a button opening About, which checks for a newer build of
// the dev channel each time it opens, however it opens, and not again
// while it stays open. A build without the channel never asks.
func TestAboutEntry(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	checks := func() int {
		n := 0
		for _, a := range got {
			if a.Kind == DoCheckUpdate {
				n++
			}
		}
		return n
	}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Update = Update{State: UpdateCurrent}
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	if n := checks(); n != 0 {
		t.Fatalf("%d checks before About opened", n)
	}
	if err := tt.Click("helper 0.3.0 · " + tx.StatusAbout()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.Page != PageSettings || m.Settings.Group != setAbout {
		t.Fatalf("page %v, group %d after a click on the helper's version", m.Page, m.Settings.Group)
	}
	if n := checks(); n != 1 {
		t.Errorf("%d checks as About opened, want 1", n)
	}
	// Another group, and back to About from the navigation.
	if err := tt.Click(tx.SettingsGeneral()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.SettingsAbout()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if n := checks(); n != 2 {
		t.Errorf("%d checks after About opened again, want 2", n)
	}
	// Back to the sessions; the settings open again on About.
	if err := tt.Click(tx.SettingsBack()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Page != PageMain {
		t.Fatalf("page %v after Back", m.Page)
	}
	if err := tt.Click(tx.SidebarSettings()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if n := checks(); n != 3 {
		t.Errorf("%d checks after the settings opened on About, want 3", n)
	}

	// Without the dev channel, or where it cannot install, nothing checks.
	for _, state := range []UpdateState{UpdateOff, UpdateBlocked} {
		got = nil
		m.Page, m.Update = PageMain, Update{State: state}
		tt.Frame()
		if err := tt.Click("helper 0.3.0 · " + tx.StatusAbout()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if m.Page != PageSettings || m.Settings.Group != setAbout {
			t.Fatalf("state %v: page %v, group %d", state, m.Page, m.Settings.Group)
		}
		if n := checks(); n != 0 {
			t.Errorf("state %v: %d checks as About opened", state, n)
		}
	}

	// A helper not ready shows no version, and so no entry.
	m.Page, m.Helper = PageMain, Helper{State: HelperDeploying, Version: "0.3.0", Arch: "arm64", Progress: .5}
	tt.Frame()
	if err := tt.Click("helper 0.3.0 · " + tx.StatusAbout()); err == nil {
		t.Error("the version of a helper being deployed opens About")
	}
}

// TestSettingsButtons checks the buttons that only ask the app: the test
// notification, deploying the helper again, closing the window.
func TestSettingsButtons(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := settingsGroupModel(t, "en", now, setNotifications)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.SettingsNotifyTest()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	m.Settings.Group = setAbout
	tt.Frame()
	if err := tt.Click(tx.AboutRedeploy()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.AboutLicenseShow() + " · " + tx.AboutLicenseFonts()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.AboutLicenseHide()) {
		t.Error("the fonts' license does not show")
	}
	m.Closing = true
	tt.Frame()
	tt.Frame()
	if err := tt.Click(tx.CloseWindowQuit()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := []Action{{Kind: DoTestNotification}, {Kind: DoRedeployHelper}, {Kind: DoCloseWindow}}
	if !slices.Equal(got, want) || m.Closing {
		t.Errorf("actions %v, closing %v", got, m.Closing)
	}
	// Offline, deploying again is not offered.
	got = nil
	m.Host.State = ConnDisconnected
	tt.Frame()
	_ = tt.Click(tx.AboutRedeploy())
	tt.Frame()
	if len(got) != 0 || !tt.HasText(tx.AboutHelperOffline()) {
		t.Errorf("offline: %v", got)
	}
}
