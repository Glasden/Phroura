package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

var en = uitest.Env{Locale: "en"}

// run shows the model build makes on the first frame in a window, and
// returns the tester, the model and the tokens.
func run(t *testing.T, build func(now time.Time) *Model) (*ui.Tester, *Model, *theme.Tokens) {
	t.Helper()
	var m *Model
	var tok *theme.Tokens
	tt := uitest.New(t, en, 1440, 900, func(c *ui.Context, tk *theme.Tokens) {
		if m == nil {
			m = build(c.Now())
		}
		tok = tk
		Window(c, m)
	})
	return tt, m, tok
}

func TestDrawerMode(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		edit func(m *Model)
		want drawerState
	}{
		{"bar", func(m *Model) {}, drawerBar},
		{"peek", func(m *Model) { m.Pending = []Request{tunnelRequest("en", now)} }, drawerPeek},
		{"later", func(m *Model) {
			m.Pending = []Request{tunnelRequest("en", now)}
			m.Drawer.Later = map[string]bool{"r-tunnel": true}
		}, drawerBar},
		{"expired", func(m *Model) {
			r := tunnelRequest("en", now)
			r.Expired = true
			m.Pending = []Request{r}
		}, drawerBar},
		{"another session's", func(m *Model) {
			r := tunnelRequest("en", now)
			r.Session = "ph-api-1"
			m.Pending = []Request{r}
		}, drawerBar},
		{"expanded", func(m *Model) {
			m.Pending = []Request{tunnelRequest("en", now)}
			m.Drawer.Expanded = true
		}, drawerExpanded},
		{"no tab chosen", func(m *Model) { m.Right.Chosen = -1 }, drawerFull},
		{"no tabs", func(m *Model) { m.Right.Tabs = nil }, drawerFull},
		{"right hidden", func(m *Model) {
			m.Panes.RightHidden = true
			m.Drawer.Expanded = true
		}, drawerDocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := mainModel(t, "en", now, false)
			tc.edit(m)
			if got := m.drawerMode(); got != tc.want {
				t.Errorf("drawerMode() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestRequestsDoNotTakeOver checks that what agents send changes no more
// than the drawer peeking (§3.2 rules 1 and 4, protocol §5.6): the tab
// chosen, the session shown, the panes, the stacks with what each shows and
// the focus stay the user's. One request is for the session the focus stack
// shows; with stacks, the other for the session another stack shows.
func TestRequestsDoNotTakeOver(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name   string
		layout func() *panes.Layout
	}{
		{"one stack", func() *panes.Layout { return nil }},
		{"stacks", func() *panes.Layout {
			p := panes.New([]string{"ph-atlas-1", "ph-atlas-2", "ph-api-1"}, "ph-atlas-1")
			p.Split("ph-api-1", "s1", panes.Right)
			p.SetFocus("s1")
			return p
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			focused := map[string]bool{}
			tt, m, _ := run(t, func(now time.Time) *Model {
				m := labelTerminal(mainModel(t, "en", now, false))
				m.Right.Chosen = 1
				m.Panes.RightHidden = false
				if p := tc.layout(); p != nil {
					m.RestoreTabs(p, p.Members(), p.FocusStack().Active)
				}
				draw := m.Terminal
				m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
					v := draw(c, slot, session)
					focused[session] = v.FocusWithin()
					return v
				}
				return m
			})
			tt.Frame()
			tt.Frame()
			if !focused["ph-atlas-1"] || focused["ph-api-1"] {
				t.Fatalf("the focus before the request: %v", focused)
			}
			before := m.Layout.Clone()
			active := map[string]string{}
			for _, s := range m.Layout.Stacks() {
				active[s.ID] = s.Active
			}
			mounted := slices.Clone(m.Mounted)
			r := tunnelRequest("en", tt.Now())
			other := r
			other.ID, other.Session = "r-other", "ph-api-1"
			m.Pending = append(m.Pending, other, r)
			m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "admin", Kind: TabPreview, Title: "Admin", Agent: true,
				Preview: &Preview{URL: "http://localhost:3000/admin", Remote: 3000}})
			tt.Frame()

			if m.Right.Chosen != 1 || m.Shown != "ph-atlas-1" || m.Panes.RightHidden || m.Drawer.Expanded {
				t.Errorf("chosen %d, shown %q, right hidden %v, expanded %v; want 1, ph-atlas-1, false, false",
					m.Right.Chosen, m.Shown, m.Panes.RightHidden, m.Drawer.Expanded)
			}
			if !panes.Equal(before, m.Layout) || !slices.Equal(mounted, m.Mounted) {
				t.Errorf("the tree or the tabs changed: %+v, %q", m.Layout, m.Mounted)
			}
			for _, s := range m.Layout.Stacks() {
				if s.Active != active[s.ID] {
					t.Errorf("stack %s shows %q, showed %q", s.ID, s.Active, active[s.ID])
				}
			}
			if got := m.drawerMode(); got != drawerPeek {
				t.Errorf("drawer %d, want peeking (%d)", got, drawerPeek)
			}
			if !tt.HasText(tx.CardAllow()) {
				t.Fatalf("no card in %q", tt.Texts())
			}
			for _, s := range []string{tx.CardAllow(), tx.CardAllowAlways(), tx.CardDeny(), tx.CardLater()} {
				if tt.Focused(s) {
					t.Errorf("the card's %q took the focus", s)
				}
			}
			tt.Frame()
			if !focused["ph-atlas-1"] || focused["ph-api-1"] {
				t.Errorf("the terminal lost the focus: %v", focused)
			}
		})
	}
}

