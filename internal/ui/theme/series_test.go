package theme

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme/colorx"
)

// The floors of DESIGN §5.6, in OKLab ΔE × 100.
const (
	minSeriesDelta       = 15 // neighbours, normal vision
	minSeriesCVDDelta    = 8  // neighbours, red- and green-weak simulation
	minSeriesKilnDelta   = 10 // any series and kiln red
	minSeriesStatusDelta = 6  // any series and a status color
)

// Machado, Oliveira & Fernandes (2009), severity 1, on linear RGB.
var cvdMatrices = map[string][3][3]float64{
	"protan": {{0.152286, 1.052583, -0.204868}, {0.114503, 0.786281, 0.099216}, {-0.003882, -0.048116, 1.051998}},
	"deutan": {{0.367322, 0.860646, -0.227968}, {0.280085, 0.672501, 0.047413}, {-0.011820, 0.042940, 0.968881}},
}

func simulateCVD(c ui.Color, m [3][3]float64) ui.Color {
	toLinear := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	toSRGB := func(l float64) uint8 {
		l = math.Max(0, math.Min(1, l))
		if l <= 0.0031308 {
			l *= 12.92
		} else {
			l = 1.055*math.Pow(l, 1/2.4) - 0.055
		}
		return uint8(math.Round(l * 255))
	}
	in := [3]float64{toLinear(c.R), toLinear(c.G), toLinear(c.B)}
	var out [3]uint8
	for i, row := range m {
		out[i] = toSRGB(row[0]*in[0] + row[1]*in[1] + row[2]*in[2])
	}
	return ui.Color{R: out[0], G: out[1], B: out[2], A: 255}
}

func seriesDelta(a, b ui.Color) float64 {
	la, lb := colorx.ToLab(a), colorx.ToLab(b)
	return 100 * math.Sqrt((la.L-lb.L)*(la.L-lb.L)+(la.A-lb.A)*(la.A-lb.A)+(la.B-lb.B)*(la.B-lb.B))
}

// DESIGN §5.6: in both modes, with and without high contrast and for every
// accent, each categorical color reads on the islands it is drawn on, is not
// the accent, and stays apart from its neighbours (the first three from one
// another) for normal and colour-weak eyes, from kiln red and from the
// status colors.
func TestSeries(t *testing.T) {
	for _, v := range variants() {
		c, s := v.tok.Color, v.tok.Series
		for i, fg := range s {
			requireContrast(t, v, fmt.Sprintf("series %d", i), fg, []ui.Color{c.Stage, c.Raised}, MinDotContrast)
			if fg == c.Accent || fg == c.AccentDot || fg == c.AccentInk {
				t.Errorf("%s: series %d is the accent", v.name, i)
			}
			for name, status := range map[string]ui.Color{"Success": c.Success, "Warning": c.Warning, "Danger": c.Danger, "Info": c.Info} {
				if d := seriesDelta(fg, status); d < minSeriesStatusDelta {
					t.Errorf("%s: series %d and %s ΔE %.1f, want ≥ %d", v.name, i, name, d, minSeriesStatusDelta)
				}
			}
			if v.name == "dark kiln" || v.name == "light kiln" {
				if d := seriesDelta(fg, c.Accent); d < minSeriesKilnDelta {
					t.Errorf("%s: series %d and kiln red ΔE %.1f, want ≥ %d", v.name, i, d, minSeriesKilnDelta)
				}
			}
		}
		var pairs [][2]int
		for i := 1; i < len(s); i++ {
			pairs = append(pairs, [2]int{i - 1, i})
		}
		pairs = append(pairs, [2]int{0, 2})
		for _, p := range pairs {
			a, b := s[p[0]], s[p[1]]
			if d := seriesDelta(a, b); d < minSeriesDelta {
				t.Errorf("%s: series %d and %d ΔE %.1f, want ≥ %d", v.name, p[0], p[1], d, minSeriesDelta)
			}
			for name, m := range cvdMatrices {
				if d := seriesDelta(simulateCVD(a, m), simulateCVD(b, m)); d < minSeriesCVDDelta {
					t.Errorf("%s: series %d and %d under %s ΔE %.1f, want ≥ %d", v.name, p[0], p[1], name, d, minSeriesCVDDelta)
				}
			}
		}
	}
}
