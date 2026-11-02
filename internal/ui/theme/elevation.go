package theme

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme/colorx"
)

// Shadow is one box shadow, as CSS's box-shadow: offset X and Y, Blur and
// Spread in DIPs.
type Shadow struct {
	X, Y, Blur, Spread float32
	Color              ui.Color
}

// Elevation is one level of depth: a one-DIP outline and its shadows
// (docs/DESIGN.md §7.2). The outline is the level's own color, not Border.
type Elevation struct {
	Outline ui.Color
	// TopOnly draws the outline on the top edge only (the drawer).
	TopOnly bool
	Shadows []Shadow
}

// Apply draws the elevation on el and returns el.
func (e Elevation) Apply(el ui.Element) ui.Element {
	if e.TopOnly {
		el = el.BorderWidth(1, 0, 0, 0).BorderColor(e.Outline)
	} else {
		el = el.Border(1, e.Outline)
	}
	for _, s := range e.Shadows {
		el = el.Shadow(s.X, s.Y, s.Blur, s.Spread, s.Color)
	}
	return el
}

// Elevations are the levels of §7.2. Layers over a web view use no
// backdrop blur: an opaque Overlay with a shadow.
type Elevations struct {
	Island      Elevation // the right island
	IslandFocus Elevation // the island with the focus, usually the terminal
	Drawer      Elevation // the activity drawer
	Pop         Elevation // popovers, toasts, the command palette, floating cards
}

func elevations(dark bool) Elevations {
	a := colorx.WithAlpha
	sh := func(y, blur float32, c ui.Color) Shadow { return Shadow{Y: y, Blur: blur, Color: c} }
	if dark {
		tint, shade := raw.Gray107, raw.Black
		return Elevations{
			Island:      Elevation{Outline: a(tint, .07), Shadows: []Shadow{sh(8, 24, a(shade, .35))}},
			IslandFocus: Elevation{Outline: a(tint, .20), Shadows: []Shadow{sh(10, 30, a(shade, .45))}},
			Drawer:      Elevation{Outline: a(tint, .10), TopOnly: true, Shadows: []Shadow{sh(-12, 32, a(shade, .40))}},
			Pop:         Elevation{Outline: a(tint, .12), Shadows: []Shadow{sh(16, 40, a(shade, .45)), sh(2, 8, a(shade, .30))}},
		}
	}
	tint, shade := raw.Gray764, raw.Umber678
	return Elevations{
		Island:      Elevation{Outline: a(tint, .07), Shadows: []Shadow{sh(6, 20, a(shade, .08))}},
		IslandFocus: Elevation{Outline: a(tint, .16), Shadows: []Shadow{sh(10, 28, a(shade, .13))}},
		Drawer:      Elevation{Outline: a(tint, .08), TopOnly: true, Shadows: []Shadow{sh(-10, 28, a(shade, .12))}},
		Pop:         Elevation{Outline: a(tint, .08), Shadows: []Shadow{sh(16, 40, a(shade, .14)), sh(2, 8, a(shade, .08))}},
	}
}
