package widget_test

import (
	"fmt"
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

// handedTab is the value a handed tab drags in these tests.
type handedTab struct{ title string }

// strip is a bar with room past all four of its sides, and below it an
// element that takes what a tab hands on, as a pane's body does.
type strip struct {
	tabs        []widget.Tab
	chosen      int
	opts        widget.TabStripOptions
	keep        string // the tab Handoff keeps in the bar
	targetFirst bool   // the target is built before the bar
	removeDrop  bool   // a drop takes the tab out of the bar, as a move to another pane does
	// zoned builds a target before the bar only while a tab is handed on, as
	// pane groups do, ending it as they do: at once on Escape, at the frame's
	// end once let go, as this frame delivers the drop.
	zoned           bool
	zone, zoneEnded bool

	bar             ui.Rect // as the last frame laid it out
	res             widget.TabStripResult
	pointer         ui.Point // Bar.PointerPosition, read only with watchPointer
	watchPointer    bool
	handing         bool // Handing in any frame
	ended, canceled int
	moves           [][2]int
	changed         int
	over            string
	dropped         []string
}

func newStrip() *strip {
	s := &strip{tabs: []widget.Tab{
		{Icon: icons.Bot, Title: "atlas-1", Closable: true, Movable: true, ID: "atlas-1"},
		{Icon: icons.CodeXml, Title: "atlas-2", Closable: true, Movable: true, ID: "atlas-2"},
		{Icon: icons.SquareTerminal, Title: "zsh", Closable: true, Movable: true, ID: "zsh"},
	}}
	s.opts.Handoff = s.handoff
	return s
}

func (s *strip) handoff(i int) any {
	if s.tabs[i].Title == s.keep {
		return nil
	}
	return handedTab{s.tabs[i].Title}
}

func (s *strip) target(c *ui.Context) {
	e := ui.Box(c.Key("target")).Absolute().Left(200).Top(300).Width(400).Height(200).Label("target")
	s.over = ""
	if v, ok := ui.DragOver[handedTab](e); ok {
		s.over = v.title
	}
	if v, ok := ui.Drop[handedTab](e); ok {
		s.dropped = append(s.dropped, v.title)
		if s.removeDrop {
			s.tabs = slices.DeleteFunc(slices.Clone(s.tabs), func(tb widget.Tab) bool { return tb.Title == v.title })
			s.chosen = 0
		}
	}
}

func (s *strip) view(c *ui.Context, tok *theme.Tokens) {
	ui.Box(c).Fill().Background(tok.Color.Base).Children(func() {
		if s.targetFirst {
			s.target(c)
		}
		if s.zone {
			e := ui.Box(c.Key("zone")).Absolute().Left(200).Top(600).Width(400).Height(100).Label("zone")
			if v, ok := ui.Drop[handedTab](e); ok {
				s.dropped = append(s.dropped, v.title)
			}
		}
		ui.Column(c.Key("strip")).Absolute().Left(200).Top(200).Width(400).Children(func() {
			r := widget.TabStripWith(c, &s.chosen, s.tabs, s.opts)
			s.res = r
			s.bar = r.Bar.Bounds()
			if s.watchPointer {
				x, y, _ := r.Bar.PointerPosition()
				s.pointer = ui.Point{X: x, Y: y}
			}
			s.handing = s.handing || r.Handing
			if r.HandEnded {
				s.ended++
			}
			if r.Canceled {
				s.canceled++
			}
			if s.zoned {
				s.zone = s.zone || r.Handing
				s.zoneEnded = s.zoneEnded || r.HandEnded
				if r.Canceled {
					s.zone = false
				}
			}
			if r.Bar.Changed() {
				s.changed++
			}
			if r.MoveFrom >= 0 {
				s.moves = append(s.moves, [2]int{r.MoveFrom, r.MoveTo})
				s.tabs = widget.Moved(s.tabs, r.MoveFrom, r.MoveTo)
			}
		})
		if !s.targetFirst {
			s.target(c)
		}
	})
	if s.zoneEnded {
		s.zone, s.zoneEnded = false, false
	}
}

func newStripTester(t *testing.T, s *strip, opts ...uitest.Option) *ui.Tester {
	t.Helper()
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1000, 800, s.view, opts...)
	tt.Frame() // Bounds are the last frame's
	return tt
}

