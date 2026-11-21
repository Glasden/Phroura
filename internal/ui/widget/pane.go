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
	return ThreePaneIn(c, st, "", left, center, right)
}

// ThreePaneIn is ThreePane with the right island scope's: built anew, none
// of its elements' state kept, as scope changes. The center stays: the
// window's servers share it (ADR-0089).
func ThreePaneIn(c *ui.Context, st *Panes, scope string, left, center, right func(slot ui.Element)) ui.Element {
	suffix := ""
	if scope != "" {
		suffix = "\x00" + scope
	}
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
		r := ui.Box(c.Key("pane-right"+suffix)).Width(rw).Shrink(0).Hidden(st.RightHidden).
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
	h := ui.Box(c.Key(key)).Width(t.Layout.Gap).Shrink(0)
	g := gapGrip(c, t, h, ui.Horizontal, shown)
	if g.moving {
		*width = fit(g.start + g.moved*sign)
	}
	if g.double {
		*width = 0
	}
	return g.ended || g.double
}

// gripped is what the pointer did with a gap's handle in a frame: whether it
// holds the handle, and began to in this frame; where the drag started from
// and how far the pointer moved since along the handle's axis; whether that
// is a place to set, as moving says of paneDrag; whether a drag ended, and
// whether a double click came.
type gripped struct {
	held, began, moving, ended, double bool
	start, moved                       float32
}

// gapGrip makes h, a gap sized and placed by the caller, a handle moving along
// axis, shown at shown as the press finds it: the resize cursor, and the bar
// in its middle, not seen until hovered, in Border then and TextMuted while
// held (§2.2). It leaves the keyboard where it was, in the terminal, which a
// press on an element that takes no focus would otherwise clear.
func gapGrip(c *ui.Context, t *theme.Tokens, h ui.Element, axis ui.Orientation, shown float32) gripped {
	cursor := ui.CursorResizeEW
	if axis == ui.Vertical {
		cursor = ui.CursorResizeNS
	}
	h.KeepFocus().Cursor(cursor).AlignItems(ui.Center).Justify(ui.Center)
	d := ui.Local(h, "drag", func() paneDrag { return paneDrag{} })
	dx, dy, held := h.Dragged()
	along := dx
	if axis == ui.Vertical {
		along = dy
	}
	g := gripped{held: held}
	switch {
	case !held:
		d.active = false
	case !d.active:
		*d = paneDrag{active: true, start: shown, moved: along}
		g.began = true
	default:
		d.moved += along
	}
	g.start, g.moved, g.moving = d.start, d.moved, d.moving()
	_, _, g.ended = h.DragEnded()
	g.double = h.DoubleClicked()
	col := ui.Transparent
	switch {
	case held:
		col = t.Color.TextMuted
	case h.Hovered():
		col = t.Color.Border
	}
	h.Children(func() {
		bar := ui.Box(c).Radius(t.Radius.Pill).Background(col).Transition(t.Motion.Colors())
		if axis == ui.Vertical {
			bar.Height(2).WidthPercent(100)
		} else {
			bar.Width(2).HeightPercent(100)
		}
	})
	return g
}

// GapDrag is what the pointer did with a GapHandle in this frame.
type GapDrag struct {
	// Handle is the handle's element.
	Handle ui.Element
	// Held reports that the pointer presses the handle, and Began that the
	// press began in this frame: read there what Moved will count from.
	Held, Began bool
	// Moved is how far the pointer moved along the handle's axis since the
	// press, and Moving that it moved at all since: back where it started
	// (Moved 0) is a place to set too, as a press alone is not.
	Moved  float32
	Moving bool
	// Ended reports that a drag ended in this frame, a press that moved let
	// go: the time to save where it went.
	Ended bool
	// DoubleClicked reports a double click, which resets the gap by §2.3.
	DoubleClicked bool
}

// GapHandle builds a gap at the rectangle r of its parent as a handle moving
// along axis, as the panes' splitter and RowSplitter do the gaps they lie in:
// for a gap that the flow of its parent does not place, as between pane groups
// laid out flat (§2.3). Horizontal is a gap between two parts side by side.
// It reports what the pointer did and changes nothing itself.
func GapHandle(c *ui.Context, t *theme.Tokens, key string, axis ui.Orientation, r ui.Rect) GapDrag {
	h := ui.Box(c.Key(key)).Absolute().Left(r.X).Top(r.Y).Width(r.W).Height(r.H)
	g := gapGrip(c, t, h, axis, 0)
	return GapDrag{Handle: h, Held: g.held, Began: g.began, Moved: g.moved, Moving: g.moving, Ended: g.ended, DoubleClicked: g.double}
}

// RowSplitter builds a gap of height between two stacked parts as a handle,
// the sideways counterpart of the panes' splitter: dragging it calls set
// with the height the part above would reach from shown, its height now,
// and a double click calls set with 0, the default. It reports a height the
// user set, as a drag ends or a double click resets, to save it.
func RowSplitter(c *ui.Context, t *theme.Tokens, key string, height, shown float32, set func(float32)) bool {
	h := ui.Box(c.Key(key)).Height(height).Shrink(0)
	g := gapGrip(c, t, h, ui.Vertical, shown)
	if g.moving {
		// Never 0, which is the default's: the caller keeps its own least.
		set(max(g.start+g.moved, 1))
	}
	if g.double {
		set(0)
	}
	return g.ended || g.double
}
