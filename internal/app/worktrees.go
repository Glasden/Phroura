package app

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const (
	worktreeRefreshInterval     = 15 * time.Second
	maxConcurrentWorktreeChecks = 2
)

// worktreeRepo caches git.worktrees for one repository keyed by its primary
// working tree root.
type worktreeRepo struct {
	mainRoot      string
	defaultBranch string
	worktrees     []proto.GitWorktree
	unlistedRoots []string // current roots seen outside the truncated list
}

func (r *worktreeRepo) rootForDir(dir string) string {
	root := worktreeOf(r.worktrees, dir)
	for _, unlisted := range r.unlistedRoots {
		if len(unlisted) > len(root) && (dir == unlisted || strings.HasPrefix(dir, strings.TrimSuffix(unlisted, "/")+"/")) {
			root = unlisted
		}
	}
	return root
}

// worktreeJob tracks an in-flight worktree.add or worktree.remove git.run job.
type worktreeJob struct {
	conn         *connection
	serveConn    *proto.Conn
	op           string
	repo         string
	name         string
	removedPath  string
	project      string
	agent        string
	openSession  bool
	deleteBranch bool
	tab          string
	viewJob      *view.GitJob
	retargetSeq  uint64
}

type worktreePending struct {
	conn    *connection
	viewJob *view.GitJob
	cancel  bool
}

type worktreeState struct {
	candidateConn   *connection
	candidateReady  bool
	candidateProbes map[string]bool // candidate dir -> request was dispatched
	repos           map[string]*worktreeRepo
	byPath          map[string]string // clean dir -> mainRoot, or "" when confirmed non-git
	nonGitAt        map[string]time.Time
	checking        map[string]bool
	checkedAt       map[string]time.Time
	inFlight        int
	queue           []string
	queued          map[string]bool
	forceQueued     map[string]bool
	rerun           map[string]bool
	rerunForce      map[string]bool
	pollTimer       func()
	gen             uint64
	jobs            map[string]*worktreeJob
	pending         map[string]*worktreePending
}

func (a *App) initWorktrees() {
	if a.worktrees.repos == nil {
		a.worktrees.repos = map[string]*worktreeRepo{}
	}
	if a.worktrees.byPath == nil {
		a.worktrees.byPath = map[string]string{}
	}
	if a.worktrees.nonGitAt == nil {
		a.worktrees.nonGitAt = map[string]time.Time{}
	}
	if a.worktrees.checking == nil {
		a.worktrees.checking = map[string]bool{}
	}
	if a.worktrees.checkedAt == nil {
		a.worktrees.checkedAt = map[string]time.Time{}
	}
	if a.worktrees.queued == nil {
		a.worktrees.queued = map[string]bool{}
	}
	if a.worktrees.forceQueued == nil {
		a.worktrees.forceQueued = map[string]bool{}
	}
	if a.worktrees.rerun == nil {
		a.worktrees.rerun = map[string]bool{}
	}
	if a.worktrees.rerunForce == nil {
		a.worktrees.rerunForce = map[string]bool{}
	}
	if a.worktrees.jobs == nil {
		a.worktrees.jobs = map[string]*worktreeJob{}
	}
	if a.worktrees.pending == nil {
		a.worktrees.pending = map[string]*worktreePending{}
	}
}

func isManagedWorktree(mainRoot, wtPath string) bool {
	if mainRoot == "" || wtPath == "" {
		return false
	}
	mainRoot = path.Clean(mainRoot)
	wtPath = path.Clean(wtPath)
	prefix := strings.TrimSuffix(mainRoot, "/") + "/.phroura/worktrees/"
	if !strings.HasPrefix(wtPath, prefix) {
		return false
	}
	rest := strings.TrimPrefix(wtPath, prefix)
	return rest != "" && !strings.Contains(rest, "/")
}

func worktreeMainRoot(r proto.GitWorktreesResult) string {
	for _, w := range r.Worktrees {
		if w.Main && serverPath(w.Path) {
			return path.Clean(w.Path)
		}
	}
	if len(r.Worktrees) > 0 && serverPath(r.Worktrees[0].Path) {
		return path.Clean(r.Worktrees[0].Path)
	}
	if serverPath(r.Current) {
		return path.Clean(r.Current)
	}
	return ""
}

func worktreeDefaultBranch(r proto.GitWorktreesResult) string {
	for _, w := range r.Worktrees {
		if w.Base != "" {
			return w.Base
		}
	}
	for _, w := range r.Worktrees {
		if w.Main && w.Branch != "" {
			return w.Branch
		}
	}
	return ""
}

func sameIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameStrPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameWorktreeEntry(a, b proto.GitWorktree) bool {
	return a.Path == b.Path && a.Branch == b.Branch && a.Main == b.Main &&
		a.Upstream == b.Upstream && a.Base == b.Base &&
		sameStrPtr(a.Head, b.Head) && sameStrPtr(a.State, b.State) &&
		sameIntPtr(a.Changes, b.Changes) && sameIntPtr(a.Ahead, b.Ahead) &&
		sameIntPtr(a.Behind, b.Behind) && sameIntPtr(a.BaseAhead, b.BaseAhead) &&
		sameIntPtr(a.BaseBehind, b.BaseBehind)
}

