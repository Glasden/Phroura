package colorx

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// The ratios docs/DESIGN.md §5.2 quotes, rounded to two places there.
func TestContrastMatchesDesign(t *testing.T) {
	h := ui.Hex
	lightBase := h("#E5E2D9")
	for _, tc := range []struct {
		name   string
		fg, bg ui.Color
		want   float64
	}{
		{"light Success on Base", h("#3B7129"), lightBase, 4.53},
		{"light Warning on Base", h("#835E0F"), lightBase, 4.54},
		{"light Danger on Base", h("#AD402C"), lightBase, 4.57},
		{"dark TextMuted on Overlay", h("#9C9A92"), h("#31312F"), 4.63},
		{"dark Accent on Stage", h("#D3654C"), h("#262624"), 4.14},
		{"light Danger on Base+StateActive", h("#AD402C"), Over(ui.RGBA(26, 25, 24, .075), lightBase), 3.96},
		{"black on white", h("#000000"), h("#FFFFFF"), 21},
		{"same", h("#777777"), h("#777777"), 1},
	} {
		if got := Contrast(tc.fg, tc.bg); !near(got, tc.want, .005) {
			t.Errorf("%s: contrast %.3f, want %.2f", tc.name, got, tc.want)
		}
		if a, b := Contrast(tc.fg, tc.bg), Contrast(tc.bg, tc.fg); a != b {
			t.Errorf("%s: contrast not symmetric: %v, %v", tc.name, a, b)
		}
	}
}

// §5.2: the accent ink is the accent mixed in OKLab with white at 20%
// (dark) or with #1A1918 at 32% (light); §5.1 lists the results.
func TestMixMatchesDesign(t *testing.T) {
	h := ui.Hex
	acc := h("#D3654C")
	if got := Mix(acc, h("#FFFFFF"), .20); got != h("#DF8570") {
		t.Errorf("dark ink = %v, want #DF8570", got)
	}
	if got := Mix(acc, h("#1A1918"), .32); got != h("#934C3C") {
		t.Errorf("light ink = %v, want #934C3C", got)
	}
}

func TestMixEnds(t *testing.T) {
	a, b := ui.Hex("#D3654C"), ui.Hex("#2D62A6")
	if got := Mix(a, b, 0); got != a {
		t.Errorf("Mix(a, b, 0) = %v, want a", got)
	}
	if got := Mix(a, b, 1); got != b {
		t.Errorf("Mix(a, b, 1) = %v, want b", got)
	}
	if got := Mix(a, b, -1); got != a {
		t.Errorf("Mix clamps t below 0: %v", got)
	}
	if got := Mix(a, b, 2); got != b {
		t.Errorf("Mix clamps t above 1: %v", got)
	}
}

// Mixing with Transparent only changes the alpha (premultiplied
// interpolation, as CSS color-mix does): "Accent 18%".
func TestMixWithTransparent(t *testing.T) {
	acc := ui.Hex("#D3654C")
	got := Mix(acc, ui.Transparent, .82)
	want := WithAlpha(acc, .18)
	if got != want {
		t.Errorf("Mix(accent, transparent, .82) = %+v, want %+v", got, want)
	}
	if got := Mix(ui.Transparent, ui.Transparent, .5); got != ui.Transparent {
		t.Errorf("Mix of transparents = %+v", got)
	}
}

func TestRoundTrip(t *testing.T) {
	for r := 0; r < 256; r += 15 {
		for g := 0; g < 256; g += 15 {
			for b := 0; b < 256; b += 15 {
				c := ui.RGB(uint8(r), uint8(g), uint8(b))
				if got := ToLab(c).Color(); got != c {
					t.Fatalf("OKLab round trip of %v = %v", c, got)
				}
				if got := ToLCh(c).Color(); got != c {
					t.Fatalf("OKLCH round trip of %v = %v", c, got)
				}
			}
		}
	}
}

func TestOklabReference(t *testing.T) {
	// Björn Ottosson's reference: white is L 1, a 0, b 0.
	w := ToLab(ui.Hex("#FFFFFF"))
	if !near(w.L, 1, 1e-4) || !near(w.A, 0, 1e-4) || !near(w.B, 0, 1e-4) {
		t.Errorf("white = %+v", w)
	}
	// sRGB red is about L .628, C .258, h 29.2.
	r := ToLCh(ui.Hex("#FF0000"))
	if !near(r.L, .628, .001) || !near(r.C, .258, .001) || !near(r.H, 29.23, .05) {
		t.Errorf("red = %+v", r)
	}
}

func TestOver(t *testing.T) {
	bg := ui.Hex("#E5E2D9")
	if got := Over(ui.Transparent, bg); got != bg {
		t.Errorf("transparent over bg = %v", got)
	}
	fg := ui.Hex("#1A1918")
	if got := Over(fg, bg); got != fg {
		t.Errorf("opaque over bg = %v", got)
	}
	// Half black over white is mid gray in gamma-encoded sRGB, as the
	// renderer blends.
	if got := Over(ui.RGBA(0, 0, 0, .5), ui.Hex("#FFFFFF")); got != ui.RGB(127, 127, 127) && got != ui.RGB(128, 128, 128) {
		t.Errorf("half black over white = %v", got)
	}
}

func TestWithAlpha(t *testing.T) {
	c := ui.Hex("#F5F4EF")
	if got := WithAlpha(c, .055); got != ui.RGBA(245, 244, 239, .055) {
		t.Errorf("WithAlpha = %+v, want rgba(245,244,239,.055)", got)
	}
}
