package app

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// sessionAuto is what the right pane's automatic showing knows of a session
// (ADR-0014, DESIGN §9.11.8). UI thread.
type sessionAuto struct {
	name    string
	browsed bool // the project's folder had its one chance to open
	// chosen is the tab last seen chosen in the session's pane: another one
	// there means the user chose it, and a tab they chose is theirs.
	chosen string

	// repos are the repositories listed, each told by its first worktree, and
	// their worktrees then: the first listing of one gave its baseline.
	repos   map[string][]string
	states  map[string]string // worktree root → its fingerprint, "" before one could be read
	shown   map[string]bool   // worktree roots shown in the changes under way
	current string            // the worktree the session works in, "" outside a repository
	workDir string            // the directory the last look started from
	// branch is the branch checked out in current, "" for none, and sync
	// how it stands to its upstream: the tab bar's (ADR-0031). Looks go on
	// for them with the setting off, nothing being shown then.
	branch string
	sync   view.GitSync

	busy, pending               bool
	next                        time.Time
	timer                       func()
	generation, timerGeneration uint64

	stop, stopGit func()
	watchRoot     string
	watchConn     *connection
}

func (s *sessionAuto) stopTimer() {
	s.timerGeneration++
	if s.timer != nil {
		s.timer()
		s.timer = nil
	}
}

func (s *sessionAuto) stopWatch() {
	if s.stop != nil {
		s.stop()
	}
	if s.stopGit != nil {
		s.stopGit()
	}
	s.stop, s.stopGit, s.watchRoot, s.watchConn = nil, nil, "", nil
}

// halt ends what is under way, keeping what the session knows.
func (s *sessionAuto) halt() {
	s.generation++
	s.stopTimer()
	s.stopWatch()
	s.busy, s.pending = false, false
	s.next = time.Time{}
}

// forget makes the next listing of any repository a baseline.
func (s *sessionAuto) forget() {
	s.repos, s.states, s.shown, s.current = nil, nil, nil, ""
}

// markShown counts the worktree's changes under way as shown.
func (s *sessionAuto) markShown(root string) {
	if s.shown == nil {
		s.shown = map[string]bool{}
	}
	s.shown[root] = true
}

// take notes what a listing says and returns the worktrees whose new changes
// are to be shown, the one to end up chosen last. The first listing of a
// repository is only a baseline, changes already there not being "changes
// appearing"; a worktree that came to be clean starts over; one shown stays
// quiet until then, also while the session works in another repository; one
// another session works in is that session's. A worktree that could not be
// read keeps what is known of it, and one no longer listed is forgotten: made
// again at that path, it is a new one.
func (s *sessionAuto) take(r proto.GitWorktreesResult, others map[string]bool) []string {
	if len(r.Worktrees) == 0 {
		return nil
	}
	if s.repos == nil {
		s.repos, s.states = map[string][]string{}, map[string]string{}
	}
	repo := r.Worktrees[0].Path
	before, listed := s.repos[repo]
	first := !listed
	var changed []string
	roots := make([]string, 0, len(r.Worktrees))
	for _, w := range r.Worktrees {
		roots = append(roots, w.Path)
		prev, known := s.states[w.Path]
		if w.Changes == nil || w.State == nil {
			if !known {
				s.states[w.Path] = ""
			}
			continue
		}
		s.states[w.Path] = *w.State
		if *w.Changes == 0 {
			delete(s.shown, w.Path)
			continue
		}
		baseline := first || known && prev == ""
		if baseline || *w.State == prev || s.shown[w.Path] || others[w.Path] {
			continue
		}
		changed = append(changed, w.Path)
	}
	if !r.Truncated {
		for _, root := range before {
			if !slices.Contains(roots, root) {
				delete(s.states, root)
				delete(s.shown, root)
			}
		}
	}
	s.repos[repo] = roots
	if len(changed) == 0 {
		return nil
	}
	last := changed[0]
	if slices.Contains(changed, r.Current) {
		last = r.Current
	}
	shows := slices.DeleteFunc(slices.Clone(changed), func(root string) bool { return root == last })
	shows = append(shows, last)
	for _, root := range shows {
		s.markShown(root)
	}
	return shows
}

// cleanWorktrees returns r with the server's paths, which are not to be
// trusted, cleaned, and the entries not naming one dropped.
func cleanWorktrees(r proto.GitWorktreesResult) proto.GitWorktreesResult {
	r.Worktrees = slices.DeleteFunc(slices.Clone(r.Worktrees), func(w proto.GitWorktree) bool { return !serverPath(w.Path) })
	for i := range r.Worktrees {
		r.Worktrees[i].Path = path.Clean(r.Worktrees[i].Path)
	}
	r.Current = cleanServerPath(r.Current)
	return r
}

