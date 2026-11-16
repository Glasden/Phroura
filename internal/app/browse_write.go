package app

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"phroura/internal/chanb"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// The file browser's writes (ADR-0059): a new file or folder, a new name,
// permissions, and removing. Every one starts in browseWriteAction, from
// the user's click or key in the browser; nothing an agent sends reaches
// this file (AGENTS.md invariant 4, TestBrowseWritesOnlyFromTheUser).

// browseWrite is a browser tab's removal that runs. UI thread.
type browseWrite struct {
	// asked is the dialog that is open, the only one a removal answers.
	asked *view.BrowseRemove
	// job is the fs.run job Browse.Op tells of, on conn; cancel that Stop
	// came before fs.run answered with it.
	job    string
	conn   *connection
	cancel bool
	// stop ends the move or the upload that runs, which are the terminal's
	// own; stopped that the user asked for it. choosing: the system's file
	// dialog is open for an upload.
	stop     context.CancelFunc
	stopped  bool
	choosing bool
}

func (a *App) browseWriteAction(act view.Action) {
	tab, _ := a.rightTabs[act.Tab].(*browseTab)
	if tab == nil {
		return
	}
	tab.auto = false
	b := tab.browse
	switch act.Kind {
	case view.DoBrowseNewFile:
		a.browseNew(tab, view.BrowseNewFile, act.Path)
	case view.DoBrowseNewDir:
		a.browseNew(tab, view.BrowseNewDir, act.Path)
	case view.DoBrowseRename:
		a.browseRename(tab, act.Path)
	case view.DoBrowseEditCommit:
		a.browseEditCommit(tab)
	case view.DoBrowseEditCancel:
		// While the server answers, the row stays to say how it went.
		if b.Edit != nil && !b.Edit.Busy {
			b.Edit = nil
		}
	case view.DoBrowseRemoveAsk:
		if act.Items != nil {
			a.browseRemoveAsk(tab, *act.Items)
		}
	case view.DoBrowseRemove:
		a.browseRemove(tab)
	case view.DoBrowseChmod:
		a.browseChmod(tab, act.Path, act.Perm)
	case view.DoBrowseMove:
		if act.Items != nil {
			a.browseMove(tab, *act.Items, act.Path)
		}
	case view.DoBrowseCopy:
		if act.Items != nil {
			a.browseCopy(tab, *act.Items, act.Path, false)
		}
	case view.DoBrowseDuplicate:
		if act.Items != nil && len(*act.Items) == 1 {
			a.browseCopy(tab, *act.Items, path.Dir((*act.Items)[0].Path), true)
		}
	case view.DoBrowseUpload:
		a.browseUpload(tab, act.Path, uploadChosen, nil)
	case view.DoBrowseDropFiles:
		if act.Files != nil {
			a.browseUpload(tab, act.Path, uploadDropped, *act.Files)
		}
	case view.DoBrowsePaste:
		a.browseUpload(tab, act.Path, uploadClipboard, nil)
	case view.DoBrowseOpCancel:
		a.browseOpCancel(tab)
	case view.DoBrowseOpDismiss:
		if b.Op != nil && b.Op.State != view.BrowseOpRunning {
			b.Op = nil
		}
	}
}

// browseProblem says why a write over SFTP did not happen.
func browseProblem(err error) view.BrowseProblem {
	switch {
	case err == nil:
		return view.BrowseOK
	case errors.Is(err, fsx.ErrExists):
		return view.BrowseExists
	case errors.Is(err, fsx.ErrPermission):
		return view.BrowseDenied
	case errors.Is(err, fsx.ErrNotFound), errors.Is(err, fsx.ErrNotDir):
		return view.BrowseGone
	case errors.Is(err, fsx.ErrNoSFTP), errors.Is(err, fsx.ErrNoSession), errors.Is(err, fsx.ErrClosed),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return view.BrowseOffline
	}
	return view.BrowseOtherProblem
}

