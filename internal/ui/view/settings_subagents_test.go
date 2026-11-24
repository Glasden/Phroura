package view

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// subagentsFixture is the developer's sub-agents: Codex's default faster,
// two presets of their own, a hand-written one, what Claude Code may pick.
func subagentsFixture(l lang) Subagents {
	return Subagents{
		Presets: []Preset{
			{Name: proto.DefaultSpawnPreset, Kind: AgentCodex, Mode: proto.SpawnModeTUI, Tier: "fast", Effort: "high"},
			{Name: "review", Kind: AgentCodex, Mode: proto.SpawnModeExec, Model: "gpt-6-astra", Effort: "xhigh", Permission: "read-only",
				Description: l.s("独立复核刚写完的改动，只读", "Reviews a finished change independently, read-only"), Level: "auto", Split: "skip"},
			{Name: "impl", Kind: AgentCodex, Mode: proto.SpawnModeExec, Model: "gpt-6.1-sol", Effort: "high", Tier: "fast",
				Description: l.s("写边界清晰的后端代码", "Writes well-bounded backend code")},
			{Name: "nightly", Kind: AgentCodex, Mode: proto.SpawnModeExec, Disabled: true,
				Command:     `codex exec --profile nightly -o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`,
				Description: l.s("夜间批处理，走单独的配置", "Night batches, on a profile of their own")},
			{Name: "fable", Kind: AgentClaude, Mode: proto.SpawnModeExec, Model: "fable", Effort: "max",
				Description: l.s("需要长上下文的调研", "Research that wants a long context")},
		},
		Visibility: map[string][]string{AgentClaude: {"codex/impl", "codex/review", "codex/gone"}},
		HideFooter: map[string]bool{AgentCodex: true},
		MaxRunning: 4,
		AutoClose:  15 * time.Minute,
	}
}

// subagentsModel is the Sub-agents group as on the developer's machine.
func subagentsModel(t testing.TB, l lang, now time.Time) *Model {
	m := settingsGroupModel(t, l, now, setSubagents)
	m.Settings.Subagents = subagentsFixture(l)
	m.Settings.AutoSplit = AutoSplitGrid
	return m
}

// presetsModel is the server's Presets group on the same machine (ADR-0105).
func presetsModel(t testing.TB, l lang, now time.Time) *Model {
	m := subagentsModel(t, l, now)
	m.Settings.Group = setPresets
	return m
}

// editing opens the preset kind/name on m.
func editing(t testing.TB, m *Model, kind, name string) {
	t.Helper()
	s := &m.Settings
	for _, r := range ResolvePresets(s.Agents, s.Subagents) {
		if r.Kind == kind && r.Name == name {
			r := r
			s.SubagentsPage.Edit = openPreset(&r)
			return
		}
	}
	t.Fatalf("no preset %s/%s", kind, name)
}

