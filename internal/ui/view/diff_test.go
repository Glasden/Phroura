package view

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// diffModel is the main window with the search change's diff chosen.
func diffModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	m.Right.Chosen = 1
	return m
}

// diffEdit is diffModel with edit applied to its diff.
func diffEdit(edit func(d *Diff)) func(t testing.TB, l lang, now time.Time) *Model {
	return func(t testing.TB, l lang, now time.Time) *Model {
		m := diffModel(t, l, now)
		edit(m.Right.Tabs[1].Diff)
		return m
	}
}

// manyFiles is a change of more files than the list shows, past the
// server's limit, polled, the tenth chosen with hidden characters.
func manyFiles(d *Diff) {
	d.Branch, d.Base, d.Poll, d.Truncated, d.Files = "", "HEAD", 3*time.Second, true, nil
	for i := range 14 {
		d.Files = append(d.Files, DiffFile{Status: "MAD?"[i%4], Path: fmt.Sprintf("packages/ui/src/components/form/Field%02d.svelte", i), Added: i * 3, Removed: i % 3})
	}
	d.Files = append(d.Files, DiffFile{Status: 'R', Old: "src/lib/oldSearch.ts", Path: "src/lib/search.ts", Added: 2, Removed: 2})
	d.Chosen = 9
	d.Body.Hidden = 2
}

// narrowed is the change as an agent's diff.open narrowed it to src/lib.
func narrowed(d *Diff) {
	d.Filter, d.Files, d.Chosen = "src/lib", d.Files[1:], 0
	d.Body = DiffBody{State: FileLoaded, Code: diffState("TagFilter.svelte", "", "<script lang=\"ts\">\n</script>\n")}
}

// inWorktree is the change seen in a linked worktree of a repository with
// three: the main one, clean; the one shown; and one on a detached HEAD
// that could not be read.
func inWorktree(d *Diff) {
	d.Repo = "/home/dev/atlas-web/.claude/worktrees/search"
	d.Worktrees = []DiffWorktree{
		{Path: "/home/dev/atlas-web", Branch: "main", Head: "a1b2c3d4e5f6", Changes: 0},
		{Path: d.Repo, Branch: "feat/search", Head: "c3d4e5f6a7b8", Changes: 2},
		{Path: "/home/dev/atlas-web-old", Head: "e5f6a7b8c9d0", Changes: -1},
	}
}

// longLines is the change of a line far wider than the tab.
func longLines(d *Diff) {
	long := "const query = new URLSearchParams({ q: term, tags: selected.join(','), sort: order, page: String(page), limit: String(limit), highlight: 'true' });\n"
	d.Body = DiffBody{State: FileLoaded, Code: diffState("search.ts", "// search\n"+long, "// search page\n"+strings.Replace(long, "limit", "size", 1))}
}

// treeFiles is a change spread over folders, with a rename and a folder holding
// only a folder, to be shown as a tree.
func treeFiles(d *Diff) {
	d.Files = []DiffFile{
		{Status: 'M', Path: "package.json", Added: 2, Removed: 1},
		{Status: 'M', Path: "src/routes/search/+page.svelte", Added: 42, Removed: 7},
		{Status: 'A', Path: "src/lib/search/TagFilter.svelte", Added: 88},
		{Status: 'M', Path: "src/lib/search/index.ts", Added: 3, Removed: 1},
		{Status: 'R', Old: "src/lib/oldSearch.ts", Path: "src/lib/search/query.ts", Added: 2, Removed: 2},
		{Status: 'D', Path: "src/lib/legacy.ts", Removed: 31},
		{Status: '?', Path: "packages/ui/src/components/form/Field.svelte", Added: 54},
		{Status: '?', Path: "tests/search.test.ts", Added: 21},
	}
	d.Chosen = 2
}

// treeDiff is diffModel showing treeFiles as a tree.
func treeDiff(t testing.TB, l lang, now time.Time) *Model {
	m := diffEdit(treeFiles)(t, l, now)
	m.Settings.DiffTree = true
	return m
}

