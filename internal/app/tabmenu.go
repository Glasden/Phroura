package app

import (
	"slices"

	"phroura/internal/ui/view"
)

// tabMenu changes only the shown session's tabs. UI thread.
func (a *App) tabMenu(action view.Action) {
	if a.m.Shown == "" || a.m.Shown == unownedOwner {
		return
	}
	a.AfterFrame()
	right := &a.m.Right
	i := slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == action.Tab })
	if i < 0 {
		return
	}
	switch action.Kind {
	case view.DoPinTab:
		right.Tabs[i].Pinned = true
	case view.DoUnpinTab:
		right.Tabs[i].Pinned = false
	case view.DoCloseOtherTabs:
		for _, tab := range slices.Clone(right.Tabs) {
			if tab.ID != action.Tab && !tab.Pinned {
				a.destroyRightTab(tab.ID)
			}
		}
		right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == action.Tab })
		right.Inbox = false
	}
}

// openTypedPath resolves the picker input from the shown session's project.
// The file opener owns stat and subsequent I/O. UI thread.
func (a *App) openTypedPath(text string) {
	if a.m.Shown == "" || a.m.Shown == unownedOwner {
		return
	}
	_, base := a.groupOf(a.m.Shown)
	abs, err := resolveTypedPath(text, a.serverHome, base)
	if err != nil {
		a.logf("typed path is invalid or its base directory is unavailable")
		return
	}
	a.openServerPath(a.m.Shown, abs)
}
