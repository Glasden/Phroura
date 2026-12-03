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
	"phroura/internal/ui/view"
)

const browseTreeWatches = 8

// browseTreeDir holds the lifetime of one visible expanded directory. UI thread.
type browseTreeDir struct {
	listing        *view.BrowseDir
	readGeneration uint64
	reads          browseReads
	stop, slow     func()
}

func (dir *browseTreeDir) release() {
	for _, stop := range []func(){dir.stop, dir.slow} {
		if stop != nil {
			stop()
		}
	}
	dir.stop, dir.slow = nil, nil
}

// releaseBrowseTree leaves the last listings visible during disconnection.
// The caller invalidates in-flight reads through tab.generation. UI thread.
func (tab *browseTab) releaseBrowseTree() {
	for _, dir := range tab.tree {
		dir.release()
	}
}

func browseTreeWithin(root, dir string) bool {
	if !serverPath(root) || !serverPath(dir) {
		return false
	}
	root, dir = path.Clean(root), path.Clean(dir)
	return root == dir || strings.HasPrefix(dir, strings.TrimSuffix(root, "/")+"/")
}

// expandBrowseTree remembers intent and watch priority even outside the root.
// UI thread.
func (a *App) expandBrowseTree(tab *browseTab, dir string) {
	if tab.browse.Expanded == nil {
		tab.browse.Expanded = make(map[string]bool)
	}
	if tab.treeOpened == nil {
		tab.treeOpened = make(map[string]uint64)
	}
	tab.treeSequence++
	tab.browse.Expanded[dir], tab.treeOpened[dir] = true, tab.treeSequence
}

// revealBrowseTree keeps a loaded root when a user reveals a path inside it.
// UI thread.
func (a *App) revealBrowseTree(tab *browseTab, dir string) bool {
	b := tab.browse
	if !a.m.Settings.BrowseTree || b.State != view.BrowseLoaded || !browseTreeWithin(b.Dir, dir) {
		return false
	}
	dirs := []string{}
	for dir = path.Clean(dir); dir != b.Dir; dir = path.Dir(dir) {
		dirs = append(dirs, dir)
	}
	for _, dir := range slices.Backward(dirs) {
		a.expandBrowseTree(tab, dir)
	}
	a.syncBrowseTree(tab)
	return true
}

// syncBrowseTree reconciles visible listings and their bounded subscriptions.
// Expansion intent survives navigation, collapse and switching modes. UI thread.
func (a *App) syncBrowseTree(tab *browseTab) {
	b := tab.browse
	wanted := make(map[string]bool)
	var visit func(string, []view.Entry)
	visit = func(parent string, entries []view.Entry) {
		for _, entry := range entries {
			dir := path.Join(parent, entry.Name)
			if !entry.Dir || !b.Expanded[dir] || wanted[dir] {
				continue
			}
			wanted[dir] = true
			if listing := b.Subdirs[dir]; listing != nil && listing.State == view.BrowseLoaded {
				visit(dir, listing.Entries)
			}
		}
	}
	if a.rightTabs[tab.id] == tab && a.m.Settings.BrowseTree && b.State == view.BrowseLoaded {
		visit(b.Dir, b.Entries)
	}
	for dir, state := range tab.tree {
		if !wanted[dir] {
			state.release()
			delete(tab.tree, dir)
			delete(b.Subdirs, dir)
		}
	}
	for dir := range wanted {
		if tab.tree[dir] != nil {
			continue
		}
		if tab.tree == nil {
			tab.tree = make(map[string]*browseTreeDir)
		}
		if b.Subdirs == nil {
			b.Subdirs = make(map[string]*view.BrowseDir)
		}
		listing := &view.BrowseDir{State: view.BrowseLoading}
		tab.tree[dir] = &browseTreeDir{listing: listing}
		b.Subdirs[dir] = listing
		a.readBrowseTree(tab, dir)
	}
	a.syncBrowseTreeWatches(tab)
}

