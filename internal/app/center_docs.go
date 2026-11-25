package app

import (
	"slices"
	"time"

	"phroura/internal/ui/view"
)

const centerOwner = "\x00center"
const openAskTimeout = 2 * time.Second

// askOpenWhere finishes a user open now or keeps it until the view answers.
// started is the time of the user's action, before any server lookup.
func (a *App) askOpenWhere(started time.Time, title, where string, open func(string)) {
	switch where {
	case view.OpenInCenter, view.OpenInRight:
		open(where)
	default:
		if a.now().Sub(started) > openAskTimeout {
			open(view.OpenInRight)
			return
		}
		if a.newOpenAskID != nil {
			a.nextOpenAsk = a.newOpenAskID()
		} else {
			a.nextOpenAsk++
		}
		a.pendingOpen = open
		a.m.OpenAsk = &view.OpenAsk{ID: a.nextOpenAsk, Title: title}
	}
}

func (a *App) cancelOpenAsk() {
	a.pendingOpen = nil
	a.m.OpenAsk = nil
}

func (a *App) answerOpenAsk(id int, where string) {
	if a.pendingOpen == nil || id != a.nextOpenAsk {
		return
	}
	open := a.pendingOpen
	a.cancelOpenAsk()
	switch where {
	case view.OpenInCenter, view.OpenInRight:
		open(where)
	}
}

// rightFor is the session whose right island takes what the user opens from tab
// from, owner's otherwise: the shown session's for a doc of the center, whose
// opener's island may not be the one in sight (ADR-0108 §1).
func (a *App) rightFor(owner string, from rightTab) string {
	if from != nil && from.tabState().owner == centerOwner && a.m.Shown != "" {
		return a.m.Shown
	}
	return owner
}

func (a *App) showDocument(tab rightTab) {
	state := tab.tabState()
	if state.owner == centerOwner {
		a.m.OpenDoc(state.id)
		return
	}
	right := a.rightPane(state.owner)
	right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == state.id })
	right.Inbox = false
	a.m.Panes.RightHidden = false
}

func (a *App) moveDocument(act view.Action) {
	tab := a.rightTabs[act.Tab]
	if tab == nil {
		return
	}
	a.AfterFrame()
	state := tab.tabState()
	if act.Kind == view.DoTabToRight {
		if state.owner != centerOwner || a.m.Shown == "" {
			return
		}
	} else if state.owner != a.m.Shown || state.owner == unownedOwner {
		return
	}
	src := a.rightPane(state.owner)
	i := slices.IndexFunc(src.Tabs, func(t view.RightTab) bool { return t.ID == act.Tab })
	if i < 0 {
		return
	}
	model := src.Tabs[i]
	switch t := tab.(type) {
	case *fileTab:
		if act.Kind == view.DoTabToCenter {
			if existing := a.fileIn(centerOwner, t.file.Path); existing != nil {
				a.m.OpenDoc(existing.id)
				return
			}
		}
	case *diffTab:
		if act.Kind == view.DoTabToCenter {
			if existing := a.diffIn(centerOwner, t.repoPath()); existing != nil {
				a.m.OpenDoc(existing.id)
				return
			}
		}
	default:
		return
	}
	src.Close(i)
	model.Opener, model.Agent, model.ChosenAt = "", false, 0
	state.auto = false
	if act.Kind == view.DoTabToRight {
		state.owner, state.session = a.m.Shown, ""
		right := a.rightPane(state.owner)
		right.Tabs = append(right.Tabs, model)
		a.m.CloseDoc(act.Tab)
		a.showDocument(tab)
		return
	}
	state.owner, state.session = centerOwner, state.owner
	a.m.Docs.Tabs = append(a.m.Docs.Tabs, model)
	a.m.OpenDoc(act.Tab)
}
