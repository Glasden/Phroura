package view

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// browseTab is the file browser's tab in the fixtures.
const browseTab = "browse-atlas"

// atlasGit is atlas-web's working tree, as in the mockup: five changes, the
// latest a minute ago.
func atlasGit(now time.Time) *BrowseGit {
	return &BrowseGit{Changes: 5, Last: now.Add(-time.Minute), Modified: 3, Added: 1, Untracked: 1}
}

// rootBrowse is atlas-web's directory: folders first, hidden ones, a
// changed file and folders with changes inside.
func rootBrowse(now time.Time) *Browse {
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	days := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	return &Browse{Root: "/home/dev/atlas-web", Home: "/home/dev", Dir: "/home/dev/atlas-web", State: BrowseLoaded,
		Git: atlasGit(now), Total: 12, Entries: []Entry{
			{Name: ".svelte-kit", Dir: true, Hidden: true, Ignored: true, Time: ago(3 * time.Hour)},
			{Name: "node_modules", Dir: true, Ignored: true, Time: days(1)},
			{Name: "src", Dir: true, Changed: true, Time: ago(time.Minute)},
			{Name: "static", Dir: true, Time: days(10)},
			{Name: "tests", Dir: true, Time: days(3)},
			{Name: ".env.example", Hidden: true, Size: 312, Time: days(10)},
			{Name: ".gitignore", Hidden: true, Size: 128, Time: days(10)},
			{Name: "package.json", Git: 'M', Size: 1946, Time: ago(3 * time.Minute)},
			{Name: "README.md", Size: 2458, Time: days(3)},
			{Name: "svelte.config.js", Size: 412, Time: days(10)},
			{Name: "tsconfig.json", Size: 640, Time: days(10)},
			{Name: "vite.config.ts", Size: 284, Time: days(10)},
		}}
}

// searchBrowse is src/routes/search, where the agent is working.
func searchBrowse(now time.Time) *Browse {
	return &Browse{Root: "/home/dev/atlas-web", Home: "/home/dev", Dir: "/home/dev/atlas-web/src/routes/search",
		State: BrowseLoaded, Git: atlasGit(now), Total: 4, Entries: []Entry{
			{Name: "+page.server.ts", Size: 1126, Time: now.AddDate(0, 0, -1)},
			{Name: "+page.svelte", Git: 'M', Size: 2048, Time: now.Add(-2 * time.Minute)},
			{Name: "search.test.ts", Git: '?', Size: 1638, Time: now.Add(-time.Minute)},
			{Name: "tag-filter.png", Size: 86016, Time: now.Add(-20 * time.Second)},
		}}
}

// searchWorktree is another worktree of atlas-web, with changes.
func searchWorktree() *DiffWorktree {
	return &DiffWorktree{Path: "/home/dev/atlas-web-search", Branch: "feat/search", Changes: 3}
}

// manyBrowse is node_modules: more entries than the app lists, filtered.
func manyBrowse(now time.Time, filter string) *Browse {
	names := []string{"@sveltejs", "@types", "acorn", "esbuild", "kleur", "magic-string", "svelte", "svelte-check",
		"svelte-hmr", "svelte-preprocess", "svelte2tsx", "typescript", "vite", "vite-plugin-svelte", "vitest"}
	for i := len(names); len(names) < 2000; i++ {
		names = append(names, fmt.Sprintf("pkg-%04d", i))
	}
	slices.Sort(names)
	b := &Browse{Root: "/home/dev/atlas-web", Home: "/home/dev", Dir: "/home/dev/atlas-web/node_modules",
		State: BrowseLoaded, Total: 2412, Filter: filter}
	for _, n := range names {
		b.Entries = append(b.Entries, Entry{Name: n, Dir: true, Time: now.AddDate(0, 0, -1)})
	}
	return b
}

// stateBrowse is a directory the browser shows st for.
func stateBrowse(dir string, st BrowseState, failure string) *Browse {
	return &Browse{Root: "/home/dev/atlas-web", Home: "/home/dev", Dir: dir, State: st, Failure: failure}
}

// browseModel is the main window with b's tab chosen in the right island.
func browseModel(t testing.TB, l lang, now time.Time, b *Browse) *Model {
	m := mainModel(t, l, now, false)
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: browseTab, Kind: TabBrowse, Title: path.Base(b.Dir), Browse: b})
	m.Right.Chosen = len(m.Right.Tabs) - 1
	return m
}

// browseSheet lays the browsers of the model's TabBrowse tabs side by
// side, each in an island of its own, for a sheet of their states.
func browseSheet(c *ui.Context, t *theme.Tokens, m *Model) {
	ui.Row(c).Fill().Background(t.Color.Base).Padding(theme.Space(4)).Gap(theme.Space(4)).AlignItems(ui.Stretch).Children(func() {
		for _, tb := range m.Right.Tabs {
			if tb.Browse == nil {
				continue
			}
			isl := t.Elevation.Island.Apply(ui.Column(c.Key(tb.ID)).Grow(1).Basis(0).Shrink(1).MinWidth(0).
				Background(t.Color.Raised).Radius(t.Radius.Lg)).Clip()
			isl.Children(func() { browseView(c, t, m, tb.ID, tb.Browse) })
		}
	})
}

// sheetModel is a model whose right island holds a browser tab for each of
// bs, for browseSheet.
func sheetModel(t testing.TB, l lang, now time.Time, bs ...*Browse) *Model {
	m := mainModel(t, l, now, false)
	m.Right.Tabs = nil
	for i, b := range bs {
		m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: fmt.Sprintf("browse-%d", i), Kind: TabBrowse, Title: path.Base(b.Dir), Browse: b})
	}
	return m
}

// pickerModel is the main window with the folder picker in ~/work.
func pickerModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	m.forms.form = newForm{dir: "/home/dev/atlas-web"}
	m.forms.pick = dirPick{open: true, from: newFromTabBar}
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev/work", State: BrowseLoaded,
		Dirs: []string{"billing-svc", "landing-2026", "scratch"}}
	return m
}

