package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const browseGitInterval = 3 * time.Second

type browseTab struct {
	rightTabState
	browse                     *view.Browse
	user                       bool // whether the current navigation was requested by the user
	connection                 *connection
	generation, readGeneration uint64
	stop, slow, gitTimer       func()
	gitTimerGeneration         uint64
	gitBusy, gitPending        bool
	gitNext                    time.Time
	gitChanges                 map[string]proto.GitChange
	tree                       map[string]*browseTreeDir
	treeOpened                 map[string]uint64
	treeSequence               uint64
	treeNext                   time.Time
	write                      browseWrite
	reads                      browseReads
}

// browseReads keeps one listing of a directory out at a time. A change heard
// while it is out owes one more read after it, instead of abandoning it: a
// directory that changes faster than it can be listed, as ~/.claude does with
// several agents writing to it, never showed. UI thread.
type browseReads struct {
	out   bool
	of    uint64 // the tab generation of the read out
	again bool
}

// wait reports whether a read of generation is out; then one more is owed.
func (r *browseReads) wait(generation uint64) bool {
	if r.out && r.of == generation {
		r.again = true
		return true
	}
	return false
}

func (r *browseReads) begin(generation uint64) { r.out, r.of, r.again = true, generation, false }

// end takes back the read of generation and reports whether one more is owed.
func (r *browseReads) end(generation uint64) bool {
	if !r.out || r.of != generation {
		return false
	}
	again := r.again
	r.out, r.again = false, false
	return again
}

func (tab *browseTab) stopGitTimer() {
	tab.gitTimerGeneration++
	if tab.gitTimer != nil {
		tab.gitTimer()
		tab.gitTimer = nil
	}
}

func (tab *browseTab) release(_ *App) {
	tab.generation++
	tab.releaseBrowseTree()
	for _, stop := range []func(){tab.stop, tab.slow} {
		if stop != nil {
			stop()
		}
	}
	tab.stop, tab.slow, tab.connection = nil, nil, nil
	tab.gitPending = false
	tab.stopGitTimer()
}

func serverPath(p string) bool {
	return path.IsAbs(p) && !strings.ContainsRune(p, 0)
}

func (a *App) browseFor(owner string) *browseTab {
	for _, model := range a.rightPane(owner).Tabs {
		if tab, ok := a.rightTabs[model.ID].(*browseTab); ok {
			return tab
		}
	}
	return nil
}

// openBrowse is the user's opening the browser from outside the tabs
// (openedFrom).
func (a *App) openBrowse(owner, dir, selectName string) {
	if _, err := a.openBrowseTab(owner, dir, selectName, true); err == nil {
		a.rightPane(owner).ForgetOpeners()
	}
}

func (a *App) openBrowseTab(owner, dir, selectName string, user bool) (*browseTab, error) {
	if a.shutdown || !serverPath(dir) {
		return nil, proto.Errorf(proto.CodeNotReady, "file browser is unavailable")
	}
	a.AfterFrame()
	right := a.rightPane(owner)
	tab := a.browseFor(owner)
	existing := tab != nil
	if tab == nil {
		_, root := a.projectDirOf(owner)
		tab = &browseTab{rightTabState: rightTabState{id: a.nextTab("b", &a.nextBrowse), owner: owner}, browse: &view.Browse{Root: root, Home: a.serverHome}}
		if err := a.registerRightTab(tab, view.RightTab{ID: tab.id, Kind: view.TabBrowse, Agent: !user, Browse: tab.browse}); err != nil {
			return nil, err
		}
	} else if !user && tab.browse.Dir != path.Clean(dir) {
		for _, model := range right.Tabs {
			if model.ID == tab.id && model.Pinned {
				return nil, proto.Errorf(proto.CodeNotReady, "the file browser is pinned")
			}
		}
	}
	if user {
		right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == tab.id })
		a.m.Panes.RightHidden = false
		tab.auto = false
	}
	if selectName != "" {
		tab.browse.Select = selectName
		tab.browse.TreeSelect = path.Join(path.Clean(dir), selectName)
	}
	tab.user = user
	// Reveal in file browser keeps the tree where it is; anything else asks
	// for the directory itself, as its root.
	if user && existing && selectName != "" && a.revealBrowseTree(tab, dir) {
		return tab, nil
	}
	a.browseGo(tab, dir)
	return tab, nil
}

