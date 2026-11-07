package e2e

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

const (
	// projSession works in projDir, a git repository with a linked worktree
	// beside it, featDir.
	projSession = "ph-proj-1"
	projDir     = `"$HOME/e2e/proj"`
	featDir     = `"$HOME/e2e/proj-feat"`
	readme      = `"$HOME/e2e/proj/README.md"`
	// lookWait outlasts a look at the worktrees: the 3 seconds between two of
	// them, and the listing. What is to stay as it is has had its chance after
	// this long.
	lookWait = 5 * time.Second
)

// project makes the repository, its worktree and the session working in it.
func (s *server) project() {
	s.t.Helper()
	s.must(`set -e; cd "$HOME/e2e"; git init -q -b main proj; cd proj; printf 'one\n' > README.md; git add .; ` +
		`git -c user.name=e2e -c user.email=e2e@example.invalid commit -q -m first; git worktree add -q -b feat ../proj-feat`)
	s.must("tmux new-session -d -s " + projSession + " -c " + projDir)
}

// changeUntil keeps changing file until the window shows what s finds: what a
// change before the terminal's first look at the repository makes is only its
// baseline, and that look is not to be seen from here.
func (w *terminal) changeUntil(desc, file string, s drive.Selector) {
	w.T.Helper()
	deadline := time.Now().Add(waitLong)
	for i := 0; ; i++ {
		w.r.srv.must(fmt.Sprintf("echo %d >> %s", i, file))
		tree, err := w.C.Tree()
		if err != nil {
			w.T.Fatal(err)
		}
		if len(tree.Find(s)) > 0 {
			return
		}
		if time.Now().After(deadline) {
			w.T.Fatalf("timeout waiting for %s", desc)
		}
		time.Sleep(time.Second)
	}
}

// chosen waits for the tab s finds to be the chosen one.
func (w *terminal) chosen(desc string, s drive.Selector) {
	w.T.Helper()
	w.WaitFor(desc+" chosen", func(t *drive.Tree) bool { return isChosen(t, s) })
}

func isChosen(t *drive.Tree, s drive.Selector) bool {
	for _, n := range t.Find(s) {
		if n.Has("checked") {
			return true
		}
	}
	return false
}

// palette runs a command by its name from the command palette.
func (w *terminal) palette(name string) {
	w.T.Helper()
	w.Key("Ctrl+Shift+P")
	w.FocusOn("the palette's field", paletteField)
	if err := w.C.Type(name); err != nil {
		w.T.Fatal(err)
	}
	w.Key("Enter")
	w.Gone("the palette", drive.ByLabel(tx.PalettePlaceholder()).Role("textField"))
}

// drag drags from one point to another, as the hand does: the press, then
// the moves, each drawn before the next.
func (w *terminal) drag(x, y, toY float64) {
	w.T.Helper()
	steps := []drive.Event{
		drive.PointerMove(x, y),
		{Type: "pointerDown", X: x, Y: y},
		drive.PointerMove(x, (y+toY)/2),
		drive.PointerMove(x, toY),
		{Type: "pointerUp", X: x, Y: toY},
	}
	for _, e := range steps {
		if err := w.C.Input(e); err != nil {
			w.T.Fatal(err)
		}
		if err := w.C.Idle(5 * time.Second); err != nil {
			w.T.Fatal(err)
		}
	}
}