func cleanServerPath(p string) string {
	if !serverPath(p) {
		return ""
	}
	return path.Clean(p)
}

// worktreeOf is the worktree dir is in: the deepest, as a linked worktree
// may lie inside the main one. "" when it is in none of them.
func worktreeOf(worktrees []proto.GitWorktree, dir string) string {
	found := ""
	for _, w := range worktrees {
		if (dir == w.Path || strings.HasPrefix(dir, strings.TrimSuffix(w.Path, "/")+"/")) && len(w.Path) > len(found) {
			found = w.Path
		}
	}
	return found
}

// sessionWorkDir is the directory the session named name is working in, as
// far as the window can tell: what the agent's hook said, the active pane's,
// session_path (ADR-0014, ADR-0032). "" when none is known.
func (a *App) sessionWorkDir(name string) string {
	if st, ok := a.statuses[name]; ok && st.cwd != "" {
		return st.cwd
	}
	if a.tmux != nil {
		for _, ts := range a.tmux.Sessions {
			if ts.Name != name {
				continue
			}
			if pane, _ := sessionPanes(ts); pane != nil {
				if dir := cleanServerPath(pane.CWD); dir != "" {
					return dir
				}
			}
			break
		}
	}
	dir := a.sessionDir(name)
	return dir
}

func (a *App) autoFor(name string) *sessionAuto {
	if a.autos == nil {
		a.autos = map[string]*sessionAuto{}
	}
	s := a.autos[name]
	if s == nil {
		s = &sessionAuto{name: name}
		a.autos[name] = s
	}
	return s
}

// dropAuto forgets a session that is gone.
func (a *App) dropAuto(name string) {
	if s := a.autos[name]; s != nil {
		s.halt()
		delete(a.autos, name)
	}
	if a.autoSeen == name {
		a.autoSeen = ""
	}
}

// renameAuto follows a session's new name.
func (a *App) renameAuto(old, name string) {
	if s := a.autos[old]; s != nil {
		delete(a.autos, old)
		s.name = name
		a.autos[name] = s
	}
	if a.autoSeen == old {
		a.autoSeen = name
	}
}

// syncAutoShow runs at the end of every frame, once a.m.Right is the shown
// session's. It may run again from within itself: openBrowseTab ends a frame
// of its own. The looks it asks for also tell the tab bar the branch, so they
// go on with the setting off. UI thread.
func (a *App) syncAutoShow() {
	name := a.m.Shown
	for other, s := range a.autos {
		if other != name {
			s.stopWatch()
		}
	}
	if a.shutdown {
		return
	}
	if on := a.m.Settings.AutoChanges; on != a.autoOn {
		// Turned on again it starts from a new baseline, whatever shows now;
		// turned off, nothing a look under way finds is to be shown.
		for _, other := range a.autos {
			other.halt()
			other.forget()
		}
		a.autoSeen, a.autoOn = "", on
	}
	if name == "" || name == unownedOwner {
		a.autoSeen = ""
		a.showBranch(nil)
		return
	}
	s := a.autoFor(name)
	a.showBranch(s)
	a.noteChosen(s)
	a.syncAutoBrowse(name, s)
	dir := a.sessionWorkDir(name)
	switch {
	case a.autoSeen != name:
		a.autoSeen, s.workDir = name, dir
		s.stopTimer()
		s.next = time.Time{}
		a.requestAutoCheck(name)
	case s.workDir != dir:
		s.workDir = dir
		a.requestAutoCheck(name)
	}
}

// noteChosen takes the tab chosen in the shown pane as the user's when it is
// not the one last seen there, or when the keyboard's focus came into the
// pane: a press on a tab or a row, even the one already chosen, and typing in
// a filter all bring it there. UI thread.
func (a *App) noteChosen(s *sessionAuto) {
	right := &a.m.Right
	chosen := ""
	if right.Chosen >= 0 && right.Chosen < len(right.Tabs) {
		chosen = right.Tabs[right.Chosen].ID
	}
	moved := chosen != s.chosen
	s.chosen = chosen
	if moved || a.m.RightFocused {
		if tab := a.rightTabs[chosen]; tab != nil {
			tab.tabState().auto = false
		}
	}
}

// noteDiffClosed counts the changes the tab the user is closing shows as shown:
// those stay closed until the worktree comes clean, whoever opened the tab.
// UI thread.
func (a *App) noteDiffClosed(id string) {
	tab, ok := a.rightTabs[id].(*diffTab)
	if !ok || tab.owner == unownedOwner || tab.diff.Repo == "" || len(tab.diff.Files) == 0 {
		return
	}
	if owner := tab.sessionName(); owner != "" {
		a.autoFor(owner).markShown(tab.diff.Repo)
	}
}