func sameWorktreeRepo(a, b *worktreeRepo) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.mainRoot != b.mainRoot || a.defaultBranch != b.defaultBranch || len(a.worktrees) != len(b.worktrees) ||
		!slices.Equal(a.unlistedRoots, b.unlistedRoots) {
		return false
	}
	for i := range a.worktrees {
		if !sameWorktreeEntry(a.worktrees[i], b.worktrees[i]) {
			return false
		}
	}
	return true
}

func (a *App) stopWorktreePoll() {
	if a.worktrees.pollTimer != nil {
		a.worktrees.pollTimer()
		a.worktrees.pollTimer = nil
	}
}

func (a *App) resetWorktreeQueue() {
	a.initWorktrees()
	a.stopWorktreePoll()
	a.worktrees.gen++
	a.worktrees.inFlight = 0
	a.worktrees.queue = nil
	a.worktrees.candidateReady = false
	for dir, dispatched := range a.worktrees.candidateProbes {
		if !dispatched {
			delete(a.worktrees.candidateProbes, dir)
		}
	}
	clear(a.worktrees.checking)
	clear(a.worktrees.queued)
	clear(a.worktrees.forceQueued)
	clear(a.worktrees.rerun)
	clear(a.worktrees.rerunForce)
}

func (a *App) canPollWorktrees(c *connection) bool {
	if c == nil || !a.live(c) || a.refusing() || a.shutdown {
		return false
	}
	serve := c.serveClient()
	if serve == nil {
		return false
	}
	hello, ready := serve.Hello()
	if !ready || !hello.Git.Available {
		return false
	}
	// Also revisit confirmed non-Git projects, including when no project
	// has a repository yet.
	return len(a.worktrees.repos) > 0 || slices.ContainsFunc(a.projects.List, func(p localstate.Project) bool {
		_, known := a.worktrees.nonGitAt[a.projectPath(p.Dir)]
		return known
	})
}

func (a *App) syncWorktreePoll() {
	if !a.canPollWorktrees(a.current) {
		a.stopWorktreePoll()
		return
	}
	if a.worktrees.pollTimer != nil {
		return
	}
	a.worktrees.pollTimer = a.after(worktreeRefreshInterval, func() {
		a.worktrees.pollTimer = nil
		cur := a.current
		if !a.canPollWorktrees(cur) {
			return
		}
		a.refreshAllProjectWorktrees(cur, false)
		a.syncWorktreePoll()
	})
}

func (a *App) gitRunSupported(c *connection) bool {
	if c == nil || !a.live(c) {
		return false
	}
	serve := c.serveClient()
	if serve == nil {
		return false
	}
	hello, ok := serve.Hello()
	return ok && proto.GitRunSupported(hello.Git)
}

func (a *App) worktreesReady(c *connection) {
	a.resetWorktreeQueue()
	clear(a.worktrees.checkedAt)
	for dir := range a.worktrees.nonGitAt {
		delete(a.worktrees.byPath, dir)
	}
	clear(a.worktrees.nonGitAt)
	a.refreshAllProjectWorktrees(c, true)
	if a.worktrees.candidateConn != c {
		a.worktrees.candidateConn = c
		a.worktrees.candidateProbes = map[string]bool{}
	}
	a.worktrees.candidateReady = true
	a.projectCandidates()
	a.syncWorktreePoll()
}

func (a *App) refreshAllProjectWorktrees(c *connection, force bool) {
	if c == nil || !a.live(c) {
		return
	}
	seen := map[string]bool{}
	ask := func(dir string) {
		resolved := a.projectPath(dir)
		if resolved == "" || seen[resolved] {
			return
		}
		seen[resolved] = true
		a.refreshProjectWorktrees(c, resolved, force)
	}
	for _, p := range a.projects.List {
		ask(p.Dir)
	}
	for _, g := range a.m.Groups {
		if !g.Other {
			ask(g.Dir)
		}
	}
}

func (a *App) worktreeCheckRecent(dir string) bool {
	last, ok := a.worktrees.checkedAt[dir]
	return ok && a.now().Sub(last) < worktreeRefreshInterval
}

func (a *App) cachedWorktreePath(dir string) (root string, known bool) {
	root, known = a.worktrees.byPath[dir]
	if root == "" && known {
		since, ok := a.worktrees.nonGitAt[dir]
		known = ok && a.now().Sub(since) < worktreeRefreshInterval
	}
	return root, known
}