var subagentScreens = []screen{
	// This computer's part (ADR-0105): the main switch, its counts going where
	// they are set, and what spawning does.
	{name: "settings-subagents", w: 1440, h: 1100,
		model: subagentsModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsSubMaster(), tx.SettingsSubStatCount(9, 10), tx.SettingsSubStatPresets(), tx.SettingsSubStatLevel(),
				tx.SettingsSubDispatch(), tx.SettingsSubHideFooter("Codex"), tx.SettingsSubMaxRunning(), tx.SettingsSubCommonSystem()}
		}},
	// The server's presets by agent, and who sees which (ADR-0105).
	{name: "settings-presets", w: 1440, h: 1500,
		model: presetsModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsPresets(), tx.SettingsSubPresets(), "review", tx.SettingsSubNew(), tx.SettingsSubVisibility(),
				tx.SettingsSubVisPreset(), tx.SettingsSubVisSome(), tx.SettingsSubVisAll(), tx.SettingsSubVisStaleFor("Claude Code", 1)}
		}},
	{name: "settings-presets-edit", w: 1440, h: 1700,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := presetsModel(t, l, now)
			editing(t, m, AgentCodex, "review")
			m.Host.State = ConnConnected
			m.AgentModels = map[string]AgentModelCatalog{AgentCodex: {Loaded: true, Models: codexCatalog()}}
			d := &m.Settings.SubagentsPage.Edit.Entry
			d.System = l.s("只读审查，发现问题按严重度排序。\n不要修改文件。", "Review read-only and rank findings by severity.\nDo not change any file.")
			d.Args = "--yolo"
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsBackTo(tx.SettingsPresets()), tx.SettingsSubDescription(), tx.SettingsSubModel(), "GPT-6-Astra", tx.SettingsSubModelsCodex(), tx.SettingsSubTier(), tx.SettingsSubSystem(), tx.SettingsSubFinal(),
				tx.SettingsSubWarnDangerous("--yolo"), tx.SettingsSubSave(), tx.SettingsSubCopy(), tx.SettingsSubDelete()}
		}},
	// A new one, wrong as typed, and the narrowest window.
	{name: "settings-presets-new", w: 960, h: 1500,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := presetsModel(t, l, now)
			m.Settings.SubagentsPage.Edit = &presetEdit{Entry: Preset{Name: "bad name", Kind: AgentCodex, Mode: proto.SpawnModeExec}}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsSubNewTitle("Codex"), tx.SettingsSubName(), tx.SettingsSubMode(), tx.SettingsSubProblemName()}
		}},
	// What the cards were told to always allow (ADR-0066), at the end of the
	// permissions (ADR-0105).
	{name: "settings-permissions-places", w: 1440, h: 2600,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := subagentsModel(t, l, now)
			m.Settings.Group = setPermissions
			m.Settings.Subagents.Places = subagentPlaces()
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsSubPlaces(), tx.SettingsSubPlacesScope(), tx.SettingsSubPlacesNote(), "devbox", "gpu-box",
				"/home/dev/billing", "/home/dev/scratch", tx.SettingsSubPlaceRepo(), tx.SettingsSubPlaceDir(), tx.SettingsSubPlaceRemove()}
		}},
	{name: "settings-subagents-off", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := subagentsModel(t, l, now)
			m.Settings.Subagents.Off = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsSubOffNote1(), tx.SettingsSubOffNote2(), tx.SettingsSubOffBadge()}
		}},
}

// subagentPlaces are places the cards were told to always allow: two on one
// server, a repository and a folder outside any, and one on another.
func subagentPlaces() []SpawnPlace {
	return []SpawnPlace{
		{Host: "devbox", Repo: "/home/dev/billing/.git"},
		{Host: "devbox", Dir: "/home/dev/scratch"},
		{Host: "gpu-box", Repo: "/srv/models.git"},
	}
}

// TestSubagentPlaces: each place shows with its server, and Remove forgets it
// alone; none left is none (ADR-0066).
func TestSubagentPlaces(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := subagentsModel(t, "en", now)
		m.Settings.Group = setPermissions
		m.Settings.Subagents.Places = subagentPlaces()
		return m
	})
	tt.Frame()
	for _, s := range []string{"devbox", "gpu-box", "/home/dev/billing", "/home/dev/scratch", "/srv/models.git"} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	if err := tt.Click(tx.SettingsSubPlaceRemoveFor("/home/dev/scratch", "devbox")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := []SpawnPlace{{Host: "devbox", Repo: "/home/dev/billing/.git"}, {Host: "gpu-box", Repo: "/srv/models.git"}}
	if got := m.Settings.Subagents.Places; !slices.Equal(got, want) {
		t.Fatalf("after removing the folder: %v", got)
	}
	for _, p := range want {
		if err := tt.Click(tx.SettingsSubPlaceRemoveFor(p.Path(), p.Host)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if m.Settings.Subagents.Places != nil || !tt.HasText(tx.SettingsSubPlacesEmpty()) {
		t.Fatalf("after removing all: %#v, %q", m.Settings.Subagents.Places, tt.Texts())
	}
}

// TestSpawnPlacePath: a repository shows by its main working tree, a bare one
// and a folder as they are.
func TestSpawnPlacePath(t *testing.T) {
	for p, want := range map[SpawnPlace]string{
		{Repo: "/home/dev/billing/.git"}: "/home/dev/billing",
		{Repo: "/srv/models.git"}:        "/srv/models.git",
		{Repo: "/.git"}:                  "/.git",
		{Dir: "/home/dev/scratch"}:       "/home/dev/scratch",
	} {
		if got := p.Path(); got != want {
			t.Errorf("%+v: %q, want %q", p, got, want)
		}
	}
}

// runTall is run in a window with room for the whole group.
func runTall(t *testing.T, build func(now time.Time) *Model) (*ui.Tester, *Model) {
	t.Helper()
	var m *Model
	tt := uitest.New(t, en, 1440, 3200, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			m = build(c.Now())
		}
		Window(c, m)
	})
	return tt, m
}

