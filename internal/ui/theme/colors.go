package theme

import (
	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/theme/colorx"
)

// Colors is the semantic layer (docs/DESIGN.md §5.1): one set for the dark
// mode and one for the light, named for what they are used for. Components
// read this layer or the component layer, never raw.
type Colors struct {
	// Surfaces, from the deepest to the highest.
	Base    ui.Color // the window; the sidebar, title bar and status bar
	Raised  ui.Color // the right island, input fields
	Stage   ui.Color // the terminal island, the settings content: the brightest work surface
	Overlay ui.Color // cards, popovers, toasts, the command palette

	// Translucent layers drawn over a surface.
	StateHover  ui.Color // hovered
	StateActive ui.Color // pressed; the selected session row and tab
	Hairline    ui.Color // dividers
	Border      ui.Color // control outlines, secondary buttons

	Text          ui.Color
	TextSecondary ui.Color
	TextMuted     ui.Color // captions, timestamps, placeholders

	Inverse   ui.Color // primary buttons, switches that are on, check boxes, progress
	OnInverse ui.Color // text on Inverse

	// Accent is kiln red, which only means "this needs you" (§5.3).
	Accent     ui.Color
	AccentInk  ui.Color // the accent as text
	AccentDot  ui.Color // the accent as a dot
	AccentSoft ui.Color // the accent's light fill (new ports)

	Success ui.Color
	Warning ui.Color
	Danger  ui.Color
	Info    ui.Color
	Idle    ui.Color // the idle status dot; for dots only

	Selection ui.Color // selected text, in fields and the terminal
	FocusRing ui.Color // the keyboard focus ring
	Scrollbar ui.Color
	Scrim     ui.Color // behind the expanded drawer and dialogs
}

// TerminalColors are the colors of the terminal and of diff bodies
// (§5.4). They override the plugin's "Claude Dark" / "Claude Light"
// palettes; the ANSI colors not listed keep the palette's values.
type TerminalColors struct {
	Background  ui.Color
	Foreground  ui.Color
	Cursor      ui.Color
	Selection   ui.Color
	BrightBlack ui.Color // dim text; agents' gray text uses it
	Red         ui.Color
	Green       ui.Color
	Yellow      ui.Color
	Blue        ui.Color
	Magenta     ui.Color
	Cyan        ui.Color
}

// accentSet holds the accent and its two derived forms for one mode.
type accentSet struct {
	Accent, Ink, Dot ui.Color
}

// kiln is the default accent, with the values of §5.1.
func kiln(dark bool) accentSet {
	if dark {
		return accentSet{Accent: raw.Kiln366, Ink: raw.Kiln292, Dot: raw.Kiln366}
	}
	return accentSet{Accent: raw.Kiln366, Ink: raw.Kiln505, Dot: raw.Kiln421}
}

// neutralColors returns the semantic colors of one mode without the
// accent: the accent depends on these surfaces (deriveAccent).
func neutralColors(dark bool) Colors {
	a := colorx.WithAlpha
	if dark {
		return Colors{
			Base:          raw.Gray808,
			Raised:        raw.Gray764,
			Stage:         raw.Gray732,
			Overlay:       raw.Gray688,
			StateHover:    a(raw.Gray33, .055),
			StateActive:   a(raw.Gray33, .085),
			Hairline:      a(raw.Gray107, .09),
			Border:        a(raw.Gray107, .16),
			Text:          raw.Gray33,
			TextSecondary: raw.Gray193,
			TextMuted:     raw.Gray314,
			Inverse:       raw.Gray33,
			OnInverse:     raw.Gray786,
			Success:       raw.Green268,
			Warning:       raw.Yellow197,
			Danger:        raw.Red290,
			Info:          raw.Blue257,
			Idle:          raw.Gray398,
			FocusRing:     a(raw.Gray33, .60),
			Scrollbar:     a(raw.Gray33, .22),
			Scrim:         a(raw.Gray859, .42),
		}
	}
	return Colors{
		Base:          raw.Gray87,
		Raised:        raw.Gray40,
		Stage:         raw.Gray15,
		Overlay:       raw.Gray0,
		StateHover:    a(raw.Gray786, .045),
		StateActive:   a(raw.Gray786, .075),
		Hairline:      a(raw.Gray764, .09),
		Border:        a(raw.Gray764, .16),
		Text:          raw.Gray786,
		TextSecondary: raw.Gray641,
		TextMuted:     raw.Gray530,
		Inverse:       raw.Gray786,
		OnInverse:     raw.Gray18,
		Success:       raw.Green526,
		Warning:       raw.Yellow511,
		Danger:        raw.Red497,
		Info:          raw.Blue512,
		Idle:          raw.Gray432,
		FocusRing:     a(raw.Gray786, .55),
		Scrollbar:     a(raw.Gray786, .22),
		Scrim:         a(raw.Umber737, .16),
	}
}

// withAccent fills in the accent and the colors made from it.
func (c Colors) withAccent(dark bool, s accentSet) Colors {
	c.Accent, c.AccentInk, c.AccentDot = s.Accent, s.Ink, s.Dot
	if dark {
		c.AccentSoft = colorx.WithAlpha(s.Accent, .18)
		c.Selection = colorx.WithAlpha(s.Accent, .28)
	} else {
		c.AccentSoft = colorx.WithAlpha(s.Accent, .15)
		c.Selection = colorx.WithAlpha(s.Accent, .22)
	}
	return c
}

// highContrast applies the desktop's high contrast preference (§4.2):
// hairlines as strong as borders, muted text as secondary text, an opaque
// focus ring.
func (c Colors) highContrast() Colors {
	c.Hairline = c.Border
	c.TextMuted = c.TextSecondary
	c.FocusRing = c.Text
	return c
}

// terminalColors returns the terminal colors of one mode (§5.4).
func terminalColors(c Colors, dark bool) TerminalColors {
	t := TerminalColors{
		Background: c.Stage,
		Cursor:     c.Text,
		Selection:  c.Selection,
	}
	if dark {
		t.Foreground = raw.Gray76
		t.BrightBlack = raw.Gray314
		t.Red = raw.Red309
		t.Green = raw.Green232
		t.Yellow = raw.Yellow197
		t.Blue = raw.Blue257
		t.Magenta = raw.Magenta240
		t.Cyan = raw.Cyan233
	} else {
		t.Foreground = raw.Gray719
		t.BrightBlack = raw.Gray530
		t.Red = raw.Red497
		t.Green = raw.Green526
		t.Yellow = raw.Yellow511
		t.Blue = raw.Blue512
		t.Magenta = raw.Magenta490
		t.Cyan = raw.Cyan491
	}
	return t
}
