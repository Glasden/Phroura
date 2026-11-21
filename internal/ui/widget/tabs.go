package widget

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// Tab is one tab of a tab bar (docs/DESIGN.md §9.11.1, §9.12).
type Tab struct {
	Icon icons.Name // 0 for none
	// Title is shown as it is: make text from an agent safe and short
	// first (textsafe.Line, 24 runes for a preview, §9.11.1).
	Title string
	// Server names the tab's server while the window has several (ADR-0089
	// §8), made safe as Title: before the title in TextMuted; a compact tab's
	// tooltip and label begin with it.
	Server string
	// Pending marks a terminal tab whose session waits for you with an
	// AccentDot before the title (§5.3).
	Pending bool
	// Agent marks a tab an agent opened with a TextMuted dot after the
	// title (§8 rule 7).
	Agent bool
	// Unsaved marks a tab whose file has changes not saved yet with a
	// TextSecondary dot before the title: it is the user's own doing, not
	// something waiting for them (§5.3).
	Unsaved bool
	// Pinned shows a pin after the title: agents replace no pinned tab.
	Pinned bool
	// Closable gives the tab a × button, which shows while the tab is
	// hovered or chosen, and lets a middle click close it.
	Closable bool
	// Movable lets the user drag the tab to another place among the
	// bar's movable tabs (§9.12): TabStripResult.MoveFrom and MoveTo say
	// where, and Moved moves it.
	Movable bool
	// ID tells the tab from the bar's others from frame to frame, unique
	// among them: as the tabs move, what the tab's element keeps, as the
	// way it is going, goes with it. Give a movable tab one: without, a
	// tab is told by its place, and a move jumps rather than glides.
	ID string
	// Menu is the tab's context menu (§9.16), nil for none.
	Menu []MenuItem
}

// TabBar builds a tab bar Height.TabBar high choosing *selected among
// tabs, scrolling sideways when they do not fit, and returns it with the
// index of a tab the user closed in this frame, or -1. Changed on the bar
// reports a new choice. The chosen tab lies on StateActive in weight 500,
// never the accent (§9). The arrows, Home and End move the choice while a
// tab has the focus. With *selected out of range, as -1, no tab is chosen
// until the user chooses one: the right island shows its activity then
// (§3.2 rule 4).
func TabBar(c *ui.Context, selected *int, tabs []Tab) (ui.Element, int) {
	r := TabStrip(c, selected, tabs)
	return r.Bar, r.Closed
}

// TabStripResult is what the user did with a tab bar in this frame.
type TabStripResult struct {
	Bar ui.Element
	// Closed is the tab the user closed, -1 for none.
	Closed int
	// MenuTab is the tab whose context menu item MenuItem was chosen,
	// -1 and -1 for none.
	MenuTab, MenuItem int
	// MoveFrom is the movable tab the user dragged and let go before tab
	// MoveTo, len(tabs) for after the last; -1 and -1 for none. Moved
	// applies the move to the slice the tabs show.
	MoveFrom, MoveTo int
	// Handing reports that a tab left the bar and its value is on its way
	// (TabStripOptions.Handoff), from the frame it left until it is let go
	// or given up, and Handed which tab that is, -1 for none. The value's
	// drag itself starts as the pointer next moves.
	Handing bool
	Handed  int
	// HandEnded reports the frame the pointer let go of that tab, the one
	// frame ui.Drop gives its value in: what takes it stays built through
	// this frame, whichever of it and the bar is built first.
	HandEnded bool
	// Canceled reports the frame Escape gave that tab up. Nothing is
	// dropped once it is let go, and no HandEnded follows.
	Canceled bool
	// Reselected is the chosen tab clicked again, which changes no choice, -1
	// for none.
	Reselected int
	// Boxes are the tabs' boxes as the last frame laid them out, in the
	// bar's coordinates as Bar.PointerPosition gives them: as scrolled, from
	// the bar's left and top.
	Boxes []ui.Rect
}