func (a *App) refreshProjectWorktrees(c *connection, dir string, force bool) bool {
	a.initWorktrees()
	dir = a.projectPath(dir)
	if dir == "" || c == nil || !a.live(c) {
		return false
	}
	serve := c.serveClient()
	if serve == nil {
		return false
	}
	hello, ready := serve.Hello()
	if !ready || !hello.Git.Available {
		return false
	}
	if a.worktrees.checking[dir] {
		if force {
			a.worktrees.rerun[dir] = true
			a.worktrees.rerunForce[dir] = true
		}
		return false
	}
	if a.worktrees.queued[dir] {
		if force {
			a.worktrees.forceQueued[dir] = true
		}
		return false
	}
	if !force && a.worktreeCheckRecent(dir) {
		return false
	}
	a.worktrees.queue = append(a.worktrees.queue, dir)
	a.worktrees.queued[dir] = true
	if force {
		a.worktrees.forceQueued[dir] = true
	}
	a.pumpWorktreeChecks(c)
	return true
}

func (a *App) pumpWorktreeChecks(c *connection) {
	if c == nil || !a.live(c) {
		return
	}
	serve := c.serveClient()
	if serve == nil {
		return
	}
	hello, ready := serve.Hello()
	if !ready || !hello.Git.Available {
		return
	}
	for a.worktrees.inFlight < maxConcurrentWorktreeChecks && len(a.worktrees.queue) > 0 {
		dir := a.worktrees.queue[0]
		a.worktrees.queue = a.worktrees.queue[1:]
		force := a.worktrees.forceQueued[dir]
		delete(a.worktrees.queued, dir)
		delete(a.worktrees.forceQueued, dir)
		if a.worktrees.checking[dir] {
			if force {
				a.worktrees.rerun[dir] = true
				a.worktrees.rerunForce[dir] = true
			}
			continue
		}
		if !force && a.worktreeCheckRecent(dir) {
			continue
		}
		gen := a.worktrees.gen
		a.worktrees.inFlight++
		a.worktrees.checking[dir] = true
		a.worktrees.checkedAt[dir] = a.now()
		if _, candidate := a.worktrees.candidateProbes[dir]; a.worktrees.candidateConn == c && candidate {
			a.worktrees.candidateProbes[dir] = true
		}
		a.worker(func() {
			ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
			defer cancel()
			r, err := serve.GitWorktrees(ctx, proto.GitWorktreesParams{Repo: dir})
			a.o.Platform.Post(func() {
				if a.worktrees.gen != gen || !a.live(c) {
					return
				}
				a.worktrees.inFlight = max(0, a.worktrees.inFlight-1)
				delete(a.worktrees.checking, dir)
				if err == nil {
					a.noteRepoWorktrees(c, dir, cleanWorktrees(r))
				} else if isNotFound(err) {
					a.noteNonGitDir(c, dir)
				}
				if a.worktrees.rerun[dir] {
					rf := a.worktrees.rerunForce[dir]
					delete(a.worktrees.rerun, dir)
					delete(a.worktrees.rerunForce, dir)
					a.refreshProjectWorktrees(c, dir, rf)
				}
				a.pumpWorktreeChecks(c)
			})
		})
	}
}

func (a *App) noteNonGitDir(c *connection, dir string) {
	if !a.live(c) || !serverPath(dir) {
		return
	}
	a.initWorktrees()
	dir = path.Clean(dir)
	prev, had := a.worktrees.byPath[dir]
	a.worktrees.byPath[dir] = ""
	now := a.now()
	a.worktrees.nonGitAt[dir], a.worktrees.checkedAt[dir] = now, now
	if had && prev != "" {
		if dir == prev {
			delete(a.worktrees.repos, prev)
			for k, v := range a.worktrees.byPath {
				if v == prev && k != dir {
					delete(a.worktrees.byPath, k)
				}
			}
		} else if repo := a.worktrees.repos[prev]; repo != nil {
			repo.worktrees = slices.DeleteFunc(repo.worktrees, func(w proto.GitWorktree) bool {
				return w.Path == dir
			})
			repo.unlistedRoots = slices.DeleteFunc(repo.unlistedRoots, func(root string) bool {
				return root == dir
			})
			if len(repo.worktrees) == 0 {
				delete(a.worktrees.repos, prev)
			}
		}
		a.updateWorktreeOccupancy()
		a.refreshProjects()
		a.AfterFrame()
	}
	a.syncWorktreePoll()
}