func (a *App) browseProject(dir string) {
	owner := a.m.Shown
	if owner == unownedOwner || !serverPath(dir) {
		return
	}
	a.openBrowse(owner, dir, "")
	if tab := a.browseFor(owner); tab != nil {
		tab.browse.Root = path.Clean(dir)
	}
}

func (a *App) browseGo(tab *browseTab, dir string) {
	if !serverPath(dir) {
		return
	}
	tab.release(a)
	tab.tree, tab.browse.Subdirs = nil, nil
	tab.treeNext = time.Time{}
	b := tab.browse
	b.Dir, b.Home = path.Clean(dir), a.serverHome
	if b.Edit != nil && !b.Edit.Busy {
		// A name half typed is of the folder left.
		b.Edit = nil
	}
	b.State, b.Failure, b.Skeleton = view.BrowseLoading, "", false
	b.Entries, b.Total, b.Git, b.OtherWorktree, tab.gitChanges = nil, 0, nil, nil, nil
	tab.gitNext = time.Time{}
	right := a.rightPane(tab.owner)
	for i := range right.Tabs {
		if right.Tabs[i].ID == tab.id {
			right.Tabs[i].Title = path.Base(b.Dir)
		}
	}
	generation := tab.generation
	tab.slow = a.after(300*time.Millisecond, func() {
		if a.rightTabs[tab.id] == tab && tab.generation == generation && b.State == view.BrowseLoading {
			b.Skeleton = true
		}
	})
	a.subscribeBrowse(tab, a.current)
	a.readBrowse(tab, true)
}

func browseError(err error) view.BrowseState {
	switch {
	case errors.Is(err, fsx.ErrPermission):
		return view.BrowseNoPermission
	case errors.Is(err, fsx.ErrNotFound):
		return view.BrowseNotFound
	case errors.Is(err, fsx.ErrNoSFTP):
		return view.BrowseNoSFTP
	default:
		return view.BrowseFailed
	}
}

func directory(info fsx.Info) bool {
	return info.Kind == fsx.Dir || info.Kind == fsx.Symlink && info.TargetErr == nil && info.TargetKind == fsx.Dir
}

func browseEntries(infos []fsx.Info) []view.Entry {
	entries := make([]view.Entry, 0, len(infos))
	for _, info := range infos {
		entries = append(entries, view.Entry{Name: info.Name, Dir: directory(info), Link: info.Kind == fsx.Symlink,
			Hidden: strings.HasPrefix(info.Name, "."), Size: info.Size, Time: info.ModTime, Perm: uint32(info.Mode.Perm())})
	}
	slices.SortFunc(entries, func(a, b view.Entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return compareBrowseNames(a.Name, b.Name)
	})
	return entries
}

func compareBrowseNames(a, b string) int {
	if cmp := strings.Compare(strings.ToLower(a), strings.ToLower(b)); cmp != 0 {
		return cmp
	}
	return strings.Compare(a, b)
}

// A listing validates its own path first so a file passed as a directory can
// use the regular file opener, including its checks for special files.
func loadBrowse(ctx context.Context, client *fsx.Client, dir string) ([]fsx.Info, int, bool, error) {
	info, err := client.Stat(ctx, dir)
	if err != nil {
		return nil, 0, false, err
	}
	if info.Kind == fsx.Symlink && info.TargetErr != nil {
		return nil, 0, false, info.TargetErr
	}
	if !directory(info) {
		return nil, 0, true, nil
	}
	infos, total, err := client.ReadDir(ctx, dir, 2000)
	return infos, total, false, err
}

