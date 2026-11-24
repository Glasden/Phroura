package view

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// subagentsPage is the Sub-agents group's state on the page (§11.5), not
// saved.
type subagentsPage struct {
	// KindTab is the presets' tab shown, an index of presetKinds; CallerTab
	// the visibility's, an index of Settings.Agents.
	KindTab, CallerTab int
	// Edit is the preset open under its row, or a new one under the list;
	// nil for none.
	Edit *presetEdit

	visMode, maxRunning bound[int]
	flags               map[string]*bound[bool]
}

// presetEdit is a preset being edited: a draft, which only Save takes into
// the settings (§11.5).
type presetEdit struct {
	Entry Preset
	// Original is its kind/name in the settings, "" for a new one.
	Original string
	// Builtin: Original is a built-in preset's, whose name and mode stay.
	Builtin bool

	mode, tier, level       bound[int]
	modelPick               bound[string]
	askDelete, askStructure bool
	// modelCustom shows the model as a text field instead of the dropdown,
	// after its Custom choice (ADR-0073).
	modelCustom bool
	// followModel is the model the effort and the tier were last checked
	// against, once followSeen (presetModelFollow).
	followModel string
	followSeen  bool
}

// bound is a control's value at an address that stays from frame to frame,
// for a setting with no such field of its own: mygo's input writes through
// the pointer of the frame before, so a local would lose it.
type bound[T comparable] struct{ v, was T }

// sync reports a change the user made since the last frame; otherwise the
// control takes cur.
func (b *bound[T]) sync(cur T) bool {
	if b.v != b.was {
		b.was = b.v
		return true
	}
	b.v, b.was = cur, cur
	return false
}

func (p *subagentsPage) flag(key string) *bound[bool] {
	if p.flags == nil {
		p.flags = map[string]*bound[bool]{}
	}
	b := p.flags[key]
	if b == nil {
		b = &bound[bool]{}
		p.flags[key] = b
	}
	return b
}

// The choices of the editor's Segmented controls, by their stored values.
var (
	presetModes  = []string{proto.SpawnModeTUI, proto.SpawnModeExec}
	presetLevels = []string{"", "auto", "confirm"}
)

// subagentSettings is the Sub-agents group (§11.5, ADR-0018): the main
// switch, the presets, who sees which, and what spawning does.
func subagentSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	groupTitle(c, t, tx.SettingsSubagents())
	rs := ResolvePresets(s.Agents, s.Subagents)
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		subagentMaster(c, t, s, rs)
		ui.Column(c).Gap(theme.Space(3)).Children(func() { presetSection(c, t, m, rs) })
		ui.Column(c).Gap(theme.Space(3)).Children(func() { visibilitySection(c, t, s, rs) })
		ui.Column(c).Gap(theme.Space(3)).Children(func() { dispatchSection(c, t, s) })
		ui.Column(c).Gap(theme.Space(3)).Children(func() { placesSection(c, t, s) })
	})
}

// placesSection is "Always allowed folders" (ADR-0066): where sub-agents start
// without a card for their folder, as the cards were told, each with its
// server and a button forgetting it.
func placesSection(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	sub := &s.Subagents
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		sectionTitle(c, t, tx.SettingsSubPlaces(), tx.SettingsSubPlacesScope(), nil)
		para(c, tx.SettingsSubPlacesNote(), t.Type.Small, t.Color.TextMuted)
	})
	if len(sub.Places) == 0 {
		ui.Row(c).Padding(theme.Space(3.5), theme.Space(4)).Gap(theme.Space(2.5)).AlignItems(ui.Center).
			Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Children(func() {
			icon(c, icons.ShieldCheck, t.Icon.Small, t.Color.TextMuted)
			para(c, tx.SettingsSubPlacesEmpty(), t.Type.Small, t.Color.TextMuted)
		})
		return
	}
	settingsList(c, t, func() {
		for i, p := range sub.Places {
			placeRow(c.Key(p), t, sub, p, i == 0)
		}
	})
}

// placeRow is one always allowed place: its server, where it is and what that
// covers, then Remove. The host and the path are shown as untrusted text: the
// settings file is the user's to edit, and a repository's path came from the
// server.
func placeRow(c *ui.Context, t *theme.Tokens, sub *Subagents, p SpawnPlace, first bool) {
	tx := locales.In(c.Locale())
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	host, where := textsafe.Line(p.Host, 64), textsafe.MiddlePath(p.Path(), 72)
	covers := tx.SettingsSubPlaceDir()
	if p.Repo != "" {
		covers = tx.SettingsSubPlaceRepo()
	}
	ui.Row(c).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(4)).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(2.5)).AlignItems(ui.Baseline).Children(func() {
			mono(c, t, host, t.Type.Label, t.Color.Text).Shrink(0)
			text(c, "·", t.Type.Label, t.Color.TextMuted)
			mono(c, t, where, t.Type.Label, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			text(c, covers, t.Type.Caption, t.Color.TextMuted).Shrink(0)
		})
		if widget.Button(c, widget.Secondary, tx.SettingsSubPlaceRemove(), widget.Compact()).Shrink(0).
			Label(tx.SettingsSubPlaceRemoveFor(where, host)).Clicked() {
			sub.forgetPlace(p)
		}
	})
}

// forgetPlace takes p out of the places; none left is none, as when the file
// had none (ADR-0066).
func (s *Subagents) forgetPlace(p SpawnPlace) {
	s.Places = slices.DeleteFunc(slices.Clone(s.Places), func(x SpawnPlace) bool { return x == p })
	if len(s.Places) == 0 {
		s.Places = nil
	}
}

// spawnPermission is agent.spawn's level, nil where the app offers none.
func spawnPermission(s *Settings) *Permission {
	i := slices.IndexFunc(s.Permissions, func(p Permission) bool { return p.Method == proto.MethodAgentSpawn })
	if i < 0 {
		return nil
	}
	return &s.Permissions[i]
}

