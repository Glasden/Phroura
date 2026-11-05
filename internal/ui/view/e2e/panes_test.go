package e2e

import (
	"testing"
	"time"

	"phroura/internal/drive"
)

// input sends an event and waits for it to be drawn: a drop lands on what the
// frame before it built, and the next move has to find that frame there (S6).
func (w *window) input(events ...drive.Event) {
	w.T.Helper()
	for _, e := range events {
		if err := w.C.Input(e); err != nil {
			w.T.Fatal(err)
		}
		if err := w.C.Idle(5 * time.Second); err != nil {
			w.T.Fatal(err)
		}
	}
}

// pickTab takes a tab up and out of its bar, as the hand does (§9.12), and
// returns where the pointer is.
func (w *window) pickTab(s drive.Selector) (x, y float64) {
	w.T.Helper()
	x, y, ok := w.One(s).Center()
	if !ok {
		w.T.Fatal("the tab has no place")
	}
	y2 := y + 48
	w.input(
		drive.PointerMove(x, y),
		drive.Event{Type: "pointerDown", X: x, Y: y},
		drive.PointerMove(x, y+12),
		drive.PointerMove(x, y2),
	)
	return x, y2
}

// TestTabHandoff is a center tab going elsewhere in a real window, where the
// moves come one frame apart (§9.12, ADR-0015): out of its bar the zones show,
// Esc takes it back and the terminal never sees that Esc, and let go over an edge
// it makes a pane there.
func TestTabHandoff(t *testing.T) {
	tab := drive.ByLabelPrefix("ph-atlas-2 ").Role("tab")
	zone := drive.ByKey("drop-bottom")

	w := open(t, "main-bar", "-e2e.term")
	w.FocusOn("the terminal", isTerm)
	start := *w.One(tab).Bounds
	x, y := w.pickTab(tab)
	w.Shown("the zone at the bottom", zone)
	mark := w.App.Mark()
	w.Key("Escape")
	w.Gone("the zones, the drag taken back", zone)
	w.input(drive.Event{Type: "pointerUp", X: x, Y: y})
	if now := *w.One(tab).Bounds; now.Y != start.Y {
		t.Errorf("the tab is at %+v after Esc, was at %+v", now, start)
	}
	w.NoLog(mark, "terminal key", "Esc in a drag reached the terminal")

	// The terminal view is one here, so the pane it makes shows the drawn one.
	w = open(t, "main-bar")
	x, y = w.pickTab(tab)
	w.Shown("the zone at the bottom", zone)
	zx, zy, ok := w.One(zone).Center()
	if !ok {
		t.Fatal("the zone has no place")
	}
	w.input(drive.PointerMove((x+zx)/2, (y+zy)/2), drive.PointerMove(zx, zy), drive.PointerMove(zx+1, zy))
	// What the tab would take lights up, for a person to look at.
	if _, _, err := w.C.CaptureFile(outPath(t, "panes", "over-the-edge.png")); err != nil {
		t.Errorf("capturing: %v", err)
	}
	w.input(drive.Event{Type: "pointerUp", X: zx + 1, Y: zy})
	w.Gone("the zones, the drag over", zone)
	w.WaitFor("the tab in a pane below", func(tr *drive.Tree) bool {
		n, err := tr.One(tab)
		return err == nil && n.Bounds != nil && n.Bounds.Y > start.Y+100
	})
}
