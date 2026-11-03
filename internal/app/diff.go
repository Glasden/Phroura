package app

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/chanb"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/view"
)

type diffTab struct {
	rightTabState
	diff                                        *view.Diff
	requestRepo, target                         string
	targetPending, listed                       bool
	connection                                  *connection
	generation, readGeneration, timerGeneration uint64
	stop, stopGit, timer                        func()
	busy, pending                               bool
	next                                        time.Time
	last                                        proto.GitChangesResult
	dirty                                       map[string]bool
	dirtyAll                                    bool
	bodyPath                                    string
	bodyStaged                                  bool
	reading                                     bool // the chosen file's versions are being read
	gitResolving                                bool // finding the git directory to watch
	// openSeq is when openDiff made the tab with its target, chosenSeq when
	// the user last chose in it or opened it on a target (App.diffSeq): a
	// tab merged late hands over its target only when it is the newer.
	openSeq, chosenSeq uint64
	filter             string // repository-relative agent path filter
}

func (tab *diffTab) stopTimer() {
	tab.timerGeneration++
	if tab.timer != nil {
		tab.timer()
		tab.timer = nil
	}
}

func (tab *diffTab) release(_ *App) {
	tab.generation++
	tab.readGeneration++
	tab.reading = false
	tab.gitResolving = false
	tab.stopTimer()
	if tab.stop != nil {
		tab.stop()
		tab.stop = nil
	}
	if tab.stopGit != nil {
		tab.stopGit()
		tab.stopGit = nil
	}
	tab.connection = nil
	tab.busy, tab.pending = false, false
	tab.next = time.Time{}
	tab.diff.Poll = 0
}

func (a *App) chooseDiffTab(tab *diffTab) {
	right := a.rightPane(tab.owner)
	right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == tab.id })
	a.m.Panes.RightHidden = false
}

// openDiff accepts server directories; target may be a file or directory.
func (a *App) openDiff(owner, dir, target string) {
	_, _ = a.openDiffTab(owner, dir, target, "HEAD", false, false)
}

func (a *App) openDiffTab(owner, dir, target, base string, staged, agent bool) (*diffTab, error) {
	if a.shutdown || !serverPath(dir) || target != "" && !serverPath(target) {
		return nil, proto.Errorf(proto.CodeNotReady, "diff view is unavailable")
	}
	dir = path.Clean(dir)
	a.AfterFrame()
	for _, model := range a.rightPane(owner).Tabs {
		if tab, ok := a.rightTabs[model.ID].(*diffTab); ok && (tab.diff.Repo == dir || tab.requestRepo == dir) {
			if !agent {
				base, staged = tab.diff.Base, tab.diff.Staged
			}
			if agent && model.Pinned && (tab.diff.Base != base || tab.diff.Staged != staged) {
				return nil, proto.Errorf(proto.CodeNotReady, "the diff view is pinned")
			}
			if tab.diff.Base != base || tab.diff.Staged != staged {
				tab.diff.Body = view.DiffBody{}
				tab.bodyPath = ""
			}
			if agent {
				tab.release(a)
			}
			tab.diff.Base, tab.diff.Staged, tab.filter = base, staged, ""
			a.diffSeq++
			tab.chosenSeq = a.diffSeq
			tab.target, tab.targetPending = target, true
			if !agent {
				a.chooseDiffTab(tab)
			}
			if tab.listed && !agent {
				a.applyDiffFiles(tab, nil, false)
				// Keep the user's target for the fresh list too; it may be absent from
				// this cached snapshot. Choosing a file explicitly cancels that intent.
				tab.targetPending = true
			}
			if !agent {
				a.requestDiff(tab)
			}
			return tab, nil
		}
	}
	a.diffSeq++
	tab := &diffTab{rightTabState: rightTabState{id: a.nextTab("d", &a.nextDiff), owner: owner}, requestRepo: dir,
		target: target, targetPending: true, diff: &view.Diff{State: view.DiffLoading, Base: base, Staged: staged, Chosen: -1},
		openSeq: a.diffSeq, chosenSeq: a.diffSeq}
	if err := a.registerRightTab(tab, view.RightTab{ID: tab.id, Kind: view.TabDiff, Agent: agent, Title: path.Base(dir), Diff: tab.diff}); err != nil {
		return nil, err
	}
	if !agent {
		a.chooseDiffTab(tab)
	}
	if !agent {
		a.requestDiff(tab)
	}
	return tab, nil
}

