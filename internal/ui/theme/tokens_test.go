package theme

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestResolveCaches(t *testing.T) {
	p := ui.Preferences{TextScale: 1}
	a := Resolve(true, p, Settings{})
	if b := Resolve(true, p, Settings{}); a != b {
		t.Fatal("equal arguments resolved to different tokens")
	}
	if a.Terminal.Theme != Resolve(true, p, Settings{}).Terminal.Theme {
		t.Fatal("terminal theme pointer changed between resolutions")
	}
	// Defaults spelled out are the same key as the zero value.
	if b := Resolve(true, p, Settings{UIFontSize: DefaultUIFontSize}); a != b {
		t.Error("UIFontSize 13 and 0 resolved differently")
	}
	// A desktop accent is ignored unless the setting asks for it.
	if b := Resolve(true, ui.Preferences{TextScale: 1, Accent: ui.Hex("#0078D4")}, Settings{}); a != b {
		t.Error("desktop accent changed the tokens without SystemAccent")
	}
	// TextScale 0 (unknown) is 1.
	if b := Resolve(true, ui.Preferences{}, Settings{}); a != b {
		t.Error("TextScale 0 resolved differently from 1")
	}
	for name, other := range map[string]*Tokens{
		"light":         Resolve(false, p, Settings{}),
		"high contrast": Resolve(true, ui.Preferences{TextScale: 1, HighContrast: true}, Settings{}),
		"reduced":       Resolve(true, ui.Preferences{TextScale: 1, ReduceMotion: true}, Settings{}),
		"font size":     Resolve(true, p, Settings{UIFontSize: 15}),
		"ui font":       Resolve(true, p, Settings{UIFont: "Segoe UI Variable"}),
		"mono font":     Resolve(true, p, Settings{MonoFont: "Cascadia Code"}),
		"accent":        Resolve(true, ui.Preferences{TextScale: 1, Accent: ui.Hex("#0078D4")}, Settings{SystemAccent: true}),
	} {
		if other == a {
			t.Errorf("%s resolved to the default tokens", name)
		}
	}
}

func TestResolveEvicts(t *testing.T) {
	p := ui.Preferences{TextScale: 1}
	first := Resolve(true, p, Settings{UIFont: "evict-0"})
	for i := 1; i <= cacheSize; i++ {
		Resolve(true, p, Settings{UIFont: "evict-" + string(rune('a'+i))})
	}
	cache.Lock()
	n, r := len(cache.entries), len(cache.registry)
	_, registered := cache.registry[&first.UI]
	cache.Unlock()
	if n > cacheSize || r != n {
		t.Errorf("cache holds %d entries and %d registrations, want ≤ %d and equal", n, r, cacheSize)
	}
	if registered {
		t.Error("evicted tokens are still registered")
	}
	// Recently used tokens survive.
	keep := Resolve(true, p, Settings{})
	for i := 0; i < cacheSize-1; i++ {
		Resolve(true, p, Settings{UIFont: "fill-" + string(rune('a'+i))})
		Resolve(true, p, Settings{}) // touch
	}
	if Resolve(true, p, Settings{}) != keep {
		t.Error("recently used tokens were evicted")
	}
}

func TestUITheme(t *testing.T) {
	tok := Resolve(true, ui.Preferences{TextScale: 1.25}, Settings{UIFontSize: 14})
	u, c := tok.UI, tok.Color
	if !u.Dark {
		t.Error("Dark not set: the terminal plugin picks its palette by it")
	}
	eq(t, "Background", u.Background, c.Base)
	eq(t, "Surface", u.Surface, c.Raised)
	eq(t, "Accent", u.Accent, c.Inverse)
	eq(t, "AccentText", u.AccentText, c.OnInverse)
	eq(t, "Inverse", u.Inverse, c.Inverse)
	eq(t, "InverseText", u.InverseText, c.OnInverse)
	eq(t, "Focus", u.Focus, c.FocusRing)
	eq(t, "Selection", u.Selection, c.Selection)
	if u.SurfaceHover.A != 255 || u.SurfacePressed.A != 255 {
		t.Error("hover and pressed surfaces must be solid")
	}
	if u.Scrollbar.A == 0 || u.ScrollbarWidth != 8 {
		t.Errorf("scrollbar %v width %v", u.Scrollbar, u.ScrollbarWidth)
	}
	if u.Radius != 8 || u.Spacing != 4 {
		t.Errorf("Radius %v Spacing %v", u.Radius, u.Spacing)
	}
	// The font size carries the desktop's text scale, as do all sizes.
	if u.FontSize != 14*1.25 {
		t.Errorf("FontSize = %v, want 17.5", u.FontSize)
	}
	if tok.Type.Body.Size != 17.5 || tok.Type.Caption.Size != 15 { // 17.5 × .85 = 14.875 → 15
		t.Errorf("type scale not scaled: Body %v Caption %v", tok.Type.Body.Size, tok.Type.Caption.Size)
	}
	if !strings.HasPrefix(u.Font, SansFamily+",") {
		t.Errorf("Font = %q", u.Font)
	}
	// The interface font size is clamped to its range.
	if s := Resolve(true, ui.Preferences{TextScale: 1}, Settings{UIFontSize: 40}).UI.FontSize; s != MaxUIFontSize {
		t.Errorf("FontSize for 40 = %v, want %v", s, MaxUIFontSize)
	}
}

