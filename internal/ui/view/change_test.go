package view

import (
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// changeModel is the main window with files opening in the center (ADR-0120): the
// Git tab in the right island, its list alone, and the page's change open as a
// change doc over the focus stack's session.
func changeModel(t testing.TB, l lang, now time.Time) *Model {
	m := diffEdit(writable)(t, l, now)
	m.Settings.OpenIn = OpenInCenter
	d := m.Right.Tabs[1].Diff
	f := d.Files[d.Chosen]
	m.Docs = RightPane{Chosen: -1, Tabs: []RightTab{{ID: "c1", Kind: TabChange, Title: "+page.svelte", Change: &Change{
		Repo: d.Repo, File: f, Split: true, Write: true, Body: d.Body, Git: d,
	}}}}
	m.OpenDoc("c1")
	return m
}

var changeScreens = []screen{
	{name: "change-doc", w: 1440, h: 900, model: changeModel,
		want: func(tx locales.Messages) []string {
			return []string{"+page.svelte", tx.GitGroupUnstaged(), tx.GitGroupStaged(), tx.GitCommitStaged(2)}
		}},
	// The change went from the list: staged, discarded or committed.
	{name: "change-doc-gone", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := changeModel(t, l, now)
			m.Docs.Tabs[0].Change.Gone = true
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"+page.svelte", tx.ChangeGone()} }},
}

func TestChangeScreens(t *testing.T) { runScreens(t, changeScreens) }

// TestChangeListOpensDocs: while files open in the center, the Git tab is its list
// alone, and a click on a file chooses it and opens its change doc, the chosen one
// again too; the head has no "Open in center" (ADR-0120 §3).
func TestChangeListOpensDocs(t *testing.T) {
	var did []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(writable)(t, "en", now)
		m.Settings.OpenIn = OpenInCenter
		m.Do = func(a Action) { did = append(did, a) }
		return m
	})
	tx := locales.In("en")
	tt.Frame()
	if _, ok := tt.Find(tx.DiffOpenInCenter()); ok {
		t.Fatal("the head offers Open in center while the list opens them")
	}
	d := m.Right.Tabs[1].Diff
	for _, name := range []string{"notes/tag-filter.md", "notes/tag-filter.md"} {
		did = nil
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		f := d.Files[d.Chosen]
		last := did[len(did)-1]
		if f.Path != "notes/tag-filter.md" || last.Kind != DoChangeOpen || last.Tab != "diff_1" && last.Tab != m.Right.Tabs[1].ID ||
			last.Path != f.Path || last.On != f.Staged || last.Item != 0 {
			t.Fatalf("clicking %s did %+v, chosen %+v", name, did, f)
		}
	}
}

// TestChangeHeadOpensDoc: while the body shows under the list, the head's button
// opens the chosen file's change doc, the keyboard going with it (ADR-0120 §3).
func TestChangeHeadOpensDoc(t *testing.T) {
	var did []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(writable)(t, "en", now)
		m.Do = func(a Action) { did = append(did, a) }
		return m
	})
	tt.Frame()
	if err := tt.Click(locales.In("en").DiffOpenInCenter()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	d := m.Right.Tabs[1].Diff
	f := d.Files[d.Chosen]
	if len(did) == 0 || did[len(did)-1] != (Action{Kind: DoChangeOpen, Tab: m.Right.Tabs[1].ID, Path: f.Path, On: f.Staged, Item: 1}) {
		t.Fatalf("the button did %+v", did)
	}
}

// TestChangeDocMenu: a change doc's tab has no way to the right island, and a Git
// tab's none to the center (ADR-0120 §1, §2).
func TestChangeDocMenu(t *testing.T) {
	var did []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := changeModel(t, "en", now)
		m.Do = func(a Action) { did = append(did, a) }
		return m
	})
	tx := locales.In("en")
	tt.Frame()
	if err := tt.RightClick(tabTitle(tx, m.Docs.Tabs[0])); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(tx.DocToRight()); ok {
		t.Fatal("a change doc's menu moves it to the right island")
	}
	if err := tt.Click(tx.PaneMenuClose()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(did) == 0 || did[len(did)-1] != (Action{Kind: DoCloseTab, Tab: "c1"}) || m.DocOpen("c1") {
		t.Fatalf("closing did %+v", did)
	}
	tt.Frame()
	if err := tt.RightClick(tabTitle(tx, m.Right.Tabs[1])); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find(tx.TabToCenter()); ok {
		t.Fatal("a Git tab's menu moves it to the center")
	}
}

// TestChangeTitles: a change doc's tab says what tells it from the others of its
// Git tab with the same name (ADR-0120 §2).
func TestChangeTitles(t *testing.T) {
	tx := locales.In("en")
	f := DiffFile{Status: 'M', Path: "src/lib/search.ts"}
	staged := f
	staged.Staged = true
	for _, c := range []struct {
		ch   Change
		want string
	}{
		{Change{File: f, Split: true}, "search.ts"},
		{Change{File: staged, Split: true}, tx.TabChangeTitle("search.ts", tx.GitGroupStaged())},
		{Change{File: f, Commit: "2f22765aa1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6"}, tx.TabChangeTitle("search.ts", "2f22765")},
		{Change{File: f, Turn: true}, tx.TabChangeTitle("search.ts", tx.DiffBaseTurnOption())},
		{Change{File: f, Base: "main", Fork: true}, tx.TabChangeTitle("search.ts", "main")},
		{Change{File: f, Base: "HEAD"}, "search.ts"},
	} {
		ch := c.ch
		if got := tabTitle(tx, RightTab{Kind: TabChange, Title: "search.ts", Change: &ch}); got != c.want {
			t.Errorf("%+v: %q, want %q", c.ch, got, c.want)
		}
	}
}

// TestPeekDocKeepsTheFocus: a change doc the list opens shows without moving the
// focus stack: a new one in it, one in another stack there (ADR-0120 §3).
func TestPeekDocKeepsTheFocus(t *testing.T) {
	m := changeModel(t, "en", time.Now())
	l := m.win().layout()
	focus := l.Focus
	// What OpenDoc asked of the keyboard, done.
	m.win().focus.back = false
	m.Docs.Tabs = append(m.Docs.Tabs, RightTab{ID: "c2", Kind: TabChange, Title: "search.ts", Change: &Change{File: DiffFile{Path: "src/lib/search.ts"}}})
	m.PeekDoc("c2")
	s := l.FocusStack()
	if l.Focus != focus || s.Doc != m.win().key(m, docName("c2")) {
		t.Fatalf("peeking moved the focus to %s, the stack shows %q", l.Focus, s.Doc)
	}
	// Show the session again, then peek at the doc there: it shows, the focus stays.
	s.Doc = ""
	m.PeekDoc("c1")
	if l.Focus != focus || s.Doc != m.win().key(m, docName("c1")) || m.win().focus.back {
		t.Fatalf("peeking again: focus %s, doc %q", l.Focus, s.Doc)
	}
}
