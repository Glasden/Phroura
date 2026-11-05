package widget_test

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// window is a window of three panes as the app lays them out: the left
// column on Base, the terminal island on Stage, the right island on
// Raised, each labeled so that a test finds its box.
type window struct {
	panes   widget.Panes
	changed int
}

func (wd *window) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Children(func() {
		ui.Box(c).Height(tok.Layout.TitleBar).Shrink(0)
		pane := widget.ThreePane(c, &wd.panes,
			func(slot ui.Element) {
				slot.Label("left").Padding(8).Children(func() {
					ui.Text(c, "left").TextColor(tok.Color.TextSecondary)
				})
			},
			func(slot ui.Element) {
				tok.Elevation.IslandFocus.Apply(slot.Label("center").Background(tok.Color.Stage).Radius(tok.Radius.Lg))
				slot.Children(func() {})
			},
			func(slot ui.Element) {
				tok.Elevation.Island.Apply(slot.Label("right").Background(tok.Color.Raised).Radius(tok.Radius.Lg))
				slot.Children(func() {})
			},
		).Grow(1)
		if pane.Changed() {
			wd.changed++
		}
		ui.Box(c).Height(tok.Layout.StatusBar).Shrink(0)
	})
}

// gapAfter is the middle of the gap right of the pane labeled name.
func gapAfter(t *testing.T, tt *ui.Tester, name string) (x, y float32) {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("no pane %q", name)
	}
	gap := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{}).Layout.Gap
	return r.X + r.W + gap/2, r.Y + r.H/2
}

func width(t *testing.T, tt *ui.Tester, name string) float32 {
	t.Helper()
	r, ok := tt.Find(name)
	if !ok {
		t.Fatalf("no pane %q", name)
	}
	return r.W
}

func drag(tt *ui.Tester, x, y, dx float32) {
	tt.Press(x, y)
	tt.Move(x+dx/2, y)
	tt.Move(x+dx, y)
	tt.Release(x+dx, y)
}

// §2.2: dragging a gap resizes the pane beside it within its range and
// reports the width once, as the drag ends; a double click resets it.
func TestThreePaneDrag(t *testing.T) {
	wd := &window{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1600, 600, wd.view)
	if w := width(t, tt, "left"); w != 240 {
		t.Fatalf("left %v wide, want 240", w)
	}
	if w := width(t, tt, "right"); w != 492 {
		t.Fatalf("right %v wide, want 492", w)
	}

	x, y := gapAfter(t, tt, "left")
	drag(tt, x, y, 50)
	if wd.panes.Left != 290 || width(t, tt, "left") != 290 {
		t.Errorf("after dragging 50: kept %v, shown %v; want 290", wd.panes.Left, width(t, tt, "left"))
	}
	if wd.changed != 1 {
		t.Errorf("changed %d times, want once as the drag ended", wd.changed)
	}

	x, y = gapAfter(t, tt, "left")
	drag(tt, x, y, 400)
	if wd.panes.Left != 360 {
		t.Errorf("dragged past the maximum: %v, want 360", wd.panes.Left)
	}

	x, y = gapAfter(t, tt, "left")
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	if wd.panes.Left != 0 || width(t, tt, "left") != 240 {
		t.Errorf("after a double click: kept %v, shown %v; want 0 and 240", wd.panes.Left, width(t, tt, "left"))
	}

	// The right island widens as its gap moves left.
	x, y = gapAfter(t, tt, "center")
	drag(tt, x, y, -100)
	if wd.panes.Right != 592 || width(t, tt, "right") != 592 {
		t.Errorf("after dragging -100: kept %v, shown %v; want 592", wd.panes.Right, width(t, tt, "right"))
	}

	// A press that does not move changes nothing.
	before := wd.changed
	x, y = gapAfter(t, tt, "center")
	tt.Press(x, y)
	tt.Release(x, y)
	if wd.panes.Right != 592 || wd.changed != before {
		t.Errorf("a press moved the right island to %v (changed %d → %d)", wd.panes.Right, before, wd.changed)
	}
}

