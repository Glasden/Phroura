package app

import (
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// quietRight turns automatic showing off for a test about something else,
// whose right pane starts empty as it always did.
func quietRight(a *App) {
	a.m.Settings.AutoBrowse, a.m.Settings.AutoChanges = false, false
	a.m.Settings.OpenIn = view.OpenInRight
}

func worktree(p string, changes int, state string) proto.GitWorktree {
	return proto.GitWorktree{Path: p, Branch: "b", Changes: &changes, State: &state}
}

func listing(current string, worktrees ...proto.GitWorktree) proto.GitWorktreesResult {
	return proto.GitWorktreesResult{Current: current, Worktrees: worktrees}
}

func TestAutoTake(t *testing.T) {
	const main, feat, other = "/p", "/p-feat", "/p-other"
	for _, tc := range []struct {
		name   string
		others map[string]bool
		steps  []proto.GitWorktreesResult
		want   []string
	}{
		{
			name:  "changes already there are a baseline",
			steps: []proto.GitWorktreesResult{listing(main, worktree(main, 3, "a")), listing(main, worktree(main, 3, "a"))},
			want:  []string{"", ""},
		},
		{
			name: "one showing for changes under way, again once clean",
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 0, "clean")),
				listing(main, worktree(main, 1, "a")),
				listing(main, worktree(main, 2, "b")),
				listing(main, worktree(main, 0, "clean")),
				listing(main, worktree(main, 0, "clean")),
				listing(main, worktree(main, 1, "c")),
			},
			want: []string{"", main, "", "", "", main},
		},
		{
			name: "more changes on top of a dirty baseline are new",
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 3, "a")),
				listing(main, worktree(main, 4, "b")),
			},
			want: []string{"", main},
		},
		{
			name:   "another session's worktree is theirs",
			others: map[string]bool{feat: true},
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 0, "x"), worktree(feat, 0, "y")),
				listing(main, worktree(main, 0, "x"), worktree(feat, 1, "z")),
				listing(main, worktree(main, 1, "w"), worktree(feat, 1, "z")),
			},
			want: []string{"", "", main},
		},
		{
			name: "a sibling worktree counts, the session's own first",
			steps: []proto.GitWorktreesResult{
				listing(feat, worktree(main, 0, "x"), worktree(feat, 0, "y"), worktree(other, 0, "o")),
				listing(feat, worktree(main, 1, "x1"), worktree(feat, 0, "y"), worktree(other, 0, "o")),
				listing(feat, worktree(main, 1, "x1"), worktree(feat, 1, "y1"), worktree(other, 1, "o1")),
			},
			want: []string{"", main, other + "," + feat},
		},
		{
			name: "a new worktree with changes counts",
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 0, "x")),
				listing(main, worktree(main, 0, "x"), worktree(feat, 2, "y")),
			},
			want: []string{"", feat},
		},
		{
			name: "what could not be read keeps what is known",
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 1, "a")),
				listing(main, proto.GitWorktree{Path: main}),
				listing(main, worktree(main, 1, "a")),
				listing(main, proto.GitWorktree{Path: main}, proto.GitWorktree{Path: feat}),
				listing(main, worktree(main, 1, "a"), worktree(feat, 5, "first read")),
				listing(main, worktree(main, 1, "a"), worktree(feat, 6, "second read")),
			},
			want: []string{"", "", "", "", "", feat},
		},
		{
			name: "another repository has its own baseline, and coming back keeps what was shown",
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 0, "x")),
				listing(main, worktree(main, 1, "a")),
				listing(other, worktree(other, 1, "b")),
				listing(main, worktree(main, 2, "c")),
				listing(main, worktree(main, 0, "x")),
				listing(main, worktree(main, 1, "d")),
			},
			want: []string{"", main, "", "", "", main},
		},
		{
			name: "several at once are all shown, not lost",
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 0, "x"), worktree(feat, 0, "y")),
				listing(main, worktree(main, 1, "a"), worktree(feat, 1, "b")),
				listing(main, worktree(main, 1, "a"), worktree(feat, 1, "b")),
			},
			want: []string{"", feat + "," + main, ""},
		},
		{
			name: "a worktree removed and made again is new",
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 0, "x"), worktree(feat, 0, "y")),
				listing(main, worktree(main, 0, "x"), worktree(feat, 1, "a")),
				listing(main, worktree(main, 0, "x")),
				listing(main, worktree(main, 0, "x"), worktree(feat, 1, "b")),
			},
			want: []string{"", feat, "", feat},
		},
		{
			name: "a list cut short forgets nothing",
			steps: []proto.GitWorktreesResult{
				listing(main, worktree(main, 0, "x"), worktree(feat, 0, "y")),
				listing(main, worktree(main, 0, "x"), worktree(feat, 1, "a")),
				{Current: main, Worktrees: []proto.GitWorktree{worktree(main, 0, "x")}, Truncated: true},
				listing(main, worktree(main, 0, "x"), worktree(feat, 2, "b")),
			},
			want: []string{"", feat, "", ""},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &sessionAuto{}
			for i, step := range tc.steps {
				if got := strings.Join(s.take(step, tc.others), ","); got != tc.want[i] {
					t.Fatalf("step %d: %q, want %q", i, got, tc.want[i])
				}
			}
		})
	}
}

func TestWorktreeOf(t *testing.T) {
	trees := []proto.GitWorktree{worktree("/p", 0, ""), worktree("/p/.wt/feat", 0, ""), worktree("/p-other", 0, "")}
	for dir, want := range map[string]string{
		"/p": "/p", "/p/src": "/p", "/p/.wt/feat": "/p/.wt/feat", "/p/.wt/feat/src": "/p/.wt/feat",
		"/p-other/x": "/p-other", "/p-othe": "", "/elsewhere": "",
	} {
		if got := worktreeOf(trees, dir); got != want {
			t.Errorf("%s: %q, want %q", dir, got, want)
		}
	}
}