// syncAutoBrowse gives the project's folder its one chance to open, once the
// session's group is known and the connection can read it. A session whose
// pane already has something is not touched, nor is one seen while the
// setting was off.
func (a *App) syncAutoBrowse(name string, s *sessionAuto) {
	if s.browsed {
		return
	}
	_, dir := a.projectDirOf(name)
	c := a.current
	if !serverPath(dir) || c == nil || !a.live(c) || c.files == nil {
		return
	}
	s.browsed = true
	if a.m.Settings.AutoBrowse && len(a.m.Right.Tabs) == 0 {
		a.autoBrowse(name, s, dir)
	}
}

func (a *App) autoBrowse(name string, s *sessionAuto, dir string) {
	hidden := a.m.Panes.RightHidden
	tab, err := a.openBrowseTab(name, dir, "", true)
	a.m.Panes.RightHidden = hidden
	if err != nil {
		return
	}
	tab.browse.Root = path.Clean(dir)
	tab.auto = true
	s.chosen = tab.id
	// The pane changed after the window drew it: one further frame.
	a.o.Platform.Post(func() {})
}

// requestAutoCheck asks for a look at the session's worktrees, at most one
// every browseGitInterval. UI thread.
func (a *App) requestAutoCheck(name string) {
	if a.shutdown || name == "" || name == unownedOwner || !a.hasRow(name) {
		return
	}
	s := a.autoFor(name)
	s.pending = true
	a.startAutoCheck(s)
}

func (a *App) startAutoCheck(s *sessionAuto) {
	if !s.pending || s.busy {
		return
	}
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve := c.serveClient()
	hello, ready := serve.Hello()
	if !ready || !hello.Git.Available {
		return
	}
	if delay := s.next.Sub(a.now()); delay > 0 {
		if s.timer == nil {
			epoch := s.timerGeneration
			s.timer = a.after(delay, func() {
				if a.autos[s.name] == s && s.timerGeneration == epoch {
					s.timer = nil
					a.startAutoCheck(s)
				}
			})
		}
		return
	}
	s.stopTimer()
	dir := a.sessionWorkDir(s.name)
	group := a.sessionDir(s.name)
	if !serverPath(dir) {
		s.pending = false
		return
	}
	s.busy, s.pending, s.next, s.workDir = true, false, a.now().Add(browseGitInterval), dir
	generation := s.generation
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		queriedDir := dir
		result, err := serve.GitWorktrees(ctx, proto.GitWorktreesParams{Repo: queriedDir})
		if isNotFound(err) && serverPath(group) && group != dir {
			// As opening the changes does: where the work is not a repository,
			// the project may still be one.
			queriedDir = group
			result, err = serve.GitWorktrees(ctx, proto.GitWorktreesParams{Repo: queriedDir})
		}
		a.o.Platform.Post(func() {
			if a.autos[s.name] != s || s.generation != generation || !a.live(c) {
				return
			}
			s.busy = false
			if err != nil {
				if isNotFound(err) {
					s.current, s.branch, s.sync = "", "", view.GitSync{}
					a.showBranch(a.autos[a.m.Shown])
					a.syncAutoWatch(s, c)
				} else {
					a.logf("worktree listing failed (%s)", codeReason(err))
				}
			} else {
				a.autoChecked(s, c, queriedDir, cleanWorktrees(result))
			}
			a.startAutoCheck(s)
		})
	})
}

func isNotFound(err error) bool {
	pe, ok := proto.AsError(err)
	return ok && pe.Code == proto.CodeNotFound
}

func (a *App) autoChecked(s *sessionAuto, c *connection, queriedDir string, r proto.GitWorktreesResult) {
	s.current = r.Current
	a.noteRepoWorktrees(c, queriedDir, r)
	s.branch, s.sync = "", view.GitSync{}
	for _, w := range r.Worktrees {
		if w.Path == r.Current {
			s.branch, s.sync = w.Branch, worktreeSync(w)
		}
	}
	a.showBranch(a.autos[a.m.Shown])
	if a.m.Settings.AutoChanges {
		for _, root := range s.take(r, a.otherWorktrees(s.name, r)) {
			a.autoShowChanges(s, root)
		}
	}
	a.syncAutoWatch(s, c)
}

// worktreeSync is how w's branch stands to its upstream, as the Git tab
// takes it from git.changes.
func worktreeSync(w proto.GitWorktree) view.GitSync {
	sync := view.GitSync{Upstream: w.Upstream, Ahead: -1, Behind: -1}
	if w.Ahead != nil && w.Behind != nil {
		sync.Ahead, sync.Behind = max(0, *w.Ahead), max(0, *w.Behind)
	}
	return sync
}

