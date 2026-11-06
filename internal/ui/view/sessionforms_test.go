package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// formsModel is the main window, the actions it sends going to got.
func formsModel(t *testing.T, got *[]Action) (*ui.Tester, *Model) {
	t.Helper()
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Do = func(a Action) { *got = append(*got, a) }
		return m
	})
	tt.Frame()
	return tt, m
}

// TestCloseSession checks closing a session from its row's menu (§9.13):
// a dialog asks first, Cancel sends nothing, and the danger button ends it.
func TestCloseSession(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, _ := formsModel(t, &got)
	open := func() {
		t.Helper()
		if err := tt.RightClick("Paginate /orders"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(tx.SessionMenuClose()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText(tx.SessionCloseTitle("ph-api-3")) || !tt.HasText(tx.SessionCloseBody()) {
			t.Fatalf("no dialog: %q", tt.Texts())
		}
	}
	open()
	if !tt.Focused(tx.DialogCancel()) {
		t.Error("the dialog destroying a session opened with the focus off Cancel")
	}
	if err := tt.Click(tx.DialogCancel()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 0 || tt.HasText(tx.SessionCloseBody()) {
		t.Fatalf("Cancel: actions %v, dialog shows %v", got, tt.HasText(tx.SessionCloseBody()))
	}
	open()
	if err := tt.Click(tx.SessionMenuClose()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := (Action{Kind: DoCloseSession, Session: "ph-api-3"}); len(got) != 1 || got[0] != want {
		t.Errorf("actions %v, want %v", got, want)
	}
}

// TestRenameSession checks the rename dialog: it opens on the name, says
// what is wrong with a name tmux would refuse or another session has, and
// Enter renames.
func TestRenameSession(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	if err := tt.RightClick("Paginate /orders"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.SessionMenuRename()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.SessionRenameTitle()) || !tt.Focused(tx.SessionNameLabel()) || m.forms.rename != "ph-api-3" {
		t.Fatalf("dialog %v, focused %v, name %q", tt.HasText(tx.SessionRenameTitle()), tt.Focused(tx.SessionNameLabel()), m.forms.rename)
	}
	for name, problem := range map[string]string{
		"bad name": tx.SessionNameInvalid(64),
		"ph-api-1": tx.SessionNameTaken(),
	} {
		tt.Key(ui.Ctrl, ui.KeyA)
		tt.Type(name)
		tt.Frame()
		if !tt.HasText(problem) {
			t.Errorf("%q: no %q in %q", name, problem, tt.Texts())
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if len(got) != 0 || !tt.HasText(tx.SessionRenameTitle()) {
			t.Fatalf("%q renamed: %v", name, got)
		}
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("web-login")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if want := (Action{Kind: DoRenameSession, Session: "ph-api-3", Name: "web-login"}); len(got) != 1 || got[0] != want {
		t.Errorf("actions %v, want %v", got, want)
	}
	if tt.HasText(tx.SessionRenameTitle()) {
		t.Error("the dialog stayed after renaming")
	}
}

// TestNewSessionPopover checks the left column's +: the popover starts in
// the shown session's project with the first agent on the project rows
// and a free ph- name, Enter makes it so, and the shell is a choice.
func TestNewSessionPopover(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	newSession := func() {
		t.Helper()
		toggleNew(m, newFromSidebar)
		tt.Frame()
		tt.Frame()
		if !tt.HasText(tx.NewSessionCreate()) || !tt.Focused(tx.SessionNameLabel()) {
			t.Fatalf("popover %v, focused %v", tt.HasText(tx.NewSessionCreate()), tt.Focused(tx.SessionNameLabel()))
		}
	}
	newSession()
	if m.forms.form.name != "ph-atlas-web-1" {
		t.Errorf("name %q, want ph-atlas-web-1", m.forms.form.name)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	want := Action{Kind: DoNewSession, Project: "atlas-web", Dir: "/home/dev/atlas-web", Agent: AgentClaude, Name: "ph-atlas-web-1"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("actions %v, want %v", got, want)
	}
	if tt.HasText(tx.NewSessionCreate()) {
		t.Error("the popover stayed")
	}

	got = nil
	newSession()
	if err := tt.Click(tx.NewSessionShell()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.NewSessionCreate()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0].Agent != "" || got[0].Kind != DoNewSession {
		t.Errorf("actions %v, want a shell", got)
	}
}

// TestNewSessionForm checks what the popover makes of its fields without
// drawing it: a directory typed, the name following the directory until
// the user types one.
func TestNewSessionForm(t *testing.T) {
	m := mainModel(t, "en", time.Now(), false)
	f := newForm{dir: "/home/dev/atlas-api"}
	if p := f.project(m); p != "atlas-api" {
		t.Errorf("project %q", p)
	}
	f.dir, f.typed = otherDir, "~/src/new app/"
	if p := f.project(m); p != "new app" || SessionName(p, m.taken) != "ph-new_app-1" {
		t.Errorf("typed: project %q", p)
	}
	for dir, ok := range map[string]bool{"~": true, "~/x": true, "/srv/x": true, "x": false, "": false, "/a\nb": false} {
		if validDir(dir) != ok {
			t.Errorf("validDir(%q) = %v", dir, !ok)
		}
	}
	opts := m.dirOptions(locales.In("en"))
	values := make([]string, len(opts))
	for i, o := range opts {
		values[i] = o.Value
	}
	if !slices.Equal(values, []string{"/home/dev/atlas-web", "/home/dev/atlas-api", "/home/dev/infra", "~", otherDir}) {
		t.Errorf("directories %q", values)
	}
}

func TestSessionName(t *testing.T) {
	taken := map[string]bool{"ph-web-1": true, "ph-web-2": true, "ph-web-4": true}
	has := func(n string) bool { return taken[n] }
	for project, want := range map[string]string{
		"web":                   "ph-web-3",
		"my.app":                "ph-my_app-1",
		"a b:c":                 "ph-a_b_c-1",
		"~":                     "ph-home-1",
		"项目":                    "ph-项目-1",
		"x\u202ey":              "ph-x_y-1",
		"":                      "ph-home-1",
		"..":                    "ph-home-1",
		"a#(id)":                "ph-a_(id)-1",
		"a$b":                   "ph-a_b-1",
		"$HOME":                 "ph-HOME-1",
		`a\b`:                   "ph-a_b-1",
		strings.Repeat("a", 80): "ph-" + strings.Repeat("a", 59) + "-1",
	} {
		got := SessionName(project, has)
		if got != want {
			t.Errorf("%q: %q, want %q", project, got, want)
		}
		if !proto.ValidSessionName(got) {
			t.Errorf("%q: %q is not a valid session name", project, got)
		}
	}
}

// TestNoTmux checks the left column without tmux on the server (§9.13):
// a line says so, and nothing makes, renames or closes a session.
func TestNoTmux(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	m.NoTmux = true
	tt.Frame()
	if !tt.HasText(tx.SidebarNoTmux()) {
		t.Fatal("no line about tmux")
	}
	if err := tt.Click(tx.SidebarNoTmuxDisabled()); err == nil {
		tt.Frame()
	}
	if tt.HasText(tx.NewSessionCreate()) || len(got) != 0 {
		t.Errorf("a disabled + opened the popover: %v", got)
	}
	if err := tt.RightClick("Paginate /orders"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	_ = tt.Click(tx.SessionMenuClose())
	tt.Frame()
	if tt.HasText(tx.SessionCloseBody()) {
		t.Error("closing a session without tmux asked to confirm")
	}
}