// levelName says a method's level in words, as the Permissions group does.
func levelName(tx locales.Messages, level int) string {
	switch level {
	case LevelAuto:
		return tx.SettingsLevelAuto()
	case LevelDisabled:
		return tx.SettingsLevelDisabled()
	}
	return tx.SettingsLevelConfirm()
}

// subagentMaster is the page's signature: the main switch and, on, what
// holds now; off, what that means.
func subagentMaster(c *ui.Context, t *theme.Tokens, s *Settings, rs []ResolvedPreset) {
	tx := locales.In(c.Locale())
	sub := &s.Subagents
	on := s.SubagentsPage.flag("master")
	if on.sync(!sub.Off) {
		sub.Off = !on.v
	}
	settingsList(c, t, func() {
		ui.Row(c).Padding(theme.Space(4)).Gap(theme.Space(6)).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).Children(func() {
				text(c, tx.SettingsSubMaster(), t.Type.Heading, t.Color.Text)
				para(c, tx.SettingsSubMasterNote(), t.Type.Small, t.Color.TextMuted)
			})
			widget.Switch(c, &on.v, "").Label(tx.SettingsSubMasterLabel())
		})
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		if sub.Off {
			ui.Column(c).Padding(theme.Space(3.5), theme.Space(4)).Gap(theme.Space(2)).Background(t.Card.Params).Children(func() {
				para(c, tx.SettingsSubOffNote1(), t.Type.Small, t.Color.TextSecondary)
				para(c, tx.SettingsSubOffNote2(), t.Type.Small, t.Color.TextMuted)
			})
			return
		}
		inUse := 0
		for i := range rs {
			if rs[i].Usable() && !rs[i].Disabled {
				inUse++
			}
		}
		level := tx.SettingsLevelConfirm()
		if p := spawnPermission(s); p != nil {
			level = levelName(tx, p.Level)
		}
		ui.Row(c).Children(func() {
			subagentStat(c, t, tx.SettingsSubStatCount(inUse, len(rs)), tx.SettingsSubStatPresets(), true)
			subagentStat(c, t, strconv.Itoa(cmp.Or(sub.MaxRunning, proto.MaxSpawnRunning)), tx.SettingsSubStatRunning(), false)
			subagentStat(c, t, level, tx.SettingsSubStatLevel(), false)
		})
	})
}

// subagentStat is a cell of the main switch's line: a value over what it
// counts. The cells share the line equally, whatever their text.
func subagentStat(c *ui.Context, t *theme.Tokens, value, label string, first bool) {
	if !first {
		ui.Box(c).Width(1).Shrink(0).Background(t.Color.Hairline)
	}
	ui.Column(c).Width(0).Grow(1).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(.5)).Children(func() {
		text(c, value, t.Type.Title, t.Color.Text).FontFeatures(t.Type.Tabular...)
		text(c, label, t.Type.Caption, t.Color.TextMuted)
	})
}

// subagentHeading heads a section: its title, where it applies (scope), a
// warning while the main switch is off, and what it is for.
func subagentHeading(c *ui.Context, t *theme.Tokens, sub *Subagents, title, scope, note string) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		var right func()
		if sub.Off {
			right = func() {
				ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(0).Children(func() {
					dot(c, 6, t.Color.Warning)
					text(c, tx.SettingsSubOffBadge(), t.Type.Caption, t.Color.TextSecondary)
				})
			}
		}
		sectionTitle(c, t, title, scope, right)
		if note != "" {
			para(c, note, t.Type.Small, t.Color.TextMuted)
		}
	})
}

// presetKinds are the kinds with a preset: the known agents in their order,
// then others in the order of rs.
func presetKinds(rs []ResolvedPreset) []string {
	var out []string
	for _, info := range agentInfos {
		if slices.ContainsFunc(rs, func(r ResolvedPreset) bool { return r.Kind == info.Kind }) {
			out = append(out, info.Kind)
		}
	}
	for i := range rs {
		if !slices.Contains(out, rs[i].Kind) {
			out = append(out, rs[i].Kind)
		}
	}
	return out
}

// kindTabBar is a TabBar of agents, in the frame the Agents group's has.
func kindTabBar(c *ui.Context, t *theme.Tokens, selected *int, kinds []string) {
	tabs := make([]widget.Tab, len(kinds))
	for i, k := range kinds {
		info := AgentInfoOf(k)
		tabs[i] = widget.Tab{Icon: info.Icon, Title: info.Name}
	}
	*selected = max(0, min(*selected, len(kinds)-1))
	ui.Row(c).Children(func() {
		ui.Row(c).Shrink(1).MinWidth(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Children(func() {
			widget.TabStripWith(c, selected, tabs, widget.TabStripOptions{InPage: true})
		})
	})
}

// presetSection is the Presets section: a tab for each kind, its presets,
// each opening under its row, and a new one.
func presetSection(c *ui.Context, t *theme.Tokens, m *Model, rs []ResolvedPreset) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	page := &s.SubagentsPage
	subagentHeading(c, t, &s.Subagents, tx.SettingsSubPresets(), serverScope(tx, s), tx.SettingsSubPresetsNote())
	kinds := presetKinds(rs)
	if len(kinds) == 0 {
		return
	}
	kindTabBar(c, t, &page.KindTab, kinds)
	kind := kinds[page.KindTab]
	settingsList(c, t, func() {
		first := true
		for i := range rs {
			if rs[i].Kind != kind {
				continue
			}
			presetRow(c.Key(presetKey(rs[i].Entry)), t, m, &rs[i], first)
			first = false
		}
		if e := page.Edit; e != nil && e.Original == "" && e.Entry.Kind == kind {
			ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
			presetEditor(c.Key("new"), t, m, e)
		}
	})
	if e := page.Edit; e == nil || e.Original != "" {
		ui.Row(c).Children(func() {
			if widget.Button(c, widget.Secondary, tx.SettingsSubNew(), widget.Icon(icons.Plus)).Shrink(0).Clicked() {
				page.Edit = newPresetEdit(s, kind)
			}
		})
	}
}