// §2.2: hiding a pane takes its room away at once, and the right island's
// content fades in as it shows again, its width the same.
func TestThreePaneHide(t *testing.T) {
	wd := &window{}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1600, 600, wd.view, uitest.Animated())
	shown, _ := tt.Find("right")
	at := func() [3]uint8 {
		px := tt.Image().RGBAAt(int(shown.X+shown.W/2), int(shown.Y+shown.H/2))
		return [3]uint8{px.R, px.G, px.B}
	}
	raised := at()

	wd.panes.RightHidden = true
	wd.panes.LeftHidden = true
	tt.Frame()
	if r, ok := tt.Find("center"); !ok || r.W != 1600-16 {
		t.Errorf("center %v wide with both side panes hidden, want %v", r.W, 1600-16)
	}
	tt.Advance(time.Second)
	base := at()

	wd.panes.RightHidden = false
	wd.panes.LeftHidden = false
	tt.Frame()
	tt.Advance(theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{}).Motion.Base.Duration / 2)
	if w := width(t, tt, "right"); w != 492 {
		t.Errorf("right %v wide as it shows, want 492 at once", w)
	}
	half := at()
	tt.Advance(time.Second)
	if got := at(); got != raised {
		t.Errorf("right island %v once shown, want %v", got, raised)
	}
	if half == raised || half == base {
		t.Errorf("right island %v half way, want between %v and %v", half, base, raised)
	}
}

// gapStage is an element with the keyboard focus and a GapHandle at a
// rectangle of its parent, which it does not fill.
type gapStage struct {
	axis    ui.Orientation
	rect    ui.Rect
	last    widget.GapDrag
	began   int
	ended   int
	doubles int
	focused bool
}

func (g *gapStage) view(c *ui.Context, tok *theme.Tokens) {
	ui.Box(c).Fill().Background(tok.Color.Base).Children(func() {
		f := ui.Box(c.Key("field")).Size(80, 30).Focusable().AutoFocus()
		g.focused = f.Focused()
		ui.Box(c.Key("stage")).Absolute().Left(100).Top(100).Width(600).Height(400).Children(func() {
			d := widget.GapHandle(c, tok, "gap", g.axis, g.rect)
			g.last = d
			if d.Began {
				g.began++
			}
			if d.Ended {
				g.ended++
			}
			if d.DoubleClicked {
				g.doubles++
			}
		})
	})
}

// §2.3: a handle where the rectangle says, in its parent, reports the moves of
// a press from where it began, along its axis only, with the cursor for it; a
// press alone is no move; a double click says so; and the keyboard stays.
func TestGapHandle(t *testing.T) {
	for _, tc := range []struct {
		name   string
		axis   ui.Orientation
		rect   ui.Rect
		cursor ui.Cursor
		dx, dy float32 // the way that counts
	}{
		{"horizontal", ui.Horizontal, ui.Rect{X: 296, Y: 0, W: 8, H: 400}, ui.CursorResizeEW, 1, 0},
		{"vertical", ui.Vertical, ui.Rect{X: 0, Y: 196, W: 600, H: 8}, ui.CursorResizeNS, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &gapStage{axis: tc.axis, rect: tc.rect}
			tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 800, 600, g.view)
			tt.Frame()
			if !g.focused {
				t.Fatal("the field took no focus: the test shows nothing")
			}
			x, y := 100+tc.rect.X+tc.rect.W/2, 100+tc.rect.Y+tc.rect.H/2

			// Hovering shows the cursor; beside the handle, there is none of it.
			tt.Move(x, y)
			if got := tt.Cursor(); got != tc.cursor {
				t.Errorf("over the handle, cursor %v, want %v", got, tc.cursor)
			}
			tt.Move(x-20*tc.dx+50*tc.dy, y-20*tc.dy+50*tc.dx)
			if got := tt.Cursor(); got == tc.cursor {
				t.Errorf("beside the handle, cursor %v", got)
			}

			// A press alone moves nothing and ends nothing.
			tt.Move(x, y)
			tt.Press(x, y)
			if g.began != 1 || !g.last.Held || g.last.Moving {
				t.Errorf("pressed: began %d, %+v", g.began, g.last)
			}
			tt.Release(x, y)
			tt.Frame()
			if g.last.Held || g.ended != 0 {
				t.Errorf("let go unmoved: ended %d, %+v", g.ended, g.last)
			}

			// A drag, out and back, counts from the press, and sideways is
			// nothing. Back at the start is a place to set too.
			tt.Advance(time.Second)
			tt.Press(x, y)
			if g.began != 2 {
				t.Errorf("began %d times over two presses", g.began)
			}
			tt.Move(x+30*tc.dx+5*tc.dy, y+30*tc.dy+5*tc.dx)
			tt.Move(x+50*tc.dx+9*tc.dy, y+50*tc.dy+9*tc.dx)
			if !g.last.Held || !g.last.Moving || !about(g.last.Moved, 50) {
				t.Errorf("dragged 50: %+v", g.last)
			}
			if g.ended != 0 {
				t.Errorf("ended %d times while held", g.ended)
			}
			tt.Move(x, y)
			if !g.last.Moving || !about(g.last.Moved, 0) {
				t.Errorf("back where it began: %+v", g.last)
			}
			tt.Move(x-40*tc.dx, y-40*tc.dy)
			if !about(g.last.Moved, -40) {
				t.Errorf("dragged -40: %+v", g.last)
			}
			tt.Release(x-40*tc.dx, y-40*tc.dy)
			tt.Frame()
			if g.ended != 1 || g.last.Held || g.last.Moving {
				t.Errorf("let go: ended %d, %+v", g.ended, g.last)
			}

			// A double click.
			tt.Advance(time.Second)
			tt.ClickAt(x, y)
			if g.doubles != 0 {
				t.Errorf("one click counted as %d double clicks", g.doubles)
			}
			tt.ClickAt(x, y)
			if g.doubles != 1 {
				t.Errorf("double clicked: %d", g.doubles)
			}

			if !g.focused {
				t.Error("the handle took the focus")
			}
		})
	}
}

