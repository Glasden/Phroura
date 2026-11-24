package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

const treeRoot = "/home/dev/atlas-web"

// treeRun draws b as a tree alone in an island, in English, sending the
// actions into got and applying those opening and closing folders, as the app
// does.
func treeRun(t *testing.T, b *Browse, got *[]Action) (*ui.Tester, *Model) {
	t.Helper()
	var m *Model
	tt := uitest.New(t, en, 560, 760, func(c *ui.Context, tok *theme.Tokens) {
		if m == nil {
			m = sheetModel(t, "en", c.Now(), b)
			m.Settings.BrowseTree = true
			m.Right.Tabs[0].ID = browseTab
			m.Do = func(a Action) {
				*got = append(*got, a)
				switch a.Kind {
				case DoBrowseExpand:
					if b.Expanded == nil {
						b.Expanded = map[string]bool{}
					}
					b.Expanded[a.Path] = true
				case DoBrowseCollapse:
					delete(b.Expanded, a.Path)
				case DoBrowseCollapseAll:
					b.Expanded = nil
				}
			}
		}
		browseSheet(c, tok, m)
	})
	tt.Frame()
	return tt, m
}

// rowNames writes rows as "depth name", with what a note says of its folder.
func rowNames(rows []browseRow) []string {
	var names []string
	for _, r := range rows {
		s := strings.Repeat(" ", r.depth)
		switch r.kind {
		case browseRowEntry:
			s += r.entry.Name
		case browseRowLoading:
			s += "(loading)"
		case browseRowProblem:
			s += "(problem)"
		case browseRowEmpty:
			s += "(empty)"
		case browseRowMore:
			s += "(more)"
		}
		names = append(names, s)
	}
	return names
}

// TestBrowseTreeRows lists the open folders' entries under them, what stands
// for those not listed, and hides what the browser hides at any depth; only
// the top is filtered.
func TestBrowseTreeRows(t *testing.T) {
	now := time.Now()
	b := treeBrowse(now)
	got := rowNames(browseTreeRows(b))
	want := []string{
		".svelte-kit", "node_modules", "src",
		" lib", "  (loading)",
		" routes", "  search", "   +page.server.ts", "   +page.svelte", "   search.test.ts", "   tag-filter.png", "   (more)",
		"  +layout.svelte", " app.css", " app.html",
		"static", " (problem)", "tests", " (empty)",
		".env.example", ".gitignore", "package.json", "README.md", "svelte.config.js", "tsconfig.json", "vite.config.ts",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("rows\n got %q\nwant %q", got, want)
	}
	rows := browseTreeRows(b)
	src := browseRowAt(rows, treeRoot+"/src")
	lib := browseRowAt(rows, treeRoot+"/src/lib")
	if !rows[src].open || rows[src].parent != -1 || rows[lib].parent != src || rows[lib].depth != 1 {
		t.Errorf("src %+v, lib %+v", rows[src], rows[lib])
	}
	for _, r := range rows {
		if strings.HasPrefix(r.key, "/") {
			t.Errorf("key %q is not from the directory shown", r.key)
		}
	}
	if len(rows) != len(uniqueKeys(rows)) {
		t.Errorf("keys repeat: %q", rowKeys(rows))
	}

	// A listing not loaded yet takes no row for its first 300 ms.
	b.Subdirs[treeRoot+"/src/lib"].Skeleton = false
	delete(b.Subdirs, treeRoot+"/static")
	got = rowNames(browseTreeRows(b))
	if slices.Contains(got, "  (loading)") || slices.Contains(got, " (problem)") {
		t.Errorf("a listing on its way took a row: %q", got)
	}

	// Hiding reaches into folders; the filter only sorts out the top.
	b = treeBrowse(now)
	b.Subdirs[treeRoot+"/src"].Entries[2].Ignored = true
	b.Subdirs[treeRoot+"/src"].Entries[3].Hidden = true
	b.HideIgnored, b.HideHidden, b.Filter = true, true, "s"
	got = rowNames(browseTreeRows(b))
	for _, gone := range []string{".svelte-kit", "node_modules", " app.css", " app.html", "README.md"} {
		if slices.Contains(got, gone) {
			t.Errorf("%q still listed: %q", gone, got)
		}
	}
	if !slices.Contains(got, " routes") || !slices.Contains(got, "   +page.server.ts") {
		t.Errorf("a filter narrowed what lies in a folder: %q", got)
	}
}

