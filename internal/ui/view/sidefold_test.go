package view

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// animatedRun is run with animations on.
func animatedRun(t *testing.T, build func(now time.Time) *Model) (*ui.Tester, *Model, *theme.Tokens) {
	t.Helper()
	var m *Model
	var tok *theme.Tokens
	tt := uitest.New(t, en, 1440, 900, func(c *ui.Context, tk *theme.Tokens) {
		if m == nil {
			m = build(c.Now())
		}
		tok = tk
		Window(c, m)
	}, uitest.Animated())
	tt.Advance(time.Second)
	return tt, m, tok
}

// §9.13: what a header of the left column folds goes as one piece, clipped,
// and what is after it follows it frame by frame: a project's card, its
// history, a server's section; and so does a row coming to a card or going
// from it, the card growing and shrinking with it. Halfway, the next card's
// header and the next server's are where the fold has got to, by the curve
// of Motion.Base: not already where they end, as the next server's was, nor
// trailing behind; and the rows folding keep their size and place, rather
// than each folding where it is.
func TestSidebarFolds(t *testing.T) {
	tx := locales.In("en")
	find := func(t *testing.T, tt *ui.Tester, s string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("no %q", s)
		}
		return r
	}
	// top is where the element labeled s shows.
	top := func(t *testing.T, tt *ui.Tester, s string) func() float32 {
		return func() float32 { return find(t, tt, s).Y }
	}
	// edge is where the bottom of the card headed by the name header shows:
	// how far down its background goes in its padding, left of its rows.
	edge := func(t *testing.T, tt *ui.Tester, header string) func() float32 {
		return func() float32 {
			r := find(t, tt, header)
			img := tt.Image()
			x, y := int(r.X-theme.Space(2))-2, int(r.Y)+2
			card := img.RGBAAt(x, y)
			near := func(a, b uint8) bool { return a-b < 3 || b-a < 3 }
			for ; y < img.Bounds().Dy(); y++ {
				p := img.RGBAAt(x, y)
				if !near(p.R, card.R) || !near(p.G, card.G) || !near(p.B, card.B) {
					break
				}
			}
			return float32(y)
		}
	}
	// check makes change, which folds, unfolds, adds or takes away something
	// above where at measures, and checks where that is halfway, by the curve;
	// then halfway runs, if it is not nil.
	check := func(t *testing.T, tt *ui.Tester, tok *theme.Tokens, what string, at func() float32, change, halfway func()) {
		t.Helper()
		half := tok.Motion.Base.Duration / 2
		from := at()
		change()
		tt.Frame()
		tt.Advance(half)
		mid := at()
		if halfway != nil {
			halfway()
		}
		tt.Advance(time.Second)
		to := at()
		if from == to {
			t.Fatalf("%s stayed at %v", what, from)
		}
		// What folds, the gap above it with it, goes by the curve.
		if want := from + tok.Motion.Base.Ease(.5)*(to-from); math.Abs(float64(mid-want)) > 1.5 {
			t.Errorf("halfway %s is at %v, want %v (from %v to %v)", what, mid, want, from, to)
		}
	}

	t.Run("project", func(t *testing.T) {
		tt, m, tok := animatedRun(t, func(now time.Time) *Model { return mainModel(t, "en", now, false) })
		next := tx.GroupCollapse("atlas-api")
		row := find(t, tt, "ph-atlas-2")
		check(t, tt, tok, next, top(t, tt, next), func() { m.Groups[0].Collapsed = true }, nil)
		// Back again, and halfway the row in it is where it was, as high.
		check(t, tt, tok, next, top(t, tt, next), func() { m.Groups[0].Collapsed = false }, func() {
			if r, ok := tt.Find("ph-atlas-2"); !ok || r.Y != row.Y || r.H != row.H {
				t.Errorf("halfway open, the row is at %+v (found %v), want %+v", r, ok, row)
			}
		})
	})
	t.Run("history", func(t *testing.T) {
		tt, _, tok := animatedRun(t, func(now time.Time) *Model { return mainModel(t, "en", now, false) })
		check(t, tt, tok, "atlas-api", top(t, tt, tx.GroupCollapse("atlas-api")), func() {
			if err := tt.Click(tx.SidebarHistory(3)); err != nil {
				t.Fatal(err)
			}
		}, nil)
	})
	t.Run("server", func(t *testing.T) {
		tt, _, tok := animatedRun(t, func(now time.Time) *Model { return serversModel(t, "en", now) })
		check(t, tt, tok, "build-sg", top(t, tt, tx.GroupCollapse("build-sg")), func() {
			if err := tt.Click(tx.GroupCollapse("dev-hk")); err != nil {
				t.Fatal(err)
			}
		}, nil)
		check(t, tt, tok, "build-sg", top(t, tt, tx.GroupCollapse("build-sg")), func() {
			if err := tt.Click(tx.GroupExpand("dev-hk")); err != nil {
				t.Fatal(err)
			}
		}, nil)
	})
	shell := func(name string) widget.Session {
		return widget.Session{Name: name, Icon: icons.SquareTerminal, State: widget.SessionShell}
	}
	t.Run("rows", func(t *testing.T) {
		tt, m, tok := animatedRun(t, func(now time.Time) *Model { return mainModel(t, "en", now, false) })
		next := tx.GroupCollapse("atlas-api")
		g := &m.Groups[0]
		card := edge(t, tt, tx.GroupCollapse("atlas-web"))
		add := func() { g.Sessions = append(g.Sessions, shell("ph-atlas-3")) }
		close := func() {
			g.Sessions = slices.DeleteFunc(g.Sessions, func(s widget.Session) bool { return s.Name == "ph-atlas-3" })
		}
		check(t, tt, tok, next, top(t, tt, next), add, nil)
		if !tt.HasText("ph-atlas-3") {
			t.Fatal("the new row does not show")
		}
		// Closed, the row folds away as it was, the next card following.
		check(t, tt, tok, next, top(t, tt, next), close, nil)
		// The card's own edge goes with the row, rather than jump to where
		// it ends.
		check(t, tt, tok, "the card's edge", card, add, nil)
		check(t, tt, tok, "the card's edge", card, close, nil)
		if tt.HasText("ph-atlas-3") {
			t.Fatal("the closed row stays")
		}
	})
	t.Run("first row", func(t *testing.T) {
		tt, m, tok := animatedRun(t, func(now time.Time) *Model {
			m := mainModel(t, "en", now, false)
			projectsModel("en", m)
			return m
		})
		// atlas-docs has nothing in it: its first session comes, and goes.
		docs := &m.Groups[2]
		next, card := top(t, tt, tx.GroupCollapse("infra")), edge(t, tt, tx.GroupCollapse("atlas-docs"))
		check(t, tt, tok, "infra", next, func() { docs.Sessions = []widget.Session{shell("ph-docs-1")} }, nil)
		check(t, tt, tok, "infra", next, func() { docs.Sessions = nil }, nil)
		check(t, tt, tok, "atlas-docs's edge", card, func() { docs.Sessions = []widget.Session{shell("ph-docs-1")} }, nil)
		check(t, tt, tok, "atlas-docs's edge", card, func() { docs.Sessions = nil }, nil)
	})
	t.Run("server rows", func(t *testing.T) {
		tt, m, tok := animatedRun(t, func(now time.Time) *Model { return serversModel(t, "en", now) })
		g := &m.Groups[0]
		check(t, tt, tok, "build-sg", top(t, tt, tx.GroupCollapse("build-sg")), func() { g.Sessions = append(g.Sessions, shell("ph-atlas-3")) }, nil)
	})
	t.Run("reduced", func(t *testing.T) {
		tt, m, _ := run(t, func(now time.Time) *Model { return mainModel(t, "en", now, false) })
		from := find(t, tt, tx.GroupCollapse("atlas-api")).Y
		m.Groups[0].Collapsed = true
		tt.Frame()
		at := find(t, tt, tx.GroupCollapse("atlas-api")).Y
		tt.Advance(time.Second)
		if to := find(t, tt, tx.GroupCollapse("atlas-api")).Y; at != to || at == from {
			t.Errorf("with motion reduced the next card went from %v to %v, then %v: want at once", from, at, to)
		}
	})
}