// autoShow starts showing changes in a diff fixture of sessions "one" and
// "two", with what the server lists coming from *trees.
func autoShow(t *testing.T, f *diffServe, trees *proto.GitWorktreesResult) (*App, *fakePlatform, *connection) {
	t.Helper()
	f.setWorktrees(func(string) (proto.GitWorktreesResult, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return *trees, nil
	})
	a, p, c := diffFixture(t, f)
	a.m.Groups = []view.Group{{Project: "project", Dir: "/project", Sessions: []widget.Session{{Name: "one"}, {Name: "two"}}}}
	a.sessionDirs = map[string]string{"one": "/project", "two": "/project"}
	a.m.Settings.AutoChanges = true
	a.AfterFrame()
	settle(t, a, p)
	return a, p, c
}

// settle waits out the looks at worktrees under way.
func settle(t *testing.T, a *App, p *fakePlatform) {
	t.Helper()
	until(t, p.drain, func() bool {
		for _, s := range a.autos {
			if s.busy || s.pending {
				return false
			}
		}
		return true
	})
}

// look has session name look at its worktrees now, past the throttle.
func look(t *testing.T, a *App, p *fakePlatform, f *diffServe, trees *proto.GitWorktreesResult, name string, next proto.GitWorktreesResult) {
	t.Helper()
	f.mu.Lock()
	*trees = next
	f.mu.Unlock()
	s := a.autoFor(name)
	s.stopTimer()
	s.next = time.Time{}
	a.requestAutoCheck(name)
	settle(t, a, p)
}

func TestAutoChangesDoNotTakeOver(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(map[bool]string{false: "visible", true: "hidden"}[hidden], func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			c.files = fileClient(t, &fileServer{modes: map[string]fs.FileMode{"/project": fs.ModeDir}})
			h.a.connections = []*connection{c}
			f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Files: []proto.GitChange{change("a.txt", false, 1)}}}
			trees := listing("/project", worktree("/project", 0, "clean"))
			f.setWorktrees(func(string) (proto.GitWorktreesResult, error) {
				f.mu.Lock()
				defer f.mu.Unlock()
				return trees, nil
			})
			h.a.o.ServeDial = f.dial
			h.a.startServe(c, "/helper")
			readyFileServe(t, h.p, c)
			h.a.m.Shown = "ph-app-1"
			h.a.m.Mounted = []string{"ph-app-1"}
			h.a.m.Groups = []view.Group{{Project: "project", Dir: "/project", Sessions: []widget.Session{{Name: "ph-app-1", Icon: icons.SquareTerminal}}}}
			h.a.sessionDirs = map[string]string{"ph-app-1": "/project"}
			h.a.m.Terminal = func(ctx *ui.Context, slot ui.Element, session string) ui.Element {
				var terminal ui.Element
				slot.Children(func() { terminal = ui.Box(ctx).Fill().Label("auto terminal").Focusable() })
				return terminal
			}
			h.a.AfterFrame()
			// What the user chose, then: the tab and the pane as they left them.
			h.a.m.Right = view.RightPane{Tabs: []view.RightTab{{ID: "chosen", Kind: view.TabFile, Title: "User content"}}, Chosen: 0}
			h.a.m.Panes.RightHidden = hidden
			h.frame()
			h.frame()
			if !h.tt.Focused("auto terminal") {
				t.Fatal("terminal did not start focused")
			}
			shown, drawer, panes := h.a.m.Shown, h.a.m.Drawer, h.a.m.Panes
			unchanged := func(what string) {
				t.Helper()
				if h.a.m.Shown != shown || !reflect.DeepEqual(h.a.m.Drawer, drawer) || !reflect.DeepEqual(h.a.m.Panes, panes) || !h.tt.Focused("auto terminal") {
					t.Fatalf("%s changed focus, session, drawer or layout", what)
				}
			}

			h.a.m.Settings.AutoChanges = true
			h.frame()
			until(t, h.frame, func() bool { return slices.Contains(f.worktreeLooks(), "/project") })
			settle(t, h.a, h.p)
			if len(h.a.m.Right.Tabs) != 1 {
				t.Fatalf("a baseline opened tabs: %+v", h.a.m.Right.Tabs)
			}

			// New changes while the user's tab is chosen: opened behind it.
			f.mu.Lock()
			trees = listing("/project", worktree("/project", 1, "dirty"))
			f.mu.Unlock()
			s := h.a.autoFor("ph-app-1")
			s.next = time.Time{}
			h.a.requestAutoCheck("ph-app-1")
			var tab *diffTab
			until(t, h.frame, func() bool {
				tab = diffFor(h.a, "ph-app-1")
				return tab != nil && tab.diff.State == view.DiffReady
			})
			if h.a.m.Right.Chosen != 0 || h.a.m.Right.Tabs[0].ID != "chosen" {
				t.Fatalf("took the user's tab: %+v", h.a.m.Right)
			}
			model := h.a.m.Right.Tabs[1]
			if model.Agent || model.Kind != view.TabDiff || !tab.auto {
				t.Fatalf("opened as %+v, auto %v", model, tab.auto)
			}
			h.frame()
			unchanged("a background tab")

			// Nothing chosen: shown, and still nothing else moves.
			h.a.destroyRightTab(tab.id)
			h.a.m.Right = view.RightPane{Chosen: -1}
			s.shown = map[string]bool{}
			f.mu.Lock()
			trees = listing("/project", worktree("/project", 2, "dirtier"))
			f.mu.Unlock()
			s.next = time.Time{}
			s.chosen = ""
			h.a.requestAutoCheck("ph-app-1")
			until(t, h.frame, func() bool { return diffFor(h.a, "ph-app-1") != nil })
			if len(h.a.m.Right.Tabs) != 1 || h.a.m.Right.Chosen != 0 {
				t.Fatalf("not shown: %+v", h.a.m.Right)
			}
			h.frame()
			h.frame()
			unchanged("showing a tab")
		})
	}
}