// The handle looks as the splitters do: nothing until hovered, a bar in its
// middle then, another color while held. With PHROURA_SHOTS set it saves
// gap-<state>.png.
func TestGapHandleLook(t *testing.T) {
	g := &gapStage{axis: ui.Horizontal, rect: ui.Rect{X: 296, Y: 0, W: 8, H: 400}}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 800, 600, g.view)
	x, y := float32(100+296+4), float32(300)
	at := func() [3]uint8 {
		px := tt.Image().RGBAAt(int(x), int(y))
		return [3]uint8{px.R, px.G, px.B}
	}
	rest := at()
	tt.Move(x, y)
	uitest.Save(t, tt, "gap-hover")
	hover := at()
	if hover == rest {
		t.Error("hovered, no bar shows")
	}
	tt.Press(x, y)
	uitest.Save(t, tt, "gap-held")
	if held := at(); held == hover || held == rest {
		t.Errorf("held %v, hovered %v, at rest %v", held, hover, rest)
	}
	tt.Release(x, y)
}

// The three panes in both modes, a gap hovered. With PHROURA_SHOTS set it
// saves panes-<env>.png.
func TestThreePaneShots(t *testing.T) {
	for _, env := range []uitest.Env{{Dark: true, Locale: "en"}, {Dark: false, Locale: "en"}} {
		t.Run(env.String(), func(t *testing.T) {
			wd := &window{}
			tt := uitest.New(t, env, 1280, 720, wd.view)
			x, y := gapAfter(t, tt, "center")
			tt.Move(x, y)
			uitest.Save(t, tt, "panes-"+env.String())
		})
	}
}

// §2.2, §2.3: resizing leaves the keyboard where it was, in the terminal: a press
// on a splitter of the panes, or on RowSplitter's, takes it nowhere.
func TestSplittersKeepTheKeyboard(t *testing.T) {
	var focused bool
	height := float32(120)
	view := func(c *ui.Context, tok *theme.Tokens) {
		ui.Column(c).Fill().Background(tok.Color.Base).Children(func() {
			ps := &widget.Panes{}
			widget.ThreePane(c, ps,
				func(slot ui.Element) { slot.Label("left").Children(func() {}) },
				func(slot ui.Element) {
					slot.Label("center").Column().Children(func() {
						f := ui.Box(c.Key("field")).Height(height).Shrink(0).Label("above").Focusable().AutoFocus()
						focused = f.Focused()
						widget.RowSplitter(c, tok, "row", tok.Layout.Gap, height, func(float32) {})
						ui.Box(c.Key("below")).Grow(1)
					})
				},
				func(slot ui.Element) { slot.Children(func() {}) },
			).Grow(1)
		})
	}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1600, 600, view)
	tt.Frame()
	if !focused {
		t.Fatal("the field took no focus: the test shows nothing")
	}
	gap := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{}).Layout.Gap
	above, ok := tt.Find("above")
	if !ok {
		t.Fatal("no field")
	}
	lx, ly := gapAfter(t, tt, "left")
	rx, ry := gapAfter(t, tt, "center")
	for _, at := range []struct {
		name string
		x, y float32
	}{
		{"the left splitter", lx, ly},
		{"the right splitter", rx, ry},
		{"the row splitter", above.X + above.W/2, above.Y + above.H + gap/2},
	} {
		tt.Advance(time.Second)
		tt.Press(at.x, at.y)
		if !focused {
			t.Errorf("pressing %s took the keyboard", at.name)
		}
		tt.Release(at.x, at.y)
		tt.Frame()
		if !focused {
			t.Errorf("after pressing %s the keyboard is gone", at.name)
		}
	}
}
