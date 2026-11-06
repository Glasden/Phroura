package theme

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The tokens' values, one by one: docs/DESIGN.md gives their roles and leaves
// the values to this file. When a value changes, change here, then raw.go.

func tokensOf(dark bool) *Tokens {
	return Resolve(dark, ui.Preferences{TextScale: 1}, Settings{})
}

func eq(t *testing.T, name string, got, want ui.Color) {
	t.Helper()
	if got != want {
		t.Errorf("%s = rgba(%d,%d,%d,%d), want rgba(%d,%d,%d,%d)", name,
			got.R, got.G, got.B, got.A, want.R, want.G, want.B, want.A)
	}
}

// §5.1
func TestSemanticColors(t *testing.T) {
	h, rgba := ui.Hex, ui.RGBA
	type pair struct{ dark, light ui.Color }
	acc := h("#D3654C")
	table := map[string]pair{
		"Base":          {h("#151413"), h("#E5E2D9")},
		"Raised":        {h("#1F1E1D"), h("#F3F2EC")},
		"Stage":         {h("#262624"), h("#FBFAF7")},
		"Overlay":       {h("#31312F"), h("#FFFFFF")},
		"StateHover":    {rgba(245, 244, 239, .055), rgba(26, 25, 24, .045)},
		"StateActive":   {rgba(245, 244, 239, .085), rgba(26, 25, 24, .075)},
		"Hairline":      {rgba(222, 220, 209, .09), rgba(31, 30, 29, .09)},
		"Border":        {rgba(222, 220, 209, .16), rgba(31, 30, 29, .16)},
		"Text":          {h("#F5F4EF"), h("#1A1918")},
		"TextSecondary": {h("#C2C0B6"), h("#3D3D3A")},
		"TextMuted":     {h("#9C9A92"), h("#5C5B56")},
		"Inverse":       {h("#F5F4EF"), h("#1A1918")},
		"OnInverse":     {h("#1A1918"), h("#FAF9F5")},
		"Accent":        {acc, acc},
		"AccentInk":     {h("#DF8570"), h("#914B3B")},
		"AccentDot":     {acc, h("#BA5943")},
		"AccentSoft":    {acc.Alpha(.18), acc.Alpha(.15)},
		"Success":       {h("#86B96E"), h("#366B23")},
		"Warning":       {h("#E3B860"), h("#7D5904")},
		"Danger":        {h("#E8806B"), h("#A73B27")},
		"Info":          {h("#86B0DD"), h("#2B60A3")},
		"Idle":          {h("#82817A"), h("#787770")},
		"Selection":     {acc.Alpha(.28), acc.Alpha(.22)},
		"FocusRing":     {h("#F5F4EF").Alpha(.60), h("#1A1918").Alpha(.55)},
		"Scrollbar":     {h("#F5F4EF").Alpha(.22), h("#1A1918").Alpha(.22)},
		"Scrim":         {rgba(10, 9, 8, .42), rgba(40, 36, 30, .16)},
	}
	for _, dark := range []bool{true, false} {
		c := tokensOf(dark).Color
		got := map[string]ui.Color{
			"Base": c.Base, "Raised": c.Raised, "Stage": c.Stage, "Overlay": c.Overlay,
			"StateHover": c.StateHover, "StateActive": c.StateActive, "Hairline": c.Hairline, "Border": c.Border,
			"Text": c.Text, "TextSecondary": c.TextSecondary, "TextMuted": c.TextMuted,
			"Inverse": c.Inverse, "OnInverse": c.OnInverse,
			"Accent": c.Accent, "AccentInk": c.AccentInk, "AccentDot": c.AccentDot, "AccentSoft": c.AccentSoft,
			"Success": c.Success, "Warning": c.Warning, "Danger": c.Danger, "Info": c.Info, "Idle": c.Idle,
			"Selection": c.Selection, "FocusRing": c.FocusRing, "Scrollbar": c.Scrollbar, "Scrim": c.Scrim,
		}
		if len(got) != len(table) {
			t.Fatalf("checked %d tokens, table has %d", len(got), len(table))
		}
		for name, p := range table {
			want := p.light
			mode := "light"
			if dark {
				want, mode = p.dark, "dark"
			}
			eq(t, mode+" "+name, got[name], want)
		}
	}
}

