package app

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// projectIndex compares literal server paths at segment boundaries, deepest first.
func projectIndex(list []localstate.Project, dir string) int {
	if !path.IsAbs(dir) {
		return -1
	}
	dir = path.Clean(dir)
	best := -1
	for i, p := range list {
		if !path.IsAbs(p.Dir) {
			continue
		}
		if dir == p.Dir || strings.HasPrefix(dir, strings.TrimSuffix(p.Dir, "/")+"/") {
			if best < 0 || len(p.Dir) > len(list[best].Dir) {
				best = i
			}
		}
	}
	return best
}

func projectGroups(prev []view.Group, projects localstate.Projects, home string, dirOf func(widget.Session, view.Group) string) []view.Group {
	return projectGroupsWithIndex(prev, projects, home, dirOf, projectIndex)
}

func projectGroupsWithIndex(prev []view.Group, projects localstate.Projects, home string, dirOf func(widget.Session, view.Group) string, indexOf func([]localstate.Project, string) int) []view.Group {
	if indexOf == nil {
		indexOf = projectIndex
	}
	out := make([]view.Group, 0, len(projects.List)+1)
	for _, p := range projects.List {
		g := view.Group{Dir: p.Dir, Project: proto.SessionFolder(p.Dir, home), Label: p.Label, Pinned: p.Pinned, Collapsed: p.Collapsed}
		for _, old := range prev {
			if !old.Other && old.Dir == p.Dir {
				g.History = old.History
				break
			}
		}
		out = append(out, g)
	}
	other := view.Group{Other: true, Collapsed: !projects.OtherOpen, Folders: map[string]string{}}
	for _, old := range prev {
		for _, row := range old.Sessions {
			dir := dirOf(row, old)
			index := indexOf(projects.List, dir)
			g := &other
			if index >= 0 {
				g = &out[index]
			} else if dir != "" {
				other.Folders[row.Name] = proto.SessionFolder(dir, home)
			}
			g.Sessions = append(g.Sessions, row)
			if cv, ok := old.Resumes[row.Name]; ok {
				if g.Resumes == nil {
					g.Resumes = map[string]view.Conversation{}
				}
				g.Resumes[row.Name] = cv
			}
		}
	}
	// Stable sorting preserves storage order within the pinned section.
	slices.SortStableFunc(out, func(a, b view.Group) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		if a.Pinned {
			return 0
		}
		return cmp.Or(cmp.Compare(cmp.Or(a.Label, a.Project), cmp.Or(b.Label, b.Project)), cmp.Compare(a.Dir, b.Dir))
	})
	if len(other.Sessions) > 0 {
		out = append(out, other)
	}
	for i := range out {
		slices.SortFunc(out[i].Sessions, compareSessionRows)
	}
	return out
}

func fillOtherFolders(groups []view.Group, home string, dirOf func(string) string) {
	for i := range groups {
		if !groups[i].Other {
			continue
		}
		groups[i].Folders = map[string]string{}
		for _, row := range groups[i].Sessions {
			if dir := dirOf(row.Name); dir != "" {
				groups[i].Folders[row.Name] = proto.SessionFolder(dir, home)
			}
		}
	}
}

func (a *App) reorderProjects(groups []view.Group) []view.Group {
	out := projectGroupsWithIndex(groups, a.projects, a.serverHome, func(row widget.Session, old view.Group) string {
		if row.Parent != "" {
			return a.sessionDir(row.Parent)
		}
		return a.sessionDir(row.Name)
	}, a.matchProjectIndex)
	fillOtherFolders(out, a.serverHome, a.sessionDir)
	if n := len(out); a.m.NoTmux && n > 0 && out[n-1].Other {
		// Without tmux, Other holds the one plain shell, which stays on top
		// under the line saying so (ADR-0032).
		out = append(out[n-1:], out[:n-1]...)
	}
	return out
}

func (a *App) rebuildGroups(groups []view.Group) {
	a.m.Groups = a.withResumable(groups)
	a.m.Groups = a.reorderProjects(a.m.Groups)
	a.m.Groups = a.attachHistory(a.m.Groups, a.history)
	a.m.Groups = a.decorateGroups(a.m.Groups)
	a.projectCandidates()
}