// newPresetEdit starts a new preset of kind, in headless mode where the
// agent has one, its name free among the kind's.
func newPresetEdit(s *Settings, kind string) *presetEdit {
	mode := proto.SpawnModeTUI
	if tmpl := AgentInfoOf(kind).Spawn; tmpl != nil && tmpl.ExecProgram != "" {
		mode = proto.SpawnModeExec
	}
	return &presetEdit{Entry: Preset{Name: freePresetName(s, kind, "preset"), Kind: kind, Mode: mode}}
}

// freePresetName is base, or base with a number, whichever no preset of
// kind has yet.
func freePresetName(s *Settings, kind, base string) string {
	rs := ResolvePresets(s.Agents, s.Subagents)
	taken := func(name string) bool {
		return slices.ContainsFunc(rs, func(r ResolvedPreset) bool { return r.Kind == kind && r.Name == name })
	}
	name := base
	for i := 2; taken(name); i++ {
		name = base + "-" + strconv.Itoa(i)
	}
	return name
}

// presetRow is a preset in the list: what agents see of it and what it runs,
// its switch, and the editor under it while open.
func presetRow(c *ui.Context, t *theme.Tokens, m *Model, r *ResolvedPreset, first bool) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	page := &s.SubagentsPage
	key := presetKey(r.Entry)
	open := page.Edit != nil && page.Edit.Original == key
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	toggle := func() {
		if open {
			page.Edit = nil
		} else {
			page.Edit = openPreset(r)
		}
	}
	name := textsafe.Line(r.Name, 64)
	ui.Row(c).Padding(theme.Space(1.5), theme.Space(3), theme.Space(1.5), theme.Space(1.5)).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c).Column().AlignItems(ui.Stretch).Grow(1).Shrink(1).MinWidth(0).Radius(t.Radius.Md).
			Padding(theme.Space(2), theme.Space(2.5)).Gap(theme.Space(.75)).Label(tx.SettingsSubEditFor(name))
		if b.Hovered() {
			b.Background(t.Color.StateHover)
		}
		b.Children(func() { presetRowText(c, t, r, name) })
		if b.Clicked() {
			toggle()
		}
		if label, ok := presetHookState(tx, m, r); ok {
			hook := ui.ButtonBase(c).Shrink(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Radius(t.Radius.Md).
				Padding(theme.Space(1), theme.Space(1.5)).Label(label)
			if hook.Hovered() {
				hook.Background(t.Color.StateHover)
			}
			hook.Children(func() {
				dot(c, 6, t.Color.Warning)
				text(c, label, t.Type.Caption, t.Color.TextSecondary)
			})
			if hook.Clicked() {
				m.openAgentTab(r.Kind)
			}
		}
		on := page.flag("preset/" + key)
		if on.sync(!r.Disabled) {
			s.Subagents.setPresetDisabled(*r, !on.v)
		}
		widget.Switch(c, &on.v, "").Label(tx.SettingsSubEnableFor(name))
		chevron := icons.ChevronDown
		if open {
			chevron = icons.ChevronUp
		}
		if widget.IconButton(c, chevron, tx.SettingsSubEditFor(name)).Shrink(0).Clicked() {
			toggle()
		}
	})
	// A click above may have just closed it, in this same frame.
	if e := page.Edit; open && e != nil {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		presetEditor(c.Key("edit"), t, m, e)
	}
}

