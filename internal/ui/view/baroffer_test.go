package view

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// offerModel is the main window with the diff in front, and e the shown
// session's newest entry.
func offerModel(t *testing.T, now time.Time, e Activity) *Model {
	m := labelTerminal(mainModel(t, "en", now, false))
	m.Right.Chosen = 1
	m.Activity = append(m.Activity, e)
	return m
}

// TestBarOpensThePreview checks the bar's offer (§3.2 rule 4): it says what
// came, leaving the tab and the focus alone; "Open" shows the tab and gives
// the focus back to the terminal; and the offer does not come back for what
// the user looked at.
func TestBarOpensThePreview(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return offerModel(t, now, newPreviewEntry()) })
	tt.Frame()
	if got := tt.Texts(); !slices.Contains(got, tx.DrawerNewPreview("Search · tags")) || !slices.Contains(got, tx.DrawerOpenNew()) {
		t.Fatalf("the bar offers nothing: %q", got)
	}
	if m.Right.Chosen != 1 || m.Drawer.Expanded || !tt.Focused(termLabel) {
		t.Fatalf("the offer took over: chosen %d, expanded %v, terminal focused %v", m.Right.Chosen, m.Drawer.Expanded, tt.Focused(termLabel))
	}

	if err := tt.Click(tx.DrawerOpenNew()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.Right.Chosen != 0 || m.Drawer.Expanded || !tt.Focused(termLabel) {
		t.Fatalf("after Open: chosen %d, expanded %v, terminal focused %v", m.Right.Chosen, m.Drawer.Expanded, tt.Focused(termLabel))
	}
	if got := tt.Texts(); slices.Contains(got, tx.DrawerOpenNew()) || !slices.Contains(got, tx.ActivityPreview("Search · tags")) {
		t.Fatalf("after Open the bar says %q", got)
	}

	// Looked at, it is not new when another tab comes to the front.
	m.Right.Chosen = 1
	tt.Frame()
	if got := tt.Texts(); slices.Contains(got, tx.DrawerOpenNew()) {
		t.Fatalf("the offer came back: %q", got)
	}
}

// TestBarStillExpands checks that the rest of the bar stays what it was.
func TestBarStillExpands(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return offerModel(t, now, newPreviewEntry()) })
	tt.Frame()
	if err := tt.Click(tx.DrawerExpand()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Drawer.Expanded || m.Right.Chosen != 1 {
		t.Fatalf("expanded %v, chosen %d; want the drawer, and the tab as it was", m.Drawer.Expanded, m.Right.Chosen)
	}
}

// TestBarNotesWhatCame checks that looking at the tab any other way ends the
// offer: picked on the tab bar here, and the same for what the app chooses.
func TestBarNotesWhatCame(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return offerModel(t, now, newPreviewEntry()) })
	tt.Frame()
	m.Right.Chosen = 0
	tt.Frame()
	m.Right.Chosen = 1
	tt.Frame()
	if got := tt.Texts(); slices.Contains(got, tx.DrawerOpenNew()) {
		t.Fatalf("the offer outlived a look at the tab: %q", got)
	}
}

