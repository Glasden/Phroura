package app

import (
	"slices"

	"phroura/internal/ui/view"
)

// unownedOwner owns the tabs agents open for no session the window can
// tell (protocol §5.6 rule 1): the Unassigned tab lists them under every
// session (DESIGN §9.11.7). No session is named so: names have no control
// characters (protocol §6.5).
const unownedOwner = "\x00unowned"

// syncUnowned shows the unassigned tabs in the view, oldest first. UI
// thread.
func (a *App) syncUnowned() {
	a.m.Unowned = a.m.Unowned[:0]
	right := a.rights[unownedOwner]
	if right == nil {
		return
	}
	for _, tb := range right.Tabs {
		u := view.Unowned{ID: tb.ID, Kind: tb.Kind, Title: tb.Title}
		if tab := a.rightTabs[tb.ID]; tab != nil {
			source := tab.tabState()
			u.Dir, u.Time = source.dir, source.at
			if source.agent != "" {
				info := view.AgentInfoOf(source.agent)
				u.Agent, u.Mark = info.Name, info.Icon
			}
		}
		a.m.Unowned = append(a.m.Unowned, u)
	}
}

// openUnowned moves the unassigned tab id into the shown session's tabs and
// shows it, as the user asked. UI thread.
func (a *App) openUnowned(id string) {
	tab := a.rightTabs[id]
	from := a.rights[unownedOwner]
	if tab == nil || tab.tabState().owner != unownedOwner || from == nil {
		return
	}
	i := slices.IndexFunc(from.Tabs, func(t view.RightTab) bool { return t.ID == id })
	if i < 0 {
		return
	}
	tb := from.Tabs[i]
	// AfterFrame keeps m.Right the shown session's.
	a.AfterFrame()
	if tb.Agent {
		if err := a.makeAgentTabRoom(a.m.Shown); err != nil {
			// Keep the item unassigned when all destination tabs are
			// protected; its resources and the selection stay intact.
			a.logf("unassigned tab transfer failed (%s)", codeReason(err))
			return
		}
	}
	from.Tabs = slices.Delete(from.Tabs, i, i+1)
	tab.tabState().owner = a.m.Shown
	a.m.Right.Tabs = append(a.m.Right.Tabs, tb)
	a.m.Right.ForgetOpeners()
	a.m.Right.Chosen, a.m.Right.Inbox = len(a.m.Right.Tabs)-1, false
	a.m.PickedTab(tb)
	a.syncUnowned()
}

// clearUnowned closes the unassigned tab id, or every one for "". UI
// thread.
func (a *App) clearUnowned(id string) {
	right := a.rights[unownedOwner]
	if right == nil {
		return
	}
	if !a.unsavedAsk(func(tab *fileTab) bool { return tab.owner == unownedOwner && (id == "" || tab.id == id) },
		func() { a.clearUnowned(id) }) {
		return
	}
	for _, tb := range slices.Clone(right.Tabs) {
		if id == "" || tb.ID == id {
			a.destroyRightTab(tb.ID)
		}
	}
	a.syncUnowned()
}