// resolved is the preset as compiled.
func resolved(t *testing.T, s Subagents, kind, name string) ResolvedPreset {
	t.Helper()
	for _, r := range ResolvePresets(DefaultAgents(), s) {
		if r.Kind == kind && r.Name == name {
			return r
		}
	}
	t.Fatalf("no preset %s/%s", kind, name)
	return ResolvedPreset{}
}

// TestSubagentPageOpensAtTop: what is further down does not scroll the page to
// itself as it opens.
func TestSubagentPageOpensAtTop(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := run(t, func(now time.Time) *Model { return subagentsModel(t, "en", now) })
	tt.Frame()
	tt.Frame()
	r, ok := tt.Find(tx.SettingsSubMasterNote())
	if !ok || r.Y < 0 || r.Y > 300 {
		t.Errorf("the main switch is at %+v %v: the page moved as it opened", r, ok)
	}
}

// TestSubagentMaster turns the feature off and on: the settings under it stay,
// and say that they do not apply.
func TestSubagentMaster(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model { return subagentsModel(t, "en", now) })
	tt.Frame()
	if tt.HasText(tx.SettingsSubOffBadge()) || tt.HasText(tx.SettingsSubOffNote1()) {
		t.Fatal("says it is off while on")
	}
	if !tt.HasText(tx.SettingsSubStatCount(9, 10)) || !tt.HasText(tx.SettingsLevelConfirm()) {
		t.Errorf("no counts: %q", tt.Texts())
	}
	if err := tt.Click(tx.SettingsSubMasterLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !m.Settings.Subagents.Off || !tt.HasText(tx.SettingsSubOffBadge()) || !tt.HasText(tx.SettingsSubOffNote1()) {
		t.Fatalf("after switching off: %v %q", m.Settings.Subagents.Off, tt.Texts())
	}
	if !tt.HasText(tx.SettingsSubDispatch()) {
		t.Error("the settings under the switch went with it")
	}
	want := subagentsFixture("en")
	want.Off = true
	if !m.Settings.Subagents.Equal(want) {
		t.Errorf("switching off changed the settings: %+v", m.Settings.Subagents)
	}
	if err := tt.Click(tx.SettingsSubMasterLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.Settings.Subagents.Off || tt.HasText(tx.SettingsSubOffBadge()) {
		t.Error("does not switch back on")
	}
}

// TestSubagentStatsGo: the presets' and the level's cells go where they are
// set (ADR-0105); the limit is set on this page.
func TestSubagentStatsGo(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		label, value string
		group        int
	}{
		{tx.SettingsSubStatPresets(), tx.SettingsSubStatCount(9, 10), setPresets},
		{tx.SettingsSubStatLevel(), tx.SettingsLevelConfirm(), setPermissions},
	} {
		tt, m := runTall(t, func(now time.Time) *Model { return subagentsModel(t, "en", now) })
		tt.Frame()
		if err := tt.Click(tc.label + " · " + tc.value); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if m.Settings.Group != tc.group {
			t.Errorf("%s went to group %d, want %d", tc.label, m.Settings.Group, tc.group)
		}
	}
}

