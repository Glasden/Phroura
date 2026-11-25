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

// chatOrchDraft is the Orchestrator's two roles as the picker chooses them, till the
// picker closes and sends both (ADR-0090, 0113). fitted says that they were matched
// to the candidates.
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

// chatOrchRoles builds the Orchestrator's roles on the picker's card (ADR-0090,
// 0113): for each a line with its name, its model, which opens the role's list, and
// its level, over a slider of the model's levels. Both go together as the picker
// closes; agy changes them in its own panel, and only all four together. It returns
// the first slider, where the keyboard goes.
func chatOrchRoles(c *ui.Context, t *theme.Tokens, p *ChatPane, can bool) (first ui.Element, ok bool) {
	tx := locales.In(c.Locale())
	roles := p.ModelRoles
	if roles == nil {
		return first, false
	}
	inset := t.Space(2.5)
	role := func(title, key string, page chatPickPage, r *proto.ChatModelRole, options []proto.ChatModelOption) {
		var efforts []string
		if i := slices.IndexFunc(options, func(o proto.ChatModelOption) bool { return o.ID == r.ID }); i >= 0 {
			efforts = options[i].Efforts
		}
		word := ""
		if r.Effort != "" {
			word = chatChoiceWord(tx, p.chatSpec(), r.Effort)
		}
		ui.Row(c).Margin(t.Space(3), inset, 0, t.Space(1.5)).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
			text(c, title, t.Type.Caption, t.Color.TextMuted).Shrink(0)
			model := chatRoleName(*r)
			// Named with the role: the same model may be in both.
			chatPickModelButton(c, t, "chat-pick-"+key, model, title+" · "+model, can, func() { p.pick.page = page })
			grow(c)
			text(c, word, t.Type.Small, t.Color.TextSecondary).Shrink(0).Margin(0, inset, 0, 0)
		})
		if len(efforts) < 2 {
			return
		}
		stops := make([]widget.SliderStop, len(efforts))
		for i, e := range efforts {
			stops[i] = widget.SliderStop{Label: chatChoiceWord(tx, p.chatSpec(), e), Top: chatPickTop(e)}
		}
		sel := slices.Index(efforts, r.Effort)
		ui.Row(c).Margin(t.Space(1.5), inset, 0, inset).Children(func() {
			sl := widget.LevelSlider(c.Key("chat-pick-"+key+"-levels"), &sel, stops, widget.Disabled(!can)).
				Label(title + " · " + tx.ChatEffort())
			if sl.Changed() && can && sel >= 0 {
				r.Effort = efforts[sel]
			}
			if !ok {
				first, ok = sl, true
			}
		})
	}
	role(tx.ChatModelPlanner(), "planner", chatPagePlanner, &p.orch.planner, roles.Planners)
	role(tx.ChatModelExecutor(), "executor", chatPageExecutor, &p.orch.executor, roles.Executors)
	return first, ok
}