func (a *App) changesAction(act view.Action) {
	switch act.Kind {
	case view.DoOpenChanges:
		_, dir := a.groupOf(a.m.Shown)
		if a.m.Shown != "" {
			a.openDiff(a.m.Shown, dir, "")
		}
	case view.DoBrowseChanges, view.DoDownload:
		tab, _ := a.rightTabs[act.Tab].(*browseTab)
		if tab == nil {
			return
		}
		if act.Kind == view.DoDownload {
			a.downloadFile(act.Path)
			return
		}
		dir := tab.browse.Dir
		if act.Path != "" {
			if !serverPath(act.Path) {
				return
			}
			dir = path.Dir(act.Path)
			for _, entry := range tab.browse.Entries {
				if path.Join(tab.browse.Dir, entry.Name) == act.Path && entry.Dir {
					dir = act.Path
					break
				}
			}
		}
		a.openDiff(tab.owner, dir, act.Path)
	case view.DoDiffStaged, view.DoDiffChoose, view.DoDiffRetry, view.DoDiffBase, view.DoDiffAll:
		tab, _ := a.rightTabs[act.Tab].(*diffTab)
		if tab == nil {
			return
		}
		if act.Kind == view.DoDiffBase {
			base := act.Name
			if base == "" {
				base = "HEAD"
			}
			if base == tab.diff.Base || !proto.ValidGitRevision(base) {
				return
			}
			// As a new diff.open's base: the old body is of the old base.
			tab.diff.Base, tab.diff.Body, tab.bodyPath = base, view.DiffBody{}, ""
		}
		if act.Kind != view.DoDiffRetry {
			a.diffSeq++
			tab.chosenSeq = a.diffSeq
		}
		switch act.Kind {
		case view.DoDiffChoose:
			tab.targetPending = false
			a.readDiff(tab)
		case view.DoDiffStaged:
			if tab.listed {
				a.applyDiffFiles(tab, nil, false)
			}
			a.requestDiff(tab)
		case view.DoDiffBase:
			// Another question, not a refresh: no waiting for the next.
			tab.next = time.Time{}
			tab.stopTimer()
			a.requestDiff(tab)
		case view.DoDiffRetry:
			tab.next = time.Time{}
			tab.stopTimer()
			a.requestDiff(tab)
		case view.DoDiffAll:
			tab.filter = ""
			if tab.listed {
				a.applyDiffFiles(tab, nil, false)
			}
		}
	}
}

func diffError(err error) view.DiffState {
	if pe, ok := proto.AsError(err); ok {
		switch pe.Code {
		case proto.CodeNotFound:
			return view.DiffNotRepo
		case proto.CodeUnsupported:
			return view.DiffNoGit
		}
	}
	return view.DiffFailed
}

func diffFiles(result proto.GitChangesResult, staged bool) []view.DiffFile {
	var out []view.DiffFile
	indexes := make(map[string]int)
	for _, f := range result.Files {
		params := proto.GitFileVersionsParams{Repo: result.Root, Path: f.Path}
		if params.Validate() != nil || len(f.Status) != 1 || !strings.Contains("MADR?", f.Status) || staged && !f.Staged {
			continue
		}
		old := ""
		if f.OldPath != nil {
			params.Path = *f.OldPath
			if params.Validate() != nil {
				continue
			}
			old = path.Clean(*f.OldPath)
		}
		entry := view.DiffFile{Path: path.Clean(f.Path), Old: old, Status: f.Status[0], Staged: f.Staged, Added: max(0, f.Additions), Removed: max(0, f.Deletions)}
		if i, ok := indexes[entry.Path]; ok {
			if out[i].Staged && !entry.Staged {
				out[i] = entry
			}
		} else {
			indexes[entry.Path] = len(out)
			out = append(out, entry)
		}
	}
	return out
}