// pressTab presses tab name and moves far enough along the bar to lift it.
func pressTab(t *testing.T, tt *ui.Tester, name string) (x, y float32) {
	t.Helper()
	x, y = middle(t, tt, name)
	tt.Move(x, y)
	tt.Press(x, y)
	tt.Move(x+6, y)
	tt.Frame()
	return x, y
}

// handOut presses tab name and takes it past the bar, into the target; the
// value's drag starts as the pointer moves once more, which it does.
func handOut(t *testing.T, s *strip, tt *ui.Tester, name string) (x, y float32) {
	t.Helper()
	pressTab(t, tt, name)
	x, y = 400, 400
	tt.Move(x-8, y)
	if !s.res.Handing {
		t.Fatalf("%s did not leave the bar", name)
	}
	tt.Move(x, y)
	return x, y
}

// §9.12: a tab leaves the bar HandoffAt past any of its four sides, measured
// from the bar, scrolled or not, not from the tab that follows the pointer.
func TestTabHandoffPastEachSide(t *testing.T) {
	sides := []struct {
		name string
		// off is the pointer by past DIPs past the side of bar b, the pointer
		// otherwise at y.
		off func(b ui.Rect, y, past float32) (float32, float32)
	}{
		{"left", func(b ui.Rect, y, past float32) (float32, float32) { return b.X - past, y }},
		{"right", func(b ui.Rect, y, past float32) (float32, float32) { return b.X + b.W + past, y }},
		{"above", func(b ui.Rect, _, past float32) (float32, float32) { return b.X + b.W/2, b.Y - past }},
		{"below", func(b ui.Rect, _, past float32) (float32, float32) { return b.X + b.W/2, b.Y + b.H + past }},
	}
	for _, scrolled := range []bool{false, true} {
		for _, at := range []float32{0, 40} {
			for _, side := range sides {
				t.Run(fmt.Sprintf("%s scrolled=%v at=%v", side.name, scrolled, at), func(t *testing.T) {
					s := newStrip()
					s.opts.HandoffAt = at
					if at == 0 {
						at = 24 // the default
					}
					name := "atlas-1"
					if scrolled {
						s.tabs = manyTerms()
					}
					tt := newStripTester(t, s)
					if scrolled {
						tt.Scroll(s.bar.X+10, s.bar.Y+10, 0, 300)
						tt.Frame()
						name = "term-5"
						if r := title(t, tt, name); r.X < s.bar.X+40 || r.X+r.W > s.bar.X+s.bar.W-40 {
							t.Fatalf("%s at %v in bar %v: pick one in the middle", name, r, s.bar)
						}
					}
					_, y := pressTab(t, tt, name)
					tt.Move(side.off(s.bar, y, at))
					if s.res.Handing {
						t.Fatalf("handed on at %v past the bar", at)
					}
					tt.Move(side.off(s.bar, y, at+1))
					if !s.res.Handing || s.res.Handed != slices.Index(titles(s.tabs), name) {
						t.Fatalf("Handing %v Handed %d past the bar, want tab %q", s.res.Handing, s.res.Handed, name)
					}
				})
			}
		}
	}
}

// One jump of the pointer, straight past the bar with no move after it, hands
// the tab on all the same.
func TestTabHandoffInOneJump(t *testing.T) {
	s := newStrip()
	// A single tab has nowhere to go along the bar, so the drag changes no
	// offset, which would have built the view once more.
	s.tabs = s.tabs[:1]
	tt := newStripTester(t, s)
	x, y := middle(t, tt, "atlas-1")
	tt.Move(x, y)
	tt.Press(x, y)
	tt.Move(x, y+200)
	if !s.res.Handing {
		t.Fatal("not handed on")
	}
}

// PointerPosition, which handing on and Boxes rest on, counts from the bar
// however far it scrolled.
func TestTabBarPointerIgnoresItsScroll(t *testing.T) {
	s := newStrip()
	s.tabs = manyTerms()
	s.watchPointer = true
	tt := newStripTester(t, s)
	for _, by := range []float32{0, 150, 150} {
		tt.Scroll(s.bar.X+10, s.bar.Y+10, 0, by)
		tt.Move(s.bar.X+50, s.bar.Y+7)
		tt.Frame()
		if !about(s.pointer.X, 50) || !about(s.pointer.Y, 7) {
			t.Fatalf("scrolled %v more: pointer at %+v in the bar, want 50, 7", by, s.pointer)
		}
		tt.Move(s.bar.X-30, s.bar.Y+s.bar.H+30)
		tt.Frame()
		if !about(s.pointer.X, -30) || !about(s.pointer.Y, s.bar.H+30) {
			t.Fatalf("scrolled %v more: pointer at %+v past the bar, want -30, %v", by, s.pointer, s.bar.H+30)
		}
	}
}

