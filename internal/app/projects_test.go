package app

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func projectApp(t *testing.T, list ...localstate.Project) *App {
	t.Helper()
	a := New(Options{Platform: &fakePlatform{}, LoadProjects: func(done func(localstate.Projects, bool)) { done(localstate.Projects{List: list}, true) }})
	a.serverHome = "/home/u"
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
	return a
}

func groupAt(t *testing.T, a *App, dir string) view.Group {
	t.Helper()
	for _, g := range a.m.Groups {
		if g.Dir == dir {
			return g
		}
	}
	t.Fatalf("group %q missing: %+v", dir, a.m.Groups)
	return view.Group{}
}

func TestProjectsDeepestSegmentBoundaryAndChildrenFollowParent(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/a/b"}, localstate.Project{Dir: "/a/b/deep"}, localstate.Project{Dir: "/empty"})
	parent := tmuxSession("parent", "/a/b/./deep/sub/", 0)
	child := tmuxSession("child", "/unrelated/worktree", 0)
	child.Spawn = &proto.TmuxSpawn{Parent: parent.ID, Name: "task"}
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{parent, child, tmuxSession("boundary", "/a/bc", 0), tmuxSession("outside", "/other", 0)}})
	deep := groupAt(t, a, "/a/b/deep")
	if len(deep.Sessions) != 2 || deep.Sessions[0].Name != "parent" || deep.Sessions[1].Name != "child" {
		t.Fatalf("deepest/child: %+v", deep)
	}
	if g := groupAt(t, a, "/a/b"); len(g.Sessions) != 0 {
		t.Fatalf("shallower claimed rows: %+v", g)
	}
	if g := groupAt(t, a, "/empty"); len(g.Sessions) != 0 {
		t.Fatal("empty project missing")
	}
	other := groupAt(t, a, "")
	if !other.Other || !other.Collapsed || len(other.Sessions) != 2 || other.Folders["boundary"] != "bc" {
		t.Fatalf("other %+v", other)
	}
	if a.sessionDir("child") != "/unrelated/worktree" {
		t.Fatal("child session path became parent's")
	}
	if _, dir := a.projectDirOf("child"); dir != "/a/b/deep" {
		t.Fatalf("child project %q", dir)
	}
	a.applyTmux(proto.TmuxSnapshot{})
	if len(a.m.Groups) != 3 {
		t.Fatalf("other survived empty snapshot: %+v", a.m.Groups)
	}
}

func TestProjectsOrderPinnedThenDisplayNameThenDir(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/z", Pinned: true}, localstate.Project{Dir: "/a", Pinned: true}, localstate.Project{Dir: "/b", Label: "AA"}, localstate.Project{Dir: "/c", Label: "AA"}, localstate.Project{Dir: "/a-folder"})
	dirs := func() []string {
		var out []string
		for _, g := range a.m.Groups {
			out = append(out, g.Dir)
		}
		return out
	}
	if !slices.Equal(dirs(), []string{"/z", "/a", "/b", "/c", "/a-folder"}) {
		t.Fatal(dirs())
	}
	a.do(view.Action{Kind: view.DoPlaceProject, Dir: "/a", On: true, Index: -8})
	if !slices.Equal(dirs()[:2], []string{"/a", "/z"}) {
		t.Fatal(dirs())
	}
	a.do(view.Action{Kind: view.DoPlaceProject, Dir: "/b", On: true, Index: 100})
	if !slices.Equal(dirs()[:3], []string{"/a", "/z", "/b"}) {
		t.Fatal(dirs())
	}
	a.do(view.Action{Kind: view.DoPlaceProject, Dir: "/a", On: false})
	if !slices.Equal(dirs(), []string{"/z", "/b", "/c", "/a", "/a-folder"}) {
		t.Fatal(dirs())
	}
}

func TestProjectsOtherFirstWithoutTmux(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/p"})
	a.m.NoTmux = true
	a.addSession("shell")
	if g := a.m.Groups; len(g) != 2 || !g[0].Other || len(g[0].Sessions) != 1 || g[0].Sessions[0].Name != "shell" || g[1].Dir != "/p" {
		t.Fatalf("without tmux: %+v", g)
	}
	a.m.NoTmux = false
	a.m.Groups = a.reorderProjects(a.m.Groups)
	if g := a.m.Groups; len(g) != 2 || g[0].Dir != "/p" || !g[1].Other {
		t.Fatalf("with tmux: %+v", g)
	}
}