// browseListing returns the entries listed for dir in the tab: the folder
// shown, or one open in its tree.
func browseListing(b *view.Browse, dir string) ([]view.Entry, bool) {
	if b.State != view.BrowseLoaded {
		return nil, false
	}
	if dir == b.Dir {
		return b.Entries, true
	}
	if sub := b.Subdirs[dir]; sub != nil && sub.State == view.BrowseLoaded {
		return sub.Entries, true
	}
	return nil, false
}

// browseNew adds the row a new entry's name is typed in, in dir: the folder
// shown or one under it, which the tree opens and the list goes to.
func (a *App) browseNew(tab *browseTab, kind view.BrowseEditKind, dir string) {
	b := tab.browse
	if b.State != view.BrowseLoaded || !serverPath(dir) || b.Edit != nil && b.Edit.Busy {
		return
	}
	dir = path.Clean(dir)
	if !browseTreeWithin(b.Dir, dir) {
		return
	}
	if dir != b.Dir {
		if a.m.Settings.BrowseTree {
			a.revealBrowseTree(tab, dir)
		} else {
			tab.user = true
			b.TreeSelect = ""
			a.browseGo(tab, dir)
		}
	}
	b.Edit = &view.BrowseEdit{Kind: kind, Dir: dir}
}

// browseRename turns the entry at p into the row its new name is typed in.
func (a *App) browseRename(tab *browseTab, p string) {
	b := tab.browse
	if !serverPath(p) || b.Edit != nil && b.Edit.Busy {
		return
	}
	p = path.Clean(p)
	dir, name := path.Dir(p), path.Base(p)
	entries, ok := browseListing(b, dir)
	i := slices.IndexFunc(entries, func(e view.Entry) bool { return e.Name == name })
	if !ok || i < 0 {
		return
	}
	b.Edit = &view.BrowseEdit{Kind: view.BrowseRename, Dir: dir, Old: name, IsDir: entries[i].Dir, Name: name}
}

// browseEditCommit takes the name typed: it makes the file or the folder, or
// renames the entry, never over what is there. The row stays, saying why,
// when it cannot.
func (a *App) browseEditCommit(tab *browseTab) {
	b := tab.browse
	e := b.Edit
	if e == nil || e.Busy {
		return
	}
	name := strings.TrimSpace(e.Name)
	if e.Kind == view.BrowseRename && name == e.Old {
		b.Edit = nil
		return
	}
	switch {
	case len(name) > 255:
		e.Problem = view.BrowseLongName
		return
	case !fsx.ValidName(name):
		e.Problem = view.BrowseBadName
		return
	}
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		e.Problem = view.BrowseOffline
		return
	}
	e.Busy, e.Problem = true, view.BrowseOK
	kind, dir, old, target := e.Kind, e.Dir, path.Join(e.Dir, e.Old), path.Join(e.Dir, name)
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		var err error
		switch kind {
		case view.BrowseNewFile:
			err = c.files.CreateFile(ctx, target)
		case view.BrowseNewDir:
			err = c.files.Mkdir(ctx, target)
		default:
			err = c.files.Rename(ctx, old, target)
		}
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab {
				return
			}
			if err != nil {
				a.logf("browser write %d failed (%s)", kind, codeReason(err))
			} else if kind == view.BrowseRename {
				a.filesRenamed(old, target)
			}
			if b.Edit != e {
				// The row went meanwhile: what was made shows as listed.
				a.browseReread(tab)
				return
			}
			e.Busy = false
			if err != nil {
				e.Problem = browseProblem(err)
				return
			}
			b.Edit = nil
			// The cursor on what was made, once it is listed.
			if dir == b.Dir {
				b.Select = name
			}
			b.TreeSelect = target
			a.browseReread(tab)
			if kind == view.BrowseNewFile {
				if file, err := a.openFileTab(tab.owner, target, 0, true); err == nil {
					a.openedFrom(file, tab)
					// Made to be written: it opens being edited.
					if file.file.State == view.FileLoading {
						file.editOnLoad = true
					}
				}
			}
		})
	})
}

// browseReread lists the tab's folders anew, after a write.
func (a *App) browseReread(tab *browseTab) {
	a.readBrowse(tab, false)
	a.refreshBrowseTree(tab, false)
}