// presetRowText is a preset row's three lines.
func presetRowText(c *ui.Context, t *theme.Tokens, r *ResolvedPreset, name string) {
	tx := locales.In(c.Locale())
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Wrap().Children(func() {
		if !r.Usable() {
			dot(c, 7, t.Color.Danger)
		}
		mono(c, t, name, t.Type.Label, t.Color.Text).FontWeight(theme.Semibold).Shrink(1).MinWidth(0)
		mode := tx.SettingsSubModeExec()
		if r.Mode == proto.SpawnModeTUI {
			mode = tx.SettingsSubModeTUI()
		}
		chipText(c, t, t.Chip.Builtin, mode)
		switch {
		case r.Builtin && presetChanged(r.Entry):
			chipText(c, t, t.Chip.Builtin, tx.SettingsSubModified())
		case r.Raw:
			chipText(c, t, t.Chip.Builtin, tx.SettingsSubRaw())
		case r.Builtin:
			chipText(c, t, t.Chip.Builtin, tx.SettingsSubBuiltin())
		}
	})
	wrong := slices.IndexFunc(r.Problems, func(p PresetProblem) bool { return !p.Code.Warning() })
	switch {
	case wrong >= 0:
		para(c, presetProblemText(tx, r.Problems[wrong]), t.Type.Small, t.Color.Danger)
	case r.Description != "":
		para(c, r.Description, t.Type.Small, t.Color.TextSecondary)
	default:
		para(c, tx.SettingsSubNoDescription(), t.Type.Small, t.Color.TextMuted)
	}
	mono(c, t, presetSummary(tx, r), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
}

// presetSummary is the row's third line: what a preset sets, or its command
// where it is written by hand.
func presetSummary(tx locales.Messages, r *ResolvedPreset) string {
	e := r.Entry
	if r.Raw {
		return textsafe.Line(e.Command, 200)
	}
	parts := slices.DeleteFunc([]string{e.Model, e.Effort, e.Tier, e.Permission, e.Args}, func(s string) bool { return s == "" })
	if len(parts) == 0 {
		return tx.SettingsSubFollowConfig()
	}
	return textsafe.Line(strings.Join(parts, " · "), 200)
}

// presetHookState says why a tui preset's child would give no signals on
// this server: its kind's hooks are not on there (§11.4). Offline, or
// before the check, it says nothing.
func presetHookState(tx locales.Messages, m *Model, r *ResolvedPreset) (string, bool) {
	if r.Mode != proto.SpawnModeTUI || m.Host.State != ConnConnected {
		return "", false
	}
	g := agentSetupOf(m.Setup.Agent, r.Kind)
	switch g.State {
	case SetupPending, SetupUntrusted, SetupSkipped, SetupConflict, SetupFailed:
		return agentStateLabel(tx, g.State, g.Updates), true
	}
	return "", false
}

// openAgentTab shows the Agents group on kind's tab.
func (m *Model) openAgentTab(kind string) {
	m.openGroup(setAgents)
	if i := slices.IndexFunc(m.Settings.Agents, func(a Agent) bool { return a.Kind == kind }); i >= 0 {
		m.Settings.AgentTab = i
	}
}

// presetChanged reports whether an overlay of a built-in preset changes
// more than its switch.
func presetChanged(e Preset) bool {
	e.Disabled, e.Origin = false, ""
	return e != Preset{Name: e.Name, Kind: e.Kind, Mode: e.Mode}
}

// setPresetDisabled keeps a preset's switch: on a built-in one without an
// entry that takes one, which goes again when it says nothing more.
func (s *Subagents) setPresetDisabled(r ResolvedPreset, off bool) {
	key := presetKey(r.Entry)
	i := slices.IndexFunc(s.Presets, func(p Preset) bool { return presetKey(p) == key })
	switch {
	case i < 0 && off:
		s.Presets = append(s.Presets, Preset{Name: r.Name, Kind: r.Kind, Mode: r.Mode, Disabled: true})
	case i < 0:
	case !off && r.Builtin && !presetChanged(s.Presets[i]):
		s.Presets = slices.Delete(s.Presets, i, i+1)
	default:
		s.Presets[i].Disabled = off
	}
}

// openPreset starts editing r.
func openPreset(r *ResolvedPreset) *presetEdit {
	e := r.Entry
	e.Mode = r.Mode
	return &presetEdit{Entry: e, Original: presetKey(r.Entry), Builtin: r.Builtin}
}

// save takes a draft into the settings: renamed, what agents are shown of it
// follows; on a built-in preset, a draft that changes nothing leaves no entry.
func (s *Subagents) save(e *presetEdit) {
	entry := e.Entry
	entry.Base, entry.Args = strings.TrimSpace(entry.Base), strings.TrimSpace(entry.Args)
	key := presetKey(entry)
	i := slices.IndexFunc(s.Presets, func(p Preset) bool { return e.Original != "" && presetKey(p) == e.Original })
	// A copy of a preset is a new one, and what it came from stays with the original.
	entry.Origin = ""
	if i >= 0 {
		entry.Disabled, entry.Origin = s.Presets[i].Disabled, s.Presets[i].Origin
	}
	if e.Original != "" && key != e.Original {
		for _, rules := range []map[string][]string{s.Visibility, s.VisibilityKept} {
			for caller, list := range rules {
				if j := slices.Index(list, e.Original); j >= 0 {
					list = slices.Clone(list)
					list[j] = key
					slices.Sort(list)
					rules[caller] = slices.Compact(list)
				}
			}
		}
	}
	switch {
	case e.Builtin && !presetChanged(entry) && !entry.Disabled:
		if i >= 0 {
			s.Presets = slices.Delete(s.Presets, i, i+1)
		}
	case i >= 0:
		s.Presets[i] = entry
	default:
		s.Presets = append(s.Presets, entry)
	}
}

// remove deletes a preset's entry, and what agents are shown of it.
func (s *Subagents) remove(key string) {
	s.Presets = slices.DeleteFunc(s.Presets, func(p Preset) bool { return presetKey(p) == key })
	for caller, list := range s.Visibility {
		if slices.Contains(list, key) {
			s.Visibility[caller] = slices.DeleteFunc(slices.Clone(list), func(k string) bool { return k == key })
		}
	}
	for caller, list := range s.VisibilityKept {
		if slices.Contains(list, key) {
			if list = slices.DeleteFunc(slices.Clone(list), func(k string) bool { return k == key }); len(list) > 0 {
				s.VisibilityKept[caller] = list
			} else {
				delete(s.VisibilityKept, caller)
			}
		}
	}
}

// presetEditor is a preset's draft (§11.5), checked and compiled in each
// frame as the fields change: Save takes it when nothing is wrong with it.
func presetEditor(c *ui.Context, t *theme.Tokens, m *Model, e *presetEdit) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	d := &e.Entry
	r := CheckPreset(s.Agents, s.Subagents, *d, e.Original)
	wide, column := presetEditorWidth(c, t, m)
	pad := theme.Space(4)
	ui.Column(c).Background(t.Card.Params).Padding(pad).Gap(pad).Children(func() {
		if !e.Builtin {
			presetIdentity(c, t, e, wide, column)
		}
		if r.Raw {
			presetRawFields(c, t, e)
		} else {
			presetFields(c, t, m, e, wide, column)
		}
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		presetFinal(c, t, &r)
		for _, p := range r.Problems {
			col, mark := t.Color.Warning, icons.TriangleAlert
			if !p.Code.Warning() {
				col, mark = t.Color.Danger, icons.CircleX
			}
			notice(c, t, mark, col, presetProblemText(tx, p))
		}
		if e.Original != "" && !e.Builtin && presetKey(*d) != e.Original {
			para(c, tx.SettingsSubRenameNote(), t.Type.Small, t.Color.TextSecondary)
		}
		presetButtons(c, t, m, e, &r)
	})
	presetDialogs(c, m, e)
}

// presetEditorWidth is whether the editor has room for two columns, and how
// wide each is then: the page's width in this window, by settingsPage's
// layout.
func presetEditorWidth(c *ui.Context, t *theme.Tokens, m *Model) (bool, float32) {
	l := t.Layout
	nav := l.Sidebar.Default
	if m.Panes.Left > 0 {
		nav = max(l.Sidebar.Min, min(m.Panes.Left, l.Sidebar.Max))
	}
	w, _ := c.Size()
	room := min(w-nav-l.Gap-2*theme.Space(9), 880)
	return room >= 720, (room - 2*theme.Space(4) - theme.Space(6)) / 2
}