func TestProjectsCandidatesAggregateExcludeAndLimitRecent(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/in"})
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	parent := tmuxSession("one", "/z", 0)
	child := tmuxSession("child", "/child", 0)
	child.Spawn = &proto.TmuxSpawn{Parent: parent.ID, Name: "task"}
	a.history = []proto.AgentSession{
		conversation("claude", "in", "/in/sub", "", now), conversation("claude", "duplicate", "/z", "", now),
		conversation("codex", "stale", "/stale", "", now.Add(-historyRecent)), conversation("claude", "bad id", "/invalid", "", now),
	}
	for i := 0; i < 23; i++ {
		a.history = append(a.history, conversation("codex", fmt.Sprintf("recent-%d", i), fmt.Sprintf("/recent/%02d", i), "", now.Add(-time.Duration(i)*time.Hour)))
	}
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{parent, child, tmuxSession("two", "/z/", 0), tmuxSession("aaa", "/a", 0), tmuxSession("inside", "/in/sub", 0)}})
	c := a.m.ProjectCandidates
	if len(c) != 22 || c[0] != (view.ProjectCandidate{Dir: "/a", Project: "a", Sessions: 1}) || c[1].Dir != "/z" || c[1].Sessions != 2 {
		t.Fatalf("candidates %+v", c)
	}
	for i, item := range c[2:] {
		if item.Dir != fmt.Sprintf("/recent/%02d", i) || item.Sessions != 0 {
			t.Fatalf("recent %+v", c)
		}
	}
	if g := groupAt(t, a, ""); g.Folders["child"] != "child" {
		t.Fatalf("child folder %+v", g.Folders)
	}
}

// TestProjectsCandidatesSkipTempDirs checks that the folders of recent agent
// conversations in a temporary directory are not offered (ADR-0085),
// comparing whole segments, while a session's folder there still is.
func TestProjectsCandidatesSkipTempDirs(t *testing.T) {
	a := projectApp(t)
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	a.history = []proto.AgentSession{
		conversation("claude", "scratch", "/tmp/claude-1001/run/scratchpad/ws", "", now),
		conversation("codex", "tmp", "/tmp", "", now),
		conversation("claude", "var-tmp", "/var/tmp/build", "", now),
		conversation("claude", "shm", "/dev/shm/x/", "", now),
		conversation("codex", "tmpdir", "/tmpdir/app", "", now.Add(-time.Hour)),
		conversation("claude", "var", "/var/www", "", now.Add(-2*time.Hour)),
	}
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("try", "/tmp/try", 0)}})
	want := []view.ProjectCandidate{{Dir: "/tmp/try", Project: "try", Sessions: 1}, {Dir: "/tmpdir/app", Project: "app"}, {Dir: "/var/www", Project: "www"}}
	if !slices.Equal(a.m.ProjectCandidates, want) {
		t.Fatalf("candidates %+v, want %+v", a.m.ProjectCandidates, want)
	}
}

func TestProjectsHistoryAttachesDeepestAndPreservesEmpty(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/app"}, localstate.Project{Dir: "/app/deep"}, localstate.Project{Dir: "/empty"})
	now := time.Now()
	a.history = []proto.AgentSession{conversation("claude", "deep", "/app/deep/sub", "", now), conversation("codex", "older", "/app/deep", "", now.Add(-time.Hour)), conversation("codex", "outside", "/outside", "", now)}
	a.refreshProjects()
	if len(a.m.Groups) != 3 || len(groupAt(t, a, "/app").History) != 0 {
		t.Fatalf("groups %+v", a.m.Groups)
	}
	if h := groupAt(t, a, "/app/deep").History; len(h) != 2 || h[0].ID != "deep" || h[1].ID != "older" {
		t.Fatalf("history %+v", h)
	}
	a.history = nil
	a.refreshProjects()
	if len(a.m.Groups) != 3 {
		t.Fatal("history disappearing removed projects")
	}
}