func (a *App) readBrowse(tab *browseTab, initial bool) {
	if tab.reads.wait(tab.generation) {
		return
	}
	tab.readGeneration++
	generation, readGeneration, dir := tab.generation, tab.readGeneration, tab.browse.Dir
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		if initial {
			tab.browse.State, tab.browse.Skeleton = view.BrowseFailed, false
		}
		return
	}
	tab.reads.begin(generation)
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		infos, total, file, err := loadBrowse(ctx, c.files, dir)
		entries := browseEntries(infos)
		a.o.Platform.Post(func() {
			// The read owed goes out after this result is in place.
			again := tab.reads.end(generation)
			defer func() {
				if again && a.rightTabs[tab.id] == tab && tab.generation == generation {
					a.readBrowse(tab, false)
				}
			}()
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation || tab.readGeneration != readGeneration {
				return
			}
			if file && initial {
				a.destroyRightTab(tab.id)
				file, err := a.openFileTab(tab.owner, dir, 0, tab.user)
				if err == nil && file.at.IsZero() {
					file.agent, file.dir, file.at = tab.agent, tab.dir, tab.at
					if file.owner == unownedOwner {
						a.syncUnowned()
					}
				}
				return
			}
			b := tab.browse
			if tab.slow != nil {
				tab.slow()
				tab.slow = nil
			}
			b.Skeleton = false
			if file {
				b.State, b.Failure = view.BrowseNotFound, ""
				a.syncBrowseTree(tab)
				return
			}
			if err != nil {
				if initial || b.State == view.BrowseLoading {
					b.State, b.Failure = browseError(err), ""
				}
				a.requestBrowseGit(tab)
				a.syncBrowseTree(tab)
				return
			}
			b.Entries, b.Total, b.State, b.Failure = entries, total, view.BrowseLoaded, ""
			a.subscribeBrowse(tab, c)
			applyBrowseGit(b, tab.gitChanges)
			a.markBrowseIgnored(tab, c)
			a.syncBrowseTree(tab)
			a.requestBrowseGit(tab)
		})
	})
}

func (a *App) subscribeBrowse(tab *browseTab, c *connection) {
	if c == nil || !a.live(c) || c.files == nil {
		return
	}
	if tab.connection == c && tab.stop != nil {
		if w := c.watches[tab.browse.Dir]; w != nil {
			if w.failed {
				w.failed = false
				a.startWatch(c, w)
			}
			return
		}
	}
	if tab.stop != nil {
		tab.stop()
	}
	tab.connection = c
	generation := tab.generation
	tab.stop = a.watchDir(c, tab.browse.Dir, func(e chanb.FSEvent) {
		if a.rightTabs[tab.id] != tab || tab.generation != generation || !a.live(c) {
			return
		}
		if e.Ended {
			if tab.stop != nil {
				tab.stop()
				tab.stop = nil
			}
			tab.connection = nil
		}
		if e.Overflow || e.Ended || len(e.Paths) > 0 {
			a.readBrowse(tab, false)
		}
	})
}

func (a *App) browsesDisconnected(c *connection) {
	a.fsJobsLost(c)
	for _, registered := range a.rightTabs {
		if tab, ok := registered.(*browseTab); ok && (tab.connection == c || a.current == c) {
			tab.release(a)
		}
	}
}

func (a *App) browsesReady(c *connection) {
	for _, registered := range a.rightTabs {
		if tab, ok := registered.(*browseTab); ok {
			replaced := tab.connection != c
			tab.browse.Home = a.serverHome
			a.subscribeBrowse(tab, c)
			if replaced {
				tab.releaseBrowseTree()
				a.readBrowse(tab, false)
				a.refreshBrowseTree(tab, false)
				a.syncBrowseTree(tab)
			} else if tab.browse.State == view.BrowseLoaded {
				a.requestBrowseGit(tab)
			}
		}
	}
}

func (a *App) browseAction(act view.Action) {
	tab, _ := a.rightTabs[act.Tab].(*browseTab)
	if tab == nil {
		return
	}
	if act.Kind != view.DoBrowseRefresh {
		tab.auto = false
	}
	switch act.Kind {
	case view.DoBrowseGo:
		if !serverPath(act.Path) {
			return
		}
		tab.user = true
		tab.browse.TreeSelect = ""
		a.browseGo(tab, act.Path)
	case view.DoBrowseOpen:
		a.statBrowsePath(tab, act.Path, act.Name)
	case view.DoBrowseRefresh:
		tab.gitNext = time.Time{}
		tab.stopGitTimer()
		a.readBrowse(tab, false)
		a.refreshBrowseTree(tab, false)
	case view.DoBrowseExpand:
		if serverPath(act.Path) && browseTreeWithin(tab.browse.Dir, act.Path) && path.Clean(act.Path) != tab.browse.Dir {
			a.expandBrowseTree(tab, path.Clean(act.Path))
			a.syncBrowseTree(tab)
		}
	case view.DoBrowseCollapse:
		delete(tab.browse.Expanded, path.Clean(act.Path))
		a.syncBrowseTree(tab)
	case view.DoBrowseCollapseAll:
		clear(tab.browse.Expanded)
		a.syncBrowseTree(tab)
	case view.DoBrowseTermDir:
		a.browseTermDir(tab)
	}
}