// presetColumns lays out left and right side by side where wide, equally,
// or one after the other.
func presetColumns(c *ui.Context, wide bool, column float32, left, right func()) {
	gap := theme.Space(4)
	if !wide {
		left()
		right()
		return
	}
	ui.Row(c).Gap(theme.Space(6)).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Width(column).Shrink(1).MinWidth(0).Gap(gap).Children(left)
		ui.Column(c).Width(column).Shrink(1).MinWidth(0).Gap(gap).Children(right)
	})
}

// plainField is a one-line field in the interface's font.
func plainField(c *ui.Context, t *theme.Tokens, v *string, label string) ui.Element {
	var in ui.Element
	ui.Row(c).Height(t.Height.Field).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
		Padding(0, theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
		in = ui.TextInputBase(c, v).Grow(1).Shrink(1).MinWidth(0).FontSize(t.Type.Small.Size).Label(label)
	})
	return in
}

// monoArea is a field of several lines in the monospace font, at least rows
// high.
func monoArea(c *ui.Context, t *theme.Tokens, v *string, label string, rows float32) {
	ui.Column(c).MinHeight(rows*t.Height.Field).Radius(t.Radius.Md).Background(t.Color.Raised).
		Border(1, t.Color.Border).Padding(theme.Space(2), theme.Space(2.5)).Children(func() {
		ui.TextAreaBase(c, v).Grow(1).Font(t.Font.Mono).FontSize(t.Type.Small.Size).Label(label)
	})
}

// presetIdentity is what a preset of the user's has more: its name and mode.
func presetIdentity(c *ui.Context, t *theme.Tokens, e *presetEdit, wide bool, column float32) {
	tx := locales.In(c.Locale())
	d := &e.Entry
	presetColumns(c, wide, column, func() {
		field(c, t, tx.SettingsSubName(), "", nil, func() {
			commandField(c, t, &d.Name, tx.SettingsSubName(), "")
		})
	}, func() {
		field(c, t, tx.SettingsSubMode(), "", nil, func() {
			if e.mode.sync(max(0, slices.Index(presetModes, d.Mode))) {
				d.Mode = presetModes[e.mode.v]
			}
			widget.Segmented(c, &e.mode.v, []string{tx.SettingsSubModeTUI(), tx.SettingsSubModeExec()}).
				AlignSelf(ui.Start).Label(tx.SettingsSubMode())
		})
	})
}

// followOptions are a dropdown's choices: following the configuration, the
// template's, and the one set when it is none of them.
func followOptions(tx locales.Messages, values []string, current string) []widget.Option[string] {
	out := []widget.Option[string]{{Value: "", Label: tx.SettingsSubFollow()}}
	for _, v := range values {
		out = append(out, widget.Option[string]{Value: v, Label: v})
	}
	if current != "" && !slices.Contains(values, current) {
		out = append(out, widget.Option[string]{Value: current, Label: textsafe.Line(current, 32)})
	}
	return out
}

// presetFields are a structured preset's fields.
func presetFields(c *ui.Context, t *theme.Tokens, m *Model, e *presetEdit, wide bool, column float32) {
	tx := locales.In(c.Locale())
	d := &e.Entry
	tmpl := AgentInfoOf(d.Kind).Spawn
	if tmpl == nil {
		tmpl = &SpawnTemplate{}
	}
	askPresetModels(m, d.Kind)
	models, fromServer := presetModelList(m, d.Kind, tmpl)
	field(c, t, tx.SettingsSubDescription(), tx.SettingsSubDescriptionNote(), nil, func() {
		plainField(c, t, &d.Description, tx.SettingsSubDescription())
	})
	// The tier's column comes after the model's, which may change the model.
	var tiers []string
	presetColumns(c, wide, column, func() {
		field(c, t, tx.SettingsSubModel(), "", nil, func() { presetModelField(c, t, m, e, tmpl, models, fromServer) })
		efforts, def := presetEfforts(models, d.Model, tmpl)
		tiers = presetTiers(models, d.Model, tmpl)
		presetModelFollow(e, efforts, tiers)
		field(c, t, tx.SettingsSubEffort(), "", nil, func() {
			widget.Select(c, &d.Effort, presetEffortOptions(tx, efforts, def, d.Effort)).AlignSelf(ui.Start).MinWidth(180).Label(tx.SettingsSubEffort())
		})
		field(c, t, tx.SettingsSubPermission(), tx.SettingsSubPermissionNote(), nil, func() {
			widget.Select(c, &d.Permission, followOptions(tx, tmpl.Permissions, d.Permission)).AlignSelf(ui.Start).MinWidth(180).Label(tx.SettingsSubPermission())
		})
	}, func() {
		// A harness without tiers (agy) has nothing to choose; a tier kept
		// from elsewhere still shows, and as the preset's problem.
		if len(tiers) > 0 || d.Tier != "" {
			field(c, t, tx.SettingsSubTier(), presetTierNote(tx, tmpl), nil, func() {
				values, labels := presetTierChoices(tx, tiers, d.Tier)
				if e.tier.sync(max(0, slices.Index(values, d.Tier))) {
					d.Tier = values[min(e.tier.v, len(values)-1)]
				}
				widget.Segmented(c, &e.tier.v, labels).AlignSelf(ui.Start).Label(tx.SettingsSubTier())
			})
		}
		field(c, t, tx.SettingsSubConfirm(), tx.SettingsSubConfirmNote(), nil, func() {
			if e.level.sync(max(0, slices.Index(presetLevels, d.Level))) {
				d.Level = presetLevels[e.level.v]
			}
			widget.Segmented(c, &e.level.v, []string{tx.SettingsSubConfirmFollow(), tx.SettingsLevelAuto(), tx.SettingsLevelConfirm()}).
				AlignSelf(ui.Start).Label(tx.SettingsSubConfirm())
		})
		field(c, t, tx.SettingsSubSplit(), "", nil, func() {
			widget.Select(c, &d.Split, []widget.Option[string]{
				{Value: "", Label: tx.SettingsSubSplitFollow()},
				{Value: "skip", Label: tx.SettingsSubSplitSkip()},
				{Value: "join", Label: tx.SettingsSubSplitJoin()},
			}).AlignSelf(ui.Start).MinWidth(180).Label(tx.SettingsSubSplit())
		})
	})
	systemNote := tx.SettingsSubSystemBoth()
	if spec, _ := proto.LookupAgent(d.Kind); spec.SpawnSystemInPrompt {
		systemNote = tx.SettingsSubSystemInPrompt()
	} else if tmpl.SystemKeepsFirst {
		systemNote = tx.SettingsSubSystemKeeps()
	}
	field(c, t, tx.SettingsSubSystem(), systemNote, nil, func() {
		monoArea(c, t, &d.System, tx.SettingsSubSystem(), 3)
	})
	baseNote, basePlaceholder := tx.SettingsSubBaseExec(), tmpl.ExecProgram
	if d.Mode == proto.SpawnModeTUI {
		baseNote, basePlaceholder = tx.SettingsSubBaseTUI(), AgentInfoOf(d.Kind).Command
	}
	field(c, t, tx.SettingsSubBase(), baseNote, nil, func() {
		commandField(c, t, &d.Base, tx.SettingsSubBase(), basePlaceholder)
	})
	field(c, t, tx.SettingsSubArgs(), tx.SettingsSubArgsNote(), nil, func() {
		commandField(c, t, &d.Args, tx.SettingsSubArgs(), "")
	})
}