// §9.12: within the distance the tab stays in the bar, as a reorder: it moves
// as the pointer went along the bar, however far off the bar's height.
func TestTabHandoffWithinStaysAReorder(t *testing.T) {
	s := newStrip()
	tt := newStripTester(t, s)
	x, _ := middle(t, tt, "atlas-2")
	_, y := pressTab(t, tt, "atlas-1")
	tt.Move(x, y)
	tt.Move(x, s.bar.Y+s.bar.H+24)
	tt.Frame()
	tt.Release(x, s.bar.Y+s.bar.H+24)
	tt.Frame()
	if s.handing {
		t.Error("handed on within the distance")
	}
	if got := titles(s.tabs); !slices.Equal(got, []string{"atlas-2", "atlas-1", "zsh"}) {
		t.Errorf("tabs %v, want atlas-1 past atlas-2", got)
	}
	if len(s.dropped) != 0 || s.ended != 0 {
		t.Errorf("dropped %v, ended %d", s.dropped, s.ended)
	}
}

// Handing on and letting go are no moves, in any of the frames around them,
// where Dragging echoes and then goes false; the tab and those that made room
// for it are back in their places, and it drags as before afterwards.
func TestTabHandoffIsNoMove(t *testing.T) {
	for _, tc := range []struct {
		name string
		let  func(t *testing.T, tt *ui.Tester)
	}{
		// In the gap: the value's drag never started.
		{"let go at once", func(t *testing.T, tt *ui.Tester) { tt.Release(100, 100) }},
		{"let go after a move", func(t *testing.T, tt *ui.Tester) { tt.Move(110, 100); tt.Release(110, 100) }},
		// Over the bar itself, which takes no value here.
		{"let go back over the bar", func(t *testing.T, tt *ui.Tester) {
			x, y := middle(t, tt, "zsh")
			tt.Move(x, y)
			tt.Release(x, y)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStrip()
			tt := newStripTester(t, s, uitest.Animated())
			one, two, three := title(t, tt, "atlas-1"), title(t, tt, "atlas-2"), title(t, tt, "zsh")

			// Far enough for the others to make room, then off the bar.
			x, _ := middle(t, tt, "atlas-2")
			_, y := pressTab(t, tt, "atlas-1")
			tt.Move(x, y)
			tt.Advance(time.Second)
			if got := title(t, tt, "atlas-2").X; got == two.X {
				t.Fatal("no room made: the test shows nothing")
			}
			tt.Move(100, 100)
			if !s.res.Handing {
				t.Fatal("not handed on")
			}
			for range 3 {
				tt.Frame() // the frames Dragging echoes in, and goes false
			}
			tt.Advance(time.Second)
			for name, was := range map[string]ui.Rect{"atlas-1": one, "atlas-2": two, "zsh": three} {
				if got := title(t, tt, name).X; !about(got, was.X) {
					t.Errorf("handed on: %s at %v, want back at %v", name, got, was.X)
				}
			}

			tc.let(t, tt)
			tt.Frame()
			if s.res.Handing || s.ended != 1 {
				t.Errorf("let go: Handing %v, HandEnded %d times, want once", s.res.Handing, s.ended)
			}
			tt.Advance(time.Second)
			if len(s.moves) != 0 || !slices.Equal(titles(s.tabs), []string{"atlas-1", "atlas-2", "zsh"}) {
				t.Errorf("moved: %v, tabs %v", s.moves, titles(s.tabs))
			}
			if s.changed != 0 || s.chosen != 0 {
				t.Errorf("a drag chose tab %d (%d changes)", s.chosen, s.changed)
			}
			if tt.FramePending() {
				t.Error("after it all, the bar still asks for frames")
			}

			// The same tab reorders as before.
			x, y = middle(t, tt, "atlas-2")
			dragTab(t, tt, "atlas-1", x, y, true)
			tt.Advance(time.Second)
			if got := titles(s.tabs); !slices.Equal(got, []string{"atlas-2", "atlas-1", "zsh"}) {
				t.Errorf("afterwards, a drag along the bar gave %v", got)
			}
		})
	}
}