// filesRenamed lets the file tabs open on old, or on what is under it, follow
// to its new name.
func (a *App) filesRenamed(old, target string) {
	for _, registered := range a.rightTabs {
		tab, ok := registered.(*fileTab)
		if !ok {
			continue
		}
		p := tab.file.Path
		if p != old && !strings.HasPrefix(p, old+"/") {
			continue
		}
		p = target + strings.TrimPrefix(p, old)
		tab.file.Path = p
		if tab.image != nil {
			tab.image.Path = p
		}
		right := a.rightPane(tab.owner)
		for i := range right.Tabs {
			if right.Tabs[i].ID == tab.id {
				right.Tabs[i].Title = path.Base(p)
			}
		}
		if tab.stop != nil {
			tab.stop()
			tab.stop = nil
		}
		// Read anew for what goes by the name, as its language; a text
		// being edited stays as it is.
		if tab.file.Edit == nil {
			a.readFile(tab, false)
		}
		a.subscribeFile(tab, a.current)
	}
}

// browseFail shows a write that did not start on the tab's line, unless a
// removal runs there, whose line it would take.
func (a *App) browseFail(tab *browseTab, op view.BrowseOp) {
	if cur := tab.browse.Op; cur != nil && cur.State == view.BrowseOpRunning {
		return
	}
	op.State = view.BrowseOpFailed
	tab.browse.Op = &op
}

// browseOpOf names what a removal of items tells of: the one entry, or how
// many.
func browseOpOf(items []view.BrowseItem) view.BrowseOp {
	op := view.BrowseOp{Kind: view.BrowseOpRemove, Count: len(items)}
	if len(items) == 1 {
		op.Name = path.Base(items[0].Path)
	}
	return op
}

// browseRemoveAsk opens the dialog before removing items, the entries as
// the list showed them at the click. Removing is serve's (protocol §6.24):
// without it nothing is asked.
func (a *App) browseRemoveAsk(tab *browseTab, items []view.BrowseItem) {
	b := tab.browse
	if len(items) == 0 || len(items) > proto.MaxFSRunItems {
		return
	}
	for _, it := range items {
		if !serverPath(it.Path) || path.Clean(it.Path) != it.Path || it.Path == "/" {
			return
		}
	}
	if b.Op != nil && b.Op.State == view.BrowseOpRunning {
		// One removal a tab: its line says what runs.
		return
	}
	c := a.current
	switch {
	case c == nil || !a.live(c):
		op := browseOpOf(items)
		op.Problem = view.BrowseOffline
		a.browseFail(tab, op)
		return
	case c.serveClient() == nil:
		op := browseOpOf(items)
		op.Problem = view.BrowseNoHelper
		a.browseFail(tab, op)
		return
	}
	r := &view.BrowseRemove{Open: true, Items: slices.Clone(items)}
	b.Remove, tab.write.asked = r, r
	if len(items) != 1 || items[0].Kind != view.BrowseItemDir || c.files == nil {
		return
	}
	// How much the one folder holds at its top, for the dialog.
	dir := items[0].Path
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		_, total, err := c.files.ReadDir(ctx, dir, 1)
		a.o.Platform.Post(func() {
			if err == nil && a.rightTabs[tab.id] == tab && b.Remove == r {
				r.Inside, r.Counted = total, true
			}
		})
	})
}

// browseRemove removes what the open dialog asked about, as a job of
// serve's: the line under the list tells of it.
func (a *App) browseRemove(tab *browseTab) {
	b := tab.browse
	r := tab.write.asked
	tab.write.asked = nil
	if r == nil || r != b.Remove || len(r.Items) == 0 || b.Op != nil && b.Op.State == view.BrowseOpRunning {
		return
	}
	c := a.current
	shown := browseOpOf(r.Items)
	if c == nil || !a.live(c) || c.serveClient() == nil {
		shown.Problem = view.BrowseOffline
		a.browseFail(tab, shown)
		return
	}
	b.ClearPicks()
	a.fsStart(tab, c, &shown, proto.FSRunParams{Op: proto.FSRunRemove, Items: fsItems(r.Items)})
}