func TestProjectsMigrationWaitsForRecordSnapshotAndListReleaseOnce(t *testing.T) {
	for _, order := range []string{"record-first", "record-last"} {
		t.Run(order, func(t *testing.T) {
			var loaded func(localstate.Projects, bool)
			var saves []localstate.Projects
			a := New(Options{Platform: &fakePlatform{}, LoadProjects: func(done func(localstate.Projects, bool)) { loaded = done }, ProjectsChanged: func(p localstate.Projects) { saves = append(saves, p) }})
			t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
			a.holdList()
			now := time.Now()
			a.history = []proto.AgentSession{conversation("claude", "recent", "/history", "", now), conversation("codex", "stale", "/stale", "", now.Add(-historyRecent)),
				conversation("claude", "scratch", "/tmp/run/ws", "", now)}
			if order == "record-first" {
				loaded(localstate.Projects{}, false)
			}
			parent := tmuxSession("parent", "/parent", 0)
			child := tmuxSession("child", "/child", 0)
			child.Spawn = &proto.TmuxSpawn{Parent: parent.ID, Name: "task"}
			a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{parent, child}})
			if len(saves) != 0 {
				t.Fatal("migrated during hold")
			}
			a.releaseList()
			if order == "record-last" {
				if len(saves) != 0 {
					t.Fatal("migrated before read")
				}
				loaded(localstate.Projects{}, false)
			}
			if len(saves) != 1 || !slices.Equal(saves[0].List, []localstate.Project{{Dir: "/history"}, {Dir: "/parent"}}) {
				t.Fatalf("migration %+v", saves)
			}
			a.do(view.Action{Kind: view.DoRemoveProject, Dir: "/history"})
			a.do(view.Action{Kind: view.DoRemoveProject, Dir: "/parent"})
			count := len(saves)
			a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("new", "/new", 0)}})
			a.releaseList()
			if len(a.projects.List) != 0 || len(saves) != count {
				t.Fatal("migration repeated after removing everything")
			}
		})
	}
}

func TestProjectsMigrationTakesStartedSessionsMadeAfterIt(t *testing.T) {
	var saves []localstate.Projects
	a := New(Options{Platform: &fakePlatform{}, Session: "ph-home-1",
		LoadProjects:    func(done func(localstate.Projects, bool)) { done(localstate.Projects{}, false) },
		ProjectsChanged: func(p localstate.Projects) { saves = append(saves, p) }})
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
	a.m.Mounted = []string{"ph-home-1", "gone", "inside"}
	a.holdList()
	// The list imported has none of the sessions open at start yet.
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("other", "/srv/app", 0)}})
	a.releaseList()
	if len(saves) != 1 || !slices.Equal(saves[0].List, []localstate.Project{{Dir: "/srv/app"}}) {
		t.Fatalf("migration %+v", saves)
	}
	// One closed before it came is forgotten; one in a project stays there.
	a.m.Mounted = []string{"ph-home-1", "inside"}
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("other", "/srv/app", 0),
		tmuxSession("ph-home-1", "/home/u", 1), tmuxSession("inside", "/srv/app/web", 0), tmuxSession("gone", "/gone", 0)}})
	if len(saves) != 2 || !slices.Equal(saves[1].List, []localstate.Project{{Dir: "/srv/app"}, {Dir: "/home/u"}}) {
		t.Fatalf("started sessions %+v", saves)
	}
	if g := groupAt(t, a, "/home/u"); len(g.Sessions) != 1 || g.Sessions[0].Name != "ph-home-1" {
		t.Fatalf("home %+v", g)
	}
	// Once only: removed, the folder stays out.
	a.do(view.Action{Kind: view.DoRemoveProject, Dir: "/home/u"})
	count := len(saves)
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("ph-home-1", "/home/u", 1)}})
	if len(saves) != count || slices.ContainsFunc(a.projects.List, func(p localstate.Project) bool { return p.Dir == "/home/u" }) {
		t.Fatalf("imported again %+v", a.projects.List)
	}
}

func TestProjectsMigrationEmptyRecordedNoTmuxDeferred(t *testing.T) {
	var saves int
	a := New(Options{Platform: &fakePlatform{}, ProjectsChanged: func(localstate.Projects) { saves++ }})
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
	a.releaseList()
	if saves != 0 {
		t.Fatal("migrated without snapshot")
	}
	a.m.NoTmux = true
	a.applyTmux(proto.TmuxSnapshot{})
	if saves != 0 {
		t.Fatal("migrated without tmux")
	}
	a.m.NoTmux = false
	a.applyTmux(proto.TmuxSnapshot{})
	if saves != 1 || !a.projectsRecorded {
		t.Fatal("empty migration not saved")
	}
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("later", "/later", 0)}})
	if saves != 1 || len(a.projects.List) != 0 {
		t.Fatal("empty migration repeated")
	}
}