// TabStripOptions are what TabStripWith does beyond TabStrip.
type TabStripOptions struct {
	// Handoff lets a movable tab leave the bar for elsewhere in the window
	// (§9.12): once the pointer dragging it goes HandoffAt past the bar, on
	// any side, as two bars side by side lie at one height, the tab goes back
	// to its place and the same press drags the value Handoff returns for
	// it, for ui.Drop to take; mygo draws its copy under the pointer. Handoff
	// is asked once the tab is that far, and in every frame from then on; nil
	// keeps the tab in the bar, and gives up a tab already out. A tab handed
	// needs an ID: told by its place, the tab would lose the press as the tabs
	// before it change. Without Handoff, a tab stays within the bar wherever
	// the pointer goes.
	Handoff func(i int) any
	// HandoffAt is how far past the bar in DIPs, 0 for 24 (§9.12).
	HandoffAt float32
	// Compact shows each tab as its Icon and a status dot, a square that
	// keeps its width as the dot comes and goes, with its title for a tooltip
	// and a label: for a bar too narrow for titles (§2.3). The caller gives
	// every tab an Icon and decides when the titles do not fit. A closable
	// tab has no × then, and closes with a middle click or its Menu.
	Compact bool
	// Inactive is for a bar of a pane the keyboard focus is not in: the
	// chosen tab lies on StateHover in the secondary text color (§2.3).
	Inactive bool
	// InPage is for a bar in a page that scrolls and with room for its tabs: the
	// chosen tab does not scroll into view, which would move the page too, down
	// to a bar further down as the page opens.
	InPage bool
}

// TabStrip is TabBar with the tabs' context menus and their moves
// (§9.12): a movable tab dragged along the bar follows the pointer, lifted
// above the others, which make room for it where it would go as it passes
// them; let go, it settles there. Held near an end of a bar that scrolls,
// it scrolls the bar that way. Escape gives the drag up. The bar does not
// reorder tabs itself: their order is the caller's, and a move glides
// only for tabs with an ID.
func TabStrip(c *ui.Context, selected *int, tabs []Tab) TabStripResult {
	return TabStripWith(c, selected, tabs, TabStripOptions{})
}

