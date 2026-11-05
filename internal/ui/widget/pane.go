package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
)

// Panes is the state of the window's three panes (docs/DESIGN.md §2.1,
// §2.2) that the settings keep: the widths the user dragged the left
// column and the right island to, zero for the defaults, and which of the
// two are hidden. A narrow window shows them narrower than the widths
// kept, which it shows again once it is wide enough. DiffList is the
// height the diff tabs' list of files was dragged to (§9.8), kept with
// them; ThreePane does not use it.
type Panes struct {
	Left, Right             float32
	DiffList                float32
	LeftHidden, RightHidden bool
}

// ThreePane lays out the window's three panes across the window's width:
// the left column, the terminal island taking the rest, and the right
// island, with the gaps of §2.1 between them and at the window's right
// edge, and at its left edge while the left column is hidden. Each
// function builds its pane in slot, which it styles (an island's
// background, corners and elevation) and gives its children.
//
// Dragging a gap resizes the pane beside it, a double click resets the
// pane to its default width. Changed on the returned row reports a width
// the user set, once the drag ends, to write into the settings. A hidden
// pane is still built, keeping its state; the right island's content fades
// in as it shows again. Hiding and showing are the user's to do (§2.2).
func ThreePane(c *ui.Context, st *Panes, left, center, right func(slot ui.Element)) ui.Element {
	t := theme.Of(c)
	l := t.Layout
	w, _ := c.Size()
	lw, rw := paneWidths(l, *st, w)
	changed := false
	row := ui.Row(c).Fill().AlignItems(ui.Stretch)
	row.Children(func() {
		left(ui.Box(c.Key("pane-left")).Width(lw).Shrink(0).Hidden(st.LeftHidden))
		if st.LeftHidden {
			ui.Box(c.Key("gap-left")).Width(l.Gap).Shrink(0)
		} else {
			fit := func(v float32) float32 {
				room := w - rw - paneGaps(l, *st) - l.CenterMin
				return max(l.Sidebar.Min, min(v, l.Sidebar.Max, room))
			}
			changed = splitter(c, t, "split-left", lw, 1, fit, &st.Left) || changed
		}

		center(ui.Box(c.Key("pane-center")).Grow(1).Shrink(1).MinWidth(0))

		if !st.RightHidden {
			fit := func(v float32) float32 {
				room := w - lw - paneGaps(l, *st) - l.CenterMin
				return max(l.RightPane.Min, min(v, rightMax(l, w), room))
			}
			changed = splitter(c, t, "split-right", rw, -1, fit, &st.Right) || changed
		}
		fade := float32(0)
		if st.RightHidden {
			fade = 1
		}
		r := ui.Box(c.Key("pane-right")).Width(rw).Shrink(0).Hidden(st.RightHidden).
			AnimatePose(ui.Pose{Fade: fade}, ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease})
		right(r)
		ui.Box(c.Key("gap-right")).Width(l.Gap).Shrink(0)
	})
	if changed {
		row.SetChanged()
	}
	return row
}

// RightPaneWidth is the width the right island shows at in a window w wide,
// or would show at while it is hidden.
func RightPaneWidth(c *ui.Context, st Panes, w float32) float32 {
	st.RightHidden = false
	_, right := paneWidths(theme.Of(c).Layout, st, w)
	return right
}

// CenterWidth returns the terminal area width using ThreePane's allocation.
func CenterWidth(c *ui.Context, st Panes, w float32) float32 {
	l := theme.Of(c).Layout
	left, right := paneWidths(l, st, w)
	return max(w-left-right-paneGaps(l, st), 0)
}

// paneWidths returns the widths the left column and the right island show
// in a window w wide: the widths kept, or the defaults, within their
// ranges, the right island at most RightPaneMaxFraction of the window;
// then, while the terminal island would be narrower than CenterMin, the
// right island narrower, and then the left column, down to their Min.
// A hidden pane is 0 wide.
func paneWidths(l theme.Layout, st Panes, w float32) (left, right float32) {
	if !st.LeftHidden {
		left = clampWidth(st.Left, l.Sidebar.Default, l.Sidebar.Min, l.Sidebar.Max)
	}
	if !st.RightHidden {
		right = clampWidth(st.Right, l.RightPane.Default, l.RightPane.Min, rightMax(l, w))
	}
	short := l.CenterMin - (w - left - right - paneGaps(l, st))
	if short > 0 && right > 0 {
		cut := min(short, right-l.RightPane.Min)
		right -= cut
		short -= cut
	}
	if short > 0 && left > 0 {
		left -= min(short, left-l.Sidebar.Min)
	}
	return left, right
}