func selectedDiff(d *view.Diff) (view.DiffFile, bool) {
	if d.Chosen >= 0 && d.Chosen < len(d.Files) {
		return d.Files[d.Chosen], true
	}
	return view.DiffFile{}, false
}

func (a *App) applyDiffFiles(tab *diffTab, dirty map[string]bool, all bool) {
	d := tab.diff
	previous, hadPrevious := selectedDiff(d)
	d.Files = diffFiles(tab.last, d.Staged)
	d.Filter = ""
	if tab.filter != "" && tab.filter != "." {
		d.Filter = tab.filter
		d.Files = slices.DeleteFunc(d.Files, func(f view.DiffFile) bool { return f.Path != tab.filter && !strings.HasPrefix(f.Path, tab.filter+"/") })
	}
	d.Chosen = -1
	if tab.targetPending {
		target := path.Clean(tab.target)
		d.Chosen = slices.IndexFunc(d.Files, func(f view.DiffFile) bool { return path.Join(d.Repo, f.Path) == target })
		if d.Chosen < 0 && tab.target != "" {
			prefix := strings.TrimSuffix(target, "/") + "/"
			d.Chosen = slices.IndexFunc(d.Files, func(f view.DiffFile) bool { return strings.HasPrefix(path.Join(d.Repo, f.Path), prefix) })
		}
		tab.targetPending = false
	} else if hadPrevious {
		d.Chosen = slices.IndexFunc(d.Files, func(f view.DiffFile) bool { return f.Path == previous.Path && f.Staged == previous.Staged })
		if d.Chosen < 0 {
			// As Staged switches, the same file's other entry.
			d.Chosen = slices.IndexFunc(d.Files, func(f view.DiffFile) bool { return f.Path == previous.Path })
		}
	}
	if d.Chosen < 0 && len(d.Files) > 0 {
		d.Chosen = 0
	}
	chosen, ok := selectedDiff(d)
	if !ok {
		tab.readGeneration++
		tab.reading = false
		tab.bodyPath = ""
		d.Body = view.DiffBody{}
		return
	}
	if !hadPrevious || previous != chosen || all || dirty[chosen.Path] || chosen.Old != "" && dirty[chosen.Old] || tab.bodyPath != chosen.Path || tab.bodyStaged != chosen.Staged {
		a.readDiff(tab)
	}
}

func (a *App) requestDiff(tab *diffTab) {
	tab.pending = true
	a.startDiff(tab)
}

func (a *App) startDiff(tab *diffTab) {
	if !tab.pending || tab.busy {
		return
	}
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		if !tab.listed {
			tab.diff.State = view.DiffUnavailable
		}
		return
	}
	serve := c.serveClient()
	if _, ready := serve.Hello(); !ready {
		if !tab.listed {
			tab.diff.State = view.DiffUnavailable
		}
		return
	}
	if delay := tab.next.Sub(a.now()); delay > 0 {
		if tab.timer == nil {
			epoch := tab.timerGeneration
			tab.timer = a.after(delay, func() {
				if a.rightTabs[tab.id] == tab && tab.timerGeneration == epoch {
					tab.timer = nil
					a.startDiff(tab)
				}
			})
		}
		return
	}
	tab.stopTimer()
	tab.connection = c
	tab.busy, tab.pending, tab.next = true, false, a.now().Add(browseGitInterval)
	generation, repo, base := tab.generation, tab.requestRepo, tab.diff.Base
	if tab.diff.Repo != "" {
		repo = tab.diff.Repo
	}
	dirty, all := tab.dirty, tab.dirtyAll
	tab.dirty, tab.dirtyAll = nil, false
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := serve.GitChanges(ctx, proto.GitChangesParams{Repo: repo, Base: base})
		if err == nil && !serverPath(result.Root) {
			err = proto.Errorf(proto.CodeInternalError, "invalid repository root")
		}
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab || tab.generation != generation || !a.live(c) {
				return
			}
			tab.busy = false
			if err != nil {
				if !tab.listed {
					tab.diff.State = diffError(err)
				}
				// Retain invalidations for a later successful refresh.
				if tab.dirty == nil {
					tab.dirty = make(map[string]bool)
				}
				for p := range dirty {
					tab.dirty[p] = true
				}
				tab.dirtyAll = tab.dirtyAll || all
				a.logf("diff listing failed (%s)", codeReason(err))
			} else {
				result.Root = path.Clean(result.Root)
				if a.mergeDiff(tab, result.Root) {
					return
				}
				tab.last, tab.listed = result, true
				tab.diff.Repo, tab.diff.Branch, tab.diff.Truncated, tab.diff.State = result.Root, result.Branch, result.Truncated, view.DiffReady
				for i := range a.rightPane(tab.owner).Tabs {
					model := &a.rightPane(tab.owner).Tabs[i]
					if model.ID == tab.id {
						model.Title = path.Base(result.Root)
					}
				}
				a.applyDiffFiles(tab, dirty, all)
				a.subscribeDiff(tab, c)
			}
			a.startDiff(tab)
		})
	})
}