var diffScreens = []screen{
	{name: "diff-tree", w: 1440, h: 900, model: treeDiff,
		want: func(tx locales.Messages) []string {
			return []string{"packages/ui/src/components/form", "TagFilter.svelte", "package.json", tx.DiffStaged()}
		}},
	{name: "diff", w: 1440, h: 900, model: diffModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.DiffStaged(), "+page.svelte", "TagFilter.svelte"}
		}},
	{name: "diff-worktree", w: 1440, h: 900, model: diffEdit(inWorktree),
		want: func(tx locales.Messages) []string { return []string{"feat/search", tx.DiffStaged()} }},
	{name: "diff-wrap", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := diffEdit(longLines)(t, l, now)
			m.Settings.PreviewWrap = true
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.DiffStaged()} }},
	{name: "diff-many", w: 1440, h: 900, model: diffEdit(manyFiles),
		want: func(tx locales.Messages) []string {
			return []string{"· " + tx.DiffPoll(3), tx.DiffTruncated(15), tx.FileHidden(2), "Field09.svelte"}
		}},
	{name: "diff-clean", w: 1440, h: 900, model: diffEdit(func(d *Diff) { d.Files, d.Chosen, d.Body = nil, -1, DiffBody{} }),
		want: func(tx locales.Messages) []string { return []string{tx.DiffClean()} }},
	{name: "diff-filter", w: 1440, h: 900, model: diffEdit(narrowed),
		want: func(tx locales.Messages) []string { return []string{"src/lib", "TagFilter.svelte"} }},
	{name: "diff-binary", w: 1440, h: 900, model: diffEdit(func(d *Diff) { d.Body = DiffBody{State: FileBinary} }),
		want: func(tx locales.Messages) []string { return []string{tx.DiffBinary()} }},
	{name: "diff-notrepo", w: 1440, h: 900, model: diffEdit(func(d *Diff) { *d = Diff{State: DiffNotRepo, Chosen: -1} }),
		want: func(tx locales.Messages) []string { return []string{tx.DiffNotRepo()} }},
	{name: "diff-wide", w: 1920, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := diffModel(t, l, now)
			m.Panes.Right = 1000
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.DiffStaged()} }},
}

func TestDiffScreens(t *testing.T) { runScreens(t, diffScreens) }

