package view

import (
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// ADR-0116: with SessionsOnly, the projects with no session row fold under
// a line at the list's end, but for the pinned ones (ADR-0117); the line
// opens and closes them; a project whose last session goes, or which is
// unpinned with none, stays while the pointer is on the left column and
// folds away once it leaves; the list's menu turns it over; a
// project the user added opens the line; and turned off and on again, the
// line is closed.
func TestSessionsOnly(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := projectsForms(t, &got)
	shows := func(label string) bool {
		_, ok := tt.Find(label)
		return ok
	}
	frames := func() {
		for range 3 {
			tt.Frame()
		}
	}
	groupOf := func(dir string) *Group {
		for i := range m.Groups {
			if m.Groups[i].Dir == dir {
				return &m.Groups[i]
			}
		}
		t.Fatalf("no group %s", dir)
		return nil
	}
	docs, infra, web := tx.GroupCollapse("atlas-docs"), tx.GroupCollapse("infra"), tx.GroupCollapse("atlas-web")
	if !shows(docs) || tt.HasText(tx.SidebarIdleProjects(1)) {
		t.Fatalf("off: %q", tt.Texts())
	}

	m.SessionsOnly = true
	frames()
	if shows(docs) || !shows(infra) || !tt.HasText(tx.SidebarIdleProjects(1)) || !tt.HasText(tx.SidebarOtherCount(2)) {
		t.Fatalf("on: %q", tt.Texts())
	}
	if err := tt.Click(tx.SidebarIdleProjects(1)); err != nil {
		t.Fatal(err)
	}
	frames()
	if !shows(docs) {
		t.Fatalf("the line opened nothing: %q", tt.Texts())
	}
	if err := tt.Click(tx.SidebarIdleProjects(1)); err != nil {
		t.Fatal(err)
	}
	frames()
	if shows(docs) {
		t.Fatal("the line did not close")
	}

	// infra's last sessions go with the pointer on the column: it stays.
	hoverText(t, tt, infra)
	groupOf("/home/dev/infra").Sessions = nil
	frames()
	if !shows(infra) || !tt.HasText(tx.SidebarIdleProjects(1)) {
		t.Fatalf("infra went under the pointer: %q", tt.Texts())
	}
	tt.Move(800, 450)
	frames()
	if shows(infra) || !tt.HasText(tx.SidebarIdleProjects(2)) {
		t.Fatalf("infra stayed with the pointer gone: %q", tt.Texts())
	}
	// Pinned, atlas-web stays with no session (ADR-0117), the pointer away.
	groupOf("/home/dev/atlas-web").Sessions = nil
	frames()
	if !shows(web) || !tt.HasText(tx.SidebarIdleProjects(2)) {
		t.Fatalf("pinned atlas-web went: %q", tt.Texts())
	}
	// Unpinned under the pointer, it stays until the pointer leaves.
	hoverText(t, tt, web)
	groupOf("/home/dev/atlas-web").Pinned = false
	frames()
	if !shows(web) || !tt.HasText(tx.SidebarIdleProjects(2)) {
		t.Fatalf("atlas-web went under the pointer: %q", tt.Texts())
	}
	tt.Move(800, 450)
	frames()
	if shows(web) || !tt.HasText(tx.SidebarIdleProjects(3)) {
		t.Fatalf("unpinned atlas-web stayed with the pointer gone: %q", tt.Texts())
	}

	// The list's menu, on Other's header, turns it off.
	other := tx.GroupExpand(tx.SidebarOther())
	hoverText(t, tt, other)
	if err := tt.RightClick(other); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(tx.ProjectsSessionsOnly()) {
		t.Fatal("the menu offers what is on")
	}
	if err := tt.Click(tx.ProjectsShowAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0] != (Action{Kind: DoSessionsOnly}) {
		t.Fatalf("actions %+v", got)
	}
	got = nil
	tt.Move(800, 450)
	frames()

	// A project the user added opens the line, and is scrolled to.
	m.forms.project.reveal = "/home/dev/atlas-docs"
	frames()
	if !shows(docs) || m.forms.project.reveal != "" {
		t.Fatalf("the added project: reveal %q, %q", m.forms.project.reveal, tt.Texts())
	}
	m.SessionsOnly = false
	frames()
	if !shows(infra) || !shows(docs) || tt.HasText(tx.SidebarIdleProjects(3)) {
		t.Fatalf("off again: %q", tt.Texts())
	}
	m.SessionsOnly = true
	frames()
	if shows(docs) || !tt.HasText(tx.SidebarIdleProjects(3)) {
		t.Fatalf("on again, the line is open: %q", tt.Texts())
	}
}

// ADR-0116: a server header's menu turns SessionsOnly over for its server.
func TestServerMenuSessionsOnly(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	sm := &Model{Do: func(a Action) { got = append(got, a) }}
	for _, on := range []bool{false, true} {
		sm.SessionsOnly = on
		items, run := serverMenu(tx, &Model{}, ServerSection{Key: "b", Name: "b", Model: sm})
		want := tx.ProjectsSessionsOnly()
		if on {
			want = tx.ProjectsShowAll()
		}
		i := slices.IndexFunc(items, func(it widget.MenuItem) bool { return it.Label == want })
		if i < 0 {
			t.Fatalf("on %v: %+v", on, items)
		}
		got = nil
		run[i]()
		if len(got) != 1 || got[0] != (Action{Kind: DoSessionsOnly, On: !on}) {
			t.Fatalf("on %v: actions %+v", on, got)
		}
	}
}

// TestSessionsOnlyShots writes, with PHROURA_SHOTS set, the left column with
// SessionsOnly on (ADR-0116): its line closed and open, alone and with build-sg
// in a section below, the line there held open by a project of no session.
func TestSessionsOnlyShots(t *testing.T) {
	if os.Getenv("PHROURA_SHOTS") == "" {
		t.Skip("PHROURA_SHOTS is not set")
	}
	for _, env := range []uitest.Env{{Dark: true, Locale: "zh-Hans"}, {Dark: false, Locale: "zh-Hans"}} {
		for _, multi := range []bool{false, true} {
			var m *Model
			tt := uitest.New(t, env, 1440, 900, func(c *ui.Context, tk *theme.Tokens) {
				if m == nil {
					l := lang(env.Locale)
					if multi {
						m = serversModel(t, l, c.Now())
						build := m.Servers[1].Model
						build.Groups = append(build.Groups, Group{Project: "datasets", Dir: "/srv/datasets"}, Group{Project: "notebooks", Dir: "/srv/notebooks"})
						build.SessionsOnly = true
					} else {
						m = mainModel(t, l, c.Now(), false)
					}
					projectsModel(l, m)
					m.Groups[3].Sessions = nil
					m.SessionsOnly = true
				}
				Window(c, m)
			})
			name := "sessions-only-" + env.String()
			if multi {
				name += "-servers"
			}
			tt.Frame()
			uitest.Save(t, tt, name+"-closed")
			m.idleOpen = true
			tt.Frame()
			tt.Frame()
			uitest.Save(t, tt, name+"-open")
		}
	}
}