// TestRightPaneShowsTheWork runs ADR-0014 against a real repository: the
// folder as the project opens, the changes as they appear, the terminal
// keeping the keys throughout, and the changes following the worktree.
func TestRightPaneShowsTheWork(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	w := r.connect(projSession)
	folder, changes := tabOf("proj"), tabOf(tx.TabDiffTitle("proj"))
	feat := tabOf(tx.TabDiffTitle("proj-feat"))

	// Opening the project shows its folder, the keys staying in the terminal.
	w.chosen("the project's folder", folder)
	w.Shown("the file in the folder", drive.ByKey("README.md"))
	w.FocusOn("the terminal", isTerm(projSession))
	banner := drive.ByLabel(tx.BrowseShowChanges())
	w.Gone("the banner over a clean tree", banner)

	// New changes take the place of the folder, which nobody touched.
	w.changeUntil("the tab of the changes", readme, changes)
	w.chosen("the changes", changes)
	w.Shown("the file changed", drive.ByLabel("README.md").Role("button"))
	w.FocusOn("the terminal", isTerm(projSession))

	// Choosing the folder makes it the user's: changes, even in a new period
	// after the work tree came clean, stay behind it.
	w.Click(folder)
	w.chosen("the folder, clicked", folder)
	w.Shown("the banner, with changes to tell of", banner)
	r.srv.must("git -C " + projDir + " checkout -- README.md")
	w.Gone("the banner, the tree clean again", banner)
	time.Sleep(lookWait)
	r.srv.must("echo again >> " + readme)
	time.Sleep(lookWait)
	tree, err := w.C.Tree()
	if err != nil {
		t.Fatal(err)
	}
	if !isChosen(tree, folder) {
		t.Error("changes took the folder the user chose")
	}

	// The chooser turns the tab to the other worktree, and back.
	w.Click(changes)
	w.chosen("the changes, clicked", changes)
	w.Click(drive.ByLabel(tx.DiffWorktreeChoose()).Role("button"))
	w.Shown("the worktree's row", drive.ByLabelPrefix("feat ").Role("button"))
	w.Click(drive.ByLabelPrefix("feat ").Role("button"))
	w.chosen("the tab, on the worktree", feat)
	w.Gone("the tab on the main worktree", changes)
	if _, err := w.C.WaitText(tx.DiffClean(), waitLong); err != nil {
		t.Errorf("the clean worktree: %v", err)
	}
	r.srv.must("echo new > " + featDir + "/new.txt")
	w.Shown("the worktree's new file", drive.ByLabel("new.txt").Role("button"))
	w.Click(drive.ByLabel(tx.DiffWorktreeChoose()).Role("button"))
	w.Shown("the main worktree's row", drive.ByLabelPrefix("main ").Role("button"))
	w.Click(drive.ByLabelPrefix("main ").Role("button"))
	w.chosen("the tab, back on the main worktree", changes)

	// "Changes" opens where the session works now, seen in the active pane.
	r.srv.inPane(projSession, "cd "+featDir).expect(0)
	time.Sleep(lookWait)
	w.palette(tx.PaletteChanges())
	w.chosen("the changes of where the pane is", feat)

	// A worktree removed leaves the tab on the main one, which has a tab: one
	// tab for a worktree.
	r.srv.inPane(projSession, "cd "+projDir).expect(0)
	r.srv.must("git -C " + projDir + " worktree remove --force ../proj-feat")
	w.Gone("the tab of the worktree removed", feat)
	w.chosen("the main worktree's tab", changes)
}

// TestBrowseTree runs the folder and the changes as trees against a real
// server (DESIGN §9.8, §9.11.5): folders read and watched as they open, a file
// revealed from its tab without moving the root, and the headers' buttons.
func TestBrowseTree(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	r.srv.must("cd " + projDir + "; mkdir -p src/lib; echo a > src/lib/a.txt; git add -A; " +
		"git -c user.name=e2e -c user.email=e2e@example.invalid commit -q -m tree")
	w := r.connect(projSession)
	folder := tabOf("proj")
	w.chosen("the project's folder", folder)
	w.Click(folder)
	w.chosen("the folder, clicked", folder)

	// Folders open in place, the root staying.
	src, lib, file := drive.ByKey("src"), drive.ByKey("src/lib"), drive.ByKey("src/lib/a.txt")
	w.Shown("the folder", src)
	w.Click(src)
	w.Shown("the folder in it", lib)
	w.Click(lib)
	w.Shown("the file in it", file)
	w.chosen("the folder, as it was", folder)

	// An open folder is watched: what comes into it shows, unasked.
	r.srv.must("echo b > " + projDir + "/src/lib/b.txt")
	w.Shown("the new file", drive.ByKey("src/lib/b.txt"))
	r.srv.must("rm " + projDir + "/src/lib/b.txt")
	w.Gone("the file removed", drive.ByKey("src/lib/b.txt"))

	// Closing a folder takes its rows and keeps its own open folders for
	// coming back.
	w.Click(src)
	w.Gone("the folder in the closed one", lib)
	w.Click(src)
	w.Shown("the file, the folder in it still open", file)

	// A file opens in its tab, and Reveal comes back to its row, the tree as
	// it was.
	w.Click(file)
	w.chosen("the file's tab", tabOf("a.txt"))
	w.Click(drive.ByLabel(tx.FileReveal()).Role("button"))
	w.chosen("the folder again", folder)
	w.Shown("the file revealed", file)
	w.Shown("the top of the tree", drive.ByKey("README.md"))

	// The header's button shows one folder at a time, with its columns.
	toggle := drive.ByLabel(tx.PreviewTree()).Role("button")
	w.Click(toggle)
	w.Gone("the file in a folder", file)
	w.Shown("the list's columns", drive.ByLabel(tx.BrowseColSize()))
	w.Click(toggle)
	w.Shown("the file, the tree back", file)

	// The changes group the same way: a folder holding a folder is one row.
	r.srv.must("echo c >> " + projDir + "/src/lib/a.txt")
	w.palette(tx.PaletteChanges())
	changes := tabOf(tx.TabDiffTitle("proj"))
	w.chosen("the changes", changes)
	row := drive.ByLabel("src/lib/a.txt").Role("button")
	group := drive.ByLabel("src/lib").Role("button")
	w.Shown("the file changed", row)
	w.Shown("its folder", group)
	w.Click(group)
	w.Gone("the file, its folder closed", row)
	w.Click(group)
	w.Shown("the file, its folder open", row)
	w.Click(drive.ByLabel(tx.PreviewTree()).Role("button"))
	w.Gone("the folder, the list flat", group)
	w.Shown("the file in the flat list", row)
}

