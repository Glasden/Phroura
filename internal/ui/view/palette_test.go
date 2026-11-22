package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

const ctrlShift = ui.Ctrl | ui.Shift

func TestPaletteMatch(t *testing.T) {
	for _, tc := range []struct {
		query, name string
		hits        []int
	}{
		{"new", "New session", []int{0, 1, 2}},
		{"NEW", "new session", []int{0, 1, 2}},
		{"ns", "New session", []int{0, 4}},
		// The word's start beats the same letter inside the first word.
		{"s", "Is session", []int{3}},
		// Consecutive runes beat the first ones that come.
		{"ses", "s-e-x session", []int{6, 7, 8}},
		{"会话", "新建会话", []int{2, 3}},
		{"zz", "New session", nil},
		{"new session", "New session", []int{0, 1, 2, 4, 5, 6, 7, 8, 9, 10}},
	} {
		_, hits, ok := paletteMatch(paletteQuery(tc.query), tc.name)
		if ok != (tc.hits != nil) || !slices.Equal(hits, tc.hits) {
			t.Errorf("%q in %q: hits %v (%v), want %v", tc.query, tc.name, hits, ok, tc.hits)
		}
	}
	if _, _, ok := paletteMatch(paletteQuery("   "), "New session"); ok {
		t.Error("nothing typed matched")
	}

	score := func(query, name string) int {
		t.Helper()
		s, _, ok := paletteMatch(paletteQuery(query), name)
		if !ok {
			t.Fatalf("%q not in %q", query, name)
		}
		return s
	}
	for _, tc := range []struct{ query, better, worse string }{
		{"set", "Settings", "Reset"},
		{"set", "Settings", "s-e-t"},
		{"term", "Terminal", "The term"},
		{"pan", "The panel", "Spanner"},
	} {
		if a, b := score(tc.query, tc.better), score(tc.query, tc.worse); a <= b {
			t.Errorf("%q: %q scores %d, not above %q's %d", tc.query, tc.better, a, tc.worse, b)
		}
	}
}

func paletteNames(items []paletteItem) []string {
	var names []string
	for _, it := range items {
		names = append(names, it.name)
	}
	return names
}

func TestFilterPalette(t *testing.T) {
	items := []paletteItem{
		{group: paletteCommands, name: "新建会话", also: "New session"},
		{group: paletteCommands, name: "Reset all"},
		{group: paletteCommands, name: "Test one"},
		{group: paletteSessions, name: "atlas · newsletter"},
		{group: paletteSettings, name: "Settings", also: "Settings"},
		{group: paletteSettings, name: "Test two"},
	}
	if got := filterPalette(items, " "); len(got) != len(items) {
		t.Fatalf("nothing typed lists %v", paletteNames(got))
	}
	// The other name finds it, but its runes are not there to bold.
	got := filterPalette(items, "new")
	if !slices.Equal(paletteNames(got), []string{"新建会话", "atlas · newsletter"}) {
		t.Fatalf("new: %v", paletteNames(got))
	}
	if got[0].hits != nil {
		t.Errorf("bold from another name's runes: %v", got[0].hits)
	}
	if got[1].hits == nil {
		t.Error("a match in its own name is not bold")
	}
	// The best row's group comes first, and a group's rows stay together.
	got = filterPalette(items, "set")
	if !slices.Equal(paletteNames(got), []string{"Settings", "Reset all", "atlas · newsletter"}) {
		t.Fatalf("set: %v", paletteNames(got))
	}
	// Equal rows stay in order, as do equal groups.
	got = filterPalette(items, "test")
	if !slices.Equal(paletteNames(got), []string{"Test one", "Test two", "atlas · newsletter"}) {
		t.Fatalf("test: %v", paletteNames(got))
	}
}