// TestFullStaysFull checks that tabs agents open while the activity fills
// the island wait on the tab bar (§3.2 rule 4).
func TestFullStaysFull(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Right.Chosen = -1
		return m
	})
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "admin", Kind: TabPreview, Title: "Admin", Agent: true,
		Preview: &Preview{URL: "http://localhost:3000/admin", Remote: 3000}})
	tt.Frame()
	if m.Right.Chosen != -1 || m.drawerMode() != drawerFull {
		t.Errorf("chosen %d, drawer %d; want -1, full", m.Right.Chosen, m.drawerMode())
	}
	if !tt.HasText("Admin") || !tt.HasText(tx.DrawerTitle()) {
		t.Errorf("want the new tab and the activity, got %q", tt.Texts())
	}
	if err := tt.Click("Admin"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Right.Chosen != 2 || m.drawerMode() != drawerBar {
		t.Errorf("after choosing Admin: chosen %d, drawer %d; want 2, bar", m.Right.Chosen, m.drawerMode())
	}
}

// TestCardArming checks that a card's buttons ignore the pointer for
// Card.ArmDelay after it shows (§3.2 rule 8).
func TestCardArming(t *testing.T) {
	tx := locales.In("en")
	var done []Action
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, true)
		m.Pending[0].Arrived = now
		m.Do = func(a Action) { done = append(done, a) }
		return m
	})
	if err := tt.Click(tx.CardAllow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(done) != 0 {
		t.Fatalf("a click as the card came did %v", done)
	}
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	if err := tt.Click(tx.CardAllow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	want := []Action{{Kind: DoAllow, Request: m.Pending[0].ID}}
	if !slices.Equal(done, want) {
		t.Errorf("did %v, want %v", done, want)
	}
}

// TestLater checks that "Later" puts the card away and keeps the request
// waiting (§3.1).
func TestLater(t *testing.T) {
	tx := locales.In("en")
	tt, m, tok := run(t, func(now time.Time) *Model { return mainModel(t, "en", now, true) })
	tt.Advance(tok.Card.ArmDelay)
	if err := tt.Click(tx.CardLater()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.drawerMode() != drawerBar || len(m.Pending) != 1 {
		t.Fatalf("drawer %d with %d pending, want the bar with 1", m.drawerMode(), len(m.Pending))
	}
	if tt.HasText(tx.CardAllow()) || !tt.HasText(tx.CardConfirmTitle()) {
		t.Errorf("want the bar telling of the request, got %q", tt.Texts())
	}
}

// TestOthersWaiting checks that another session's request shows on the
// bar only (§3.2 rule 2).
func TestOthersWaiting(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		r := tunnelRequest("en", now)
		r.Session = "ph-api-1"
		m.Pending = []Request{r}
		return m
	})
	if want := tx.DrawerOthersWaiting(1); !tt.HasText(want) {
		t.Errorf("no %q in %q", want, tt.Texts())
	}
	if tt.HasText(tx.CardAllow()) || m.drawerMode() != drawerBar {
		t.Errorf("another session's request peeked")
	}
}