func TestAutoChangesMayTake(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main"}}
	trees := listing("/project", worktree("/project", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	if len(a.m.Right.Tabs) != 0 {
		t.Fatal("baseline opened a tab")
	}
	// Dirty: an empty pane is free.
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 1, "a")))
	tab := diffFor(a, "one")
	if tab == nil || a.m.Right.Chosen != 0 || !tab.auto {
		t.Fatalf("not shown: %+v", a.m.Right)
	}
	awaitDiff(t, a, p, "one")
	// The user closed it: not again in these changes.
	a.destroyRightTab(tab.id)
	a.AfterFrame()
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 2, "b")))
	if diffFor(a, "one") != nil {
		t.Fatal("reopened a closed tab in the same changes")
	}
	// Clean, then new changes: a new period.
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 0, "clean")))
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 1, "c")))
	tab = diffFor(a, "one")
	if tab == nil || a.m.Right.Chosen != 0 {
		t.Fatalf("second period not shown: %+v", a.m.Right)
	}
	awaitDiff(t, a, p, "one")

	// Another worktree appears: an untouched automatic tab gives way.
	base := listing("/project", worktree("/project", 1, "c"))
	base.Worktrees = append(base.Worktrees, worktree("/feat", 2, "f"))
	look(t, a, p, f, &trees, "one", base)
	a.AfterFrame()
	if len(a.m.Right.Tabs) != 2 || a.m.Right.Tabs[a.m.Right.Chosen].Title != "feat" {
		t.Fatalf("automatic tab did not give way: %+v", a.m.Right)
	}
	if !a.mayTakeRight("one") {
		t.Fatal("untouched automatic tab is held")
	}

	// A file chosen in it makes it the user's.
	chosen := a.rightTabs[a.m.Right.Tabs[a.m.Right.Chosen].ID].(*diffTab)
	a.do(view.Action{Kind: view.DoDiffChoose, Tab: chosen.id})
	if chosen.auto || a.mayTakeRight("one") {
		t.Fatal("choosing a file left the tab free")
	}
	chosen.auto = true

	// Clicking a tab makes it the user's too: the view changes Chosen itself.
	a.m.Right.Chosen = slices.IndexFunc(a.m.Right.Tabs, func(t view.RightTab) bool { return t.ID != chosen.id })
	a.AfterFrame()
	if a.mayTakeRight("one") {
		t.Fatal("the tab clicked is still free")
	}
	a.m.Right.Chosen = slices.IndexFunc(a.m.Right.Tabs, func(t view.RightTab) bool { return t.ID == chosen.id })
	a.AfterFrame()
	chosen.auto = true

	// A pinned tab and the Unassigned page hold, whatever they show.
	right := &a.m.Right
	right.Tabs[right.Chosen].Pinned = true
	if a.mayTakeRight("one") {
		t.Fatal("a pinned tab is free")
	}
	right.Tabs[right.Chosen].Pinned = false
	right.Inbox = true
	if a.mayTakeRight("one") {
		t.Fatal("the Unassigned page is free")
	}
	right.Inbox = false
	if !a.mayTakeRight("one") {
		t.Fatal("untouched tab should be free")
	}

	// What is under the pointer does not move, while it is there.
	a.m.RightHovered = true
	if a.mayTakeRight("one") {
		t.Fatal("the pane under the pointer is free")
	}
	a.m.RightHovered = false
	if !a.mayTakeRight("one") {
		t.Fatal("the pointer leaving should free it")
	}

	// The focus in the pane makes the tab chosen the user's for good: a press
	// on the tab or on a row already chosen, and typing in a filter, bring no
	// action, only the focus.
	a.m.RightFocused = true
	if a.mayTakeRight("one") {
		t.Fatal("the pane with the focus is free")
	}
	a.AfterFrame()
	a.m.RightFocused = false
	a.AfterFrame()
	if a.mayTakeRight("one") {
		t.Fatal("the focus gone again leaves the tab free")
	}
}

// TestAutoChangesFocusHoldsAnEmptyPane keeps the activity that fills an empty
// pane in place while the focus is in it, as on a card's button.
func TestAutoChangesFocusHoldsAnEmptyPane(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main"}}
	trees := listing("/project", worktree("/project", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	a.m.RightFocused = true
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 1, "a")))
	if diffFor(a, "one") == nil {
		t.Fatal("not opened behind")
	}
	if a.m.Right.Chosen != -1 {
		t.Fatalf("took the pane with the focus: %+v", a.m.Right)
	}
	awaitDiff(t, a, p, "one")
}

// TestAutoChangesSeveralWorktrees opens every worktree with new changes, the
// session's own ending up chosen, none lost to it. Session two works in the
// group's directory, whose worktree is its own.
func TestAutoChangesSeveralWorktrees(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main"}}
	f.changesFor = func(repo string) (proto.GitChangesResult, error) {
		return proto.GitChangesResult{Root: repo, Branch: "b"}, nil
	}
	trees := listing("/project", worktree("/project", 0, "x"), worktree("/feat", 0, "y"), worktree("/fix", 0, "z"))
	a, p, _ := autoShow(t, f, &trees)
	look(t, a, p, f, &trees, "one", listing("/fix", worktree("/project", 0, "x"), worktree("/feat", 1, "b"), worktree("/fix", 1, "c")))
	var titles []string
	for _, tab := range a.m.Right.Tabs {
		titles = append(titles, tab.Title)
	}
	slices.Sort(titles)
	if !slices.Equal(titles, []string{"feat", "fix"}) {
		t.Fatalf("tabs %q", titles)
	}
	if got := a.m.Right.Tabs[a.m.Right.Chosen].Title; got != "fix" {
		t.Fatalf("chosen %q, want the session's own", got)
	}
	for _, name := range []string{"/feat", "/fix"} {
		if !a.autoFor("one").shown[name] {
			t.Errorf("%s not shown", name)
		}
	}
}

