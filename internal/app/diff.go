package app

import (
	"context"
	"errors"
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
	targetFile                                  bool // a file the user opened from outside the Git tab
	connection                                  *connection
	generation, readGeneration, timerGeneration uint64
	stop, stopGit, timer                        func()
	busy, pending                               bool
	next                                        time.Time
	last                                        proto.GitChangesResult
	lastQuestion                                proto.GitChangesParams
	dirty                                       map[string]bool
	dirtyAll                                    bool
	refreshGitState                             bool // refresh the header even if a job made the comparison invalid
	bodyPath                                    string
	bodyStaged                                  bool
	reading                                     bool // the chosen file's versions are being read
	gitResolving                                bool // finding the git directory to watch
	// chosenSeq is when the user last chose in the tab or opened it on a
	// target (App.diffSeq): a late merge only hands over the newer target.
	chosenSeq, retargetSeq uint64
	filter                 string // repository-relative agent path filter
	changeTarget           string // a user open that also wants a doc from the next list
	// fallback is the directory to list instead if requestRepo turns out not
	// to be in a repository, before anything was listed (ADR-0014).
	fallback string
	// plain: opened by "Changes" or by itself, which ask nothing of a tab
	// they merge into.
	plain bool
	// refsGeneration invalidates a listing started before a job ended or
	// the tab was released. refsBusy says a current read is in flight.
	refsGeneration uint64
	refsBusy       bool
	// commits is the tab's History besides what the model holds.
	commits commitsState
	// lastSplit says last was asked with split (protocol §6.8).
	lastSplit bool
	// stagedTarget has the next listing choose the target's entry in the
	// staged group (diff.open's staged, ADR-0031), once.
	stagedTarget bool
	// write is the tab's side of its writes (ADR-0031).
	write gitWriteState
	// turn is the last turn the tab shows in place of the working tree's
	// changes, nil while it doesn't (ADR-0040, diffturn.go).
	turn *diffTurn
	// turnChoice is whether the user's last open of the tab asked for the
	// last turn, nil for none: what a tab it merges into takes (ADR-0040).
	turnChoice *bool
}

// question is what tab's listing asks git.changes: the working tree's
// changes against the base, or the two commits it compares.
func (tab *diffTab) question(repo string) proto.GitChangesParams {
	if c := tab.diff.Compare; c != nil {
		return proto.GitChangesParams{Repo: repo, Base: c.Base, Head: c.Head}
	}
	q := proto.GitChangesParams{Repo: repo, Base: tab.diff.Base, MergeBase: tab.diff.Fork && tab.diff.Base != ""}
	// Against HEAD the changes come by the index, for the groups.
	q.Split = splitQuestion(q)
	return q
}

// splitQuestion says the changes q asks for come grouped by the index:
// the working tree's against HEAD (protocol §6.8 split).
func splitQuestion(q proto.GitChangesParams) bool {
	return q.Head == "" && !q.MergeBase && (q.Base == "" || q.Base == "HEAD")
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
	tab.invalidateRefs()
	tab.commits.generation++
	tab.commits.busy, tab.commits.again, tab.commits.more = false, false, false
	tab.diff.History.Paging = false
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
	tab.diff.Write, tab.diff.Runs = false, false
	tab.refreshGitState = false
}

// selectDiffTab chooses tab in its pane, leaving the pane as it is.
func (a *App) selectDiffTab(tab *diffTab) {
	right := a.rightPane(tab.owner)
	right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == tab.id })
}

func (a *App) chooseDiffTab(tab *diffTab) {
	a.showDocument(tab)
}

// openDiff is the user's showing changes from outside the tabs (openedFrom).
// It accepts server directories; target may be a file or directory.
func (a *App) openDiff(owner, dir, target string) (*diffTab, error) {
	tab, err := a.openDiffTab(owner, dir, target, "HEAD", false, false, false)
	if err == nil {
		a.rightPane(owner).ForgetOpeners()
	}
	return tab, err
}

// openDiffFrom shows working-tree changes from a file or file-browsing tab.
func (a *App) openDiffFrom(from rightTab, dir, target string, file bool, started time.Time) {
	a.openUserDiff(a.rightFor(from.tabState().sessionName(), from), dir, target, "", file, started, func(tab *diffTab) {
		// The working tree's changes, as asked: not the last turn's.
		off := false
		tab.turnChoice = &off
		a.diffTurnOff(tab, true)
		a.noteUserOpener(tab, from)
	})
}