func TestFonts(t *testing.T) {
	p := ui.Preferences{TextScale: 1}
	for _, tc := range []struct {
		s        Settings
		ui, mono string
	}{
		{Settings{}, "Phroura Sans, Microsoft YaHei UI, Segoe UI", "Phroura Mono, monospace, Microsoft YaHei UI"},
		{Settings{UIFont: " Segoe UI Variable ", MonoFont: "Cascadia Code"},
			"Segoe UI Variable, Phroura Sans, Microsoft YaHei UI, Segoe UI",
			"Cascadia Code, Phroura Mono, monospace, Microsoft YaHei UI"},
		// A name that is not one family is ignored.
		{Settings{UIFont: "Arial, Comic Sans MS"}, "Phroura Sans, Microsoft YaHei UI, Segoe UI", "Phroura Mono, monospace, Microsoft YaHei UI"},
		// Choosing the embedded font by name is the default.
		{Settings{MonoFont: "phroura mono"}, "Phroura Sans, Microsoft YaHei UI, Segoe UI", "Phroura Mono, monospace, Microsoft YaHei UI"},
	} {
		tok := Resolve(false, p, tc.s)
		if tok.Font.UI != tc.ui || tok.UI.Font != tc.ui {
			t.Errorf("%+v: UI font %q, want %q", tc.s, tok.Font.UI, tc.ui)
		}
		if tok.Font.Mono != tc.mono || tok.Terminal.Font != tc.mono {
			t.Errorf("%+v: mono font %q, want %q", tc.s, tok.Font.Mono, tc.mono)
		}
	}
}

func TestHighContrast(t *testing.T) {
	for _, dark := range []bool{true, false} {
		n := Resolve(dark, ui.Preferences{TextScale: 1}, Settings{}).Color
		h := Resolve(dark, ui.Preferences{TextScale: 1, HighContrast: true}, Settings{}).Color
		eq(t, "Hairline", h.Hairline, n.Border)
		eq(t, "TextMuted", h.TextMuted, n.TextSecondary)
		if h.FocusRing.A != 255 {
			t.Errorf("dark=%v focus ring alpha %d, want opaque", dark, h.FocusRing.A)
		}
	}
}

func TestMotionReduced(t *testing.T) {
	for _, tc := range []struct {
		reduceMotion bool
		mode         MotionMode
		want         bool
	}{
		{false, MotionSystem, false},
		{true, MotionSystem, true},
		{true, MotionFull, true}, // mygo follows the desktop regardless
		{false, MotionFull, false},
		{false, MotionReduced, true},
	} {
		got := Resolve(true, ui.Preferences{TextScale: 1, ReduceMotion: tc.reduceMotion}, Settings{Motion: tc.mode}).Motion.Reduced
		if got != tc.want {
			t.Errorf("ReduceMotion %v, mode %v: Reduced = %v, want %v", tc.reduceMotion, tc.mode, got, tc.want)
		}
	}
}

// Paused (the window minimized, §7.3) changes nothing but itself.
func TestMotionPaused(t *testing.T) {
	prefs := ui.Preferences{TextScale: 1}
	running, paused := Resolve(true, prefs, Settings{}), Resolve(true, prefs, Settings{Paused: true})
	if running.Motion.Paused || !paused.Motion.Paused {
		t.Fatalf("Paused = %v, %v", running.Motion.Paused, paused.Motion.Paused)
	}
	m := paused.Motion
	m.Paused = false
	if m.Spin != running.Motion.Spin || m.PulseWaiting != running.Motion.PulseWaiting || m.AmbientFPS != running.Motion.AmbientFPS ||
		m.Reduced != running.Motion.Reduced || paused.Color != running.Color || paused.Layout != running.Layout {
		t.Fatal("pausing changed other tokens")
	}
}

func TestWindowBackground(t *testing.T) {
	if got, want := WindowBackground(), "light-dark(#e5e2d9, #151413)"; got != want {
		t.Errorf("WindowBackground() = %q, want %q", got, want)
	}
}

