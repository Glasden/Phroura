package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// codexCatalog is what agent.models gives for Codex on the developer's server.
func codexCatalog() []proto.AgentModelOption {
	return []proto.AgentModelOption{
		{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Efforts: []string{"low", "medium", "high", "xhigh", "max", "ultra"}, DefaultEffort: "low"},
		{ID: "gpt-6-astra", Name: "GPT-6-Astra", Efforts: []string{"low", "medium", "high", "xhigh", "max", "ultra"}, DefaultEffort: "medium"},
		{ID: "gpt-6-luna", Name: "GPT-6-Luna", Efforts: []string{"none", "low", "medium"}, DefaultEffort: "none"},
		{ID: "gpt-oss"},
	}
}

func optionValues(options []widget.Option[string]) []string {
	out := make([]string, len(options))
	for i, o := range options {
		out[i] = o.Value
	}
	return out
}

// TestPresetModelChoices: the dropdowns' choices from a catalog (ADR-0073).
func TestPresetModelChoices(t *testing.T) {
	tx := locales.In("en")
	models := append(codexCatalog(), proto.AgentModelOption{ID: "bidi", Name: "Evil\u202eName"})
	options := presetModelOptions(tx, models, "")
	if want := []string{"", "gpt-6.1-sol", "gpt-6-astra", "gpt-6-luna", "gpt-oss", "bidi", presetModelCustom}; !slices.Equal(optionValues(options), want) {
		t.Fatalf("model choices %v, want %v", optionValues(options), want)
	}
	if o := options[1]; o.Label != "GPT-6.1-Sol" || o.Detail != "gpt-6.1-sol" {
		t.Errorf("named model %+v", o)
	}
	if o := options[4]; o.Label != "gpt-oss" || o.Detail != "" {
		t.Errorf("unnamed model %+v", o)
	}
	if strings.ContainsRune(options[5].Label, '\u202e') {
		t.Errorf("an untrusted name shows as it came: %q", options[5].Label)
	}
	if options[0].Label != tx.SettingsSubFollow() || options[len(options)-1].Label != tx.SettingsSubModelCustom() {
		t.Errorf("first %+v, last %+v", options[0], options[len(options)-1])
	}
	own := presetModelOptions(tx, models, "my-wrapper/model")
	if o := own[len(own)-2]; o.Value != "my-wrapper/model" || o.Detail != tx.SettingsSubModelCustomTag() {
		t.Errorf("a model the list lacks: %+v", o)
	}
	if len(presetModelOptions(tx, models, "gpt-6-astra")) != len(options) {
		t.Error("a model the list has shows twice")
	}

	tmpl := AgentInfoOf(AgentCodex).Spawn
	for _, tc := range []struct {
		model, def string
		efforts    []string
	}{
		{"gpt-6.1-sol", "low", []string{"low", "medium", "high", "xhigh", "max"}}, // not ultra (ADR-0018)
		{"gpt-6-luna", "", []string{"low", "medium"}},                             // its default is not offered
		{"gpt-oss", "", tmpl.Efforts},                                             // the catalog does not say
		{"", "", tmpl.Efforts},
		{"typed-by-hand", "", tmpl.Efforts},
	} {
		efforts, def := presetEfforts(models, tc.model, tmpl)
		if !slices.Equal(efforts, tc.efforts) || def != tc.def {
			t.Errorf("%q: efforts %v default %q, want %v %q", tc.model, efforts, def, tc.efforts, tc.def)
		}
	}
	effort := presetEffortOptions(tx, []string{"low", "high"}, "low", "max")
	if want := []string{"", "low", "high", "max"}; !slices.Equal(optionValues(effort), want) {
		t.Fatalf("effort choices %v, want %v", optionValues(effort), want)
	}
	if effort[1].Detail != tx.SettingsSubEffortDefault() || effort[2].Detail != "" {
		t.Errorf("default marked on %+v, %+v", effort[1], effort[2])
	}
}