// presetTierNote says what Fast, and Ultrafast where there is one, do for
// this agent, from its template.
func presetTierNote(tx locales.Messages, tmpl *SpawnTemplate) string {
	piece := cmp.Or(tmpl.TierFast.Flag, tmpl.TierFast.Setting)
	if piece == "" {
		return ""
	}
	if ultra := cmp.Or(tmpl.TierUltrafast.Flag, tmpl.TierUltrafast.Setting); ultra != "" {
		return tx.SettingsSubTierUltrafastNote(piece, ultra)
	}
	if len(tmpl.FastModels) > 0 {
		return tx.SettingsSubTierModels(piece, strings.Join(tmpl.FastModels, ", "))
	}
	return tx.SettingsSubTierNote(piece)
}

// presetRawFields are a hand-written preset's fields.
func presetRawFields(c *ui.Context, t *theme.Tokens, e *presetEdit) {
	tx := locales.In(c.Locale())
	d := &e.Entry
	field(c, t, tx.SettingsSubDescription(), tx.SettingsSubDescriptionNote(), nil, func() {
		plainField(c, t, &d.Description, tx.SettingsSubDescription())
	})
	field(c, t, tx.SettingsSubCommand(), "", nil, func() {
		commandField(c, t, &d.Command, tx.SettingsSubCommand(), "")
	})
	field(c, t, tx.SettingsSubResume(), "", nil, func() {
		commandField(c, t, &d.Resume, tx.SettingsSubResume(), "")
	})
	ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
		para(c, tx.SettingsSubRawNote(), t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
		if widget.Button(c, widget.Secondary, tx.SettingsSubMakeStructured(), widget.Compact()).Shrink(0).Clicked() {
			e.askStructure = true
		}
	})
}

// presetFinal is what the fields come to: the command a card will show, and
// when resuming, with its length against the limit.
func presetFinal(c *ui.Context, t *theme.Tokens, r *ResolvedPreset) {
	tx := locales.In(c.Locale())
	block := func(title, command string) {
		ui.Column(c).Gap(theme.Space(1)).Children(func() {
			text(c, title, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2)
			monoBlock(c, t, textsafe.Block(command, proto.MaxSpawnLineBytes), t.Color.Text)
		})
	}
	if r.Command != "" {
		block(tx.SettingsSubFinal(), r.Command)
	}
	if r.Resume != "" {
		block(tx.SettingsSubFinalResume(), r.Resume)
	}
	n := max(len(r.Command), len(r.Resume))
	col := t.Color.TextMuted
	if n > MaxPresetCommandBytes {
		col = t.Color.Danger
	}
	text(c, tx.SettingsSubBytes(n, MaxPresetCommandBytes), t.Type.Caption, col).FontFeatures(t.Type.Tabular...)
}

// presetButtons are the editor's: Save and Cancel on the left, what else
// can be done with it on the right.
func presetButtons(c *ui.Context, t *theme.Tokens, m *Model, e *presetEdit, r *ResolvedPreset) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	sub := &s.Subagents
	page := &s.SubagentsPage
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Wrap().Children(func() {
		if widget.Button(c, widget.Primary, tx.SettingsSubSave(), widget.Disabled(!r.Usable())).Shrink(0).Clicked() {
			sub.save(e)
			page.Edit = nil
			return
		}
		if widget.Button(c, widget.Ghost, tx.DialogCancel()).Shrink(0).Clicked() {
			page.Edit = nil
			return
		}
		grow(c)
		if e.Original == "" {
			return
		}
		if widget.Button(c, widget.Secondary, tx.SettingsSubCopy(), widget.Icon(icons.Copy)).Shrink(0).Clicked() {
			entry := e.Entry
			entry.Name, entry.Disabled = freePresetName(s, entry.Kind, entry.Name+"-copy"), false
			page.Edit = &presetEdit{Entry: entry}
			return
		}
		switch {
		case !e.Builtin:
			if widget.Button(c, widget.Danger, tx.SettingsSubDelete()).Shrink(0).Clicked() {
				e.askDelete = true
			}
		case slices.ContainsFunc(sub.Presets, func(p Preset) bool { return presetKey(p) == e.Original && presetChanged(p) }):
			if widget.Button(c, widget.Secondary, tx.SettingsSubRestore()).Shrink(0).Clicked() {
				sub.remove(e.Original)
				page.Edit = nil
			}
		}
	})
}

