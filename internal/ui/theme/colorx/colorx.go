// Package colorx is the color arithmetic of the theme: conversions between
// sRGB and OKLab/OKLCH, mixing in OKLab, compositing, and the WCAG contrast
// ratio. mygo's Color.Mix mixes in gamma-encoded sRGB and has no contrast
// function; the theme derives its hover, pressed and accent colors here and
// checks their contrast in its tests (docs/DESIGN.md §4.2, §5.2).
//
// Colors are mygo's ui.Color: 8-bit sRGB with straight alpha. Results are
// rounded to the nearest 8-bit value and clipped to the sRGB gamut.
package colorx

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// Lab is a color in OKLab, with straight alpha between 0 and 1.
type Lab struct {
	L, A, B float64
	Alpha   float64
}

// LCh is a color in OKLCH, the polar form of OKLab: H is the hue in
// degrees, between 0 and 360.
type LCh struct {
	L, C, H float64
	Alpha   float64
}

// decode returns the linear light of an 8-bit sRGB component.
func decode(v uint8) float64 {
	c := float64(v) / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// encode returns the 8-bit sRGB component of linear light, clipped to the
// gamut.
func encode(c float64) uint8 {
	if c <= 0.0031308 {
		c *= 12.92
	} else {
		c = 1.055*math.Pow(c, 1/2.4) - 0.055
	}
	return byte8(c)
}

// byte8 rounds a component between 0 and 1 to 8 bits, clipping it.
func byte8(c float64) uint8 {
	if !(c > 0) { // also NaN
		return 0
	}
	if c >= 1 {
		return 255
	}
	return uint8(math.Floor(c*255 + 0.5))
}

func alphaOf(c ui.Color) float64 { return float64(c.A) / 255 }

// ToLab converts c to OKLab.
func ToLab(c ui.Color) Lab {
	r, g, b := decode(c.R), decode(c.G), decode(c.B)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return Lab{
		L:     0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		A:     1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		B:     0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
		Alpha: alphaOf(c),
	}
}

// Color converts the OKLab color to sRGB, clipping each linear component
// to the gamut.
func (p Lab) Color() ui.Color {
	l := p.L + 0.3963377774*p.A + 0.2158037573*p.B
	m := p.L - 0.1055613458*p.A - 0.0638541728*p.B
	s := p.L - 0.0894841775*p.A - 1.2914855480*p.B
	l, m, s = l*l*l, m*m*m, s*s*s
	r := +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	g := -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	b := -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
	return ui.Color{R: encode(r), G: encode(g), B: encode(b), A: byte8(p.Alpha)}
}

// LCh returns the OKLCH form of the color.
func (p Lab) LCh() LCh {
	h := math.Atan2(p.B, p.A) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	return LCh{L: p.L, C: math.Hypot(p.A, p.B), H: h, Alpha: p.Alpha}
}

// Lab returns the OKLab form of the color.
func (p LCh) Lab() Lab {
	h := p.H * math.Pi / 180
	return Lab{L: p.L, A: p.C * math.Cos(h), B: p.C * math.Sin(h), Alpha: p.Alpha}
}

// ToLCh converts c to OKLCH.
func ToLCh(c ui.Color) LCh { return ToLab(c).LCh() }

// Color converts the OKLCH color to sRGB, clipping to the gamut.
func (p LCh) Color() ui.Color { return p.Lab().Color() }

// Mix returns the color t of the way from a to b in OKLab, as CSS's
// color-mix(in oklab, a (1-t)*100%, b t*100%): the components are
// interpolated premultiplied by alpha, so that mixing with Transparent only
// changes the alpha. t is clamped to between 0 and 1.
func Mix(a, b ui.Color, t float64) ui.Color {
	t = math.Max(0, math.Min(t, 1))
	pa, pb := ToLab(a), ToLab(b)
	alpha := pa.Alpha*(1-t) + pb.Alpha*t
	if alpha == 0 {
		return ui.Transparent
	}
	mix := func(x, y float64) float64 {
		return (x*pa.Alpha*(1-t) + y*pb.Alpha*t) / alpha
	}
	return Lab{L: mix(pa.L, pb.L), A: mix(pa.A, pb.A), B: mix(pa.B, pb.B), Alpha: alpha}.Color()
}

// WithAlpha returns c with alpha a (between 0 and 1): what DESIGN.md writes
// as "c a%", c mixed with Transparent in OKLab.
func WithAlpha(c ui.Color, a float64) ui.Color {
	c.A = byte8(a)
	return c
}

// Over returns fg composited over bg with source-over blending in
// gamma-encoded sRGB, as the renderer blends. The result has bg's alpha;
// bg should be opaque.
func Over(fg, bg ui.Color) ui.Color {
	a := alphaOf(fg)
	blend := func(f, b uint8) uint8 {
		return byte8((float64(f)*a + float64(b)*(1-a)) / 255)
	}
	return ui.Color{R: blend(fg.R, bg.R), G: blend(fg.G, bg.G), B: blend(fg.B, bg.B), A: bg.A}
}

// Luminance returns the WCAG 2 relative luminance of c, ignoring alpha.
func Luminance(c ui.Color) float64 {
	return 0.2126*decode(c.R) + 0.7152*decode(c.G) + 0.0722*decode(c.B)
}

// Contrast returns the WCAG 2 contrast ratio of two colors, between 1 and
// 21, ignoring alpha: composite a translucent color over its background
// with Over first.
func Contrast(a, b ui.Color) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}