func (a *App) noteRepoWorktrees(c *connection, queriedDir string, r proto.GitWorktreesResult) {
	if !a.live(c) || len(r.Worktrees) == 0 {
		return
	}
	a.initWorktrees()
	mainRoot := worktreeMainRoot(r)
	if mainRoot == "" {
		return
	}
	next := &worktreeRepo{
		mainRoot:      mainRoot,
		defaultBranch: worktreeDefaultBranch(r),
		worktrees:     slices.Clone(r.Worktrees),
	}
	prev := a.worktrees.repos[mainRoot]
	if r.Truncated {
		listed := func(root string) bool {
			return slices.ContainsFunc(next.worktrees, func(w proto.GitWorktree) bool { return w.Path == root })
		}
		if prev != nil {
			next.unlistedRoots = slices.DeleteFunc(slices.Clone(prev.unlistedRoots), listed)
			// A tree the previous answer listed and this one cut off stays
			// known while a session works in it, so the session keeps its
			// section instead of falling back to the main tree's.
			for _, w := range prev.worktrees {
				if !w.Main && !listed(w.Path) && !slices.Contains(next.unlistedRoots, w.Path) && a.sessionUnder(w.Path) {
					next.unlistedRoots = append(next.unlistedRoots, w.Path)
				}
			}
		}
		if current := cleanServerPath(r.Current); current != "" && !listed(current) && !slices.Contains(next.unlistedRoots, current) {
			next.unlistedRoots = append(next.unlistedRoots, current)
		}
	}
	changed := !sameWorktreeRepo(prev, next)
	// Prune stale worktree path mappings that previously belonged to this repo.
	for k, v := range a.worktrees.byPath {
		if v == mainRoot && next.rootForDir(k) == "" {
			delete(a.worktrees.byPath, k)
		}
	}
	a.worktrees.repos[mainRoot] = next
	notePath := func(dir string) {
		if prevRoot, ok := a.worktrees.byPath[dir]; !ok || prevRoot != mainRoot {
			changed = true
		}
		a.worktrees.byPath[dir] = mainRoot
		delete(a.worktrees.nonGitAt, dir)
	}
	for _, w := range next.worktrees {
		notePath(w.Path)
	}
	for _, root := range next.unlistedRoots {
		notePath(root)
	}
	if dir := cleanServerPath(queriedDir); dir != "" {
		notePath(dir)
	}
	a.updateWorktreeOccupancy()
	a.syncDiffWorktrees(next, r)
	a.syncWorktreePoll()
	if changed {
		a.refreshProjects()
		a.AfterFrame()
	}
}

// sessionUnder reports whether a session starts, or has a pane, in root or
// below it.
func (a *App) sessionUnder(root string) bool {
	within := func(dir string) bool {
		dir = cleanServerPath(dir)
		return dir != "" && (dir == root || strings.HasPrefix(dir, strings.TrimSuffix(root, "/")+"/"))
	}
	if a.tmux != nil {
		for _, ts := range a.tmux.Sessions {
			if within(ts.Path) {
				return true
			}
			for _, win := range ts.Windows {
				for _, pane := range win.Panes {
					if within(pane.CWD) {
						return true
					}
				}
			}
			if st, ok := a.statuses[ts.Name]; ok && within(st.cwd) {
				return true
			}
		}
	}
	for _, r := range a.resumable {
		if within(r.dir) {
			return true
		}
	}
	for _, dir := range a.sessionDirs {
		if within(dir) {
			return true
		}
	}
	return false
}

func (a *App) syncDiffWorktrees(repo *worktreeRepo, r proto.GitWorktreesResult) {
	if repo == nil {
		return
	}
	list := a.enrichDiffWorktrees(r)
	for _, rt := range a.rightTabs {
		tab, ok := rt.(*diffTab)
		if !ok || !tab.listed || tab.diff.Repo == "" {
			continue
		}
		if slices.ContainsFunc(repo.worktrees, func(w proto.GitWorktree) bool { return path.Clean(w.Path) == tab.diff.Repo }) {
			tab.diff.Worktrees = slices.Clone(list)
		}
	}
}

func (a *App) enrichDiffWorktrees(r proto.GitWorktreesResult) []view.DiffWorktree {
	out := diffWorktrees(r)
	mainRoot := worktreeMainRoot(r)
	for i := range out {
		out[i].Managed = isManagedWorktree(mainRoot, out[i].Path)
		if a.m.WorktreeSessions != nil {
			out[i].Sessions = a.m.WorktreeSessions[out[i].Path]
		}
	}
	return out
}

func (a *App) worktreeRootForDir(dir string) string {
	dir = cleanServerPath(dir)
	if dir == "" {
		return ""
	}
	repo := a.repoContainingDir(dir)
	if repo == nil {
		return ""
	}
	return repo.rootForDir(dir)
}

func (a *App) updateWorktreeOccupancy() {
	a.initWorktrees()
	counts := map[string]int{}
	if a.tmux != nil {
		for _, ts := range a.tmux.Sessions {
			roots := map[string]bool{}
			for _, win := range ts.Windows {
				for _, pane := range win.Panes {
					if dir := cleanServerPath(pane.CWD); dir != "" {
						if wt := a.worktreeRootForDir(dir); wt != "" {
							roots[wt] = true
						}
					}
				}
			}
			if st, ok := a.statuses[ts.Name]; ok && st.cwd != "" {
				if dir := cleanServerPath(st.cwd); dir != "" {
					if wt := a.worktreeRootForDir(dir); wt != "" {
						roots[wt] = true
					}
				}
			}
			// Where it started counts too, as serve counts it before a
			// remove: new panes and windows open there.
			if dir := cleanServerPath(ts.Path); dir != "" {
				if wt := a.worktreeRootForDir(dir); wt != "" {
					roots[wt] = true
				}
			}
			for wt := range roots {
				counts[wt]++
			}
		}
	}
	a.m.WorktreeSessions = counts
	for _, rt := range a.rightTabs {
		tab, ok := rt.(*diffTab)
		if !ok {
			continue
		}
		for i := range tab.diff.Worktrees {
			tab.diff.Worktrees[i].Sessions = counts[tab.diff.Worktrees[i].Path]
		}
	}
}

