package view

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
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

var diffScreens = []screen{
	{name: "diff", w: 1440, h: 900, model: diffModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.DiffStaged(), "+page.svelte", "TagFilter.svelte"}
		}},
	{name: "diff-many", w: 1440, h: 900, model: diffEdit(manyFiles),
		want: func(tx locales.Messages) []string {
			return []string{"· " + tx.DiffPoll(3), tx.DiffTruncated(15), tx.FileHidden(2), "Field09.svelte"}
		}},
	{name: "diff-clean", w: 1440, h: 900, model: diffEdit(func(d *Diff) { d.Files, d.Chosen, d.Body = nil, -1, DiffBody{} }),
		want: func(tx locales.Messages) []string { return []string{tx.DiffClean()} }},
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

// TestDiffBase chooses what the changes are against from the header: a
// revision typed, refused when git must not take it, and HEAD again.
func TestDiffBase(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffModel(t, "en", now)
		m.Right.Tabs[1].Diff.Base = "HEAD"
		m.Do = func(a Action) { got = append(got, a) }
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