// Resolve an initially unknown repository root without creating duplicate tabs.
func (a *App) mergeDiff(tab *diffTab, root string) bool {
	for _, model := range a.rightPane(tab.owner).Tabs {
		existing, ok := a.rightTabs[model.ID].(*diffTab)
		if !ok || existing == tab || existing.diff.Repo != root {
			continue
		}
		pane := a.rightPane(tab.owner)
		selected := pane.Chosen >= 0 && pane.Chosen < len(pane.Tabs) && pane.Tabs[pane.Chosen].ID == tab.id
		if tab.targetPending && tab.openSeq > existing.chosenSeq {
			existing.chosenSeq = tab.openSeq
			existing.target, existing.targetPending = tab.target, true
			existing.diff.Base, existing.diff.Staged, existing.filter = tab.diff.Base, tab.diff.Staged, tab.filter
			existing.dirtyAll = true
			a.applyDiffFiles(existing, nil, false)
			existing.targetPending = true
		}
		a.destroyRightTab(tab.id)
		if selected {
			a.chooseDiffTab(existing)
		}
		a.requestDiff(existing)
		return true
	}
	return false
}

func diffBuffers(p string, result proto.GitFileVersionsResult) (*editor.Buffer, *editor.Buffer, int) {
	buffer := func(raw *string) (*editor.Buffer, int) {
		text := ""
		if raw != nil {
			text = *raw
		}
		text, hidden := textsafe.Code(text)
		b := editor.NewBuffer(text)
		b.SetLanguage(editor.LanguageFor(path.Base(p)))
		return b, len(hidden)
	}
	old, h1 := buffer(result.Old)
	new, h2 := buffer(result.New)
	return old, new, h1 + h2
}

func (a *App) readDiff(tab *diffTab) {
	tab.readGeneration++
	tab.reading = false
	f, ok := selectedDiff(tab.diff)
	if !ok {
		tab.diff.Body = view.DiffBody{}
		tab.bodyPath = ""
		return
	}
	if tab.bodyPath != f.Path || tab.bodyStaged != f.Staged || tab.diff.Body.State != view.FileLoaded {
		tab.diff.Body = view.DiffBody{State: view.FileLoading}
	}
	// Reading the shown file again, as it changes, keeps its body until the
	// versions arrive, so that the body does not flash "Reading…".
	tab.bodyPath, tab.bodyStaged = f.Path, f.Staged
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		tab.diff.Body.State = view.FileFailed
		return
	}
	serve := c.serveClient()
	if _, ready := serve.Hello(); !ready {
		tab.diff.Body.State = view.FileFailed
		return
	}
	generation, readGeneration, repo, base := tab.generation, tab.readGeneration, tab.diff.Repo, tab.diff.Base
	tab.reading = true
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := serve.GitFileVersions(ctx, proto.GitFileVersionsParams{Repo: repo, Path: f.Path, Base: base, Staged: f.Staged})
		state := view.FileLoaded
		var old, new *editor.Buffer
		hidden := 0
		switch {
		case err != nil:
			state = view.FileFailed
		case result.Binary:
			state = view.FileBinary
		case result.Truncated:
			state = view.FileTooLarge
		default:
			old, new, hidden = diffBuffers(f.Path, result)
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation || tab.readGeneration != readGeneration {
				return
			}
			tab.reading = false
			body := &tab.diff.Body
			body.State, body.Hidden = state, hidden
			if state != view.FileLoaded {
				body.Code = nil
				return
			}
			if body.Code == nil || body.Code.Old.String() != old.String() || body.Code.New.String() != new.String() {
				body.Code = &editor.DiffState{Old: old, New: new}
			}
		})
	})
}

