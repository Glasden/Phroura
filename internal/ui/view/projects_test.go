package view

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// projectsForms is the main window with its groups as projects
// (projectsModel), taking what it sends into got.
func projectsForms(t *testing.T, got *[]Action) (*ui.Tester, *Model) {
	t.Helper()
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		projectsModel("en", m)
		m.Do = func(a Action) { *got = append(*got, a) }
		return m
	})
	tt.Frame()
	return tt, m
}

// TestProjectDrop checks where a project let go over a group goes
// (ADR-0032): before or after a pinned project among the pinned ones, onto
// the top of the first of the others to the end of the pinned ones, and
// anywhere else out of them.
func TestProjectDrop(t *testing.T) {
	const a, b, c, d = "/a", "/b", "/c", "/d"
	m := &Model{Groups: []Group{
		{Project: "a", Dir: a, Pinned: true},
		{Project: "b", Dir: b, Pinned: true},
		{Project: "c", Dir: c},
		{Project: "d", Dir: d},
		{Other: true},
	}}
	for _, tc := range []struct {
		dragged string
		over    int
		before  bool
		pin     bool
		index   int
	}{
		{c, 0, true, true, 0},
		{c, 0, false, true, 1},
		{c, 1, false, true, 2},
		{a, 1, false, true, 1},
		{b, 0, true, true, 0},
		{a, 0, true, true, 0},
		{b, 1, false, true, 1},
		{d, 2, true, true, 2},
		{a, 2, true, true, 1},
		{a, 2, false, false, 0},
		{c, 3, true, false, 0},
		{a, 4, true, false, 0},
	} {
		pin, index := projectDrop(m, tc.dragged, tc.over, tc.before)
		if pin != tc.pin || (pin && index != tc.index) {
			t.Errorf("%s over %d (before %v): pin %v at %d, want %v at %d", tc.dragged, tc.over, tc.before, pin, index, tc.pin, tc.index)
		}
	}
	// No project pinned: the top of the first one pins.
	m = &Model{Groups: []Group{{Project: "c", Dir: c}, {Project: "d", Dir: d}}}
	if pin, index := projectDrop(m, d, 0, true); !pin || index != 0 {
		t.Errorf("onto the first: pin %v at %d", pin, index)
	}
	// Without tmux Other comes first: the first project is still the top.
	m = &Model{NoTmux: true, Groups: []Group{{Other: true}, {Project: "c", Dir: c}, {Project: "d", Dir: d}}}
	if pin, index := projectDrop(m, d, 1, true); !pin || index != 0 {
		t.Errorf("onto the first under Other: pin %v at %d", pin, index)
	}
	if pin, _ := projectDrop(m, c, 2, true); pin {
		t.Error("onto the second under Other: pinned")
	}
}

// TestProjectMenu checks a project's menu (ADR-0032): Up and Down only for
// a pinned project that can go that way, and Remove no danger.
func TestProjectMenu(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		g          Group
		at, pinned int
		pin        string
		up, down   bool
	}{
		{Group{Dir: "/a", Pinned: true}, 0, 2, tx.ProjectUnpin(), false, true},
		{Group{Dir: "/a", Pinned: true}, 1, 2, tx.ProjectUnpin(), true, false},
		{Group{Dir: "/a", Pinned: true}, 0, 1, tx.ProjectUnpin(), false, false},
		{Group{Dir: "/c"}, -1, 2, tx.ProjectPin(), false, false},
	} {
		items := projectMenu(tx, tc.g, tc.at, tc.pinned)
		if items[projectMenuPin].Label != tc.pin || items[projectMenuUp].Disabled == tc.up || items[projectMenuDown].Disabled == tc.down {
			t.Errorf("%+v at %d of %d: %+v", tc.g, tc.at, tc.pinned, items)
		}
		if r := items[projectMenuRemove]; r.Label != tx.ProjectRemove() || r.Danger || r.Disabled {
			t.Errorf("remove: %+v", r)
		}
	}
}