func (a *App) statBrowsePath(tab *browseTab, p, where string) {
	started := a.now()
	c := a.current
	if !serverPath(p) || c == nil || !a.live(c) || c.files == nil {
		return
	}
	generation := tab.generation
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		info, err := c.files.Stat(ctx, p)
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation {
				return
			}
			if err != nil {
				a.linkToasts = append(a.linkToasts, linkToast{})
			} else if directory(info) {
				tab.user = true
				a.browseGo(tab, p)
			} else {
				a.openUserFile(tab.owner, p, 0, tab, where, started)
			}
		})
	})
}

func (a *App) browseTermDir(tab *browseTab) {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		a.logf("terminal directory unavailable")
		return
	}
	params := proto.PathResolveParams{Text: "."}
	if a.tmux != nil {
		for _, session := range a.tmux.Sessions {
			if session.Name == tab.owner {
				if pane, _ := sessionPanes(session); pane != nil {
					id := pane.ID
					params.Pane = &id
				}
				break
			}
		}
	}
	if params.Pane == nil {
		a.logf("terminal directory unavailable")
		return
	}
	generation, serve := tab.generation, c.serveClient()
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := serve.PathResolve(ctx, params)
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation {
				return
			}
			if err != nil || result.Path == nil || !serverPath(*result.Path) || result.Kind != "dir" {
				a.logf("terminal directory resolution failed")
				return
			}
			tab.user = true
			if a.revealBrowseTree(tab, *result.Path) {
				if dir := path.Clean(*result.Path); dir != tab.browse.Dir {
					tab.browse.TreeSelect = dir
				}
				return
			}
			a.browseGo(tab, *result.Path)
		})
	})
}

// openServerPath is the stat handoff for the tab menu's resolved input.
func (a *App) openServerPath(owner, p string, from rightTab) {
	started := a.now()
	missing := func() { a.linkToasts = append(a.linkToasts, linkToast{}) }
	c := a.current
	if a.shutdown {
		return
	}
	if !serverPath(p) || c == nil || !a.live(c) || c.files == nil {
		missing()
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		info, err := c.files.Stat(ctx, p)
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			if err != nil || info.Kind == fsx.Symlink && info.TargetErr != nil {
				missing()
			} else if directory(info) {
				// The right island in sight, for a link of a doc of the center.
				a.openBrowse(a.rightFor(owner, from), p, "")
			} else {
				a.openUserFile(owner, p, 0, from, view.OpenInAsk, started)
			}
		})
	})
}

func (a *App) requestBrowseGit(tab *browseTab) {
	tab.gitPending = true
	a.startBrowseGit(tab)
}

func (a *App) startBrowseGit(tab *browseTab) {
	c := a.current
	if !tab.gitPending || tab.gitBusy || c == nil || !a.live(c) || c.files == nil {
		return
	}
	serve := c.serveClient()
	if serve == nil {
		return
	}
	if _, ready := serve.Hello(); !ready {
		return
	}
	if delay := tab.gitNext.Sub(a.now()); delay > 0 {
		if tab.gitTimer == nil {
			epoch := tab.gitTimerGeneration
			tab.gitTimer = a.after(delay, func() {
				if a.rightTabs[tab.id] == tab && tab.gitTimerGeneration == epoch {
					tab.gitTimer = nil
					a.startBrowseGit(tab)
				}
			})
		}
		return
	}
	tab.stopGitTimer()
	tab.gitBusy, tab.gitPending, tab.gitNext = true, false, a.now().Add(browseGitInterval)
	generation, dir := tab.generation, tab.browse.Dir
	entries := slices.Clone(tab.browse.Entries)
	a.worker(func() {
		// Navigation abandons the result, never the shared channel B call.
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := serve.GitChanges(ctx, proto.GitChangesParams{Repo: dir})
		var changes map[string]proto.GitChange
		var summary *view.BrowseGit
		var other *view.DiffWorktree
		var rawWorktrees *proto.GitWorktreesResult
		listed := false
		if err == nil {
			changes, summary = browseGitChanges(result)
			summary.Last = browseGitLast(ctx, c.files, dir, entries, changes)
			worktrees, cancelList := context.WithTimeout(c.ctx, chanb.CallTimeout)
			defer cancelList()
			if r, listErr := serve.GitWorktrees(worktrees, proto.GitWorktreesParams{Repo: dir}); listErr == nil {
				cleaned := cleanWorktrees(r)
				rawWorktrees = &cleaned
				other, listed = otherWorktree(cleaned), true
			}
		}
		a.o.Platform.Post(func() {
			tab.gitBusy = false
			if a.rightTabs[tab.id] != tab {
				return
			}
			if a.live(c) && tab.generation == generation {
				if rawWorktrees != nil {
					a.noteRepoWorktrees(c, dir, *rawWorktrees)
				}
				missing := false
				if pe, ok := proto.AsError(err); ok {
					missing = pe.Code == proto.CodeNotFound || pe.Code == proto.CodeUnsupported
				}
				if err == nil || missing {
					tab.gitChanges, tab.browse.Git = changes, summary
					applyBrowseGit(tab.browse, changes)
					// A listing that failed leaves the banner as it was.
					if listed || err != nil {
						tab.browse.OtherWorktree = other
					}
				}
			}
			a.startBrowseGit(tab)
		})
	})
}

