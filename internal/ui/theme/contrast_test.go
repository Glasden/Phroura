package theme

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme/colorx"
)

// windowsAccents are accent colors Windows offers (Settings › Personalization
// › Colors), from its default blue to the light and dark ends of its grid.
var windowsAccents = []string{
	"#0078D4", // default blue
	"#FFB900", // yellow gold
	"#FF8C00", // orange
	"#E81123", // red
	"#EA005E", // rose
	"#C30052", // plum
	"#881798", // purple
	"#0099BC", // teal
	"#00B7C3", // seafoam
	"#00CC6A", // mint
	"#10893E", // green
	"#7A7574", // gray
	"#2D7D9A", // storm
	"#486860", // moss
	"#4C4A48", // dark gray
	"#FFFFFF", // a custom white
	"#000000", // a custom black
}

// variant is one resolution of the tokens the contrast rules must hold in.
type variant struct {
	name string
	tok  *Tokens
}

func variants() []variant {
	var vs []variant
	for _, dark := range []bool{true, false} {
		for _, hc := range []bool{false, true} {
			mode := map[bool]string{true: "dark", false: "light"}[dark]
			if hc {
				mode += "+hc"
			}
			p := ui.Preferences{TextScale: 1, HighContrast: hc}
			vs = append(vs, variant{mode + " kiln", Resolve(dark, p, Settings{})})
			for _, a := range windowsAccents {
				p.Accent = ui.Hex(a)
				vs = append(vs, variant{mode + " " + a, Resolve(dark, p, Settings{SystemAccent: true})})
			}
		}
	}
	return vs
}

func requireContrast(t *testing.T, v variant, what string, fg ui.Color, bgs []ui.Color, ratio float64) {
	t.Helper()
	for i, bg := range bgs {
		if got := colorx.Contrast(fg, bg); got < ratio {
			t.Errorf("%s: %s on background %d (%v): %.2f:1, want ≥ %.1f:1", v.name, what, i, bg, got, ratio)
		}
	}
}

// docs/DESIGN.md §12 level 1 ①: in both modes, with and without high
// contrast, and for every accent, each text color reads on every
// background it is drawn on.
func TestContrast(t *testing.T) {
	for _, v := range variants() {
		c := v.tok.Color
		texts := textBackgrounds(c)
		for name, fg := range map[string]ui.Color{
			"Text": c.Text, "TextSecondary": c.TextSecondary, "TextMuted": c.TextMuted,
			"AccentInk": c.AccentInk,
			"Success":   c.Success, "Warning": c.Warning, "Danger": c.Danger, "Info": c.Info,
		} {
			requireContrast(t, v, name, fg, texts, MinTextContrast)
		}

		// Selected and highlighted rows, and hovered rows of menus, use
		// only Text and TextSecondary (§5.2).
		rows := stateRowBackgrounds(c)
		requireContrast(t, v, "Text on a state row", c.Text, rows, MinTextContrast)
		requireContrast(t, v, "TextSecondary on a state row", c.TextSecondary, rows, MinTextContrast)

		// Dots and icons.
		dots := dotBackgrounds(c)
		for name, fg := range map[string]ui.Color{
			"AccentDot": c.AccentDot, "Idle": c.Idle,
			"Success": c.Success, "Warning": c.Warning, "Danger": c.Danger, "Info": c.Info,
		} {
			requireContrast(t, v, name+" dot", fg, dots, MinDotContrast)
		}

		// The commit graph's lanes: lines and dots, on a row of commits at
		// rest, hovered and chosen. None is the accent.
		for i, lane := range v.tok.Graph.Lanes {
			requireContrast(t, v, fmt.Sprintf("graph lane %d", i), lane, dots, MinDotContrast)
			if lane == c.Accent || lane == c.AccentDot || lane == c.AccentInk {
				t.Errorf("%s: graph lane %d is the accent", v.name, i)
			}
		}
		if n := len(v.tok.Graph.Lanes); n < 4 || v.tok.Graph.MaxLanes < 2 {
			t.Errorf("%s: %d lane colors for %d lanes", v.name, n, v.tok.Graph.MaxLanes)
		}

		// Text on the inverse: primary buttons in every state, tooltips,
		// badges, switches.
		b := v.tok.Button.Primary
		requireContrast(t, v, "OnInverse", c.OnInverse, []ui.Color{c.Inverse, b.Hover, b.Pressed}, MinTextContrast)

		// Danger buttons, at rest and over their own fills.
		d := v.tok.Button.Danger
		var dangerBgs []ui.Color
		for _, bg := range buttonBackgrounds(c) {
			dangerBgs = append(dangerBgs, colorx.Over(d.Hover, bg), colorx.Over(d.Pressed, bg))
		}
		requireContrast(t, v, "Danger button", d.Text, buttonBackgrounds(c), MinTextContrast)
		requireContrast(t, v, "hovered Danger button", d.HoverText, dangerBgs, MinTextContrast)
		ds := v.tok.Button.DangerSolid
		requireContrast(t, v, "solid Danger button", ds.Text, []ui.Color{ds.Background, ds.Hover, ds.Pressed}, MinTextContrast)

		// Fills made from the accent and the status colors, with the text
		// that sits on them.
		var softBgs, notifyBgs []ui.Color
		for _, bg := range []ui.Color{c.Base, c.Raised, c.Stage, c.Overlay} {
			softBgs = append(softBgs, colorx.Over(c.AccentSoft, bg))
			for _, l := range []NotifyLevel{v.tok.Notify.Info, v.tok.Notify.Success, v.tok.Notify.Warning, v.tok.Notify.Error} {
				notifyBgs = append(notifyBgs, colorx.Over(l.Background, c.Overlay))
			}
		}
		requireContrast(t, v, "Text on AccentSoft", v.tok.Chip.NewPort.Text, softBgs, MinTextContrast)
		requireContrast(t, v, "Text on a notification fill", c.Text, notifyBgs, MinTextContrast)

		// Selected text, in fields and in the terminal.
		tc := v.tok.Terminal.Colors
		requireContrast(t, v, "Text on Selection", c.Text,
			[]ui.Color{colorx.Over(c.Selection, c.Raised), colorx.Over(c.Selection, c.Stage)}, MinTextContrast)
		requireContrast(t, v, "terminal foreground on Selection", tc.Foreground,
			[]ui.Color{colorx.Over(tc.Selection, tc.Background)}, MinTextContrast)

		// A change's lines in the Chat, tinted on Raised (ADR-0026).
		ch := v.tok.Chat
		requireContrast(t, v, "Chat AddedText", ch.AddedText, []ui.Color{colorx.Over(ch.Added, c.Raised)}, MinTextContrast)
		requireContrast(t, v, "Chat RemovedText", ch.RemovedText, []ui.Color{colorx.Over(ch.Removed, c.Raised)}, MinTextContrast)
	}
}