// TestCompactBarOpens checks the offer with the island hidden (§3.2 rule 5):
// it does not show the island, the user's "Open" does; the rest of the bar
// still shows it with the drawer open.
func TestCompactBarOpens(t *testing.T) {
	tx := locales.In("en")
	docked := func(now time.Time) *Model {
		m := labelTerminal(mainModel(t, "en", now, false))
		m.Panes.RightHidden = true
		m.Activity = append(m.Activity, newPreviewEntry())
		return m
	}
	t.Run("open", func(t *testing.T) {
		tt, m, _ := run(t, docked)
		tt.Frame()
		if !m.Panes.RightHidden {
			t.Fatal("the offer showed the island")
		}
		// The tab chosen was the same one, behind the hidden island.
		if got := tt.Texts(); !slices.Contains(got, tx.DrawerNewPreview("Search · tags")) {
			t.Fatalf("the bar says %q", got)
		}
		if err := tt.Click(tx.DrawerOpenNew()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if m.Panes.RightHidden || m.Right.Chosen != 0 || m.Drawer.Expanded || !tt.Focused(termLabel) {
			t.Fatalf("after Open: hidden %v, chosen %d, expanded %v, terminal focused %v",
				m.Panes.RightHidden, m.Right.Chosen, m.Drawer.Expanded, tt.Focused(termLabel))
		}
	})
	t.Run("expand", func(t *testing.T) {
		tt, m, _ := run(t, docked)
		tt.Frame()
		if err := tt.Click(tx.DrawerExpand()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if m.Panes.RightHidden || !m.Drawer.Expanded {
			t.Fatalf("hidden %v, expanded %v; want the island with the drawer open", m.Panes.RightHidden, m.Drawer.Expanded)
		}
	})
}

// TestBarOffersEachKind checks the words for each kind of content (§3.2
// rule 4), which go by the tab as it is now.
func TestBarOffersEachKind(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name string
		e    Activity
		want string
	}{
		{"preview", newPreviewEntry(), tx.DrawerNewPreview("Search · tags")},
		{"file", Activity{Session: "ph-atlas-1", Kind: ActFile, Title: "db.ts", Detail: "~/db.ts", TabID: "file-db"}, tx.DrawerNewFile("db.ts")},
		{"diff", Activity{Session: "ph-atlas-1", Kind: ActDiff, Count: 2, TabID: "diff-other"}, tx.DrawerNewChanges(2)},
		{"screenshot", Activity{Session: "ph-atlas-1", Kind: ActShot, TabID: "preview-search"}, tx.ActivityShot()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, m, _ := run(t, func(now time.Time) *Model {
				tc.e.Time = at(14, 9)
				m := offerModel(t, now, tc.e)
				m.Right.Tabs = append(m.Right.Tabs,
					RightTab{ID: "file-db", Kind: TabFile, Title: "db.ts", Agent: true, File: &File{}},
					RightTab{ID: "diff-other", Kind: TabDiff, Title: "other", Agent: true, Diff: searchDiff()})
				return m
			})
			tt.Frame()
			got := tt.Texts()
			if !slices.Contains(got, tc.want) || !slices.Contains(got, tx.DrawerOpenNew()) {
				t.Fatalf("want %q and %q in %q", tc.want, tx.DrawerOpenNew(), got)
			}
			if err := tt.Click(tx.DrawerOpenNew()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if id := m.Right.Tabs[m.Right.Chosen].ID; id != tc.e.TabID {
				t.Fatalf("showing %s, want %s", id, tc.e.TabID)
			}
		})
	}
}

// TestBarOffersOnlyWhatIsNew checks the cases with nothing to offer.
func TestBarOffersOnlyWhatIsNew(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name string
		edit func(m *Model)
	}{
		{"its tab in front", func(m *Model) { m.Right.Chosen = 0 }},
		{"its tab closed", func(m *Model) { m.Right.Tabs = m.Right.Tabs[1:]; m.Right.Chosen = 0 }},
		{"a newer entry", func(m *Model) {
			m.Activity = append(m.Activity, Activity{Time: at(14, 10), Session: "ph-atlas-1", Kind: ActNotify, Title: "done"})
		}},
		{"a failure", func(m *Model) {
			m.Activity = append(m.Activity, Activity{Time: at(14, 10), Session: "ph-atlas-1", Kind: ActPreview, Error: "load_failed"})
		}},
		{"a card first", func(m *Model) { m.Pending = []Request{tunnelRequest("en", time.Now())} }},
		{"a card elsewhere first", func(m *Model) {
			r := tunnelRequest("en", time.Now())
			r.Session = "ph-api-1"
			m.Pending = []Request{r}
		}},
		{"another session's", func(m *Model) { m.Activity[len(m.Activity)-1].Session = "ph-api-1" }},
		{"the settings page", func(m *Model) { m.Page = PageSettings }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, _, _ := run(t, func(now time.Time) *Model {
				m := offerModel(t, now, newPreviewEntry())
				tc.edit(m)
				return m
			})
			tt.Frame()
			if got := tt.Texts(); slices.Contains(got, tx.DrawerOpenNew()) {
				t.Fatalf("an offer in %q", got)
			}
		})
	}
}

// TestBarOfferOverSetup checks the offer before the first setup, which can
// wait for long, and the setup's line coming back with a look at the tab.
func TestBarOfferOverSetup(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := offerModel(t, now, newPreviewEntry())
		m.Setup = firstSetup()
		return m
	})
	tt.Frame()
	if !tt.HasText(tx.DrawerNewPreview("Search · tags")) || tt.HasText(tx.SetupBar(3)) {
		t.Fatalf("the bar says %q", tt.Texts())
	}
	if err := tt.Click(tx.DrawerOpenNew()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Right.Chosen != 0 || !tt.HasText(tx.SetupBar(3)) {
		t.Fatalf("chosen %d, the bar says %q", m.Right.Chosen, tt.Texts())
	}
}

// TestBarTimeIsOfItsLine checks that the time beside the line is the line's
// entry's, not that of another session's newer one.
func TestBarTimeIsOfItsLine(t *testing.T) {
	tt, _, _ := run(t, func(now time.Time) *Model {
		m := offerModel(t, now, newPreviewEntry())
		m.Activity = append(m.Activity, Activity{Time: at(16, 30), Session: "ph-api-1", Kind: ActNotify, Title: "elsewhere"})
		return m
	})
	tt.Frame()
	got := tt.Texts()
	if !slices.Contains(got, clock("en", at(14, 9))) || slices.Contains(got, clock("en", at(16, 30))) {
		t.Fatalf("the bar says %q", got)
	}
}