// TestProjectHeader checks a group's header (ADR-0032): its name folds the
// group and opens it again, Other's too, and its menu pins, unpins, copies
// the path, browses, removes the project, and renames it on this machine.
func TestProjectHeader(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, _ := projectsForms(t, &got)
	expect := func(want Action) {
		t.Helper()
		tt.Frame()
		if len(got) != 1 || got[0] != want {
			t.Errorf("actions %+v, want %+v", got, want)
		}
		got = nil
	}
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatal(err)
		}
	}

	click(tx.GroupCollapse("atlas-web"))
	expect(Action{Kind: DoCollapseProject, Dir: "/home/dev/atlas-web", On: true})
	click(tx.GroupExpand("atlas-api"))
	expect(Action{Kind: DoCollapseProject, Dir: "/home/dev/atlas-api"})
	click(tx.GroupExpand(tx.SidebarOther()))
	expect(Action{Kind: DoCollapseProject})
	// Collapsed, a group hides its rows; Other's header counts its sessions.
	if tt.HasText("Paginate /orders") || tt.HasText("Check the disk usage") {
		t.Error("a collapsed group shows its rows")
	}
	if !tt.HasText(tx.SidebarOtherCount(2)) {
		t.Errorf("Other's header: %q", tt.Texts())
	}

	menu := func(group, item string) {
		t.Helper()
		if err := tt.RightClick(group); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		click(item)
	}
	docs := tx.GroupCollapse("atlas-docs")
	menu(docs, tx.ProjectPin())
	expect(Action{Kind: DoPlaceProject, Dir: "/home/dev/atlas-docs", On: true, Index: 1})
	menu(tx.GroupCollapse("atlas-web"), tx.ProjectUnpin())
	expect(Action{Kind: DoPlaceProject, Dir: "/home/dev/atlas-web", Index: 1})
	menu(tx.GroupCollapse("infra"), tx.ProjectRemove())
	expect(Action{Kind: DoRemoveProject, Dir: "/home/dev/infra"})
	menu(docs, tx.ProjectCopyPath())
	tt.Frame()
	if len(got) != 0 || tt.Clipboard() != "/home/dev/atlas-docs" {
		t.Errorf("copy path: actions %v, clipboard %q", got, tt.Clipboard())
	}
	menu(docs, tx.ProjectBrowse())
	expect(Action{Kind: DoBrowseProject, Project: "atlas-docs", Dir: "/home/dev/atlas-docs"})

	// Other has no menu of its own: the list's, adding a project.
	if err := tt.RightClick(tx.GroupExpand(tx.SidebarOther())); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(tx.ProjectRemove()) || !tt.HasText(tx.ProjectsAddMenu()) {
		t.Errorf("Other's menu: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	menu(docs, tx.SessionMenuRename())
	tt.Frame()
	if !tt.HasText(tx.ProjectRenameTitle()) || !tt.Focused(tx.SessionNameLabel()) {
		t.Fatalf("no dialog with the focus in it: %q", tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("  Docs ")
	tt.Key(0, ui.KeyEnter)
	expect(Action{Kind: DoRenameProject, Dir: "/home/dev/atlas-docs", Name: "Docs"})
	if tt.HasText(tx.ProjectRenameTitle()) {
		t.Error("the dialog stayed")
	}
}

// TestProjectDrag checks dragging a project's header (ADR-0032): onto the
// top of a pinned project pins it before that one, a pinned one onto a
// project out of them unpins it, and one out of them onto another does
// nothing, as they go by name.
func TestProjectDrag(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, _ := projectsForms(t, &got)
	drag := func(from, to string) {
		t.Helper()
		a, ok1 := tt.Find(from)
		b, ok2 := tt.Find(to)
		if !ok1 || !ok2 {
			t.Fatalf("no %q or %q", from, to)
		}
		x, y := a.X+a.W/2, a.Y+a.H/2
		tx, ty := b.X+b.W/2, b.Y+b.H/2
		tt.Press(x, y)
		tt.Frame()
		for i := 1; i <= 4; i++ {
			f := float32(i) / 4
			tt.Move(x+(tx-x)*f, y+(ty-y)*f)
			tt.Frame()
		}
		tt.Release(tx, ty)
		tt.Frame()
	}
	for _, tc := range []struct {
		from, to string
		want     []Action
	}{
		{"atlas-docs", "atlas-web", []Action{{Kind: DoPlaceProject, Dir: "/home/dev/atlas-docs", On: true}}},
		{"atlas-web", "infra", []Action{{Kind: DoPlaceProject, Dir: "/home/dev/atlas-web"}}},
		{"infra", "atlas-docs", nil},
	} {
		got = nil
		drag(tx.GroupCollapse(tc.from), tx.GroupCollapse(tc.to))
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s onto %s: actions %+v, want %+v", tc.from, tc.to, got, tc.want)
		}
	}
}

// TestAddProjectPopover checks the add-project popover (ADR-0032): its
// first folder takes the focus, a click on one adds it, and Choose folder…
// opens the folder picker to add one, which gives the popover back as it
// is given up.
func TestAddProjectPopover(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := projectsForms(t, &got)
	open := func() {
		t.Helper()
		toggleAdd(m, addFromSidebar)
		tt.Frame()
		tt.Frame()
		if !tt.HasText(tx.ProjectsWithSessions()) || !tt.HasText(tx.ProjectsRecent()) || !tt.Focused(tx.ProjectsAddFolder("scratch")) {
			t.Fatalf("popover: %q", tt.Texts())
		}
	}
	open()
	if err := tt.Click(tx.ProjectsAddFolder("old-cli")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := (Action{Kind: DoAddProject, Dir: "/home/dev/old-cli"}); len(got) != 1 || got[0] != want {
		t.Errorf("actions %+v, want %+v", got, want)
	}
	if tt.HasText(tx.ProjectsRecent()) {
		t.Error("the popover stayed")
	}

	got = nil
	open()
	if err := tt.Click(tx.ProjectsChooseFolder()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// The shown session is in atlas-web: beside it.
	if want := (Action{Kind: DoPickerGo, Path: "/home/dev"}); len(got) != 1 || got[0] != want {
		t.Fatalf("actions %+v, want %+v", got, want)
	}
	if !m.forms.pick.open || !m.forms.pick.project {
		t.Fatalf("picker %+v", m.forms.pick)
	}
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev", State: BrowseLoaded, Dirs: []string{"work"}}
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if m.forms.pick.open || !tt.HasText(tx.ProjectsWithSessions()) {
		t.Fatalf("given up: picker %v, popover %q", m.forms.pick.open, tt.Texts())
	}

	if err := tt.Click(tx.ProjectsChooseFolder()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev/work", State: BrowseLoaded}
	tt.Frame()
	tt.Frame()
	got = nil
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if want := (Action{Kind: DoAddProject, Dir: "/home/dev/work"}); len(got) != 1 || got[0] != want {
		t.Errorf("actions %+v, want %+v", got, want)
	}
	if m.forms.pick.open || tt.HasText(tx.ProjectsWithSessions()) || tt.HasText(tx.PickerTitle()) {
		t.Errorf("chosen: picker %v, %q", m.forms.pick.open, tt.Texts())
	}
}

// TestAddProjectFull checks the popover at MaxProjects: it says so, and
// its folders and Choose folder… are off.
func TestAddProjectFull(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := projectsForms(t, &got)
	other := m.Groups[len(m.Groups)-1]
	gs := m.projects()
	for i := len(gs); i < MaxProjects; i++ {
		gs = append(gs, Group{Project: fmt.Sprint("p", i), Dir: fmt.Sprint("/srv/p", i)})
	}
	m.Groups = append(gs, other)
	toggleAdd(m, addFromSidebar)
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.ProjectsFull(MaxProjects)) {
		t.Fatalf("no note: %q", tt.Texts())
	}
	for _, s := range []string{tx.ProjectsAddFolder("scratch"), tx.ProjectsChooseFolder()} {
		if err := tt.Click(s); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if len(got) != 0 || m.forms.pick.open {
		t.Errorf("actions %+v, picker %v", got, m.forms.pick.open)
	}
}

// TestNoProjects checks the left column with no project and no session
// (ADR-0032): it says what it is for, and the popover opens from its
// button with the first folder focused.
func TestNoProjects(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := projectsForms(t, &got)
	m.Groups, m.Shown = nil, ""
	tt.Frame()
	if !tt.HasText(tx.ProjectsEmptyTitle()) || !tt.HasText(tx.ProjectsEmptyDesc()) {
		t.Fatalf("no empty state: %q", tt.Texts())
	}
	toggleAdd(m, addFromEmpty)
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.ProjectsRecent()) || !tt.Focused(tx.ProjectsAddFolder("scratch")) {
		t.Errorf("popover: %q", tt.Texts())
	}
}