// TestPresetModelFromServer: the editor asks for the kind's models once, offers
// the server's, follows the model with the efforts, and keeps Custom.
func TestPresetModelFromServer(t *testing.T) {
	tx := locales.In("en")
	var asked []Action
	tt, m := runTall(t, func(now time.Time) *Model {
		m := subagentsModel(t, "en", now)
		m.Host.State = ConnConnected
		m.Do = func(a Action) {
			if a.Kind == DoAgentModels {
				asked = append(asked, a)
			}
		}
		return m
	})
	tt.Frame()
	if len(asked) != 0 {
		t.Fatalf("asked with no editor open: %+v", asked)
	}
	if err := tt.Click(tx.SettingsSubEditFor("impl")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(asked) == 0 || asked[0] != (Action{Kind: DoAgentModels, Agent: AgentCodex}) {
		t.Fatalf("asked %+v", asked)
	}
	m.AgentModels = map[string]AgentModelCatalog{AgentCodex: {Loading: true}}
	n := len(asked)
	tt.Frame()
	tt.Frame()
	if len(asked) != n || !slices.Contains(tt.Texts(), tx.SettingsSubModelLoading()) {
		t.Fatalf("while loading: asked %d more, texts %q", len(asked)-n, tt.Texts())
	}
	m.AgentModels[AgentCodex] = AgentModelCatalog{Loaded: true, Models: codexCatalog()}
	tt.Frame()
	texts := tt.Texts()
	for _, want := range []string{"GPT-6.1-Sol", "gpt-6.1-sol", tx.SettingsSubModelsCodex()} {
		if !slices.Contains(texts, want) {
			t.Errorf("missing %q in %q", want, texts)
		}
	}
	if err := tt.Click(tx.SettingsSubModelsRefresh()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if last := asked[len(asked)-1]; last != (Action{Kind: DoAgentModels, Agent: AgentCodex, On: true}) {
		t.Errorf("refresh asked %+v", last)
	}

	e := m.Settings.SubagentsPage.Edit
	d := &e.Entry
	if d.Model != "gpt-6.1-sol" || d.Effort != "high" {
		t.Fatalf("fixture %+v", d)
	}
	e.modelPick.v = "gpt-6-luna" // as the dropdown writes a pick
	tt.Frame()
	if d.Model != "gpt-6-luna" || d.Effort != "" {
		t.Errorf("a model without the effort set: model %q effort %q", d.Model, d.Effort)
	}
	d.Effort = "medium"
	e.modelPick.v = "gpt-6-astra"
	tt.Frame()
	tt.Frame()
	if d.Model != "gpt-6-astra" || d.Effort != "medium" {
		t.Errorf("a model with the effort set: model %q effort %q", d.Model, d.Effort)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "-m gpt-6-astra") {
		t.Error("the final command does not follow the pick")
	}

	e.modelPick.v = presetModelCustom
	tt.Frame()
	if !e.modelCustom || d.Model != "gpt-6-astra" {
		t.Fatalf("Custom: custom %v, model %q", e.modelCustom, d.Model)
	}
	tt.Frame()
	d.Effort = "xhigh"
	d.Model = "gpt-6-luna" // as typing it writes it
	tt.Frame()
	if d.Effort != "" {
		t.Errorf("a model typed in without the effort set kept it: %q", d.Effort)
	}
	d.Effort = "medium"
	d.Model = "gpt-7-preview"
	tt.Frame()
	if d.Effort != "medium" {
		t.Errorf("a model the list does not know cleared the effort: %q", d.Effort)
	}
	if err := tt.Click(tx.SettingsSubModelList()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if e.modelCustom || d.Model != "gpt-7-preview" || !slices.Contains(tt.Texts(), tx.SettingsSubModelCustomTag()) {
		t.Errorf("back to the list: custom %v, model %q, texts %q", e.modelCustom, d.Model, tt.Texts())
	}
	if resolved(t, m.Settings.Subagents, AgentCodex, "impl").Entry.Model != "gpt-6.1-sol" {
		t.Error("a draft reached the settings")
	}
}

// TestPresetModelOffline: not connected, nothing is asked, the template's
// suggestions show, and the line says why; a failed read says so with Retry.
func TestPresetModelOffline(t *testing.T) {
	tx := locales.In("en")
	var asked []Action
	tt, m := runTall(t, func(now time.Time) *Model {
		m := subagentsModel(t, "en", now)
		m.Host.State = ConnDisconnected
		m.Do = func(a Action) {
			if a.Kind == DoAgentModels {
				asked = append(asked, a)
			}
		}
		return m
	})
	editing(t, m, AgentCodex, "impl")
	tt.Frame()
	tt.Frame()
	if len(asked) != 0 || !slices.Contains(tt.Texts(), tx.SettingsSubModelsOffline()) {
		t.Fatalf("offline: asked %+v, texts %q", asked, tt.Texts())
	}
	if models, fromServer := presetModelList(m, AgentCodex, AgentInfoOf(AgentCodex).Spawn); fromServer || len(models) == 0 {
		t.Errorf("offline models %v from server %v", models, fromServer)
	}
	m.Host.State = ConnConnected
	m.AgentModels = map[string]AgentModelCatalog{AgentCodex: {Loaded: true, Failed: true}}
	tt.Frame()
	if len(asked) != 0 || !slices.Contains(tt.Texts(), tx.SettingsSubModelsMissing()) {
		t.Fatalf("failed: asked %+v, texts %q", asked, tt.Texts())
	}
	if err := tt.Click(tx.SettingsSubModelsRetry()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(asked) != 1 || !asked[0].On {
		t.Errorf("retry asked %+v", asked)
	}
}