// The user's choices in a diff tab reach the app: another file, the
// switch, and trying again after listing failed (§9.8).
func TestDiffActions(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffModel(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	tt.Click("src/lib/components/TagFilter.svelte")
	tt.Frame()
	if d.Chosen != 1 || len(got) != 1 || got[0] != (Action{Kind: DoDiffChoose, Tab: "diff-atlas"}) {
		t.Fatalf("choose: chosen %d, %+v", d.Chosen, got)
	}
	tt.Click(tx.DiffStaged())
	tt.Frame()
	if !d.Staged || len(got) != 2 || got[1] != (Action{Kind: DoDiffStaged, Tab: "diff-atlas"}) {
		t.Fatalf("staged: %v, %+v", d.Staged, got)
	}
	d.State = DiffFailed
	tt.Frame()
	tt.Click(tx.FileRetry())
	tt.Frame()
	if len(got) != 3 || got[2] != (Action{Kind: DoDiffRetry, Tab: "diff-atlas"}) {
		t.Fatalf("retry: %+v", got)
	}
}

// TestDiffWorktrees offers the repository's worktrees while it has more
// than one: choosing another shows it, choosing the one shown does nothing,
// and each says its branch or commit, its changes and its path (§9.8).
func TestDiffWorktrees(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(inWorktree)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	open := func() {
		t.Helper()
		if err := tt.Click(tx.DiffWorktreeChoose()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	open()
	for _, want := range []string{tx.DiffWorktreeTitle(), "main", tx.DiffWorktreeClean(), tx.DiffWorktreeChanges(2), "e5f6a7b", "/home/dev/atlas-web-old"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	uitest.Save(t, tt, "diff-worktree-popover")
	if err := tt.Click("feat/search " + textsafe.MiddlePath(d.Repo, 64)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 0 {
		t.Fatalf("choosing the one shown: %+v", got)
	}
	tt.Frame()
	open()
	if err := tt.Click("main /home/dev/atlas-web"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoDiffWorktree, Tab: "diff-atlas", Path: "/home/dev/atlas-web"}}) {
		t.Fatalf("choosing another: %+v", got)
	}
	// With one worktree there is nothing to choose: the branch is a label.
	d.Worktrees = d.Worktrees[:1]
	tt.Frame()
	if err := tt.Click(tx.DiffWorktreeChoose()); err == nil {
		t.Fatal("a chooser with one worktree")
	}
	if !tt.HasText("feat/search") {
		t.Fatalf("no branch: %q", tt.Texts())
	}
}

// diffHandle finds the handle under the list of files: where the pointer
// becomes the resizing one, going down from the header's Staged switch.
func diffHandle(t *testing.T, tt *ui.Tester) (x, y float32) {
	t.Helper()
	r, ok := tt.Find(locales.In("en").DiffStaged())
	if !ok {
		t.Fatalf("no header in %q", tt.Texts())
	}
	for y := r.Y + r.H; y < r.Y+r.H+700; y++ {
		tt.Move(r.X, y)
		tt.Frame()
		if tt.Cursor() == ui.CursorResizeNS {
			return r.X, y
		}
	}
	t.Fatal("no handle under the list")
	return 0, 0
}

// TestDiffListDrag drags the handle under the list of files (§9.8): the
// list follows, saved once as the drag ends, down to a row and a half and
// up to what leaves the body its room; a double click goes back to the
// default.
func TestDiffListDrag(t *testing.T) {
	var got []Action
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := diffEdit(manyFiles)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	tt.Frame()
	high := func(rows float32) float32 {
		return rows*tok.Height.Control + (rows-1)*theme.Space(.5) + 2*theme.Space(.5)
	}
	x, y := diffHandle(t, tt)
	drag := func(x, y, by float32) {
		t.Helper()
		tt.Press(x, y)
		tt.Move(x, y+by/2)
		tt.Frame()
		tt.Move(x, y+by)
		tt.Frame()
		tt.Release(x, y+by)
		tt.Frame()
	}
	drag(x, y, 60)
	if want := high(diffListRows+.5) + 60; m.Panes.DiffList != want {
		t.Fatalf("dragged 60 down: %v, want %v", m.Panes.DiffList, want)
	}
	layout := func() int {
		n := 0
		for _, a := range got {
			if a.Kind == DoLayoutChanged {
				n++
			}
		}
		return n
	}
	if layout() != 1 {
		t.Fatalf("saved %d times, want once as the drag ended: %+v", layout(), got)
	}
	// Down and back: where it began is where it stays.
	x, y = diffHandle(t, tt)
	began := m.Panes.DiffList
	tt.Press(x, y)
	tt.Move(x, y+40)
	tt.Frame()
	tt.Move(x, y)
	tt.Frame()
	tt.Release(x, y)
	tt.Frame()
	if m.Panes.DiffList != began {
		t.Fatalf("dragged down and back: %v, want %v", m.Panes.DiffList, began)
	}
	x, y = diffHandle(t, tt)
	drag(x, y, -2000)
	if want := high(diffListMinRows); m.Panes.DiffList != want {
		t.Fatalf("dragged far up: %v, want %v", m.Panes.DiffList, want)
	}
	x, y = diffHandle(t, tt)
	drag(x, y, 2000)
	big := m.Panes.DiffList
	if big <= high(diffListRows+.5) {
		t.Fatalf("dragged far down: %v", big)
	}
	// The body keeps its room however far it was dragged.
	r, ok := tt.Find(locales.In("en").DiffStaged())
	if !ok {
		t.Fatal("no header")
	}
	_, y = diffHandle(t, tt)
	if room := 900 - m.Panes.DiffList - diffHeadHeight; y-r.Y < diffHeadHeight || room < diffBodyMin {
		t.Fatalf("handle at %v, list %v, room left %v", y, m.Panes.DiffList, room)
	}
	// A double click resets it, and what the list then shows is the default.
	x, y = diffHandle(t, tt)
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	tt.Frame()
	if m.Panes.DiffList != 0 {
		t.Fatalf("after a double click: %v, want 0", m.Panes.DiffList)
	}
}

// TestDiffListLeavesTheCodeItsRoom drags the list as far as it goes in a
// window barely high enough, with both notes between the list and the code
// showing: the code itself keeps diffBodyMin.
func TestDiffListLeavesTheCodeItsRoom(t *testing.T) {
	name := strings.Repeat("long-name-", 10) + ".svelte"
	var tt *ui.Tester
	var m *Model
	tt = uitest.New(t, en, 1440, 560, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			m = diffEdit(func(d *Diff) {
				manyFiles(d)
				d.Files[d.Chosen].Path = name
			})(t, "en", c.Now())
		}
		Window(c, m)
	})
	tt.Frame()
	tt.Frame()
	x, y := diffHandle(t, tt)
	tt.Press(x, y)
	tt.Move(x, y+400)
	tt.Frame()
	tt.Move(x, y+800)
	tt.Frame()
	tt.Release(x, y+800)
	tt.Frame()
	tt.Frame()
	code, ok := tt.Find(name)
	if !ok {
		t.Fatal("no code")
	}
	// The body's room takes in the margin under the code.
	if room := code.H + theme.Space(2.5); room < diffBodyMin {
		t.Fatalf("the code has %v of room, want at least %v", room, float32(diffBodyMin))
	}
}

// TestRightPaneInUse checks what the automatic showing reads of the right
// island (§9.11.8): a press on what is already chosen brings the focus, which
// is what tells it the user touched the tab, and the terminal takes it back.
func TestRightPaneInUse(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := labelTerminal(diffEdit(manyFiles)(t, "en", now))
		m.Do = func(Action) {}
		return m
	})
	tt.Frame()
	tt.Frame()
	if m.RightFocused || m.RightHovered {
		t.Fatalf("in use before anything: focus %v, pointer %v", m.RightFocused, m.RightHovered)
	}
	r, ok := tt.Find(locales.In("en").DiffStaged())
	if !ok {
		t.Fatal("no header")
	}
	tt.Move(r.X, r.Y)
	tt.Frame()
	if m.RightFocused || !m.RightHovered {
		t.Fatalf("pointer over it: focus %v, pointer %v", m.RightFocused, m.RightHovered)
	}
	d := m.Right.Tabs[m.Right.Chosen].Diff
	if err := tt.Click(textsafe.MiddlePath(d.Files[d.Chosen].Path, 96)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.RightFocused {
		t.Fatal("a press on the file already chosen brought no focus")
	}
	if err := tt.Click(termLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.RightFocused || m.RightHovered {
		t.Fatalf("in the terminal: focus %v, pointer %v", m.RightFocused, m.RightHovered)
	}
	if err := tt.Click(tabTitle(locales.In("en"), m.Right.Tabs[m.Right.Chosen])); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.RightFocused {
		t.Fatal("a press on the tab already chosen brought no focus")
	}
}

// TestDiffListFewFiles keeps the list no higher than its rows, whatever it
// was dragged to, and shows the height again for a longer list.
func TestDiffListFewFiles(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffModel(t, "en", now)
		m.Panes.DiffList = 400
		return m
	})
	tt.Frame()
	tt.Frame()
	last, ok := tt.Find("TagFilter.svelte")
	if !ok {
		t.Fatalf("no file: %q", tt.Texts())
	}
	_, y := diffHandle(t, tt)
	if y-(last.Y+last.H) > theme.Space(3) {
		t.Fatalf("handle %v below the last row's end %v", y, last.Y+last.H)
	}
	if m.Panes.DiffList != 400 {
		t.Fatalf("drawing changed the height kept: %v", m.Panes.DiffList)
	}
}