// TabStripWith is TabStrip with the options o.
func TabStripWith(c *ui.Context, selected *int, tabs []Tab, o TabStripOptions) TabStripResult {
	t := theme.Of(c)
	res := TabStripResult{Closed: -1, MenuTab: -1, MenuItem: -1, MoveFrom: -1, MoveTo: -1, Handed: -1, Reselected: -1}
	// TabsBase keeps its choice in range; *selected changes only when the
	// user chooses.
	sel := *selected
	bar := ui.ScrollHorizontal(c).Height(t.Height.TabBar).Shrink(0).AlignItems(ui.Center)
	res.Bar = bar
	id := *ui.Local(bar, "drag", func() *tabBar { return &tabBar{} })
	var movable []int // the movable tabs
	from := -1        // the tab dragged
	handed := -1      // the tab handed on
	for i, tb := range tabs {
		if !tb.Movable {
			continue
		}
		movable = append(movable, i)
		if d := id.drag; d != nil && tabKeyOf(tb, i) == d.key {
			from = i
		}
		if h := id.hand; h != nil && tabKeyOf(tb, i) == h.key {
			handed = i
		}
	}
	if from < 0 {
		id.drag = nil // gone, as closed by the agent that opened it
	}
	if h := id.hand; h != nil && handed < 0 {
		// Gone: a drop built before the bar moved it away, in the frame it
		// was let go, or it closed while held.
		id.hand = nil
		res.HandEnded = h.told && !h.canceled
		c.AnimationFrame()
	}
	if at, ok := id.handOff(bar, o, from); ok {
		id.hand = &tabHanding{key: id.drag.key, at: at}
		id.drag, handed, from = nil, from, -1
		// A view that builds drop targets on Handing built those before this
		// bar without them.
		c.AnimationFrame()
	}
	// Escape before the value's drag starts stays with the tab too; once it
	// has, mygo takes the key and this does not see it.
	giveUp := id.hand != nil && c.Shortcut(0, ui.KeyEscape)
	d := id.drag
	// lift is how the tab dragged shows: lifted, out of the list's flow
	// at left in the list, the others leaving it room at d.slot; landing,
	// gliding to that room from where it was let go or given up.
	lift, left := liftNone, float32(0)
	if d != nil {
		// Escape stays with the drag, wherever the focus is: in the
		// terminal, it would interrupt the agent.
		esc := c.Shortcut(0, ui.KeyEscape)
		switch {
		case d.rested:
		case d.released || d.canceled:
			lift = liftLanding
			if d.released {
				d.slot = slices.Index(movable, from) // where the move put it
			}
			left = id.at(tabs, movable, from, d.slot)
			d.landing++
			// Its glides go on in frames that only paint: the view is
			// built again in each, to see it landed.
			c.AnimationFrame()
		case esc:
			// Given up: for this frame, the tab stays where it shows, its
			// box there as Draggable puts it back on it; from there, it
			// lands back at its place, as the others go back to theirs.
			d.canceled, d.slot, lift = true, d.origin, liftHeld
			left = d.home + id.scroll.X - d.scrolled + id.offsets[d.key].X
		default:
			lift = liftHeld
			id.edgeScroll(c, bar)
			// It stays under the pointer as the bar scrolls under it.
			left = d.home + id.scroll.X - d.scrolled
			d.slot = id.slot(tabs, movable, from, left)
		}
	}
	if d == nil || d.released || d.canceled {
		id.edgeAt = time.Time{}
	}
	bar.TrackScroll(&id.scroll)
	id.wheel(t, bar)
	// TabsBase makes its list where it is called: inside the scroll, or
	// the list sits beside an empty scroll and pushes what follows the
	// bar out of the window.
	var p ui.TabsParts
	// shown is the tab last brought into view, and the bar's width then:
	// a tab chosen since, as one just opened past the bar's end, scrolls
	// into view, and again as the bar narrows or widens. A bar with no
	// width yet, as in a hidden island, waits until it has one.
	shown := ui.Local(bar, "shown", func() tabShown { return tabShown{tab: -1} })
	barBox := bar.Bounds()
	width := barBox.W
	res.Boxes = make([]ui.Rect, len(tabs))
	boxes := make(map[tabKey]ui.Rect, len(tabs))
	offsets := make(map[tabKey]*ui.Point, len(movable))
	// TabsBase takes no tab chosen for the first: a click on that one changes
	// nothing for it, and this has to tell.
	first := -1
	bar.Children(func() {
		p = ui.TabsBase(c, &sel, len(tabs))
		list := p.List.LayoutBounds()
		p.List.Height(t.Height.TabBar).Padding(0, theme.Space(1.5)).Gap(theme.Space(.5)).AlignItems(ui.Center).
			Children(func() {
				// The room the tab lifted leaves for itself where it would
				// go, as wide as its box: before the d.slot-th of the other
				// movable tabs, or after the last of them.
				roomed, others := false, 0
				room := func() {
					if lift != liftNone && !roomed {
						roomed = true
						ui.Box(c.Key(tabRoom{})).Width(id.boxes[d.key].W).Height(t.Height.Control).Shrink(0)
					}
				}
				for i, tb := range tabs {
					k := tabKeyOf(tb, i)
					if lift != liftNone && i != from && (tb.Movable && others == d.slot || !tb.Movable && i > movable[len(movable)-1]) {
						room()
					}
					// Each tab sits in a box of its own, keyed by the tab,
					// which moves it: the tab is the box's only child, so
					// what its element keeps, as where Draggable shows it,
					// goes with it as the tabs move.
					box := ui.Row(c.Key(k)).Shrink(0).AlignItems(ui.Center)
					lifted := lift != liftNone && i == from
					if lifted {
						// Out of the flow, it paints above the others, as
						// high as it was in it: centered, as the list
						// centers its tabs.
						box.Absolute().Left(left).Top((t.Height.TabBar - t.Height.Control) / 2)
					}
					switch {
					case !lifted, lift == liftLanding:
						// Landing, it glides above the others to the room
						// they left it.
						box.Transition(t.Motion.Move())
					default:
						// Held, it moves at once, and with a transition all
						// the same: landing, its box glides to its place
						// from where the frame before laid it out, which
						// only a transition in that frame too keeps.
						box.Transition(ui.ElementTransition{Position: true, Animation: &ui.Animation{Duration: time.Nanosecond}})
					}
					box.Children(func() {
						tab := p.Tab(i)
						if *selected < 0 && tab.Clicked() {
							first = i
						}
						if i == *selected && *selected >= 0 && tab.Clicked() {
							res.Reselected = i
						}
						if i == *selected && width > 0 && *shown != (tabShown{i, width}) {
							if !o.InPage {
								tab.ScrollIntoView()
							}
							*shown = tabShown{i, width}
						}
						switch {
						case i == handed:
							id.carry(c, bar, tab, o.Handoff, giveUp, i, &res)
						case tb.Movable:
							dragging := tab.Dragging()
							off := id.offset(k)
							offsets[k] = off
							tab.Draggable(off, id.dragOptions(t, tabs, movable, tb.ID != "", i == from && dragging, left))
							switch {
							case i == from && !dragging && !d.released:
								// Let go: it lands where the others left it
								// room. A tab without an ID is told by its
								// place, which the move changes: it lands
								// at once.
								d.released = true
								if to := moveTo(movable, from, d.slot); !d.canceled && moves(from, to) {
									res.MoveFrom, res.MoveTo = from, to
								}
								if d.rested || d.key.id == "" {
									id.drag = nil
								}
							case lifted && lift == liftLanding && d.landing > 1 && !box.Transitioning() && !tab.Transitioning():
								// Landed, as both showed it in the frame
								// before, once they began to move.
								if d.released {
									id.drag = nil
								} else {
									d.rested = true // given up, and still held
								}
							case d == nil && dragging && id.drag == nil:
								// The pointer moved far enough to drag it.
								slot := slices.Index(movable, i)
								id.drag = &tabDragging{key: k, home: box.LayoutBounds().X - list.X, scrolled: id.scroll.X,
									first: id.boxes[tabKeyOf(tabs[movable[0]], movable[0])].X, origin: slot, slot: slot}
								if o.Handoff != nil {
									// One jump of the pointer may take it
									// straight past the bar, and no other
									// follow: the next frame hands it on.
									c.AnimationFrame()
								}
							}
						}
						look := liftNone
						if lifted {
							look = lift
						}
						if tabItem(c, t, tab, tb, i == *selected, look, o) {
							res.Closed = i
						}
						if len(tb.Menu) > 0 {
							if k := ContextMenu(c, tab, tb.Menu); k >= 0 {
								res.MenuTab, res.MenuItem = i, k
							}
						}
					})
					b := box.LayoutBounds()
					b.X -= list.X
					boxes[k] = b
					// The tab's box moves as the bar scrolls; the bar does not.
					shows := box.Bounds()
					res.Boxes[i] = ui.Rect{X: shows.X - barBox.X, Y: shows.Y - barBox.Y, W: shows.W, H: shows.H}
					if tb.Movable && i != from {
						others++
					}
				}
				room()
			})
	})
	id.boxes, id.offsets = boxes, offsets
	switch {
	case p.List.Changed():
		*selected = sel
		bar.SetChanged()
	case first >= 0:
		*selected = first
		bar.SetChanged()
	}
	return res
}