// TestBrowseOtherWorktree runs the folder's banner of another worktree's
// changes (DESIGN §9.11.5): an agent's report brings it, the keys staying in
// the terminal, and it goes to the worktree made first.
func TestBrowseOtherWorktree(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	// Listed before the other by its path, made after it by more than the second
	// the time is told in: the time decides, not the listing.
	laterDir := `"$HOME/e2e/proj-a-later"`
	r.srv.must("sleep 2; git -C " + projDir + " worktree add -q -b later " + laterDir)
	w := r.connect(projSession)
	folder := tabOf("proj")
	w.chosen("the project's folder", folder)
	w.Shown("the file in the folder", drive.ByKey("README.md"))
	// The user's, so that the changes opening behind it leave it chosen.
	w.Click(folder)
	w.chosen("the folder, clicked", folder)
	goThere := drive.ByLabel(tx.BrowseOtherWorktreeGo()).Role("button")
	w.Gone("the banner, the others clean", goThere)

	r.srv.must("echo new > " + laterDir + "/new.txt; echo new > " + featDir + "/new.txt")
	r.srv.inPane(projSession, helper+" status running").expect(0)
	w.Shown("the banner, on an agent's report", goThere)
	if _, err := w.C.WaitText("· feat", waitLong); err != nil {
		t.Errorf("the banner names another worktree: %v", err)
	}
	w.chosen("the folder, as it was", folder)

	w.Click(goThere)
	w.chosen("the folder, on the worktree", tabOf("proj-feat"))
	w.Shown("the worktree's new file", drive.ByKey("new.txt"))
	w.Shown("the worktree's own banner", drive.ByLabel(tx.BrowseShowChanges()))
	if _, err := w.C.WaitText("· later", waitLong); err != nil {
		t.Errorf("the banner from the worktree: %v", err)
	}
}