func (a *App) refreshProjects() {
	a.m.SessionsOnly = a.projects.SessionsOnly
	if a.tmux != nil {
		a.regroup()
	} else {
		a.rebuildGroups(a.m.Groups)
	}
}

func (a *App) loadProjects() {
	if a.o.LoadProjects == nil {
		a.projectsReady = true
		return
	}
	a.o.LoadProjects(func(p localstate.Projects, exists bool) {
		if a.shutdown || a.projectsReady {
			return
		}
		a.projectsReady, a.projectsRecorded = true, exists
		a.projects = p
		a.projects.List = slices.Clone(p.List)
		// User actions issued during the read apply to the loaded value, in order.
		for _, action := range a.projectWaiting {
			a.editProject(action)
		}
		a.projectWaiting = nil
		a.refreshProjects()
	})
}

func (a *App) saveProjects() {
	a.projectsRecorded = true
	if a.o.ProjectsChanged != nil {
		p := a.projects
		p.List = slices.Clone(p.List)
		a.o.ProjectsChanged(p)
	}
}

func (a *App) projectPath(dir string) string {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		if !path.IsAbs(a.serverHome) {
			return ""
		}
		dir = path.Join(a.serverHome, strings.TrimPrefix(dir, "~"))
	}
	if !path.IsAbs(dir) {
		return ""
	}
	return path.Clean(dir)
}

// ensureProject adds a user-selected folder, or opens its containing project.
// New-session completion alone uses containing=true; resume and agent calls do not.
func (a *App) ensureProject(dir string, containing bool) bool {
	dir = a.projectPath(dir)
	if dir == "" {
		return false
	}
	i := slices.IndexFunc(a.projects.List, func(p localstate.Project) bool { return p.Dir == dir })
	if containing {
		i = a.matchProjectIndex(a.projects.List, dir)
	}
	if i >= 0 {
		if !a.projects.List[i].Collapsed {
			return false
		}
		a.projects.List[i].Collapsed = false
	} else {
		if len(a.projects.List) >= view.MaxProjects {
			return false
		}
		a.projects.List = append(a.projects.List, localstate.Project{Dir: dir})
	}
	return true
}

func (a *App) editProject(act view.Action) {
	if !a.projectsReady {
		a.projectWaiting = append(a.projectWaiting, act)
		return
	}
	before := slices.Clone(a.projects.List)
	otherOpen, sessionsOnly := a.projects.OtherOpen, a.projects.SessionsOnly
	dir := a.projectPath(act.Dir)
	i := slices.IndexFunc(a.projects.List, func(p localstate.Project) bool { return p.Dir == dir })
	switch act.Kind {
	case view.DoAddProject:
		a.ensureProject(act.Dir, false)
		if dir != "" && a.current != nil {
			a.refreshProjectWorktrees(a.current, dir, true)
		}
	case view.DoNewSession:
		a.ensureProject(act.Dir, true)
	case view.DoCollapseProject:
		if act.Dir == "" {
			a.projects.OtherOpen = !act.On
		} else if i >= 0 {
			a.projects.List[i].Collapsed = act.On
		}
	case view.DoSessionsOnly:
		a.projects.SessionsOnly = act.On
	case view.DoRemoveProject:
		if i >= 0 {
			a.projects.List = slices.Delete(a.projects.List, i, i+1)
		}
	case view.DoRenameProject:
		if i >= 0 {
			label := strings.TrimSpace(strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return -1
				}
				return r
			}, act.Name))
			runes := []rune(label)
			label = string(runes[:min(64, len(runes))])
			if label == proto.SessionFolder(dir, a.serverHome) {
				label = ""
			}
			a.projects.List[i].Label = label
		}
	case view.DoPlaceProject:
		if i >= 0 {
			p := a.projects.List[i]
			p.Pinned = act.On
			a.projects.List = slices.Delete(a.projects.List, i, i+1)
			if act.On {
				pinned := make([]localstate.Project, 0, len(a.projects.List)+1)
				var rest []localstate.Project
				for _, item := range a.projects.List {
					if item.Pinned {
						pinned = append(pinned, item)
					} else {
						rest = append(rest, item)
					}
				}
				pinned = slices.Insert(pinned, max(0, min(act.Index, len(pinned))), p)
				a.projects.List = append(pinned, rest...)
			} else {
				a.projects.List = append(a.projects.List, p)
			}
		}
	}
	if slices.Equal(before, a.projects.List) && otherOpen == a.projects.OtherOpen && sessionsOnly == a.projects.SessionsOnly {
		return
	}
	a.saveProjects()
	a.refreshProjects()
}

