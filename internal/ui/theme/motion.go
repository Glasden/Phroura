package theme

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The two curves of the motion tokens (docs/DESIGN.md §7.3).
var (
	// Standard eases in and out, for most transitions.
	Standard = ui.CubicBezier(.4, 0, .2, 1)
	// ExpoOut starts fast and settles slowly, for the drawer.
	ExpoOut = ui.CubicBezier(.19, 1, .22, 1)
)

// Curve is a duration and an easing.
type Curve struct {
	Duration time.Duration
	Ease     ui.Easing
}

// Exit returns the curve of the matching exit: 0.7 times as long, with
// the standard easing.
func (c Curve) Exit() Curve {
	return Curve{Duration: c.Duration * 7 / 10, Ease: Standard}
}

// Motion holds the motion tokens (§7.3, §7.4).
type Motion struct {
	Fast   Curve // hover and press colors, the focus ring
	Base   Curve // popovers, menus, tooltips, toasts entering; indicators; the right island's content fading in
	Slow   Curve // dialogs, the command palette entering; the settings page
	Drawer Curve // the drawer's height

	// Stagger delays each row of a list entering at once, for at most
	// StaggerRows rows.
	Stagger     time.Duration
	StaggerRows int

	// PressScale is the scale of a pressed button (AnimatePose).
	PressScale float32
	// Popovers enter from PopScale and PopOffset DIPs below their place,
	// fading in; toasts from ToastOffset DIPs below.
	PopScale    float32
	PopOffset   float32
	ToastOffset float32
	// SpringPrecision is the precision of springs that move pixels;
	// the default makes them settle too slowly.
	SpringPrecision float32

	// Ambient animations drawn in Draw callbacks (§7.3 level 1): the
	// period of a status dot's ring while waiting and while running, and
	// the frame rate that repaints only that area.
	PulseWaiting time.Duration
	PulseRunning time.Duration
	AmbientFPS   int

	// Reduced reports whether motion is reduced, by the desktop or by the
	// setting. Ambient animations drawn by glaterm read it and turn static
	// (§7.4); mygo handles its own animations.
	Reduced bool
}

// Colors returns the transition of an element's colors on hover and
// press. Without Ease mygo eases out, which is not the token's curve.
func (m Motion) Colors() ui.ElementTransition {
	return ui.ElementTransition{Colors: true, Duration: m.Fast.Duration, Ease: m.Fast.Ease}
}

func motion(reduced bool) Motion {
	return Motion{
		Fast:            Curve{120 * time.Millisecond, Standard},
		Base:            Curve{200 * time.Millisecond, Standard},
		Slow:            Curve{280 * time.Millisecond, Standard},
		Drawer:          Curve{240 * time.Millisecond, ExpoOut},
		Stagger:         24 * time.Millisecond,
		StaggerRows:     6,
		PressScale:      .97,
		PopScale:        .97,
		PopOffset:       4,
		ToastOffset:     8,
		SpringPrecision: .5,
		PulseWaiting:    2 * time.Second,
		PulseRunning:    1600 * time.Millisecond,
		AmbientFPS:      30,
		Reduced:         reduced,
	}
}

// MotionMode is the "Animations" setting (§7.4, §11.1).
type MotionMode int

const (
	// MotionSystem follows the desktop.
	MotionSystem MotionMode = iota
	// MotionFull is full motion, unless the desktop reduces motion: mygo
	// reads the desktop's preference and the app cannot override it.
	MotionFull
	// MotionReduced turns off every animation, color fades too
	// (Context.DisableAnimations).
	MotionReduced
)