// Apply sets the frame's theme, Of finds the tokens again, and both
// follow the system's appearance; inside a ui.Themed, Of returns the
// tokens of that theme.
func TestApplyAndOf(t *testing.T) {
	var (
		applied, of, inner, after *Tokens
		frameTheme                *ui.Theme
	)
	preview := Resolve(false, ui.Preferences{TextScale: 1}, Settings{UIFontSize: 16})
	view := func(c *ui.Context) {
		applied = Apply(c, Settings{})
		frameTheme = c.Theme()
		of = Of(c)
		ui.Themed(c, &preview.UI).Children(func() {
			inner = Of(c)
		})
		after = Of(c)
	}
	tt := ui.NewTester(view, 400, 300)
	for _, dark := range []bool{false, true, false} {
		tt.SetDark(dark)
		tt.Frame()
		if applied == nil || applied.Dark != dark {
			t.Fatalf("dark=%v: Apply resolved %+v", dark, applied)
		}
		if frameTheme != &applied.UI {
			t.Errorf("dark=%v: the frame's theme is not the tokens' ui.Theme", dark)
		}
		if of != applied || after != applied {
			t.Errorf("dark=%v: Of did not return the applied tokens", dark)
		}
		if inner != preview {
			t.Errorf("dark=%v: Of inside ui.Themed did not return its tokens", dark)
		}
	}
	// The same tokens come back frame after frame.
	first := applied
	tt.Frame()
	if applied != first {
		t.Error("tokens changed between identical frames")
	}
}

// A theme that did not come from Resolve gets default tokens of its mode.
func TestOfFallback(t *testing.T) {
	var got *Tokens
	tt := ui.NewTester(func(c *ui.Context) {
		th := ui.DarkTheme()
		c.SetTheme(th)
		got = Of(c)
	}, 200, 100)
	tt.Frame()
	if got == nil || !got.Dark || got != tokensOf(true) {
		t.Errorf("Of fallback = %+v", got)
	}
}

// The "reduced" setting turns off mygo's animations for the frame; the
// other settings leave them to mygo and the desktop.
func TestApplyDisablesAnimations(t *testing.T) {
	for _, tc := range []struct {
		mode    MotionMode
		instant bool
	}{{MotionSystem, false}, {MotionFull, false}, {MotionReduced, true}} {
		var instant bool
		var v float32
		target := float32(0)
		tt := ui.NewTester(func(c *ui.Context) {
			Apply(c, Settings{Motion: tc.mode})
			instant = c.Instant()
			v = ui.Column(c).AnimateTo("x", target, ui.Animation{})
		}, 100, 100)
		tt.Frame()
		target = 100
		tt.Frame()
		if instant != tc.instant {
			t.Errorf("mode %v: Instant = %v, want %v", tc.mode, instant, tc.instant)
		}
		if jumped := v == 100; jumped != tc.instant {
			t.Errorf("mode %v: value %v right after the change", tc.mode, v)
		}
	}
}

// TestDeriveScalesTheChat: the Chat's tokens are the window's in another font and
// scale (ADR-0029): every length larger by it, colors, motion and the rest of the
// settings the same, the column's width on the screen untouched; a scale of 1 and
// no font are the window's own tokens.
func TestDeriveScalesTheChat(t *testing.T) {
	p := ui.Preferences{TextScale: 1.25}
	w := Resolve(true, p, Settings{UIFont: "Segoe UI", UIFontSize: 14, SystemAccent: true, Paused: true})
	if w.Derive("", 1) != w || w.Space(3) != Space(3) {
		t.Fatal("deriving nothing changed the tokens")
	}
	c := w.Derive("Noto Sans SC", 1.5)
	if c != w.Derive("Noto Sans SC", 1.5000001) {
		t.Fatal("near scales resolved apart")
	}
	if !strings.HasPrefix(c.Font.UI, "Noto Sans SC, ") || c.Font.Mono != w.Font.Mono || c.Chat.Markdown.Font != c.Font.UI {
		t.Fatalf("fonts %q, %q", c.Font.UI, c.Font.Mono)
	}
	near := func(a, b float32) bool { return a-b < 1e-3 && b-a < 1e-3 }
	for name, pair := range map[string][2]float32{
		"Reading": {w.Type.Reading.Size, c.Type.Reading.Size}, "Space": {w.Space(4), c.Space(4)},
		"Compact": {w.Height.Compact, c.Height.Compact}, "Icon": {w.Icon.Small, c.Icon.Small},
		"Radius": {w.Radius.Md, c.Radius.Md}, "Chat.Line": {w.Chat.Line, c.Chat.Line},
		"Spinner": {w.Spinner.Small, c.Spinner.Small}, "MenuMin": {w.Layout.MenuMin, c.Layout.MenuMin},
		"ui.Spacing": {w.UI.Spacing, c.UI.Spacing}, "ui.FontSize": {w.UI.FontSize, c.UI.FontSize},
	} {
		if !near(pair[1], pair[0]*1.5) {
			t.Errorf("%s: %v scaled to %v", name, pair[0], pair[1])
		}
	}
	if c.Chat.Width != w.Chat.Width || c.Layout.MinWindow != w.Layout.MinWindow || c.Radius.Pill != w.Radius.Pill || c.Icon.Stroke != w.Icon.Stroke {
		t.Error("what the scale leaves changed")
	}
	if c.Color != w.Color || c.Dark != w.Dark || c.Motion.Paused != w.Motion.Paused || c.Motion.Base.Duration != w.Motion.Base.Duration {
		t.Error("the mode, colors or motion changed")
	}
}