// On by default, the switch says so, and off is what it stores (ADR-0019).
func TestSubagentCloseEndedTabs(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model { return subagentsModel(t, "en", now) })
	tt.Frame()
	if !tt.HasText(tx.SettingsSubCloseEndedTabsNote()) || m.Settings.Subagents.KeepEndedTabs {
		t.Fatalf("keep %v, %q", m.Settings.Subagents.KeepEndedTabs, tt.Texts())
	}
	// The row's title has the switch's name too, and comes first.
	for i := 0; !tt.Focused(tx.SettingsSubCloseEndedTabs()); i++ {
		if i > 200 {
			t.Fatal("the switch cannot be reached")
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	for _, keep := range []bool{true, false} {
		tt.Key(0, ui.KeySpace)
		tt.Frame()
		tt.Frame()
		if m.Settings.Subagents.KeepEndedTabs != keep {
			t.Errorf("after the switch: keep %v, want %v", m.Settings.Subagents.KeepEndedTabs, keep)
		}
	}
}

// TestPresetSwitch keeps a built-in preset's switch in an entry only while it
// needs one, and saves a built-in draft that changes nothing as no entry.
func TestPresetSwitch(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := settingsGroupModel(t, "en", now, setPresets)
		return m
	})
	tt.Frame()
	name := tx.SettingsSubEnableFor("Claude Code", proto.SpawnExecPreset)
	if err := tt.Click(name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	sub := &m.Settings.Subagents
	if len(sub.Presets) != 1 || !sub.Presets[0].Disabled || sub.Presets[0].Name != proto.SpawnExecPreset {
		t.Fatalf("after switching off: %+v", sub.Presets)
	}
	if r := resolved(t, *sub, AgentClaude, proto.SpawnExecPreset); !r.Disabled || r.Command == "" {
		t.Errorf("resolved %+v", r)
	}
	if err := tt.Click(name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if len(sub.Presets) != 0 {
		t.Errorf("after switching on: %+v", sub.Presets)
	}
}

// TestPresetEditing opens a preset, shows the command as the fields change,
// leaves the settings alone until Save, and on Cancel.
func TestPresetEditing(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model { return presetsModel(t, "en", now) })
	tt.Frame()
	if err := tt.Click(tx.SettingsSubEditFor("Codex", "impl")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	e := m.Settings.SubagentsPage.Edit
	if e == nil || e.Original != "codex/impl" || e.Builtin {
		t.Fatalf("edit %+v", e)
	}
	e.Entry.Model = "gpt-6-sol"
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "-m gpt-6-sol") {
		t.Errorf("the final command does not follow: %q", tt.Texts())
	}
	if resolved(t, m.Settings.Subagents, AgentCodex, "impl").Entry.Model != "gpt-6.1-sol" {
		t.Error("a draft reached the settings")
	}
	if err := tt.Click(tx.DialogCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Settings.SubagentsPage.Edit != nil || resolved(t, m.Settings.Subagents, AgentCodex, "impl").Entry.Model != "gpt-6.1-sol" {
		t.Error("Cancel kept the draft")
	}

	if err := tt.Click(tx.SettingsSubEditFor("Codex", "impl")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	m.Settings.SubagentsPage.Edit.Entry.Model = "gpt-6-sol"
	tt.Frame()
	if err := tt.Click(tx.SettingsSubSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Settings.SubagentsPage.Edit != nil || resolved(t, m.Settings.Subagents, AgentCodex, "impl").Entry.Model != "gpt-6-sol" {
		t.Error("Save did not take the draft")
	}
}

// TestPresetPage opens a preset's editor in the list's place by its row or its
// chevron (ADR-0105), and the title's way back, Save and Cancel go back to the
// list: the click comes in the middle of the row's frame, and the row is gone
// by its end.
func TestPresetPage(t *testing.T) {
	tx := locales.In("en")
	row := func(tt *ui.Tester, name string) {
		t.Helper()
		if err := tt.Click(tx.SettingsSubEditFor("Codex", name)); err != nil {
			t.Fatal(err)
		}
	}
	// The chevron has the row's label and comes after its switch.
	chevron := func(tt *ui.Tester, name string) {
		t.Helper()
		r, ok := tt.Find(tx.SettingsSubEnableFor("Codex", name))
		if !ok {
			t.Fatalf("no switch for %s: %q", name, tt.Texts())
		}
		tt.ClickAt(r.X+r.W+theme.Space(3)+8, r.Y+r.H/2)
	}
	back := tx.SettingsBackTo(tx.SettingsPresets())
	for how, click := range map[string]func(*ui.Tester, string){"row": row, "chevron": chevron} {
		// A built-in preset, one of the user's, one written by hand.
		for _, name := range []string{proto.DefaultSpawnPreset, "impl", "nightly"} {
			t.Run(how+"/"+name, func(t *testing.T) {
				tt, m := runTall(t, func(now time.Time) *Model { return presetsModel(t, "en", now) })
				tt.Frame()
				click(tt, name)
				tt.Frame()
				e := m.Settings.SubagentsPage.Edit
				if e == nil || e.Original != "codex/"+name {
					t.Fatalf("after opening: %+v", e)
				}
				if !tt.HasText(tx.SettingsSubSave()) || tt.HasText(tx.SettingsSubVisibility()) {
					t.Fatalf("not the editor alone: %q", tt.Texts())
				}
				if err := tt.Click(back); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if m.Settings.SubagentsPage.Edit != nil || tt.HasText(tx.SettingsSubSave()) || !tt.HasText(tx.SettingsSubVisibility()) {
					t.Errorf("back left %+v: %q", m.Settings.SubagentsPage.Edit, tt.Texts())
				}
				click(tt, name)
				tt.Frame()
				if e := m.Settings.SubagentsPage.Edit; e == nil || e.Original != "codex/"+name {
					t.Errorf("does not open again: %+v", e)
				}
			})
		}
	}
}

// TestPresetDraftWrong keeps Save from a draft with an error, and says why.
func TestPresetDraftWrong(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := presetsModel(t, "en", now)
		editing(t, m, AgentCodex, "impl")
		m.Settings.SubagentsPage.Edit.Entry.Name = "bad name"
		return m
	})
	tt.Frame()
	if !tt.HasText(tx.SettingsSubProblemName()) {
		t.Fatalf("no error: %q", tt.Texts())
	}
	_ = tt.Click(tx.SettingsSubSave())
	tt.Frame()
	if m.Settings.SubagentsPage.Edit == nil || slices.ContainsFunc(m.Settings.Subagents.Presets, func(p Preset) bool { return p.Name == "bad name" }) {
		t.Error("saved a draft with an error")
	}
}

// TestPresetRename takes what agents are shown along, and says skills need it.
func TestPresetRename(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := presetsModel(t, "en", now)
		editing(t, m, AgentCodex, "review")
		m.Settings.SubagentsPage.Edit.Entry.Name = "audit"
		m.Settings.Subagents.VisibilityKept = map[string][]string{AgentCodex: {"codex/impl", "codex/review"}}
		return m
	})
	tt.Frame()
	if !tt.HasText(tx.SettingsSubRenameNote()) {
		t.Fatalf("no note: %q", tt.Texts())
	}
	if err := tt.Click(tx.SettingsSubSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got := m.Settings.Subagents.Visibility[AgentClaude]
	if !slices.Contains(got, "codex/audit") || slices.Contains(got, "codex/review") {
		t.Errorf("visibility %v", got)
	}
	if got := m.Settings.Subagents.VisibilityKept[AgentCodex]; !slices.Equal(got, []string{"codex/audit", "codex/impl"}) {
		t.Errorf("set aside %v", got)
	}
}