// TestSecretValuesNeverShow checks that a value typed in a private input
// card shows in no text of the window: not in the card's labels, not in
// the activity of values saved (§3.2 rule 6, AGENTS.md invariant 3). The
// tester's texts leave out what text inputs hold, so the field's masking
// itself is Password's, seen in the reference screens.
func TestSecretValuesNeverShow(t *testing.T) {
	const sentinel = "hunter2-sentinel-value"
	tt, _, tok := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Right.Chosen = -1
		m.Activity = append(m.Activity, Activity{Time: at(14, 9), Session: "ph-atlas-1", Kind: ActSecret,
			Detail: "ATLAS_TOKEN", Count: 1})
		m.Pending = []Request{{ID: "s", Kind: ReqSecret, Session: "ph-atlas-1", Agent: "Claude Code",
			Arrived: now.Add(-time.Minute), Expires: now.Add(time.Minute),
			Secret: &Secret{Why: "token", Names: []SecretName{{Name: "ATLAS_TOKEN", Value: sentinel}}}}}
		return m
	})
	tt.Advance(tok.Card.ArmDelay)
	if !tt.HasText("ATLAS_TOKEN") {
		t.Fatalf("no private input card in %q", tt.Texts())
	}
	for _, s := range tt.Texts() {
		if strings.Contains(s, sentinel) {
			t.Errorf("the value shows in %q", s)
		}
	}
}

func TestCloseTab(t *testing.T) {
	tabs := func(n int) []RightTab { return make([]RightTab, n) }
	for _, tc := range []struct {
		n, chosen, close, want int
	}{
		{3, 1, 0, 0},  // before the chosen one
		{3, 1, 2, 1},  // after it
		{3, 1, 1, 1},  // the chosen one: the next takes its place
		{3, 2, 2, 1},  // the chosen one at the end: the one before
		{1, 0, 0, -1}, // the last one: none chosen
		{3, -1, 1, -1},
	} {
		rp := RightPane{Tabs: tabs(tc.n), Chosen: tc.chosen}
		rp.Close(tc.close)
		if rp.Chosen != tc.want || len(rp.Tabs) != tc.n-1 {
			t.Errorf("%d tabs, %d chosen, closing %d: %d chosen of %d, want %d of %d",
				tc.n, tc.chosen, tc.close, rp.Chosen, len(rp.Tabs), tc.want, tc.n-1)
		}
	}
}

// TestCloseTabGoesBack: closing the chosen tab goes back to the tab it was
// opened from while that is open, and by its place otherwise (§9.11.1).
func TestCloseTabGoesBack(t *testing.T) {
	for _, tc := range []struct {
		what          string
		chosen, close int
		want          string
	}{
		{"opener open", 2, 2, "a"},
		{"opener closed", 3, 3, "e"},
		{"no opener", 1, 1, "c"},
		{"its own opener, at the end", 4, 4, "d"},
		{"another tab: the chosen one stays", 1, 2, "b"},
		{"the opener itself: the chosen one stays", 2, 0, "c"},
	} {
		rp := RightPane{Chosen: tc.chosen, Tabs: []RightTab{
			{ID: "a"}, {ID: "b"}, {ID: "c", Opener: "a"}, {ID: "d", Opener: "gone"}, {ID: "e", Opener: "e"},
		}}
		rp.Close(tc.close)
		if got := rp.Tabs[rp.Chosen].ID; got != tc.want {
			t.Errorf("%s: %q chosen, want %q", tc.what, got, tc.want)
		}
	}
}

