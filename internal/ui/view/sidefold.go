package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// sideFold is how far a part of the left column that folds under its header
// is open (§9, §9.13): a project's sessions and history under its card's
// header, the history's rows under its line, a server's section under its
// header. It grows into view and folds back over Motion.Base as one piece,
// clipped at its bottom edge and fading, the rest of the column moving with it
// frame by frame, as the Chat's folds do (§9.20); at once where motion is
// reduced. Its rows going each with its own Exit folded each where it was, all
// at once, and what came after a server's section, holding no transition of
// its own, jumped to where it ends.
type sideFold struct {
	open     bool
	progress float32
	// moving: it is on its way, or got there in this frame. Meanwhile the
	// items after it in its list follow the layout as it is (Motion.Follow).
	moving bool
}

// sideFoldKey keys a fold's progress on the element that holds it.
type sideFoldKey struct{}

// foldBody keys what folds among the children of the element it folds in.
type foldBody struct{}

// foldOf returns the fold open, its progress kept on e, which needs the same
// identity from frame to frame.
func foldOf(t *theme.Tokens, e ui.Element, open bool) sideFold {
	to := float32(0)
	if open {
		to = 1
	}
	p := e.AnimateTo(sideFoldKey{}, to, ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease})
	return sideFold{open: open, progress: p, moving: p != to || e.Arrived(sideFoldKey{})}
}

// body builds what folds while it is open or on its way, keyed by key among
// its parent's children, which are gap apart: a column of what build builds,
// gap apart too, which it returns, not Valid while the fold is closed. Its
// content keeps its layout as it folds, clipped, so nothing in it squeezes;
// the gap above it folds with it, lest it come at once as the fold starts to
// open and go only as it ends closing.
func (f sideFold) body(c *ui.Context, key any, gap float32, build func()) ui.Element {
	if !f.open && f.progress == 0 {
		return ui.Element{}
	}
	clip := ui.Column(c.Key(key)).Shrink(0).Margin(-gap, 0, 0, 0)
	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column(c).Shrink(0).Padding(gap, 0, 0, 0).Gap(gap)
		inner.Children(build)
	})
	if f.progress < 1 {
		// The height it had in the last frame, which is 0 as it starts to open.
		clip.ClipY().Height(f.progress * inner.LayoutBounds().H)
		inner.Opacity(f.progress)
	}
	return inner
}

// foldChevron is a fold's chevron in the left column, in col, turned from
// right to down as far as the fold is open, as the Chat's are (§9.20).
func foldChevron(c *ui.Context, t *theme.Tokens, f sideFold, col ui.Color) {
	ui.Box(c).Shrink(0).TextColor(col).Children(func() {
		icons.Icon(c, icons.ChevronRight, t.Icon.Small).Rotate(90 * f.progress)
	})
}