// TestPresetDelete asks first, and takes what agents are shown along.
func TestPresetDelete(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := presetsModel(t, "en", now)
		editing(t, m, AgentCodex, "review")
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.SettingsSubDelete()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !slices.ContainsFunc(m.Settings.Subagents.Presets, func(p Preset) bool { return p.Name == "review" }) {
		t.Fatal("deleted without asking")
	}
	if !tt.HasText(tx.SettingsSubDeleteBody()) {
		t.Fatalf("no dialog: %q", tt.Texts())
	}
	m.Settings.SubagentsPage.Edit.askDelete = false
	m.Settings.Subagents.VisibilityKept = map[string][]string{AgentCodex: {"codex/review"}, proto.AgentPi: {"codex/impl", "codex/review"}}
	m.Settings.Subagents.remove("codex/review")
	got := m.Settings.Subagents.Visibility[AgentClaude]
	if slices.Contains(got, "codex/review") || !slices.Contains(got, "codex/impl") {
		t.Errorf("visibility %v", got)
	}
	// What is set aside is never empty: switching back to it starts with none.
	if kept := m.Settings.Subagents.VisibilityKept; len(kept) != 1 || !slices.Equal(kept[proto.AgentPi], []string{"codex/impl"}) {
		t.Errorf("set aside %v", kept)
	}
}

// TestPresetRestore takes a built-in preset back to its default, its switch too.
func TestPresetRestore(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := presetsModel(t, "en", now)
		editing(t, m, AgentCodex, proto.DefaultSpawnPreset)
		return m
	})
	tt.Frame()
	if !tt.HasText(tx.SettingsSubModified()) {
		t.Errorf("not marked modified: %q", tt.Texts())
	}
	if err := tt.Click(tx.SettingsSubRestore()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if slices.ContainsFunc(m.Settings.Subagents.Presets, func(p Preset) bool { return p.Name == proto.DefaultSpawnPreset }) {
		t.Errorf("still an entry: %+v", m.Settings.Subagents.Presets)
	}
}