func (a *App) repoContainingDir(dir string) *worktreeRepo {
	if dir == "" || len(a.worktrees.repos) == 0 {
		return nil
	}
	dir = cleanServerPath(dir)
	if dir == "" {
		return nil
	}
	var best *worktreeRepo
	bestLen := -1
	for _, repo := range a.worktrees.repos {
		if wt := repo.rootForDir(dir); wt != "" && len(wt) > bestLen {
			best, bestLen = repo, len(wt)
		}
	}
	for d := dir; ; d = path.Dir(d) {
		if root, ok := a.cachedWorktreePath(d); ok {
			if root == "" {
				if len(d) > bestLen {
					return nil
				}
				break
			}
			if r := a.worktrees.repos[root]; r != nil {
				wt := r.rootForDir(dir)
				if len(wt) > bestLen || (best == nil && wt == "" && len(d) > bestLen) {
					return r
				}
				if wt != "" && len(wt) == bestLen {
					best = r
				}
			}
			break
		}
		if d == "/" || d == "." {
			break
		}
	}
	return best
}

func (a *App) matchProjectIndex(list []localstate.Project, dir string) int {
	if i := projectIndex(list, dir); i >= 0 {
		return i
	}
	repo := a.repoContainingDir(dir)
	if repo == nil {
		return -1
	}
	if i := projectIndex(list, repo.mainRoot); i >= 0 {
		return i
	}
	for i, p := range list {
		if repo.rootForDir(p.Dir) != "" {
			return i
		}
	}
	return -1
}

func withinManagedWorktree(root, dir string) bool {
	prefix := strings.TrimSuffix(root, "/") + "/.phroura/worktrees/"
	rest, ok := strings.CutPrefix(dir, prefix)
	name, _, _ := strings.Cut(rest, "/")
	return ok && proto.ValidWorktreeName(name)
}

// managedWorktreeOwnerProject resolves managed paths before the first Git reply.
func (a *App) managedWorktreeOwnerProject(dir string) string {
	var ownerDir string
	for _, p := range a.projects.List {
		if len(p.Dir) > len(ownerDir) && withinManagedWorktree(p.Dir, dir) {
			ownerDir = p.Dir
		}
	}
	if ownerDir == "" {
		return ""
	}
	// A project kept for a directory inside the tree is deeper, and the left
	// column groups the session under it: name it the same.
	if i := projectIndex(a.projects.List, dir); i >= 0 && len(a.projects.List[i].Dir) > len(ownerDir) {
		ownerDir = a.projects.List[i].Dir
	}
	return proto.SessionFolder(ownerDir, a.serverHome)
}

// worktreeOwnerProject names sessions in linked worktrees for their owning
// project or repository. Ordinary subdirectories in the main checkout keep
// their own folder names.
func (a *App) worktreeOwnerProject(dir string) string {
	dir = path.Clean(dir)
	if !path.IsAbs(dir) {
		return ""
	}
	repo := a.repoContainingDir(dir)
	if repo == nil {
		return ""
	}
	wt := repo.rootForDir(dir)
	if wt == "" {
		return ""
	}
	// The managed namespace ties a newly created tree to its main checkout
	// even before the next listing sees it.
	if wt == repo.mainRoot && !withinManagedWorktree(repo.mainRoot, dir) {
		return ""
	}
	if i := a.matchProjectIndex(a.projects.List, dir); i >= 0 {
		return proto.SessionFolder(a.projects.List[i].Dir, a.serverHome)
	}
	return proto.SessionFolder(repo.mainRoot, a.serverHome)
}

