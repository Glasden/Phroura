package view

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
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
// history, a server's section. Halfway, the next card's header and the next
// server's are where the fold has got to, by the curve of Motion.Base: not
// already where they end, as the next server's was, nor trailing behind; and
// the rows folding keep their size and place, rather than each folding where
// it is.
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
	// check makes change, which folds or unfolds something above below, and
	// checks where below shows halfway; then halfway runs, if it is not nil.
	check := func(t *testing.T, tt *ui.Tester, tok *theme.Tokens, below string, change, halfway func()) {
		t.Helper()
		half := tok.Motion.Base.Duration / 2
		from := find(t, tt, below).Y
		change()
		tt.Frame()
		tt.Advance(half)
		mid := find(t, tt, below).Y
		if halfway != nil {
			halfway()
		}
		tt.Advance(time.Second)
		to := find(t, tt, below).Y
		if from == to {
			t.Fatalf("%q stayed at %v", below, from)
		}
		// What folds, the gap above it with it, goes by the curve.
		if want := from + tok.Motion.Base.Ease(.5)*(to-from); math.Abs(float64(mid-want)) > 1 {
			t.Errorf("halfway %q is at %v, want %v (from %v to %v)", below, mid, want, from, to)
		}
	}

	t.Run("project", func(t *testing.T) {
		tt, m, tok := animatedRun(t, func(now time.Time) *Model { return mainModel(t, "en", now, false) })
		next := tx.GroupCollapse("atlas-api")
		row := find(t, tt, "ph-atlas-2")
		check(t, tt, tok, next, func() { m.Groups[0].Collapsed = true }, nil)
		// Back again, and halfway the row in it is where it was, as high.
		check(t, tt, tok, next, func() { m.Groups[0].Collapsed = false }, func() {
			if r, ok := tt.Find("ph-atlas-2"); !ok || r.Y != row.Y || r.H != row.H {
				t.Errorf("halfway open, the row is at %+v (found %v), want %+v", r, ok, row)
			}
		})
	})
	t.Run("history", func(t *testing.T) {
		tt, _, tok := animatedRun(t, func(now time.Time) *Model { return mainModel(t, "en", now, false) })
		check(t, tt, tok, tx.GroupCollapse("atlas-api"), func() {
			if err := tt.Click(tx.SidebarHistory(3)); err != nil {
				t.Fatal(err)
			}
		}, nil)
	})
	t.Run("server", func(t *testing.T) {
		tt, _, tok := animatedRun(t, func(now time.Time) *Model { return serversModel(t, "en", now) })
		check(t, tt, tok, tx.GroupCollapse("build-sg"), func() {
			if err := tt.Click(tx.GroupCollapse("dev-hk")); err != nil {
				t.Fatal(err)
			}
		}, nil)
		check(t, tt, tok, tx.GroupCollapse("build-sg"), func() {
			if err := tt.Click(tx.GroupExpand("dev-hk")); err != nil {
				t.Fatal(err)
			}
		}, nil)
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
