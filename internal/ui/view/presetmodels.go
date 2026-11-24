package view

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// AgentModelCatalog is what agent.models said of a kind's models on this
// connection (ADR-0073).
type AgentModelCatalog struct {
	// Loading: a request is out. Loaded: it came back, Failed when it failed
	// or its answer was invalid; a failed refresh keeps the Models before it.
	Loading, Loaded, Failed bool
	Models                  []proto.AgentModelOption
}

// presetModelCustom is the model dropdown's "Custom…": no preset's model can
// be it, as a model has no control characters.
const presetModelCustom = "\x00custom"

// presetModelList is what the editor offers for kind: the server's models where
// it listed some, else the template's suggestions; fromServer says which.
func presetModelList(m *Model, kind string, tmpl *SpawnTemplate) (models []proto.AgentModelOption, fromServer bool) {
	if cat := m.AgentModels[kind]; len(cat.Models) > 0 {
		return cat.Models, true
	}
	return tmpl.Models, false
}

// presetModelOptions are the model dropdown's choices: following the
// configuration, the models by name with their IDs after, the preset's own
// where none of them is it, and Custom.
func presetModelOptions(tx locales.Messages, models []proto.AgentModelOption, current string) []widget.Option[string] {
	out := []widget.Option[string]{{Value: "", Label: tx.SettingsSubFollow()}}
	for _, model := range models {
		op := widget.Option[string]{Value: model.ID, Label: model.ID}
		if name := textsafe.Line(model.Name, 64); name != "" && name != model.ID {
			op.Label, op.Detail = name, model.ID
		}
		out = append(out, op)
	}
	if current != "" && !slices.ContainsFunc(models, func(model proto.AgentModelOption) bool { return model.ID == current }) {
		out = append(out, widget.Option[string]{Value: current, Label: textsafe.Line(current, 48), Detail: tx.SettingsSubModelCustomTag()})
	}
	return append(out, widget.Option[string]{Value: presetModelCustom, Label: tx.SettingsSubModelCustom()})
}

// presetEfforts are the efforts the editor offers for model: of the
// template's, those the model's entry in models gives, where it gives any
// (ADR-0073), else all of them; and the one it takes by default, where that is
// among them.
func presetEfforts(models []proto.AgentModelOption, model string, tmpl *SpawnTemplate) (efforts []string, def string) {
	i := slices.IndexFunc(models, func(m proto.AgentModelOption) bool { return m.ID == model })
	if model == "" || i < 0 || len(models[i].Efforts) == 0 {
		return tmpl.Efforts, ""
	}
	for _, effort := range tmpl.Efforts {
		if slices.Contains(models[i].Efforts, effort) {
			efforts = append(efforts, effort)
		}
	}
	if slices.Contains(efforts, models[i].DefaultEffort) {
		def = models[i].DefaultEffort
	}
	return efforts, def
}

// presetEffortOptions are the effort dropdown's choices: following the
// configuration, the efforts with the default marked, and the preset's own
// where none of them is it.
func presetEffortOptions(tx locales.Messages, efforts []string, def, current string) []widget.Option[string] {
	out := []widget.Option[string]{{Value: "", Label: tx.SettingsSubFollow()}}
	for _, effort := range efforts {
		op := widget.Option[string]{Value: effort, Label: effort}
		if effort == def {
			op.Detail = tx.SettingsSubEffortDefault()
		}
		out = append(out, op)
	}
	if current != "" && !slices.Contains(efforts, current) {
		out = append(out, widget.Option[string]{Value: current, Label: textsafe.Line(current, 32)})
	}
	return out
}

// askPresetModels asks the server for kind's models the first time an editor
// of it shows on this connection (ADR-0073).
func askPresetModels(m *Model, kind string) {
	if spec, _ := proto.LookupAgent(kind); !spec.ModelCatalog || m.Host.State != ConnConnected {
		return
	}
	if _, asked := m.AgentModels[kind]; !asked {
		m.do(Action{Kind: DoAgentModels, Agent: kind})
	}
}