// §5.4
func TestTerminalColors(t *testing.T) {
	h := ui.Hex
	for _, tc := range []struct {
		dark                                                         bool
		bg, fg, dim, red, green, yellow, blue, magenta, cyan, cursor string
	}{
		{true, "#262624", "#E8E6DE", "#9C9A92", "#E27A64", "#93C47D", "#E3B860", "#86B0DD", "#C79FDC", "#74C5B4", "#F5F4EF"},
		{false, "#FBFAF7", "#2A2926", "#5C5B56", "#A73B27", "#366B23", "#7D5904", "#2B60A3", "#87479A", "#1D7568", "#1A1918"},
	} {
		tok := tokensOf(tc.dark)
		c := tok.Terminal.Colors
		eq(t, "background", c.Background, h(tc.bg))
		eq(t, "foreground", c.Foreground, h(tc.fg))
		eq(t, "cursor", c.Cursor, h(tc.cursor))
		eq(t, "selection", c.Selection, tok.Color.Selection)
		eq(t, "brightBlack", c.BrightBlack, h(tc.dim))
		eq(t, "red", c.Red, h(tc.red))
		eq(t, "green", c.Green, h(tc.green))
		eq(t, "yellow", c.Yellow, h(tc.yellow))
		eq(t, "blue", c.Blue, h(tc.blue))
		eq(t, "magenta", c.Magenta, h(tc.magenta))
		eq(t, "cyan", c.Cyan, h(tc.cyan))

		th := tok.Terminal.Theme
		eq(t, "theme background", th.Background, h(tc.bg))
		eq(t, "theme foreground", th.Foreground, h(tc.fg))
		eq(t, "theme cursor", th.Cursor, h(tc.cursor))
		for i, want := range map[int]string{1: tc.red, 2: tc.green, 3: tc.yellow, 4: tc.blue, 5: tc.magenta, 6: tc.cyan, 8: tc.dim} {
			eq(t, "theme palette", th.Palette[i], h(want))
		}
	}
	// The colors the table leaves out keep the built-in palette's.
	base := basePalettes()
	for i, dark := range []bool{false, true} {
		th := tokensOf(dark).Terminal.Theme
		for _, j := range []int{0, 7, 9, 10, 11, 12, 13, 14, 15} {
			eq(t, "kept palette color", th.Palette[j], base[i].Palette[j])
		}
	}
}

// §5.4: the diff body's changes are the terminal's green and red; the
// status letters are the status colors.
func TestDiffColors(t *testing.T) {
	for _, dark := range []bool{true, false} {
		tok := tokensOf(dark)
		eq(t, "added", tok.Code.DiffTheme.Added, tok.Terminal.Colors.Green)
		eq(t, "removed", tok.Code.DiffTheme.Deleted, tok.Terminal.Colors.Red)
		eq(t, "M", tok.Diff.Modified, tok.Color.Warning)
		eq(t, "A", tok.Diff.Addition, tok.Color.Success)
		eq(t, "D", tok.Diff.Deletion, tok.Color.Danger)
		eq(t, "R", tok.Diff.Renamed, tok.Color.Info)
		eq(t, "?", tok.Diff.Untracked, tok.Color.TextMuted)
	}
}

