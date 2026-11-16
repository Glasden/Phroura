package app

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"

	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// The file browser's writes that take several entries, or files of this
// computer (ADR-0059 stage 3): moving, copying, uploading into a folder. As
// the others they start in browseWriteAction, from the user's click, key or
// drop in the browser; nothing an agent sends reaches this file (AGENTS.md
// invariant 4, TestBrowseWritesOnlyFromTheUser).

// browseItemsOK reports whether items are entries a batch write takes: the
// browser's own, as it listed them.
func browseItemsOK(items []view.BrowseItem) bool {
	if len(items) == 0 || len(items) > proto.MaxFSRunItems {
		return false
	}
	for _, it := range items {
		if !serverPath(it.Path) || path.Clean(it.Path) != it.Path || it.Path == "/" {
			return false
		}
	}
	return true
}

// browseSelect puts the cursor on the entry at p once it is listed.
func (a *App) browseSelect(tab *browseTab, p string) {
	b := tab.browse
	if path.Dir(p) == b.Dir {
		b.Select = path.Base(p)
	}
	b.TreeSelect = p
}

// browseMove moves items into the folder dest, each keeping its name and
// replacing nothing: a rename over SFTP, one after the other. The file
// tabs open on them follow. What cannot be moved stays, and is told.
func (a *App) browseMove(tab *browseTab, items []view.BrowseItem, dest string) {
	b := tab.browse
	if !browseItemsOK(items) || !serverPath(dest) || path.Clean(dest) != dest {
		return
	}
	if b.Op != nil && b.Op.State == view.BrowseOpRunning {
		// One write a tab: its line says what runs.
		return
	}
	shown := browseOpOf(items)
	shown.Kind = view.BrowseOpMove
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		shown.Problem = view.BrowseOffline
		a.browseFail(tab, shown)
		return
	}
	op := &shown
	op.State, op.Started = view.BrowseOpRunning, a.now()
	b.Op = op
	b.ClearPicks()
	ctx, cancel := context.WithCancel(c.ctx)
	tab.write.stop, tab.write.stopped = cancel, false
	type moved struct{ from, to string }
	type failure struct {
		path string
		why  view.BrowseFailure
	}
	a.worker(func() {
		defer cancel()
		var done []moved
		var failed []failure
		for _, it := range items {
			if ctx.Err() != nil {
				break
			}
			target := path.Join(dest, path.Base(it.Path))
			switch {
			case path.Dir(it.Path) == dest:
				// It is there.
				continue
			case dest == it.Path || strings.HasPrefix(dest, it.Path+"/"):
				failed = append(failed, failure{it.Path, view.BrowseFailInside})
				continue
			}
			one, end := context.WithTimeout(ctx, fileReadTimeout)
			err := c.files.Rename(one, it.Path, target)
			end()
			switch {
			case err == nil:
				done = append(done, moved{it.Path, target})
			case ctx.Err() != nil:
				// Stopped, or the connection went: how it ended is not known.
			case errors.Is(err, fsx.ErrExists):
				failed = append(failed, failure{it.Path, view.BrowseFailExists})
			case errors.Is(err, fsx.ErrPermission):
				failed = append(failed, failure{it.Path, view.BrowseFailPermission})
			case errors.Is(err, fsx.ErrNotFound):
				failed = append(failed, failure{it.Path, view.BrowseFailGone})
			default:
				// SFTP's rename does not cross file systems, and says no more
				// than that it failed.
				failed = append(failed, failure{it.Path, view.BrowseFailCross})
			}
		}
		a.o.Platform.Post(func() {
			for _, m := range done {
				a.filesRenamed(m.from, m.to)
			}
			stopped := tab.write.stopped
			if b.Op == op {
				tab.write.stop, tab.write.stopped = nil, false
			}
			if a.rightTabs[tab.id] != tab || b.Op != op {
				return
			}
			a.logf("browser move ended: %d moved, %d left", len(done), len(failed))
			switch {
			case !a.live(c):
				op.State, op.Problem = view.BrowseOpFailed, view.BrowseLost
			case stopped:
				op.State = view.BrowseOpCanceled
			case len(failed) > 0:
				op.State, op.Failed = view.BrowseOpFailed, len(failed)
				for i, f := range failed {
					if i == 0 {
						op.FailedWhy = f.why
					} else if f.why != op.FailedWhy {
						op.FailedWhy = view.BrowseFailMixed
					}
					if i < 3 {
						op.Failures = append(op.Failures, browseShownPath(b.Dir, f.path))
					}
				}
			default:
				b.Op = nil
			}
			a.browseReread(tab)
		})
	})
}

// browseCopy copies items into the folder dest as a job of serve's
// (protocol §6.24), replacing and merging nothing. A copy beside the
// original, as Duplicate makes, gets a name with a number.
func (a *App) browseCopy(tab *browseTab, items []view.BrowseItem, dest string, duplicate bool) {
	b := tab.browse
	if !browseItemsOK(items) || !serverPath(dest) || path.Clean(dest) != dest {
		return
	}
	if b.Op != nil && b.Op.State == view.BrowseOpRunning {
		return
	}
	shown := browseOpOf(items)
	shown.Kind = view.BrowseOpCopy
	c := a.current
	switch {
	case c == nil || !a.live(c):
		shown.Problem = view.BrowseOffline
		a.browseFail(tab, shown)
		return
	case c.serveClient() == nil:
		shown.Problem = view.BrowseNoHelper
		a.browseFail(tab, shown)
		return
	}
	// Copied to where they all are, they are copies beside the originals.
	beside := true
	for _, it := range items {
		beside = beside && path.Dir(it.Path) == dest
	}
	b.ClearPicks()
	a.fsStart(tab, c, &shown, proto.FSRunParams{Op: proto.FSRunCopy, To: dest, Suffix: duplicate || beside, Items: fsItems(items)})
}