// TestAutoChangesClosedStayClosed: the user closing a tab they opened
// themselves closes these changes as well (ADR-0014 rule 3), and only these.
func TestAutoChangesClosedStayClosed(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Files: []proto.GitChange{change("a.txt", false, 1)}}}
	trees := listing("/project", worktree("/project", 2, "dirty"))
	a, p, _ := autoShow(t, f, &trees)
	if diffFor(a, "one") != nil {
		t.Fatal("a dirty baseline opened a tab")
	}
	a.do(view.Action{Kind: view.DoOpenChanges})
	tab := awaitDiff(t, a, p, "one")
	a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
	a.AfterFrame()
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 3, "dirtier")))
	if diffFor(a, "one") != nil {
		t.Fatal("reopened what the user closed, in the same changes")
	}
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 0, "clean")))
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 1, "new")))
	if diffFor(a, "one") == nil {
		t.Fatal("new changes after clean not shown")
	}
	awaitDiff(t, a, p, "one")
}

// TestAutoChangesCleanTabClosedStaysFree: a tab with nothing listed says
// nothing of changes that come after it is closed.
func TestAutoChangesCleanTabClosedStaysFree(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main"}}
	trees := listing("/project", worktree("/project", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	a.do(view.Action{Kind: view.DoOpenChanges})
	tab := awaitDiff(t, a, p, "one")
	a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
	a.AfterFrame()
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 1, "a")))
	if diffFor(a, "one") == nil {
		t.Fatal("changes after a clean tab was closed not shown")
	}
	awaitDiff(t, a, p, "one")
}

// TestAutoTabAsksNothingOfTheUsers merges an automatic tab into the tab the
// user opened on a file, the automatic one made while the user's did not yet
// know the repository's root, and listed after it: the file stays chosen.
func TestAutoTabAsksNothingOfTheUsers(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Files: []proto.GitChange{change("a.go", false, 1), change("src/z.go", false, 1)}}}
	trees := listing("/project", worktree("/project", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	user, err := a.openDiffTab("one", "/project/src", "/project/src/z.go", "HEAD", false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitDiff(t, a, p, "one")
	if got := user.diff.Files[user.diff.Chosen].Path; got != "src/z.go" {
		t.Fatalf("chosen %q before the merge", got)
	}
	// The server answers one request at a time, in no order the test could
	// hold: the user's tab goes back to not knowing its root as the other is
	// made, and is listed by the time that one is.
	user.diff.Repo = ""
	a.autoShowChanges(a.autoFor("one"), "/project")
	user.diff.Repo = "/project"
	if len(a.m.Right.Tabs) != 2 {
		t.Fatalf("no automatic tab beside the user's: %+v", a.m.Right.Tabs)
	}
	until(t, p.drain, func() bool { return len(a.m.Right.Tabs) == 1 })
	tab := awaitDiff(t, a, p, "one")
	if tab != user || tab.auto {
		t.Fatalf("merged into %q, auto %v", tab.diff.Repo, tab.auto)
	}
	if got := tab.diff.Files[tab.diff.Chosen].Path; got != "src/z.go" {
		t.Fatalf("chosen %q, want the file the user asked for", got)
	}
}

// TestAutoChangesOffWithNothingShown: the switch off starts a new baseline
// even while no session shows.
func TestAutoChangesOffWithNothingShown(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main"}}
	trees := listing("/project", worktree("/project", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	shown := a.m.Shown
	a.m.Shown = ""
	a.m.Settings.AutoChanges = false
	a.AfterFrame()
	f.mu.Lock()
	trees = listing("/project", worktree("/project", 3, "while off"))
	f.mu.Unlock()
	a.m.Settings.AutoChanges = true
	a.AfterFrame()
	a.m.Shown = shown
	a.AfterFrame()
	settle(t, a, p)
	if diffFor(a, "one") != nil {
		t.Fatal("what changed while off opened a tab")
	}
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 4, "after")))
	if diffFor(a, "one") == nil {
		t.Fatal("changes after the new baseline not shown")
	}
	awaitDiff(t, a, p, "one")
}

func TestAutoChangesOthersAndBackground(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/feat", Branch: "feat"}}
	trees := listing("/project", worktree("/project", 0, "clean"), worktree("/feat", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	st := agentStatus{state: proto.StateRunning, cwd: "/feat/src"}
	a.statuses = map[string]agentStatus{"two": st}
	// The sibling is session two's: session one does not open it.
	look(t, a, p, f, &trees, "one", listing("/project", worktree("/project", 0, "clean"), worktree("/feat", 3, "dirty")))
	if len(a.m.Right.Tabs) != 0 {
		t.Fatalf("opened another session's worktree: %+v", a.m.Right.Tabs)
	}
	// Session two, behind: its first look is its baseline, then it opens in
	// its own pane, leaving the shown one as it is.
	trees2 := listing("/feat", worktree("/project", 0, "clean"), worktree("/feat", 3, "dirty"))
	look(t, a, p, f, &trees, "two", trees2)
	look(t, a, p, f, &trees, "two", listing("/feat", worktree("/project", 0, "clean"), worktree("/feat", 4, "dirtier")))
	if len(a.m.Right.Tabs) != 0 || a.m.Shown != "one" {
		t.Fatalf("the shown pane moved: %+v", a.m.Right)
	}
	right := a.rightPane("two")
	if len(right.Tabs) != 1 || right.Chosen != 0 || right.Tabs[0].Title != "feat" {
		t.Fatalf("background pane: %+v", right)
	}
	if a.autos["two"].stop != nil {
		t.Fatal("a session behind holds a recursive watch of its own")
	}
}

func TestAutoChangesCachesOnlySuccessfulFallbackDirectory(t *testing.T) {
	const (
		root     = "/project"
		startDir = root + "/pkg"
		cwd      = "/outside"
	)
	f := &diffServe{result: proto.GitChangesResult{Root: root}}
	trees := listing(root, proto.GitWorktree{Path: root, Branch: "main", Main: true})
	a, p, _ := autoShow(t, f, &trees)
	a.projects.List = []localstate.Project{{Dir: root}}
	a.sessionDirs["one"] = startDir
	a.statuses = map[string]agentStatus{"one": {cwd: cwd}}
	f.setWorktrees(func(repo string) (proto.GitWorktreesResult, error) {
		if repo == startDir || repo == root {
			return trees, nil
		}
		return proto.GitWorktreesResult{}, proto.Errorf(proto.CodeNotFound, "not a repo")
	})
	before := len(f.worktreeLooks())
	a.autoFor("one").next = time.Time{}
	a.requestAutoCheck("one")
	settle(t, a, p)
	if got := f.worktreeLooks()[before:]; len(got) < 2 || !slices.Equal(got[:2], []string{cwd, startDir}) {
		t.Fatalf("git.worktrees queries = %v, want [%s %s]", got, cwd, startDir)
	}
	if got := a.worktrees.byPath[startDir]; got != root {
		t.Errorf("fallback directory %s cached as %q, want %s", startDir, got, root)
	}
	if got := a.worktrees.byPath[cwd]; got != "" || a.repoContainingDir(cwd) != nil {
		t.Errorf("non-Git directory %s was cached under repository %q", cwd, got)
	}
}

func TestAutoChangesStatusLooks(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project"}}
	trees := listing("/feat", worktree("/project", 0, "clean"), worktree("/feat", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	timers := browseTimers(a)
	now := time.Unix(100, 0)
	a.now = func() time.Time { return now }
	s := a.autoFor("one")
	s.next = time.Time{}
	before := len(f.worktreeLooks())
	a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "one"}, Params: proto.SessionStatusParams{State: proto.StateRunning, Agent: &proto.StatusAgent{Kind: proto.AgentClaude, CWD: "/feat/src/../src"}}})
	settle(t, a, p)
	if a.statuses["one"].cwd != "/feat/src" {
		t.Fatalf("cwd %q", a.statuses["one"].cwd)
	}
	looks := f.worktreeLooks()
	if len(looks) != before+1 || looks[len(looks)-1] != "/feat/src" {
		t.Fatalf("looks %v", looks)
	}
	// A second status at once waits for the throttle, one more for all of it.
	a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "one"}, Params: proto.SessionStatusParams{State: proto.StateRunning, Agent: &proto.StatusAgent{Kind: proto.AgentClaude}}})
	a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "one"}, Params: proto.SessionStatusParams{State: proto.StateRunning}})
	p.drain()
	if got := len(f.worktreeLooks()); got != before+1 {
		t.Fatalf("not throttled: %d looks", got-before)
	}
	if a.statuses["one"].cwd != "/feat/src" {
		t.Fatal("a status without cwd lost it")
	}
	if len(*timers) != 1 || (*timers)[0].d != browseGitInterval {
		t.Fatalf("timers %+v", *timers)
	}
	now = now.Add(browseGitInterval)
	(*timers)[0].fn()
	settle(t, a, p)
	if got := len(f.worktreeLooks()); got != before+2 {
		t.Fatalf("after the throttle: %d looks", got-before)
	}
}

