package widget

import (
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
)

// spinnerArc is how much of the circle the moving arc covers.
const spinnerArc = .28

// Spinner builds a spinner (docs/DESIGN.md §9, §7.3 level 1): a faint ring
// size across in color with an arc going round it once a Motion.Spin,
// from since, or from any moment when since is zero. It is drawn in a Draw callback at Motion.AmbientFPS, so that
// only its area repaints; it stands still where motion is reduced (§7.4)
// and when still is set, as for a session of a connection being restored.
// While the window is minimized it asks for no frames (Motion.Paused).
func Spinner(c *ui.Context, size float32, color ui.Color, since time.Time, still bool) ui.Element {
	t := theme.Of(c)
	moving := !still && !t.Motion.Reduced
	paused := t.Motion.Paused
	period, fps := t.Motion.Spin, float32(t.Motion.AmbientFPS)
	const width = 1.5
	return ui.Box(c).Size(size, size).Shrink(0).DrawOver(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		rad := min(r.W, r.H)/2 - width/2
		p.StrokePath((&ui.Path{}).Circle(cx, cy, rad), width, color.Alpha(.25))
		// The circle starts on the right and goes clockwise; still, the arc
		// comes down from the top.
		from := float32(.75)
		if moving {
			from = cycle(p.Now(), since, period)
		}
		to := from + spinnerArc
		arc := func(a, b float32) {
			p.StrokePath((&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(a, b), width, color)
		}
		arc(from, min(to, 1))
		if to > 1 {
			arc(0, to-1)
		}
		if moving && !paused {
			p.AnimationFrameRate(fps)
		}
	})
}
