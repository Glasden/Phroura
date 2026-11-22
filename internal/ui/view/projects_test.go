package view

import (
	"fmt"
	"slices"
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
	// The name gives way to the header's buttons as the pointer comes.
	header := func(s string) {
		t.Helper()
		hoverText(t, tt, s)
		click(s)
	}

	header(tx.GroupCollapse("atlas-web"))
	expect(Action{Kind: DoCollapseProject, Dir: "/home/dev/atlas-web", On: true})
	header(tx.GroupExpand("atlas-api"))
	expect(Action{Kind: DoCollapseProject, Dir: "/home/dev/atlas-api"})
	header(tx.GroupExpand(tx.SidebarOther()))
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
		hoverText(t, tt, group)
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

// TestProjectHeaderDoesNotDrag checks that a project's header does not drag
// (ADR-0033): pressing it and letting go over another header, or over its
// own after a move, neither pins nor moves a project, which only its menu
// does.
func TestProjectHeaderDoesNotDrag(t *testing.T) {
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
	for _, tc := range [][2]string{{"atlas-docs", "atlas-web"}, {"atlas-web", "infra"}, {"infra", "atlas-docs"}} {
		got = nil
		drag(tx.GroupCollapse(tc[0]), tx.GroupCollapse(tc[1]))
		for _, a := range got {
			if a.Kind == DoPlaceProject {
				t.Errorf("%s onto %s: %+v", tc[0], tc[1], a)
			}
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

// TestAddProjectCreatesFolder checks a missing folder chosen for a project
// (§9.13): the question over the picker says it is added too, and once made
// and listed it is, and the left column goes to it.
func TestAddProjectCreatesFolder(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := projectsForms(t, &got)
	toggleAdd(m, addFromSidebar)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(tx.ProjectsChooseFolder()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	const game = "/home/dev/game"
	m.Picker = &DirPicker{Home: "/home/dev", Dir: game, State: BrowseNotFound}
	tt.Frame()
	tt.Frame()
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.PickerCreateProjectBody(game)) || !tt.HasText(tx.PickerCreateTitle("game")) || slices.Contains(tt.Texts(), tx.PickerCreate()) {
		t.Fatalf("question: %q", tt.Texts())
	}
	got = nil
	if err := tt.Click(tx.PickerCreateProject()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerMkdir, Path: game}) {
		t.Fatalf("made: %+v", a)
	}
	got = nil
	m.Picker.State = BrowseLoading
	m.Picker.Seq++
	tt.Frame()
	m.Picker.State = BrowseLoaded
	m.Picker.Seq++
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if want := (Action{Kind: DoAddProject, Dir: game}); len(got) != 1 || got[0] != want {
		t.Fatalf("actions %+v, want %+v", got, want)
	}
	if m.forms.pick.open || m.forms.project.reveal != game || tt.HasText(tx.ProjectsWithSessions()) || tt.HasText(tx.PickerTitle()) {
		t.Errorf("added: picker %v, reveal %q, %q", m.forms.pick.open, m.forms.project.reveal, tt.Texts())
	}
}

// TestAddProjectScrolls checks the add-project popover with more folders
// than it shows (ADR-0085): it stays in the window, a short one too, its
// title and Choose folder… in sight, and its folders scroll as far as the
// last, with the wheel and with Down.
func TestAddProjectScrolls(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := projectsForms(t, &got)
	for i := range 30 {
		m.ProjectCandidates = append(m.ProjectCandidates, ProjectCandidate{Dir: fmt.Sprintf("/home/dev/r%02d", i), Project: fmt.Sprintf("r%02d", i)})
	}
	last := tx.ProjectsAddFolder("r29")
	groups := m.Groups
	for _, tc := range []struct {
		h    int
		from addFrom
	}{{900, addFromSidebar}, {600, addFromSidebar}, {600, addFromEmpty}} {
		// The empty left column's button is halfway down it: the room
		// above and below it is less than the popover's height.
		t.Run(fmt.Sprint(tc.h, "-", tc.from), func(t *testing.T) {
			h := tc.h
			tt.SetSize(1440, h)
			m.Groups = groups
			if tc.from == addFromEmpty {
				m.Groups, m.Shown = nil, ""
			}
			m.forms.project.addOpen = [addFroms]bool{}
			tt.Frame()
			toggleAdd(m, tc.from)
			tt.Frame()
			tt.Frame()
			choose, ok := tt.Find(tx.ProjectsChooseFolder())
			first, ok2 := tt.Find(tx.ProjectsAddFolder("scratch"))
			if !ok || !ok2 || choose.Y+choose.H > float32(h) || first.Y < 0 {
				t.Fatalf("out of the window %d: first %+v, choose %+v", h, first, choose)
			}
			if !tt.Focused(tx.ProjectsAddFolder("scratch")) {
				t.Fatal("the first folder lost the focus")
			}
			// A row is in sight above the button: the list ends a gap above it.
			shows := func(label string) bool {
				r, ok := tt.Find(label)
				return ok && r.H > 0 && r.Y >= first.Y && r.Y+r.H <= choose.Y
			}
			if shows(last) {
				t.Fatal("all the folders show")
			}
			tt.Scroll(first.X+first.W/2, first.Y+first.H/2, 0, 5000)
			tt.Frame()
			tt.Frame()
			if !shows(last) {
				r, _ := tt.Find(last)
				t.Fatalf("scrolled: last at %+v, list from %v to %v", r, first.Y, choose.Y)
			}
			tt.Scroll(first.X+first.W/2, first.Y+first.H/2, 0, -5000)
			tt.Frame()
			tt.Frame()
			if !shows(tx.ProjectsAddFolder("scratch")) || shows(last) {
				t.Fatal("did not scroll back")
			}
			for range len(m.ProjectCandidates) - 1 {
				tt.Key(0, ui.KeyDown)
				tt.Frame()
			}
			tt.Frame()
			if !tt.Focused(last) || !shows(last) {
				r, _ := tt.Find(last)
				t.Fatalf("Down to the last: focused %v at %+v", tt.Focused(last), r)
			}
		})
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
