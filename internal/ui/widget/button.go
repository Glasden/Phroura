package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// ButtonKind is the look of a button (docs/DESIGN.md §9.1).
type ButtonKind int

const (
	// Primary is the inverse button, for the one main action of a card or
	// a dialog. Never the accent (§5.3).
	Primary ButtonKind = iota
	// Secondary is outlined.
	Secondary
	// Ghost has no face until hovered.
	Ghost
	// Danger is Danger text, on its own tint while hovered and pressed.
	Danger
	// DangerSolid is filled with Danger: only the action of a dialog
	// confirming what destroys.
	DangerSolid
)

// Button builds a button of kind showing label and returns it; ask Clicked
// whether it was clicked. It reads the options Icon, Disabled and Compact.
func Button(c *ui.Context, kind ButtonKind, label string, o ...Opt) ui.Element {
	return dressButton(c, ui.ButtonBase(c), kind, label, collect(o))
}

// dressButton gives b, a button without a look, the look of a button of
// kind showing label, as mygo's toast parts make them.
func dressButton(c *ui.Context, b ui.Element, kind ButtonKind, label string, cfg opts) ui.Element {
	t := theme.Of(c)
	h, glyph := t.Button.Height, t.Icon.Medium
	if cfg.compact {
		h, glyph = t.Height.Compact, t.Icon.Small
	}
	b = cfg.faded(b.Disabled(cfg.disabled)).Height(h).Padding(0, theme.Space(3)).
		Gap(theme.Space(1.5)).Radius(t.Button.Radius)
	paintButton(b, t, buttonStyle(t, kind), kind != Ghost && kind != Danger)
	return b.Children(func() {
		if cfg.icon != 0 {
			icons.Icon(c, cfg.icon, glyph)
		}
		ui.Text(c, label).SingleLine().FontSize(t.Type.Label.Size).FontWeight(t.Type.Label.Weight)
	})
}

// IconButton builds a square button showing only icon, ghost-styled, and
// returns it. label names it for assistive technology and is its tooltip
// (§7.1): pass it from the locale catalog. It reads the options Disabled
// and Compact.
func IconButton(c *ui.Context, icon icons.Name, label string, o ...Opt) ui.Element {
	return dressIconButton(c, ui.ButtonBase(c), icon, label, collect(o))
}

// dressIconButton gives b, a button without a look, the look of an icon
// button.
func dressIconButton(c *ui.Context, b ui.Element, icon icons.Name, label string, cfg opts) ui.Element {
	t := theme.Of(c)
	h, glyph := t.Button.Height, t.Icon.Medium
	if cfg.compact {
		h, glyph = t.Height.Compact, t.Icon.Small
	}
	b = cfg.faded(b.Disabled(cfg.disabled)).Size(h, h).Radius(t.Button.Radius).
		Label(label).Tooltip(label)
	paintButton(b, t, t.Button.Ghost, false)
	return b.Children(func() { icons.Icon(c, icon, glyph) })
}

// RoundIconButton builds a round button of kind showing only icon, a Field
// across, and returns it: the one action of a box to write in, as the Chat's
// send. label names it for assistive technology and is its tooltip (§7.1). It
// reads the option Disabled.
func RoundIconButton(c *ui.Context, kind ButtonKind, icon icons.Name, label string, o ...Opt) ui.Element {
	t := theme.Of(c)
	cfg := collect(o)
	b := cfg.faded(ui.ButtonBase(c).Disabled(cfg.disabled)).Size(t.Height.Field, t.Height.Field).
		Radius(t.Radius.Pill).Label(label).Tooltip(label)
	paintButton(b, t, buttonStyle(t, kind), kind != Ghost && kind != Danger)
	return b.Children(func() { icons.Icon(c, icon, t.Icon.Medium) })
}

func buttonStyle(t *theme.Tokens, kind ButtonKind) theme.ButtonStyle {
	switch kind {
	case Secondary:
		return t.Button.Secondary
	case Ghost:
		return t.Button.Ghost
	case Danger:
		return t.Button.Danger
	case DangerSolid:
		return t.Button.DangerSolid
	}
	return t.Button.Primary
}

// paintButton colors b for its state, with its colors changing over
// Motion.Fast, and shrinks it to PressScale while pressed when press is
// set. mygo draws a disabled element at Opacity.Disabled itself (§9.1).
func paintButton(b ui.Element, t *theme.Tokens, st theme.ButtonStyle, press bool) {
	bg, fg := st.Background, st.Text
	pressed := b.Pressed()
	switch {
	case b.IsDisabled():
	case pressed:
		bg, fg = st.Pressed, st.HoverText
	case b.Hovered():
		bg, fg = st.Hover, st.HoverText
	}
	b.Background(bg).TextColor(fg).Transition(t.Motion.Colors())
	if st.Border != ui.Transparent {
		b.Border(1, st.Border)
	}
	if press {
		scale := float32(1)
		if pressed {
			scale = t.Motion.PressScale
		}
		b.AnimatePose(ui.Pose{Scale: scale}, ui.Animation{Duration: t.Motion.Fast.Duration, Ease: t.Motion.Fast.Ease})
	}
}
