package app

import (
	"slices"

	"glaterm/internal/ui/view"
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
		if tab := a.pages[tb.ID]; tab != nil {
			u.Dir, u.Time = tab.dir, tab.at
			if tab.agent != "" {
				u.Agent, u.Mark = agentName(tab.agent), agentIcon(tab.agent)
			}
		}
		a.m.Unowned = append(a.m.Unowned, u)
	}
}

// openUnowned moves the unassigned tab id into the shown session's tabs and
// shows it, as the user asked. UI thread.
func (a *App) openUnowned(id string) {
	tab := a.pages[id]
	from := a.rights[unownedOwner]
	if tab == nil || tab.owner != unownedOwner || from == nil {
		return
	}
	i := slices.IndexFunc(from.Tabs, func(t view.RightTab) bool { return t.ID == id })
	if i < 0 {
		return
	}
	tb := from.Tabs[i]
	from.Tabs = slices.Delete(from.Tabs, i, i+1)
	// AfterFrame keeps m.Right the shown session's.
	a.AfterFrame()
	tab.owner = a.m.Shown
	a.m.Right.Tabs = append(a.m.Right.Tabs, tb)
	a.m.Right.Chosen, a.m.Right.Inbox = len(a.m.Right.Tabs)-1, false
	a.syncUnowned()
}

// clearUnowned closes the unassigned tab id, or every one for "". UI
// thread.
func (a *App) clearUnowned(id string) {
	right := a.rights[unownedOwner]
	if right == nil {
		return
	}
	for _, tb := range slices.Clone(right.Tabs) {
		if id == "" || tb.ID == id {
			a.destroyPage(tb.ID)
		}
	}
	a.syncUnowned()
}