// migrateProjects runs only once the record and the first visible snapshot are
// known. Saving an empty result prevents a future connection from importing again.
func (a *App) migrateProjects() {
	if !a.projectsReady || a.projectsRecorded || a.tmux == nil || a.m.NoTmux || a.m.ListHeld {
		return
	}
	dirs := map[string]bool{}
	for _, ts := range a.tmux.Sessions {
		if dir := a.groupingDir(ts.Name); path.IsAbs(dir) {
			dirs[dir] = true
		}
	}
	for dir := range recentHistoryDirs(a.history, a.now()) {
		dirs[dir] = true
	}
	keys := make([]string, 0, len(dirs))
	for dir := range dirs {
		keys = append(keys, dir)
	}
	slices.Sort(keys)
	for _, dir := range keys[:min(len(keys), view.MaxProjects)] {
		a.projects.List = append(a.projects.List, localstate.Project{Dir: dir})
	}
	// The sessions open at start are made as the window connects, the
	// user's first one (-session, ph-home-1) too: whether the list had them
	// was a race, which importStarted settles.
	a.projectsStart = map[string]bool{}
	for _, name := range a.m.Mounted {
		if !slices.ContainsFunc(a.tmux.Sessions, func(ts proto.TmuxSession) bool { return ts.Name == name }) {
			a.projectsStart[name] = true
		}
	}
	a.saveProjects()
}

// importStarted adds to the import the folders of the sessions open at
// start that came after it (ADR-0032), each as it first shows in a
// snapshot, unless a project holds it by then; a tab closed first is
// forgotten.
func (a *App) importStarted() {
	if len(a.projectsStart) == 0 || a.tmux == nil {
		return
	}
	changed := false
	for name := range a.projectsStart {
		if !slices.Contains(a.m.Mounted, name) {
			delete(a.projectsStart, name)
			continue
		}
		if !slices.ContainsFunc(a.tmux.Sessions, func(ts proto.TmuxSession) bool { return ts.Name == name }) {
			continue
		}
		delete(a.projectsStart, name)
		dir := a.groupingDir(name)
		if path.IsAbs(dir) && a.matchProjectIndex(a.projects.List, dir) < 0 && len(a.projects.List) < view.MaxProjects {
			a.projects.List = append(a.projects.List, localstate.Project{Dir: dir})
			changed = true
		}
	}
	if changed {
		a.saveProjects()
	}
}

// tempDirs are where a server keeps temporary files. Agents run there for
// scratch work and tests, a folder per run, which are not projects
// (ADR-0085).
var tempDirs = []string{"/tmp", "/var/tmp", "/dev/shm"}

// inTempDir reports whether dir, absolute and clean, is a temporary
// directory or in one, comparing whole path segments.
func inTempDir(dir string) bool {
	return slices.ContainsFunc(tempDirs, func(t string) bool { return dir == t || strings.HasPrefix(dir, t+"/") })
}

// recentHistoryDirs are the folders of the agent conversations of the last
// historyRecent, with the latest update in each, which the add-project
// popover offers and the first connection imports (ADR-0032); temporary
// directories are left out (ADR-0085).
func recentHistoryDirs(list []proto.AgentSession, now time.Time) map[string]time.Time {
	dirs := map[string]time.Time{}
	for _, s := range list {
		if !proto.SessionAgent(s.Agent) || !path.IsAbs(s.CWD) || !proto.ValidAgentSessionID(s.ID) {
			continue
		}
		updated, err := time.Parse(time.RFC3339, s.UpdatedAt)
		if err != nil || now.Sub(updated) >= historyRecent {
			continue
		}
		dir := path.Clean(s.CWD)
		if inTempDir(dir) {
			continue
		}
		if updated.After(dirs[dir]) {
			dirs[dir] = updated
		}
	}
	return dirs
}