// TestCloseTabGoesBackChosen: with no opener open, closing the chosen tab goes
// back to the tab chosen before it, and by its place only with none chosen before
// (§9.11.1). The island counts the chosen tab as it shows it.
func TestCloseTabGoesBackChosen(t *testing.T) {
	for _, tc := range []struct {
		what          string
		chosen, close int
		none          bool // no tab chosen before
		want          string
	}{
		{"chosen before", 2, 2, false, "a"},
		{"an opener open comes first", 3, 3, false, "b"},
		{"an opener gone: chosen before", 4, 4, false, "a"},
		{"none chosen before: by place", 1, 1, true, "c"},
		{"another tab: the chosen one stays", 1, 0, false, "b"},
	} {
		rp := RightPane{Chosen: tc.chosen, Tabs: []RightTab{
			{ID: "a", ChosenAt: 3}, {ID: "b"}, {ID: "c", ChosenAt: 1}, {ID: "d", Opener: "b", ChosenAt: 2}, {ID: "e", Opener: "gone"},
		}}
		for i := range rp.Tabs {
			if tc.none {
				rp.Tabs[i].ChosenAt = 0
			}
		}
		rp.Close(tc.close)
		if got := rp.Tabs[rp.Chosen].ID; got != tc.want {
			t.Errorf("%s: %q chosen, want %q", tc.what, got, tc.want)
		}
	}
	rp := RightPane{Chosen: 1, Tabs: []RightTab{{ID: "a", ChosenAt: 4}, {ID: "b", ChosenAt: 2}}}
	rp.noteChosen()
	if rp.Tabs[1].ChosenAt != 5 {
		t.Fatalf("chosen counted at %d, want 5, after the others", rp.Tabs[1].ChosenAt)
	}
	rp.noteChosen()
	if rp.Tabs[1].ChosenAt != 5 {
		t.Fatal("the chosen tab counted again as it stays chosen")
	}
}

// TestRightCloseGoesBackClick: from a.go to c.go on the tab bar,
// then c.go's ×, goes back to a.go, not on to b.go (§9.11.1).
func TestRightCloseGoesBackClick(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Right = RightPane{Chosen: 0, Tabs: []RightTab{
			{ID: "a", Kind: TabFile, Title: "a.go"},
			{ID: "b", Kind: TabFile, Title: "b.go"},
			{ID: "c", Kind: TabFile, Title: "c.go"},
		}}
		return m
	})
	tt.Frame()
	if err := tt.Click("c.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Right.Chosen != 2 {
		t.Fatalf("%d chosen, want 2, c.go", m.Right.Chosen)
	}
	r, ok := tt.Find("c.go")
	if !ok {
		t.Fatal("no c.go tab")
	}
	x, y := r.X+r.W+theme.Space(1.5)+9, r.Y+r.H/2
	tt.Move(x, y)
	tt.ClickAt(x, y)
	if len(m.Right.Tabs) != 2 || m.Right.Tabs[m.Right.Chosen].ID != "a" {
		t.Fatalf("%d tabs, %d chosen; want a.go chosen of 2", len(m.Right.Tabs), m.Right.Chosen)
	}
}