func TestProjectsRemoveDoesNotChangeTabsLayoutsRightOrTmux(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/app"})
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{tmuxSession("one", "/app/sub", 0)}})
	a.m.Mounted = []string{"one"}
	a.m.Shown = "one"
	a.m.Layout = panes.New([]string{"one"}, "one")
	a.terminals["one"] = &terminalTab{id: "t_1"}
	a.AfterFrame()
	a.m.Right = view.RightPane{Tabs: []view.RightTab{{ID: "right", Kind: view.TabBrowse}}}
	snapshot := *a.tmux
	layout := a.m.Layout.Clone()
	right := a.m.Right
	terminal := a.terminals["one"]
	a.do(view.Action{Kind: view.DoRemoveProject, Dir: "/app"})
	if !reflect.DeepEqual(*a.tmux, snapshot) || !panes.Equal(a.m.Layout, layout) || !reflect.DeepEqual(a.m.Right, right) || a.terminals["one"] != terminal || !slices.Equal(a.m.Mounted, []string{"one"}) || a.m.Shown != "one" {
		t.Fatal("removal changed session UI or tmux")
	}
	if g := groupAt(t, a, ""); !g.Other || g.Sessions[0].Name != "one" {
		t.Fatalf("removed group %+v", g)
	}
}

func TestProjectsActionsExpandHomeCleanLabelsAndLimit64(t *testing.T) {
	a := projectApp(t)
	var saves int
	a.o.ProjectsChanged = func(localstate.Projects) { saves++ }
	for _, dir := range []string{"relative", "~someone/path"} {
		a.do(view.Action{Kind: view.DoAddProject, Dir: dir})
	}
	a.serverHome = ""
	a.do(view.Action{Kind: view.DoAddProject, Dir: "~/app"})
	if len(a.projects.List) != 0 || saves != 0 {
		t.Fatal("invalid projects added")
	}
	a.serverHome = "/home/u"
	a.do(view.Action{Kind: view.DoAddProject, Dir: "~/a/../app"})
	if a.projects.List[0].Dir != "/home/u/app" {
		t.Fatal(a.projects)
	}
	a.do(view.Action{Kind: view.DoCollapseProject, Dir: "/home/u/app", On: true})
	a.do(view.Action{Kind: view.DoAddProject, Dir: "~/app"})
	if a.projects.List[0].Collapsed || len(a.projects.List) != 1 {
		t.Fatal("existing project did not expand")
	}
	a.do(view.Action{Kind: view.DoRenameProject, Dir: "/home/u/app", Name: " \x00" + strings.Repeat("界", 70) + " "})
	if len([]rune(a.projects.List[0].Label)) != 64 {
		t.Fatal("label not bounded by characters")
	}
	a.do(view.Action{Kind: view.DoRenameProject, Dir: "/home/u/app", Name: " app\n "})
	if a.projects.List[0].Label != "" {
		t.Fatal("folder name stored as custom label")
	}
	for i := 1; i < view.MaxProjects; i++ {
		a.do(view.Action{Kind: view.DoAddProject, Dir: fmt.Sprintf("/p/%d", i)})
	}
	count := saves
	a.do(view.Action{Kind: view.DoAddProject, Dir: "/overflow"})
	if len(a.projects.List) != 64 || saves != count || localstate.MaxProjects != view.MaxProjects {
		t.Fatal("project limit diverged")
	}
	a.addSession("unknown")
	if g := groupAt(t, a, ""); !g.Collapsed || g.Folders["unknown"] != "" {
		t.Fatal("unknown directory not in collapsed Other")
	}
	a.do(view.Action{Kind: view.DoCollapseProject, On: false})
	if groupAt(t, a, "").Collapsed {
		t.Fatal("Other did not open")
	}
	a.placeSession("ignored", "/home/u/app/sub", "known", "")
	if a.sessionDir("known") != "/home/u/app/sub" || len(groupAt(t, a, "/home/u/app").Sessions) != 1 {
		t.Fatal("placed directory not remembered")
	}
}

