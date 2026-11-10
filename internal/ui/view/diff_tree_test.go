package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// diffRowNames writes rows as "depth label", with a folder's slash.
func diffRowNames(rows []diffRow) []string {
	var names []string
	for _, r := range rows {
		s := strings.Repeat(" ", r.depth) + r.label
		if r.file < 0 {
			s += "/"
		}
		names = append(names, s)
	}
	return names
}

// TestDiffTree groups the files by folder, folders first, then by name; a
// folder holding a folder alone shows as one row; a folder sums what lies in
// it, and closed, hides it.
func TestDiffTree(t *testing.T) {
	files := []DiffFile{
		{Status: 'M', Path: "package.json", Added: 2, Removed: 1},
		{Status: 'M', Path: "src/routes/search/+page.svelte", Added: 42, Removed: 7},
		{Status: 'A', Path: "src/lib/search/TagFilter.svelte", Added: 88},
		{Status: 'M', Path: "src/lib/search/index.ts", Added: 3, Removed: 1},
		{Status: 'D', Path: "src/lib/legacy.ts", Removed: 31},
		{Status: '?', Path: "packages/ui/src/form/Field.svelte", Added: 54},
		{Status: '?', Path: "README.md", Added: 1},
	}
	rows := diffTree(files, nil, "")
	want := []string{
		"packages/ui/src/form/", " Field.svelte",
		"src/", " lib/", "  search/", "   index.ts", "   TagFilter.svelte", "  legacy.ts",
		" routes/search/", "  +page.svelte",
		"package.json", "README.md",
	}
	if got := diffRowNames(rows); !slices.Equal(got, want) {
		t.Fatalf("rows\n got %q\nwant %q", got, want)
	}
	for _, r := range rows {
		switch {
		case r.label == "src":
			if r.added != 133 || r.removed != 39 || r.path != "src" || !r.open {
				t.Errorf("src: %+v", r)
			}
		case r.label == "routes/search":
			// Closing it closes the folder its path ends in.
			if r.path != "src/routes/search" || r.added != 42 {
				t.Errorf("routes/search: %+v", r)
			}
		case r.label == "TagFilter.svelte":
			if files[r.file].Path != "src/lib/search/TagFilter.svelte" || r.added != 88 {
				t.Errorf("TagFilter: %+v", r)
			}
		}
	}

	closed := diffRowNames(diffTree(files, map[string]bool{"src/lib": true, "src/routes/search": true}, ""))
	want = []string{"packages/ui/src/form/", " Field.svelte", "src/", " lib/", " routes/search/", "package.json", "README.md"}
	if !slices.Equal(closed, want) {
		t.Errorf("closed\n got %q\nwant %q", closed, want)
	}

	// A file replaced by a folder of its name is listed as both, apart.
	both := diffTree([]DiffFile{{Status: 'D', Path: "a"}, {Status: 'A', Path: "a/b"}, {Status: 'M', Path: "c", Staged: true}}, nil, "")
	keys := map[string]bool{}
	for _, r := range both {
		keys[r.key] = true
	}
	if got := diffRowNames(both); !slices.Equal(got, []string{"a/", " b", "a", "c"}) || len(keys) != len(both) {
		t.Errorf("file and folder of a name: %q, keys %d", got, len(keys))
	}
	// Staged files keep the flat list's key: a file's body follows it.
	if !keys["c\x00staged"] {
		t.Errorf("no staged key in %v", keys)
	}
}

// TestDiffTreeClicks choosing a file by its row, and a folder opening and
// closing, which is the view's own and sends nothing: the file chosen stays
// chosen behind a closed folder.
func TestDiffTreeClicks(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := treeDiff(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	tx := locales.In("en")
	if err := tt.Click("src/lib/search/index.ts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := slices.IndexFunc(d.Files, func(f DiffFile) bool { return f.Path == "src/lib/search/index.ts" }); d.Chosen != want {
		t.Errorf("chosen %d, want %d", d.Chosen, want)
	}
	if len(got) != 1 || got[0] != (Action{Kind: DoDiffChoose, Tab: "diff-atlas"}) {
		t.Fatalf("choose: %+v", got)
	}
	got = nil
	chosen := d.Chosen
	if err := tt.Click("search"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !d.treeClosed["src/lib/search"] || tt.HasText("src/lib/search/index.ts") || d.Chosen != chosen || len(got) != 0 {
		t.Errorf("closed: %v, %q, chosen %d, %+v", d.treeClosed, tt.Texts(), d.Chosen, got)
	}
	if err := tt.Click("search"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.treeClosed["src/lib/search"] || !tt.HasText("src/lib/search/index.ts") {
		t.Errorf("opened: %v, %q", d.treeClosed, tt.Texts())
	}

	// The switch, which is the setting: the flat list has no folders' rows.
	folder := "packages/ui/src/components/form"
	if !slices.Contains(tt.Texts(), folder) {
		t.Errorf("no folder's row: %q", tt.Texts())
	}
	if err := tt.Click(tx.PreviewTree()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Settings.DiffTree || slices.Contains(tt.Texts(), folder) {
		t.Errorf("flat: tree %v, %q", m.Settings.DiffTree, tt.Texts())
	}
}

// TestDiffTreeOpensToTheChosen shows the file the app chooses, opening the
// folders it lies in; a folder the user closes afterwards stays closed.
func TestDiffTreeOpensToTheChosen(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := treeDiff(t, "en", now)
		d := m.Right.Tabs[1].Diff
		d.Chosen = 0
		d.treeClosed = map[string]bool{"src": true, "src/lib": true, "src/lib/search": true}
		return m
	})
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	if tt.HasText("src/lib/search/index.ts") {
		t.Fatalf("a closed folder shows what lies in it: %q", tt.Texts())
	}
	d.Chosen = slices.IndexFunc(d.Files, func(f DiffFile) bool { return f.Path == "src/lib/search/index.ts" })
	tt.Frame()
	if !tt.HasText("src/lib/search/index.ts") || len(d.treeClosed) != 0 {
		t.Fatalf("not opened to the chosen: %v, %q", d.treeClosed, tt.Texts())
	}
	// Scrolled to once, then the user may close it.
	tt.Frame()
	if err := tt.Click("search"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !d.treeClosed["src/lib/search"] || tt.HasText("src/lib/search/index.ts") {
		t.Errorf("did not stay closed: %v, %q", d.treeClosed, tt.Texts())
	}
}

// TestDiffTreeListHeight sizes the list by the rows the tree shows, closing a
// folder giving the code its room.
func TestDiffTreeListHeight(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := treeDiff(t, "en", now)
		d := m.Right.Tabs[1].Diff
		d.Files = []DiffFile{
			{Status: 'M', Path: "src/a.ts"}, {Status: 'M', Path: "src/b.ts"}, {Status: 'M', Path: "src/c.ts"},
		}
		d.Chosen = -1
		return m
	})
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	src, ok := tt.Find("src")
	if !ok {
		t.Fatal("no folder src")
	}
	open := src.H
	a, ok := tt.Find("src/a.ts")
	if !ok {
		t.Fatalf("no file a: %q", tt.Texts())
	}
	if a.Y <= src.Y || open <= 0 {
		t.Fatalf("src %v, a %v", src, a)
	}
	if err := tt.Click("src"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("src/a.ts"); ok || !d.treeClosed["src"] {
		t.Errorf("still open: %v", d.treeClosed)
	}
}