var browseScreens = []screen{
	{name: "browse-window", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			b := searchBrowse(now)
			b.Select = "+page.svelte"
			return browseModel(t, l, now, b)
		},
		want: func(tx locales.Messages) []string {
			return []string{"atlas-web", "search", "+page.svelte", tx.BrowseGit(5), tx.BrowseShowChanges(), tx.BrowseSort()}
		}},
	{name: "browse-root", w: 560, h: 640,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return sheetModel(t, l, now, rootBrowse(now))
		},
		draw: browseSheet,
		want: func(tx locales.Messages) []string {
			return []string{"package.json", ".gitignore", tx.BrowseFooter(12, 5), tx.BrowseColName()}
		}},
	{name: "browse-tree", w: 560, h: 760,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return treeSheet(t, l, now, treeBrowse(now))
		},
		draw: browseSheet,
		want: func(tx locales.Messages) []string {
			return []string{"+layout.svelte", "search.test.ts", tx.BrowseEmpty(), tx.BrowseNoPermission(), tx.BrowseTreeMore(2408)}
		}},
	// The writes (ADR-0059): a new file's name refused in the list while a
	// removal runs, and a rename in the tree over one that left entries.
	{name: "browse-write", w: 1120, h: 640,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			list, tree := rootBrowse(now), treeBrowse(now)
			list.Edit = &BrowseEdit{Kind: BrowseNewFile, Dir: list.Dir, Name: "package.json", Problem: BrowseExists}
			list.Op = &BrowseOp{Kind: BrowseOpRemove, State: BrowseOpRunning, Name: "node_modules", Count: 1, Started: now.Add(-3 * time.Second), Entries: 18240}
			tree.Edit = &BrowseEdit{Kind: BrowseRename, Dir: tree.Dir + "/src/routes", Old: "+layout.svelte", Name: "+layout.svelte"}
			tree.Op = &BrowseOp{Kind: BrowseOpRemove, State: BrowseOpFailed, Count: 3, Entries: 212, Failed: 2, FailedWhy: BrowseFailPermission,
				Failures: []string{"static/uploads/cache", "static/uploads/.lock"}}
			m := sheetModel(t, l, now, list, tree)
			m.Right.Tabs[1].ID = "browse-as-tree"
			return m
		},
		draw: func(c *ui.Context, tok *theme.Tokens, m *Model) {
			// The second as a tree, the first as a list.
			ui.Row(c).Fill().Background(tok.Color.Base).Padding(theme.Space(4)).Gap(theme.Space(4)).AlignItems(ui.Stretch).Children(func() {
				for i, tb := range m.Right.Tabs {
					isl := tok.Elevation.Island.Apply(ui.Column(c.Key(tb.ID)).Grow(1).Basis(0).Shrink(1).MinWidth(0).
						Background(tok.Color.Raised).Radius(tok.Radius.Lg)).Clip()
					isl.Children(func() {
						m.Settings.BrowseTree = i == 1
						browseView(c, tok, m, tb.ID, tb.Browse)
					})
				}
			})
			m.Settings.BrowseTree = false
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowseProblemExists(), tx.BrowseOpRemoving("node_modules"), tx.BrowseOpStop(), tx.BrowseOpRemoveFailedMany(3)}
		}},
	// Several selected (ADR-0059): the bar under the list, and in the tree
	// an upload on its way.
	{name: "browse-selection", w: 1120, h: 640,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			list, tree := rootBrowse(now), treeBrowse(now)
			list.Picked = map[string]bool{list.Dir + "/static": true, list.Dir + "/tests": true, list.Dir + "/README.md": true}
			tree.Op = &BrowseOp{Kind: BrowseOpUpload, State: BrowseOpRunning, Count: 3, Started: now.Add(-2 * time.Second), Bytes: 5 << 20, Total: 18 << 20}
			m := sheetModel(t, l, now, list, tree)
			m.Right.Tabs[1].ID = "browse-as-tree"
			return m
		},
		draw: func(c *ui.Context, tok *theme.Tokens, m *Model) {
			ui.Row(c).Fill().Background(tok.Color.Base).Padding(theme.Space(4)).Gap(theme.Space(4)).AlignItems(ui.Stretch).Children(func() {
				for i, tb := range m.Right.Tabs {
					isl := tok.Elevation.Island.Apply(ui.Column(c.Key(tb.ID)).Grow(1).Basis(0).Shrink(1).MinWidth(0).
						Background(tok.Color.Raised).Radius(tok.Radius.Lg)).Clip()
					isl.Children(func() {
						m.Settings.BrowseTree = i == 1
						browseView(c, tok, m, tb.ID, tb.Browse)
					})
				}
			})
			m.Settings.BrowseTree = false
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowsePicked(3), tx.BrowseMoveTo(), tx.BrowseCopyTo(), tx.BrowseOpUploadingMany(3)}
		}},
	// Where the selected go: the folder picker, saying what it is for.
	{name: "browse-move-dest", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			b := rootBrowse(now)
			b.Picked = map[string]bool{b.Dir + "/static": true, b.Dir + "/README.md": true}
			m := browseModel(t, l, now, b)
			m.forms.pick = dirPick{open: true, dest: &pickDest{tab: browseTab, items: []BrowseItem{
				{Path: b.Dir + "/static", Kind: BrowseItemDir}, {Path: b.Dir + "/README.md", Kind: BrowseItemFile}}}}
			m.Picker = &DirPicker{Home: "/home/dev", Dir: b.Dir + "/src", State: BrowseLoaded, Dirs: []string{"lib", "routes"}}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowseMoveTitle(2), tx.BrowseMoveHere(), "routes"}
		}},
	{name: "browse-remove", w: 760, h: 640,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			b := rootBrowse(now)
			b.Remove = &BrowseRemove{Open: true, Inside: 412, Counted: true,
				Items: []BrowseItem{{Path: b.Dir + "/node_modules", Kind: BrowseItemDir}}}
			return sheetModel(t, l, now, b)
		},
		draw: browseSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowseRemoveTitleOne("node_modules"), tx.BrowseRemove(), tx.DialogCancel()}
		}},
	{name: "browse-permissions", w: 760, h: 640,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			b := rootBrowse(now)
			b.perm.ask(b.Dir+"/static", Entry{Name: "static", Dir: true, Perm: 0o755})
			return sheetModel(t, l, now, b)
		},
		draw: browseSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowsePermTitle("static"), tx.BrowsePermOwner(), tx.BrowsePermApply(), tx.BrowsePermDirNote()}
		}},
	{name: "browse-tree-window", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := browseModel(t, l, now, treeBrowse(now))
			m.Settings.BrowseTree = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{"atlas-web", "+page.svelte", tx.BrowseGit(5)}
		}},
	{name: "browse-worktree", w: 1120, h: 480,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			clean, changed := rootBrowse(now), rootBrowse(now)
			clean.Git = &BrowseGit{}
			clean.OtherWorktree, changed.OtherWorktree = searchWorktree(), searchWorktree()
			return sheetModel(t, l, now, clean, changed)
		},
		draw: browseSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowseOtherWorktree(), "· feat/search", tx.DiffWorktreeChanges(3), tx.BrowseOtherWorktreeGo(), tx.BrowseGit(5), tx.BrowseShowChanges()}
		}},
	{name: "browse-toomany", w: 560, h: 640,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return sheetModel(t, l, now, manyBrowse(now, "svelte"))
		},
		draw: browseSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowseTooMany(2412, 2000), "svelte-check", "vite-plugin-svelte"}
		}},
	{name: "browse-noperm", w: 560, h: 480,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			return sheetModel(t, l, now, stateBrowse("/home/dev/atlas-web/deploy/keys", BrowseNoPermission, ""))
		},
		draw: browseSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowseNoPermission(), tx.BrowseBackTo("atlas-web"), "~/atlas-web/deploy/keys"}
		}},
	{name: "browse-states", w: 1440, h: 420,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			loading := stateBrowse("/home/dev/atlas-web/src", BrowseLoading, "")
			loading.Skeleton = true
			empty := stateBrowse("/home/dev/atlas-web/static/fonts", BrowseLoaded, "")
			return sheetModel(t, l, now, loading, empty,
				stateBrowse("/home/dev/atlas-web", BrowseNoSFTP, "subsystem request failed on channel 2"),
				stateBrowse("/home/dev/atlas-web/src/lib", BrowseFailed, "read /home/dev/atlas-web/src/lib: connection lost"))
		},
		draw: browseSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.FileLoading(), tx.BrowseEmpty(), tx.FileNoSFTP(), tx.ConnDetails(), tx.BrowseFailed(), tx.FileRetry()}
		}},
	{name: "browse-picker", w: 1440, h: 900,
		model: pickerModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.PickerTitle(), "home", "dev", "work", "billing-svc", tx.PickerHere(), tx.DialogCancel()}
		}},
	{name: "browse-picked", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.forms.newOpen[newFromTabBar] = true
			m.forms.form = newForm{dir: "/home/dev/work/landing-2026", picked: "/home/dev/work/landing-2026"}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.NewSessionOtherDir(), "landing-2026", "/home/dev/work/landing-2026"}
		}},
}