// A tab let go in the frame that would hand it on neither moves nor ends
// anything: nothing was dragged and nothing said so.
func TestTabHandoffLetGoAsItLeaves(t *testing.T) {
	s := newStrip()
	tt := newStripTester(t, s)
	pressTab(t, tt, "atlas-1")
	tt.Release(100, 100)
	tt.Frame()
	if s.handing || s.ended != 0 || len(s.moves) != 0 || len(s.dropped) != 0 {
		t.Errorf("Handing %v, ended %d, moves %v, dropped %v", s.handing, s.ended, s.moves, s.dropped)
	}
}

// The value reaches a drop target on another element as the pointer lets go
// and not earlier, once, with the target built before or after the bar and
// the tab leaving the bar with it or not.
func TestTabHandoffDrops(t *testing.T) {
	for _, targetFirst := range []bool{false, true} {
		for _, remove := range []bool{false, true} {
			t.Run(fmt.Sprintf("targetFirst=%v remove=%v", targetFirst, remove), func(t *testing.T) {
				s := newStrip()
				s.targetFirst, s.removeDrop = targetFirst, remove
				tt := newStripTester(t, s)
				x, y := handOut(t, s, tt, "atlas-2")
				if s.over != "atlas-2" {
					t.Errorf("over the target: %q, want atlas-2", s.over)
				}
				tt.Move(x+1, y)
				if len(s.dropped) != 0 || s.ended != 0 {
					t.Fatalf("before letting go: dropped %v, ended %d", s.dropped, s.ended)
				}
				tt.Release(x+1, y)
				tt.Frame()
				if !slices.Equal(s.dropped, []string{"atlas-2"}) {
					t.Fatalf("dropped %v, want atlas-2 once", s.dropped)
				}
				if s.ended != 1 || s.res.Handing {
					t.Errorf("HandEnded %d times, Handing %v", s.ended, s.res.Handing)
				}
				if s.res.Handed != -1 {
					t.Errorf("Handed %d once let go", s.res.Handed)
				}
				if len(s.moves) != 0 {
					t.Errorf("moved %v", s.moves)
				}
				tt.Frame()
				if len(s.dropped) != 1 {
					t.Errorf("dropped again: %v", s.dropped)
				}
			})
		}
	}
}

// Escape once the value's drag started gives it up at once, the press still
// down; letting go over the target then delivers nothing, and ends nothing
// more. A second Escape stays with the bar. The bar works as before afterwards.
func TestTabHandoffEscape(t *testing.T) {
	s := newStrip()
	tt := newStripTester(t, s)
	x, y := handOut(t, s, tt, "atlas-2")
	tt.Move(x+1, y)
	if s.over != "atlas-2" {
		t.Fatalf("the value's drag did not start: over %q", s.over)
	}
	tt.KeyDown(ui.KeyEscape) // no key up: its frame would hide a missing one
	if s.canceled != 1 || s.res.Handing || s.res.Handed != -1 {
		t.Fatalf("after Escape: canceled %d, Handing %v, Handed %d", s.canceled, s.res.Handing, s.res.Handed)
	}
	if s.over != "" {
		t.Errorf("still over the target: %q", s.over)
	}
	tt.KeyUp(ui.KeyEscape)
	tt.Move(x+2, y)
	tt.Key(0, ui.KeyEscape)
	if s.canceled != 1 || s.res.Handing {
		t.Errorf("after moving on: canceled %d, Handing %v", s.canceled, s.res.Handing)
	}
	tt.Release(x+2, y)
	tt.Frame()
	if len(s.dropped) != 0 || s.ended != 0 || len(s.moves) != 0 {
		t.Errorf("let go after Escape: dropped %v, HandEnded %d, moves %v", s.dropped, s.ended, s.moves)
	}
	dragTab(t, tt, "atlas-2", 400, 400, true)
	if !slices.Equal(s.dropped, []string{"atlas-2"}) {
		t.Errorf("the next drag dropped %v", s.dropped)
	}
}