// TestTabBarBranch: the looks at the shown session's worktrees tell the tab
// bar its branch and how that stands to its upstream (ADR-0031), also with
// automatic showing off, which then shows and watches nothing; another
// session shows its own, and a directory outside a repository none.
func TestTabBarBranch(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project"}}
	tracked := func(p, branch string, changes int, state string, ahead, behind *int) proto.GitWorktree {
		w := worktree(p, changes, state)
		w.Branch, w.Upstream, w.Ahead, w.Behind = branch, "origin/"+branch, ahead, behind
		return w
	}
	n := func(v int) *int { return &v }
	trees := listing("/project", tracked("/project", "main", 0, "clean", n(2), n(0)), worktree("/feat", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	if a.m.Branch != "main" || a.m.BranchSync != (view.GitSync{Upstream: "origin/main", Ahead: 2, Behind: 0}) {
		t.Fatalf("first look: %q %+v", a.m.Branch, a.m.BranchSync)
	}

	a.m.Settings.AutoChanges = false
	a.AfterFrame()
	settle(t, a, p)
	look(t, a, p, f, &trees, "one", listing("/project", tracked("/project", "main", 3, "dirty", nil, nil), worktree("/feat", 0, "clean")))
	if a.m.Branch != "main" || a.m.BranchSync != (view.GitSync{Upstream: "origin/main", Ahead: -1, Behind: -1}) {
		t.Fatalf("off, the upstream gone: %q %+v", a.m.Branch, a.m.BranchSync)
	}
	if len(a.m.Right.Tabs) != 0 || a.autos["one"].stop != nil || a.autos["one"].stopGit != nil {
		t.Fatalf("off, a look showed or watched: %+v", a.m.Right.Tabs)
	}

	// Session two works in the other worktree; it has not looked yet.
	a.statuses = map[string]agentStatus{"two": {state: proto.StateRunning, cwd: "/feat"}}
	f.mu.Lock()
	trees = listing("/feat", worktree("/project", 0, "clean"), worktree("/feat", 0, "clean"))
	f.mu.Unlock()
	a.m.Shown = "two"
	a.AfterFrame()
	if a.m.Branch != "" {
		t.Fatalf("two before its look: %q", a.m.Branch)
	}
	settle(t, a, p)
	if a.m.Branch != "b" || a.m.BranchSync != (view.GitSync{Ahead: -1, Behind: -1}) {
		t.Fatalf("two: %q %+v", a.m.Branch, a.m.BranchSync)
	}
	a.m.Shown = "one"
	a.AfterFrame()
	if a.m.Branch != "main" {
		t.Fatalf("back on one: %q", a.m.Branch)
	}

	f.setWorktrees(func(string) (proto.GitWorktreesResult, error) {
		return proto.GitWorktreesResult{}, proto.Errorf(proto.CodeNotFound, "not a git repository")
	})
	look(t, a, p, f, &trees, "one", trees)
	if a.m.Branch != "" || a.m.BranchSync != (view.GitSync{}) {
		t.Fatalf("outside a repository: %q %+v", a.m.Branch, a.m.BranchSync)
	}
}

func TestAutoChangesWatchesShownWorktree(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project"}}
	trees := listing("/project", worktree("/project", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	until(t, p.drain, func() bool {
		_, _, watches := f.calls()
		return slices.ContainsFunc(watches, func(w proto.FSWatchParams) bool {
			return w.Path == "/project" && w.IsRecursive() && reflect.DeepEqual(w.Ignore, []string{".git", ".phroura", "node_modules"})
		}) && slices.ContainsFunc(watches, func(w proto.FSWatchParams) bool { return w.Path == "/project/.git" && !w.IsRecursive() })
	})
	s := a.autoFor("one")
	if s.watchRoot != "/project" {
		t.Fatalf("watching %q", s.watchRoot)
	}
	// Switching away lets the watch go; switching back looks at once.
	a.m.Shown = "two"
	a.AfterFrame()
	if s.stop != nil || s.watchRoot != "" {
		t.Fatal("a session behind kept its watch")
	}
	settle(t, a, p)
	before := len(f.worktreeLooks())
	a.m.Shown = "one"
	a.AfterFrame()
	settle(t, a, p)
	if got := len(f.worktreeLooks()); got != before+1 {
		t.Fatalf("switching back looked %d times", got-before)
	}
	if s.watchRoot != "/project" {
		t.Fatalf("watching %q after coming back", s.watchRoot)
	}
	// Off: nothing watched, and on again a new baseline.
	a.m.Settings.AutoChanges = false
	a.AfterFrame()
	if s.stop != nil || s.repos != nil {
		t.Fatal("off kept the watch or the baseline")
	}
	before = len(f.worktreeLooks())
	a.requestAutoCheck("one")
	p.drain()
	if got := len(f.worktreeLooks()); got != before {
		t.Fatal("off still looked")
	}
	f.mu.Lock()
	trees = listing("/project", worktree("/project", 5, "dirty while off"))
	f.mu.Unlock()
	a.m.Settings.AutoChanges = true
	a.AfterFrame()
	settle(t, a, p)
	if s.repos == nil || diffFor(a, "one") != nil {
		t.Fatal("changes made while off were shown")
	}
}

func TestAutoBrowse(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/project": {}}}
	a, p, _ := browseApp(t, f)
	a.m.Settings.AutoBrowse = true
	a.m.Panes.RightHidden = true
	panes := a.m.Panes
	a.AfterFrame()
	tab := a.browseFor("one")
	if tab == nil || tab.browse.Dir != "/project" || tab.browse.Root != "/project" || !tab.auto || a.m.Right.Tabs[0].Agent || a.m.Right.Chosen != 0 {
		t.Fatalf("not opened: %+v", a.m.Right)
	}
	if !reflect.DeepEqual(a.m.Panes, panes) {
		t.Fatal("opening the folder changed the layout")
	}
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded })

	// Going somewhere in it makes it the user's.
	a.do(view.Action{Kind: view.DoBrowseGo, Tab: tab.id, Path: "/project"})
	if tab.auto {
		t.Fatal("navigating left the tab automatic")
	}

	// Closed by the user: not again.
	a.destroyRightTab(tab.id)
	a.AfterFrame()
	if a.browseFor("one") != nil {
		t.Fatal("reopened after closing")
	}

	// A second session with something in its pane already keeps it.
	a.m.Groups[0].Sessions = append(a.m.Groups[0].Sessions, widget.Session{Name: "busy"}, widget.Session{Name: "fresh"})
	addFileTab(t, a, "busy", "busy-tab", true)
	a.m.Shown = "busy"
	a.AfterFrame()
	if a.browseFor("busy") != nil {
		t.Fatal("opened over a tab already there")
	}

	// Off: nothing, and turning it on does not open it later.
	a.m.Settings.AutoBrowse = false
	a.m.Shown = "fresh"
	a.AfterFrame()
	a.m.Settings.AutoBrowse = true
	a.AfterFrame()
	if a.browseFor("fresh") != nil {
		t.Fatal("opened for a session seen while off")
	}
}

func TestAutoRenameAndGone(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project"}}
	trees := listing("/project", worktree("/project", 0, "clean"))
	a, p, _ := autoShow(t, f, &trees)
	s := a.autoFor("one")
	a.renameAuto("one", "uno")
	if a.autos["uno"] != s || a.autos["one"] != nil || s.name != "uno" || a.autoSeen != "uno" {
		t.Fatalf("rename: %+v", a.autos)
	}
	a.dropAuto("uno")
	if a.autos["uno"] != nil || s.stop != nil || a.autoSeen != "" {
		t.Fatal("gone: kept its watch")
	}
	p.drain()
}

func TestOpenChangesFollowsTheSession(t *testing.T) {
	t.Run("agent's directory", func(t *testing.T) {
		f := &diffServe{result: proto.GitChangesResult{Root: "/feat", Branch: "feat"}}
		a, p, _ := diffFixture(t, f)
		a.statuses = map[string]agentStatus{"one": {state: proto.StateRunning, cwd: "/feat/src"}}
		a.do(view.Action{Kind: view.DoOpenChanges})
		tab := awaitDiff(t, a, p, "one")
		changes, _, _ := f.calls()
		if changes[0].Repo != "/feat/src" || tab.diff.Repo != "/feat" {
			t.Fatalf("asked %+v, shows %q", changes, tab.diff.Repo)
		}
	})
	t.Run("Chat's directory", func(t *testing.T) {
		f := &diffServe{result: proto.GitChangesResult{Root: "/wt/paging", Branch: "paging"}}
		a, p, _ := diffFixture(t, f)
		a.statuses = map[string]agentStatus{"one": {state: proto.StateRunning, cwd: "/feat/src"}}
		a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/wt/paging/"})
		tab := awaitDiff(t, a, p, "one")
		changes, _, _ := f.calls()
		if changes[0].Repo != "/wt/paging" || tab.diff.Repo != "/wt/paging" {
			t.Fatalf("asked %+v, shows %q", changes, tab.diff.Repo)
		}
	})
	// A file's row of the Chat's changes card (ADR-0039): the file chosen; one outside
	// the agent's directory by the repository it is in.
	t.Run("a file of the Chat's card", func(t *testing.T) {
		f := &diffServe{result: proto.GitChangesResult{Root: "/wt/paging", Branch: "paging", Files: []proto.GitChange{change("src/a.go", false, 1), change("src/b.go", false, 2)}}}
		a, p, _ := diffFixture(t, f)
		a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/wt/paging", Path: "/wt/paging/src/b.go"})
		tab := awaitDiff(t, a, p, "one")
		if d := tab.diff; d.Chosen < 0 || d.Files[d.Chosen].Path != "src/b.go" {
			t.Fatalf("chose %d of %+v", d.Chosen, d.Files)
		}
	})
	t.Run("a file outside the Chat's directory", func(t *testing.T) {
		f := &diffServe{result: proto.GitChangesResult{Root: "/other", Files: []proto.GitChange{change("x.go", false, 1)}}}
		a, p, _ := diffFixture(t, f)
		a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/wt/paging", Path: "/other/lib/x.go"})
		awaitDiff(t, a, p, "one")
		if changes, _, _ := f.calls(); changes[0].Repo != "/other/lib" {
			t.Fatalf("asked %+v", changes)
		}
	})
	t.Run("active pane", func(t *testing.T) {
		f := &diffServe{result: proto.GitChangesResult{Root: "/feat"}}
		a, p, _ := diffFixture(t, f)
		a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Name: "one", Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true, CWD: "/feat"}}}}}}}
		a.do(view.Action{Kind: view.DoOpenChanges})
		awaitDiff(t, a, p, "one")
		if changes, _, _ := f.calls(); changes[0].Repo != "/feat" {
			t.Fatalf("asked %+v", changes)
		}
	})
	t.Run("back to the group outside a repository", func(t *testing.T) {
		f := &diffServe{result: proto.GitChangesResult{Root: "/project"}, changesErr: proto.Errorf(proto.CodeNotFound, "not a repository")}
		a, p, _ := diffFixture(t, f)
		a.statuses = map[string]agentStatus{"one": {state: proto.StateRunning, cwd: "/tmp/scratch"}}
		a.do(view.Action{Kind: view.DoOpenChanges})
		until(t, p.drain, func() bool {
			changes, _, _ := f.calls()
			if len(changes) == 1 {
				f.setResult(proto.GitChangesResult{Root: "/project"}, nil)
			}
			return len(changes) >= 2
		})
		tab := awaitDiff(t, a, p, "one")
		changes, _, _ := f.calls()
		if changes[0].Repo != "/tmp/scratch" || changes[1].Repo != "/project" || tab.diff.Repo != "/project" {
			t.Fatalf("asked %+v, shows %q", changes, tab.diff.Repo)
		}
	})
	t.Run("in a subdirectory keeps the tab's base", func(t *testing.T) {
		f := &diffServe{result: proto.GitChangesResult{Root: "/project"}}
		a, p, _ := diffFixture(t, f)
		a.do(view.Action{Kind: view.DoOpenChanges})
		tab := awaitDiff(t, a, p, "one")
		a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: "HEAD~2"})
		awaitDiff(t, a, p, "one")
		a.statuses = map[string]agentStatus{"one": {state: proto.StateRunning, cwd: "/project/src"}}
		a.do(view.Action{Kind: view.DoOpenChanges})
		until(t, p.drain, func() bool { return len(a.m.Right.Tabs) == 1 && !tab.busy })
		awaitDiff(t, a, p, "one")
		if diffFor(a, "one") != tab || tab.diff.Base != "HEAD~2" {
			t.Fatalf("merged tab base %q", tab.diff.Base)
		}
	})
}