// presetDialogs are what the editor's buttons ask first. They stay built while
// closed, as a dialog closes with a transition.
func presetDialogs(c *ui.Context, m *Model, e *presetEdit) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	if widget.ConfirmDialog(c.Key("delete"), &e.askDelete, widget.Confirm{
		Title:  tx.SettingsSubDeleteTitle(textsafe.Line(e.Entry.Name, 64)),
		Body:   tx.SettingsSubDeleteBody(),
		Action: tx.SettingsSubDelete(),
		Danger: true,
	}) {
		s.Subagents.remove(e.Original)
		s.SubagentsPage.Edit = nil
	}
	if widget.ConfirmDialog(c.Key("structure"), &e.askStructure, widget.Confirm{
		Title:  tx.SettingsSubMakeStructured(),
		Body:   tx.SettingsSubMakeStructuredBody(),
		Action: tx.SettingsSubMakeStructured(),
		Danger: true,
	}) {
		e.Entry.Command, e.Entry.Resume = "", ""
	}
}

// presetProblemText says what is wrong with a preset, or what to watch for.
func presetProblemText(tx locales.Messages, p PresetProblem) string {
	switch p.Code {
	case ProblemName:
		return tx.SettingsSubProblemName()
	case ProblemNameTaken:
		return tx.SettingsSubProblemNameTaken()
	case ProblemKindUnsupported:
		return tx.SettingsSubProblemKind()
	case ProblemMode:
		return tx.SettingsSubProblemMode()
	case ProblemLine:
		return tx.SettingsSubProblemLine()
	case ProblemIDInArgs:
		return tx.SettingsSubProblemID("{id}")
	case ProblemSecondSettings:
		return tx.SettingsSubProblemSettings()
	case ProblemModel:
		return tx.SettingsSubProblemModel()
	case ProblemEffort:
		return tx.SettingsSubProblemEffort()
	case ProblemPermission:
		return tx.SettingsSubProblemPermission()
	case ProblemTier:
		return tx.SettingsSubProblemTier()
	case ProblemTooLong:
		return tx.SettingsSubProblemLong()
	case ProblemSystemTooLong:
		return tx.SettingsSubProblemSystemLong()
	case WarnHookBreaker:
		return tx.SettingsSubWarnHook(p.Arg)
	case WarnDangerous:
		return tx.SettingsSubWarnDangerous(p.Arg)
	case WarnNoRequiredBase:
		return tx.SettingsSubWarnBase(p.Arg)
	case WarnUpgradeModel:
		return tx.SettingsSubWarnUpgrade(p.Arg)
	case WarnFastIgnored:
		return tx.SettingsSubWarnFast()
	case WarnOverridesBuiltin:
		return tx.SettingsSubWarnBuiltin()
	case WarnRawUnchecked:
		return tx.SettingsSubWarnRaw()
	}
	return ""
}

// visibilitySection is "Who sees which presets": a tab for each agent that
// may call, and for each what it sees.
func visibilitySection(c *ui.Context, t *theme.Tokens, s *Settings, rs []ResolvedPreset) {
	tx := locales.In(c.Locale())
	sub := &s.Subagents
	page := &s.SubagentsPage
	subagentHeading(c, t, sub, tx.SettingsSubVisibility(), serverScope(tx, s), tx.SettingsSubVisibilityNote())
	if len(s.Agents) == 0 {
		return
	}
	callers := make([]string, len(s.Agents))
	for i, a := range s.Agents {
		callers[i] = a.Kind
	}
	kindTabBar(c, t, &page.CallerTab, callers)
	caller := callers[page.CallerTab]
	list, some := sub.Visibility[caller]
	current := 0
	if some {
		current = 1
	}
	if page.visMode.sync(current) {
		if page.visMode.v == 1 {
			// Back to only those chosen: what was chosen before comes back;
			// otherwise nothing is chosen for the user.
			restored := sub.VisibilityKept[caller]
			if restored == nil {
				restored = []string{}
			}
			if sub.Visibility == nil {
				sub.Visibility = map[string][]string{}
			}
			sub.Visibility[caller] = restored
			delete(sub.VisibilityKept, caller)
		} else {
			// Seeing all sets the choice aside, for switching back.
			if len(list) > 0 {
				if sub.VisibilityKept == nil {
					sub.VisibilityKept = map[string][]string{}
				}
				sub.VisibilityKept[caller] = list
			} else {
				delete(sub.VisibilityKept, caller)
			}
			delete(sub.Visibility, caller)
		}
		list, some = sub.Visibility[caller]
	}
	ui.Row(c).Children(func() {
		widget.Segmented(c, &page.visMode.v, []string{tx.SettingsSubVisAll(), tx.SettingsSubVisSome()}).
			Label(tx.SettingsSubVisFor(AgentInfoOf(caller).Name))
	})
	if !some {
		return
	}
	settingsList(c, t, func() {
		for ki, kind := range presetKinds(rs) {
			permissionHeading(c, t, AgentInfoOf(kind).Name, ki == 0)
			for i := range rs {
				if rs[i].Kind == kind {
					visibilityRow(c.Key(caller+"|"+presetKey(rs[i].Entry)), t, s, caller, &rs[i], list)
				}
			}
		}
	})
	stale := slices.DeleteFunc(slices.Clone(list), func(k string) bool {
		return slices.ContainsFunc(rs, func(r ResolvedPreset) bool { return presetKey(r.Entry) == k })
	})
	if len(list) == len(stale) {
		para(c, tx.SettingsSubVisNone(), t.Type.Small, t.Color.TextMuted)
	}
	if len(stale) > 0 {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			text(c, tx.SettingsSubVisStale(len(stale)), t.Type.Small, t.Color.TextMuted)
			if widget.Button(c, widget.Ghost, tx.SettingsSubVisClean(), widget.Compact()).Shrink(0).Clicked() {
				sub.Visibility[caller] = slices.DeleteFunc(slices.Clone(list), func(k string) bool { return slices.Contains(stale, k) })
			}
		})
	}
}

