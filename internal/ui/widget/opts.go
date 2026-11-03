package widget

import "phroura/internal/ui/icons"

// Opt is an option of a control. Each control says which options it reads
// and ignores the others.
type Opt func(*opts)

type opts struct {
	icon           icons.Name
	disabled       bool
	compact        bool
	installedFonts []FontChoice
	locked         map[int]string
}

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

// Compact makes a control Height.Compact high in place of its own height,
// for the status bar.
func Compact() Opt { return func(o *opts) { o.compact = true } }