// §5.4: on Stage every color of the terminal table is at least 5:1; the
// dim text agents print in must stay readable.
func TestTerminalContrast(t *testing.T) {
	for _, dark := range []bool{true, false} {
		tc := tokensOf(dark).Terminal.Colors
		for name, fg := range map[string]ui.Color{
			"foreground": tc.Foreground, "brightBlack": tc.BrightBlack,
			"red": tc.Red, "green": tc.Green, "yellow": tc.Yellow,
			"blue": tc.Blue, "magenta": tc.Magenta, "cyan": tc.Cyan,
		} {
			if got := colorx.Contrast(fg, tc.Background); got < 5 {
				t.Errorf("dark=%v terminal %s on Stage: %.2f:1, want ≥ 5:1", dark, name, got)
			}
		}
	}
}

// §5.2: the ink and dot methods reproduce kiln red's ink exactly, and
// the derived forms of any accent keep the accent's hue.
func TestDeriveAccent(t *testing.T) {
	for _, dark := range []bool{true, false} {
		c := neutralColors(dark)
		got := deriveAccent(raw.Kiln366, c, dark)
		want := kiln(dark)
		eq(t, fmt.Sprintf("dark=%v kiln ink", dark), got.Ink, want.Ink)
		if dark {
			// The accent itself already reaches 3:1 as a dot.
			eq(t, "dark kiln dot", got.Dot, want.Dot)
		}
		for _, a := range windowsAccents[:11] { // the chromatic ones
			s := deriveAccent(ui.Hex(a), c, dark)
			h0 := colorx.ToLCh(ui.Hex(a)).H
			for name, d := range map[string]ui.Color{"ink": s.Ink, "dot": s.Dot} {
				if dh := hueDistance(colorx.ToLCh(d).H, h0); dh > 20 {
					t.Errorf("dark=%v %s %s %v drifts %.0f° in hue", dark, a, name, d, dh)
				}
			}
		}
	}
	// A desktop accent with an alpha of its own is used opaque.
	p := ui.Preferences{TextScale: 1, Accent: ui.RGBA(0, 120, 212, .5)}
	if a := Resolve(true, p, Settings{SystemAccent: true}).Color.Accent; a.A != 255 {
		t.Errorf("accent alpha = %d, want opaque", a.A)
	}
}

func hueDistance(a, b float64) float64 {
	d := a - b
	for d > 180 {
		d -= 360
	}
	for d < -180 {
		d += 360
	}
	if d < 0 {
		d = -d
	}
	return d
}