func uniqueKeys(rows []browseRow) map[string]bool {
	keys := map[string]bool{}
	for _, r := range rows {
		keys[r.key] = true
	}
	return keys
}

func rowKeys(rows []browseRow) []string {
	var keys []string
	for _, r := range rows {
		keys = append(keys, r.key)
	}
	return keys
}

// TestBrowseTreeClick checks that a click opens a file, by its whole path,
// opens and closes a folder in place, and that a folder of more than listed
// goes to it. A list's columns are left out.
func TestBrowseTreeClick(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := treeRun(t, treeBrowse(time.Now()), &got)
	b := m.Right.Tabs[0].Browse
	if tt.HasText(tx.BrowseColName()) || tt.HasText(tx.BrowseColSize()) {
		t.Errorf("the tree has a list's columns: %q", tt.Texts())
	}
	click := func(name string, kind ActionKind, want string) {
		t.Helper()
		got = nil
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a := lastAction(t, got); a.Kind != kind || a.Path != want || a.Tab != browseTab {
			t.Errorf("%s: %+v, want %d %s", name, a, kind, want)
		}
	}
	click("+layout.svelte", DoBrowseOpen, treeRoot+"/src/routes/+layout.svelte")
	click("package.json", DoBrowseOpen, treeRoot+"/package.json")
	click("node_modules", DoBrowseExpand, treeRoot+"/node_modules")
	if b.TreeCursor != treeRoot+"/node_modules" {
		t.Errorf("cursor %q", b.TreeCursor)
	}
	tt.Frame()
	click(tx.BrowseTreeMore(2408), DoBrowseGo, treeRoot+"/src/routes/search")
	click("routes", DoBrowseCollapse, treeRoot+"/src/routes")
	tt.Frame()
	if tt.HasText("+layout.svelte") {
		t.Errorf("a closed folder shows what lies in it: %q", tt.Texts())
	}
}