// tabBar is what a tab bar keeps from frame to frame for its tabs' moves.
type tabBar struct {
	drag   *tabDragging // the tab the pointer drags, nil for none
	hand   *tabHanding  // the tab handed on from it, nil for none
	scroll ui.ScrollState
	// edgeAt is the time of the last frame that scrolled the bar at an
	// end, zero when the last frame did not.
	edgeAt time.Time
	// wheelTo is where the wheel's last notch scrolls the bar to.
	wheelTo float32
	// boxes are the tabs' boxes in the list as the last frame laid them
	// out, and offsets where Draggable shows the movable tabs from them.
	boxes   map[tabKey]ui.Rect
	offsets map[tabKey]*ui.Point
}

// tabKey is a tab's identity: its ID, or its place without one.
type tabKey struct {
	id    string
	place int
}

func tabKeyOf(tb Tab, i int) tabKey {
	if tb.ID != "" {
		return tabKey{id: tb.ID, place: -1}
	}
	return tabKey{place: i}
}

// tabRoom keys the room a tab dragged leaves for itself.
type tabRoom struct{}

// tabDragging is a tab the pointer drags along the bar.
type tabDragging struct {
	key tabKey
	// home is the left of its box in the list as the drag started, and
	// scrolled the bar's scroll then; first is the left of the first
	// movable tab's box, where the movable tabs start.
	home, scrolled, first float32
	// slot is where it would go, and origin where it was: how many of the
	// other movable tabs would be before it, and were.
	slot, origin int
	// canceled is set once Escape gave the drag up, released once the
	// pointer let go, and rested once a tab given up landed back at its
	// place, where it stays until let go; landing counts the frames it
	// lands in.
	canceled, released, rested bool
	landing                    int
}