// presetTiers are the tiers the editor offers for model besides following the
// configuration: of the template's, Standard, and Fast and Ultrafast where the
// model's entry in models lists them by the template's names, or lists no
// tiers at all (ADR-0102).
func presetTiers(models []proto.AgentModelOption, model string, tmpl *SpawnTemplate) []string {
	var listed []string
	if i := slices.IndexFunc(models, func(m proto.AgentModelOption) bool { return m.ID == model }); model != "" && i >= 0 {
		listed = models[i].Tiers
	}
	offered := func(name string) bool { return len(listed) == 0 || name == "" || slices.Contains(listed, name) }
	var tiers []string
	if tmpl.TierStandard != (SpawnPiece{}) {
		tiers = append(tiers, "standard")
	}
	if tmpl.TierFast != (SpawnPiece{}) && offered(tmpl.TierFastName) {
		tiers = append(tiers, "fast")
	}
	if tmpl.TierUltrafast != (SpawnPiece{}) && offered(tmpl.TierUltrafastName) {
		tiers = append(tiers, "ultrafast")
	}
	return tiers
}

// presetTierChoices are the tier control's stored values and labels:
// following the configuration, the tiers offered, and the preset's own where
// none of them is it.
func presetTierChoices(tx locales.Messages, tiers []string, current string) (values, labels []string) {
	values = append([]string{""}, tiers...)
	if current != "" && !slices.Contains(values, current) {
		values = append(values, current)
	}
	for _, v := range values {
		label := textsafe.Line(v, 16)
		switch v {
		case "":
			label = tx.SettingsSubTierFollow()
		case "standard":
			label = tx.SettingsSubTierStandard()
		case "fast":
			label = tx.SettingsSubTierFast()
		case "ultrafast":
			label = tx.SettingsSubTierUltrafast()
		}
		labels = append(labels, label)
	}
	return values, labels
}

// presetModelFollow clears the effort and the tier when the model changes,
// picked or typed, to one that does not take them (ADR-0073, 0102). The model
// the editor opened with keeps both, as the settings have them.
func presetModelFollow(e *presetEdit, efforts, tiers []string) {
	d := &e.Entry
	if e.followSeen && e.followModel != d.Model {
		if d.Effort != "" && !slices.Contains(efforts, d.Effort) {
			d.Effort = ""
		}
		if d.Tier != "" && !slices.Contains(tiers, d.Tier) {
			d.Tier = ""
		}
	}
	e.followModel, e.followSeen = d.Model, true
}

// presetModelField is the model's dropdown, or, after Custom, its text field
// with a button back to the dropdown.
func presetModelField(c *ui.Context, t *theme.Tokens, m *Model, e *presetEdit, tmpl *SpawnTemplate, models []proto.AgentModelOption, fromServer bool) {
	tx := locales.In(c.Locale())
	d := &e.Entry
	if e.modelCustom {
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				commandField(c, t, &d.Model, tx.SettingsSubModel(), tx.SettingsSubFollowConfig())
			})
			if widget.IconButton(c, icons.ChevronDown, tx.SettingsSubModelList()).Shrink(0).Clicked() {
				e.modelCustom = false
			}
		})
		return
	}
	if e.modelPick.sync(d.Model) {
		// The command above was built from the model before the pick.
		c.Invalidate()
		if pick := e.modelPick.v; pick == presetModelCustom {
			e.modelCustom = true
			e.modelPick.v, e.modelPick.was = d.Model, d.Model
		} else {
			d.Model = pick
		}
	}
	widget.Select(c, &e.modelPick.v, presetModelOptions(tx, models, d.Model)).Label(tx.SettingsSubModel())
	presetModelSource(c, t, m, d.Kind, tmpl, fromServer)
}

// presetModelSource is the line under the model's dropdown: where its models
// came from, or why they are the built-in ones, with a button to read them
// again.
func presetModelSource(c *ui.Context, t *theme.Tokens, m *Model, kind string, tmpl *SpawnTemplate, fromServer bool) {
	tx := locales.In(c.Locale())
	if spec, _ := proto.LookupAgent(kind); !spec.ModelCatalog {
		return
	}
	cat, asked := m.AgentModels[kind]
	var say, button string
	switch {
	case cat.Loading:
		say = tx.SettingsSubModelLoading()
	case fromServer:
		if tmpl.ModelsFrom != nil {
			say = tmpl.ModelsFrom(tx)
		}
		button = tx.SettingsSubModelsRefresh()
	case m.Host.State != ConnConnected:
		say = tx.SettingsSubModelsOffline()
	case asked && cat.Loaded:
		say, button = tx.SettingsSubModelsMissing(), tx.SettingsSubModelsRetry()
	default:
		return
	}
	ui.Row(c).MinHeight(t.Height.Compact).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		if cat.Loading {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
		}
		para(c, say, t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
		if button != "" && m.Host.State == ConnConnected &&
			widget.Button(c, widget.Ghost, button, widget.Compact()).Shrink(0).Clicked() {
			m.do(Action{Kind: DoAgentModels, Agent: kind, On: true})
		}
	})
}