// paletteTester is the main window with the palette opened by its key.
func paletteTester(t *testing.T, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	got := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := labelTerminal(mainModel(t, "en", now, false))
		m.Do = func(a Action) { *got = append(*got, a) }
		if edit != nil {
			edit(m)
		}
		return m
	})
	tt.Frame()
	tt.Key(ctrlShift, ui.KeyP)
	tt.Frame()
	tt.Frame()
	return tt, m, got
}

// runPalette types query and presses Enter, which runs the best match.
func runPalette(t *testing.T, tt *ui.Tester, query string) {
	t.Helper()
	tt.Type(query)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	tt.Frame()
}

func TestPaletteOpensAndCloses(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := paletteTester(t, nil)
	if !m.palette.open || !tt.HasText(tx.PaletteHint()) {
		t.Fatal("its key did not open the palette")
	}
	if !tt.Focused(tx.PalettePlaceholder()) {
		t.Fatal("the field has not the focus as the palette opens")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if m.palette.open || tt.HasText(tx.PaletteHint()) {
		t.Fatal("Esc did not close the palette")
	}
	if !tt.Focused(termLabel) {
		t.Fatal("the focus did not go back to the terminal")
	}

	// Its key closes it too, where the window's shortcuts do not run.
	tt.Key(ctrlShift, ui.KeyP)
	tt.Frame()
	tt.Key(ctrlShift, ui.KeyP)
	tt.Frame()
	tt.Frame()
	if m.palette.open || !tt.Focused(termLabel) {
		t.Fatalf("open %v after its key again", m.palette.open)
	}

	// From the title bar, with what was typed gone.
	if err := tt.Click(tx.PaletteOpen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !m.palette.open || m.palette.query != "" {
		t.Fatalf("the entry: open %v, query %q", m.palette.open, m.palette.query)
	}
}

func TestPaletteRunsTheHighlightedRow(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := paletteTester(t, nil)
	tt.Type("nothing-at-all-matches-this")
	tt.Frame()
	if !tt.HasText(tx.PaletteNoMatch()) {
		t.Fatal("no word of no match")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !m.palette.open || len(*got) != 0 {
		t.Fatalf("Enter on nothing: open %v, did %v", m.palette.open, *got)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()

	tt.Key(ctrlShift, ui.KeyP)
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyUp) // stays on the first
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if m.palette.hi != 1 {
		t.Fatalf("highlight %d, want 1", m.palette.hi)
	}
	// The second row is Search the terminal on this window.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if m.palette.open || !m.Search.Open {
		t.Fatalf("palette open %v, search open %v", m.palette.open, m.Search.Open)
	}

	// Typing goes back to the best match.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(ctrlShift, ui.KeyP)
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Type(tx.ShortcutToggleLeft())
	tt.Frame()
	if m.palette.hi != 0 {
		t.Fatalf("highlight %d after typing", m.palette.hi)
	}
	was := m.Panes.LeftHidden
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if m.Panes.LeftHidden == was || !tt.Focused(termLabel) {
		t.Fatalf("left hidden %v, terminal focused %v", m.Panes.LeftHidden, tt.Focused(termLabel))
	}
}

// paletteListed is what the palette offers for m.
func paletteListed(t *testing.T, m *Model) []string {
	t.Helper()
	var names []string
	uitest.New(t, en, 800, 600, func(c *ui.Context, tok *theme.Tokens) {
		names = paletteNames(paletteItems(c, tok, m))
	})
	return names
}

// What cannot be done now is not listed (§9.9).
func TestPaletteLeavesOutWhatCannotBeDone(t *testing.T) {
	tx := locales.In("en")
	shownOnly := []string{tx.ShortcutSearch(), tx.ShortcutBrowse(), tx.PaletteChanges(), tx.PaletteUploadImage()}
	always := []string{tx.ShortcutToggleLeft(), tx.ShortcutToggleRight(), tx.PaletteSwitchHost(), tx.PaletteOpenSettings(), tx.SettingsAbout()}
	has := func(names []string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !slices.Contains(names, w) {
				t.Errorf("no %q in %q", w, names)
			}
		}
	}
	hasNot := func(names []string, not ...string) {
		t.Helper()
		for _, n := range not {
			if slices.Contains(names, n) {
				t.Errorf("%q in %q", n, names)
			}
		}
	}

	m := mainModel(t, "en", time.Now(), false)
	names := paletteListed(t, m)
	has(names, shownOnly...)
	has(names, always...)
	has(names, tx.ShortcutNewSession())
	hasNot(names, tx.ConnRetryNow(), tx.ConnReconnect())

	m = mainModel(t, "en", time.Now(), false)
	m.Shown = ""
	names = paletteListed(t, m)
	hasNot(names, shownOnly...)
	has(names, tx.ShortcutNewSession())

	m = mainModel(t, "en", time.Now(), false)
	m.NoTmux = true
	hasNot(paletteListed(t, m), tx.ShortcutNewSession())

	m = mainModel(t, "en", time.Now(), false)
	m.Ended = map[string]bool{m.Shown: true}
	names = paletteListed(t, m)
	hasNot(names, tx.ShortcutSearch(), tx.PaletteUploadImage())

	m = mainModel(t, "en", time.Now(), false)
	m.NoSlot = map[string]bool{m.Shown: true}
	names = paletteListed(t, m)
	hasNot(names, tx.ShortcutSearch(), tx.PaletteUploadImage())

	m = mainModel(t, "en", time.Now(), false)
	m.Host.State = ConnReconnecting
	names = paletteListed(t, m)
	has(names, tx.ConnRetryNow())
	hasNot(names, tx.ShortcutNewSession(), tx.PaletteUploadImage(), tx.ConnReconnect())

	m = mainModel(t, "en", time.Now(), false)
	m.Host.State = ConnDisconnected
	has(paletteListed(t, m), tx.ConnReconnect())

	// The start page has its own way to connect.
	m.Start = true
	hasNot(paletteListed(t, m), tx.ConnReconnect())
}

// The sessions are server text, written "project · session" and cleaned up.
func TestPaletteSessions(t *testing.T) {
	m := mainModel(t, "en", time.Now(), false)
	m.Groups = []Group{{Project: "pro\u202ej\nect", Sessions: []widget.Session{{Name: "ph-a-1", Title: "ti\ttle"}, {Name: "ph-a-2"}}}}
	names := paletteListed(t, m)
	for _, want := range []string{"proj ect · ti tle", "proj ect · ph-a-2"} {
		if !slices.Contains(names, want) {
			t.Errorf("no %q in %q", want, names)
		}
	}
}

func TestPaletteShowsASession(t *testing.T) {
	var other string
	tt, m, got := paletteTester(t, func(m *Model) {
		// A session with no tab yet, of a name nothing else has.
		other = "ph-zzqq-9"
		s := m.Groups[0].Sessions[0]
		s.Name, s.Title, s.State = other, "", widget.SessionIdle
		m.Groups[0].Sessions = append(m.Groups[0].Sessions, s)
	})
	runPalette(t, tt, "zzqq")
	if m.Shown != other || !slices.Contains(m.Mounted, other) {
		t.Fatalf("shown %q, mounted %v", m.Shown, m.Mounted)
	}
	if !slices.Contains(*got, Action{Kind: DoOpenSession, Session: other}) {
		t.Fatalf("did %v", *got)
	}
}

func TestPaletteResumesASession(t *testing.T) {
	var g Group
	tt, _, got := paletteTester(t, func(m *Model) {
		s := m.Groups[0].Sessions[0]
		s.Name, s.Title, s.State = "ph-zzqq-9", "", widget.SessionResumable
		m.Groups[0].Sessions = append(m.Groups[0].Sessions, s)
		if m.Groups[0].Resumes == nil {
			m.Groups[0].Resumes = map[string]Conversation{}
		}
		m.Groups[0].Resumes["ph-zzqq-9"] = Conversation{Agent: "claude", ID: "abc"}
		g = m.Groups[0]
	})
	runPalette(t, tt, "zzqq")
	want := Action{Kind: DoResume, Session: "ph-zzqq-9", Project: g.Project, Dir: g.Dir, Agent: "claude", ID: "abc"}
	if !slices.Contains(*got, want) {
		t.Fatalf("did %v, want %v", *got, want)
	}
}

// A command that moves the focus keeps it, past the palette's giving it back
// (§9.9).
func TestPaletteCommandsTakeTheFocus(t *testing.T) {
	tx := locales.In("en")

	tt, m, _ := paletteTester(t, nil)
	runPalette(t, tt, tx.ShortcutSearch())
	if !m.Search.Open || !tt.Focused(tx.SearchHistory()) {
		t.Fatalf("search open %v, field focused %v", m.Search.Open, tt.Focused(tx.SearchHistory()))
	}

	tt, m, _ = paletteTester(t, nil)
	runPalette(t, tt, tx.PaletteSwitchHost())
	if !m.switcher.open {
		t.Fatal("no host list")
	}
	if tt.Focused(termLabel) {
		t.Fatal("the terminal took the focus from the host list")
	}

	tt, m, _ = paletteTester(t, nil)
	runPalette(t, tt, tx.ShortcutNewSession())
	if !m.forms.newOpen[newFromTabBar] {
		t.Fatal("no new-session popover")
	}
	if tt.Focused(termLabel) {
		t.Fatal("the terminal took the focus from the popover")
	}
}

func TestPaletteOnTheSettingsPage(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := paletteTester(t, func(m *Model) { m.Page = PageSettings })
	if !m.palette.open {
		t.Fatal("its key did not open the palette on the settings page")
	}
	// Commands of the main page leave the settings page first.
	runPalette(t, tt, tx.ShortcutToggleRight())
	if m.Page != PageMain {
		t.Fatal("still on the settings page")
	}

	// A group of the settings page goes there, and lists what it lists.
	tt.Key(ctrlShift, ui.KeyP)
	tt.Frame()
	tt.Frame()
	runPalette(t, tt, tx.SettingsTunnels())
	if m.Page != PageSettings || m.Settings.Group != setTunnels {
		t.Fatalf("page %d, group %d", m.Page, m.Settings.Group)
	}

	// Recording a shortcut, the key records instead.
	tt.Frame()
	m.Settings.Group, m.Settings.recording = setShortcuts, ShortcutNewSession
	tt.Frame()
	tt.Frame()
	tt.Key(ctrlShift, ui.KeyP)
	tt.Frame()
	if m.palette.open {
		t.Fatal("the palette opened while recording")
	}
}

// The other shortcuts stay on the main page, and every shortcut listed is the
// one set.
func TestPaletteShortcutsAreTheUsers(t *testing.T) {
	ca := ui.Ctrl | ui.Alt
	tt, m, _ := paletteTester(t, func(m *Model) {
		m.Settings.Shortcuts = with(DefaultShortcuts(), ShortcutSearch, KeyCombo{ca, ui.KeyS})
		m.Settings.Shortcuts[ShortcutPalette] = KeyCombo{ca, ui.KeyK}
	})
	if m.palette.open {
		t.Fatal("the default key opened a palette set to another")
	}
	if !tt.HasText("Ctrl+Alt+K") {
		t.Fatal("the title bar does not show the palette's key")
	}
	tt.Key(ca, ui.KeyK)
	tt.Frame()
	tt.Frame()
	if !m.palette.open || !tt.HasText("Ctrl+Alt+S") {
		t.Fatalf("open %v, its rows' keys %v", m.palette.open, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	m.Page = PageSettings
	tt.Frame()
	tt.Key(ca, ui.KeyS)
	tt.Frame()
	if m.Search.Open {
		t.Fatal("search opened on the settings page")
	}
}
