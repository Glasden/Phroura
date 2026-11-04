package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// searchTester is the main window with the search bar opened by its key.
func searchTester(t *testing.T) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	got := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := labelTerminal(mainModel(t, "en", now, false))
		m.Do = func(a Action) { *got = append(*got, a) }
		return m
	})
	tt.Frame()
	tt.Key(ctrlShift, ui.KeyF)
	tt.Frame()
	tt.Frame()
	return tt, m, got
}

func TestSearchCount(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		s    TermSearch
		want string
	}{
		{TermSearch{}, ""},
		// No answer for the text as it is, yet.
		{TermSearch{Text: "abc", Searched: "ab", Total: 3, Selected: 1}, ""},
		{TermSearch{Text: "abc", Searched: "abc"}, tx.SearchNoResults()},
		{TermSearch{Text: "abc", Searched: "abc", Total: 12, Selected: 3}, "3/12"},
		{TermSearch{Text: "abc", Searched: "abc", Total: 12}, tx.SearchTotal(12)},
	} {
		if got := searchCount(tx, &tc.s); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.s, got, tc.want)
		}
	}
}

func TestSearchBarKeys(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := searchTester(t)
	shown := m.Shown
	if !m.Search.Open || m.Search.Session != shown {
		t.Fatalf("search %+v", m.Search)
	}
	if !tt.Focused(tx.SearchHistory()) {
		t.Fatal("the field has not the focus as the bar opens")
	}
	// As it opens, for the app to say what can be searched.
	if !slices.Contains(*got, Action{Kind: DoSearchText, Session: shown}) {
		t.Fatalf("did %v", *got)
	}

	*got = nil
	tt.Type("ab")
	tt.Frame()
	if !slices.Contains(*got, Action{Kind: DoSearchText, Session: shown, Name: "ab"}) {
		t.Fatalf("typing did %v", *got)
	}
	*got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !slices.Equal(*got, []Action{{Kind: DoSearchNext, Session: shown}}) {
		t.Fatalf("Enter did %v", *got)
	}
	*got = nil
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Frame()
	if !slices.Equal(*got, []Action{{Kind: DoSearchPrevious, Session: shown}}) {
		t.Fatalf("Shift+Enter did %v", *got)
	}
	*got = nil
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if m.Search.Open || !slices.Equal(*got, []Action{{Kind: DoSearchEnd, Session: shown}}) {
		t.Fatalf("Esc: open %v, did %v", m.Search.Open, *got)
	}
	if !tt.Focused(termLabel) {
		t.Fatal("the focus did not go back to the terminal")
	}
}