// Escape before the value's drag started, which mygo does not catch, gives
// it up too, and the drag does not start as the pointer goes on.
func TestTabHandoffEscapeBeforeItStarts(t *testing.T) {
	s := newStrip()
	tt := newStripTester(t, s)
	pressTab(t, tt, "atlas-2")
	tt.Move(392, 400)
	if !s.res.Handing {
		t.Fatal("not handed on")
	}
	tt.KeyDown(ui.KeyEscape)
	if s.canceled != 1 || s.res.Handing {
		t.Fatalf("after Escape: canceled %d, Handing %v", s.canceled, s.res.Handing)
	}
	tt.Move(400, 400)
	if s.over != "" || s.res.Handing {
		t.Errorf("the pointer moved on: over %q, Handing %v", s.over, s.res.Handing)
	}
	tt.Release(400, 400)
	tt.Frame()
	if len(s.dropped) != 0 || s.ended != 0 || len(s.moves) != 0 {
		t.Errorf("dropped %v, HandEnded %d, moves %v", s.dropped, s.ended, s.moves)
	}
}

// What a view builds before the bar on what the bar says catches up without
// the pointer moving or a key going up: a drop target as the tab leaves, and
// gone on Escape and once let go, having taken the drop in that frame.
func TestTabHandoffReachesWhatIsBuiltBefore(t *testing.T) {
	shows := func(tt *ui.Tester) bool {
		_, ok := tt.Find("zone")
		return ok
	}
	x, y := float32(400), float32(650)
	leave := func(t *testing.T, s *strip, tt *ui.Tester) {
		t.Helper()
		pressTab(t, tt, "atlas-1")
		if shows(tt) {
			t.Fatal("a target before the tab left")
		}
		tt.Move(x, y)
		if !s.res.Handing || !shows(tt) {
			t.Fatalf("left the bar: Handing %v, target %v", s.res.Handing, shows(tt))
		}
	}
	t.Run("let go", func(t *testing.T) {
		s := newStrip()
		s.zoned = true
		tt := newStripTester(t, s)
		leave(t, s, tt)
		tt.Move(x+1, y)
		tt.Release(x+1, y)
		if !slices.Equal(s.dropped, []string{"atlas-1"}) {
			t.Errorf("dropped %v", s.dropped)
		}
		if shows(tt) {
			t.Error("the target stayed once let go")
		}
	})
	t.Run("let go elsewhere", func(t *testing.T) {
		s := newStrip()
		s.zoned = true
		tt := newStripTester(t, s)
		leave(t, s, tt)
		tt.Move(50, 50)
		tt.Release(50, 50)
		if len(s.dropped) != 0 {
			t.Errorf("dropped %v", s.dropped)
		}
		if shows(tt) {
			t.Error("the target stayed once let go")
		}
	})
	t.Run("Escape", func(t *testing.T) {
		s := newStrip()
		s.zoned = true
		tt := newStripTester(t, s)
		leave(t, s, tt)
		tt.Move(x+1, y)
		tt.KeyDown(ui.KeyEscape) // no key up: its frame would hide a missing one
		if shows(tt) {
			t.Error("the target stayed after Escape")
		}
		tt.Release(x+1, y)
		if len(s.dropped) != 0 {
			t.Errorf("dropped %v", s.dropped)
		}
	})
}

// A tab's lifted look is gone in the frame it leaves the bar, not fading, or
// mygo's copy of it would show it.
func TestTabHandoffDropsTheLiftAtOnce(t *testing.T) {
	s := newStrip()
	tt := newStripTester(t, s, uitest.Animated())
	at := func() [3]uint8 {
		r := title(t, tt, "atlas-1")
		px := tt.Image().RGBAAt(int(r.X)-int(theme.Space(1)), int(r.Y+r.H/2))
		return [3]uint8{px.R, px.G, px.B}
	}
	s.tabs[0].Icon = 0 // the title is next to the padding
	tt.Frame()
	tt.Advance(time.Second)
	rest := at()
	pressTab(t, tt, "atlas-1")
	tt.Advance(time.Second)
	if got := at(); got == rest {
		t.Fatal("no lifted look: the test shows nothing")
	}
	tt.Move(400, 400)
	if !s.res.Handing {
		t.Fatal("not handed on")
	}
	if got := at(); got != rest {
		t.Errorf("in the frame it left, tab %v, want %v as before the lift", got, rest)
	}
}

// A tab closed while handed on ends it, with nothing dropped.
func TestTabHandoffTabGone(t *testing.T) {
	s := newStrip()
	tt := newStripTester(t, s)
	handOut(t, s, tt, "atlas-2")
	s.tabs = slices.Delete(s.tabs, 1, 2)
	tt.Frame()
	if s.ended != 1 || s.res.Handing {
		t.Errorf("gone: HandEnded %d times, Handing %v", s.ended, s.res.Handing)
	}
	if len(s.dropped) != 0 {
		t.Errorf("dropped %v", s.dropped)
	}
}