func TestDiffWorktreeSwitch(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Files: []proto.GitChange{change("a", false, 1)}}}
	head := "abcdef0"
	trees := listing("/project", worktree("/project", 1, "x"), worktree("/feat", 2, "y"), proto.GitWorktree{Path: "/old", Head: &head}, proto.GitWorktree{Path: "relative"})
	f.setWorktrees(func(string) (proto.GitWorktreesResult, error) { return trees, nil })
	a, p, _ := diffFixture(t, f)
	a.do(view.Action{Kind: view.DoOpenChanges})
	tab := awaitDiff(t, a, p, "one")
	want := []view.DiffWorktree{{Path: "/project", Branch: "b", Changes: 1}, {Path: "/feat", Branch: "b", Changes: 2}, {Path: "/old", Head: head, Changes: -1}}
	if !reflect.DeepEqual(tab.diff.Worktrees, want) {
		t.Fatalf("worktrees %+v", tab.diff.Worktrees)
	}

	// Nothing to do for the same worktree, or one that was not listed.
	calls := len(f.worktreeLooks())
	a.do(view.Action{Kind: view.DoDiffWorktree, Tab: tab.id, Path: "/project"})
	a.do(view.Action{Kind: view.DoDiffWorktree, Tab: tab.id, Path: "/not/listed"})
	p.drain()
	if tab.diff.Repo != "/project" || len(f.worktreeLooks()) != calls {
		t.Fatal("switched to a worktree it should not")
	}

	f.setResult(proto.GitChangesResult{Root: "/feat", Branch: "feat", Files: []proto.GitChange{change("b", false, 1)}}, nil)
	a.do(view.Action{Kind: view.DoDiffWorktree, Tab: tab.id, Path: "/feat"})
	if tab.diff.State != view.DiffLoading || tab.diff.Repo != "" || len(tab.diff.Files) != 0 || tab.diff.Chosen != -1 {
		t.Fatalf("switching kept the old: %+v", tab.diff)
	}
	if len(tab.diff.Worktrees) == 0 {
		t.Fatal("switching lost the chooser")
	}
	awaitDiff(t, a, p, "one")
	if tab.diff.Repo != "/feat" || tab.diff.Branch != "feat" || a.m.Right.Tabs[0].Title != "feat" || len(a.m.Right.Tabs) != 1 {
		t.Fatalf("after switching: %+v %+v", tab.diff, a.m.Right.Tabs)
	}
	changes, _, _ := f.calls()
	if got := changes[len(changes)-1].Repo; got != "/feat" {
		t.Fatalf("listed %q", got)
	}

	// A worktree with a tab of its own goes to that tab.
	f.setResult(proto.GitChangesResult{Root: "/project", Branch: "main"}, nil)
	made, err := a.newDiffTab("one", "/project", "", "HEAD", false, false)
	if err != nil {
		t.Fatal(err)
	}
	a.requestDiff(made)
	until(t, p.drain, func() bool { return made.listed && !made.busy })
	f.setResult(proto.GitChangesResult{Root: "/feat", Branch: "feat"}, nil)
	a.m.Panes.RightHidden = true
	a.do(view.Action{Kind: view.DoDiffWorktree, Tab: tab.id, Path: "/project"})
	if a.m.Right.Tabs[a.m.Right.Chosen].ID != made.id || a.m.Panes.RightHidden {
		t.Fatalf("did not go to the tab on it: %+v", a.m.Right)
	}
	settleDiffs(t, a, p)
}

