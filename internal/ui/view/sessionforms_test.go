package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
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
		"a$b":      tx.SessionNameInvalid(64),
		`a\b`:      tx.SessionNameInvalid(64),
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

// TestNewSessionPopover checks the new-session popover (§9.13): the first
// card on the projects' rows takes the focus, and Enter or a click on a card
// makes the session, with a name the app makes up.
func TestNewSessionPopover(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	claude := tx.SidebarNewAgentSession("Claude Code")
	newSession := func() {
		t.Helper()
		toggleNew(m, newFromTabBar)
		tt.Frame()
		tt.Frame()
		if !tt.HasText(tx.NewSessionRun()) || !tt.Focused(claude) {
			t.Fatalf("popover %v, focused %v", tt.HasText(tx.NewSessionRun()), tt.Focused(claude))
		}
	}
	newSession()
	if !tt.HasText("/home/dev/atlas-web") {
		t.Errorf("the directory's path does not show: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	want := Action{Kind: DoNewSession, Project: "atlas-web", Dir: "/home/dev/atlas-web", Agent: AgentClaude}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("actions %v, want %v", got, want)
	}
	if tt.HasText(tx.NewSessionRun()) {
		t.Error("the popover stayed")
	}

	got = nil
	newSession()
	if err := tt.Click(tx.NewSessionShell()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want.Agent = ""
	if len(got) != 1 || got[0] != want {
		t.Errorf("actions %v, want %v", got, want)
	}
	if tt.HasText(tx.NewSessionRun()) {
		t.Error("the popover stayed")
	}

	// The dropdown's choice is where the session starts.
	got = nil
	newSession()
	m.forms.form.dir = "/home/dev/atlas-api"
	tt.Frame()
	if err := tt.Click("Codex"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want = Action{Kind: DoNewSession, Project: "atlas-api", Dir: "/home/dev/atlas-api", Agent: AgentCodex}
	if len(got) != 1 || got[0] != want {
		t.Errorf("actions %v, want %v", got, want)
	}
}

// TestNewSessionCardKeys checks the arrows among the cards: Left and Right
// along them, Up and Down from row to row, to the last card of a shorter row.
// Claude's coordinator card stands after Claude's, off while not connected: the
// arrows step over it (ADR-0130).
func TestNewSessionCardKeys(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	toggleNew(m, newFromTabBar)
	tt.Frame()
	tt.Frame()
	card := func(name string) string { return tx.SidebarNewAgentSession(name) }
	claude, codex, pi := card("Claude Code"), card("Codex"), card("pi")
	agy, openCode, shell := card("Antigravity"), card("OpenCode"), tx.SidebarNewShellSession()
	for i, step := range []struct {
		key  ui.Key
		want string
	}{
		{ui.KeyRight, codex},
		{ui.KeyDown, openCode},
		{ui.KeyDown, shell},
		{ui.KeyDown, shell},
		{ui.KeyUp, pi},
		{ui.KeyUp, claude},
		{ui.KeyUp, claude},
		{ui.KeyRight, codex},
		{ui.KeyDown, openCode},
		{ui.KeyLeft, agy},
		{ui.KeyUp, claude},
		{ui.KeyLeft, shell},
	} {
		tt.Key(0, step.key)
		tt.Frame()
		tt.Frame()
		if !tt.Focused(step.want) {
			t.Fatalf("step %d: %q does not have the focus", i, step.want)
		}
	}
	if len(got) != 0 {
		t.Errorf("the arrows made %v", got)
	}
}

// TestNewSessionForm checks what the popover makes of its directory without
// drawing it: the project's name, the dropdown's choices.
func TestNewSessionForm(t *testing.T) {
	m := mainModel(t, "en", time.Now(), false)
	for _, tc := range []struct{ dir, project, name string }{
		{"/home/dev/atlas-api", "atlas-api", "ph-atlas-api-1"},
		{"~/src/new app", "new app", "ph-new_app-1"},
		{"~", "~", "ph-home-1"},
		// Not "~", the home directory's, as a trailing "/" trimmed made it.
		{"/", "/", "ph-root-1"},
	} {
		f := newForm{dir: tc.dir}
		p := f.project(m)
		if p != tc.project {
			t.Errorf("%s: project %q, want %q", tc.dir, p, tc.project)
		}
		if n := proto.SessionName(p, m.taken); n != tc.name {
			t.Errorf("%s: name %q, want %q", tc.dir, n, tc.name)
		}
	}
	for dir, ok := range map[string]bool{"~": true, "~/x": true, "/srv/x": true, "x": false, "": false, "/a\nb": false} {
		if validDir(dir) != ok {
			t.Errorf("validDir(%q) = %v", dir, !ok)
		}
	}
	for dir, want := range map[string]string{
		" /srv/x/ ": "/srv/x", "/": "/", "//srv//x/../y": "/srv/y", "~": "~", "~/": "~", "~/x/": "~/x", "~/x/..": "~", "x/": "x/", "": "",
	} {
		if got := cleanDir(dir); got != want {
			t.Errorf("cleanDir(%q) = %q, want %q", dir, got, want)
		}
	}
	for _, tc := range []struct{ dir, home, want string }{
		{"~", "/home/dev", "/home/dev"},
		{"~/x", "/home/dev", "/home/dev/x"},
		{"~/x", "", "~/x"},
		{"/srv", "/home/dev", "/srv"},
	} {
		if got := fromHome(tc.dir, tc.home); got != tc.want {
			t.Errorf("fromHome(%q, %q) = %q, want %q", tc.dir, tc.home, got, tc.want)
		}
	}
	opts := func(f *newForm) (values, labels []string) {
		for _, o := range m.dirOptions(f) {
			values, labels = append(values, o.Value), append(labels, o.Label)
		}
		return values, labels
	}
	// The projects' folders; home only as the form's own (ADR-0032).
	projects := []string{"/home/dev/atlas-web", "/home/dev/atlas-api", "/home/dev/infra"}
	if v, _ := opts(&newForm{dir: "~"}); !slices.Equal(v, append(slices.Clone(projects), "~")) {
		t.Errorf("directories %q", v)
	}
	// One picked goes after them, by its path where a project has its name;
	// choosing another leaves it, and one chosen twice is one choice.
	v, l := opts(&newForm{dir: "~", picked: "/srv/infra"})
	if !slices.Equal(v, append(slices.Clone(projects), "/srv/infra", "~")) || l[2] != "/home/dev/infra" || l[3] != "/srv/infra" {
		t.Errorf("picked: %q, %q", v, l)
	}
	if v, _ := opts(&newForm{dir: "/home/dev/infra", picked: "/home/dev/infra"}); !slices.Equal(v, projects) {
		t.Errorf("picked again: %q", v)
	}
	// A directory whose project went while the popover showed stays a choice.
	if v, _ := opts(&newForm{dir: "/srv/gone"}); !slices.Equal(v, append(slices.Clone(projects), "/srv/gone")) {
		t.Errorf("gone: %q", v)
	}
	// A project says the user's name for it; Other is no folder to start in;
	// without a project, home is the one choice.
	m.Groups[0].Label = "web"
	m.Groups = append(m.Groups, Group{Other: true, Sessions: []widget.Session{{Name: "ext"}}})
	if v, l := opts(&newForm{dir: "/home/dev/atlas-web"}); !slices.Equal(v, projects) || l[0] != "web" {
		t.Errorf("labels: %q, %q", v, l)
	}
	m.Groups = m.Groups[len(m.Groups)-1:]
	if v, _ := opts(&newForm{dir: "~"}); !slices.Equal(v, []string{"~"}) {
		t.Errorf("no project: %q", v)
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
		got := proto.SessionName(project, has)
		if got != want {
			t.Errorf("%q: %q, want %q", project, got, want)
		}
		if !proto.ValidNewSessionName(got) {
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
	if tt.HasText(tx.NewSessionRun()) || len(got) != 0 {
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