func (a *App) decorateGroups(groups []view.Group) []view.Group {
	a.updateWorktreeOccupancy()
	for i := range groups {
		g := &groups[i]
		if g.Other {
			continue
		}
		g.CanWorktree = false
		g.MainRoot = ""
		g.DefaultBranch = ""
		g.Worktrees = nil
		g.SessionWorktrees = nil
		projectDir := a.projectPath(g.Dir)
		repo := a.repoContainingDir(projectDir)
		if c := a.current; c != nil {
			a.refreshProjectWorktrees(c, g.Dir, false)
		}
		if repo == nil {
			continue
		}
		g.CanWorktree = a.gitRunSupported(a.current)
		g.MainRoot = repo.mainRoot
		g.DefaultBranch = repo.defaultBranch
		count := len(repo.worktrees) + len(repo.unlistedRoots)
		if count <= 1 {
			continue
		}
		out := make([]view.ProjectWorktree, 0, count)
		for _, w := range repo.worktrees {
			pw := view.ProjectWorktree{
				Path:    w.Path,
				Name:    path.Base(w.Path),
				Branch:  w.Branch,
				Main:    w.Main,
				Managed: isManagedWorktree(repo.mainRoot, w.Path),
				Changes: -1,
				Base:    cmp.Or(w.Base, repo.defaultBranch),
			}
			if w.Head != nil {
				pw.Head = *w.Head
			}
			if w.Changes != nil {
				pw.Changes = max(0, *w.Changes)
			}
			if w.BaseAhead != nil && w.BaseBehind != nil {
				pw.BaseKnown = true
				pw.BaseAhead = max(0, *w.BaseAhead)
				pw.BaseBehind = max(0, *w.BaseBehind)
			}
			out = append(out, pw)
		}
		for _, root := range repo.unlistedRoots {
			out = append(out, view.ProjectWorktree{
				Path:    root,
				Name:    path.Base(root),
				Managed: isManagedWorktree(repo.mainRoot, root),
				Changes: -1,
				Base:    repo.defaultBranch,
			})
		}
		g.Worktrees = out
		fallback := repo.rootForDir(projectDir)
		if fallback == "" {
			fallback = repo.mainRoot
		}
		sw := make(map[string]string, len(g.Sessions))
		for _, s := range g.Sessions {
			dir := a.sessionDir(s.Name)
			if s.Parent != "" {
				dir = a.groupingDir(s.Name)
			}
			wt := repo.rootForDir(dir)
			if wt == "" {
				wt = fallback
			}
			sw[s.Name] = wt
		}
		g.SessionWorktrees = sw
	}
	return groups
}

func (a *App) notifyWorktree(level view.NoticeLevel, text view.NoticeText, arg string) {
	if a.shutdown {
		return
	}
	n := view.Notice{Level: level, Text: text, Arg: arg}
	for _, queued := range a.m.Notices {
		if queued == n {
			return
		}
	}
	a.m.Notices = append(a.m.Notices, n)
	a.AfterFrame()
}

func (a *App) notifyWorktreeRemoval(wj *worktreeJob, result *proto.GitJobWorktree, done bool) {
	if result != nil {
		// Match the helper's diagnostics (§6.8). The warning is untrusted and
		// only selects a localized message.
		branch := result.Branch
		prefix := "worktree removed, but branch " + branch
		switch {
		case branch != "" && strings.HasPrefix(result.Warning, prefix+" was deleted while another worktree checked it out and could not be restored;"):
			a.notifyWorktree(view.NoticeWarning, view.NoticeWorktreeRemovedBranchUncertain, branch)
			return
		case branch != "" && (strings.HasPrefix(result.Warning, prefix+" was not deleted (") ||
			(result.Warning == "" && wj.deleteBranch && !result.BranchDeleted)):
			a.notifyWorktree(view.NoticeWarning, view.NoticeWorktreeRemovedBranchKept, branch)
			return
		case result.Warning != "":
			a.notifyWorktree(view.NoticeWarning, view.NoticeWorktreeRemovedWarning, "")
			return
		}
	}
	if done {
		a.notifyWorktree(view.NoticeInfo, view.NoticeWorktreeRemoved, wj.name)
	}
}