// TestCloseTabClick checks the × itself: the view chooses where to land
// before the app hears of it, in the same frame. Landing on an image is not
// the user's picking it: it does not zoom (§9.11.1, §9.11.4).
func TestCloseTabClick(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Settings.AutoZoomImage = true
		m.Right = RightPane{Chosen: 2, Tabs: []RightTab{
			{ID: "a", Kind: TabImage, Title: "a.png", Image: &Image{Path: "/project/a.png"}},
			{ID: "b", Kind: TabFile, Title: "b.go"},
			{ID: "c", Kind: TabFile, Title: "c.go", Opener: "a"},
		}}
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	r, ok := tt.Find("c.go")
	if !ok {
		t.Fatal("no tab")
	}
	x, y := r.X+r.W+theme.Space(1.5)+9, r.Y+r.H/2
	tt.Move(x, y)
	tt.ClickAt(x, y)
	if len(m.Right.Tabs) != 2 || m.Right.Chosen != 0 {
		t.Fatalf("%d tabs, %d chosen; want the opener chosen of 2", len(m.Right.Tabs), m.Right.Chosen)
	}
	if !slices.ContainsFunc(got, func(a Action) bool { return a.Kind == DoCloseTab && a.Tab == "c" }) {
		t.Fatalf("the app did not hear of it: %v", got)
	}
	if tt.Frame(); m.zoom.open {
		t.Fatal("landing on an image zoomed it")
	}
}

// TestChoosingForgetsOpeners: choosing another tab, on the strip or by the
// activity's "Show", forgets where all the tabs go back to, and closing one
// then goes by its place; pressing the tab already chosen is no choice
// (§9.11.1).
func TestChoosingForgetsOpeners(t *testing.T) {
	tx := locales.In("en")
	files := func(chosen int) RightPane {
		return RightPane{Chosen: chosen, Tabs: []RightTab{
			{ID: "a", Kind: TabFile, Title: "a.go"},
			{ID: "b", Kind: TabFile, Title: "b.go", Opener: "a"},
			{ID: "c", Kind: TabFile, Title: "c.go", Opener: "a"},
		}}
	}
	remembers := func(m *Model) bool {
		return slices.ContainsFunc(m.Right.Tabs, func(tb RightTab) bool { return tb.Opener != "" })
	}
	t.Run("strip", func(t *testing.T) {
		tt, m, _ := run(t, func(now time.Time) *Model {
			m := mainModel(t, "en", now, false)
			m.Right = files(2)
			return m
		})
		tt.Frame()
		if err := tt.Click("c.go"); err != nil {
			t.Fatal(err)
		}
		if m.Right.Chosen != 2 || m.Right.Tabs[2].Opener != "a" {
			t.Fatalf("pressing the chosen tab: chosen %d, opener %q", m.Right.Chosen, m.Right.Tabs[2].Opener)
		}
		if err := tt.Click("b.go"); err != nil {
			t.Fatal(err)
		}
		if m.Right.Chosen != 1 || remembers(m) {
			t.Fatalf("choosing another tab: chosen %d, %+v", m.Right.Chosen, m.Right.Tabs)
		}
		if err := tt.Click("c.go"); err != nil {
			t.Fatal(err)
		}
		m.Right.Close(2)
		if got := m.Right.Tabs[m.Right.Chosen].ID; got != "b" {
			t.Fatalf("%q chosen as the tab closed, want the one before it", got)
		}
	})
	t.Run("unassigned", func(t *testing.T) {
		tt, m, _ := run(t, func(now time.Time) *Model {
			m := mainModel(t, "en", now, false)
			m.Right = files(2)
			m.Unowned = []Unowned{{ID: "u", Kind: TabFile, Title: "u.go", Time: now}}
			return m
		})
		tt.Frame()
		if err := tt.Click(tx.TabUnowned(1)); err != nil {
			t.Fatal(err)
		}
		if !m.Right.Inbox || remembers(m) {
			t.Fatalf("choosing the Unassigned tab: inbox %v, %+v", m.Right.Inbox, m.Right.Tabs)
		}
	})
	t.Run("activity", func(t *testing.T) {
		tt, m, _ := run(t, func(now time.Time) *Model {
			m := mainModel(t, "en", now, false)
			m.Right = RightPane{Chosen: -1, Tabs: []RightTab{
				{ID: "diff-atlas", Kind: TabDiff, Title: "atlas-web", Diff: searchDiff(), Opener: "a"},
				{ID: "a", Kind: TabFile, Title: "a.go"},
			}}
			return m
		})
		tt.Frame()
		if err := tt.Click(tx.ActivityShow()); err != nil {
			t.Fatalf("%v in %q", err, tt.Texts())
		}
		if m.Right.Chosen != 0 || remembers(m) {
			t.Fatalf("the activity's Show: chosen %d, %+v", m.Right.Chosen, m.Right.Tabs)
		}
	})
}