// fsItems are items as fs.run takes them: each with the kind the list
// showed, which serve checks again.
func fsItems(items []view.BrowseItem) []proto.FSItem {
	out := make([]proto.FSItem, len(items))
	for i, it := range items {
		kind := proto.FSKindFile
		switch it.Kind {
		case view.BrowseItemDir:
			kind = proto.FSKindDir
		case view.BrowseItemLink:
			kind = proto.FSKindLink
		}
		out[i] = proto.FSItem{Path: it.Path, Kind: kind}
	}
	return out
}

// fsStart starts p as a job of serve's on c, op telling of it on the tab's
// line: a removal or a copy (protocol §6.24). UI thread.
func (a *App) fsStart(tab *browseTab, c *connection, op *view.BrowseOp, p proto.FSRunParams) {
	b := tab.browse
	serve := c.serveClient()
	op.State, op.Started = view.BrowseOpRunning, a.now()
	b.Op = op
	tab.write.job, tab.write.conn, tab.write.cancel = "", nil, false
	lost := c.fsLost
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		res, err := serve.FSRun(ctx, p)
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab || b.Op != op {
				return
			}
			if err != nil || !a.live(c) {
				op.State, op.Problem = view.BrowseOpFailed, view.BrowseOtherProblem
				if e, ok := proto.AsError(err); ok && e.Code == proto.CodeBusy {
					op.Problem = view.BrowseBusy
				} else if ok && e.Code == proto.CodeNotFound {
					// The folder a copy was to go in.
					op.Problem = view.BrowseGone
				} else if !a.live(c) {
					op.Problem = view.BrowseLost
				}
				a.logf("fs job failed to start (%s)", codeReason(err))
				return
			}
			if c.fsLost != lost {
				// Serve ended after answering: the job went with it.
				op.State, op.Problem = view.BrowseOpFailed, view.BrowseLost
				return
			}
			tab.write.job, tab.write.conn = res.Job, c
			if a.fsJobs == nil {
				a.fsJobs = map[string]*browseTab{}
			}
			a.fsJobs[res.Job] = tab
			if early, ok := a.fsEarly[res.Job]; ok {
				delete(a.fsEarly, res.Job)
				a.fsJob(c, early)
				return
			}
			if tab.write.cancel {
				a.browseOpCancel(tab)
			}
		})
	})
}

// fsJob is an fs.job (protocol §6.24): the tab of the job shows how far it
// is, and at its end what it left, and lists its folders anew. UI thread.
func (a *App) fsJob(c *connection, j proto.FSJob) {
	tab := a.fsJobs[j.Job]
	if tab == nil || tab.write.conn != c {
		// The end of a job before fs.run's answer: they race (chanb). Kept
		// until it comes, within reason.
		if j.State != proto.FSJobRunning && a.live(c) {
			if a.fsEarly == nil {
				a.fsEarly = map[string]proto.FSJob{}
			}
			if len(a.fsEarly) < 16 {
				a.fsEarly[j.Job] = j
			}
		}
		return
	}
	b := tab.browse
	op := b.Op
	shown := a.rightTabs[tab.id] == tab && op != nil && op.State == view.BrowseOpRunning
	if j.State == proto.FSJobRunning {
		if shown {
			op.Entries, op.Bytes = max(op.Entries, j.Entries), max(op.Bytes, j.Bytes)
		}
		return
	}
	delete(a.fsJobs, j.Job)
	tab.write.job, tab.write.conn, tab.write.cancel = "", nil, false
	// Never the paths: only how it went.
	a.logf("fs job %s ended: %s, %d left", j.Op, j.State, j.Failed)
	if !shown {
		return
	}
	op.Entries, op.Bytes = max(op.Entries, j.Entries), max(op.Bytes, j.Bytes)
	if len(j.Made) > 0 {
		// The cursor goes to the first of what a copy made.
		a.browseSelect(tab, j.Made[0])
	}
	switch j.State {
	case proto.FSJobDone:
		b.Op = nil
		if j.Skipped > 0 {
			// It went as asked, but not all of it was for copying.
			op.State, op.Skipped = view.BrowseOpNoted, j.Skipped
			b.Op = op
		}
	case proto.FSJobCanceled:
		op.State = view.BrowseOpCanceled
	default:
		op.State = view.BrowseOpFailed
		if j.Reason == proto.FSJobTimeout {
			op.Problem = view.BrowseTimeout
		}
		op.Failed = max(j.Failed, len(j.Failures))
		if op.Failed == 0 && op.Problem == view.BrowseOK {
			op.Problem = view.BrowseOtherProblem
		}
		for i, f := range j.Failures {
			why := browseFailure(f.Reason)
			if i == 0 {
				op.FailedWhy = why
			} else if why != op.FailedWhy {
				op.FailedWhy = view.BrowseFailMixed
			}
			if i < 3 {
				op.Failures = append(op.Failures, browseShownPath(b.Dir, f.Path))
			}
		}
	}
	a.browseReread(tab)
}

