package widget

import (
	"math"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// SliderStop is one stop of a LevelSlider.
type SliderStop struct {
	// Label says the stop, as the slider's value to assistive technology.
	Label string
	// Top marks a top level, whose knob carries the flame (ADR-0113).
	Top bool
}

type levelKnobKey struct{}

// levelState is a LevelSlider's choice the frame before, -1 for none: a knob
// that comes from none shows at its stop rather than slide in from the start.
type levelState struct{ was int }

// LevelSlider builds the level slider (docs/DESIGN.md §9, ADR-0113) choosing
// *selected among stops, and returns it; Changed reports a new choice. It is a
// capsule track with a dot at each stop, the stretch up to the chosen stop filled
// to a knob on it, which slides between stops (Motion.Base). *selected is -1 for
// none: no knob and no fill, and a press or a key picks one. A press anywhere on
// the track takes the nearest stop, a drag snaps from stop to stop, and the arrows,
// Home and End move along them. It grows to the width it is given. Name it with
// Label. It reads the option Disabled, and needs two stops at least.
func LevelSlider(c *ui.Context, selected *int, stops []SliderStop, o ...Opt) ui.Element {
	t := theme.Of(c)
	s := t.LevelSlider
	cfg := collect(o)
	n := len(stops)
	value := float64(*selected)
	sl := ui.SliderBase(c, &value, 0, float64(max(n-1, 1))).Step(1).Disabled(cfg.disabled).
		Height(s.Height).Grow(1).MinWidth(s.End * float32(2*n)).PaddingX(s.End).Radius(s.Height / 2)
	cfg.faded(sl)
	if sl.Changed() {
		*selected = min(max(int(math.Round(value)), 0), n-1)
	}
	sel := *selected
	if sel >= 0 && sel < n {
		sl.Description(stops[sel].Label)
	} else {
		sel = -1
	}
	st := ui.Local(sl, levelState{}, func() levelState { return levelState{was: -1} })
	anim := ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease}
	at := float32(max(sel, 0))
	if st.was < 0 {
		sl.Jump(levelKnobKey{}, at)
	}
	knobAt := sl.AnimateTo(levelKnobKey{}, at, anim)
	st.was = sel
	top := sel >= 0 && stops[sel].Top
	flame := icons.SVG(icons.Flame)
	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, s.Track, r.H/2)
		step := float32(0)
		if n > 1 {
			step = (r.W - 2*s.End) / float32(n-1)
		}
		cy := r.Y + r.H/2
		knob := r.X + s.End + knobAt*step
		if sel >= 0 {
			// The fill's round end lies around the knob, as the track's ends do.
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: knob - r.X + r.H/2, H: r.H}, s.Fill, r.H/2)
		}
		for i := range n {
			x := r.X + s.End + float32(i)*step
			if sel >= 0 && float32(math.Abs(float64(float32(i)-knobAt))) < .5 {
				continue // under the knob
			}
			dot := s.DotOff
			if sel >= 0 && x < knob {
				dot = s.DotOn
			}
			p.Fill(ui.Rect{X: x - s.Dot/2, Y: cy - s.Dot/2, W: s.Dot, H: s.Dot}, dot, s.Dot/2)
		}
		if sel < 0 {
			return
		}
		k := s.KnobSize
		box := ui.Rect{X: knob - k/2, Y: cy - k/2, W: k, H: k}
		sh := s.KnobShadow
		p.Shadow(box, k/2, sh.X, sh.Y, sh.Blur, sh.Spread, sh.Color)
		p.Fill(box, s.Knob, k/2)
		if top && flame != nil {
			i := t.Icon.Small
			p.Icon(flame, ui.Rect{X: knob - i/2, Y: cy - i/2, W: i, H: i}, s.Cue)
		}
	})
	return sl
}

// LevelLead builds the capsule before a LevelSlider for a choice off its scale,
// Claude's "auto" (ADR-0113): filled as the slider's stretch while on. It returns
// the button; Clicked reports a click while off. It reads the option Disabled.
func LevelLead(c *ui.Context, label string, on bool, o ...Opt) ui.Element {
	t := theme.Of(c)
	s := t.LevelSlider
	cfg := collect(o)
	b := ui.ButtonBase(c).Disabled(cfg.disabled).Height(s.Height).Width(s.Lead).Shrink(0).Radius(s.Height / 2).
		Center().Label(label).Transition(t.Motion.Colors())
	cfg.faded(b)
	fg, bg := t.Color.TextSecondary, s.Track
	if on {
		fg, bg = s.Knob, s.Fill
	} else if b.Hovered() {
		fg = t.Color.Text
	}
	b.Background(bg).Children(func() {
		ui.Text(c, label).SingleLine().FontSize(t.Type.Label.Size).FontWeight(t.Type.Label.Weight).TextColor(fg)
	})
	return b
}