// §7.2
func TestElevations(t *testing.T) {
	rgba := ui.RGBA
	type shadow struct {
		y, blur float32
		c       ui.Color
	}
	type level struct {
		outline ui.Color
		top     bool
		shadows []shadow
	}
	check := func(name string, got Elevation, want level) {
		t.Helper()
		eq(t, name+" outline", got.Outline, want.outline)
		if got.TopOnly != want.top {
			t.Errorf("%s TopOnly = %v", name, got.TopOnly)
		}
		if len(got.Shadows) != len(want.shadows) {
			t.Fatalf("%s has %d shadows, want %d", name, len(got.Shadows), len(want.shadows))
		}
		for i, s := range want.shadows {
			g := got.Shadows[i]
			if g.X != 0 || g.Spread != 0 || g.Y != s.y || g.Blur != s.blur {
				t.Errorf("%s shadow %d = %+v, want 0 %v %v", name, i, g, s.y, s.blur)
			}
			eq(t, name+" shadow color", g.Color, s.c)
		}
	}
	d := tokensOf(true).Elevation
	check("dark Island", d.Island, level{rgba(222, 220, 209, .07), false, []shadow{{8, 24, rgba(0, 0, 0, .35)}}})
	check("dark IslandFocus", d.IslandFocus, level{rgba(222, 220, 209, .20), false, []shadow{{10, 30, rgba(0, 0, 0, .45)}}})
	check("dark Drawer", d.Drawer, level{rgba(222, 220, 209, .10), true, []shadow{{-12, 32, rgba(0, 0, 0, .40)}}})
	check("dark Pop", d.Pop, level{rgba(222, 220, 209, .12), false, []shadow{{16, 40, rgba(0, 0, 0, .45)}, {2, 8, rgba(0, 0, 0, .3)}}})
	l := tokensOf(false).Elevation
	check("light Island", l.Island, level{rgba(31, 30, 29, .07), false, []shadow{{6, 20, rgba(60, 50, 30, .08)}}})
	check("light IslandFocus", l.IslandFocus, level{rgba(31, 30, 29, .16), false, []shadow{{10, 28, rgba(60, 50, 30, .13)}}})
	check("light Drawer", l.Drawer, level{rgba(31, 30, 29, .08), true, []shadow{{-10, 28, rgba(60, 50, 30, .12)}}})
	check("light Pop", l.Pop, level{rgba(31, 30, 29, .08), false, []shadow{{16, 40, rgba(60, 50, 30, .14)}, {2, 8, rgba(60, 50, 30, .08)}}})
}

// §6.3 at the default size.
func TestTypeScale(t *testing.T) {
	ty := tokensOf(true).Type
	for _, tc := range []struct {
		name   string
		got    TextStyle
		size   float32
		weight int
	}{
		{"Caption", ty.Caption, 11, 400},
		{"Small", ty.Small, 12, 400},
		{"Label", ty.Label, 12.5, 500},
		{"Body", ty.Body, 13, 400},
		{"BodyStrong", ty.BodyStrong, 13, 500},
		{"Title", ty.Title, 14, 600},
		{"Heading", ty.Heading, 16, 600},
		{"Display", ty.Display, 20, 600},
	} {
		if tc.got.Size != tc.size || tc.got.Weight != tc.weight {
			t.Errorf("%s = %+v, want size %v weight %v", tc.name, tc.got, tc.size, tc.weight)
		}
	}
	if ty.LineHeight != 1.45 {
		t.Errorf("LineHeight = %v", ty.LineHeight)
	}
}