func (a *App) projectCandidates() {
	const (
		maxRecentCandidates = 20
		maxCandidateProbes  = 20
	)
	counts := map[string]int{}
	for _, g := range a.m.Groups {
		if !g.Other {
			continue
		}
		for _, row := range g.Sessions {
			if row.Child != "" || row.Parent != "" {
				continue
			}
			dir := a.sessionDir(row.Name)
			if path.IsAbs(dir) && a.matchProjectIndex(a.projects.List, dir) < 0 {
				counts[dir]++
			}
		}
	}
	var out []view.ProjectCandidate
	for dir, n := range counts {
		out = append(out, view.ProjectCandidate{Dir: dir, Project: proto.SessionFolder(dir, a.serverHome), Sessions: n})
	}
	slices.SortFunc(out, func(a, b view.ProjectCandidate) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Dir, b.Dir))
	})
	recent := recentHistoryDirs(a.history, a.now())
	var dirs []string
	for dir := range recent {
		if counts[dir] == 0 && a.matchProjectIndex(a.projects.List, dir) < 0 {
			dirs = append(dirs, dir)
		}
	}
	slices.SortFunc(dirs, func(a, b string) int { return cmp.Or(recent[b].Compare(recent[a]), cmp.Compare(a, b)) })
	for _, dir := range dirs[:min(maxRecentCandidates, len(dirs))] {
		out = append(out, view.ProjectCandidate{Dir: dir, Project: proto.SessionFolder(dir, a.serverHome)})
	}
	// Regrouping can change the first candidates while probes are still queued.
	// Keep their shared budget until the SSH connection changes.
	if c := a.current; c != nil && a.worktrees.candidateConn == c && a.worktrees.candidateReady {
		probes := a.worktrees.candidateProbes
		for _, cand := range out {
			if len(probes) >= maxCandidateProbes {
				break
			}
			_, seen := probes[cand.Dir]
			if _, known := a.cachedWorktreePath(cand.Dir); known || seen {
				continue
			}
			probes[cand.Dir] = false
			if !a.refreshProjectWorktrees(c, cand.Dir, false) {
				delete(probes, cand.Dir)
			}
		}
	}
	a.m.ProjectCandidates = out
}

// sessionDir is session_path, never a containing project's directory. Remembered
// paths cover newly created sessions and ended tabs absent from the next snapshot.
func (a *App) sessionDir(name string) string {
	if a.tmux != nil {
		for _, ts := range a.tmux.Sessions {
			if ts.Name == name && path.IsAbs(ts.Path) {
				return path.Clean(ts.Path)
			}
		}
	}
	if r, ok := a.resumable[name]; ok {
		return r.dir
	}
	if dir := a.sessionDirs[name]; dir != "" {
		return dir
	}
	return ""
}

func (a *App) groupingDir(name string) string {
	if a.tmux != nil {
		for _, ts := range a.tmux.Sessions {
			if ts.Name == name && ts.Spawn != nil {
				for _, parent := range a.tmux.Sessions {
					if parent.ID != "" && parent.ID == ts.Spawn.Parent && parent.ID != ts.ID {
						return a.sessionDir(parent.Name)
					}
				}
			}
		}
	}
	return a.sessionDir(name)
}

// projectDirOf serves project folder browsing, falling back to session_path.
func (a *App) projectDirOf(name string) (string, string) {
	// The row also retains a vanished child's parent relationship while its
	// terminal tab remains, after the snapshot no longer names either session.
	for _, group := range a.m.Groups {
		if slices.ContainsFunc(group.Sessions, func(row widget.Session) bool { return row.Name == name }) {
			if !group.Other {
				return group.Project, group.Dir
			}
			dir := a.sessionDir(name)
			if dir == "" {
				return "", ""
			}
			return proto.SessionFolder(dir, a.serverHome), dir
		}
	}
	dir := a.groupingDir(name)
	if i := a.matchProjectIndex(a.projects.List, dir); i >= 0 {
		dir = a.projects.List[i].Dir
	} else {
		dir = a.sessionDir(name)
	}
	if dir == "" {
		return "", ""
	}
	return proto.SessionFolder(dir, a.serverHome), dir
}