// paneGaps is the width of the gaps: one left of the terminal island,
// beside the left column or at the window's edge, and one at the window's
// right edge, with one more before the right island while it shows.
func paneGaps(l theme.Layout, st Panes) float32 {
	if st.RightHidden {
		return 2 * l.Gap
	}
	return 3 * l.Gap
}

// rightMax is the right island's widest in a window w wide.
func rightMax(l theme.Layout, w float32) float32 {
	return max(l.RightPane.Min, w*l.RightPaneMaxFraction)
}

func clampWidth(v, def, lo, hi float32) float32 {
	if v == 0 {
		v = def
	}
	return max(lo, min(v, hi))
}

// paneDrag is a splitter's drag under way: the width it started from and
// how far the pointer moved since, toward widening the pane.
type paneDrag struct {
	active bool
	left   bool // it moved: back where it started is then a place to set too
	start  float32
	moved  float32
}

// moving reports whether the drag is to set a size: a press alone leaves the
// default as it is.
func (d *paneDrag) moving() bool {
	d.left = d.left || d.moved != 0
	return d.active && d.left
}

// splitter builds the gap beside a pane shown wide as a handle: dragging
// it sets *width within fit, sign saying which way widens the pane (-1
// for one on the right); a double click sets it to 0, the default. It
// reports a width the user set, as a drag ends or a double click resets.
func splitter(c *ui.Context, t *theme.Tokens, key string, shown, sign float32, fit func(float32) float32, width *float32) bool {
	h := ui.Box(c.Key(key)).Width(t.Layout.Gap).Shrink(0).Cursor(ui.CursorResizeEW).
		AlignItems(ui.Center).Justify(ui.Center)
	d := ui.Local(h, "drag", func() paneDrag { return paneDrag{} })
	dx, _, held := h.Dragged()
	set := false
	switch {
	case !held:
		d.active = false
	case !d.active:
		*d = paneDrag{active: true, start: shown, moved: dx * sign}
	default:
		d.moved += dx * sign
	}
	if d.moving() {
		*width = fit(d.start + d.moved)
	}
	if _, _, ended := h.DragEnded(); ended {
		set = true
	}
	if h.DoubleClicked() {
		*width = 0
		set = true
	}
	bar := ui.Transparent
	switch {
	case held:
		bar = t.Color.TextMuted
	case h.Hovered():
		bar = t.Color.Border
	}
	h.Children(func() {
		ui.Box(c).Width(2).HeightPercent(100).Radius(t.Radius.Pill).Background(bar).Transition(t.Motion.Colors())
	})
	return set
}

// RowSplitter builds a gap of height between two stacked parts as a handle,
// the sideways counterpart of the panes' splitter: dragging it calls set
// with the height the part above would reach from shown, its height now,
// and a double click calls set with 0, the default. It reports a height the
// user set, as a drag ends or a double click resets, to save it. It takes
// no focus, as the panes' does not: resizing leaves the keyboard where it
// was, in the terminal.
func RowSplitter(c *ui.Context, t *theme.Tokens, key string, height, shown float32, set func(float32)) bool {
	h := ui.Box(c.Key(key)).Height(height).Shrink(0).Cursor(ui.CursorResizeNS).
		AlignItems(ui.Center).Justify(ui.Center)
	d := ui.Local(h, "drag", func() paneDrag { return paneDrag{} })
	_, dy, held := h.Dragged()
	done := false
	switch {
	case !held:
		d.active = false
	case !d.active:
		*d = paneDrag{active: true, start: shown, moved: dy}
	default:
		d.moved += dy
	}
	if d.moving() {
		// Never 0, which is the default's: the caller keeps its own least.
		set(max(d.start+d.moved, 1))
	}
	if _, _, ended := h.DragEnded(); ended {
		done = true
	}
	if h.DoubleClicked() {
		set(0)
		done = true
	}
	bar := ui.Transparent
	switch {
	case held:
		bar = t.Color.TextMuted
	case h.Hovered():
		bar = t.Color.Border
	}
	h.Children(func() {
		ui.Box(c).Height(2).WidthPercent(100).Radius(t.Radius.Pill).Background(bar).Transition(t.Motion.Colors())
	})
	return done
}