// TestHiddenWithoutTab checks that the island, built while hidden, shows
// the activity when no tab is chosen, rather than indexing the tabs.
func TestHiddenWithoutTab(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, true)
		m.Panes.RightHidden = true
		m.Right.Chosen = -1
		return m
	})
	tt.Frame()
	if got := m.drawerMode(); got != drawerDocked {
		t.Errorf("drawer %d, want docked (%d)", got, drawerDocked)
	}
}

// TestShowByID checks that an entry's "Show" finds its tab by its ID, as
// tabs before it close.
func TestShowByID(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Right.Chosen = -1
		m.Right.Tabs = m.Right.Tabs[1:] // the preview closed; the changes remain
		return m
	})
	tt.Frame()
	// The changes' entry is the only one with a tab left.
	if err := tt.Click(tx.ActivityShow()); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
	if m.Right.Chosen != 0 || m.Right.Tabs[0].ID != "diff-atlas" {
		t.Errorf("chosen %d, want 0, the changes", m.Right.Chosen)
	}
}

// TestDetachOnClose checks that closing a terminal tab detaches its
// session, which keeps running (§9.12).
func TestDetachOnClose(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	shown := m.Shown
	if err := tt.Click(tx.TabClose()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Contains(got, Action{Kind: DoDetach, Session: shown}) {
		t.Errorf("actions %v, want detaching %s", got, shown)
	}
	if slices.Contains(m.Mounted, shown) {
		t.Errorf("%s still has a tab: %v", shown, m.Mounted)
	}
}

// TestCloseTabGoesBackClick: the scenario as the user does it, on the tab bar: from
// the first tab to the third, then the third's ×, goes back to the first, not on
// to the second (DESIGN §2.3).
func TestCloseTabGoesBackClick(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Mounted = append(m.Mounted, "ph-atlas-3")
		// The first tab shown, as the app shows it.
		m.ShowTab("ph-atlas-1")
		return m
	})
	tt.Frame()
	title := func(name string) string { return m.win().tabTitle(tx, name) }
	first, third := title("ph-atlas-1"), title("ph-atlas-3")
	if first == title("ph-atlas-2") || first == third {
		t.Fatalf("tabs not told apart: %q, %q, %q", first, title("ph-atlas-2"), third)
	}
	if err := tt.Click(third); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Shown != "ph-atlas-3" {
		t.Fatalf("%q shown, want ph-atlas-3", m.Shown)
	}
	r, ok := tt.Find(third)
	if !ok {
		t.Fatal("no third tab")
	}
	x, y := r.X+r.W+theme.Space(1.5)+9, r.Y+r.H/2
	tt.Move(x, y)
	tt.ClickAt(x, y)
	tt.Frame()
	if m.Shown != "ph-atlas-1" || slices.Contains(m.Mounted, "ph-atlas-3") {
		t.Fatalf("%q shown of %v; want ph-atlas-1, the third gone", m.Shown, m.Mounted)
	}
}

