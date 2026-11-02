package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
)

// Progress builds a progress bar (docs/DESIGN.md §9) width DIPs wide,
// filled to value, which it holds between 0 and 1: a Hairline track and
// an Inverse fill, both pill shaped. The bar only shows the value it is
// given; a caller that wants the fill to move smoothly passes values often.
func Progress(c *ui.Context, width float32, value float64) ui.Element {
	p := theme.Of(c).Progress
	value = min(max(value, 0), 1)
	return ui.Box(c).Width(width).Height(p.Height).Shrink(0).Radius(p.Radius).Background(p.Track).Clip().
		Children(func() {
			if fill := float32(value) * width; fill > 0 {
				// At least as wide as it is high, so that a fill just
				// begun still reads as a pill, not a sliver.
				ui.Box(c).Width(max(fill, p.Height)).Height(p.Height).Radius(p.Radius).Background(p.Fill)
			}
		})
}
