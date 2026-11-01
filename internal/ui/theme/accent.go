package theme

import (
	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/theme/colorx"
)

// Minimum contrast ratios (docs/DESIGN.md §5.2).
const (
	MinTextContrast = 4.5 // text on its background
	MinDotContrast  = 3.0 // dots and icons
)

// textBackgrounds returns the backgrounds every text color must read on
// (§5.2, §12 level 1 ①): the four surfaces, and Base, Raised and Stage
// under StateHover (hovered session rows, buttons, tabs).
func textBackgrounds(c Colors) []ui.Color {
	return []ui.Color{
		c.Base, c.Raised, c.Stage, c.Overlay,
		colorx.Over(c.StateHover, c.Base),
		colorx.Over(c.StateHover, c.Raised),
		colorx.Over(c.StateHover, c.Stage),
	}
}

// stateRowBackgrounds returns the rows where only Text and TextSecondary
// are used (§5.2): every surface under StateActive (the selected session
// row and tab, the highlighted row of the command palette), and Overlay
// under StateHover (hovered rows of menus and popovers). Muted text,
// status colors and the accent ink fall below 4.5:1 there.
func stateRowBackgrounds(c Colors) []ui.Color {
	return []ui.Color{
		colorx.Over(c.StateActive, c.Base),
		colorx.Over(c.StateActive, c.Raised),
		colorx.Over(c.StateActive, c.Stage),
		colorx.Over(c.StateActive, c.Overlay),
		colorx.Over(c.StateHover, c.Overlay),
	}
}

// dotBackgrounds returns the backgrounds status dots sit on: every text
// background, and the selected rows of Base, Raised and Stage, which keep
// their dots. Rows of menus and popovers on Overlay show icons, not
// status dots.
func dotBackgrounds(c Colors) []ui.Color {
	return append(textBackgrounds(c),
		colorx.Over(c.StateActive, c.Base),
		colorx.Over(c.StateActive, c.Raised),
		colorx.Over(c.StateActive, c.Stage),
	)
}

// buttonBackgrounds returns where buttons sit: the four surfaces.
func buttonBackgrounds(c Colors) []ui.Color {
	return []ui.Color{c.Base, c.Raised, c.Stage, c.Overlay}
}

// minContrast returns the lowest contrast of fg over the backgrounds.
func minContrast(fg ui.Color, bgs []ui.Color) float64 {
	low := 21.0
	for _, bg := range bgs {
		low = min(low, colorx.Contrast(fg, bg))
	}
	return low
}

// deriveAccent makes the accent set of a color the user chose (the Windows
// accent, §11.1) for the mode of c, by the method of §5.2:
//
//   - the ink is the accent mixed in OKLab with white (dark mode) at 20%
//     or with the light mode's text color at 32%, and further, a percent at
//     a time, until it reads on every text background;
//   - the dot is the accent itself, mixed with the text color a percent at
//     a time until it reaches 3:1 on every background a dot sits on.
//
// For kiln red the mix ratios give §5.1's ink exactly; its dots are
// §5.1's own values (kiln).
func deriveAccent(accent ui.Color, c Colors, dark bool) accentSet {
	accent.A = 255
	inkToward, inkFrom := raw.Gray786, .32
	if dark {
		inkToward, inkFrom = raw.Gray0, .20
	}
	ink := mixUntil(accent, inkToward, inkFrom, MinTextContrast, textBackgrounds(c))
	dot := mixUntil(accent, c.Text, 0, MinDotContrast, dotBackgrounds(c))
	return accentSet{Accent: accent, Ink: ink, Dot: dot}
}

// mixUntil mixes from toward to, starting at t and adding a percent at a
// time, until the mix reaches ratio over every background. toward is the
// mode's text color or beyond it, so the full mix always qualifies.
func mixUntil(from, toward ui.Color, t, ratio float64, bgs []ui.Color) ui.Color {
	for i := int(t*100 + .5); i < 100; i++ {
		c := colorx.Mix(from, toward, float64(i)/100)
		if minContrast(c, bgs) >= ratio {
			return c
		}
	}
	return toward
}
