package widget_test

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/uitest"
)

// overlays opens a popover and a dialog, each with the token transition
// glaterm gives it (docs/DESIGN.md §7.3). Their panels are Inverse over
// Base, so that a fade shows as a color between the two.
type overlays struct{ popover, dialog bool }

func (o *overlays) view(c *ui.Context, tok *theme.Tokens) {
	ui.Column(c).Fill().Background(tok.Color.Base).Padding(24).Gap(12).Children(func() {
		open := ui.ButtonBase(c).Padding(8).Children(func() { ui.Text(c, "Popover") })
		if open.Clicked() {
			o.popover = true
		}
		ui.PopoverBase(c, open, &o.popover, func(panel ui.Element) {
			panel.Label("popover-panel").Size(160, 100).Background(tok.Color.Inverse).Transition(tok.Motion.Pop())
		})
		if ui.ButtonBase(c).Padding(8).Children(func() { ui.Text(c, "Dialog") }).Clicked() {
			o.dialog = true
		}
		ui.DialogBase(c, &o.dialog, func(backdrop, panel ui.Element) {
			backdrop.Background(tok.Color.Scrim).Transition(tok.Motion.Fade())
			panel.Label("dialog-panel").Size(160, 100).Background(tok.Color.Inverse)
		})
	})
}

// center is the color of the middle of r in the tester's last frame.
func center(tt *ui.Tester, r ui.Rect) color.RGBA {
	img := tt.Image()
	return img.RGBAAt(int(r.X+r.W/2), int(r.Y+r.H/2))
}

// far reports whether a and b differ by more than a blend's rounding.
func far(a, b color.RGBA) bool {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b.R)+d(a.G, b.G)+d(a.B, b.B) > 24
}

// §12 level 2 ⑤: popovers and dialogs fade in and out. They do only while
// widget.Frame keeps mygo's overlay root alive with the toast layer; this
// test guards that detail of mygo's.
func TestOverlayTransitionsPlay(t *testing.T) {
	tok := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	for _, tc := range []struct {
		name, button, panel string
		half                time.Duration
	}{
		{"popover", "Popover", "popover-panel", tok.Motion.Base.Duration / 2},
		{"dialog", "Dialog", "dialog-panel", tok.Motion.Slow.Duration / 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := &overlays{}
			tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 480, 360, o.view, uitest.Animated())
			tt.Click(tc.button)
			tt.Advance(tc.half)
			r, ok := tt.Find(tc.panel)
			if !ok {
				t.Fatal("panel not shown")
			}
			entering := center(tt, r)
			tt.Advance(time.Second)
			shown := center(tt, r)

			tt.Key(0, ui.KeyEscape)
			tt.Advance(tc.half)
			leaving := center(tt, r)
			tt.Advance(time.Second)
			if _, still := tt.Find(tc.panel); still {
				t.Fatal("panel still shown after Escape")
			}
			gone := center(tt, r)

			if !far(shown, gone) {
				t.Fatalf("panel %v indistinguishable from what is under it %v", shown, gone)
			}
			if !far(entering, shown) || !far(entering, gone) {
				t.Errorf("entering: %v at half time, want between %v and %v", entering, gone, shown)
			}
			if !far(leaving, shown) || !far(leaving, gone) {
				t.Errorf("leaving: %v at half time, want between %v and %v", leaving, shown, gone)
			}
		})
	}
}

// The toast layer is there with no toast: it must not take the pointer
// from what is under it.
func TestFrameLetsPointerThrough(t *testing.T) {
	clicks := 0
	tt := uitest.New(t, uitest.Env{Dark: false, Locale: "en"}, 480, 360, func(c *ui.Context, tok *theme.Tokens) {
		ui.Column(c).Fill().Justify(ui.End).AlignItems(ui.End).Padding(8).Children(func() {
			if ui.ButtonBase(c).Padding(8).Children(func() { ui.Text(c, "Corner") }).Clicked() {
				clicks++
			}
		})
	})
	tt.Click("Corner")
	if clicks != 1 {
		t.Errorf("clicks = %d, want 1: the toast layer took the click", clicks)
	}
}