// TestBrowseTreeKeys checks the keyboard on the tree: the arrows move the
// cursor over the entries, not what stands for a listing; → opens a folder and
// goes into it, ← comes back out and closes it; Enter acts on the row, and
// Backspace goes up a level.
func TestBrowseTreeKeys(t *testing.T) {
	var got []Action
	b := treeBrowse(time.Now())
	tt, _ := treeRun(t, b, &got)
	if err := tt.Click("lib"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	key := func(k ui.Key, want string) {
		t.Helper()
		tt.Key(0, k)
		tt.Frame()
		tt.Frame()
		if b.TreeCursor != want {
			t.Errorf("key %v: cursor %q, want %q", k, b.TreeCursor, want)
		}
	}
	if !tt.Focused("lib") {
		t.Fatal("the row clicked did not take the focus")
	}
	if b.Expanded[treeRoot+"/src/lib"] {
		t.Fatal("the click on an open folder left it open")
	}
	// → opens it; the cursor stays. It is empty once listed.
	key(ui.KeyRight, treeRoot+"/src/lib")
	if !b.Expanded[treeRoot+"/src/lib"] {
		t.Error("→ did not open the folder")
	}
	// ↓ passes over the row standing for its listing.
	key(ui.KeyDown, treeRoot+"/src/routes")
	if !tt.Focused("routes") {
		t.Error("the focus did not follow the cursor")
	}
	// → goes into a folder open, ← back out.
	key(ui.KeyRight, treeRoot+"/src/routes/search")
	key(ui.KeyLeft, treeRoot+"/src/routes/search")
	if b.Expanded[treeRoot+"/src/routes/search"] {
		t.Error("← did not close the folder")
	}
	key(ui.KeyLeft, treeRoot+"/src/routes")
	key(ui.KeyUp, treeRoot+"/src/lib")
	// Enter opens and closes a folder, and opens a file.
	got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseCollapse || a.Path != treeRoot+"/src/lib" {
		t.Errorf("Enter on a folder: %+v", a)
	}
	key(ui.KeyHome, treeRoot+"/.svelte-kit")
	key(ui.KeyEnd, treeRoot+"/vite.config.ts")
	got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseOpen || a.Path != treeRoot+"/vite.config.ts" {
		t.Errorf("Enter on a file: %+v", a)
	}
	got = nil
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseGo || a.Path != "/home/dev" {
		t.Errorf("Backspace: %+v", a)
	}
}

// TestBrowseTreeCursorFollowsItsFolder moves the cursor to the folder closing
// around it, and keeps the focus there.
func TestBrowseTreeCursorFollowsItsFolder(t *testing.T) {
	var got []Action
	b := treeBrowse(time.Now())
	tt, _ := treeRun(t, b, &got)
	if err := tt.Click("+layout.svelte"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("+layout.svelte") {
		t.Fatal("the row clicked did not take the focus")
	}
	delete(b.Expanded, treeRoot+"/src/routes")
	tt.Frame()
	tt.Frame()
	if b.TreeCursor != treeRoot+"/src/routes" || !tt.Focused("routes") {
		t.Errorf("cursor %q, focused %v", b.TreeCursor, tt.Focused("routes"))
	}
}

// TestBrowseTreeReveal chooses the path the app wants once its row shows,
// waiting for the listings on the way, showing it even hidden or filtered out,
// and giving up on a path gone.
func TestBrowseTreeReveal(t *testing.T) {
	var got []Action
	b := treeBrowse(time.Now())
	b.Expanded[treeRoot+"/src/lib"] = true
	b.TreeSelect = treeRoot + "/src/lib/secret.ts"
	b.HideHidden, b.Filter = true, "s"
	tt, _ := treeRun(t, b, &got)
	if b.TreeSelect == "" || b.TreeCursor != "" {
		t.Fatalf("chose before the listing came: select %q, cursor %q", b.TreeSelect, b.TreeCursor)
	}
	b.Subdirs[treeRoot+"/src/lib"] = &BrowseDir{State: BrowseLoaded, Total: 1, Entries: []Entry{{Name: "secret.ts", Hidden: true}}}
	tt.Frame()
	tt.Frame()
	if b.TreeSelect != "" || b.TreeCursor != treeRoot+"/src/lib/secret.ts" || b.HideHidden {
		t.Errorf("select %q, cursor %q, hide hidden %v", b.TreeSelect, b.TreeCursor, b.HideHidden)
	}
	if !tt.HasText("secret.ts") {
		t.Errorf("the row chosen does not show: %q", tt.Texts())
	}

	// A filter that would hide it at the top gives way.
	b.TreeSelect, b.Filter = treeRoot+"/README.md", "zzz"
	tt.Frame()
	tt.Frame()
	if b.TreeSelect != "" || b.Filter != "" || b.TreeCursor != treeRoot+"/README.md" {
		t.Errorf("filtered out: select %q, filter %q, cursor %q", b.TreeSelect, b.Filter, b.TreeCursor)
	}

	// Gone, or nowhere under the directory shown.
	for _, p := range []string{treeRoot + "/gone.ts", treeRoot + "/src/gone/a.ts", "/etc/passwd", treeRoot} {
		b.TreeSelect = p
		tt.Frame()
		if b.TreeSelect != "" {
			t.Errorf("%s still wanted", p)
		}
	}
	// A folder that could not be listed has nothing to show.
	b.TreeSelect = treeRoot + "/static/logo.png"
	tt.Frame()
	if b.TreeSelect != "" {
		t.Errorf("unreadable folder: still wanted")
	}
}

// TestBrowseTreeMenu checks a row's menu: a folder opens and closes in place
// and goes alone; a nested file's items act on its whole path, not one
// directly under the directory shown.
func TestBrowseTreeMenu(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := treeBrowse(time.Now())
	b.Git = nil
	tt, _ := treeRun(t, b, &got)
	choose := func(name, item string, kind ActionKind, want string) {
		t.Helper()
		got = nil
		if err := tt.RightClick(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(item); err != nil {
			t.Fatalf("%s: %v in %q", item, err, tt.Texts())
		}
		tt.Frame()
		if a := lastAction(t, got); a.Kind != kind || a.Path != want || a.Tab != browseTab {
			t.Errorf("%s on %s: %+v", item, name, a)
		}
	}
	search := treeRoot + "/src/routes/search"
	choose("search", tx.MenuCollapse(), DoBrowseCollapse, search)
	tt.Frame()
	choose("search", tx.MenuExpand(), DoBrowseExpand, search)
	tt.Frame()
	choose("search", tx.MenuOpenAsRoot(), DoBrowseGo, search)
	// A folder of the tree can be made a project, as one of the list.
	got = nil
	if err := tt.RightClick("search"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.MenuAddProject()); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoAddProject, Dir: search}) {
		t.Errorf("Create project here: %+v", a)
	}
	choose("search.test.ts", tx.OpenInRight(), DoBrowseOpen, search+"/search.test.ts")
	choose("search.test.ts", tx.MenuShowChanges(), DoBrowseChanges, search+"/search.test.ts")
	choose("search.test.ts", tx.MenuDownload(), DoDownload, search+"/search.test.ts")
	if err := tt.RightClick("search.test.ts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.MenuCopyRelPath()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s := tt.Clipboard(); s != "src/routes/search/search.test.ts" {
		t.Errorf("relative path %q", s)
	}
}

// TestBrowseTreeToggle checks the header's button, which is the setting: the
// same directory shows as a list and back, and Collapse all is offered while
// a folder shows open, in the tree alone.
func TestBrowseTreeToggle(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := treeRun(t, treeBrowse(time.Now()), &got)
	b := m.Right.Tabs[0].Browse
	if err := tt.Click(tx.BrowseMore()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.BrowseCollapseAll()); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseCollapseAll || a.Tab != browseTab {
		t.Errorf("Collapse all: %+v", a)
	}
	tt.Frame()
	if tt.HasText("+layout.svelte") {
		t.Errorf("folders still open: %q", tt.Texts())
	}
	if err := tt.Click(tx.BrowseMore()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(tx.BrowseCollapseAll()) {
		t.Error("Collapse all offered with nothing open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if err := tt.Click(tx.PreviewTree()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Settings.BrowseTree || !tt.HasText(tx.BrowseColSize()) {
		t.Errorf("after the button: tree %v, %q", m.Settings.BrowseTree, tt.Texts())
	}
	// In a list, a click on a folder goes there; nothing opens in place.
	got = nil
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseOpen || len(b.Expanded) != 0 {
		t.Errorf("list: %+v, open %v", a, b.Expanded)
	}
	if err := tt.Click(tx.PreviewTree()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Settings.BrowseTree || tt.HasText(tx.BrowseColSize()) {
		t.Errorf("back: tree %v, %q", m.Settings.BrowseTree, tt.Texts())
	}
}

// TestBrowseTreeUntrusted makes names from the server safe in a row, as the
// list does, and in the row's key still keeps them apart.
func TestBrowseTreeUntrusted(t *testing.T) {
	var got []Action
	b := rootBrowse(time.Now())
	b.Git = nil
	bad := "a‮b\nc.go"
	b.Entries = []Entry{{Name: "dir", Dir: true}}
	b.Expanded = map[string]bool{treeRoot + "/dir": true}
	b.Subdirs = map[string]*BrowseDir{treeRoot + "/dir": {State: BrowseLoaded, Total: 1, Entries: []Entry{{Name: bad}}}}
	tt, _ := treeRun(t, b, &got)
	for _, s := range tt.Texts() {
		if strings.ContainsAny(s, "‮\n") {
			t.Errorf("shown raw: %q", s)
		}
	}
}
