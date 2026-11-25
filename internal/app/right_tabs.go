package app

import (
	"slices"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// rightTab owns a right-pane tab's resources. All methods run on the UI
// thread; release must cancel background work without waiting for I/O.
type rightTab interface {
	tabState() *rightTabState
	release(*App)
}

type rightTabState struct {
	id, owner string
	session   string // the opening session while owner is centerOwner
	order     uint64 // registration order, independent of tab-strip reordering
	// Source metadata for the Unassigned list (DESIGN §9.11.7).
	agent, dir string
	at         time.Time
	// auto: opened by automatic showing and not touched by the user since,
	// so that more of it may take the tab's place (ADR-0014).
	auto bool
}

func (s *rightTabState) tabState() *rightTabState { return s }

func (s *rightTabState) sessionName() string {
	if s.owner == centerOwner {
		return s.session
	}
	return s.owner
}

// rightPane returns the owner's pane without selecting it. Only UI callers
// access these panes; AfterFrame saves the view's own selection changes.
func (a *App) rightPane(owner string) *view.RightPane {
	if owner == centerOwner {
		return &a.m.Docs
	}
	if owner == a.rightSession {
		return &a.m.Right
	}
	if a.rights[owner] == nil {
		a.rights[owner] = &view.RightPane{Chosen: -1}
	}
	return a.rights[owner]
}

// registerRightTab takes ownership, including releasing a rejected tab.
// Only agent tabs participate in the limit, across all content kinds.
func (a *App) registerRightTab(tab rightTab, model view.RightTab) error {
	right := a.rightPane(tab.tabState().owner)
	if model.Agent {
		if err := a.makeAgentTabRoom(tab.tabState().owner); err != nil {
			tab.release(a)
			return err
		}
	}
	a.nextRightTab++
	tab.tabState().order = a.nextRightTab
	a.rightTabs[tab.tabState().id] = tab
	right.Tabs = append(right.Tabs, model)
	if tab.tabState().owner == unownedOwner {
		a.syncUnowned()
	}
	return nil
}

// makeAgentTabRoom applies the same limit to new tabs and unassigned
// transfers. Protected and unregistered tabs are never eviction candidates.
func (a *App) makeAgentTabRoom(owner string) error {
	right := a.rightPane(owner)
	for {
		count, oldest := 0, -1
		for i, t := range right.Tabs {
			if t.Agent {
				count++
				if !t.Pinned && i != right.Chosen && a.rightTabs[t.ID] != nil {
					if oldest < 0 || a.tabOrder(t.ID) < a.tabOrder(right.Tabs[oldest].ID) {
						oldest = i
					}
				}
			}
		}
		if count < 5 {
			return nil
		}
		if oldest < 0 {
			return proto.Errorf(proto.CodeNotReady, "all agent tabs are pinned or selected")
		}
		a.destroyRightTab(right.Tabs[oldest].ID)
	}
}

// tabOrder is when tab id was registered; a tab the registry does not
// know comes last.
func (a *App) tabOrder(id string) uint64 {
	if tab := a.rightTabs[id]; tab != nil {
		return tab.tabState().order
	}
	return ^uint64(0)
}

func (a *App) destroyRightTab(id string) {
	tab := a.rightTabs[id]
	if tab == nil {
		return
	}
	delete(a.rightTabs, id)
	if git, ok := tab.(*diffTab); ok {
		a.closeChangeDocs(git)
	}
	tab.release(a)
	right := a.rightPane(tab.tabState().owner)
	// The view has already taken away a tab the user closed.
	if i := slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == id }); i >= 0 {
		right.Close(i)
	}
	if tab.tabState().owner == unownedOwner {
		a.syncUnowned()
	} else if tab.tabState().owner == centerOwner {
		a.m.CloseDoc(id)
	}
}

// openedFrom notes that the user just opened or showed tab from the tab from,
// for closing it to go back there (DESIGN §9.11.1). Showing it again from
// another tab replaces the note. The user's opening anything from outside the
// tabs forgets them all: openFile, openBrowse, openDiff, openUserPreview.
func (a *App) openedFrom(tab, from rightTab) {
	right := a.rightPane(tab.tabState().owner)
	if i := slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == tab.tabState().id }); i >= 0 {
		right.Tabs[i].Opener = from.tabState().id
	}
}

func (a *App) noteUserOpener(tab, from rightTab) {
	owner := tab.tabState().owner
	if from != nil && from.tabState().owner == owner {
		a.openedFrom(tab, from)
	} else if owner != centerOwner {
		a.rightPane(owner).ForgetOpeners()
	}
}

// clearSessionRightTabs also removes orphaned registrations whose pane
// was already lost, and pane entries without a registered resource.
func (a *App) clearSessionRightTabs(owner string) {
	kept := false
	for id, tab := range a.rightTabs {
		if tab.tabState().owner == owner {
			// A session can end with no one asked: its files with unsaved
			// changes wait in the Unassigned tab (ADR-0059).
			if owner != unownedOwner && !a.unsavedOK && a.keepUnsaved(tab) {
				kept = true
				continue
			}
			a.destroyRightTab(id)
		}
	}
	if kept {
		a.syncUnowned()
	}
	delete(a.rights, owner)
	if a.rightSession == owner {
		a.m.Right = view.RightPane{Chosen: -1}
	}
	a.dropAuto(owner)
}

func (a *App) clearRightTabs() {
	for id := range a.rightTabs {
		a.destroyRightTab(id)
	}
	for name := range a.autos {
		a.dropAuto(name)
	}
}
