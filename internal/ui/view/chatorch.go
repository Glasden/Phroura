package view

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// chatOrchDraft is the Orchestrator's two roles as the picker chooses them, till Apply
// sends both (ADR-0090). fitted says that they were matched to the candidates.
type chatOrchDraft struct {
	on, fitted        bool
	planner, executor proto.ChatModelRole
}

// chatOrchStart starts choosing the Orchestrator's roles: from the agent's own while it
// runs the Orchestrator, else from the first candidates.
func chatOrchStart(p *ChatPane) {
	d := chatOrchDraft{on: true}
	if am := p.AgentModel; am.ID == proto.ChatModelOrchestrator {
		d.planner, d.executor = am.Planner, am.Executor
	}
	p.orch = d
	chatOrchFit(p)
}

// chatOrchFit matches the draft's roles to the candidates once they are known.
func chatOrchFit(p *ChatPane) {
	d, roles := &p.orch, p.ModelRoles
	if !d.on || d.fitted || roles == nil {
		return
	}
	d.planner, d.executor, d.fitted = chatOrchRole(d.planner, roles.Planners), chatOrchRole(d.executor, roles.Executors), true
}

// chatOrchRole keeps a role whose model is a candidate, with its level if the model has
// it; else it takes the first candidate. A level the model lacks becomes its top one,
// which is agy's own choice for the Orchestrator's roles.
func chatOrchRole(r proto.ChatModelRole, options []proto.ChatModelOption) proto.ChatModelRole {
	i := slices.IndexFunc(options, func(o proto.ChatModelOption) bool { return r.ID != "" && o.ID == r.ID })
	if i < 0 {
		if len(options) == 0 {
			return proto.ChatModelRole{}
		}
		i = 0
	}
	o := options[i]
	r.ID, r.Name = o.ID, o.Name
	if !slices.Contains(o.Efforts, r.Effort) {
		r.Effort = ""
		if n := len(o.Efforts); n > 0 {
			r.Effort = o.Efforts[n-1]
		}
	}
	return r
}

// chatRoleName is the name a role's model shows by, made safe.
func chatRoleName(r proto.ChatModelRole) string {
	return chatModelName(ChatModelState{ID: r.ID, Name: r.Name})
}

// chatRoleWord is a role's model and level, as the picker's button tells them.
func chatRoleWord(tx locales.Messages, r proto.ChatModelRole) string {
	s := chatRoleName(r)
	if w := chatEffortWord(tx, r.Effort); w != "" {
		s += " · " + w
	} else if r.Effort != "" {
		s += " · " + textsafe.Line(r.Effort, chatModelMost)
	}
	return s
}

// chatChoiceChip is one choice among a few, as the picker's levels show: the chosen one
// filled. name is what a screen reader says of it, label when empty. It reports a click
// on one not chosen.
func chatChoiceChip(c *ui.Context, t *theme.Tokens, key, label, name string, chosen, can bool) bool {
	if name == "" {
		name = label
	}
	b := ui.ButtonBase(c.Key(key)).Height(t.Segmented.ItemHeight).Radius(t.Radius.Md).
		Padding(0, t.Space(2.5)).AlignItems(ui.Center).Label(name).Disabled(!can)
	fg := t.Color.TextSecondary
	if chosen {
		b.Background(t.Color.StateActive)
		fg = t.Segmented.SelectedText
	} else if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	if !can {
		b.Opacity(t.Opacity.Disabled)
	}
	b.Children(func() { text(c, label, t.Type.Label, fg) })
	return b.Clicked() && can && !chosen
}

// chatOrchPicker builds the Orchestrator's roles under the models, in place of the
// levels: a Planner and an Executor, each a model and its level, and Apply, which sends
// both at once. agy changes them in its own panel, and only all four together (ADR-0090).
func chatOrchPicker(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, can bool, inset float32, heading func(string), line func()) {
	tx := locales.In(c.Locale())
	chatOrchFit(p)
	d := &p.orch
	roles := p.ModelRoles
	line()
	role := func(title, key string, r *proto.ChatModelRole, options []proto.ChatModelOption) {
		heading(title)
		ui.Row(c).Wrap().Gap(t.Space(1)).Margin(0, inset, t.Space(1), inset).Children(func() {
			for _, o := range options {
				label := chatModelName(ChatModelState{ID: o.ID, Name: o.Name})
				// Named with the role: the same model may be among both, and in the list above.
				if chatChoiceChip(c, t, key+"-model-"+o.ID, label, title+" · "+label, o.ID == r.ID, can) {
					*r = chatOrchRole(proto.ChatModelRole{ID: o.ID, Effort: r.Effort}, options)
				}
			}
		})
		var efforts []string
		if i := slices.IndexFunc(options, func(o proto.ChatModelOption) bool { return o.ID == r.ID }); i >= 0 {
			efforts = options[i].Efforts
		}
		if len(efforts) == 0 {
			return
		}
		ui.Row(c).Wrap().Gap(t.Space(1)).Margin(0, inset, t.Space(1.5), inset).Children(func() {
			for _, effort := range efforts {
				word := chatChoiceWord(tx, p.chatSpec(), effort)
				if chatChoiceChip(c, t, key+"-effort-"+effort, word, title+" · "+word, effort == r.Effort, can) {
					r.Effort = effort
				}
			}
		})
	}
	role(tx.ChatModelPlanner(), "planner", &d.planner, roles.Planners)
	role(tx.ChatModelExecutor(), "executor", &d.executor, roles.Executors)
	am := p.AgentModel
	same := am.ID == proto.ChatModelOrchestrator && am.Planner.ID == d.planner.ID && am.Planner.Effort == d.planner.Effort &&
		am.Executor.ID == d.executor.ID && am.Executor.Effort == d.executor.Effort
	ready := can && d.planner.ID != "" && d.executor.ID != "" && !same
	ui.Row(c).Margin(t.Space(.5), inset, t.Space(1.5), inset).AlignItems(ui.Center).Gap(t.Space(3)).Children(func() {
		para(c, tx.ChatModelOrchestratorNote(), t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
		if widget.Button(c, widget.Primary, tx.ChatModelApply(), widget.Compact(), widget.Disabled(!ready)).Shrink(0).Clicked() && ready {
			p.pickerOpen = false
			chosen := [2]proto.ChatModelRole{{ID: d.planner.ID, Effort: d.planner.Effort}, {ID: d.executor.ID, Effort: d.executor.Effort}}
			m.do(Action{Kind: DoChatModelChoose, Session: name, ID: proto.ChatModelOrchestrator, Roles: &chosen})
		}
	})
}