// TestNewPreset makes one, of its heading's kind, not overwriting a name.
func TestNewPreset(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model { return presetsModel(t, "en", now) })
	tt.Frame()
	if err := tt.Click(tx.SettingsSubNewTitle("Codex")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	e := m.Settings.SubagentsPage.Edit
	if e == nil || e.Entry.Kind != AgentCodex || e.Entry.Mode != proto.SpawnModeExec || e.Entry.Name != "preset" || e.Original != "" {
		t.Fatalf("new %+v", e)
	}
	if tt.HasText(tx.SettingsSubNew()) || tt.HasText(tx.SettingsSubDelete()) {
		t.Errorf("offers what a new preset has no use for: %q", tt.Texts())
	}
	e.Entry.Description = "x"
	tt.Frame()
	if err := tt.Click(tx.SettingsSubSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.ContainsFunc(m.Settings.Subagents.Presets, func(p Preset) bool { return p.Kind == AgentCodex && p.Name == "preset" && p.Description == "x" }) {
		t.Errorf("presets %+v", m.Settings.Subagents.Presets)
	}
	if got := freePresetName(&m.Settings, AgentCodex, "preset"); got != "preset-2" {
		t.Errorf("next name %q", got)
	}
}

// TestPresetCopy starts a new preset from a built-in one, switched on, its
// fields kept.
func TestPresetCopy(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := presetsModel(t, "en", now)
		editing(t, m, AgentCodex, "nightly")
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.SettingsSubCopy()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	e := m.Settings.SubagentsPage.Edit
	if e == nil || e.Original != "" || e.Entry.Name != "nightly-copy" || e.Entry.Disabled || e.Entry.Command == "" {
		t.Fatalf("copy %+v", e)
	}
}

// TestPresetRaw shows a hand-written preset's command and turns it structured
// only on confirmation.
func TestPresetRaw(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := presetsModel(t, "en", now)
		editing(t, m, AgentCodex, "nightly")
		return m
	})
	tt.Frame()
	if !tt.HasText(tx.SettingsSubRawNote()) || tt.HasText(tx.SettingsSubModel()) {
		t.Fatalf("raw fields: %q", tt.Texts())
	}
	if err := tt.Click(tx.SettingsSubMakeStructured()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	e := m.Settings.SubagentsPage.Edit
	if e.Entry.Command == "" {
		t.Fatal("cleared without asking")
	}
	if !tt.HasText(tx.SettingsSubMakeStructuredBody()) {
		t.Fatalf("no dialog: %q", tt.Texts())
	}
}

// TestVisibility chooses what an agent sees in the table (ADR-0105), and
// cleans up what is gone.
func TestVisibility(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model { return presetsModel(t, "en", now) })
	tt.Frame()
	sub := &m.Settings.Subagents
	page := &m.Settings.SubagentsPage
	if !tt.HasText(tx.SettingsSubVisStaleFor("Claude Code", 1)) {
		t.Fatalf("no stale entry: %q", tt.Texts())
	}
	if err := tt.Click(tx.SettingsSubVisClean()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := sub.Visibility[AgentClaude]; !slices.Equal(got, []string{"codex/impl", "codex/review"}) {
		t.Fatalf("after cleaning %v", got)
	}
	// A box is the caller's and the preset's.
	cell := tx.SettingsSubVisCell("Claude Code", "impl")
	if err := tt.Click(cell); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if got := sub.Visibility[AgentClaude]; !slices.Equal(got, []string{"codex/review"}) {
		t.Errorf("after leaving one out %v", got)
	}
	if err := tt.Click(cell); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if got := sub.Visibility[AgentClaude]; !slices.Equal(got, []string{"codex/impl", "codex/review"}) {
		t.Errorf("after choosing it again %v", got)
	}
	// The column's choice, as its select sets it.
	if !tt.HasText(tx.SettingsSubVisFor("Claude Code")) && !tt.HasText(tx.SettingsSubVisSome()) {
		t.Errorf("no choice heading Claude Code's column: %q", tt.Texts())
	}
	page.visMode(AgentClaude).v = 0
	tt.Frame()
	tt.Frame()
	if _, some := sub.Visibility[AgentClaude]; some {
		t.Errorf("all presets kept a list: %v", sub.Visibility)
	}
	if got := sub.VisibilityKept[AgentClaude]; !slices.Equal(got, []string{"codex/impl", "codex/review"}) {
		t.Errorf("seeing all set aside %v", got)
	}
	page.visMode(AgentClaude).v = 1
	tt.Frame()
	tt.Frame()
	if got := sub.Visibility[AgentClaude]; !slices.Equal(got, []string{"codex/impl", "codex/review"}) {
		t.Errorf("switching back brought %v", got)
	}
	if _, kept := sub.VisibilityKept[AgentClaude]; kept {
		t.Errorf("still set aside: %v", sub.VisibilityKept)
	}
	// An agent that never chose starts with nothing chosen for it, and seeing
	// all again sets nothing aside.
	page.visMode(AgentCodex).v = 1
	tt.Frame()
	tt.Frame()
	if got, some := sub.Visibility[AgentCodex]; !some || got == nil || len(got) != 0 {
		t.Errorf("only those chosen starts with %v %v", got, some)
	}
	page.visMode(AgentCodex).v = 0
	tt.Frame()
	tt.Frame()
	if _, some := sub.Visibility[AgentCodex]; some || sub.VisibilityKept[AgentCodex] != nil {
		t.Errorf("an empty choice set aside: %v %v", sub.Visibility, sub.VisibilityKept)
	}
	if got := sub.Visibility[AgentClaude]; !slices.Equal(got, []string{"codex/impl", "codex/review"}) {
		t.Errorf("another agent's column changed Claude Code's: %v", got)
	}
}