// §7.1, §7.3
func TestMetrics(t *testing.T) {
	tok := tokensOf(true)
	if r := tok.Radius; r != (Radii{4, 6, 8, 12, 14, 999}) {
		t.Errorf("Radius = %+v", r)
	}
	if h := tok.Height; h != (Heights{Chip: 19, Compact: 24, Control: 28, Field: 32, Entry: 30, MenuRow: 34, TabBar: 40, Row: 44}) {
		t.Errorf("Height = %+v", h)
	}
	m := tok.Motion
	for name, got := range map[string]int64{
		"Fast": m.Fast.Duration.Milliseconds(), "Base": m.Base.Duration.Milliseconds(),
		"Slow": m.Slow.Duration.Milliseconds(), "Drawer": m.Drawer.Duration.Milliseconds(),
	} {
		want := map[string]int64{"Fast": 120, "Base": 200, "Slow": 280, "Drawer": 240}[name]
		if got != want {
			t.Errorf("Motion.%s = %d ms, want %d", name, got, want)
		}
	}
	// Overlays fade and scale, and leave as they enter (§7.3).
	pop := m.Pop()
	if pop.Duration != m.Base.Duration || pop.Ease == nil || pop.Enter == nil || pop.Exit != pop.Enter ||
		*pop.Enter != (ui.Motion{Scale: .97}) {
		t.Errorf("Pop transition = %+v, enter %+v", pop, pop.Enter)
	}
	fade := m.Fade()
	if fade.Duration != m.Slow.Duration || fade.Ease == nil || fade.Enter == nil || fade.Exit != fade.Enter ||
		*fade.Enter != (ui.Motion{}) {
		t.Errorf("Fade transition = %+v, enter %+v", fade, fade.Enter)
	}
	// mygo's focus ring: 2 DIPs wide, 1 away, so 3 outside the element.
	if f := tok.Focus; f != (Focus{Width: 2, Offset: 1}) || f.Room() != 3 {
		t.Errorf("Focus = %+v, room %v", f, f.Room())
	}
	if k := tok.Kbd; k.Text != tok.Color.TextSecondary {
		t.Errorf("Kbd text = %v, want TextSecondary %v", k.Text, tok.Color.TextSecondary)
	}
	// Standard is CubicBezier(.4, 0, .2, 1): slow start, fast middle.
	if v := m.Fast.Ease(.5); v < .7 || v > .85 {
		t.Errorf("Standard(.5) = %v", v)
	}
	if v := m.Drawer.Ease(.2); v < .7 {
		t.Errorf("ExpoOut(.2) = %v, want a fast start", v)
	}
	tr := m.Colors()
	if !tr.Colors || tr.Duration != m.Fast.Duration || tr.Ease == nil {
		t.Errorf("Colors transition = %+v", tr)
	}
	if Space(3) != 12 {
		t.Errorf("Space(3) = %v", Space(3))
	}
}

// §9.1
func TestButtons(t *testing.T) {
	for _, dark := range []bool{true, false} {
		tok := tokensOf(dark)
		c, b := tok.Color, tok.Button
		eq(t, "primary", b.Primary.Background, c.Inverse)
		eq(t, "primary text", b.Primary.Text, c.OnInverse)
		eq(t, "secondary border", b.Secondary.Border, c.Border)
		eq(t, "secondary hover", b.Secondary.Hover, c.StateHover)
		eq(t, "ghost text", b.Ghost.Text, c.TextSecondary)
		eq(t, "ghost hover text", b.Ghost.HoverText, c.Text)
		eq(t, "danger hover", b.Danger.Hover, c.Danger.Alpha(.12))
		eq(t, "danger pressed", b.Danger.Pressed, c.Danger.Alpha(.18))
		eq(t, "solid danger", b.DangerSolid.Background, c.Danger)
		eq(t, "solid danger text", b.DangerSolid.Text, c.OnInverse)
		// Hover and pressed move the inverse toward the window color.
		if !(between(b.Primary.Hover, c.Inverse, c.Base) && between(b.Primary.Pressed, b.Primary.Hover, c.Base)) {
			t.Errorf("primary hover %v / pressed %v do not step from %v toward %v",
				b.Primary.Hover, b.Primary.Pressed, c.Inverse, c.Base)
		}
		if tok.Opacity.Disabled != .5 || tok.Motion.PressScale != .97 {
			t.Errorf("disabled opacity %v, press scale %v", tok.Opacity.Disabled, tok.Motion.PressScale)
		}
	}
}

// between reports whether m's green channel lies strictly between a's and b's.
func between(m, a, b ui.Color) bool {
	lo, hi := min(a.G, b.G), max(a.G, b.G)
	return m.G > lo && m.G < hi
}