func TestSearchBarButtons(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := searchTester(t)
	shown := m.Shown
	tt.Type("ab")
	tt.Frame()
	*got = nil
	// Nothing to go to yet: Searched is not the text.
	m.Search.Searched, m.Search.Total, m.Search.Selected = "ab", 0, 0
	tt.Frame()
	if err := tt.Click(tx.SearchNext()); err == nil {
		tt.Frame()
	}
	if len(*got) != 0 {
		t.Fatalf("a button with no results did %v", *got)
	}
	if !tt.HasText(tx.SearchNoResults()) {
		t.Fatal("no word of no results")
	}

	m.Search.Total, m.Search.Selected = 12, 3
	tt.Frame()
	tt.Frame()
	if !tt.HasText("3/12") {
		t.Fatalf("no count in %v", tt.Texts())
	}
	for _, tc := range []struct {
		label string
		kind  ActionKind
	}{{tx.SearchNext(), DoSearchNext}, {tx.SearchPrevious(), DoSearchPrevious}} {
		*got = nil
		if err := tt.Click(tc.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if !slices.Equal(*got, []Action{{Kind: tc.kind, Session: shown}}) {
			t.Fatalf("%s did %v", tc.label, *got)
		}
		// Enter goes on from there.
		if !tt.Focused(tx.SearchHistory()) {
			t.Fatalf("%s took the focus from the field", tc.label)
		}
	}
	*got = nil
	if err := tt.Click(tx.SearchClose()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.Search.Open || !slices.Equal(*got, []Action{{Kind: DoSearchEnd, Session: shown}}) {
		t.Fatalf("close: open %v, did %v", m.Search.Open, *got)
	}
	if !tt.Focused(termLabel) {
		t.Fatal("the focus did not go back to the terminal")
	}
}

// Its key again takes the focus back to the bar, from the terminal, where the
// user went to select something (§9.12).
func TestSearchKeyRefocuses(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := searchTester(t)
	tt.Type("ab")
	tt.Frame()
	r, ok := tt.Find(termLabel)
	if !ok {
		t.Fatal("no terminal")
	}
	tt.ClickAt(r.X+10, r.Y+10)
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("the click did not focus the terminal")
	}
	*got = nil
	tt.Key(ctrlShift, ui.KeyF)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.SearchHistory()) || m.Search.Text != "ab" {
		t.Fatalf("field focused %v, text %q", tt.Focused(tx.SearchHistory()), m.Search.Text)
	}
	if len(*got) != 0 {
		t.Fatalf("did %v", *got)
	}
	// What it holds is selected, to type over.
	tt.Type("c")
	tt.Frame()
	if m.Search.Text != "c" {
		t.Fatalf("text %q", m.Search.Text)
	}
}

// Whatever takes its terminal from view ends the search.
func TestSearchEndsWithItsTerminal(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(m *Model)
	}{
		{"another tab", func(m *Model) { m.Shown = m.Mounted[1] }},
		{"settings", func(m *Model) { m.Page = PageSettings }},
		{"session ended", func(m *Model) { m.Ended = map[string]bool{m.Shown: true} }},
		{"no session slot", func(m *Model) { m.NoSlot = map[string]bool{m.Shown: true} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, m, got := searchTester(t)
			session := m.Search.Session
			if len(m.Mounted) < 2 {
				t.Fatalf("mounted %v", m.Mounted)
			}
			*got = nil
			tc.edit(m)
			tt.Frame()
			tt.Frame()
			if m.Search.Open || !slices.Equal(*got, []Action{{Kind: DoSearchEnd, Session: session}}) {
				t.Fatalf("open %v, did %v", m.Search.Open, *got)
			}
		})
	}
}

// The app closing the bar gives the focus back to the terminal if the bar had
// it, and leaves it where it is if not (§8).
func TestSearchClosedByTheApp(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := searchTester(t)
	*got = nil
	m.Search.Open = false
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("the focus did not go back to the terminal")
	}
	if len(*got) != 0 {
		t.Fatalf("did %v: the app ended it already", *got)
	}

	tt.Key(ctrlShift, ui.KeyF)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.SearchHistory()) {
		t.Fatal("the bar did not open again")
	}
	if err := tt.Click(tx.TitleToggleSidebar()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	m.Search.Open = false
	tt.Frame()
	tt.Frame()
	if tt.Focused(termLabel) {
		t.Fatal("the terminal took the focus from where the user put it")
	}
}

func TestSearchPlaceholderTellsTheScreen(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := searchTester(t)
	if !tt.HasText(tx.SearchHistory()) {
		t.Fatalf("no %q in %v", tx.SearchHistory(), tt.Texts())
	}
	m.Search.Screen = true
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.SearchScreen()) {
		t.Fatalf("no %q in %v", tx.SearchScreen(), tt.Texts())
	}
}

func TestSearchWithoutATerminal(t *testing.T) {
	got := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Do = func(a Action) { *got = append(*got, a) }
		m.Mounted, m.Shown = nil, ""
		return m
	})
	tt.Frame()
	tt.Key(ctrlShift, ui.KeyF)
	tt.Frame()
	if m.Search.Open || len(*got) != 0 {
		t.Fatalf("open %v, did %v", m.Search.Open, *got)
	}
}