// TestNewAgentSession checks a project's one-click buttons (§9.13): one
// for each agent shown on the project row, in the settings' order, and a
// click asks for a session of that agent in the project's directory.
func TestNewAgentSession(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	claude, codex := tx.SidebarNewAgentSession("Claude Code"), tx.SidebarNewAgentSession("Codex")
	hoverText(t, tt, "atlas-web")
	cl, ok1 := tt.Find(claude)
	co, ok2 := tt.Find(codex)
	if !ok1 || !ok2 || cl.X >= co.X {
		t.Fatalf("buttons %v %v at %v, %v; want Claude Code's, then Codex's", ok1, ok2, cl, co)
	}
	if err := tt.Click(codex); err != nil {
		t.Fatal(err)
	}
	want := Action{Kind: DoNewSession, Project: "atlas-web", Dir: "/home/dev/atlas-web", Agent: AgentCodex}
	if len(got) != 1 || got[0] != want {
		t.Errorf("actions %v, want %v", got, want)
	}

	m.Settings.Quick = []string{AgentClaude}
	tt.Frame()
	if _, ok := tt.Find(codex); ok {
		t.Error("Codex's button shows with Codex hidden from the project row")
	}
	if _, ok := tt.Find(claude); !ok {
		t.Error("Claude Code's button went with Codex's")
	}
}

// TestResumeCommand checks what resumes a conversation (§11.2): the
// user's resume command, or the launch command with the agent's resume
// arguments, the agent's own command where the user left it empty.
func TestResumeCommand(t *testing.T) {
	for _, tc := range []struct {
		a    Agent
		want string
	}{
		{Agent{Kind: AgentClaude, Command: "claude"}, "claude --resume {id}"},
		{Agent{Kind: AgentCodex, Command: "command codex --yolo"}, "command codex --yolo resume {id}"},
		{Agent{Kind: AgentClaude, Command: "cs run --", Resume: "  cs resume {id} "}, "cs resume {id}"},
		{Agent{Kind: AgentClaude, Command: "  "}, "claude --resume {id}"},
		{Agent{Kind: AgentCodex}, "codex --no-daemon resume {id}"},
		{Agent{Kind: "aider"}, ""},
		{Agent{Kind: "aider", Command: "aider"}, ""},
		{Agent{Kind: "aider", Command: "aider", Resume: "aider --load {id}"}, "aider --load {id}"},
	} {
		if got := tc.a.ResumeCommand(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.a, got, tc.want)
		}
	}
}