// otherWorktree is the worktree the browser's banner goes to (§9.11.5): of
// the others with changes, the earliest made, so that several lead to the
// same one until it comes clean. r is cleaned; nil when none has changes.
func otherWorktree(r proto.GitWorktreesResult) *view.DiffWorktree {
	changed := slices.DeleteFunc(slices.Clone(r.Worktrees), func(w proto.GitWorktree) bool {
		return w.Path == r.Current || w.Changes == nil || *w.Changes <= 0
	})
	if r.Current == "" || len(changed) == 0 {
		return nil
	}
	first := diffWorktree(slices.MinFunc(changed, compareWorktreeAge))
	return &first
}

// compareWorktreeAge orders worktrees by when they were made. The main worktree
// comes first, being where the others were made from; one whose time is not
// known comes last, and ties stay in the listing's order.
func compareWorktreeAge(a, b proto.GitWorktree) int {
	age := func(w proto.GitWorktree) (int, time.Time) {
		if w.Main {
			return 0, time.Time{}
		}
		made, err := time.Parse(time.RFC3339, w.CreatedAt)
		if err != nil {
			return 2, time.Time{}
		}
		return 1, made
	}
	rankA, madeA := age(a)
	rankB, madeB := age(b)
	if rankA != rankB {
		return rankA - rankB
	}
	return madeA.Compare(madeB)
}

// shownBrowse is the file browser the window shows, nil while it shows none.
// UI thread.
func (a *App) shownBrowse() *browseTab {
	right := &a.m.Right
	if a.m.Panes.RightHidden || right.Inbox || right.Chosen < 0 || right.Chosen >= len(right.Tabs) {
		return nil
	}
	tab, _ := a.rightTabs[right.Tabs[right.Chosen].ID].(*browseTab)
	return tab
}

// refreshShownBrowse looks at the repository again for the browser the window
// shows. Its watch sees only the directory it lists, not the rest of the tree
// nor the other worktrees: an agent's report is what tells of those (§9.11.5).
// UI thread.
func (a *App) refreshShownBrowse() {
	if tab := a.shownBrowse(); tab != nil && tab.browse.State == view.BrowseLoaded {
		a.requestBrowseGit(tab)
		if !a.now().Before(tab.treeNext) {
			tab.treeNext = a.now().Add(browseGitInterval)
			a.refreshBrowseTree(tab, true)
		}
	}
}

// syncBrowseShown looks again as a browser comes to show, after what it did
// not hear of while behind. Runs at the end of every frame. UI thread.
func (a *App) syncBrowseShown() {
	if a.browseTreeSeen != a.m.Settings.BrowseTree {
		a.browseTreeSeen = a.m.Settings.BrowseTree
		for _, registered := range a.rightTabs {
			if tab, ok := registered.(*browseTab); ok {
				a.syncBrowseTree(tab)
			}
		}
	}
	if tab := a.shownBrowse(); tab != a.browseSeen {
		old := a.browseSeen
		a.browseSeen = tab
		if old != nil {
			a.syncBrowseTree(old)
		}
		if tab != nil {
			a.syncBrowseTree(tab)
			a.refreshBrowseTree(tab, false)
			tab.treeNext = a.now().Add(browseGitInterval)
		}
		a.refreshShownBrowse()
	}
}