// TestRightPaneDragAndWrap drags the list of changed files, which stays over
// a restart, and turns long lines' wrapping on, which stays too.
func TestRightPaneDragAndWrap(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	r.srv.must("cd " + projDir + "; for i in $(seq 10 29); do echo $i > f$i.txt; done")
	w := r.connect(projSession)
	w.Shown("the file in the folder", drive.ByKey("README.md"))
	w.palette(tx.PaletteChanges())
	body := drive.ByLabel("f10.txt").Role("group")
	w.Shown("the first file's code", body)
	if err := w.C.Idle(5 * time.Second); err != nil {
		t.Fatal(err)
	}

	// The gap above the code is the handle.
	bounds := func() drive.Rect {
		t.Helper()
		n := w.One(body)
		if n.Bounds == nil {
			t.Fatal("the code has no bounds")
		}
		return *n.Bounds
	}
	near := func(a, b float64) bool { return math.Abs(a-b) <= 4 }
	start := bounds()
	x, y := start.X+start.Width/2, start.Y-4
	w.drag(x, y, y-60)
	dragged := bounds()
	if !near(dragged.Y, start.Y-60) {
		t.Fatalf("the code's top went from %v to %v, dragging 60 up", start.Y, dragged.Y)
	}
	// A double click gives the default back.
	y = dragged.Y - 4
	if err := w.C.Input(drive.Event{Type: "click", X: x, Y: y, Clicks: 2}); err != nil {
		t.Fatal(err)
	}
	if err := w.C.Idle(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if reset := bounds(); !near(reset.Y, start.Y) {
		t.Fatalf("the code's top is at %v after the reset, was %v", reset.Y, start.Y)
	}
	w.drag(x, start.Y-4, start.Y-4-60)

	// Wrapping: a toggle of the head, kept as a setting.
	wrap := drive.ByLabel(tx.PreviewWrap()).Role("button")
	w.Click(wrap)
	w.WaitFor("the toggle on", func(t *drive.Tree) bool {
		for _, n := range t.Find(wrap) {
			if n.Has("checked") {
				return true
			}
		}
		return false
	})
	w.Close()

	state, err := os.ReadFile(filepath.Join(r.data, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(state), `"diffList"`) {
		t.Errorf("no height kept: %s", state)
	}
	settings, err := os.ReadFile(filepath.Join(r.data, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ReplaceAll(string(settings), " ", ""), `"wrap":true`) {
		t.Errorf("wrapping not kept: %s", settings)
	}

	// Started again: the height is back, and wrapping on.
	w = r.connect(projSession)
	w.Shown("the file in the folder", drive.ByKey("README.md"))
	w.palette(tx.PaletteChanges())
	w.Shown("the first file's code", body)
	if err := w.C.Idle(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if got := bounds(); !near(got.Y, start.Y-60) {
		t.Errorf("the code's top is at %v after starting again, want %v", got.Y, start.Y-60)
	}
	w.WaitFor("the toggle on after starting again", func(t *drive.Tree) bool {
		for _, n := range t.Find(wrap) {
			if n.Has("checked") {
				return true
			}
		}
		return false
	})
}

// quietRight turns the two switches off in the settings of the terminal to
// start: the right pane stays empty, and the activity fills it.
func (r *rig) quietRight() {
	r.t.Helper()
	if err := os.MkdirAll(r.data, 0o755); err != nil {
		r.t.Fatal(err)
	}
	settings := `{"version":1,"preview":{"autoBrowse":false,"autoChanges":false}}`
	if err := os.WriteFile(filepath.Join(r.data, "settings.json"), []byte(settings), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// TestCardOverTheFolder runs a confirmation in the drawer, over the folder a
// project opens with, as it comes with the default settings: the card peeks,
// and neither it nor the tab its allowing opens takes the folder or the keys.
func TestCardOverTheFolder(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	w := r.connect(projSession)
	folder := tabOf("proj")
	w.chosen("the project's folder", folder)
	w.FocusOn("the terminal", isTerm(projSession))

	out := r.srv.inPane(projSession, helper+" preview https://example.com --title ext --wait 1").expect(5)
	id := requestID.FindString(out)
	if id == "" {
		t.Fatalf("no request in %q", out)
	}
	allow := drive.ByLabel(tx.CardAllow())
	w.Shown("the card's button", allow)
	time.Sleep(armDelay)
	w.FocusOn("the terminal", isTerm(projSession))
	w.chosen("the folder, under the card", folder)

	waiting := r.srv.inPane(projSession, helper+" wait "+id)
	w.Click(allow)
	waiting.expect(0)
	w.Gone("the card", allow)
	w.Shown("the preview's tab", tabOf("ext"))
	w.chosen("the folder, the preview open", folder)
}

// TestBarOpensWhatCame runs what an agent puts behind the tab shown: a
// preview, a file and changes each come as a tab, the folder and the keys
// staying where they are, and the bar's "Open" shows them (DESIGN §3.2 rule
// 4). With the island hidden it stays hidden until the user's "Open" (rule 5).
func TestBarOpensWhatCame(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	if err := os.MkdirAll(r.data, 0o755); err != nil {
		t.Fatal(err)
	}
	settings := `{"version":1,"preview":{"autoChanges":false}}`
	if err := os.WriteFile(filepath.Join(r.data, "settings.json"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	w := r.connect(projSession)
	folder := tabOf("proj")
	w.chosen("the project's folder", folder)
	w.FocusOn("the terminal", isTerm(projSession))
	open := drive.ByLabel(tx.DrawerOpenNew())

	came := func(what string, tab, front drive.Selector) {
		t.Helper()
		w.Shown(what+"'s tab", tab)
		w.Shown("the bar's button, for "+what, open)
		w.chosen("the tab in front, "+what+" behind it", front)
		w.FocusOn("the terminal", isTerm(projSession))
		w.Click(open)
		w.chosen(what, tab)
		w.Gone("the bar's button, "+what+" showing", open)
		w.FocusOn("the terminal", isTerm(projSession))
	}

	p := r.srv.servePage()
	r.srv.inPane(projSession, fmt.Sprintf("%s preview %d --title e2e-page", helper, p.port)).expect(0)
	p.loaded(t)
	preview := tabOf("e2e-page")
	came("the preview", preview, folder)

	r.srv.inPane(projSession, helper+" open README.md").expect(0)
	file := tabOf("README.md")
	came("the file", file, preview)

	r.srv.must("echo two >> " + readme)
	r.srv.inPane(projSession, helper+" diff").expect(0)
	came("the changes", tabOf(tx.TabDiffTitle("proj")), file)

	w.palette(tx.ShortcutToggleRight())
	w.FocusOn("the terminal", isTerm(projSession))
	r.srv.inPane(projSession, fmt.Sprintf("%s preview http://localhost:%d/docked --title e2e-docked", helper, p.port)).expect(0)
	docked := tabOf("e2e-docked")
	w.Shown("the compact bar's button", open)
	w.FocusOn("the terminal", isTerm(projSession))
	w.Click(open)
	w.chosen("the preview, the island showing", docked)
	w.Gone("the compact bar's button", open)
	w.FocusOn("the terminal", isTerm(projSession))
}

// TestPreviewTakesPageTitle runs the title of a preview the agent gave no
// title (DESIGN §9.11.1) in the real web view: the page's, also as it
// changes, and not what the web view makes up for a page without one, which
// would show the tunnel's port and the query's token.
func TestPreviewTakesPageTitle(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	r.quietRight()
	w := r.connect(projSession)

	named := r.srv.serveBody(`<!doctype html><title>phroura first</title><h1>named</h1>` +
		`<script>setTimeout(function () { document.title = "phroura later" }, 1000)</script>`)
	r.srv.inPane(projSession, fmt.Sprintf("%s preview %d", helper, named.port)).expect(0)
	named.loaded(t)
	w.Shown("the page's title", tabOf("phroura first"))
	w.Shown("the page's new title", tabOf("phroura later"))
	w.FocusOn("the terminal", isTerm(projSession))

	untitled := r.srv.serveBody(`<!doctype html><h1>no title</h1>`)
	r.srv.inPane(projSession, fmt.Sprintf(`%s preview "http://localhost:%d/?token=e2e-secret"`, helper, untitled.port)).expect(0)
	untitled.loaded(t)
	bare := tabOf(fmt.Sprintf("localhost:%d", untitled.port))
	w.Shown("where the page without a title points", bare)
	// Settled: what the web view makes up comes as the page commits.
	time.Sleep(zoomSettle)
	w.Shown("where the page without a title points, still", bare)
	tree, err := w.C.Tree()
	if err != nil {
		t.Fatal(err)
	}
	if n := tree.Find(drive.ByLabelPrefix("127.0.0.1").Role("tab")); len(n) != 0 {
		t.Errorf("a tab names the tunnel: %q", n[0].Label)
	}
	for _, n := range tree.Find(drive.ByLabelPrefix("localhost").Role("tab")) {
		if strings.Contains(n.Label, "secret") {
			t.Errorf("a tab shows the query: %q", n.Label)
		}
	}
}

// TestRightPaneAutoOff checks that with the two switches off, the right pane
// stays empty whatever happens in the project.
func TestRightPaneAutoOff(t *testing.T) {
	r := newRig(t)
	r.srv.project()
	r.quietRight()
	w := r.connect(projSession)
	r.srv.must("echo two >> " + readme)
	time.Sleep(lookWait)
	r.srv.must("echo three >> " + readme)
	time.Sleep(lookWait)
	tree, err := w.C.Tree()
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Find(tabOf("proj"))) != 0 || len(tree.Find(tabOf(tx.TabDiffTitle("proj")))) != 0 {
		t.Error("a tab opened with the switches off")
	}
}
