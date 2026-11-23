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

// stirring reports whether the progress on e moves in this frame, or came to
// rest in it: what is after it follows it until then. Not by the value alone:
// in a frame exactly at the end, it is there, but not yet at rest, which it
// comes to in the next.
func stirring(e ui.Element) bool {
	return !e.Settled(sideFoldKey{}) || e.Arrived(sideFoldKey{})
}

// foldOf returns the fold open, its progress kept on e, which needs the same
// identity from frame to frame.
func foldOf(t *theme.Tokens, e ui.Element, open bool) sideFold {
	to := float32(0)
	if open {
		to = 1
	}
	p := e.AnimateTo(sideFoldKey{}, to, ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease})
	return sideFold{open: open, progress: p, moving: stirring(e)}
}

// body builds what folds while it is open or on its way, keyed by key among
// its parent's children, which are gap apart: a column of what build builds
// in it, gap apart too, which it returns, not Valid while the fold is closed. Its
// content keeps its layout as it folds, clipped, so nothing in it squeezes;
// the gap above it folds with it, lest it come at once as the fold starts to
// open and go only as it ends closing.
func (f sideFold) body(c *ui.Context, key any, gap float32, build func(in ui.Element)) ui.Element {
	if !f.open && f.progress == 0 {
		return ui.Element{}
	}
	clip := ui.Column(c.Key(key)).Shrink(0).Margin(-gap, 0, 0, 0)
	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column(c).Shrink(0).Padding(gap, 0, 0, 0).Gap(gap)
		inner.Children(func() { build(inner) })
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

// sideItem is an item of a list in a project's card (§9.13): a session's row,
// a worktree's label, the history's line, one of the history's rows. build
// builds it, live while it is in the list; once it is gone it folds away
// built as it last was, and does nothing.
type sideItem struct {
	key   any
	build func(c *ui.Context, t *theme.Tokens, nav *listNav, live bool)
}

// sideList is what a list of sideItems keeps from frame to frame: its items
// as the last frame showed them, the gone ones folding away among them, and
// how each was last built.
type sideList struct {
	order []any
	last  map[any]sideItem
	built bool
}

// sideListKey keys a list's sideList on the column holding it.
type sideListKey struct{}

// sideItems builds items in list, the column holding them, each gap under
// what is before it, and each a fold of its own (§9, §9.13): one coming
// unfolds from nothing, one gone folds away where it was, and those after it
// follow frame by frame, the card around them growing and shrinking with
// them; at once where motion is reduced. An Enter and an Exit of their own
// could not have the card follow: one going folded where it was, under its
// siblings, taking no room, and the card's edge jumped to where it ends.
// Items moved among the others, none coming or going before them, slide
// there over Motion.Move. It reports whether one comes or goes.
func sideItems(c *ui.Context, t *theme.Tokens, list ui.Element, gap float32, items []sideItem, nav *listNav) bool {
	s := ui.Local(list, sideListKey{}, func() sideList { return sideList{last: map[any]sideItem{}} })
	live := make(map[any]bool, len(items))
	for _, it := range items {
		live[it.key] = true
	}
	// One gone stays after the one before it that is still there.
	was := make(map[any]bool, len(s.order))
	var head []any
	after := map[any][]any{}
	var prev any
	for _, k := range s.order {
		was[k] = true
		switch {
		case live[k]:
			prev = k
		case prev == nil:
			head = append(head, k)
		default:
			after[prev] = append(after[prev], k)
		}
	}
	type entry struct {
		it   sideItem
		live bool
	}
	seq := make([]entry, 0, len(items)+len(s.order))
	gone := func(keys []any) {
		for _, k := range keys {
			seq = append(seq, entry{s.last[k], false})
		}
	}
	gone(head)
	for _, it := range items {
		seq = append(seq, entry{it, true})
		gone(after[it.key])
	}
	a := ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease}
	order := make([]any, 0, len(seq))
	moving := false
	for _, e := range seq {
		k := e.it.key
		w := ui.Column(c.Key(k)).Shrink(0)
		if !moving {
			w.Transition(t.Motion.Move())
		}
		to := float32(0)
		if e.live {
			to = 1
			if s.built && !was[k] {
				// It comes, from nothing; a list built anew, as a fold
				// opening, shows its items as they are.
				w.Jump(sideFoldKey{}, 0)
			}
		}
		p := w.AnimateTo(sideFoldKey{}, to, a)
		if stirring(w) {
			moving = true
		}
		if !e.live && p == 0 {
			continue
		}
		n := nav
		if !e.live {
			n = &listNav{}
			// Gone, it takes no pointer: what it was is not there to act on.
			w.IgnoreInput(true)
		}
		build, lv := e.it.build, e.live
		var in ui.Element
		w.Children(func() {
			in = ui.Column(c).Shrink(0).Padding(gap, 0, 0, 0)
			in.Children(func() { build(c, t, n, lv) })
		})
		if p < 1 {
			// The height it had in the last frame, 0 as it comes.
			w.ClipY().Height(p * in.LayoutBounds().H)
			in.Opacity(p)
		}
		order = append(order, k)
		if e.live {
			s.last[k] = e.it
		}
	}
	kept := make(map[any]bool, len(order))
	for _, k := range order {
		kept[k] = true
	}
	for k := range s.last {
		if !kept[k] {
			delete(s.last, k)
		}
	}
	s.order, s.built = order, true
	return moving
}