func browseGitChanges(result proto.GitChangesResult) (map[string]proto.GitChange, *view.BrowseGit) {
	changes := make(map[string]proto.GitChange)
	if serverPath(result.Root) {
		for _, f := range result.Files {
			// Treat paths from git as untrusted, just like SFTP names.
			if f.Path == "" || path.IsAbs(f.Path) || strings.ContainsRune(f.Path, 0) || slices.Contains(strings.Split(f.Path, "/"), "..") || len(f.Status) != 1 || !strings.Contains("MADR?", f.Status) {
				continue
			}
			p := path.Join(result.Root, f.Path)
			if old, ok := changes[p]; !ok || !f.Staged || old.Staged {
				changes[p] = f
			}
		}
	}
	summary := &view.BrowseGit{Changes: len(changes)}
	for _, f := range changes {
		switch f.Status {
		case "M":
			summary.Modified++
		case "A":
			summary.Added++
		case "D":
			summary.Deleted++
		case "R":
			summary.Renamed++
		case "?":
			summary.Untracked++
		}
	}
	return changes, summary
}

func applyBrowseGit(b *view.Browse, changes map[string]proto.GitChange) {
	applyBrowseEntriesGit(b.Dir, b.Entries, changes)
	for dir, listing := range b.Subdirs {
		applyBrowseEntriesGit(dir, listing.Entries, changes)
	}
}

func applyBrowseEntriesGit(dir string, entries []view.Entry, changes map[string]proto.GitChange) {
	changedDirs := make(map[string]bool)
	prefix := strings.TrimSuffix(dir, "/") + "/"
	for changed := range changes {
		if rel, ok := strings.CutPrefix(changed, prefix); ok {
			if name, _, nested := strings.Cut(rel, "/"); nested {
				changedDirs[name] = true
			}
		}
	}
	for i := range entries {
		e := &entries[i]
		e.Git, e.Changed = 0, e.Dir && changedDirs[e.Name]
		if f, ok := changes[path.Join(dir, e.Name)]; ok {
			e.Git = f.Status[0]
		}
	}
}

func browseGitLast(ctx context.Context, client *fsx.Client, dir string, entries []view.Entry, changes map[string]proto.GitChange) time.Time {
	known := make(map[string]time.Time)
	for _, entry := range entries {
		known[path.Join(dir, entry.Name)] = entry.Time
	}
	paths := make([]string, 0, len(changes))
	for p, f := range changes {
		if f.Status != "D" {
			paths = append(paths, p)
		}
	}
	// git.changes has no mtimes: rank cached entries newest first and use
	// stable path order for unknown ones, with at most 20 extra stat calls.
	slices.SortFunc(paths, func(a, b string) int {
		if cmp := known[b].Compare(known[a]); cmp != 0 {
			return cmp
		}
		return strings.Compare(a, b)
	})
	var last time.Time
	stats := 0
	for _, p := range paths {
		mtime, ok := known[p]
		if !ok && stats < 20 {
			stats++
			if info, err := client.Stat(ctx, p); err == nil {
				mtime = info.ModTime
			}
		}
		if mtime.After(last) {
			last = mtime
		}
	}
	return last
}

// markBrowseIgnored ties ignored flags to this root listing. UI thread.
func (a *App) markBrowseIgnored(tab *browseTab, c *connection) {
	generation, readGeneration := tab.generation, tab.readGeneration
	a.markBrowseEntriesIgnored(tab, c, tab.browse.Dir, tab.browse.Entries, func() bool {
		return tab.generation == generation && tab.readGeneration == readGeneration
	})
}

// markBrowseEntriesIgnored only updates the listing that was queried. UI thread.
func (a *App) markBrowseEntriesIgnored(tab *browseTab, c *connection, dir string, entries []view.Entry, current func() bool) {
	serve := c.serveClient()
	if serve == nil || len(entries) == 0 {
		return
	}
	hello, ready := serve.Hello()
	if !ready || !hello.Git.Available {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	a.worker(func() {
		// Navigation abandons the result, never the shared channel B call.
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := serve.GitIgnored(ctx, proto.GitIgnoredParams{Dir: dir, Names: names})
		if err != nil {
			return
		}
		ignored := make(map[string]bool, len(result.Ignored))
		for _, name := range result.Ignored {
			if name != ".git" {
				ignored[name] = true
			}
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || !current() {
				return
			}
			for i := range entries {
				entries[i].Ignored = ignored[entries[i].Name]
			}
		})
	})
}