func (a *App) diffIn(owner, dir string) *diffTab {
	for _, model := range a.rightPane(owner).Tabs {
		if tab, ok := a.rightTabs[model.ID].(*diffTab); ok && (tab.diff.Repo == dir || tab.requestRepo == dir) {
			return tab
		}
	}
	return nil
}

// openUserDiff shows the worktree's Git tab, and applies the user's opening
// preference to a file target's change doc.
func (a *App) openUserDiff(owner, dir, target, fallback string, file bool, started time.Time, opened func(*diffTab)) {
	if a.shutdown || !serverPath(dir) || target != "" && !serverPath(target) {
		return
	}
	dir = path.Clean(dir)
	a.AfterFrame()
	where := a.m.Settings.OpenIn
	c := a.current
	open := func(root, where string, existing *changeDoc) {
		if a.current != c || c != nil && !a.live(c) {
			return
		}
		tab, err := a.openDiffTab(owner, root, target, "HEAD", false, false, false)
		if err != nil {
			return
		}
		if !tab.listed {
			tab.fallback = fallback
			if target != "" {
				tab.plain = false
			}
		}
		tab.targetFile = file
		if file && tab.diff.Compare != nil {
			a.compareDiff(tab, nil)
		}
		opened(tab)
		if existing != nil && existing.git == tab && a.rightTabs[existing.id] == existing {
			a.m.OpenDoc(existing.id)
		} else if where == view.OpenInCenter {
			tab.changeTarget = target
			if !tab.busy {
				tab.next = time.Time{}
				tab.stopTimer()
				a.requestDiff(tab)
			}
		}
	}
	if owner == unownedOwner || !file || target == "" {
		open(dir, view.OpenInRight, nil)
		return
	}
	target = path.Clean(target)
	ready := func(root string) {
		if existing := a.workingChangeDoc(owner, root, target); existing != nil {
			open(root, view.OpenInRight, existing)
			return
		}
		a.askOpenWhere(started, textsafe.Line(path.Base(target), 48), where, func(answer string) {
			open(root, answer, a.workingChangeDoc(owner, root, target))
		})
	}
	if tab := a.diffIn(owner, dir); tab != nil && tab.listed {
		ready(tab.diff.Repo)
	} else if where == view.OpenInAsk || a.workingChangeDoc(owner, "", target) != nil {
		a.resolveDiffRoot(dir, fallback, ready)
	} else {
		ready(dir)
	}
}

func (a *App) resolveDiffRoot(dir, fallback string, ready func(string)) {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		ready(dir)
		return
	}
	serve := c.serveClient()
	if _, ok := serve.Hello(); !ok {
		ready(dir)
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		params := proto.GitChangesParams{Repo: dir, Base: "HEAD", Split: true}
		result, err := serve.GitChanges(ctx, params)
		if isNotFound(err) && fallback != "" && fallback != dir {
			params.Repo = fallback
			result, err = serve.GitChanges(ctx, params)
		}
		root := dir
		if err == nil && serverPath(result.Root) {
			root = path.Clean(result.Root)
		}
		a.o.Platform.Post(func() {
			if a.live(c) {
				ready(root)
			}
		})
	})
}