func (a *App) worktreeAction(act view.Action) {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		a.notifyWorktree(view.NoticeError, view.NoticeWorktreeFailed, "")
		return
	}
	serve := c.serveClient()
	repo := a.projectPath(act.Dir)
	if !serverPath(repo) {
		a.notifyWorktree(view.NoticeError, view.NoticeWorktreeFailed, "")
		return
	}
	var p proto.GitRunParams
	var wtName, removedPath string
	switch act.Kind {
	case view.DoNewWorktree:
		wtName = strings.TrimSpace(act.Name)
		p = proto.GitRunParams{
			Repo:     repo,
			Op:       proto.GitRunWorktreeAdd,
			Worktree: wtName,
			Base:     strings.TrimSpace(act.Base),
		}
	case view.DoRemoveWorktree:
		removedPath = cleanServerPath(act.Path)
		branch := strings.TrimSpace(act.Branch)
		head := strings.TrimSpace(act.Head)
		wtName = cmp.Or(branch, path.Base(removedPath))
		if branch == "" && head == "" {
			// Nothing would tie the forced remove to the tree the dialog
			// showed (a tree known only by its path, outside a truncated list).
			a.notifyWorktree(view.NoticeError, view.NoticeWorktreeFailed, wtName)
			return
		}
		p = proto.GitRunParams{
			Repo:         repo,
			Op:           proto.GitRunWorktreeRemove,
			Worktree:     removedPath,
			Branch:       branch,
			Head:         head,
			Detach:       branch == "" && head != "" && !act.DeleteBranch,
			Force:        act.On,
			DeleteBranch: act.DeleteBranch,
		}
	default:
		return
	}
	if p.Validate() != nil {
		a.notifyWorktree(view.NoticeError, view.NoticeWorktreeFailed, wtName)
		return
	}
	var tab *diffTab
	if act.Tab != "" {
		if dt, ok := a.rightTabs[act.Tab].(*diffTab); ok && (dt.diff.Repo != "" || dt.requestRepo != "") {
			tab = dt
		}
	}
	if tab != nil && tab.gitRunning() {
		a.notifyWorktree(view.NoticeError, view.NoticeWorktreeBusy, wtName)
		return
	}
	a.initWorktrees()
	job := &view.GitJob{Op: p.Op, State: view.GitJobRunning, Started: a.now(), Exit: -1}
	var tabSeq uint64
	var pend *worktreePending
	if tab != nil {
		tab.diff.Job = job
		tabSeq = tab.retargetSeq
		pend = &worktreePending{conn: c, viewJob: job}
		a.worktrees.pending[tab.id] = pend
	}
	lost := c.gitLost
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		r, serveConn, err := serve.GitRunConn(ctx, p)
		a.o.Platform.Post(func() {
			if tab != nil && a.worktrees.pending[tab.id] == pend {
				delete(a.worktrees.pending, tab.id)
			}
			if !a.live(c) || c.gitLost != lost {
				if tab != nil && a.rightTabs[tab.id] == tab && tab.diff.Job == job {
					if err != nil {
						tab.diff.Job.State = view.GitJobFailed
					} else {
						tab.diff.Job.State = view.GitJobLost
					}
					a.AfterFrame()
				}
				return
			}
			if err != nil {
				pe, ok := proto.AsError(err)
				busy := ok && pe.Code == proto.CodeBusy
				if tab != nil && a.rightTabs[tab.id] == tab && tab.diff.Job == job {
					tab.diff.Job.State = view.GitJobFailed
					if busy {
						tab.diff.Job.Reason = gitBusyReason
					}
				}
				if busy {
					a.notifyWorktree(view.NoticeError, view.NoticeWorktreeBusy, wtName)
				} else {
					a.notifyWorktree(view.NoticeError, view.NoticeWorktreeFailed, wtName)
				}
				a.AfterFrame()
				return
			}
			a.worktrees.jobs[r.Job] = &worktreeJob{
				conn:         c,
				serveConn:    serveConn,
				op:           p.Op,
				repo:         repo,
				name:         wtName,
				removedPath:  removedPath,
				project:      act.Project,
				agent:        act.Agent,
				openSession:  act.Kind == view.DoNewWorktree && act.On,
				deleteBranch: act.DeleteBranch,
				tab:          act.Tab,
				viewJob:      job,
				retargetSeq:  tabSeq,
			}
			if early, ok := a.gitEarly[r.Job]; ok {
				delete(a.gitEarly, r.Job)
				a.worktreeJobEnded(c, early)
				return
			}
			if pend != nil && pend.cancel {
				a.sendWorktreeGitCancel(c, serveConn, r.Job)
			}
		})
	})
}

func (a *App) sendWorktreeGitCancel(c *connection, serveConn *proto.Conn, id string) {
	if c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve := c.serveClient()
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		if err := serve.GitCancelConn(ctx, serveConn, id); err != nil {
			a.logf("git cancel failed (%s)", codeReason(err))
		}
	})
}

func (a *App) cancelWorktreeGit(tab *diffTab) bool {
	if tab == nil || tab.diff.Job == nil || tab.diff.Job.State != view.GitJobRunning {
		return false
	}
	for id, wj := range a.worktrees.jobs {
		if wj.tab == tab.id && wj.viewJob == tab.diff.Job {
			a.sendWorktreeGitCancel(wj.conn, wj.serveConn, id)
			return true
		}
	}
	if pend := a.worktrees.pending[tab.id]; pend != nil && pend.viewJob == tab.diff.Job {
		pend.cancel = true
		return true
	}
	return false
}