// TestWrapToggle turns long lines' wrapping on from the changes' header:
// the one setting, which the file viewer follows too (§9.11.3).
func TestWrapToggle(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model { return diffEdit(longLines)(t, "en", now) })
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	if d.Body.Code.Wrap {
		t.Fatal("wrapped by default")
	}
	if err := tt.Click(tx.PreviewWrap()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Settings.PreviewWrap || !d.Body.Code.Wrap {
		t.Fatalf("after the button: setting %v, view %v", m.Settings.PreviewWrap, d.Body.Code.Wrap)
	}
	if err := tt.Click(tx.PreviewWrap()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Settings.PreviewWrap || d.Body.Code.Wrap {
		t.Fatalf("after the button again: setting %v, view %v", m.Settings.PreviewWrap, d.Body.Code.Wrap)
	}
}

// TestDiffFilter shows the path an agent narrowed the list to, which
// would otherwise pass for all the changes, and lists them all again from
// its chip or, with nothing under it, from the empty state (§9.8).
func TestDiffFilter(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(narrowed)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	if !tt.HasText("src/lib") {
		t.Fatalf("no filter in the header: %v", tt.Texts())
	}
	all := Action{Kind: DoDiffAll, Tab: "diff-atlas"}
	if err := tt.Click(tx.DiffFilterAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(got, []Action{all}) {
		t.Fatalf("chip: %+v", got)
	}
	d.Files, d.Chosen, d.Body = nil, -1, DiffBody{}
	tt.Frame()
	if tt.HasText(tx.DiffClean()) || !tt.HasText(tx.DiffCleanUnder("src/lib")) {
		t.Fatalf("empty under the filter: %v", tt.Texts())
	}
	// The empty state's button, under its title, lists all too.
	got = nil
	r, ok := tt.Find(tx.DiffCleanUnder("src/lib"))
	if !ok {
		t.Fatal("no empty state")
	}
	for y := r.Y + r.H; len(got) == 0 && y < r.Y+r.H+80; y += 4 {
		tt.ClickAt(r.X+r.W/2, y)
		tt.Frame()
	}
	if !slices.Equal(got, []Action{all}) {
		t.Fatalf("empty state: %+v", got)
	}
}

// TestDiffBase chooses what the changes are against from the header: a
// revision typed, refused when git must not take it, and HEAD again.
func TestDiffBase(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffModel(t, "en", now)
		m.Right.Tabs[1].Diff.Base = "HEAD"
		m.Do = func(a Action) {
			// Opening the popover asks for the branches (TestDiffBasePresets).
			if a.Kind != DoDiffRefs {
				got = append(got, a)
			}
		}
		return m
	})
	tx := locales.In("en")
	tt.Frame()
	if !tt.HasText(tx.DiffBase("HEAD")) {
		t.Fatalf("no base in the header: %v", tt.Texts())
	}
	open := func() {
		t.Helper()
		if err := tt.Click(tx.DiffBaseChoose()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	open()
	if !tt.Focused(tx.DiffBaseRev()) {
		t.Fatalf("the field has no focus: %v", tt.Texts())
	}
	tt.Type("-p")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(got) != 0 || !tt.HasText(tx.DiffBaseInvalid()) {
		t.Fatalf("an option went to git: %v %v", got, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	open()
	tt.Type("origin/main")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoDiffBase, Tab: "diff-atlas", Name: "origin/main"}}) {
		t.Fatalf("actions %v", got)
	}
	m.Right.Tabs[1].Diff.Base = "origin/main"
	tt.Frame()
	open()
	if err := tt.Click(tx.DiffBaseHead()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 2 || got[1] != (Action{Kind: DoDiffBase, Tab: "diff-atlas", Name: "HEAD"}) {
		t.Fatalf("back to HEAD: %v", got)
	}
}