func (a *App) openDiffTab(owner, dir, target, base string, staged, agent, keep bool) (*diffTab, error) {
	if a.shutdown || !serverPath(dir) || target != "" && !serverPath(target) {
		return nil, proto.Errorf(proto.CodeNotReady, "diff view is unavailable")
	}
	dir = path.Clean(dir)
	a.AfterFrame()
	for _, model := range a.rightPane(owner).Tabs {
		if tab, ok := a.rightTabs[model.ID].(*diffTab); ok && (tab.diff.Repo == dir || tab.requestRepo == dir) {
			if !agent {
				base, staged = tab.diff.Base, false
				tab.auto = false
			}
			// An agent asks for the base as it is, never for a fork point;
			// keep says it asks for commits, and base is the tab's own.
			fork := tab.diff.Fork && (!agent || keep)
			if agent && model.Pinned && (tab.diff.Base != base || tab.diff.Fork != fork) {
				return nil, proto.Errorf(proto.CodeNotReady, "the diff view is pinned")
			}
			if tab.diff.Base != base || tab.diff.Fork != fork {
				tab.diff.Body = view.DiffBody{}
				tab.bodyPath = ""
			}
			if agent {
				tab.release(a)
			}
			tab.diff.Fork = fork
			tab.diff.Base, tab.stagedTarget, tab.filter = base, staged, ""
			a.diffSeq++
			tab.chosenSeq = a.diffSeq
			tab.retargetSeq++
			tab.target, tab.targetPending, tab.targetFile = target, true, false
			tab.changeTarget = ""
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
	tab, err := a.newDiffTab(owner, dir, target, base, staged, agent)
	if err != nil {
		return nil, err
	}
	if !agent {
		a.chooseDiffTab(tab)
		a.requestDiff(tab)
	}
	return tab, nil
}

// newDiffTab registers a tab on dir, a clean server path, choosing nothing
// and listing nothing yet.
func (a *App) newDiffTab(owner, dir, target, base string, staged, agent bool) (*diffTab, error) {
	a.diffSeq++
	tab := &diffTab{rightTabState: rightTabState{id: a.nextTab("d", &a.nextDiff), owner: owner}, requestRepo: dir,
		target: target, targetPending: true, diff: &view.Diff{State: view.DiffLoading, Base: base, Chosen: -1},
		chosenSeq: a.diffSeq, stagedTarget: staged}
	if err := a.registerRightTab(tab, view.RightTab{ID: tab.id, Kind: view.TabDiff, Agent: agent, Title: path.Base(dir), Diff: tab.diff}); err != nil {
		return nil, err
	}
	return tab, nil
}

func (a *App) changesAction(act view.Action) {
	started := a.now()
	switch act.Kind {
	case view.DoOpenChanges:
		owner := a.m.Shown
		if owner == "" && (act.Dir == "" || !serverPath(act.Dir)) {
			return
		}
		var group, dir string
		if owner != "" && owner != unownedOwner {
			group = a.sessionDir(owner)
			dir = a.sessionWorkDir(owner)
		}
		// Chat's branch names the directory its agent works in.
		if act.Dir != "" && serverPath(act.Dir) {
			dir = path.Clean(act.Dir)
		}
		// A file of the Chat's changes card shows chosen (ADR-0039). One outside where
		// the agent works can be in a repository of its own.
		target := ""
		if act.Path != "" && serverPath(act.Path) {
			target = path.Clean(act.Path)
			if target != dir && !strings.HasPrefix(target, strings.TrimSuffix(dir, "/")+"/") {
				dir = path.Dir(target)
			}
		}
		a.openUserDiff(owner, dir, target, group, target != "" && target != dir, started, func(tab *diffTab) {
			a.noteUserOpener(tab, nil)
			if !tab.listed {
				tab.plain = target == ""
			}
			// The latest card shows its turn's changes (ADR-0040).
			if act.On {
				a.diffTurnOn(tab)
			} else {
				a.diffTurnOff(tab, true)
			}
			tab.turnChoice = &act.On
		})
	case view.DoBrowseChanges, view.DoDownload:
		tab, _ := a.rightTabs[act.Tab].(*browseTab)
		if tab == nil {
			return
		}
		tab.auto = false
		if act.Kind == view.DoDownload {
			a.downloadFile(act.Path)
			return
		}
		dir := tab.browse.Dir
		target, file := "", false
		if act.Path != "" {
			if !serverPath(act.Path) {
				return
			}
			target = path.Clean(act.Path)
			if target != dir && tab.browse.Subdirs[target] == nil {
				dir, file = path.Dir(target), true
				entries := tab.browse.Entries
				if dir != tab.browse.Dir {
					entries, _ = browseListing(tab.browse, dir)
				}
				for _, entry := range entries {
					if entry.Name == path.Base(target) && entry.Dir {
						dir, file = target, false
						break
					}
				}
			} else {
				dir = target
			}
		}
		a.openDiffFrom(tab, dir, target, file, started)
	case view.DoChangeOpen:
		if tab, ok := a.rightTabs[act.Tab].(*diffTab); ok && tab.owner != unownedOwner {
			if f, ok := findDiffEntry(tab.diff.Files, act.Path, act.On); ok {
				a.diffSeq++
				tab.chosenSeq, tab.changeTarget = a.diffSeq, ""
				a.openChangeDoc(tab, f, act.Item == 1)
			}
		}
	case view.DoHistoryCopy:
		// Not a choice of what the tab shows: it stays as it is.
		if tab, _ := a.rightTabs[act.Tab].(*diffTab); tab != nil {
			a.copyCommitMessage(tab, act.Name)
		}
	case view.DoDiffMode, view.DoHistoryScope, view.DoHistoryMore, view.DoHistoryRetry, view.DoHistoryOpen, view.DoCompareClose:
		tab, _ := a.rightTabs[act.Tab].(*diffTab)
		if tab == nil {
			return
		}
		if act.Kind != view.DoHistoryMore && act.Kind != view.DoHistoryRetry {
			a.diffSeq++
			tab.chosenSeq = a.diffSeq
			tab.auto = false
			tab.changeTarget = ""
		}
		a.commitsAction(tab, act)
	case view.DoDiffRefs:
		if tab, _ := a.rightTabs[act.Tab].(*diffTab); tab != nil {
			a.readRefs(tab)
		}
	case view.DoDiffTurn:
		if tab, _ := a.rightTabs[act.Tab].(*diffTab); tab != nil {
			a.diffSeq++
			tab.chosenSeq = a.diffSeq
			tab.auto = false
			tab.changeTarget = ""
			a.diffTurnOn(tab)
		}
	case view.DoDiffChoose, view.DoDiffRetry, view.DoDiffBase, view.DoDiffFork, view.DoDiffWorktree, view.DoDiffAll:
		if doc, ok := a.rightTabs[act.Tab].(*changeDoc); ok && (act.Kind == view.DoDiffChoose || act.Kind == view.DoDiffRetry) {
			if !doc.change.Gone {
				a.readChangeDoc(doc)
			}
			return
		}
		tab, _ := a.rightTabs[act.Tab].(*diffTab)
		if tab == nil {
			return
		}
		if act.Kind == view.DoDiffBase || act.Kind == view.DoDiffFork {
			base, fork := act.Name, act.Kind == view.DoDiffFork
			if base == "" {
				base = "HEAD"
			}
			if !proto.ValidGitRevision(base) {
				return
			}
			if base == tab.diff.Base && fork == tab.diff.Fork {
				// The base it had: back from the last turn to it, or nothing.
				if tab.turn != nil {
					a.diffSeq++
					tab.chosenSeq = a.diffSeq
					tab.auto = false
					tab.changeTarget = ""
					a.diffTurnOff(tab, true)
				}
				return
			}
			// As a new diff.open's base: the old body is of the old base.
			tab.diff.Base, tab.diff.Fork, tab.diff.Body, tab.bodyPath = base, fork, view.DiffBody{}, ""
			a.diffTurnOff(tab, false)
			act.Kind = view.DoDiffBase
		}
		if act.Kind != view.DoDiffRetry {
			a.diffSeq++
			tab.chosenSeq = a.diffSeq
			tab.auto = false
			tab.changeTarget = ""
		}
		switch act.Kind {
		case view.DoDiffChoose:
			tab.targetPending = false
			a.readDiff(tab)
		case view.DoDiffBase:
			// Another question, not a refresh: no waiting for the next.
			tab.next = time.Time{}
			tab.stopTimer()
			a.requestDiff(tab)
		case view.DoDiffRetry:
			tab.next = time.Time{}
			tab.stopTimer()
			a.requestDiff(tab)
		case view.DoDiffWorktree:
			a.switchDiffWorktree(tab, act.Path)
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

// diffFiles are the files of result. Split, a path can have an entry in
// each group, which come in the groups' order (§9.8): conflicts, the
// index's, the working tree's; else a path has one entry, the working
// tree's where it has two.
func diffFiles(result proto.GitChangesResult, split bool) []view.DiffFile {
	var out []view.DiffFile
	indexes := make(map[string]int)
	for _, f := range result.Files {
		params := proto.GitFileVersionsParams{Repo: result.Root, Path: f.Path}
		if params.Validate() != nil || len(f.Status) != 1 || !strings.Contains("MADRU?", f.Status) {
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
		entry := view.DiffFile{Path: path.Clean(f.Path), Old: old, Status: f.Status[0], Staged: f.Staged && f.Status != "U", Added: max(0, f.Additions), Removed: max(0, f.Deletions)}
		key := entry.Path
		if split && entry.Staged {
			key = "\x00" + key
		}
		if i, ok := indexes[key]; ok {
			if out[i].Staged && !entry.Staged {
				out[i] = entry
			}
		} else {
			indexes[key] = len(out)
			out = append(out, entry)
		}
	}
	if split {
		group := func(f view.DiffFile) int {
			switch {
			case f.Status == 'U':
				return 0
			case f.Staged:
				return 1
			}
			return 2
		}
		slices.SortStableFunc(out, func(x, y view.DiffFile) int { return group(x) - group(y) })
	}
	return out
}

// diffStatus fills in what a listing says of the working tree besides its
// changes (protocol §6.8): the upstream, the commits ahead and behind, the
// unfinished operation and the last fetch.
func diffStatus(d *view.Diff, r proto.GitChangesResult) {
	d.Upstream, d.Ahead, d.Behind, d.Operation = r.Upstream, -1, -1, r.Operation
	if r.Ahead != nil && r.Behind != nil {
		d.Ahead, d.Behind = max(0, *r.Ahead), max(0, *r.Behind)
	}
	d.FetchedAt, _ = time.Parse(time.RFC3339, r.FetchedAt)
}

func selectedDiff(d *view.Diff) (view.DiffFile, bool) {
	if d.Chosen >= 0 && d.Chosen < len(d.Files) {
		return d.Files[d.Chosen], true
	}
	return view.DiffFile{}, false
}

// findDiffTarget prefers the requested group when both entries match.
func findDiffTarget(files []view.DiffFile, staged bool, match func(view.DiffFile) bool) int {
	if i := slices.IndexFunc(files, func(f view.DiffFile) bool { return f.Staged == staged && match(f) }); i >= 0 {
		return i
	}
	return slices.IndexFunc(files, match)
}

func exactDiffTarget(d *view.Diff, target string, staged bool) int {
	return findDiffTarget(d.Files, staged, func(f view.DiffFile) bool { return path.Join(d.Repo, f.Path) == target })
}

// filtered says that an agent narrowed the tab's list to a path.
func (tab *diffTab) filtered() bool {
	return tab.filter != "" && tab.filter != "."
}

// listedFiles are the files of the tab's last listing as its list shows them
// while no turn does, grouped by the index for split, narrowed to the agent's
// filter.
func (tab *diffTab) listedFiles(split bool) []view.DiffFile {
	files := diffFiles(tab.last, split)
	if tab.filtered() {
		files = slices.DeleteFunc(files, func(f view.DiffFile) bool { return f.Path != tab.filter && !strings.HasPrefix(f.Path, tab.filter+"/") })
	}
	return files
}

func (a *App) applyDiffFiles(tab *diffTab, dirty map[string]bool, all bool) {
	d := tab.diff
	previous, hadPrevious := selectedDiff(d)
	// The last turn's files come in place of the working tree's, read only
	// (ADR-0040); the base and the agent's filter wait behind them.
	turn := tab.turnShown()
	d.Turn = tab.turn != nil && tab.turn.listed
	d.Split = tab.lastSplit && d.Compare == nil && !turn
	d.Truncated = tab.last.Truncated && !turn
	d.Filter = ""
	if turn {
		d.Files = tab.turn.diffFiles(d.Repo)
	} else {
		d.Files = tab.listedFiles(d.Split)
		if tab.filtered() {
			d.Filter = tab.filter
		}
	}
	d.Chosen = -1
	if tab.targetPending {
		target := path.Clean(tab.target)
		// The target's working tree entry, or with diff.open's staged its
		// entry in the staged group, the group's first for no target; the
		// other entry where it has only that.
		staged := tab.stagedTarget && d.Split
		if tab.target == "" && staged {
			d.Chosen = slices.IndexFunc(d.Files, func(f view.DiffFile) bool { return f.Staged })
		} else {
			d.Chosen = exactDiffTarget(d, target, staged)
		}
		if d.Chosen < 0 && tab.target != "" {
			prefix := strings.TrimSuffix(target, "/") + "/"
			d.Chosen = findDiffTarget(d.Files, staged, func(f view.DiffFile) bool { return strings.HasPrefix(path.Join(d.Repo, f.Path), prefix) })
		}
		tab.targetPending, tab.stagedTarget = false, false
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
	generation, repo := tab.generation, tab.requestRepo
	if tab.diff.Repo != "" {
		repo = tab.diff.Repo
	}
	asked, turn := tab.question(repo), tab.turnAsk()
	dirty, all := tab.dirty, tab.dirtyAll
	tab.dirty, tab.dirtyAll = nil, false
	refreshGitState := tab.refreshGitState
	tab.refreshGitState = false
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		result, err := serve.GitChanges(ctx, asked)
		if err == nil && !serverPath(result.Root) {
			err = proto.Errorf(proto.CodeInternalError, "invalid repository root")
		}
		status, statusOK := result, err == nil
		if refreshGitState && isNotFound(err) && (asked.Head != "" || asked.MergeBase || asked.Revision() != "HEAD") {
			// A branch can disappear while the tab uses it as a baseline.
			// Read the worktree's state without changing what it compares.
			statusCtx, cancelStatus := context.WithTimeout(c.ctx, chanb.CallTimeout)
			defer cancelStatus()
			r, statusErr := serve.GitChanges(statusCtx, proto.GitChangesParams{Repo: repo})
			if statusErr == nil && serverPath(r.Root) && path.Clean(r.Root) == repo {
				status, statusOK = r, true
			}
		}
		// The last turn's files in the repository, as they stand against
		// before the turn (ADR-0040).
		var turnEntries []turnEntry
		var turnErr error
		if err == nil && turn.on {
			listed, cancelTurn := context.WithTimeout(c.ctx, chanb.CallTimeout)
			defer cancelTurn()
			turnEntries, turnErr = listTurn(listed, serve, turn, path.Clean(result.Root))
		}
		var rawWorktrees *proto.GitWorktreesResult
		if statusOK {
			// The chooser's; without it the head shows the branch as before.
			listed, cancelList := context.WithTimeout(c.ctx, chanb.CallTimeout)
			defer cancelList()
			if r, listErr := serve.GitWorktrees(listed, proto.GitWorktreesParams{Repo: status.Root}); listErr == nil {
				cleaned := cleanWorktrees(r)
				rawWorktrees = &cleaned
			}
		}
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab || tab.generation != generation || !a.live(c) {
				return
			}
			tab.busy = false
			if tab.question(repo) != asked || !tab.turnAsk().same(turn) {
				// The answer to a question the tab no longer asks: a commit
				// was opened or closed, the base changed. Ask the new one.
				if tab.dirty == nil {
					tab.dirty = make(map[string]bool)
				}
				for p := range dirty {
					tab.dirty[p] = true
				}
				tab.dirtyAll = tab.dirtyAll || all
				tab.refreshGitState = tab.refreshGitState || refreshGitState
				tab.pending, tab.next = true, time.Time{}
				a.startDiff(tab)
				return
			}
			if err != nil {
				if isNotFound(err) && !tab.listed && tab.fallback != "" && tab.fallback != repo {
					tab.requestRepo, tab.fallback = tab.fallback, ""
					tab.pending, tab.next = true, time.Time{}
					a.startDiff(tab)
					return
				}
				if tab.diff.Compare != nil && tab.listed {
					// A commit that is not there: its files stay empty, the
					// tab and its history stay.
					tab.diff.Files, tab.diff.Chosen, tab.diff.Body = nil, -1, view.DiffBody{}
				} else if !statusOK && isNotFound(err) && tab.listed {
					a.checkDiffRepo(tab, c)
				}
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
				if statusOK {
					a.applyDiffStatus(tab, c, status, rawWorktrees)
					a.commitsListed(tab, status.Head, all)
				} else {
					tab.refreshGitState = tab.refreshGitState || refreshGitState
				}
				a.logf("diff listing failed (%s)", codeReason(err))
			} else {
				result.Root = path.Clean(result.Root)
				if a.mergeDiff(tab, result.Root) {
					return
				}
				tab.last, tab.lastSplit, tab.listed = result, asked.Split, true
				tab.lastQuestion = asked
				tab.lastQuestion.Repo = result.Root
				tab.diff.Repo, tab.diff.Truncated, tab.diff.State = result.Root, result.Truncated, view.DiffReady
				a.applyDiffStatus(tab, c, result, rawWorktrees)
				a.diffWritable(tab, serve, result.Head)
				for i := range a.rightPane(tab.owner).Tabs {
					model := &a.rightPane(tab.owner).Tabs[i]
					if model.ID == tab.id {
						model.Title = path.Base(result.Root)
					}
				}
				if turn.on {
					if !tab.diff.Turn {
						// The tab turns to the turn's files now: the body is of
						// the working tree's.
						tab.bodyPath, all = "", true
					}
					a.turnListed(tab, turn, turnEntries, turnErr)
				}
				a.applyDiffFiles(tab, dirty, all)
				a.refreshChangeDocs(tab, dirty, all)
				if target := tab.changeTarget; target != "" {
					tab.changeTarget = ""
					if i := exactDiffTarget(tab.diff, target, false); i >= 0 {
						a.openChangeDoc(tab, tab.diff.Files[i], true)
					}
				}
				a.commitsListed(tab, result.Head, all)
				a.subscribeDiff(tab, c)
			}
			a.startDiff(tab)
		})
	})
}

func (a *App) applyDiffStatus(tab *diffTab, c *connection, r proto.GitChangesResult, worktrees *proto.GitWorktreesResult) {
	tab.diff.Branch = r.Branch
	diffStatus(tab.diff, r)
	if worktrees != nil {
		a.noteRepoWorktrees(c, tab.diff.Repo, *worktrees)
		tab.diff.Worktrees = a.enrichDiffWorktrees(*worktrees)
	}
}

// Resolve an initially unknown repository root without creating duplicate tabs.
func (a *App) mergeDiff(tab *diffTab, root string) bool {
	for i, model := range a.rightPane(tab.owner).Tabs {
		existing, ok := a.rightTabs[model.ID].(*diffTab)
		if !ok || existing == tab || existing.diff.Repo != root {
			continue
		}
		pane := a.rightPane(tab.owner)
		selected := pane.Chosen >= 0 && pane.Chosen < len(pane.Tabs) && pane.Tabs[pane.Chosen].ID == tab.id
		// The tab the user opened this one from stays theirs to go back to, and
		// its being chosen counts for the tab it merges into (§9.11.1).
		if merged := slices.IndexFunc(pane.Tabs, func(t view.RightTab) bool { return t.ID == tab.id }); merged >= 0 {
			if pane.Tabs[merged].Opener != "" {
				pane.Tabs[i].Opener = pane.Tabs[merged].Opener
			}
			pane.Tabs[i].ChosenAt = max(pane.Tabs[i].ChosenAt, pane.Tabs[merged].ChosenAt)
		}
		existing.auto = existing.auto && tab.auto
		newer := tab.chosenSeq > existing.chosenSeq
		if tab.targetPending && !tab.plain && newer {
			existing.chosenSeq = tab.chosenSeq
			existing.target, existing.targetPending, existing.targetFile = tab.target, true, tab.targetFile
			existing.changeTarget = tab.changeTarget
			existing.stagedTarget, existing.filter = tab.stagedTarget, tab.filter
			if !tab.targetFile {
				existing.diff.Base, existing.diff.Fork = tab.diff.Base, tab.diff.Fork
			}
			existing.dirtyAll = true
			if tab.targetFile && existing.diff.Compare != nil {
				a.compareDiff(existing, nil)
			} else {
				a.applyDiffFiles(existing, nil, false)
				existing.targetPending = true
			}
		}
		// The user's choice of the last turn or not, and the file a card's
		// row chose, are the newer open's too (ADR-0040).
		if tab.turnChoice != nil && newer {
			existing.chosenSeq, existing.turnChoice = tab.chosenSeq, tab.turnChoice
			if tab.targetPending && tab.target != "" {
				existing.target, existing.targetPending = tab.target, true
			} else {
				existing.changeTarget = ""
			}
			if *tab.turnChoice {
				a.diffTurnOn(existing)
			} else {
				a.diffTurnOff(existing, true)
			}
		}
		a.destroyRightTab(tab.id)
		if selected {
			a.selectDiffTab(existing)
		}
		if existing.changeTarget != "" && !existing.busy {
			existing.next = time.Time{}
			existing.stopTimer()
		}
		a.requestDiff(existing)
		return true
	}
	return false
}

func diffWorktrees(r proto.GitWorktreesResult) []view.DiffWorktree {
	out := make([]view.DiffWorktree, 0, len(r.Worktrees))
	for _, w := range r.Worktrees {
		out = append(out, diffWorktree(w))
	}
	return out
}

func diffWorktree(w proto.GitWorktree) view.DiffWorktree {
	entry := view.DiffWorktree{
		Path:     w.Path,
		Branch:   w.Branch,
		Main:     w.Main,
		Upstream: w.Upstream,
		Base:     w.Base,
		Changes:  -1,
	}
	if w.Head != nil {
		entry.Head = *w.Head
	}
	if w.Changes != nil {
		entry.Changes = max(0, *w.Changes)
	}
	if w.BaseAhead != nil && w.BaseBehind != nil {
		entry.BaseKnown = true
		entry.BaseAhead = max(0, *w.BaseAhead)
		entry.BaseBehind = max(0, *w.BaseBehind)
	}
	return entry
}

// switchDiffWorktree shows another worktree of the repository, in the tab
// already on it or else in this one (§9.8): the user's choice from the head.
func (a *App) switchDiffWorktree(tab *diffTab, root string) {
	if !serverPath(root) {
		return
	}
	root = path.Clean(root)
	if root == tab.diff.Repo || !slices.ContainsFunc(tab.diff.Worktrees, func(w view.DiffWorktree) bool { return w.Path == root }) {
		return
	}
	for _, model := range a.rightPane(tab.owner).Tabs {
		if other, ok := a.rightTabs[model.ID].(*diffTab); ok && other != tab && (other.diff.Repo == root || other.requestRepo == root) {
			other.auto = false
			a.chooseDiffTab(other)
			a.requestDiff(other)
			return
		}
	}
	a.retargetDiff(tab, root)
}

// retargetDiff turns the tab to the worktree at root, as if newly opened on
// it. The worktrees stay for the chooser until the listing replaces them.
func (a *App) retargetDiff(tab *diffTab, root string) {
	a.closeChangeDocs(tab)
	tab.release(a)
	tab.retargetSeq++
	tab.requestRepo, tab.fallback, tab.plain = root, "", false
	tab.listed, tab.last, tab.lastSplit = false, proto.GitChangesResult{}, false
	tab.lastQuestion, tab.changeTarget = proto.GitChangesParams{}, ""
	tab.dirty, tab.dirtyAll = nil, false
	tab.target, tab.targetPending, tab.targetFile, tab.filter = "", false, false, ""
	tab.bodyPath, tab.bodyStaged = "", false
	d := tab.diff
	d.Repo, d.Branch, d.Filter, d.Truncated = "", "", "", false
	d.State, d.Files, d.Chosen, d.Body = view.DiffLoading, nil, -1, view.DiffBody{}
	// The last job and the commit were the other worktree's; a job still
	// running there shows until it ends, and its end is not shown here
	// (gitJobEnded).
	if d.Job != nil && d.Job.State != view.GitJobRunning {
		d.Job = nil
	}
	d.Commit.Amend, d.Commit.Amendable, tab.write.amendHead = false, false, ""
	right := a.rightPane(tab.owner)
	for i := range right.Tabs {
		if right.Tabs[i].ID == tab.id {
			right.Tabs[i].Title = path.Base(root)
		}
	}
	a.requestDiff(tab)
}

// checkDiffRepo finds out whether the tab's worktree is gone after a listing
// said not_found, which a base that no longer resolves says too.
func (a *App) checkDiffRepo(tab *diffTab, c *connection) {
	root, generation := tab.diff.Repo, tab.generation
	if c.files == nil {
		return
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		_, err := c.files.Stat(ctx, root)
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation || tab.diff.Repo != root || !errors.Is(err, fsx.ErrNotFound) {
				return
			}
			for _, w := range tab.diff.Worktrees {
				if w.Path != root {
					a.retargetDiff(tab, w.Path)
					return
				}
			}
			tab.listed, tab.diff.State = false, view.DiffNotRepo
		})
	})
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

func versionBody(file string, result proto.GitFileVersionsResult, unknown, split bool, err error) view.DiffBody {
	switch {
	case err != nil:
		return view.DiffBody{State: view.FileFailed}
	case unknown:
		return view.DiffBody{State: view.FileLoaded, Unknown: true}
	case result.Binary:
		return view.DiffBody{State: view.FileBinary}
	case result.Truncated:
		return view.DiffBody{State: view.FileTooLarge}
	}
	old, new, hidden := diffBuffers(file, result)
	body := view.DiffBody{State: view.FileLoaded, Code: &editor.DiffState{Old: old, New: new}, Hidden: hidden}
	if split {
		body.OldID, body.NewID, body.Hunks = result.OldID, result.NewID, result.Hunks
	}
	return body
}

// setDiffBody keeps the viewer's state while both versions remain the same.
func setDiffBody(dst *view.DiffBody, body view.DiffBody) {
	if dst.Code != nil && body.Code != nil && dst.Code.Old.String() == body.Code.Old.String() && dst.Code.New.String() == body.Code.New.String() {
		body.Code = dst.Code
	}
	*dst = body
}

func readGitDiffBody(ctx context.Context, serve *chanb.Client, asked proto.GitChangesParams, grouped bool, f view.DiffFile) view.DiffBody {
	// The groups' versions only while the list is grouped. A conflict
	// is not in the index's stage 0: it reads against HEAD.
	split := asked.Split && grouped && f.Status != 'U'
	versions := proto.GitFileVersionsParams{Repo: asked.Repo, Path: f.Path, Base: asked.Base, Head: asked.Head, MergeBase: asked.MergeBase, Staged: f.Staged && asked.Head == "", Split: split}
	result, err := serve.GitFileVersions(ctx, versions)
	return versionBody(f.Path, result, false, split, err)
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
	if tab.turnShown() {
		a.readTurnDiff(tab, f, c, serve)
		return
	}
	generation, readGeneration := tab.generation, tab.readGeneration
	asked, grouped := tab.question(tab.diff.Repo), tab.diff.Split
	tab.reading = true
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		body := readGitDiffBody(ctx, serve, asked, grouped, f)
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation || tab.readGeneration != readGeneration {
				return
			}
			tab.reading = false
			setDiffBody(&tab.diff.Body, body)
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
		tab.stop = a.watchDirectory(c, tab.diff.Repo, true, []string{".git", ".phroura", "node_modules"}, func(e chanb.FSEvent) { event(e, false) }, func(mode string) {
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
	a.gitJobsLost(c)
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
			tab.dirtyAll = true
			a.subscribeDiff(tab, c)
			a.requestDiff(tab)
		}
	}
}