func TestProjectsResumableUsesRememberedDirectory(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/app"}, localstate.Project{Dir: "/app/deep"})
	a.resumable = map[string]resumableSession{"resume": {dir: "/app/deep/sub", conversation: view.Conversation{Agent: "claude", ID: "id"}}, "outside": {dir: "/outside", conversation: view.Conversation{Agent: "codex", ID: "other"}}}
	a.m.Groups = a.withResumable(a.m.Groups)
	if g := groupAt(t, a, "/app/deep"); len(g.Sessions) != 1 || g.Sessions[0].State != widget.SessionResumable || g.Resumes["resume"].ID != "id" {
		t.Fatalf("resume %+v", g)
	}
	if g := groupAt(t, a, ""); len(g.Sessions) != 1 || g.Folders["outside"] != "outside" {
		t.Fatalf("outside resume %+v", g)
	}
}

func TestNewSessionAutomaticallyAddsProjectExpandsAndUsesFolderName(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("starting", "/home/u/app/sub", 0)}}}
	a, p := serveApp(t, f)
	until(t, p.drain, func() bool { return a.hasRow("starting") && !a.m.ListHeld })
	a.do(view.Action{Kind: view.DoRemoveProject, Dir: "/home/u/app/sub"})
	a.do(view.Action{Kind: view.DoAddProject, Dir: "/home/u/app"})
	a.do(view.Action{Kind: view.DoRenameProject, Dir: "/home/u/app", Name: "Local label"})
	a.do(view.Action{Kind: view.DoCollapseProject, Dir: "/home/u/app", On: true})
	a.m.Shown = "starting"
	a.do(view.Action{Kind: view.DoNewSession})
	until(t, p.drain, func() bool { return a.hasRow("ph-app-1") })
	if sent := f.sent()[0]; sent.CWD != "/home/u/app" || sent.Name != "ph-app-1" || a.projects.List[0].Collapsed {
		t.Fatalf("shown project new: %+v %+v", sent, a.projects)
	}
	a.do(view.Action{Kind: view.DoNewSession, Dir: "/home/u/app/sub"})
	until(t, p.drain, func() bool { return a.hasRow("ph-sub-1") })
	if len(a.projects.List) != 1 {
		t.Fatal("new session nested folder added project")
	}
	a.do(view.Action{Kind: view.DoNewSession, Dir: "~/scratch"})
	until(t, p.drain, func() bool { return a.hasRow("ph-scratch-1") })
	if len(a.projects.List) != 2 || a.sessionDir("ph-scratch-1") != "/home/u/scratch" || groupAt(t, a, "/home/u/scratch").Collapsed {
		t.Fatal("new folder not added expanded with absolute path")
	}
	a.placeSession("outside", "/home/u/outside/sub", "outside", "")
	a.m.Shown = "outside"
	a.do(view.Action{Kind: view.DoNewSession})
	until(t, p.drain, func() bool { return a.hasRow("ph-sub-2") })
	if sent := f.sent()[3]; sent.CWD != "/home/u/outside/sub" {
		t.Fatalf("Other lost session_path %+v", sent)
	}
	before := slices.Clone(a.projects.List)
	a.do(view.Action{Kind: view.DoResume, Dir: "/resume", Project: "resume", Agent: "claude", ID: "conversation"})
	until(t, p.drain, func() bool { return a.hasRow("ph-resume-1") })
	if !slices.Equal(before, a.projects.List) {
		t.Fatal("resume added a project")
	}
	a.makeSession(view.Action{Project: "git", Dir: "/git-terminal"}, "git status", false)
	until(t, p.drain, func() bool { return a.hasRow("ph-git-terminal-1") })
	if !slices.Equal(before, a.projects.List) {
		t.Fatal("Git terminal added a project")
	}
}

func TestProjectsActionsWaitForLoadedRecord(t *testing.T) {
	var loaded func(localstate.Projects, bool)
	var saves []localstate.Projects
	a := New(Options{Platform: &fakePlatform{}, LoadProjects: func(done func(localstate.Projects, bool)) { loaded = done }, ProjectsChanged: func(p localstate.Projects) { saves = append(saves, p) }})
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
	a.do(view.Action{Kind: view.DoAddProject, Dir: "/new"})
	if len(saves) != 0 || a.projectsRecorded {
		t.Fatal("pending state treated as missing")
	}
	loaded(localstate.Projects{List: []localstate.Project{{Dir: "/existing", Pinned: true}}}, true)
	if len(saves) != 1 || !slices.Equal(a.projects.List, []localstate.Project{{Dir: "/existing", Pinned: true}, {Dir: "/new"}}) {
		t.Fatalf("pending action lost record: %+v %+v", a.projects, saves)
	}
}