// TestDispatchSettings sets what goes for every child.
func TestDispatchSettings(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model { return subagentsModel(t, "en", now) })
	tt.Frame()
	sub := &m.Settings.Subagents
	if !tt.HasText(tx.SettingsSubHideFooter("Claude Code")) || !tt.HasText(tx.SettingsSubHideFooterBlank()) || !tt.HasText(tx.SettingsSubHideFooterRemoved()) {
		t.Errorf("no footer rows: %q", tt.Texts())
	}
	// What a click writes: the row's name comes first in the texts, so a click
	// by name hits it, not the switch.
	page := &m.Settings.SubagentsPage
	page.flag("footer/" + AgentClaude).v = true
	tt.Frame()
	if !sub.HideFooter[AgentClaude] || !sub.HideFooter[AgentCodex] {
		t.Errorf("hide footer %v", sub.HideFooter)
	}
	page.flag("footer/" + AgentCodex).v = false
	tt.Frame()
	if sub.HideFooter[AgentCodex] {
		t.Errorf("hide footer %v", sub.HideFooter)
	}
	// Eight is the default, written as none.
	m.Settings.SubagentsPage.maxRunning.v = 8
	tt.Frame()
	if sub.MaxRunning != 0 {
		t.Errorf("max running %d", sub.MaxRunning)
	}
	m.Settings.SubagentsPage.maxRunning.v = 3
	tt.Frame()
	if sub.MaxRunning != 3 {
		t.Errorf("max running %d", sub.MaxRunning)
	}
}

// TestSpawnSettingsMoved: what moved is on its page and not on the others;
// spawning's level is a permission like the others (ADR-0105).
func TestSpawnSettingsMoved(t *testing.T) {
	tx := locales.In("en")
	tt, _ := runTall(t, func(now time.Time) *Model { return settingsGroupModel(t, "en", now, setGeneral) })
	tt.Frame()
	if tt.HasText(tx.SettingsAutoSplit()) {
		t.Error("auto split on General")
	}
	if err := tt.Click(tx.SettingsPermissions()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("agent.spawn") || tt.HasText("agent.presets") {
		t.Errorf("spawning's level not on Permissions, or presets' there: %q", tt.Texts())
	}
	if err := tt.Click(tx.SettingsSubagents()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.SettingsAutoSplit()) || tt.HasText(tx.SettingsPermSpawnNote()) || tt.HasText(tx.SettingsLevelAuto()) {
		t.Errorf("Sub-agents: %q", tt.Texts())
	}
}

// TestAgentPageLinksToSubagents: where a command is the base of the default
// preset, the Agents group says so and goes there.
func TestAgentPageLinksToSubagents(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := settingsGroupModel(t, "en", now, setAgents)
		m.Settings.AgentOpen = AgentClaude
		return m
	})
	tt.Frame()
	uitest.Save(t, tt, "settings-agents-tall")
	if !tt.HasText(tx.SettingsAgentsBaseNote()) {
		t.Fatalf("no note: %q", tt.Texts())
	}
	// The group in the list comes first; the note's button is the last of the name.
	r, ok := tt.Find(tx.SettingsAgentsBaseNote())
	if !ok {
		t.Fatal("no place for the note")
	}
	tt.ClickAt(r.X+r.W+60, r.Y+r.H/2)
	tt.Frame()
	if m.Settings.Group != setPresets {
		t.Errorf("group %d after the note's button", m.Settings.Group)
	}
}