// tabHanding is a tab that left the bar, the same press now dragging its
// value (TabStripOptions.Handoff).
type tabHanding struct {
	key tabKey
	// at is where the pointer was in the bar as it left, and moved tells that
	// it moved since.
	at    ui.Point
	moved bool
	// started is set once the value's drag is under way, canceled once it was
	// given up, and told once Handing said so.
	started, canceled, told bool
}

// tabLift is how a tab dragged shows.
type tabLift int

const (
	liftNone    tabLift = iota // as the others
	liftHeld                   // lifted, at once
	liftLanding                // lifted, gliding to its place, and fading back once there
)

// tabHandoffAt is how far past the bar a tab dragged leaves it (§9.12).
const tabHandoffAt = 24

// handOff reports whether the tab dragged, from, leaves the bar in this
// frame, and where the pointer is in the bar then. The bar measures it: the
// tab follows the pointer, so it would never be far from the tab. A tab let go
// or given up stays.
func (b *tabBar) handOff(bar ui.Element, o TabStripOptions, from int) (ui.Point, bool) {
	d := b.drag
	if d == nil || o.Handoff == nil || d.released || d.canceled {
		return ui.Point{}, false
	}
	at := o.HandoffAt
	if at == 0 {
		at = tabHandoffAt
	}
	x, y, _ := bar.PointerPosition()
	size := bar.Bounds()
	if x >= -at && x <= size.W+at && y >= -at && y <= size.H+at || o.Handoff(from) == nil {
		return ui.Point{}, false
	}
	return ui.Point{X: x, Y: y}, true
}

// carry goes on with the tab handed on, i, its value as this frame has it.
// It calls Drag and never Draggable: with both, a press moving a few DIPs
// starts the value's drag while the tab still follows the pointer.
func (b *tabBar) carry(c *ui.Context, bar, tab ui.Element, handoff func(int) any, giveUp bool, i int, res *TabStripResult) {
	h := b.hand
	// Pressed goes false as the pointer leaves the tab; Dragged's third value
	// is the press itself.
	_, _, held := tab.Dragged()
	if !held {
		// The press is over, and this frame delivers what it dropped. A tab
		// let go in the frame it left the bar has nothing to end: no drag
		// started.
		b.hand = nil
		res.HandEnded = h.told && !h.canceled
		c.AnimationFrame()
		return
	}
	x, y, _ := bar.PointerPosition()
	h.moved = h.moved || (ui.Point{X: x, Y: y}) != h.at
	// Dragging still echoes Draggable right after the tab left, and is false
	// from then until the value's drag starts, as the pointer next moves.
	dragging := tab.Dragging()
	h.started = h.started || dragging && h.moved
	var v any
	if handoff != nil {
		v = handoff(i)
	}
	if !h.canceled && (h.started && !dragging || giveUp && !h.started || v == nil) {
		// Escape. Once the value's drag started mygo takes the key and gives
		// the drag up, which only Dragging tells. Before, no longer offering
		// the value keeps it from starting. The caller can stop offering it
		// too, as the last other tab closes under a tab held out of the bar,
		// or offer none for this tab.
		h.canceled = true
		res.Canceled = h.told
		c.AnimationFrame()
		if v == nil {
			// A drag under way keeps the last value it was given, for the drop,
			// and only Escape ends it early. No target takes nil.
			tab.Drag(nil)
		}
	}
	if h.canceled {
		return // until let go
	}
	// In every frame: mygo forgets the value, and draws no copy without it.
	tab.Drag(v)
	h.told = true
	res.Handing, res.Handed = true, i
}

