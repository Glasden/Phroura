package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/fsx"
	"phroura/internal/textsafe"
	"phroura/internal/ui/view"
)

// Editing a file's text in its viewer (ADR-0059). Every write starts in
// fileEditAction, from the user's click or key in the viewer; nothing an
// agent sends reaches it, and an agent's file.open leaves a text being
// edited as it is (AGENTS.md invariant 4, TestFileEditOnlyFromTheUser).

// saveCompareLimit bounds what a save reads of the file to tell whether it
// is still what the viewer read.
const saveCompareLimit = 16 << 20

// saveTimeout is for comparing and writing a text of the viewer's size.
const saveTimeout = 2 * fileReadTimeout

// ownWriteWindow is how long after a save the watch's word of the file is
// taken for the save's own, when the file is as the save left it.
const ownWriteWindow = 3 * time.Second

// encodeFile is the bytes the text of a viewer's buffer stands for: the
// buffer's lines end with a line feed, the file's as it was read.
func encodeFile(text string, crlf bool) []byte {
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return []byte(text)
}

// fileReadOnly tells whether the text read from data can be edited: only
// one that is all there and writes back to the very bytes read.
func fileReadOnly(data []byte, truncated bool, text string, hidden []textsafe.Hidden, crlf bool) view.FileReadOnly {
	switch {
	case truncated:
		return view.FileReadOnlyPart
	case len(hidden) > 0:
		return view.FileReadOnlyHidden
	case string(encodeFile(text, crlf)) != string(data):
		return view.FileReadOnlyExact
	}
	return view.FileEditable
}

// fileThen is what follows a save that went well.
type fileThen int

const (
	thenStay  fileThen = iota
	thenEnd            // leave editing
	thenClose          // close the tab
)

func (a *App) fileEditAction(act view.Action) {
	tab, _ := a.rightTabs[act.Tab].(*fileTab)
	if tab == nil || tab.image != nil {
		return
	}
	switch act.Kind {
	case view.DoFileEdit:
		a.fileEdit(tab)
	case view.DoFileEditEnd:
		a.fileEditEnd(tab)
	case view.DoFileSave:
		a.fileSave(tab, false, thenStay)
	case view.DoFileSaveOver:
		a.fileSave(tab, true, thenStay)
	case view.DoFileSaveEnd:
		a.fileSave(tab, false, thenEnd)
	case view.DoFileSaveClose:
		a.fileSave(tab, false, thenClose)
	}
}

// fileEdit makes the tab's text the user's to edit. The tab is theirs from
// then on: no agent's call replaces or closes it.
func (a *App) fileEdit(tab *fileTab) {
	f := tab.file
	if f.Edit != nil || f.State != view.FileLoaded || f.Code == nil || f.ReadOnly != view.FileEditable || tab.sum == nil {
		return
	}
	f.Edit = &view.FileEdit{}
	tab.auto = false
	right := a.rightPane(tab.owner)
	for i := range right.Tabs {
		if right.Tabs[i].ID == tab.id {
			right.Tabs[i].Agent = false
		}
	}
}

// fileEditEnd leaves editing. What is not saved is lost, as the user chose:
// the text is read again.
func (a *App) fileEditEnd(tab *fileTab) {
	f := tab.file
	if f.Edit == nil || f.Edit.Saving {
		return
	}
	dirty := f.Dirty()
	f.Edit = nil
	if dirty {
		a.readFile(tab, true)
	}
}

// fileSave writes the tab's text to its file, in place. Unless over, only
// when the file still holds what the viewer read or last wrote: what
// someone else wrote meanwhile is the user's to overwrite, not ours.
func (a *App) fileSave(tab *fileTab, over bool, then fileThen) {
	f := tab.file
	e := f.Edit
	if e == nil || e.Saving || f.Code == nil || f.Code.Buffer == nil || tab.sum == nil {
		return
	}
	if !f.Dirty() && !over && e.Problem == view.FileSaveOK {
		a.fileSaved(tab, then)
		return
	}
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		e.Problem = view.FileSaveOffline
		return
	}
	text := f.Code.Buffer.String()
	data := encodeFile(text, f.CRLF)
	o := fsx.SaveOptions{}
	if !over {
		sum := *tab.sum
		o.Expect, o.Max = &sum, saveCompareLimit
	}
	e.Saving, e.Problem = true, view.FileSaveOK
	p := f.Path
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, saveTimeout)
		defer cancel()
		info, err := c.files.SaveFile(ctx, p, data, o)
		a.o.Platform.Post(func() {
			// Reading the file again makes a new Edit: this one's end is
			// then no one's. A lost connection does not, and is told.
			if a.rightTabs[tab.id] != tab || f.Edit != e {
				return
			}
			e.Saving = false
			if err != nil {
				e.Problem = saveProblem(err)
				a.logf("file save failed (%s)", codeReason(err))
				return
			}
			sum := sha256.Sum256(data)
			tab.sum = &sum
			if f.Code.Buffer.String() == text {
				f.MarkSaved()
			}
			f.Size, f.Change = int64(len(data)), view.FileUnchanged
			// The file as written is what the tab shows: what tells of
			// this write tells of no change.
			tab.changeGeneration++
			tab.changeNamed = false
			tab.stamp, tab.wrote = nil, time.Time{}
			if info.Size >= 0 {
				tab.stamp, tab.wrote = &fileStamp{modTime: info.ModTime, size: info.Size, target: info.Target}, a.now()
			}
			a.fileSaved(tab, then)
		})
	})
}