// A bar without Handoff, as the right island's, starts no value's drag, and a
// tab Handoff keeps stays too; both reorder as ever.
func TestTabNoHandoff(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(s *strip)
	}{
		{"no Handoff", func(s *strip) { s.opts.Handoff = nil }},
		{"Handoff keeps it", func(s *strip) { s.keep = "atlas-1" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStrip()
			tc.set(s)
			tt := newStripTester(t, s)
			pressTab(t, tt, "atlas-1")
			for _, y := range []float32{300, 400, 410} {
				tt.Move(s.bar.X+s.bar.W-4, y)
				tt.Frame()
				if s.over != "" {
					t.Fatalf("a value is over the target: %q", s.over)
				}
			}
			tt.Release(s.bar.X+s.bar.W-4, 410)
			tt.Frame()
			if s.handing || s.ended != 0 || len(s.dropped) != 0 {
				t.Errorf("Handing %v, ended %d, dropped %v", s.handing, s.ended, s.dropped)
			}
			// By its place along the bar, however far above or below it.
			if len(s.moves) != 1 {
				t.Errorf("moves %v, want the one along the bar", s.moves)
			}
		})
	}
}

// Boxes are the tabs' boxes from the bar's left and top, as scrolled: the place
// to look up where the pointer in the bar would put a tab.
func TestTabBoxes(t *testing.T) {
	s := newStrip()
	s.tabs = manyTerms()
	tt := newStripTester(t, s)
	check := func(scrolled float32) {
		t.Helper()
		if len(s.res.Boxes) != len(s.tabs) {
			t.Fatalf("%d boxes for %d tabs", len(s.res.Boxes), len(s.tabs))
		}
		for i, tb := range s.tabs {
			b := s.res.Boxes[i]
			r := title(t, tt, tb.Title)
			if r.W == 0 {
				continue // scrolled out of the bar, which clips it to nothing
			}
			r.X -= s.bar.X
			r.Y -= s.bar.Y
			if r.X < b.X || r.X+r.W > b.X+b.W || r.Y < b.Y || r.Y+r.H > b.Y+b.H {
				t.Fatalf("scrolled %v: title of %s at %+v, outside its box %+v", scrolled, tb.Title, r, b)
			}
			if b.Y < 0 || b.Y+b.H > s.bar.H {
				t.Errorf("box of %s at %+v, outside a bar %v high", tb.Title, b, s.bar.H)
			}
		}
	}
	check(0)
	first := s.res.Boxes[0].X
	tt.Scroll(s.bar.X+10, s.bar.Y+10, 0, 120)
	tt.Frame()
	check(120)
	if got := s.res.Boxes[0].X; !about(got, first-120) {
		t.Errorf("scrolled 120: the first box at %v, want %v", got, first-120)
	}
}

// §2.3: compact tabs show no title and no ×, one square each, labeled by title
// with a tooltip that says it; a click still chooses, and they leave the bar as
// any tab does. Middle clicks: the tester presses only the first button.
func TestTabCompact(t *testing.T) {
	s := newStrip()
	s.opts.Compact = true
	s.tabs[1].Pending = true
	tt := newStripTester(t, s)
	tok := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	for _, name := range titles(s.tabs) {
		r := title(t, tt, name)
		if r.W != tok.Height.Control || r.H != tok.Height.Control {
			t.Errorf("%s %v×%v, want a square of %v", name, r.W, r.H, tok.Height.Control)
		}
	}
	if _, ok := tt.Find(locales.In("en").TabClose()); ok {
		t.Error("a compact tab has a ×")
	}
	count := func(name string) int {
		n := 0
		for _, got := range tt.Texts() {
			if got == name {
				n++
			}
		}
		return n
	}
	x, y := middle(t, tt, "atlas-2")
	if n := count("atlas-2"); n != 1 {
		t.Errorf("atlas-2 shows %d times before the tooltip, want its label: %v", n, tt.Texts())
	}
	tt.Move(x, y)
	tt.Advance(time.Second)
	if n := count("atlas-2"); n != 2 {
		t.Errorf("hovered, atlas-2 shows %d times, want its label and the tooltip: %v", n, tt.Texts())
	}
	uitest.Save(t, tt, "tabs-compact")
	if err := tt.Click("zsh"); err != nil {
		t.Fatal(err)
	}
	if s.chosen != 2 || s.changed != 1 {
		t.Errorf("clicked: chose %d, %d changes", s.chosen, s.changed)
	}
	handOut(t, s, tt, "atlas-1")
	uitest.Save(t, tt, "tabs-compact-handed")
	tt.Release(400, 400)
	tt.Frame()
	if !slices.Equal(s.dropped, []string{"atlas-1"}) {
		t.Errorf("dropped %v", s.dropped)
	}
}

