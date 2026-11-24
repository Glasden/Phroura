package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
)

// Opt is an option of a control. Each control says which options it reads
// and ignores the others.
type Opt func(*opts)

type opts struct {
	icon           icons.Name
	disabled       bool
	fade           float32 // Arming's; 0 for none
	compact        bool
	installedFonts []FontChoice
	locked         map[int]string
	clicked        *int
}

// Clicked has a Segmented set *i to the segment clicked in this frame, the
// chosen one too, which changes nothing: a segment that opens a menu opens
// it again. *i is left alone in a frame with no click.
func Clicked(i *int) Opt { return func(o *opts) { o.clicked = i } }

// Locked makes segment i of a Segmented unavailable: it shows a lock
// before its label and tip as its tooltip, saying why (docs/DESIGN.md
// §11.2). It can be given for several segments.
func Locked(i int, tip string) Opt {
	return func(o *opts) {
		if o.locked == nil {
			o.locked = map[int]string{}
		}
		o.locked[i] = tip
	}
}

// InstalledFonts supplies the complete catalog to a filtered FontPicker,
// so a hidden proportional font is not mistaken for an uninstalled one.
func InstalledFonts(fonts []FontChoice) Opt { return func(o *opts) { o.installedFonts = fonts } }

func collect(o []Opt) opts {
	var cfg opts
	for _, f := range o {
		f(&cfg)
	}
	return cfg
}

// Icon puts icon n before a control's text.
func Icon(n icons.Name) Opt { return func(o *opts) { o.icon = n } }

// Disabled disables a control when d is true: it takes neither the pointer
// nor the focus, and mygo draws it at half opacity. Use it in place of
// Element.Disabled, which comes too late for the control to drop its
// hover and press colors. Disable the control, not the card or row it is
// in: mygo draws a disabled element whole at half opacity, its own
// background too (docs/DESIGN.md §9.1).
func Disabled(d bool) Opt { return func(o *opts) { o.disabled = d } }

// Arming is Disabled(!on) for a control that waits before it takes the
// pointer, as a request card's do (docs/DESIGN.md §3.2 rule 8). Once on,
// the control shows at fade: the card animates it from the half opacity
// mygo drew the disabled control at to 1, so that the control fades into
// its enabled look rather than jump to it (§9.1).
func Arming(on bool, fade float32) Opt {
	return func(o *opts) {
		o.disabled, o.fade = !on, 0
		if on {
			o.fade = fade
		}
	}
}

// faded gives e the opacity Arming fades a control in with, while it does.
func (o opts) faded(e ui.Element) ui.Element {
	if o.fade > 0 && o.fade < 1 {
		return e.Opacity(o.fade)
	}
	return e
}

// Compact makes a control Height.Compact high in place of its own height,
// for the status bar.
func Compact() Opt { return func(o *opts) { o.compact = true } }