// uploadFrom is where the files of an upload into a folder come from.
type uploadFrom int

const (
	uploadChosen    uploadFrom = iota // the system's file dialog, opened now
	uploadDropped                     // paths dropped on the browser
	uploadClipboard                   // the files on the clipboard, if any
)

// browseUpload uploads files of this computer into the folder dir: those
// the user chooses in the system's dialog, dropped, or copied in a file
// manager. As a paste upload (DESIGN §9.12) it replaces nothing, a name
// taken getting a number, and leaves all of them or none; unlike it the
// files get the modes the server's umask gives.
func (a *App) browseUpload(tab *browseTab, dir string, from uploadFrom, paths []string) {
	b := tab.browse
	if !serverPath(dir) || path.Clean(dir) != dir || tab.write.choosing {
		return
	}
	if b.Op != nil && b.Op.State == view.BrowseOpRunning {
		return
	}
	failed := view.BrowseOp{Kind: view.BrowseOpUpload}
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		failed.Problem = view.BrowseOffline
		a.browseFail(tab, failed)
		return
	}
	tab.write.choosing = true
	a.worker(func() {
		var files []LocalFile
		var err error
		switch from {
		case uploadChosen:
			files, err = a.o.Platform.ChooseFiles(true, nil)
		case uploadClipboard:
			paths, err = a.o.Platform.ClipboardFiles()
			if err != nil {
				// Nothing to paste here is not worth a word.
				paths, err = nil, nil
			}
			fallthrough
		default:
			if len(paths) > 0 {
				files, err = a.o.Platform.LocalFiles(paths)
			}
		}
		var total int64
		for _, f := range files {
			total += f.Size
		}
		goOn := err == nil && len(files) > 0
		if goOn && total > proto.PickConfirmBytes {
			goOn = a.o.Platform.ConfirmUpload(total)
		}
		a.o.Platform.Post(func() {
			tab.write.choosing = false
			if a.rightTabs[tab.id] != tab {
				return
			}
			if err != nil {
				failed.Problem, failed.Count = view.BrowseLocalRead, max(len(paths), 1)
				if errors.Is(err, ErrLocalDirectory) {
					// Dropped or pasted with a folder among them.
					failed.Problem = view.BrowseLocalFolder
				}
				a.browseFail(tab, failed)
				return
			}
			if goOn {
				a.browseUploadFiles(tab, c, dir, files, total)
			}
		})
	})
}

// browseUploadFiles uploads files, total bytes, into dir on c: the tab's
// line tells how far it is, with Stop. UI thread.
func (a *App) browseUploadFiles(tab *browseTab, c *connection, dir string, files []LocalFile, total int64) {
	b := tab.browse
	op := &view.BrowseOp{Kind: view.BrowseOpUpload, Count: len(files), Total: total}
	if len(files) == 1 {
		op.Name = files[0].Name
	}
	if b.Op != nil && b.Op.State == view.BrowseOpRunning {
		return
	}
	if !a.live(c) || c.files == nil {
		op.Problem = view.BrowseOffline
		a.browseFail(tab, *op)
		return
	}
	op.State, op.Started = view.BrowseOpRunning, a.now()
	b.Op = op
	uploads := make([]fsx.UploadFile, len(files))
	// before is what the files before each one hold, for the bytes so far.
	before := make([]int64, len(files))
	var sum int64
	for i, f := range files {
		uploads[i] = fsx.UploadFile{Name: f.Name, Open: f.Open}
		before[i] = sum
		sum += f.Size
	}
	ctx, cancel := context.WithCancel(c.ctx)
	tab.write.stop, tab.write.stopped = cancel, false
	a.worker(func() {
		defer cancel()
		var last time.Time
		uploaded, err := c.files.UploadInto(ctx, dir, uploads, func(i int, done int64) {
			now := time.Now()
			if now.Sub(last) < pickProgressEvery || i >= len(before) {
				return
			}
			last = now
			sent := before[i] + done
			a.o.Platform.Post(func() {
				if b.Op == op && op.State == view.BrowseOpRunning {
					op.Bytes = max(op.Bytes, sent)
				}
			})
		})
		a.o.Platform.Post(func() {
			stopped := tab.write.stopped
			if b.Op == op {
				tab.write.stop, tab.write.stopped = nil, false
			}
			if a.rightTabs[tab.id] != tab || b.Op != op {
				return
			}
			switch {
			case err == nil:
				b.Op = nil
				if len(uploaded) > 0 {
					a.browseSelect(tab, uploaded[0].Path)
				}
			case stopped:
				op.State = view.BrowseOpCanceled
			default:
				a.logf("browser upload failed (%s)", codeReason(err))
				op.State, op.Problem = view.BrowseOpFailed, browseProblem(err)
				switch {
				case errors.Is(err, fsx.ErrLocalRead):
					op.Problem = view.BrowseLocalRead
				case !a.live(c):
					op.Problem = view.BrowseLost
				}
			}
			a.browseReread(tab)
		})
	})
}