func (a *App) subscribeDiff(tab *diffTab, c *connection) {
	if !a.live(c) || tab.diff.Repo == "" {
		return
	}
	tab.connection = c
	generation := tab.generation
	event := func(e chanb.FSEvent, git bool) {
		if a.rightTabs[tab.id] != tab || tab.generation != generation || !a.live(c) {
			return
		}
		if git || e.Overflow || e.Ended {
			tab.dirtyAll = true
		}
		if !git {
			if tab.dirty == nil {
				tab.dirty = make(map[string]bool)
			}
			for _, p := range e.Paths {
				params := proto.GitFileVersionsParams{Repo: tab.diff.Repo, Path: p}
				if params.Validate() == nil {
					tab.dirty[path.Clean(p)] = true
				}
			}
		}
		if e.Ended {
			if git {
				if tab.stopGit != nil {
					tab.stopGit()
					tab.stopGit = nil
				}
			} else {
				if tab.stop != nil {
					tab.stop()
					tab.stop = nil
				}
				tab.diff.Poll = 0
			}
		}
		a.requestDiff(tab)
	}
	if tab.stop == nil {
		tab.stop = a.watchDirectory(c, tab.diff.Repo, true, []string{".git", "node_modules"}, func(e chanb.FSEvent) { event(e, false) }, func(mode string) {
			if a.rightTabs[tab.id] != tab || tab.generation != generation || !a.live(c) {
				return
			}
			tab.diff.Poll = 0
			if mode == "poll" {
				tab.diff.Poll = max(2*time.Second, browseGitInterval)
			}
		})
	}
	if tab.stopGit == nil && !tab.gitResolving {
		// A linked worktree's or a submodule's .git is a file naming the
		// directory its index and HEAD are in: watch that one.
		tab.gitResolving = true
		root := tab.diff.Repo
		a.worker(func() {
			ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
			defer cancel()
			dir := gitDir(ctx, c.files, root)
			a.o.Platform.Post(func() {
				if a.rightTabs[tab.id] != tab || tab.generation != generation || !a.live(c) {
					return
				}
				tab.gitResolving = false
				if tab.stopGit == nil && tab.diff.Repo == root {
					tab.stopGit = a.watchDir(c, dir, func(e chanb.FSEvent) { event(e, true) })
				}
			})
		})
	}
}

// gitDir is the git directory of the work tree at root: root/.git, or the
// directory a .git file names ("gitdir: …"), as a linked worktree's and a
// submodule's do.
func gitDir(ctx context.Context, files *fsx.Client, root string) string {
	dotgit := path.Join(root, ".git")
	if files == nil {
		return dotgit
	}
	if info, err := files.Stat(ctx, dotgit); err != nil || info.Kind != fsx.File {
		return dotgit
	}
	content, err := files.ReadFile(ctx, dotgit, fsx.ReadOptions{Max: 4096})
	if err != nil {
		return dotgit
	}
	line, _, _ := strings.Cut(string(content.Data), "\n")
	dir, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	dir = strings.TrimSpace(dir)
	if !ok || dir == "" || strings.ContainsRune(dir, 0) {
		return dotgit
	}
	if !path.IsAbs(dir) {
		dir = path.Join(root, dir)
	}
	return path.Clean(dir)
}

func (a *App) diffsDisconnected(c *connection) {
	for _, registered := range a.rightTabs {
		if tab, ok := registered.(*diffTab); ok && tab.connection == c {
			tab.release(a)
			tab.dirtyAll = true
			if !tab.listed {
				tab.diff.State = view.DiffUnavailable
			}
		}
	}
}

func (a *App) diffsReady(c *connection) {
	for _, registered := range a.rightTabs {
		if tab, ok := registered.(*diffTab); ok {
			if tab.connection != c {
				tab.dirtyAll = true
			}
			a.subscribeDiff(tab, c)
			a.requestDiff(tab)
		}
	}
}
