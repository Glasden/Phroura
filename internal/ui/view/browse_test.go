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

// pickerModel is the main window with the new-session popover choosing a
// folder in ~/work.
func pickerModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	m.forms.newOpen[newFromSidebar] = true
	m.forms.newWas[newFromSidebar] = true
	m.forms.form = newForm{dir: otherDir, was: otherDir, picking: true}
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev/work", State: BrowseLoaded,
		Dirs:   []string{"billing-svc", "landing-2026", "scratch"},
		Recent: []RecentDir{{Dir: "/home/dev/atlas-web", Sessions: 3}, {Dir: "/home/dev/infra"}}}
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
			return []string{tx.PickerRecent(), tx.PickerSessions(3), "billing-svc", "~/work", tx.PickerHere(), tx.PickerBack()}
		}},
	{name: "browse-picked", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := pickerModel(t, l, now)
			m.Picker = nil
			m.forms.form.picking, m.forms.form.typed = false, "/home/dev/work/landing-2026"
			return m
		},
		want: func(tx locales.Messages) []string {
			// The fields' values are no labels: the picture shows them.
			return []string{tx.NewSessionOtherDir(), tx.PickerTitle(), tx.NewSessionCreate()}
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
		tx.MenuOpen():        DoBrowseOpen,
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
	tt2, _ := browseRun(t, root, &got)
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

// TestDirPicker checks Choose folder… in the new-session popover (§9.13):
// the picker asks for the home directory, goes into folders and recent
// projects, and Create here and Back return to the form.
func TestDirPicker(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	// Without the preview, whose Back the picker's would be taken for.
	m.Right.Tabs = nil
	has := func(s string) bool {
		_, ok := tt.Find(s)
		return ok
	}
	toggleNew(m, newFromSidebar)
	tt.Frame()
	tt.Frame()
	opts := m.dirOptions(tx)
	if o := opts[len(opts)-1]; o.Value != otherDir || o.Label != tx.NewSessionOtherDir() {
		t.Errorf("last option %+v", o)
	}
	// As the select chooses it.
	m.forms.form.dir = otherDir
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo}) {
		t.Fatalf("opening: %+v", a)
	}
	if !has(tx.PickerHere()) || has(tx.NewSessionCreate()) {
		t.Fatalf("no picker: %q", tt.Texts())
	}
	tt.Frame()
	if !tt.Focused(tx.PickerBack()) {
		t.Error("Back did not take the focus")
	}
	// The app makes the picker and lists the home directory.
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev", State: BrowseLoaded, Dirs: []string{"atlas-web", "work"},
		Recent: []RecentDir{{Dir: "/home/dev/atlas-api", Sessions: 3}}}
	tt.Frame()
	for _, tc := range []struct{ click, want string }{
		{"work", "/home/dev/work"},
		{"~/atlas-api", "/home/dev/atlas-api"},
	} {
		got = nil
		if err := tt.Click(tc.click); err != nil {
			t.Fatalf("%v in %q", err, tt.Texts())
		}
		tt.Frame()
		if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: tc.want}) {
			t.Errorf("%s: %+v", tc.click, a)
		}
	}
	m.Picker.Dir, m.Picker.Dirs = "/home/dev/work", []string{"landing-2026"}
	tt.Frame()
	got = nil
	if err := tt.Click(tx.BrowseHome()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/home/dev"}) {
		t.Errorf("~: %+v", a)
	}
	// Loading, Create here waits.
	m.Picker.State = BrowseLoading
	tt.Frame()
	got = nil
	_ = tt.Click(tx.PickerHere())
	tt.Frame()
	if len(got) != 0 || m.Picker == nil {
		t.Errorf("Create here while loading: %v", got)
	}
	m.Picker.State = BrowseLoaded
	tt.Frame()
	if err := tt.Click(tx.PickerHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	f := &m.forms.form
	if m.Picker != nil || f.picking || f.dir != otherDir || f.typed != "/home/dev/work" || len(got) != 0 {
		t.Fatalf("Create here: picker %v, form %+v, actions %v", m.Picker, *f, got)
	}
	tt.Frame()
	if !has(tx.NewSessionCreate()) || !tt.Focused(tx.SessionNameLabel()) || f.name != "ph-work-1" {
		t.Errorf("form: name %q, focused %v", f.name, tt.Focused(tx.SessionNameLabel()))
	}
	// The field's button opens the picker again, where the field is.
	if err := tt.Click(tx.PickerTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: "/home/dev/work"}) {
		t.Errorf("again: %+v", a)
	}
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev/work", State: BrowseLoaded}
	tt.Frame()
	if !tt.HasText(tx.PickerNoFolders()) {
		t.Errorf("no folders: %q", tt.Texts())
	}
	if err := tt.Click(tx.PickerBack()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.Picker != nil || m.forms.form.picking || !tt.Focused(tx.NewSessionDir()) {
		t.Errorf("Back: picker %v, focused %v", m.Picker, tt.Focused(tx.NewSessionDir()))
	}
	// Closing the popover while picking takes the picker with it.
	if err := tt.Click(tx.PickerTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	m.Picker = &DirPicker{Home: "/home/dev", Dir: "/home/dev/work", State: BrowseLoaded}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if m.Picker != nil || m.forms.form.picking || has(tx.PickerHere()) {
		t.Errorf("closed: picker %v, picking %v", m.Picker, m.forms.form.picking)
	}
}