func TestProjectAndSessionDirectoriesStayDistinctIncludingOtherChild(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/app"})
	parent := tmuxSession("parent", "/app/sub", 0)
	child := tmuxSession("child", "/worktree", 0)
	child.Spawn = &proto.TmuxSpawn{Parent: parent.ID, Name: "task"}
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{parent, child}})
	if _, dir := a.projectDirOf("parent"); dir != "/app" {
		t.Fatal(dir)
	}
	if a.sessionWorkDir("parent") != "/app/sub" || a.sessionDir("child") != "/worktree" {
		t.Fatal("relative path fallback changed to project path")
	}
	a.terminals["child"] = &terminalTab{}
	a.applyTmux(proto.TmuxSnapshot{})
	if _, dir := a.projectDirOf("child"); dir != "/app" {
		t.Fatalf("ended child lost its project: %q", dir)
	}
	a.do(view.Action{Kind: view.DoRemoveProject, Dir: "/app"})
	if _, dir := a.projectDirOf("child"); dir != "/worktree" {
		t.Fatalf("Other child project fallback %q", dir)
	}
	a.placeSession("created", "/created/sub", "created", "")
	if a.sessionDir("created") != "/created/sub" {
		t.Fatal("pre-snapshot start directory lost")
	}
}

func TestProjectRegroupPreservesChildAcknowledgementAndRowState(t *testing.T) {
	a := projectApp(t, localstate.Project{Dir: "/app"})
	parent := tmuxSession("parent", "/app", 0)
	child := tmuxSession("child", "/elsewhere", 0)
	child.Spawn = &proto.TmuxSpawn{Parent: parent.ID, Name: "task", State: proto.SpawnStateIdle}
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{parent, child}})
	a.editSession("child", func(row *widget.Session) { row.Updated = false; row.Unread = 3; row.Title = "Title" })
	a.do(view.Action{Kind: view.DoRenameProject, Dir: "/app", Name: "Renamed"})
	for range 2 {
		a.refreshProjects()
	}
	row := a.row(t, "child")
	if row.Updated || row.Unread != 3 || row.Title != "Title" || row.State != widget.SessionIdle {
		t.Fatalf("project edit replayed child state: %+v", row)
	}
}

func TestProjectRootAndHomeExpansionAreLiteral(t *testing.T) {
	a := projectApp(t)
	a.do(view.Action{Kind: view.DoAddProject, Dir: "~"})
	if g := groupAt(t, a, "/home/u"); g.Project != "~" {
		t.Fatalf("home %+v", g)
	}
	a.do(view.Action{Kind: view.DoAddProject, Dir: "/"})
	if i := projectIndex(a.projects.List, "/elsewhere"); i < 0 || a.projects.List[i].Dir != "/" {
		t.Fatal("root did not contain absolute path")
	}
	if i := projectIndex(a.projects.List, "/home/u-link"); i < 0 || a.projects.List[i].Dir != "/" {
		t.Fatal("path segments treated as aliases")
	}
}

// ADR-0116: the switch is the server's, kept with its projects: it shows in
// the model as loaded and as set, and is saved once for each change.
func TestProjectsSessionsOnlySwitch(t *testing.T) {
	a := New(Options{Platform: &fakePlatform{}, LoadProjects: func(done func(localstate.Projects, bool)) {
		done(localstate.Projects{List: []localstate.Project{{Dir: "/home/u/app"}}, SessionsOnly: true}, true)
	}})
	a.serverHome = "/home/u"
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
	if !a.m.SessionsOnly {
		t.Fatal("the loaded switch does not show")
	}
	var saved []localstate.Projects
	a.o.ProjectsChanged = func(p localstate.Projects) { saved = append(saved, p) }
	a.do(view.Action{Kind: view.DoSessionsOnly, On: true})
	if len(saved) != 0 {
		t.Fatal("an unchanged switch was saved")
	}
	a.do(view.Action{Kind: view.DoSessionsOnly})
	if a.m.SessionsOnly || len(saved) != 1 || saved[0].SessionsOnly || len(saved[0].List) != 1 {
		t.Fatalf("off: model %v, saved %+v", a.m.SessionsOnly, saved)
	}
	a.do(view.Action{Kind: view.DoSessionsOnly, On: true})
	if !a.m.SessionsOnly || len(saved) != 2 || !saved[1].SessionsOnly {
		t.Fatalf("on: model %v, saved %+v", a.m.SessionsOnly, saved)
	}
}