// offset returns where Draggable shows the movable tab k from its box,
// kept as long as the tab is there.
func (b *tabBar) offset(k tabKey) *ui.Point {
	if off := b.offsets[k]; off != nil {
		return off
	}
	return &ui.Point{}
}

// slot returns where the tab dragged, from, its box at left, would go
// among the other movable tabs: of the places they leave it, the nearest
// to where it shows.
func (b *tabBar) slot(tabs []Tab, movable []int, from int, left float32) int {
	left += b.offsets[b.drag.key].X
	best, far := 0, abs(left-b.at(tabs, movable, from, 0))
	for s := 1; s < len(movable); s++ {
		if dist := abs(left - b.at(tabs, movable, from, s)); dist < far {
			best, far = s, dist
		}
	}
	return best
}

// at returns the left of the place among the movable tabs but from after
// slot of them, laid out one after another from the first movable tab.
func (b *tabBar) at(tabs []Tab, movable []int, from, slot int) float32 {
	x, s := b.drag.first, 0
	for _, i := range movable {
		if s == slot {
			break
		}
		if i == from {
			continue
		}
		x += b.boxes[tabKeyOf(tabs[i], i)].W + theme.Space(.5)
		s++
	}
	return x
}

// dragOptions returns how a movable tab moves as the pointer drags it:
// along the bar, and back to its box once let go, its box going where the
// tab goes: gliding there with an ID, at once without, as its element then
// shows another tab once the tabs moved. While held, the tab dragged, its
// box at left, stays within the movable tabs; given up, at its box.
func (b *tabBar) dragOptions(t *theme.Tokens, tabs []Tab, movable []int, glide, held bool, left float32) ui.DraggableOptions {
	o := ui.DraggableOptions{Axis: ui.Horizontal, Rigid: true,
		Snap:      func(ui.Point) ui.Point { return ui.Point{} },
		Animation: ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease}}
	if !glide {
		o.Animation = ui.Animation{Duration: time.Nanosecond}
	}
	d := b.drag
	switch {
	case !held || d == nil || d.released:
	case d.canceled:
		o.Bounds = &ui.Rect{}
	default:
		span := -theme.Space(.5)
		for _, i := range movable {
			span += b.boxes[tabKeyOf(tabs[i], i)].W + theme.Space(.5)
		}
		o.Bounds = &ui.Rect{X: d.first - left, W: max(0, span-b.boxes[d.key].W)}
	}
	return o
}

// moveTo returns the tab that the movable tab from goes before, as
// TabStripResult says, to be the slot-th of the movable tabs but it.
func moveTo(movable []int, from, slot int) int {
	others := slices.DeleteFunc(slices.Clone(movable), func(i int) bool { return i == from })
	switch {
	case slot < len(others):
		return others[slot]
	case len(others) > 0:
		return others[len(others)-1] + 1
	}
	return from
}