// TestSettingsEscape checks that Esc closes an open font list first, then
// leaves the settings page.
func TestSettingsEscape(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return settingsModel(t, "en", now) })
	tt.Frame()
	if err := tt.Click(tx.FontBuiltIn("Inter")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.FontRestartNote()) {
		t.Fatalf("the font list did not open: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if m.Page != PageSettings || tt.HasText(tx.FontRestartNote()) {
		t.Fatalf("page %d, list open %v; want the list closed on the settings page", m.Page, tt.HasText(tx.FontRestartNote()))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if m.Page != PageMain {
		t.Errorf("page %d, want the main page", m.Page)
	}
}

// TestDrawerEscape checks that Esc collapses the expanded drawer while the
// focus is in it.
func TestDrawerEscape(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Drawer.Expanded = true
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.DrawerAllSessions()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if m.Drawer.Expanded {
		t.Error("the drawer stayed expanded")
	}
}

// TestHelperStatus checks the status bar's helper states (§9.10): Retry
// after a failure asks to deploy again; an unsupported server gets no
// Retry, as trying again cannot help, and what it reported shows as one
// safe line.
func TestHelperStatus(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Helper = Helper{State: HelperFailed}
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.HelperRetry()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Contains(got, Action{Kind: DoRedeployHelper}) {
		t.Errorf("actions %v, want DoRedeployHelper", got)
	}
	if m.Shown == "" || m.Drawer.Expanded {
		t.Errorf("Retry changed the layout: shown %q, drawer expanded %v", m.Shown, m.Drawer.Expanded)
	}

	m.Helper = Helper{State: HelperUnsupported, Arch: "\x1b[31mLinux\nriscv64\u202e"}
	tt.Frame()
	if tt.HasText(tx.HelperRetry()) {
		t.Error("an unsupported server offers Retry")
	}
	found := false
	for _, s := range tt.Texts() {
		if strings.ContainsAny(s, "\x1b\n\u202e") {
			t.Errorf("status bar shows the server's control characters: %q", s)
		}
		if strings.Contains(s, "riscv64") {
			found = true
		}
	}
	if !found {
		t.Errorf("no system in %q", tt.Texts())
	}

	m.Helper = Helper{State: HelperDeploying, Version: "0.3.0", Arch: "arm64", Progress: .5}
	tt.Frame()
	if !tt.HasText(tx.HelperDeploying("0.3.0", "arm64")) {
		t.Errorf("no deploying status in %q", tt.Texts())
	}
	if slices.Contains(tt.Texts(), "helper 0.3.0") {
		t.Error("the version of a helper being deployed shows as the running one's")
	}
}

// TestConnectionRetry checks the status bar while the connection is down
// (§9.10): reconnecting tells the attempt and the wait and offers Retry
// now; disconnected offers Reconnect; both ask the app to retry, without
// changing the layout. Before the window ever connected, the start page's
// host rows retry instead, so the status bar offers no button.
func TestConnectionRetry(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name  string
		host  Host
		start bool
		text  string
		label string
	}{
		{"reconnecting", Host{Alias: "ora1", State: ConnReconnecting, Attempt: 3, RetryIn: 8 * time.Second}, false, tx.ConnReconnecting(3, 8), tx.ConnRetryNow()},
		{"dialing", Host{Alias: "ora1", State: ConnReconnecting, Attempt: 4}, false, tx.ConnReconnecting(4, 0), tx.ConnRetryNow()},
		{"disconnected", Host{Alias: "ora1", State: ConnDisconnected}, false, tx.ConnDisconnected(), tx.ConnReconnect()},
		{"auth", Host{Alias: "ora1", State: ConnDisconnected, Problem: ProblemAuth}, false, tx.ConnAuthFailed(), tx.ConnReconnect()},
		{"first", Host{Alias: "ora1", State: ConnDisconnected, Problem: ProblemUnreachable}, true, tx.ConnUnreachable("ora1"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []Action
			tt, m, _ := run(t, func(now time.Time) *Model {
				m := mainModel(t, "en", now, false)
				if tc.start {
					m = startModel(t, "en", now)
				}
				m.Host = tc.host
				m.Do = func(a Action) { got = append(got, a) }
				return m
			})
			tt.Frame()
			if !tt.HasText(tc.text) {
				t.Fatalf("status %q missing: %v", tc.text, tt.Texts())
			}
			if tc.label == "" {
				if tt.HasText(tx.ConnRetryNow()) || tt.HasText(tx.ConnReconnect()) {
					t.Fatalf("a retry button before the window ever connected: %v", tt.Texts())
				}
				return
			}
			shown := m.Shown
			if err := tt.Click(tc.label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !slices.Equal(got, []Action{{Kind: DoRetryConnection}}) {
				t.Errorf("actions %v, want DoRetryConnection", got)
			}
			if m.Shown != shown || m.Drawer.Expanded {
				t.Errorf("retrying changed the layout: shown %q, drawer expanded %v", m.Shown, m.Drawer.Expanded)
			}
		})
	}
}

// TestListHeldKeepsRowsBack checks that the session list shows nothing while
// held, then all of it (§9.13), and leaves the rest of the sidebar in place.
func TestListHeldKeepsRowsBack(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Groups = append(m.Groups, Group{Project: "history-only", Dir: "/srv/history-only",
			History: []Conversation{{Agent: AgentClaude, ID: "c-1", Title: "t", Updated: now}}})
		m.ListHeld = true
		return m
	})
	tt.Frame()
	if tt.HasText("history-only") {
		t.Fatal("a project shows while the list is held")
	}
	if !tt.HasText(tx.SidebarProjects()) {
		t.Fatalf("the column's header is gone: %q", tt.Texts())
	}
	m.ListHeld = false
	tt.Frame()
	if !tt.HasText("history-only") {
		t.Fatalf("no project once released: %q", tt.Texts())
	}
}