// A compact tab keeps its width as its dot comes and goes: what an agent does
// moves no tab along the bar.
func TestTabCompactDotTakesNoRoom(t *testing.T) {
	s := newStrip()
	s.opts.Compact = true
	tt := newStripTester(t, s)
	before := title(t, tt, "zsh")
	s.tabs[1].Pending = true
	tt.Frame()
	if got := title(t, tt, "zsh"); got.X != before.X {
		t.Errorf("a dot in atlas-2 moved zsh from %v to %v", before.X, got.X)
	}
}

// §2.3: the chosen tab of a bar without the focus lies on StateHover, as
// another tab hovered does, not on StateActive; with the focus, as ever.
func TestTabInactive(t *testing.T) {
	at := func(tt *ui.Tester, r ui.Rect) [3]uint8 {
		// In its padding, left of its title.
		px := tt.Image().RGBAAt(int(r.X)-int(theme.Space(1)), int(r.Y+r.H/2))
		return [3]uint8{px.R, px.G, px.B}
	}
	s := newStrip()
	for i := range s.tabs {
		s.tabs[i].Icon = 0 // the title is next to the padding
	}
	tt := newStripTester(t, s)
	r := title(t, tt, "atlas-1")
	active := at(tt, r)
	s.opts.Inactive = true
	tt.Frame()
	inactive := at(tt, r)
	if active == inactive {
		t.Errorf("chosen tab %v with and without the focus", active)
	}
	uitest.Save(t, tt, "tabs-inactive")
	o := title(t, tt, "atlas-2")
	tt.Move(o.X+o.W/2, o.Y+o.H/2)
	if got := at(tt, o); got != inactive {
		t.Errorf("chosen in a bar without the focus %v, hovered %v, want the same", inactive, got)
	}
}

// The bar's looks around a tab handed on, with PHROURA_SHOTS set: mygo's copy
// under the pointer shows the tab's usual look, no lifted one, in both modes.
func TestTabHandoffShots(t *testing.T) {
	for _, env := range []uitest.Env{{Dark: true, Locale: "en"}, {Dark: false, Locale: "en"}} {
		t.Run(env.String(), func(t *testing.T) {
			s := newStrip()
			tt := uitest.New(t, env, 1000, 800, s.view)
			tt.Frame()
			handOut(t, s, tt, "atlas-1")
			uitest.Save(t, tt, "tabs-handed-chosen-"+env.String())
			tt.Key(0, ui.KeyEscape)
			tt.Release(400, 400)
			tt.Frame()
			handOut(t, s, tt, "atlas-2")
			uitest.Save(t, tt, "tabs-handed-other-"+env.String())
		})
	}
}

// A tab out of the bar, and then no more Handoff: the drag ends as Escape ends it,
// and the bar does not call what is not there.
func TestTabHandoffWithdrawn(t *testing.T) {
	s := newStrip()
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 800, 900, s.view)
	tt.Frame()
	x, y := s.bar.X+40, s.bar.Y+s.bar.H/2
	tt.Press(x, y)
	tt.Move(x, y+60)
	tt.Move(x, y+80)
	if !s.handing || !s.res.Handing {
		t.Fatalf("the tab did not leave: %+v", s.res)
	}
	s.opts.Handoff = nil
	tt.Frame()
	tt.Frame()
	if s.res.Handing || s.canceled != 1 {
		t.Errorf("withdrawn: handing %v, canceled %d", s.res.Handing, s.canceled)
	}
	tt.Move(300, 400)
	if s.over != "" {
		t.Errorf("a target still takes %q", s.over)
	}
	tt.Release(300, 400)
	tt.Frame()
	if len(s.dropped) != 0 || s.ended != 0 {
		t.Errorf("let go: dropped %v, ended %d", s.dropped, s.ended)
	}
}