func abs(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

// wheel scrolls the bar sideways as a wheel turns up and down over it,
// toward its end as the wheel turns down, as Shift and the wheel scroll a
// container sideways: the bar scrolls no other way. A wheel's notches
// glide there; a touchpad follows the fingers.
func (b *tabBar) wheel(t *theme.Tokens, bar ui.Element) {
	bar.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll || ev.Mods&ui.Shift != 0 || abs(ev.DY) <= abs(ev.DX) || b.scroll.MaxX <= 0 {
			return false
		}
		from := b.scroll.X
		if b.scroll.Scrolling() && !ev.Precise {
			from = b.wheelTo // gliding to where the notches before go
		}
		b.wheelTo = max(0, min(from+ev.DY, b.scroll.MaxX))
		if ev.Precise {
			b.scroll.X = b.wheelTo
		} else {
			b.scroll.ScrollTo(b.wheelTo, 0, ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease})
		}
		return true
	})
}

// tabScrollEdge is how near an end of the bar a tab dragged scrolls it,
// and tabScrollRate how fast, in DIPs a second for each DIP nearer than
// tabScrollEdge: at 60 frames a second, as fast as mygo scrolls a
// container up and down for what is dragged near its top or bottom
// (ui/dragdrop.go), which it does not do sideways.
const (
	tabScrollEdge = 32
	tabScrollRate = 30
)

// edgeScroll scrolls the bar while the pointer drags one of its tabs near
// one of its ends, over it, faster nearer to the end, until the bar shows
// its first or last tab.
func (b *tabBar) edgeScroll(c *ui.Context, bar ui.Element) {
	x, _, over := bar.PointerPosition()
	w := bar.Bounds().W
	edge := min(tabScrollEdge, w/2)
	var depth float32 // how far into an end's edge, negative at the start
	switch {
	case !over:
	case x < edge:
		depth = x - edge
	case x > w-edge:
		depth = x - (w - edge)
	}
	if depth == 0 || depth < 0 && b.scroll.X <= 0 || depth > 0 && b.scroll.X >= b.scroll.MaxX {
		b.edgeAt = time.Time{}
		return
	}
	now := c.Now()
	if !b.edgeAt.IsZero() {
		// A frame late, as a busy one, scrolls no further than one in 20
		// a second would.
		dt := min(now.Sub(b.edgeAt), 50*time.Millisecond)
		b.scroll.X = max(0, min(b.scroll.X+depth*tabScrollRate*float32(dt.Seconds()), b.scroll.MaxX))
	}
	b.edgeAt = now
	c.Invalidate()
}

// moves reports whether the tab at from, put before to, changes place.
func moves(from, to int) bool { return to != from && to != from+1 }

// Moved returns s with the element at from moved before the one at to,
// len(s) for the end, as TabStripResult says a tab moved; s itself is
// changed. Out of range, it returns s as it is.
func Moved[T any](s []T, from, to int) []T {
	if from < 0 || from >= len(s) || to < 0 || to > len(s) || !moves(from, to) {
		return s
	}
	v := s[from]
	s = slices.Delete(s, from, from+1)
	if to > from {
		to--
	}
	return slices.Insert(s, to, v)
}

// tabShown is the tab a tab bar last brought into view, at its width.
type tabShown struct {
	tab   int
	width float32
}