// visibilityRow is a preset in the list of what caller sees: the whole row
// is its switch.
func visibilityRow(c *ui.Context, t *theme.Tokens, s *Settings, caller string, r *ResolvedPreset, list []string) {
	tx := locales.In(c.Locale())
	sub := &s.Subagents
	key := presetKey(r.Entry)
	on := s.SubagentsPage.flag("visible/" + caller + "/" + key)
	if on.sync(slices.Contains(list, key)) {
		next := slices.DeleteFunc(slices.Clone(list), func(k string) bool { return k == key })
		if on.v {
			next = append(next, key)
			slices.Sort(next)
		}
		sub.Visibility[caller] = next
	}
	label := textsafe.Line(r.Name, 64)
	if r.Disabled {
		label = tx.SettingsSubVisOff(label)
	}
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	widget.Switch(c, &on.v, label).Padding(theme.Space(2.5), theme.Space(4))
}

// dispatchSection is "When spawning": what holds for every child.
func dispatchSection(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	sub := &s.Subagents
	page := &s.SubagentsPage
	subagentHeading(c, t, sub, tx.SettingsSubDispatch(), tx.SettingsEveryServer(), "")
	settingsList(c, t, func() {
		first := true
		if p := spawnPermission(s); p != nil {
			first = false
			settingsItem(c, t, true, tx.SettingsSubLevel(), tx.SettingsPermSpawnNote(), func() {
				widget.Segmented(c, &p.Level, []string{tx.SettingsLevelAuto(), tx.SettingsLevelConfirm(), tx.SettingsLevelDisabled()}).
					Label(tx.SettingsSubLevel())
			})
		}
		// With no device online the server starts auto presets (ADR-0097).
		unattended := page.flag("unattended")
		if unattended.sync(!sub.NoUnattended) {
			sub.NoUnattended = !unattended.v
		}
		settingsItem(c, t, first, tx.SettingsSubUnattended(), tx.SettingsSubUnattendedNote(), func() {
			widget.Switch(c, &unattended.v, "").Label(tx.SettingsSubUnattended())
		})
		first = false
		for _, a := range s.Agents {
			tmpl := AgentInfoOf(a.Kind).Spawn
			if tmpl == nil || tmpl.HideFooter == (SpawnPiece{}) {
				continue
			}
			note := tx.SettingsSubHideFooterRemoved()
			if tmpl.HideFooterBlank {
				note = tx.SettingsSubHideFooterBlank()
			}
			on := page.flag("footer/" + a.Kind)
			if on.sync(sub.HideFooter[a.Kind]) {
				if sub.HideFooter == nil {
					sub.HideFooter = map[string]bool{}
				}
				if on.v {
					sub.HideFooter[a.Kind] = true
				} else {
					delete(sub.HideFooter, a.Kind)
				}
			}
			settingsItem(c.Key(a.Kind), t, first, tx.SettingsSubHideFooter(a.Name), note, func() {
				widget.Switch(c, &on.v, "").Label(tx.SettingsSubHideFooter(a.Name))
			})
			first = false
		}
		settingsItem(c, t, first, tx.SettingsAutoSplit(), tx.SettingsAutoSplitNote(), func() {
			widget.Select(c, &s.AutoSplit, []widget.Option[AutoSplit]{
				{Value: AutoSplitOff, Label: tx.SettingsAutoSplitOff()},
				{Value: AutoSplitTabs, Label: tx.PaneViewTabs()},
				{Value: AutoSplitOverview, Label: tx.PaneViewOverview()},
				{Value: AutoSplitGrid, Label: tx.PaneViewGrid()},
			}).Width(120).Label(tx.SettingsAutoSplit())
		})
		if page.maxRunning.sync(cmp.Or(sub.MaxRunning, proto.MaxSpawnRunning)) {
			sub.MaxRunning = page.maxRunning.v
			if sub.MaxRunning == proto.MaxSpawnRunning {
				sub.MaxRunning = 0
			}
		}
		settingsItem(c, t, false, tx.SettingsSubMaxRunning(), tx.SettingsSubMaxRunningNote(), func() {
			options := make([]widget.Option[int], proto.MaxSpawnRunning)
			for i := range options {
				options[i] = widget.Option[int]{Value: i + 1, Label: strconv.Itoa(i + 1)}
			}
			widget.Select(c, &page.maxRunning.v, options).Width(88).Label(tx.SettingsSubMaxRunning())
		})
		settingsItem(c, t, false, tx.SettingsSubAutoClose(), tx.SettingsSubAutoCloseNote(), func() {
			widget.Select(c, &sub.AutoClose, []widget.Option[time.Duration]{
				{Value: 0, Label: tx.SettingsSubAutoCloseOff()},
				{Value: 5 * time.Minute, Label: tx.SettingsAfterMinutes(5)},
				{Value: 15 * time.Minute, Label: tx.SettingsAfterMinutes(15)},
				{Value: time.Hour, Label: tx.SettingsAfterMinutes(60)},
			}).Width(140).Label(tx.SettingsSubAutoClose())
		})
		closeEnded := page.flag("closeEndedTabs")
		if closeEnded.sync(!sub.KeepEndedTabs) {
			sub.KeepEndedTabs = !closeEnded.v
		}
		settingsItem(c, t, false, tx.SettingsSubCloseEndedTabs(), tx.SettingsSubCloseEndedTabsNote(), func() {
			widget.Switch(c, &closeEnded.v, "").Label(tx.SettingsSubCloseEndedTabs())
		})
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		ui.Column(c).Padding(theme.Space(3.5), theme.Space(4)).Children(func() {
			field(c, t, tx.SettingsSubCommonSystem(), tx.SettingsSubCommonSystemNote(), nil, func() {
				monoArea(c, t, &sub.SystemPrompt, tx.SettingsSubCommonSystem(), 2)
			})
		})
	})
}