func settleDiffs(t *testing.T, a *App, p *fakePlatform) {
	t.Helper()
	until(t, p.drain, func() bool {
		for _, model := range a.m.Right.Tabs {
			if tab, ok := a.rightTabs[model.ID].(*diffTab); ok && (tab.busy || tab.reading) {
				return false
			}
		}
		return true
	})
}

func TestDiffWorktreeGone(t *testing.T) {
	gone := proto.Errorf(proto.CodeNotFound, "not a repository")
	t.Run("back to the main worktree", func(t *testing.T) {
		// The file server has no "/missing", the worktree that went.
		f := &diffServe{result: proto.GitChangesResult{Root: "/missing", Branch: "feat"}}
		trees := listing("/missing", worktree("/project", 0, "x"), worktree("/missing", 0, "y"))
		f.setWorktrees(func(string) (proto.GitWorktreesResult, error) { return trees, nil })
		a, p, _ := diffFixtureFiles(t, f, &fileServer{modes: map[string]fs.FileMode{"/project": fs.ModeDir}})
		a.statuses = map[string]agentStatus{"one": {state: proto.StateRunning, cwd: "/missing"}}
		a.do(view.Action{Kind: view.DoOpenChanges})
		tab := awaitDiff(t, a, p, "one")
		// git says not_found and the directory is gone.
		f.mu.Lock()
		f.changesFor = func(repo string) (proto.GitChangesResult, error) {
			if repo == "/project" {
				return proto.GitChangesResult{Root: "/project", Branch: "main"}, nil
			}
			return proto.GitChangesResult{}, gone
		}
		f.mu.Unlock()
		a.requestDiffNow(tab)
		until(t, p.drain, func() bool { return tab.requestRepo == "/project" })
		awaitDiff(t, a, p, "one")
		if tab.diff.Repo != "/project" || a.m.Right.Tabs[0].Title != "project" {
			t.Fatalf("shows %q", tab.diff.Repo)
		}
	})
	t.Run("a bad base keeps the worktree", func(t *testing.T) {
		f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main"}}
		trees := listing("/project", worktree("/project", 0, "x"), worktree("/feat", 0, "y"))
		f.setWorktrees(func(string) (proto.GitWorktreesResult, error) { return trees, nil })
		// /project exists, so not_found was about something else.
		a, p, _ := diffFixtureFiles(t, f, &fileServer{modes: map[string]fs.FileMode{"/project": fs.ModeDir}})
		a.do(view.Action{Kind: view.DoOpenChanges})
		tab := awaitDiff(t, a, p, "one")
		f.setResult(proto.GitChangesResult{}, gone)
		a.requestDiffNow(tab)
		until(t, p.drain, func() bool { return !tab.busy })
		time.Sleep(20 * time.Millisecond)
		p.drain()
		if tab.diff.Repo != "/project" || tab.diff.State != view.DiffReady {
			t.Fatalf("shows %q in %v", tab.diff.Repo, tab.diff.State)
		}
	})
}

// requestDiffNow lists past the throttle.
func (a *App) requestDiffNow(tab *diffTab) {
	tab.stopTimer()
	tab.next = time.Time{}
	a.requestDiff(tab)
}
