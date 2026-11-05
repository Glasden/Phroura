package view

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// termLabel names the fake terminal, for the tests to find where the focus
// is.
const termLabel = "terminal"

// slotLabel names the slot the view gives the terminal.
const slotLabel = "terminal slot"

// labelTerminal makes m's terminal an element in its slot, as the real one
// is, named termLabel, which a click gives the focus.
func labelTerminal(m *Model) *Model {
	draw := m.Terminal
	m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
		var v ui.Element
		slot.Label(slotLabel).Children(func() {
			v = draw(c, ui.Box(c).Fill(), session).Label(termLabel).Focusable()
		})
		return v
	}
	return m
}

// TestDrawerFocus checks where the focus goes as the user expands and
// collapses the drawer (DESIGN §8 rule 6): into it, where Esc collapses it,
// and back to the terminal. The bar the user clicks has the focus and is
// gone in the next frame; without this the focus lands on nothing, and
// Esc and typing go nowhere (seen on the Windows desktop).
func TestDrawerFocus(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return labelTerminal(mainModel(t, "en", now, false)) })
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("the terminal has not the focus as the window opens")
	}

	if err := tt.Click(tx.DrawerExpand()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !m.Drawer.Expanded || !tt.Focused(tx.DrawerCollapse()) {
		t.Fatalf("expanded %v, collapse button focused %v; want both", m.Drawer.Expanded, tt.Focused(tx.DrawerCollapse()))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if m.Drawer.Expanded || !tt.Focused(termLabel) {
		t.Fatalf("expanded %v, terminal focused %v after Esc; want collapsed, focused", m.Drawer.Expanded, tt.Focused(termLabel))
	}

	// Collapsing with the pointer, on the scrim over the island.
	expand := func() {
		t.Helper()
		if err := tt.Click(tx.DrawerExpand()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if !m.Drawer.Expanded {
			t.Fatal("the drawer did not expand")
		}
	}
	expand()
	x, y := 1440-40, 120 // in the right island, above the drawer
	tt.ClickAt(float32(x), float32(y))
	tt.Frame()
	tt.Frame()
	if m.Drawer.Expanded || !tt.Focused(termLabel) {
		t.Errorf("expanded %v, terminal focused %v after the scrim; want collapsed, focused", m.Drawer.Expanded, tt.Focused(termLabel))
	}

	// A click in the drawer off its controls leaves the focus on nothing;
	// Esc still collapses it (seen on the Windows desktop).
	expand()
	if err := tt.Click(tx.DrawerTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.Focused(tx.DrawerCollapse()) || tt.Focused(termLabel) {
		t.Fatal("a click on the drawer's title left the focus on a control")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if m.Drawer.Expanded || !tt.Focused(termLabel) {
		t.Errorf("expanded %v, terminal focused %v after Esc on nothing; want collapsed, focused", m.Drawer.Expanded, tt.Focused(termLabel))
	}

	// With the drawer expanded and the terminal clicked, Esc is the
	// terminal's: it interrupts the agent.
	expand()
	if err := tt.Click(termLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !m.Drawer.Expanded || !tt.Focused(termLabel) {
		t.Errorf("expanded %v, terminal focused %v after Esc in the terminal; want expanded, focused", m.Drawer.Expanded, tt.Focused(termLabel))
	}
}

// TestCardFocus checks that deciding on a card gives the focus back to
// where the user works when the card goes with it: the terminal, or the
// expanded drawer.
func TestCardFocus(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name     string
		expanded bool
		want     string
	}{
		{"peek", false, termLabel},
		{"expanded", true, tx.DrawerCollapse()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, m, tok := run(t, func(now time.Time) *Model {
				m := labelTerminal(mainModel(t, "en", now, true))
				m.Drawer.Expanded = tc.expanded
				m.Do = func(a Action) {
					if a.Kind == DoAllow {
						m.Pending = nil
					}
				}
				return m
			})
			tt.Advance(tok.Card.ArmDelay)
			tt.Frame()
			if err := tt.Click(tx.CardAllow()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Frame()
			if len(m.Pending) != 0 {
				t.Fatalf("%d pending, want the request decided", len(m.Pending))
			}
			if !tt.Focused(tc.want) {
				t.Errorf("the focus is not on %q", tc.want)
			}
		})
	}
}

// TestTerminalPadding checks that a click on the terminal's padding gives
// it the focus: the padding is the terminal's own, not the island's (seen
// on the Windows desktop, where a click there left the focus on nothing).
func TestTerminalPadding(t *testing.T) {
	tx := locales.In("en")
	tt, m, tok := run(t, func(now time.Time) *Model { return labelTerminal(mainModel(t, "en", now, false)) })
	tt.Frame()
	if err := tt.Click(tx.DrawerExpand()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !m.Drawer.Expanded || tt.Focused(termLabel) {
		t.Fatal("want the drawer expanded, with the focus")
	}
	r, ok := tt.Find(termLabel)
	s, _ := tt.Find(slotLabel)
	if !ok || r != s {
		t.Fatalf("the terminal at %v, its slot at %v; want it filling the slot, padding itself", r, s)
	}
	tt.ClickAt(r.X+tok.Layout.TerminalPadding.X/2, r.Y+r.H/2)
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Error("a click on the terminal's padding left the focus off it")
	}
}

// TestWithdrawnCardKeepsFocusOff checks that a card the agent takes back
// with the focus in it, as the user types a secret, leaves the focus on
// nothing: in the terminal, the rest of the secret would go to the agent
// (AGENTS.md invariants 3 and 4).
func TestWithdrawnCardKeepsFocusOff(t *testing.T) {
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := labelTerminal(mainModel(t, "en", now, false))
		for _, r := range cardRequests("en", now) {
			if r.ID == "secret" {
				m.Pending = []Request{r}
			}
		}
		return m
	})
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	// The user name's field, left of its eye: the name shows above it
	// too, and its value is masked.
	eye, ok := tt.Find(locales.In("en").SecretReveal())
	if !ok {
		t.Fatalf("no secret field in %q", tt.Texts())
	}
	tt.ClickAt(eye.X-40, eye.Y+eye.H/2)
	tt.Frame()
	if !tt.Focused("ATLAS_STAGING_DB_USER") {
		t.Fatal("the secret's field has not the focus")
	}
	m.Pending = nil // the agent cancels the request
	tt.Frame()
	tt.Frame()
	tt.Type("hunter2")
	tt.Frame()
	if tt.Focused(termLabel) {
		t.Error("the terminal took the focus from the withdrawn card")
	}
}

// TestNoFocusLeftWaiting checks the island opened from the status bar with
// no tab chosen, where the activity fills it and the drawer has no
// collapse button: the focus goes to the terminal, and no request for the
// button waits to be granted when an agent's first tab would show it
// (AGENTS.md invariant 4). Chosen past the last tab, as with no tabs, is
// none, and stays so as the tab comes (§3.2 rule 4).
func TestNoFocusLeftWaiting(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := labelTerminal(mainModel(t, "en", now, false))
		m.Right.Tabs, m.Right.Chosen = nil, 0
		m.Panes.RightHidden = true
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.DrawerExpand()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.drawerMode() != drawerFull || !tt.Focused(termLabel) {
		t.Fatalf("drawer %d, terminal focused %v; want full, focused", m.drawerMode(), tt.Focused(termLabel))
	}
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "admin", Kind: TabPreview, Title: "Admin", Agent: true,
		Preview: &Preview{URL: "http://localhost:3000/admin", Remote: 3000}})
	tt.Frame()
	tt.Frame()
	if m.drawerMode() != drawerFull || !tt.Focused(termLabel) {
		t.Errorf("after the agent's tab: drawer %d, terminal focused %v; want full, focused", m.drawerMode(), tt.Focused(termLabel))
	}
}

// TestLaterFocus checks that putting a card off gives the focus back to
// the terminal.
func TestLaterFocus(t *testing.T) {
	tx := locales.In("en")
	tt, m, tok := run(t, func(now time.Time) *Model { return labelTerminal(mainModel(t, "en", now, true)) })
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	if err := tt.Click(tx.CardLater()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.drawerMode() != drawerBar || !tt.Focused(termLabel) {
		t.Errorf("drawer %d, terminal focused %v; want the bar, focused", m.drawerMode(), tt.Focused(termLabel))
	}
}