// tabItem draws one tab and reports whether the user closed it. A tab
// lifted, as dragged along the bar, lies on Overlay with Pop's outline and
// shadows, opaque over the tabs it passes from the first frame: its colors
// change at once as it is lifted, and fade back once it landed. A tab handed
// on leaves the lift as it is, as the frames before had no Transition to fade
// from: mygo's copy of it shows none of it.
func tabItem(c *ui.Context, t *theme.Tokens, tab ui.Element, tb Tab, on bool, lift tabLift, o TabStripOptions) bool {
	closed := false
	hovered := tab.Hovered()
	bg, fg, weight := ui.Transparent, t.Color.TextSecondary, t.Type.Body.Weight
	if on {
		weight = t.Type.Label.Weight
	}
	switch {
	case lift != liftNone:
		bg, fg = t.Color.Overlay, t.Color.Text
		// The outline as a shadow, which takes no room: a border would
		// widen the tab past the room the others leave it.
		tab.Shadow(0, 0, 0, 1, t.Elevation.Pop.Outline)
		for _, s := range t.Elevation.Pop.Shadows {
			tab.Shadow(s.X, s.Y, s.Blur, s.Spread, s.Color)
		}
	case on && o.Inactive:
		bg = t.Color.StateHover
		if hovered {
			fg = t.Color.Text
		}
	case on:
		bg, fg = t.Color.StateActive, t.Color.Text
	case hovered:
		bg, fg = t.Color.StateHover, t.Color.Text
	}
	left, right := theme.Space(2.5), theme.Space(2.5)
	if tb.Closable {
		right = theme.Space(1)
		// The middle button comes as input between frames, which the
		// frame after it reads.
		middle := ui.Local(tab, "middle", func() bool { return false })
		if *middle {
			closed, *middle = true, false
		}
		tab.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 2 {
				*middle = true
				return true
			}
			return false
		})
	}
	if o.Compact {
		left, right = 0, 0
		label := tb.Title
		if tb.Server != "" {
			label = tb.Server + " · " + tb.Title
		}
		tab.Width(t.Height.Control).Justify(ui.Center).Label(label).Tooltip(label)
	}
	tab.Height(t.Height.Control).Padding(0, right, 0, left).Gap(theme.Space(1.5)).
		Radius(t.Radius.Md).AlignItems(ui.Center).Background(bg).TextColor(fg)
	if lift != liftHeld {
		tab.Transition(t.Motion.Colors())
	}
	tab.Children(func() {
		if o.Compact {
			if tb.Icon != 0 {
				icons.Icon(c, tb.Icon, t.Icon.Small)
			}
			compactDot(c, t, tb)
			return
		}
		if tb.Pending {
			dot(c, 6, t.Color.AccentDot)
		}
		if tb.Unsaved {
			dot(c, 6, t.Color.TextSecondary)
		}
		if tb.Icon != 0 {
			icons.Icon(c, tb.Icon, t.Icon.Small)
		}
		if tb.Server != "" {
			ui.Text(c, tb.Server).SingleLine().FontSize(t.Type.Label.Size).TextColor(t.Color.TextMuted)
		}
		ui.Text(c, tb.Title).SingleLine().FontSize(t.Type.Label.Size).FontWeight(weight)
		if tb.Agent {
			dot(c, 4, t.Color.TextMuted)
		}
		if tb.Pinned {
			ui.Box(c).TextColor(t.Color.TextMuted).Children(func() { icons.Icon(c, icons.Pin, t.Icon.Small) })
		}
		if tb.Closable && tabClose(c, t, on || hovered).Clicked() {
			closed = true
		}
	})
	return closed
}

// compactDot is a compact tab's status dot, in its corner beside the icon:
// out of the flow, as what an agent does moves no tab along the bar (§8).
func compactDot(c *ui.Context, t *theme.Tokens, tb Tab) {
	d, col := float32(6), t.Color.AccentDot
	switch {
	case tb.Pending:
	case tb.Unsaved:
		col = t.Color.TextSecondary
	case tb.Agent:
		d, col = 4, t.Color.TextMuted
	default:
		return
	}
	ui.Box(c).Absolute().Top(theme.Space(.75)).Right(theme.Space(.75)).Size(d, d).Radius(d / 2).Background(col)
}

// tabClose is a tab's × button, kept in its place while hidden so that
// the tab keeps its width as the pointer comes and goes.
func tabClose(c *ui.Context, t *theme.Tokens, shown bool) ui.Element {
	label := locales.In(c.Locale()).TabClose()
	size := t.Height.Control - 2*theme.Space(1.25)
	b := ui.ButtonBase(c).Size(size, size).Radius(t.Radius.Sm).Label(label).Tooltip(label)
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	if !shown {
		b.Opacity(0).IgnoreInput(true)
	}
	return b.Children(func() { icons.Icon(c, icons.X, t.Icon.Small) })
}

// dot is a status dot d DIPs across.
func dot(c *ui.Context, d float32, col ui.Color) {
	ui.Box(c).Size(d, d).Shrink(0).Radius(d / 2).Background(col)
}
