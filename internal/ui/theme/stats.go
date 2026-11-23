package theme

import (
	"math"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme/colorx"
)

// Stats is how a session's data tab reads (ADR-0101, DESIGN §9.11.10). Its
// series are told apart by grey and texture alone, never by hue: the status
// colors keep to states, and kiln red to what needs the user (§5.3).
type Stats struct {
	// Ink1 to Ink4 are Text at four strengths, the darker the dearer each
	// token: cache reads, cache writes, uncached input, output. The context's
	// categories take them too.
	Ink1, Ink2, Ink3, Ink4 ui.Color
	// Track is what an empty bar or the ring lies on, Free the window's free
	// part. All of them are opaque on Raised, the islands' ground: a stroked
	// arc's segments overlap, and translucent ones would show the seams.
	Track, Free ui.Color
	// Ring is the context ring's square, RingWidth its band, RingGap the room
	// between two categories along it, RingTick how far the threshold's tick
	// reaches past the band each way, and RingNear how wide the Warning line
	// from the used end to the threshold is.
	Ring, RingWidth, RingGap, RingTick, RingNear float32
	// Hero is a detail page's first number, 2.3 times the interface size.
	Hero TextStyle
	// Bar is how tall a proportion bar is, BarGap the room between its parts
	// and BarRadius its corners; Swatch is a legend's square.
	Bar, BarGap, BarRadius, Swatch float32
	// Stripe is how wide the lines that mark waiting for the first token are,
	// StripePitch how far apart.
	Stripe, StripePitch float32
	// Row is how tall a request's row is; Section the room between the
	// overview's sections.
	Row, Section float32
}

func stats(t *Tokens) Stats {
	c := t.Color
	px := func(v float32) float32 { return v * t.Scale }
	alpha := [4]float64{.15, .34, .56, .86}
	if !t.Dark {
		alpha = [4]float64{.12, .30, .52, .82}
	}
	on := func(fg ui.Color) ui.Color { return colorx.Over(fg, c.Raised) }
	ink := func(i int) ui.Color { return on(colorx.WithAlpha(c.Text, alpha[i])) }
	hero := float32(math.Round(float64(t.Type.Body.Size)*2.3*2) / 2)
	return Stats{
		Ink1: ink(0), Ink2: ink(1), Ink3: ink(2), Ink4: ink(3),
		Track: on(c.Hairline), Free: on(c.Border),
		Ring: px(156), RingWidth: px(14), RingGap: px(1.5), RingTick: px(3), RingNear: px(4),
		Hero: TextStyle{Size: hero, Weight: Semibold},
		Bar:  px(10), BarGap: px(2), BarRadius: px(3), Swatch: px(8),
		Stripe: px(1.5), StripePitch: px(4),
		Row: px(30), Section: t.Space(5),
	}
}
