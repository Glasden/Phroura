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

// Motion holds the motion tokens (§7.3, §7.4). An element leaves as it
// enters, over the same curve: an ElementTransition has one duration for
// both ways.
type Motion struct {
	Fast   Curve // hover and press background and border colors
	Base   Curve // popovers, menus, dropdown lists, toasts entering and leaving; indicators; the right island's content fading in
	Slow   Curve // dialogs, the command palette fading in and out; the settings page
	Drawer Curve // the drawer's height

	// Stagger delays each row of a list entering at once, for at most
	// StaggerRows rows.
	Stagger     time.Duration
	StaggerRows int

	// PressScale is the scale of a pressed button (AnimatePose).
	PressScale float32
	// Popovers, menus, dropdown lists and toasts enter from PopScale,
	// fading in, and leave the same way. They do not move: mygo places
	// overlays after layout transitions, so Motion's X and Y do nothing
	// there (§7.3).
	PopScale float32
	// SpringPrecision is the precision of springs that move pixels;
	// the default makes them settle too slowly.
	SpringPrecision float32

	// Ambient animations drawn in Draw callbacks (§7.3 level 1): the
	// period of a status dot's ring while a request waits, one turn of a
	// spinner, and the frame rate that repaints only their area.
	PulseWaiting time.Duration
	Spin         time.Duration
	AmbientFPS   int

	// Reduced reports whether motion is reduced, by the desktop or by the
	// setting. Ambient animations drawn by Phroura read it and turn static
	// (§7.4); mygo handles its own animations.
	Reduced bool
	// Paused reports whether the window is minimized (Settings.Paused):
	// ambient animations draw as they are, and ask for no next frame
	// (§7.3), until the window is restored and builds them again.
	Paused bool
}

// Colors returns the transition of an element's colors on hover and
// press. Without Ease mygo eases out, which is not the token's curve.
func (m Motion) Colors() ui.ElementTransition {
	return ui.ElementTransition{Colors: true, Duration: m.Fast.Duration, Ease: m.Fast.Ease}
}

// Pop returns the transition of a popover's panel, a menu, a dropdown
// list or a toast entering and leaving: fading and scaling from PopScale
// over Base. It plays only while the root view keeps mygo's overlay root
// alive by calling ui.ToastViewportBase in every frame (§7.3).
func (m Motion) Pop() ui.ElementTransition {
	from := &ui.Motion{Scale: m.PopScale}
	return ui.ElementTransition{Duration: m.Base.Duration, Ease: m.Base.Ease, Enter: from, Exit: from}
}

// List returns the transition of the items of a list whose rows come and
// go, as the session list's (§9): a row coming unfolds from nothing and
// fades in, one going folds away as it fades, and the items after them
// follow, over Base. Give it to every item of the list, each keyed, for
// them to move in step.
func (m Motion) List() ui.ElementTransition {
	fold := &ui.Motion{Collapse: true}
	return ui.ElementTransition{Position: true, Duration: m.Base.Duration, Ease: m.Base.Ease, Enter: fold, Exit: fold}
}

// Follow returns List's transition for the items after one that folds or
// unfolds in their list (§9.13): the fold moves the layout in every frame, and
// they show where it puts them, as a transition of their place, starting
// again from where it is in every frame, would trail a frame and more behind.
// They come and go as List's items do. Colors alone is what leaves their place
// out: they change no colors of their own.
func (m Motion) Follow() ui.ElementTransition {
	fold := &ui.Motion{Collapse: true}
	return ui.ElementTransition{Colors: true, Duration: m.Base.Duration, Ease: m.Base.Ease, Enter: fold, Exit: fold}
}

// Move returns the transition of an element moving to a new place as
// the others around it come, go or move, as the tabs making room for one
// dragged (§9.12), over Base. Give it to the element in every frame, keyed,
// for it to move from where the frame before laid it out.
func (m Motion) Move() ui.ElementTransition {
	return ui.ElementTransition{Position: true, Duration: m.Base.Duration, Ease: m.Base.Ease}
}

// Fade returns the transition of a dialog entering and leaving, the
// command palette's too, over Slow. Set it on DialogBase's backdrop, which
// the panel fades with: a Transition on the panel does not play, as the
// panel and the backdrop appear in the same frame (§7.3).
func (m Motion) Fade() ui.ElementTransition {
	from := &ui.Motion{}
	return ui.ElementTransition{Duration: m.Slow.Duration, Ease: m.Slow.Ease, Enter: from, Exit: from}
}

func motion(reduced, paused bool) Motion {
	return Motion{
		Fast:            Curve{120 * time.Millisecond, Standard},
		Base:            Curve{200 * time.Millisecond, Standard},
		Slow:            Curve{280 * time.Millisecond, Standard},
		Drawer:          Curve{240 * time.Millisecond, ExpoOut},
		Stagger:         24 * time.Millisecond,
		StaggerRows:     6,
		PressScale:      .97,
		PopScale:        .97,
		SpringPrecision: .5,
		PulseWaiting:    2 * time.Second,
		Spin:            time.Second,
		AmbientFPS:      30,
		Reduced:         reduced,
		Paused:          paused,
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