// TestHookStateLinksToAgents: a tui preset whose agent has no hooks on this
// server says so, and takes the user to the agent's page.
func TestHookStateLinksToAgents(t *testing.T) {
	tx := locales.In("en")
	tt, m := runTall(t, func(now time.Time) *Model {
		m := presetsModel(t, "en", now)
		m.Setup.Agent.State = SetupPending
		m.Setup.Agent.Targets = []SetupTarget{{Directory: "/home/dev/.codex", SetupFile: SetupFile{Agent: AgentCodex, SetupItem: SetupItem{State: SetupUntrusted}}}}
		return m
	})
	tt.Frame()
	label := tx.SetupDirApprove()
	if !tt.HasText(label) {
		t.Fatalf("no state: %q", tt.Texts())
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Settings.Group != setAgents || m.Settings.AgentOpen != AgentCodex {
		t.Errorf("group %d agent %q", m.Settings.Group, m.Settings.AgentOpen)
	}
}

// A system prompt is what runs, so that open its card shows all of it, however long,
// where a task may stop at its limit.
func TestSpawnSystemOpensWhole(t *testing.T) {
	long := strings.Repeat("rule\n", CopyPreviewRunes/5) + "the last line"
	p := spawnSystemOf(long)
	if !p.cut || !strings.Contains(p.open, "the last line") || strings.Contains(p.collapsed, "the last line") {
		t.Fatalf("cut %v; open has the end: %v", p.cut, strings.Contains(p.open, "the last line"))
	}
	if p.count != utf8.RuneCountInString(long) || p.rest != 0 {
		t.Fatalf("count %d, rest %d", p.count, p.rest)
	}
	if short := spawnSystemOf("one line"); short.cut || short.open != "one line" {
		t.Fatalf("short prompt: %+v", short)
	}
}

// Where a preset was read from goes with its renames and not with its copies, and
// is no change of its own: a built-in one saved as it was leaves no entry.
func TestPresetOriginFollowsTheRename(t *testing.T) {
	const from = "codex/a"
	s := Subagents{Presets: []Preset{{Name: "a", Kind: "codex", Mode: "exec", Model: "m", Origin: from}}}
	renamed := Preset{Name: "b", Kind: "codex", Mode: "exec", Model: "m", Origin: from}
	s.save(&presetEdit{Entry: renamed, Original: from})
	if len(s.Presets) != 1 || s.Presets[0].Name != "b" || s.Presets[0].Origin != from {
		t.Fatalf("after the rename: %+v", s.Presets)
	}
	copied := renamed
	copied.Name = "c"
	s.save(&presetEdit{Entry: copied})
	if len(s.Presets) != 2 || s.Presets[1].Origin != "" {
		t.Fatalf("the copy took its origin: %+v", s.Presets)
	}
	if presetChanged(Preset{Name: "exec", Kind: "codex", Mode: "exec", Origin: "codex/exec"}) {
		t.Fatal("an origin counts as a change")
	}
	builtin := Subagents{Presets: []Preset{{Name: "exec", Kind: "codex", Mode: "exec", Model: "m", Origin: "codex/exec"}}}
	builtin.save(&presetEdit{Entry: Preset{Name: "exec", Kind: "codex", Mode: "exec", Origin: "codex/exec"}, Original: "codex/exec", Builtin: true})
	if len(builtin.Presets) != 0 {
		t.Fatalf("a built-in as it was kept an entry: %+v", builtin.Presets)
	}
}

// TestAgyPresetForm: agy has no tiers to choose, and its system prompt goes
// in the first message (ADR-0065).
func TestAgyPresetForm(t *testing.T) {
	tx := locales.In("en")
	tt, _ := runTall(t, func(now time.Time) *Model {
		m := presetsModel(t, "en", now)
		editing(t, m, proto.AgentAgy, "default")
		return m
	})
	tt.Frame()
	if tt.HasText(tx.SettingsSubTier()) || !tt.HasText(tx.SettingsSubSystemInPrompt()) || tt.HasText(tx.SettingsSubSystemKeeps()) {
		t.Fatal("agy's form shows a tier or the wrong system note")
	}
	if presetKinds(ResolvePresets(nil, Subagents{}))[0] != proto.AgentClaude {
		t.Fatal("presets' headings no longer follow the agents' order")
	}
}