// showBranch puts the branch s knows of in the tab bar, none for a nil s,
// with one further frame when that changes it: it may come after the window
// drew the frame. UI thread.
func (a *App) showBranch(s *sessionAuto) {
	branch, sync := "", view.GitSync{}
	if s != nil {
		branch, sync = s.branch, s.sync
	}
	if a.m.Branch == branch && a.m.BranchSync == sync {
		return
	}
	a.m.Branch, a.m.BranchSync = branch, sync
	a.o.Platform.Post(func() {})
}

// otherWorktrees are the worktrees of r that other sessions work in, which
// are theirs to show; the one this session works in stays its own too.
func (a *App) otherWorktrees(name string, r proto.GitWorktreesResult) map[string]bool {
	others := map[string]bool{}
	for _, g := range a.m.Groups {
		for _, session := range g.Sessions {
			if session.Name == name {
				continue
			}
			if root := worktreeOf(r.Worktrees, a.sessionWorkDir(session.Name)); root != "" {
				others[root] = true
			}
		}
	}
	delete(others, r.Current)
	return others
}

// autoShowChanges opens the worktree's changes in owner's pane, and shows
// them only where that takes nothing from the user (ADR-0014): focus, the
// window and the layout stay as they are, as does the chosen tab unless
// mayTakeRight. UI thread.
func (a *App) autoShowChanges(s *sessionAuto, root string) {
	owner := s.name
	var tab *diffTab
	for _, model := range a.rightPane(owner).Tabs {
		if t, ok := a.rightTabs[model.ID].(*diffTab); ok && (t.diff.Repo == root || t.requestRepo == root) {
			tab = t
			break
		}
	}
	if tab == nil {
		made, err := a.newDiffTab(owner, root, "", "HEAD", false, false)
		if err != nil {
			return
		}
		tab = made
		// It asks nothing of a tab of the user's it may yet merge into.
		tab.auto, tab.plain = true, true
	}
	a.requestDiff(tab)
	if !a.mayTakeRight(owner) {
		return
	}
	right := a.rightPane(owner)
	right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == tab.id })
	s.chosen = tab.id
	// The pane changed outside any frame's building.
	a.o.Platform.Post(func() {})
}

// mayTakeRight reports whether automatic showing may change the tab chosen
// in owner's pane: nothing is chosen, or what is was opened automatically
// and the user has not touched it. A pinned tab and the Unassigned page are
// choices of the user's; a pane with the focus or the pointer in it is in
// use, and what is under the pointer is not to move. UI thread.
func (a *App) mayTakeRight(owner string) bool {
	right := a.rightPane(owner)
	if right.Inbox || owner == a.m.Shown && (a.m.RightFocused || a.m.RightHovered) {
		return false
	}
	if right.Chosen < 0 || right.Chosen >= len(right.Tabs) {
		return true
	}
	chosen := right.Tabs[right.Chosen]
	if chosen.Pinned {
		return false
	}
	tab := a.rightTabs[chosen.ID]
	return tab != nil && tab.tabState().auto
}

// syncAutoWatch keeps the session's watches on its current worktree, for the
// shown session only: recursive watches are not cheap, and a session behind
// looks when its agent reports and when it is switched to. The git directory
// is watched too, for a commit leaves the work tree as it was. UI thread.
func (a *App) syncAutoWatch(s *sessionAuto, c *connection) {
	if s.name != a.m.Shown || s.current == "" || !a.m.Settings.AutoChanges || !a.live(c) {
		s.stopWatch()
		return
	}
	if s.watchRoot == s.current && s.watchConn == c {
		return
	}
	s.stopWatch()
	root := s.current
	s.watchRoot, s.watchConn = root, c
	event := func(e chanb.FSEvent) {
		if a.autos[s.name] != s || s.watchRoot != root || s.watchConn != c {
			return
		}
		if e.Ended {
			// The next look watches anew, if the worktree is still there.
			s.stopWatch()
		}
		a.requestAutoCheck(s.name)
	}
	s.stop = a.watchDirectory(c, root, true, []string{".git", ".phroura", "node_modules"}, event, nil)
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		dir := gitDir(ctx, c.files, root)
		a.o.Platform.Post(func() {
			if a.autos[s.name] == s && s.watchRoot == root && s.watchConn == c && s.stopGit == nil && a.live(c) {
				s.stopGit = a.watchDir(c, dir, event)
			}
		})
	})
}

func (a *App) autosDisconnected(c *connection) {
	for _, s := range a.autos {
		if s.watchConn == c || a.current == c {
			s.halt()
		}
	}
}

// autosReady looks again at the shown session, which is watched anew; the
// others look when they next report or show. What changed while away counts
// as changed, the baseline being kept.
func (a *App) autosReady() {
	for _, s := range a.autos {
		s.halt()
	}
	a.autoSeen = ""
	a.syncAutoShow()
}