// fileSaved does what was to follow a save, unless more was typed since.
func (a *App) fileSaved(tab *fileTab, then fileThen) {
	if tab.file.Dirty() {
		return
	}
	switch then {
	case thenEnd:
		tab.file.Edit = nil
	case thenClose:
		a.destroyRightTab(tab.id)
	}
}

func saveProblem(err error) view.FileSaveProblem {
	switch {
	case errors.Is(err, fsx.ErrPartial):
		return view.FileSavePartial
	case errors.Is(err, fsx.ErrChanged):
		return view.FileSaveChanged
	case errors.Is(err, fsx.ErrNotFound):
		return view.FileSaveGone
	case errors.Is(err, fsx.ErrPermission):
		return view.FileSaveDenied
	case errors.Is(err, fsx.ErrNoSFTP), errors.Is(err, fsx.ErrNoSession), errors.Is(err, fsx.ErrClosed),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return view.FileSaveOffline
	}
	return view.FileSaveFailed
}

// dirtyFiles names the files whose unsaved changes match picks, in the
// order their tabs came.
func (a *App) dirtyFiles(match func(*fileTab) bool) []*fileTab {
	var tabs []*fileTab
	for _, registered := range a.rightTabs {
		if tab, ok := registered.(*fileTab); ok && tab.file.Dirty() && (match == nil || match(tab)) {
			tabs = append(tabs, tab)
		}
	}
	slices.SortFunc(tabs, func(x, y *fileTab) int {
		if x.order < y.order {
			return -1
		}
		return 1
	})
	return tabs
}

// unsavedAsk guards what would lose the unsaved changes of the files match
// picks (nil for all): it reports whether then may go on now. When not, it
// asks (view.Unsaved), and DoUnsavedDiscard gives the changes up and runs
// then. Unsaved text is lost only by the user's choice (ADR-0059).
func (a *App) unsavedAsk(match func(*fileTab) bool, then func()) bool {
	if a.unsavedOK {
		return true
	}
	tabs := a.dirtyFiles(match)
	if len(tabs) == 0 {
		return true
	}
	names := make([]string, len(tabs))
	for i, tab := range tabs {
		names[i] = path.Base(tab.file.Path)
	}
	a.m.Unsaved = &view.Unsaved{Open: true, Names: names}
	a.unsavedMatch, a.unsavedThen = match, then
	return false
}

// unsavedDiscard is the user's choice in that dialog: the changes asked
// about are given up, and what waited for the answer goes on.
func (a *App) unsavedDiscard() {
	match, then := a.unsavedMatch, a.unsavedThen
	a.unsavedMatch, a.unsavedThen = nil, nil
	if then == nil {
		return
	}
	tabs := a.dirtyFiles(match)
	for _, tab := range tabs {
		tab.file.Edit = nil
	}
	a.unsavedOK = true
	defer func() { a.unsavedOK = false }()
	then()
	// What is still there shows the file again, not the text given up.
	for _, tab := range tabs {
		if a.rightTabs[tab.id] == tab && !a.shutdown {
			a.readFile(tab, true)
		}
	}
}

// UnsavedAsk is unsavedAsk for all files, for what closes the window.
func (a *App) UnsavedAsk(then func()) bool { return a.unsavedAsk(nil, then) }

// keepUnsaved moves the owner's files with unsaved changes to the Unassigned
// tab instead of closing them with their session, which ended with no one
// asked. It reports whether tab was kept.
func (a *App) keepUnsaved(tab rightTab) bool {
	file, ok := tab.(*fileTab)
	if !ok || !file.file.Dirty() || file.owner == unownedOwner {
		return false
	}
	from := a.rightPane(file.owner)
	i := slices.IndexFunc(from.Tabs, func(t view.RightTab) bool { return t.ID == file.id })
	if i < 0 {
		return false
	}
	model := from.Tabs[i]
	model.Agent, model.Pinned, model.Opener, model.ChosenAt = false, false, "", 0
	from.Close(i)
	file.owner, file.agent, file.at = unownedOwner, "", a.now()
	to := a.rightPane(unownedOwner)
	to.Tabs = append(to.Tabs, model)
	return true
}