func browseFailure(reason string) view.BrowseFailure {
	switch reason {
	case proto.FSFailChanged:
		return view.BrowseFailChanged
	case proto.FSFailMount:
		return view.BrowseFailMount
	case proto.FSFailProtected:
		return view.BrowseFailProtected
	case proto.FSFailPermission:
		return view.BrowseFailPermission
	case proto.FSFailBusy:
		return view.BrowseFailInUse
	case proto.FSFailExists:
		return view.BrowseFailExists
	case proto.FSFailInside:
		return view.BrowseFailInside
	case proto.FSFailSpecial:
		return view.BrowseFailSpecial
	case proto.FSFailSpace:
		return view.BrowseFailSpace
	}
	return view.BrowseFailMixed
}

// browseShownPath writes p from dir, the folder shown, when it is under it.
func browseShownPath(dir, p string) string {
	if rest, ok := strings.CutPrefix(p, strings.TrimSuffix(dir, "/")+"/"); ok && rest != "" {
		return rest
	}
	return p
}

// fsJobsLost ends the removals on c, whose serve ended before they did: how
// far they got is not known. UI thread.
func (a *App) fsJobsLost(c *connection) {
	c.fsLost++
	for id, tab := range a.fsJobs {
		if tab.write.conn != c {
			continue
		}
		delete(a.fsJobs, id)
		tab.write.job, tab.write.conn, tab.write.cancel = "", nil, false
		if op := tab.browse.Op; op != nil && op.State == view.BrowseOpRunning {
			op.State, op.Problem = view.BrowseOpFailed, view.BrowseLost
		}
	}
	clear(a.fsEarly)
}

// browseOpCancel stops the tab's removal; it then ends as canceled. Before
// fs.run has answered with its ID, it is stopped as soon as it does.
func (a *App) browseOpCancel(tab *browseTab) {
	if tab.write.stop != nil {
		// A move or an upload, the terminal's own.
		tab.write.stopped = true
		tab.write.stop()
		return
	}
	id, c := tab.write.job, tab.write.conn
	if op := tab.browse.Op; id == "" && op != nil && op.State == view.BrowseOpRunning {
		tab.write.cancel = true
		return
	}
	if id == "" || c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve := c.serveClient()
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		if err := serve.FSCancel(ctx, id); err != nil {
			a.logf("fs cancel failed (%s)", codeReason(err))
		}
	})
}

// browseChmod sets the nine permission bits of the entry at p, not of what
// is in it.
func (a *App) browseChmod(tab *browseTab, p string, perm uint32) {
	if !serverPath(p) || perm&^0o777 != 0 {
		return
	}
	p = path.Clean(p)
	failed := view.BrowseOp{Kind: view.BrowseOpChmod, Count: 1, Name: path.Base(p)}
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		failed.Problem = view.BrowseOffline
		a.browseFail(tab, failed)
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		err := c.files.Chmod(ctx, p, fs.FileMode(perm))
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab {
				return
			}
			if err != nil {
				a.logf("browser chmod failed (%s)", codeReason(err))
				failed.Problem = browseProblem(err)
				if errors.Is(err, fsx.ErrLink) {
					failed.Problem = view.BrowseOtherProblem
				}
				a.browseFail(tab, failed)
				return
			}
			a.browseReread(tab)
		})
	})
}