func (a *App) worktreeJobEnded(c *connection, j proto.GitJob) bool {
	a.initWorktrees()
	wj, ok := a.worktrees.jobs[j.Job]
	if !ok {
		if j.Op == proto.GitRunWorktreeAdd || j.Op == proto.GitRunWorktreeRemove {
			if a.live(c) {
				if a.gitEarly == nil {
					a.gitEarly = map[string]proto.GitJob{}
				}
				if len(a.gitEarly) < 16 {
					a.gitEarly[j.Job] = j
				}
			}
			return true
		}
		return false
	}
	if wj.conn != c {
		return true
	}
	delete(a.worktrees.jobs, j.Job)
	var tab *diffTab
	if wj.tab != "" {
		if dt, ok := a.rightTabs[wj.tab].(*diffTab); ok {
			tab = dt
		}
	}
	if tab != nil && tab.diff.Job == wj.viewJob && tab.diff.Job != nil && tab.diff.Job.State == view.GitJobRunning {
		if j.State == proto.GitJobDone {
			tab.diff.Job = nil
		} else {
			job := tab.diff.Job
			reason := j.Reason
			if j.Op == proto.GitRunWorktreeRemove && reason == proto.GitJobBusy {
				reason = "in_use"
			}
			job.Reason, job.ServeEnv, job.Output, job.Cut, job.Exit = reason, j.Env == proto.GitEnvServe, j.Output, j.OutputTruncated, -1
			if j.Exit != nil {
				job.Exit = *j.Exit
			}
			if j.State == proto.GitJobCanceled {
				job.State = view.GitJobCanceled
			} else {
				job.State = view.GitJobFailed
			}
		}
	}
	switch j.State {
	case proto.GitJobDone:
		a.refreshProjectWorktrees(c, wj.repo, true)
		switch j.Op {
		case proto.GitRunWorktreeAdd:
			createdPath := ""
			if j.Worktree != nil {
				createdPath = cleanServerPath(j.Worktree.Path)
			}
			if j.Worktree != nil && j.Worktree.Warning != "" {
				// The only warning worktree.add gives (protocol §6.8).
				a.notifyWorktree(view.NoticeWarning, view.NoticeWorktreeCreatedNotIgnored, wj.name)
			} else {
				a.notifyWorktree(view.NoticeInfo, view.NoticeWorktreeCreated, wj.name)
			}
			if tab != nil && a.rightTabs[tab.id] == tab && tab.retargetSeq == wj.retargetSeq && serverPath(createdPath) {
				a.retargetDiff(tab, createdPath)
			}
			if wj.openSession && serverPath(createdPath) {
				a.newSession(view.Action{Kind: view.DoNewSession, Project: wj.project, Dir: createdPath, Agent: wj.agent})
			}
		case proto.GitRunWorktreeRemove:
			a.notifyWorktreeRemoval(wj, j.Worktree, true)
			fallbackRoot := wj.repo
			if repo := a.repoContainingDir(wj.repo); repo != nil && repo.mainRoot != "" {
				fallbackRoot = repo.mainRoot
			}
			for _, rt := range a.rightTabs {
				dt, ok := rt.(*diffTab)
				if !ok {
					continue
				}
				if wj.removedPath != "" && (dt.diff.Repo == wj.removedPath || dt.requestRepo == wj.removedPath) {
					if serverPath(fallbackRoot) && fallbackRoot != wj.removedPath {
						a.retargetDiff(dt, fallbackRoot)
					}
				}
			}
		}
	case proto.GitJobCanceled:
		if j.Worktree != nil {
			a.refreshProjectWorktrees(c, wj.repo, true)
			if j.Op == proto.GitRunWorktreeRemove {
				a.notifyWorktreeRemoval(wj, j.Worktree, false)
				fallbackRoot := wj.repo
				if repo := a.repoContainingDir(wj.repo); repo != nil && repo.mainRoot != "" {
					fallbackRoot = repo.mainRoot
				}
				for _, rt := range a.rightTabs {
					dt, ok := rt.(*diffTab)
					if !ok {
						continue
					}
					if wj.removedPath != "" && (dt.diff.Repo == wj.removedPath || dt.requestRepo == wj.removedPath) {
						if serverPath(fallbackRoot) && fallbackRoot != wj.removedPath {
							a.retargetDiff(dt, fallbackRoot)
						}
					}
				}
			}
		}
	default:
		a.refreshProjectWorktrees(c, wj.repo, true)
		switch j.Reason {
		case proto.GitJobDirty:
			a.notifyWorktree(view.NoticeError, view.NoticeWorktreeDirty, wj.name)
		case proto.GitJobUnmerged:
			a.notifyWorktree(view.NoticeError, view.NoticeWorktreeUnmerged, wj.name)
		case proto.GitJobChanged:
			a.notifyWorktree(view.NoticeError, view.NoticeWorktreeChanged, wj.name)
		case proto.GitJobBusy:
			a.notifyWorktree(view.NoticeError, view.NoticeWorktreeInUse, wj.name)
		default:
			a.notifyWorktree(view.NoticeError, view.NoticeWorktreeFailed, wj.name)
		}
	}
	a.AfterFrame()
	return true
}

func (a *App) worktreeJobsLost(c *connection) {
	for tabID, pend := range a.worktrees.pending {
		if pend.conn != c {
			continue
		}
		delete(a.worktrees.pending, tabID)
		if tab, ok := a.rightTabs[tabID].(*diffTab); ok && tab.diff.Job == pend.viewJob &&
			tab.diff.Job != nil && tab.diff.Job.State == view.GitJobRunning {
			tab.diff.Job.State = view.GitJobLost
		}
	}
	if len(a.worktrees.jobs) == 0 {
		return
	}
	for id, wj := range a.worktrees.jobs {
		if wj.conn != c {
			continue
		}
		delete(a.worktrees.jobs, id)
		if wj.tab != "" {
			if tab, ok := a.rightTabs[wj.tab].(*diffTab); ok && tab.diff.Job == wj.viewJob &&
				tab.diff.Job != nil && tab.diff.Job.State == view.GitJobRunning {
				tab.diff.Job.State = view.GitJobLost
			}
		}
	}
}
