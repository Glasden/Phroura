package app

import (
	"context"
	"path"
	"slices"

	"phroura/internal/textsafe"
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
			// A file with unsaved changes stays, as a pinned tab does: it
			// closes one at a time, where the user is asked (ADR-0059).
			if tab.ID != action.Tab && !tab.Pinned && !tab.File.Dirty() {
				a.noteDiffClosed(tab.ID)
				a.destroyRightTab(tab.ID)
			}
		}
		right.ForgetOpeners()
		right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == action.Tab })
		right.Inbox = false
	}
}

// openTypedPath resolves the picker input from the shown session's project.
// The file opener owns stat and subsequent I/O. UI thread.
func (a *App) openTypedPath(text, source string) {
	owner := a.m.Shown
	from := a.rightTabs[source]
	if from != nil {
		owner = from.tabState().sessionName()
	}
	if owner == unownedOwner || owner == "" && !path.IsAbs(text) {
		return
	}
	_, base := a.projectDirOf(owner)
	if file, ok := from.(*fileTab); ok {
		base = file.file.Root
	}
	abs, err := resolveTypedPath(text, a.serverHome, base)
	if err != nil {
		a.logf("typed path is invalid or its base directory is unavailable")
		return
	}
	a.openServerPath(owner, abs, from)
}

// completePath lists the layer of the path typed in the "+" menu, layer
// being the text up to its last slash, from the shown session's project.
// Only that directory is read, never the project's tree. UI thread.
func (a *App) completePath(layer string) {
	pc := &view.PathCompletion{Dir: layer, State: view.BrowseLoading}
	a.m.Complete = pc
	a.completeGeneration++
	generation := a.completeGeneration
	c := a.current
	if a.m.Shown == "" || a.m.Shown == unownedOwner || c == nil || !a.live(c) || c.files == nil {
		pc.State = view.BrowseFailed
		return
	}
	_, base := a.projectDirOf(a.m.Shown)
	text := layer
	if text == "" {
		text = "."
	}
	dir, err := resolveTypedPath(text, a.serverHome, base)
	if err != nil {
		pc.State = view.BrowseFailed
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		infos, _, err := c.files.ReadDir(ctx, dir, 2000)
		entries := slices.DeleteFunc(browseEntries(infos), func(e view.Entry) bool {
			// Server text: only names the field can take and shows as they are.
			return !validPathText(e.Name) || textsafe.Line(e.Name, len(e.Name)+1) != e.Name
		})
		a.o.Platform.Post(func() {
			if a.shutdown || !a.live(c) || a.m.Complete != pc || a.completeGeneration != generation {
				return
			}
			a.AfterFrame()
			if err != nil {
				pc.State = browseError(err)
				return
			}
			pc.Entries, pc.State = entries, view.BrowseLoaded
		})
	})
}

// openTypedPreview previews the address typed after the "+" menu's "Web
// preview…", through a tunnel to the server's loopback, in the shown
// session's right island. UI thread.
func (a *App) openTypedPreview(text string) {
	u, ok := view.PreviewURL(text)
	if !ok {
		return
	}
	kind, link := classifyLink(u)
	c := a.current
	if kind != linkLoopback || c == nil || !a.live(c) || c.tunnels == nil {
		a.logf("typed preview unavailable")
		return
	}
	a.previewLoopback(c, link, "typed preview")
}