// syncBrowseTreeWatches reserves at most eight watches for the shown browser.
// Root watches are independent and may share the same registration. UI thread.
func (a *App) syncBrowseTreeWatches(tab *browseTab) {
	c := a.current
	dirs := []string{}
	if a.shownBrowse() == tab && a.m.Settings.BrowseTree && c != nil && a.live(c) && c.files != nil {
		for dir, state := range tab.tree {
			if state.listing.State == view.BrowseLoaded {
				dirs = append(dirs, dir)
			}
		}
	}
	slices.SortFunc(dirs, func(left, right string) int {
		if l, r := tab.treeOpened[left], tab.treeOpened[right]; l != r {
			if l > r {
				return -1
			}
			return 1
		}
		return strings.Compare(left, right)
	})
	if len(dirs) > browseTreeWatches {
		dirs = dirs[:browseTreeWatches]
	}
	for dir, state := range tab.tree {
		if state.stop != nil && !slices.Contains(dirs, dir) {
			state.stop()
			state.stop = nil
		}
	}
	for _, dir := range dirs {
		state := tab.tree[dir]
		if state.stop != nil {
			if w := c.watches[dir]; w != nil && w.failed {
				w.failed = false
				a.startWatch(c, w)
			}
			continue
		}
		generation := tab.generation
		state.stop = a.watchDir(c, dir, func(e chanb.FSEvent) {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation || tab.tree[dir] != state {
				return
			}
			if e.Ended && state.stop != nil {
				state.stop()
				state.stop = nil
			}
			if e.Overflow || e.Ended || len(e.Paths) > 0 {
				a.readBrowseTree(tab, dir)
			}
		})
	}
}

// readBrowseTree reads on a worker and publishes only to the same visible
// directory and read generation, one read at a time (browseReads). Background
// failures keep old rows. UI thread.
func (a *App) readBrowseTree(tab *browseTab, dir string) {
	state, c := tab.tree[dir], a.current
	if state == nil || c == nil || !a.live(c) || c.files == nil || state.reads.wait(tab.generation) {
		return
	}
	state.readGeneration++
	generation, readGeneration := tab.generation, state.readGeneration
	current := func() bool {
		return tab.generation == generation && tab.tree[dir] == state && state.readGeneration == readGeneration
	}
	if state.listing.State == view.BrowseLoading && state.slow == nil {
		state.slow = a.after(300*time.Millisecond, func() {
			if a.live(c) && a.rightTabs[tab.id] == tab && tab.generation == generation && tab.tree[dir] == state && state.listing.State == view.BrowseLoading {
				state.listing.Skeleton = true
			}
		})
	}
	state.reads.begin(generation)
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		infos, total, file, err := loadBrowse(ctx, c.files, dir)
		entries := browseEntries(infos)
		a.o.Platform.Post(func() {
			again := state.reads.end(generation)
			defer func() {
				if again && a.rightTabs[tab.id] == tab && tab.generation == generation && tab.tree[dir] == state {
					a.readBrowseTree(tab, dir)
				}
			}()
			if !a.live(c) || a.rightTabs[tab.id] != tab || !current() {
				return
			}
			if state.slow != nil {
				state.slow()
				state.slow = nil
			}
			listing := state.listing
			listing.Skeleton = false
			switch {
			case file || errors.Is(err, fsx.ErrNotFound):
				listing.Entries, listing.Total, listing.State = nil, 0, view.BrowseNotFound
			case err != nil:
				if listing.State == view.BrowseLoading {
					listing.State = browseError(err)
				}
			default:
				listing.Entries, listing.Total, listing.State = entries, total, view.BrowseLoaded
				applyBrowseEntriesGit(dir, entries, tab.gitChanges)
				a.markBrowseEntriesIgnored(tab, c, dir, entries, current)
			}
			a.syncBrowseTree(tab)
		})
	})
}

// refreshBrowseTree optionally limits fallback reads to directories without a
// active watch; the caller owns throttling. UI thread.
func (a *App) refreshBrowseTree(tab *browseTab, unwatched bool) {
	if !a.m.Settings.BrowseTree {
		return
	}
	for dir, state := range tab.tree {
		watching := false
		if c := a.current; state.stop != nil && c != nil {
			if w := c.watches[dir]; w != nil {
				watching = w.id != ""
			}
		}
		if !unwatched || !watching {
			a.readBrowseTree(tab, dir)
		}
	}
}
