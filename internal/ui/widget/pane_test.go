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