// TestBrowseScreens draws the file browser's screens, then those that need
// the pointer or the keyboard: an entry's menu, and the group header's
// Browse files as the pointer and the focus come to it. With PHROURA_SHOTS
// set they are written there.
func TestBrowseScreens(t *testing.T) {
	runScreens(t, browseScreens)
	for _, env := range uitest.Envs {
		tx := locales.In(env.Locale)
		t.Run("browse-menu/"+env.String(), func(t *testing.T) {
			var m *Model
			tt := uitest.New(t, env, 560, 640, func(c *ui.Context, tok *theme.Tokens) {
				if m == nil {
					m = sheetModel(t, lang(env.Locale), c.Now(), searchBrowse(c.Now()))
				}
				browseSheet(c, tok, m)
			})
			if err := tt.RightClick("search.test.ts"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(tx.MenuShowChanges()) || !tt.HasText(tx.MenuDownload()) {
				t.Errorf("no menu: %q", tt.Texts())
			}
			if r, ok := tt.Find(tx.MenuInsertPath()); ok {
				tt.Move(r.X+r.W/2, r.Y+r.H/2)
				tt.Frame()
			}
			uitest.Save(t, tt, "browse-menu-"+env.String())
		})
		t.Run("browse-sidebar/"+env.String(), func(t *testing.T) {
			var m *Model
			tt := uitest.New(t, env, 1440, 900, func(c *ui.Context, tok *theme.Tokens) {
				if m == nil {
					m = mainModel(t, lang(env.Locale), c.Now(), false)
				}
				Window(c, m)
			})
			// The pointer on the header, over Browse files once it shows.
			r, ok := tt.Find("atlas-web")
			if !ok {
				t.Fatal("no atlas-web header")
			}
			tt.Move(r.X+r.W/2, r.Y+r.H/2)
			tt.Frame()
			label := tx.OpenBrowseProject("atlas-web")
			if r, ok := tt.Find(label); ok && r.W > 0 {
				tt.Move(r.X+r.W/2, r.Y+r.H/2)
				tt.Frame()
			} else {
				t.Errorf("no %q", label)
			}
			uitest.Save(t, tt, "browse-sidebar-"+env.String())
		})
	}
}

// treeBrowse is atlas-web as a tree: src open, with routes open under it and
// lib loading; tests open and empty; static open and unreadable; and a folder
// of more entries than listed.
func treeBrowse(now time.Time) *Browse {
	root := "/home/dev/atlas-web"
	b := rootBrowse(now)
	b.Expanded = map[string]bool{root + "/src": true, root + "/src/routes": true, root + "/src/lib": true,
		root + "/src/routes/search": true, root + "/tests": true, root + "/static": true}
	b.Subdirs = map[string]*BrowseDir{
		root + "/src": {State: BrowseLoaded, Total: 4, Entries: []Entry{
			{Name: "lib", Dir: true, Changed: true, Time: now.Add(-time.Minute)},
			{Name: "routes", Dir: true, Changed: true, Time: now.Add(-time.Minute)},
			{Name: "app.css", Size: 812, Time: now.AddDate(0, 0, -3)},
			{Name: "app.html", Size: 368, Time: now.AddDate(0, 0, -3)},
		}},
		root + "/src/lib": {State: BrowseLoading, Skeleton: true},
		root + "/src/routes": {State: BrowseLoaded, Total: 2, Entries: []Entry{
			{Name: "search", Dir: true, Changed: true, Time: now.Add(-time.Minute)},
			{Name: "+layout.svelte", Size: 620, Time: now.AddDate(0, 0, -1)},
		}},
		root + "/src/routes/search": {State: BrowseLoaded, Total: 2412, Entries: searchBrowse(now).Entries},
		root + "/tests":             {State: BrowseLoaded},
		root + "/static":            {State: BrowseNoPermission},
	}
	return b
}

// treeSheet is a model drawing bs as trees, for browseSheet.
func treeSheet(t testing.TB, l lang, now time.Time, bs ...*Browse) *Model {
	m := sheetModel(t, l, now, bs...)
	m.Settings.BrowseTree = true
	return m
}

// browseRun draws b alone in an island, in English, sending the actions
// into got.
func browseRun(t *testing.T, b *Browse, got *[]Action) (*ui.Tester, *Model) {
	t.Helper()
	var m *Model
	tt := uitest.New(t, en, 560, 640, func(c *ui.Context, tok *theme.Tokens) {
		if m == nil {
			m = sheetModel(t, "en", c.Now(), b)
			m.Right.Tabs[0].ID = browseTab
			m.Do = func(a Action) { *got = append(*got, a) }
		}
		browseSheet(c, tok, m)
	})
	tt.Frame()
	return tt, m
}

// lastAction returns the last action sent, failing the test without one.
func lastAction(t *testing.T, got []Action) Action {
	t.Helper()
	if len(got) == 0 {
		t.Fatal("no action")
	}
	return got[len(got)-1]
}

// TestBrowseOpen checks that a click on an entry opens it, by its path on
// the server: a file and a folder alike, the tab's ID with it.
func TestBrowseOpen(t *testing.T) {
	var got []Action
	now := time.Now()
	tt, _ := browseRun(t, rootBrowse(now), &got)
	for name, want := range map[string]string{
		"package.json": "/home/dev/atlas-web/package.json",
		"src":          "/home/dev/atlas-web/src",
		".gitignore":   "/home/dev/atlas-web/.gitignore",
	} {
		got = nil
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a := lastAction(t, got); a.Kind != DoBrowseOpen || a.Path != want || a.Tab != browseTab {
			t.Errorf("%s: %+v, want open %s", name, a, want)
		}
	}
}

// TestBrowseKeys checks the keyboard on the list: the arrows move the
// cursor, from the row clicked, Enter opens its entry, Backspace goes up
// a level.
func TestBrowseKeys(t *testing.T) {
	var got []Action
	tt, m := browseRun(t, searchBrowse(time.Now()), &got)
	b := m.Right.Tabs[0].Browse
	if err := tt.Click("+page.server.ts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("+page.server.ts") {
		t.Fatal("the row clicked did not take the focus")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if b.Cursor != 2 || !tt.Focused("search.test.ts") {
		t.Errorf("cursor %d, focused %v; want 2 on search.test.ts", b.Cursor, tt.Focused("search.test.ts"))
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseOpen || a.Path != "/home/dev/atlas-web/src/routes/search/+page.svelte" {
		t.Errorf("Enter: %+v", a)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	if b.Cursor != 3 {
		t.Errorf("End: cursor %d", b.Cursor)
	}
	got = nil
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseGo || a.Path != "/home/dev/atlas-web/src/routes" || a.Tab != browseTab {
		t.Errorf("Backspace: %+v", a)
	}
	// Another directory: the cursor starts over, the focus on its rows.
	b.Dir, b.Entries = "/home/dev/atlas-web/src/routes", []Entry{{Name: "docs", Dir: true}, {Name: "search", Dir: true}}
	tt.Frame()
	tt.Frame()
	if b.Cursor != 0 || !tt.Focused("docs") {
		t.Errorf("new directory: cursor %d, focused %v", b.Cursor, tt.Focused("docs"))
	}
}

// TestBrowseGitBanner shows the working tree's banner only with changes to
// tell of (§9.11.5), and it comes and goes as they do.
func TestBrowseGitBanner(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := searchBrowse(time.Now())
	b.Git = &BrowseGit{}
	tt, _ := browseRun(t, b, &got)
	tt.Frame()
	if tt.HasText(tx.BrowseGit(0)) || tt.HasText(tx.BrowseShowChanges()) {
		t.Fatalf("a banner over a clean tree: %q", tt.Texts())
	}
	uitest.Save(t, tt, "browse-clean")
	b.Git = &BrowseGit{Changes: 1, Modified: 1}
	tt.Frame()
	if !tt.HasText(tx.BrowseGit(1)) || !tt.HasText(tx.BrowseShowChanges()) {
		t.Fatalf("no banner with a change: %q", tt.Texts())
	}
	b.Git = &BrowseGit{}
	tt.Frame()
	if tt.HasText(tx.BrowseShowChanges()) {
		t.Fatalf("the banner stayed as the tree came clean: %q", tt.Texts())
	}
}

// TestBrowseOtherWorktreeBanner tells of another worktree's changes, over a
// clean tree and under the banner of a changed one, and goes there.
func TestBrowseOtherWorktreeBanner(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := searchBrowse(time.Now())
	b.Git = &BrowseGit{}
	tt, _ := browseRun(t, b, &got)
	if tt.HasText(tx.BrowseOtherWorktree()) {
		t.Fatalf("a banner with no other worktree: %q", tt.Texts())
	}
	b.OtherWorktree = searchWorktree()
	tt.Frame()
	for _, s := range []string{tx.BrowseOtherWorktree(), "· feat/search", tx.DiffWorktreeChanges(3)} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText(tx.BrowseShowChanges()) {
		t.Errorf("the clean tree's banner: %q", tt.Texts())
	}
	if err := tt.Click(tx.BrowseOtherWorktreeGo()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseGo || a.Path != "/home/dev/atlas-web-search" || a.Tab != browseTab {
		t.Errorf("go there: %+v", a)
	}
	b.Git = &BrowseGit{Changes: 1, Modified: 1}
	tt.Frame()
	if !tt.HasText(tx.BrowseShowChanges()) || !tt.HasText(tx.BrowseOtherWorktree()) {
		t.Errorf("not both banners: %q", tt.Texts())
	}
	// HEAD detached, it goes by its commit.
	b.OtherWorktree = &DiffWorktree{Path: "/home/dev/atlas-web-old", Head: "c3d4e5f0123", Changes: 1}
	tt.Frame()
	if !tt.HasText("· c3d4e5f") {
		t.Errorf("no commit in %q", tt.Texts())
	}
	b.OtherWorktree = nil
	tt.Frame()
	if tt.HasText(tx.BrowseOtherWorktree()) {
		t.Errorf("the banner stayed: %q", tt.Texts())
	}
}

// TestBrowseOtherWorktreeNarrow: the banner fits the narrowest right island,
// however long the branch.
func TestBrowseOtherWorktreeNarrow(t *testing.T) {
	for _, env := range uitest.Envs {
		t.Run(env.String(), func(t *testing.T) {
			var m *Model
			b := rootBrowse(time.Now())
			b.OtherWorktree = &DiffWorktree{Path: "/home/dev/atlas-web-" + strings.Repeat("x", 60), Branch: "feature/" + strings.Repeat("long-branch-", 8), Changes: 3}
			var w float32
			tt := uitest.New(t, env, 392, 360, func(c *ui.Context, tok *theme.Tokens) {
				if m == nil {
					m = sheetModel(t, lang(env.Locale), c.Now(), b)
				}
				w = tok.Layout.RightPane.Min + 2*theme.Space(4)
				browseSheet(c, tok, m)
			})
			tt.Frame()
			if w != 392 {
				t.Errorf("the window is for an island of 360, its least is %v wide with the sheet's padding", w)
			}
			if !tt.HasText(locales.In(env.Locale).BrowseOtherWorktreeGo()) {
				t.Errorf("no button in %q", tt.Texts())
			}
			uitest.Save(t, tt, "browse-worktree-narrow-"+env.String())
		})
	}
}

// TestBrowseBannersKeepTheFilter: banners come and go by what the server says,
// over the filter the user is typing in.
func TestBrowseBannersKeepTheFilter(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := manyBrowse(time.Now(), "")
	tt, _ := browseRun(t, b, &got)
	if err := tt.Click(tx.BrowseFilter()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	typed := ""
	for i, change := range []func(){
		func() { b.OtherWorktree = searchWorktree() },
		func() { b.Git = &BrowseGit{Changes: 1, Modified: 1} },
		func() { b.OtherWorktree = nil },
		func() { b.Git = nil },
	} {
		change()
		tt.Frame()
		tt.Frame()
		if !tt.Focused(tx.BrowseFilter()) {
			t.Fatalf("change %d took the focus from the filter", i)
		}
		tt.Type("s")
		tt.Frame()
		typed += "s"
		if b.Filter != typed {
			t.Fatalf("change %d: filter %q, want %q", i, b.Filter, typed)
		}
	}
}

// TestBrowseMenu checks an entry's menu (§9.16): each item's action and
// path, the paths copied, and the items left out for a folder and for a
// name a terminal would run.
func TestBrowseMenu(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	// Without the working tree's banner, whose Show changes the menu's
	// would be taken for.
	b := searchBrowse(time.Now())
	b.Git = nil
	b.Entries = append(b.Entries, Entry{Name: "x\nrm -rf ~", Size: 1})
	tt, _ := browseRun(t, b, &got)
	file := "/home/dev/atlas-web/src/routes/search/search.test.ts"
	choose := func(name, item string) {
		t.Helper()
		if err := tt.RightClick(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(item); err != nil {
			t.Fatalf("%s: %v in %q", item, err, tt.Texts())
		}
		tt.Frame()
	}
	for item, kind := range map[string]ActionKind{
		tx.OpenInRight():     DoBrowseOpen,
		tx.OpenInCenter():    DoBrowseOpen,
		tx.MenuInsertPath():  DoInsertPath,
		tx.MenuShowChanges(): DoBrowseChanges,
		tx.MenuDownload():    DoDownload,
	} {
		got = nil
		choose("search.test.ts", item)
		if a := lastAction(t, got); a.Kind != kind || a.Path != file || a.Tab != browseTab {
			t.Errorf("%s: %+v", item, a)
		}
	}
	// A file says where it opens (ADR-0108 §3).
	for item, where := range map[string]string{tx.OpenInRight(): OpenInRight, tx.OpenInCenter(): OpenInCenter} {
		got = nil
		choose("search.test.ts", item)
		if a := lastAction(t, got); a.Name != where {
			t.Errorf("%s: %+v", item, a)
		}
	}
	choose("search.test.ts", tx.MenuCopyRelPath())
	if s := tt.Clipboard(); s != "src/routes/search/search.test.ts" {
		t.Errorf("relative path %q", s)
	}
	choose("search.test.ts", tx.MenuCopyFullPath())
	if s := tt.Clipboard(); s != file {
		t.Errorf("full path %q", s)
	}
	// An unchanged file has no changes to show.
	if err := tt.RightClick("+page.server.ts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(tx.MenuShowChanges()) || !tt.HasText(tx.MenuInsertPath()) {
		t.Errorf("unchanged file's menu: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// A line break would run what follows it in the terminal.
	if err := tt.RightClick("x rm -rf ~"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(tx.MenuInsertPath()) || !tt.HasText(tx.MenuCopyFullPath()) {
		t.Errorf("a name with a line break can be inserted: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// A folder: no download, nor changes; its relative path from the
	// project.
	got = nil
	root := rootBrowse(time.Now())
	root.Git = nil
	tt2, m2 := browseRun(t, root, &got)
	if err := tt2.RightClick("src"); err != nil {
		t.Fatal(err)
	}
	tt2.Frame()
	if tt2.HasText(tx.MenuDownload()) || tt2.HasText(tx.MenuShowChanges()) || !tt2.HasText(tx.MenuOpen()) {
		t.Errorf("folder's menu: %q", tt2.Texts())
	}
	if err := tt2.Click(tx.MenuCopyRelPath()); err != nil {
		t.Fatal(err)
	}
	tt2.Frame()
	if s := tt2.Clipboard(); s != "src" {
		t.Errorf("folder's relative path %q", s)
	}

	// A folder no project is becomes one, as one chosen in the add-project
	// popover (§9.13); a file does not.
	src := "/home/dev/atlas-web/src"
	menu := func(name string) {
		t.Helper()
		if err := tt2.RightClick(name); err != nil {
			t.Fatal(err)
		}
		tt2.Frame()
	}
	got = nil
	menu("src")
	if err := tt2.Click(tx.MenuAddProject()); err != nil {
		t.Fatalf("%v in %q", err, tt2.Texts())
	}
	tt2.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoAddProject, Dir: src}) || m2.forms.project.reveal != src {
		t.Errorf("Create project here: %+v, reveal %q", a, m2.forms.project.reveal)
	}
	menu("README.md")
	if tt2.HasText(tx.MenuAddProject()) {
		t.Error("a file can be made a project")
	}
	tt2.Key(0, ui.KeyEscape)
	tt2.Frame()
	// Not one that is a project already.
	groups := m2.Groups
	m2.Groups = append(slices.Clone(groups), Group{Project: "src", Dir: src})
	menu("src")
	if tt2.HasText(tx.MenuAddProject()) {
		t.Error("a project can be made a project again")
	}
	tt2.Key(0, ui.KeyEscape)
	tt2.Frame()
	// Nor past the most projects there may be.
	m2.Groups = nil
	for i := range MaxProjects {
		m2.Groups = append(m2.Groups, Group{Project: fmt.Sprint(i), Dir: fmt.Sprintf("/p/%d", i)})
	}
	got = nil
	menu("src")
	if !tt2.HasText(tx.MenuAddProject()) {
		t.Fatalf("full: no item in %q", tt2.Texts())
	}
	_ = tt2.Click(tx.MenuAddProject())
	tt2.Frame()
	for _, a := range got {
		if a.Kind == DoAddProject {
			t.Errorf("added past the most projects: %+v", a)
		}
	}
	m2.Groups = groups
}

// TestBrowseFilter checks a directory with more entries than listed: the
// banner, and the filter narrowing them by name in the view.
func TestBrowseFilter(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := browseRun(t, manyBrowse(time.Now(), ""), &got)
	b := m.Right.Tabs[0].Browse
	if !tt.HasText(tx.BrowseTooMany(2412, 2000)) {
		t.Fatalf("no banner: %q", tt.Texts())
	}
	if err := tt.Click(tx.BrowseFilter()); err != nil {
		t.Fatal(err)
	}
	tt.Type("SVELTE-")
	tt.Frame()
	if b.Filter != "SVELTE-" || !tt.HasText("svelte-check") || tt.HasText("vite-plugin-svelte") || tt.HasText("acorn") {
		t.Errorf("filter %q: %q", b.Filter, tt.Texts())
	}
	if !tt.HasText(tx.BrowseFooter(3, 3)) {
		t.Errorf("footer: %q", tt.Texts())
	}
	// The arrows move the cursor from the field, and Enter opens its entry.
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseOpen || a.Path != "/home/dev/atlas-web/node_modules/svelte-hmr" {
		t.Errorf("Enter in the filter: %+v", a)
	}
	tt.Type("zzz")
	tt.Frame()
	if tt.HasText("svelte-check") || tt.HasText(tx.BrowseEmpty()) {
		t.Errorf("no match: %q", tt.Texts())
	}
}

// TestBrowseSelect checks the app's choice of an entry: the cursor moves
// to it, a hidden one shows, a filter hiding it goes, and Select clears.
func TestBrowseSelect(t *testing.T) {
	var got []Action
	b := rootBrowse(time.Now())
	b.HideHidden, b.Select = true, ".gitignore"
	tt, _ := browseRun(t, b, &got)
	tt.Frame()
	if b.Select != "" || b.Cursor != 6 || b.HideHidden || !tt.HasText(".gitignore") {
		t.Errorf("select %q, cursor %d, hide %v", b.Select, b.Cursor, b.HideHidden)
	}
	b.Filter, b.Select = "json", "README.md"
	tt.Frame()
	if b.Filter != "" || b.Cursor != 8 || b.Select != "" {
		t.Errorf("filtered out: filter %q, cursor %d", b.Filter, b.Cursor)
	}
	b.Select = "gone"
	tt.Frame()
	if b.Select != "" || b.Cursor != 8 {
		t.Errorf("missing: select %q, cursor %d", b.Select, b.Cursor)
	}
	if len(got) != 0 {
		t.Errorf("choosing sent %v", got)
	}
}

// TestBrowseHidden checks More's menu, hiding and showing hidden files
// and the entries git ignores.
func TestBrowseHidden(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := browseRun(t, rootBrowse(time.Now()), &got)
	b := m.Right.Tabs[0].Browse
	toggle := func(item string) {
		t.Helper()
		if err := tt.Click(tx.BrowseMore()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(item); err != nil {
			t.Fatalf("%s: %v", item, err)
		}
		tt.Frame()
	}
	toggle(tx.BrowseHideHidden())
	if !b.HideHidden || tt.HasText(".gitignore") || tt.HasText(".svelte-kit") || !tt.HasText(tx.BrowseFooter(9, 4)) {
		t.Errorf("hidden: %q", tt.Texts())
	}
	toggle(tx.BrowseShowHidden())
	if b.HideHidden || !tt.HasText(".gitignore") {
		t.Errorf("shown: %q", tt.Texts())
	}
	// What git ignores is listed, muted, until the menu hides it.
	toggle(tx.BrowseHideIgnored())
	if !b.HideIgnored || tt.HasText("node_modules") || tt.HasText(".svelte-kit") || !tt.HasText(".gitignore") {
		t.Errorf("ignored hidden: %q", tt.Texts())
	}
	toggle(tx.BrowseShowIgnored())
	if b.HideIgnored || !tt.HasText("node_modules") {
		t.Errorf("ignored shown: %q", tt.Texts())
	}
	if len(got) != 0 {
		t.Errorf("hiding sent %v", got)
	}
}

// TestBrowseHeader checks the header's buttons, the path's crumbs and the
// working tree's Show changes.
func TestBrowseHeader(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, _ := browseRun(t, searchBrowse(time.Now()), &got)
	for _, tc := range []struct {
		click string
		want  Action
	}{
		{tx.BrowseTermDir(), Action{Kind: DoBrowseTermDir, Tab: browseTab}},
		{tx.BrowseRefresh(), Action{Kind: DoBrowseRefresh, Tab: browseTab}},
		{tx.BrowseShowChanges(), Action{Kind: DoBrowseChanges, Tab: browseTab}},
		{tx.BrowseOpenGit(), Action{Kind: DoBrowseChanges, Tab: browseTab}},
		{tx.BrowseHome(), Action{Kind: DoBrowseGo, Tab: browseTab, Path: "/home/dev"}},
		{"atlas-web", Action{Kind: DoBrowseGo, Tab: browseTab, Path: "/home/dev/atlas-web"}},
		{"routes", Action{Kind: DoBrowseGo, Tab: browseTab, Path: "/home/dev/atlas-web/src/routes"}},
	} {
		got = nil
		if err := tt.Click(tc.click); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a := lastAction(t, got); a != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.click, a, tc.want)
		}
	}
	// Where the user is is no link.
	got = nil
	_ = tt.Click("search")
	tt.Frame()
	if len(got) != 0 {
		t.Errorf("the last crumb sent %v", got)
	}
}

// The header's way to Git is there while the folder is in a repository,
// whatever it changed, and not outside one.
func TestBrowseHeaderGitOnlyInARepository(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := searchBrowse(time.Now())
	b.Git = &BrowseGit{}
	tt, _ := browseRun(t, b, &got)
	if _, ok := tt.Find(tx.BrowseOpenGit()); !ok {
		t.Fatal("no way to Git over a clean repository")
	}
	b.Git = nil
	tt.Frame()
	if _, ok := tt.Find(tx.BrowseOpenGit()); ok {
		t.Fatal("a way to Git outside a repository")
	}
	if _, ok := tt.Find(tx.BrowseRefresh()); !ok {
		t.Fatal("the header lost its other buttons")
	}
}

// TestBrowseCrumbs checks the path's crumbs: from the project inside it,
// after "~", or "/" for a project outside home; from "~" or "/" outside,
// and folded from the left where they do not fit.
func TestBrowseCrumbs(t *testing.T) {
	m := &Model{Groups: []Group{{Project: "atlas-web", Dir: "/home/dev/atlas-web"}}}
	labels := func(b *Browse) []string {
		var s []string
		for _, cr := range browseCrumbs(m, b) {
			s = append(s, cr.label)
		}
		return s
	}
	for _, tc := range []struct {
		dir  string
		want []string
	}{
		{"/home/dev/atlas-web", []string{"~", "atlas-web"}},
		{"/home/dev/atlas-web/src/lib", []string{"~", "atlas-web", "src", "lib"}},
		{"/home/dev/notes/a", []string{"~", "notes", "a"}},
		{"/etc/nginx", []string{"/", "etc", "nginx"}},
		{"/home/dev/atlas-website", []string{"~", "atlas-website"}},
	} {
		b := &Browse{Root: "/home/dev/atlas-web", Home: "/home/dev", Dir: tc.dir}
		if got := labels(b); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.dir, got, tc.want)
		}
	}
	// A project outside home leads with "/", not "~".
	m.Groups = append(m.Groups, Group{Project: "site", Dir: "/srv/site"})
	if got, want := labels(&Browse{Root: "/srv/site", Home: "/home/dev", Dir: "/srv/site/www"}), []string{"/", "site", "www"}; !slices.Equal(got, want) {
		t.Errorf("outside home: %q, want %q", got, want)
	}
	// A deep folder in a narrow island folds its first folders into "…".
	var got []Action
	b := searchBrowse(time.Now())
	b.Dir = "/home/dev/atlas-web/src/lib/components/search/filters/tags/editor"
	var m2 *Model
	tt := uitest.New(t, en, 360, 480, func(c *ui.Context, tok *theme.Tokens) {
		if m2 == nil {
			m2 = sheetModel(t, "en", c.Now(), b)
			m2.Right.Tabs[0].ID = browseTab
			m2.Do = func(a Action) { got = append(got, a) }
		}
		browseSheet(c, tok, m2)
	})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("editor") || tt.HasText("components") {
		t.Fatalf("not folded: %q", tt.Texts())
	}
	r, ok := tt.Find("…")
	if !ok {
		t.Fatalf("no fold: %q", tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if err := tt.Click("components"); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseGo || a.Path != "/home/dev/atlas-web/src/lib/components" {
		t.Errorf("folded crumb: %+v", a)
	}
}

// TestBrowseStates checks what the browser shows for a directory it could
// not list, and while it loads.
func TestBrowseStates(t *testing.T) {
	tx := locales.In("en")
	var got []Action

	b := stateBrowse("/home/dev/atlas-web/src", BrowseLoading, "")
	tt, _ := browseRun(t, b, &got)
	if tt.HasText(tx.FileLoading()) || tt.HasText(tx.BrowseColName()) {
		t.Errorf("loading showed something before 300 ms: %q", tt.Texts())
	}
	b.Skeleton = true
	tt.Frame()
	if !tt.HasText(tx.FileLoading()) {
		t.Errorf("no skeleton: %q", tt.Texts())
	}

	for _, st := range []BrowseState{BrowseNoPermission, BrowseNotFound} {
		got = nil
		tt, _ := browseRun(t, stateBrowse("/home/dev/atlas-web/deploy/keys", st, ""), &got)
		want := tx.BrowseNoPermission()
		if st == BrowseNotFound {
			want = tx.BrowseNotFound()
		}
		if !tt.HasText(want) || !tt.HasText("~/atlas-web/deploy/keys") {
			t.Errorf("state %d: %q", st, tt.Texts())
		}
		if err := tt.Click(tx.BrowseBackTo("atlas-web")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a := lastAction(t, got); a.Kind != DoBrowseGo || a.Path != "/home/dev/atlas-web" || a.Tab != browseTab {
			t.Errorf("back: %+v", a)
		}
	}
	// In the project's directory there is nowhere to go back to.
	tt, _ = browseRun(t, stateBrowse("/home/dev/atlas-web", BrowseNoPermission, ""), &got)
	if tt.HasText(tx.BrowseBackTo("atlas-web")) {
		t.Error("Back to the project in the project")
	}

	got = nil
	tt, _ = browseRun(t, stateBrowse("/home/dev/atlas-web", BrowseNoSFTP, "subsystem request failed"), &got)
	if !tt.HasText(tx.FileNoSFTP()) || tt.HasText("subsystem request failed") {
		t.Errorf("no SFTP: %q", tt.Texts())
	}
	if err := tt.Click(tx.ConnDetails()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("subsystem request failed") || len(got) != 0 {
		t.Errorf("details: %q, %v", tt.Texts(), got)
	}

	tt, _ = browseRun(t, stateBrowse("/home/dev/atlas-web", BrowseFailed, "connection lost"), &got)
	if !tt.HasText(tx.BrowseFailed()) || !tt.HasText("connection lost") {
		t.Errorf("failed: %q", tt.Texts())
	}
	if err := tt.Click(tx.FileRetry()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseRefresh || a.Tab != browseTab {
		t.Errorf("retry: %+v", a)
	}

	tt, _ = browseRun(t, stateBrowse("/home/dev/atlas-web/static", BrowseLoaded, ""), &got)
	if !tt.HasText(tx.BrowseEmpty()) {
		t.Errorf("empty: %q", tt.Texts())
	}

	// Hidden files alone, hidden: not empty, and a click shows them.
	hidden := stateBrowse("/home/dev/atlas-web/static", BrowseLoaded, "")
	hidden.Entries, hidden.HideHidden = []Entry{{Name: ".keep", Hidden: true}}, true
	tt, _ = browseRun(t, hidden, &got)
	if tt.HasText(tx.BrowseEmpty()) {
		t.Error("a folder of hidden files said empty")
	}
	if err := tt.Click(tx.BrowseShowHidden()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hidden.HideHidden || !tt.HasText(".keep") {
		t.Errorf("show hidden: %q", tt.Texts())
	}
}

// TestBrowseUntrusted checks names from the server: control characters
// and bidirectional overrides do not reach the screen, and the path sent
// is the name as it is.
func TestBrowseUntrusted(t *testing.T) {
	var got []Action
	b := searchBrowse(time.Now())
	b.Entries = []Entry{{Name: "evil‮gnp.exe", Size: 1}, {Name: "a\x1b[31mb"}}
	tt, _ := browseRun(t, b, &got)
	for _, s := range tt.Texts() {
		if strings.ContainsAny(s, "‮\x1b") {
			t.Errorf("unsafe text on screen: %q", s)
		}
	}
	if err := tt.Click(tt.Texts()[slices.IndexFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, "evil") })]); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a.Path != "/home/dev/atlas-web/src/routes/search/evil‮gnp.exe" {
		t.Errorf("path %q", a.Path)
	}
}

// TestBrowseWhen checks the entries' times: now, minutes and hours ago,
// then the date.
func TestBrowseWhen(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := searchBrowse(time.Now())
	now := time.Now()
	b.Entries = []Entry{
		{Name: "a", Time: now.Add(-10 * time.Second)},
		{Name: "b", Time: now.Add(-5 * time.Minute)},
		{Name: "c", Time: now.Add(-3 * time.Hour)},
		{Name: "d", Time: now.AddDate(0, 0, -9)},
	}
	tt, _ := browseRun(t, b, &got)
	for _, s := range []string{tx.AgoNow(), tx.AgoMinutes(5), tx.AgoHours(3), day("en", now.AddDate(0, 0, -9))} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
}

// TestBrowseProjectButton checks Browse files on a group's header (§9.13):
// out of the way until the pointer or the keyboard's focus comes, then
// opening the project's files.
func TestBrowseProjectButton(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, _ := formsModel(t, &got)
	label := tx.OpenBrowseProject("atlas-web")
	width := func() float32 {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q", label)
		}
		return r.W
	}
	if w := width(); w != 0 {
		t.Errorf("shown before the pointer came: %v wide", w)
	}
	name, _ := tt.Find("atlas-web")
	tt.Move(name.X+name.W/2, name.Y+name.H/2)
	tt.Frame()
	if w := width(); w == 0 {
		t.Error("the pointer did not show it")
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoBrowseProject, Project: "atlas-web", Dir: "/home/dev/atlas-web"}) {
		t.Errorf("click: %+v", a)
	}
	// Away, it hides again, though the click left the focus on it; Tab
	// shows it as it comes.
	tt.Move(700, 450)
	tt.Frame()
	tt.Frame()
	if w := width(); w != 0 {
		t.Errorf("it stayed: %v wide", w)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	for i := 0; i < 20 && !tt.Focused(label); i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	if !tt.Focused(label) {
		t.Fatal("Tab never reached it")
	}
	if w := width(); w == 0 {
		t.Error("the focus did not show it")
	}
	// The next Tab goes to the agents' buttons, which keep it shown.
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if w := width(); w == 0 || !tt.Focused(tx.SidebarNewAgentSession("Claude Code")) {
		t.Errorf("focus on the agents' button hid it, or did not go there: %v wide", w)
	}
	// History alone, a group has it too.
	if _, ok := tt.Find(tx.OpenBrowseProject("infra")); !ok {
		t.Error("infra has no Browse files")
	}
}

// pickerApp makes m.Do start listing a folder as the app does, there and then:
// the view then knows the old rows are going in the frame it asks.
func pickerApp(m *Model, got *[]Action) {
	m.Do = func(a Action) {
		*got = append(*got, a)
		if a.Kind == DoPickerGo && m.Picker != nil {
			m.Picker.Dir, m.Picker.State, m.Picker.Dirs = a.Path, BrowseLoading, nil
			m.Picker.Seq++
		}
	}
}

// listPicker finishes listing dir in the picker, as the app does.
func listPicker(tt *ui.Tester, m *Model, dir string, dirs ...string) {
	m.Picker.Dir, m.Picker.State, m.Picker.Dirs = dir, BrowseLoaded, dirs
	m.Picker.Seq++
	tt.Frame()
	tt.Frame()
	tt.Frame()
}

// openPicker opens the folder picker from the new-session popover of a form
// in the window's first project, and returns what it asks the app for.
func openPicker(t *testing.T, tt *ui.Tester, m *Model, got *[]Action) Action {
	t.Helper()
	tx := locales.In("en")
	pickerApp(m, got)
	// Without the preview, whose texts the picker's would be taken for.
	m.Right.Tabs = nil
	toggleNew(m, newFromTabBar)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(tx.NewSessionOtherDir()); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	return lastAction(t, *got)
}

// TestDirPicker checks the folder picker (§9.13): the popover gives way to it,
// it opens beside the form's directory with the path from "/", goes into
// folders and up the path, and the popover comes back as it closes, with the
// folder chosen.
func TestDirPicker(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	if a := openPicker(t, tt, m, &got); a != (Action{Kind: DoPickerGo, Path: "/home/dev"}) {
		t.Fatalf("opening: %+v", a)
	}
	if !tt.HasText(tx.PickerHere()) || tt.HasText(tx.NewSessionRun()) {
		t.Fatalf("no picker, or the popover stayed: %q", tt.Texts())
	}
	if !tt.Focused(tx.PickerPath()) {
		t.Error("the path did not take the focus")
	}
	if !m.dialogOpen() {
		t.Error("the window does not know a dialog is up")
	}
	// The app makes the picker and lists the folder.
	m.Picker = &DirPicker{Home: "/home/dev"}
	listPicker(tt, m, "/home/dev", "atlas-web", "work")
	if m.forms.pick.path != "/home/dev" {
		t.Errorf("path %q", m.forms.pick.path)
	}
	for _, s := range []string{"/", "home", "dev", "work"} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	got = nil
	if err := tt.Click("work"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/home/dev/work"}) {
		t.Errorf("work: %+v", a)
	}
	listPicker(tt, m, "/home/dev/work", "landing-2026")
	if m.forms.pick.path != "/home/dev/work" {
		t.Errorf("path %q", m.forms.pick.path)
	}
	// A click leaves the focus in the path: Enter then chooses the folder shown
	// and goes into no row the user cannot see the focus on.
	if !tt.Focused(tx.PickerPath()) {
		t.Error("a click took the focus from the path")
	}
	// Up the path, as far as "/", which home's "~" did not let the user.
	got = nil
	if err := tt.Click("/"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/"}) {
		t.Errorf("/: %+v", a)
	}
	listPicker(tt, m, "/", "home", "workspace")
	// The keys: Shift+Tab from the path into the rows; Backspace does nothing
	// in "/"; Down and Enter go into a folder, whose rows take the focus.
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if !tt.Focused("home") {
		t.Fatal("the rows did not take the focus")
	}
	got = nil
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if len(got) != 0 {
		t.Errorf("Backspace in /: %v", got)
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Frame()
	if !tt.Focused("workspace") {
		t.Fatal("Down did not move the focus")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/workspace"}) {
		t.Errorf("Enter: %+v", a)
	}
	listPicker(tt, m, "/workspace", "phroura")
	if !tt.Focused("phroura") {
		t.Fatal("the new rows did not take the focus")
	}
	got = nil
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/"}) {
		t.Errorf("Backspace: %+v", a)
	}
	// With no rows to go to, the focus goes to the path.
	listPicker(tt, m, "/")
	if !tt.Focused(tx.PickerPath()) {
		t.Error("the path did not take the focus from the rows gone")
	}
	listPicker(tt, m, "/home/dev/work", "landing-2026")
	// Loading, the folder cannot be chosen yet.
	m.Picker.State = BrowseLoading
	tt.Frame()
	_ = tt.Click(tx.PickerHere())
	tt.Frame()
	if !m.forms.pick.open {
		t.Error("chosen while loading")
	}
	m.Picker.State = BrowseLoaded
	tt.Frame()
	got = nil
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tt.Frame()
	f := &m.forms.form
	if m.Picker != nil || m.forms.pick.open || f.dir != "/home/dev/work" || f.picked != "/home/dev/work" || len(got) != 0 {
		t.Fatalf("chosen: picker %v, form %+v, actions %v", m.Picker, *f, got)
	}
	// The popover is back, to make the session there.
	if !m.forms.newOpen[newFromTabBar] || !tt.HasText("/home/dev/work") {
		t.Fatalf("no popover: %q", tt.Texts())
	}
	if !tt.Focused(tx.SidebarNewAgentSession("Claude Code")) {
		t.Error("the first card did not take the focus")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	want := Action{Kind: DoNewSession, Project: "work", Dir: "/home/dev/work", Agent: AgentClaude}
	if a := lastAction(t, got); a != want {
		t.Errorf("session: %+v, want %+v", a, want)
	}
}

// TestDirPickerCancel checks that Cancel and Escape put the popover back as it
// was, and that the second picker starts over.
func TestDirPickerCancel(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	closers := map[string]func(){
		"Cancel": func() {
			if err := tt.Click(tx.DialogCancel()); err != nil {
				t.Fatal(err)
			}
		},
		"Escape": func() { tt.Key(0, ui.KeyEscape) },
	}
	for name, closeIt := range closers {
		openPicker(t, tt, m, &got)
		m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev", State: BrowseLoaded, Dirs: []string{"work"}}
		tt.Frame()
		tt.Frame()
		closeIt()
		tt.Frame()
		tt.Frame()
		tt.Frame()
		f := m.forms.form
		if m.Picker != nil || m.forms.pick.open || !m.forms.newOpen[newFromTabBar] || f.dir != "/home/dev/atlas-web" || f.picked != "" {
			t.Errorf("%s: picker %v, form %+v", name, m.Picker, f)
		}
		if !tt.HasText(tx.NewSessionRun()) {
			t.Errorf("%s: no popover: %q", name, tt.Texts())
		}
		toggleNew(m, newFromTabBar)
		tt.Frame()
		tt.Frame()
	}
}

// TestDirPickerStart checks where the picker opens: beside a directory, in the
// home directory for itself, "" to the app, and for "~".
func TestDirPickerStart(t *testing.T) {
	m := &Model{Groups: []Group{{Project: "~", Dir: "/home/dev"}, {Project: "web", Dir: "/srv/web"}}}
	for dir, want := range map[string]string{
		"/srv/web": "/srv", "/srv": "/", "/": "/", "/home/dev": "", "~": "", "~/x": "",
	} {
		if got := pickStart(m, dir); got != want {
			t.Errorf("pickStart(%q) = %q, want %q", dir, got, want)
		}
	}
}

// TestDirPickerPath checks the path field: Enter goes to the path typed and
// chooses it once there, "~" stands for home, the button takes what is typed,
// and on a server without SFTP it is the only way there is.
func TestDirPickerPath(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	openPicker(t, tt, m, &got)
	m.Picker = &DirPicker{Home: "/home/dev"}
	listPicker(tt, m, "/home/dev", "work")
	s := &m.forms.pick
	s.path = "/srv/app/"
	tt.Frame()
	got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/srv/app"}) {
		t.Fatalf("Enter: %+v", a)
	}
	listPicker(tt, m, "/srv/app")
	if !tt.Focused(tx.PickerPath()) || !tt.HasText(tx.PickerNoFolders()) {
		t.Errorf("focused %v in %q", tt.Focused(tx.PickerPath()), tt.Texts())
	}
	// "~" from home.
	s.path = "~/work"
	tt.Frame()
	got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/home/dev/work"}) {
		t.Errorf("~: %+v", a)
	}
	listPicker(tt, m, "/home/dev/work")
	// Not a path: nothing but a hint.
	s.path = "work"
	tt.Frame()
	if !tt.HasText(tx.NewSessionDirInvalid()) {
		t.Errorf("no hint in %q", tt.Texts())
	}
	got = nil
	tt.Key(0, ui.KeyEnter)
	_ = tt.Click(tx.PickerHere())
	tt.Frame()
	if len(got) != 0 || !s.open {
		t.Errorf("invalid: %v, open %v", got, s.open)
	}
	// The button goes to the path typed, to see whether it is there, and
	// takes it as it is listed.
	s.path = "/opt/x/"
	tt.Frame()
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/opt/x"}) || !s.open {
		t.Fatalf("typed: %+v, open %v", a, s.open)
	}
	got = nil
	listPicker(tt, m, "/opt/x")
	if f := m.forms.form; f.dir != "/opt/x" || f.picked != "/opt/x" || s.open || len(got) != 0 {
		t.Errorf("typed: form %+v, open %v, actions %v", f, s.open, got)
	}
	toggleNew(m, newFromTabBar)
	tt.Frame()
	tt.Frame()

	// Without SFTP: it says so, Enter goes to the path, and once there Enter
	// chooses it all the same.
	openPicker(t, tt, m, &got)
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev", State: BrowseNoSFTP}
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.PickerNoSFTP()) {
		t.Errorf("no note in %q", tt.Texts())
	}
	s.path = "/srv/x"
	tt.Frame()
	got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/srv/x"}) {
		t.Errorf("no SFTP, Enter: %+v", a)
	}
	m.Picker.State = BrowseNoSFTP
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if f := m.forms.form; f.dir != "/srv/x" || s.open {
		t.Errorf("no SFTP: form %+v, open %v", f, s.open)
	}
	toggleNew(m, newFromTabBar)
	tt.Frame()
	tt.Frame()

	// A folder it could not list is not chosen as it stands.
	openPicker(t, tt, m, &got)
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/root", State: BrowseNoPermission}
	tt.Frame()
	tt.Frame()
	_ = tt.Click(tx.PickerHere())
	tt.Frame()
	if !s.open {
		t.Error("chose a folder it could not list")
	}
	// Typed, it is the user's word all the same, once it is not missing.
	s.path = "/root/x"
	tt.Frame()
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	m.Picker.Dir, m.Picker.State = "/root/x", BrowseNoPermission
	m.Picker.Seq++
	tt.Frame()
	tt.Frame()
	if f := m.forms.form; f.dir != "/root/x" || s.open {
		t.Errorf("typed, not listed: form %+v, open %v", f, s.open)
	}
	toggleNew(m, newFromTabBar)
	tt.Frame()
	tt.Frame()
	openPicker(t, tt, m, &got)
	// "~" chosen with no home known stays as typed, for the server to resolve.
	m.Picker = &DirPicker{Dir: "/srv", State: BrowseLoaded}
	tt.Frame()
	tt.Frame()
	s.path = "~/x"
	tt.Frame()
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if f := m.forms.form; f.dir != "~/x" || s.open {
		t.Errorf("~ without home: form %+v, open %v", f, s.open)
	}
}

// TestDirPickerCreate checks a folder typed that is not there (§9.13): the
// picker says choosing it makes it, asks over itself before it does, asks the
// app to make it as the user says, and takes it once listed; Escape, and a
// folder that could not be made, leave the picker as it was.
func TestDirPickerCreate(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	openPicker(t, tt, m, &got)
	m.Picker = &DirPicker{Home: "/home/dev"}
	listPicker(tt, m, "/home/dev", "work")
	s := &m.forms.pick
	s.path = "~/game"
	tt.Frame()
	got = nil
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	const game = "/home/dev/game"
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: game}) {
		t.Fatalf("typed: %+v", a)
	}
	missing := func(p BrowseProblem) {
		m.Picker.Dir, m.Picker.State, m.Picker.Dirs, m.Picker.Problem = game, BrowseNotFound, nil, p
		m.Picker.Seq++
		tt.Frame()
		tt.Frame()
		tt.Frame()
	}
	got = nil
	missing(BrowseOK)
	title := tx.PickerCreateTitle("game")
	if !tt.HasText(title) || !tt.HasText(tx.PickerCreateBody(game)) || !tt.HasText(tx.PickerMissing()) || !s.open {
		t.Fatalf("no question in %q", tt.Texts())
	}
	if tt.HasText(tx.PickerCreateProject()) || !tt.Focused(tx.PickerCreate()) || len(got) != 0 {
		t.Fatalf("the question's action: focused %v, actions %v", tt.Focused(tx.PickerCreate()), got)
	}
	// Escape takes back the question alone.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if tt.HasText(title) || !s.open || !tt.HasText(tx.PickerHere()) || len(got) != 0 {
		t.Fatalf("after Escape: open %v, actions %v, %q", s.open, got, tt.Texts())
	}
	// Shown missing, the button asks at once; Enter makes it.
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText(title) || len(got) != 0 {
		t.Fatalf("asked again: actions %v, %q", got, tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerMkdir, Path: game}) {
		t.Fatalf("made: %+v", a)
	}
	// Until the app takes it, the picker still shows it missing: that is
	// no answer, to ask again on.
	tt.Frame()
	tt.Frame()
	if tt.HasText(title) || !s.open {
		t.Fatalf("asked again before the app answered: open %v, %q", s.open, tt.Texts())
	}
	got = nil
	m.Picker.State = BrowseLoading
	m.Picker.Seq++
	tt.Frame()
	tt.Frame()
	if tt.HasText(title) || !s.open {
		t.Fatalf("while made: open %v, %q", s.open, tt.Texts())
	}
	// It could not be made: why, under the path, and no question again.
	missing(BrowseDenied)
	if !tt.HasText(tx.PickerCreateFailed(tx.BrowseProblemDenied())) || tt.HasText(title) || !s.open || len(got) != 0 {
		t.Fatalf("not made: open %v, actions %v, %q", s.open, got, tt.Texts())
	}
	// Asked again and made, it is taken as the app lists it.
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click(tx.PickerCreate()); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerMkdir, Path: game}) {
		t.Fatalf("made again: %+v", a)
	}
	got = nil
	m.Picker.State, m.Picker.Problem = BrowseLoading, BrowseOK
	m.Picker.Seq++
	tt.Frame()
	listPicker(tt, m, game)
	if f := m.forms.form; f.dir != game || f.picked != game || s.open || m.Picker != nil || len(got) != 0 {
		t.Fatalf("made and taken: form %+v, open %v, actions %v", f, s.open, got)
	}
	if !m.forms.newOpen[newFromTabBar] {
		t.Error("the popover did not come back")
	}
}
