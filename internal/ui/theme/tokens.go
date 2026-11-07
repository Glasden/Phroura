package theme

import (
	"sync"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme/colorx"
)

// Settings are the user's settings that change the tokens (docs/DESIGN.md
// §11.1). The zero value is the defaults.
type Settings struct {
	// UIFont and MonoFont are the families the user chose for the
	// interface and the terminal; "" is the embedded font.
	UIFont   string
	MonoFont string
	// UIFontSize is the interface font size, 12–18; 0 is 13.
	UIFontSize float32
	// SystemAccent uses the Windows accent color in place of kiln red,
	// when the desktop has one.
	SystemAccent bool
	// Motion is the "Animations" setting.
	Motion MotionMode
	// Paused stops ambient animations from asking for frames while the
	// window is minimized: Windows keeps painting a minimized window
	// (§7.3). The app sets it from Window.OnMinimize and OnRestore.
	Paused bool
}

// Tokens are every value the interface draws with, resolved for one mode,
// one set of desktop preferences and one set of settings. Treat them as
// read-only: Resolve shares them between frames.
type Tokens struct {
	Dark         bool
	HighContrast bool

	Color     Colors
	Terminal  Terminal
	Code      Code
	Font      Fonts
	Type      Type
	Radius    Radii
	Height    Heights
	Layout    Layout
	Icon      Icons
	Opacity   Opacities
	Focus     Focus
	Elevation Elevations
	Motion    Motion

	// The component layer (components.go).
	Button         Buttons
	SessionRow     SessionRow
	SessionCard    SessionCard
	Card           Card
	Drawer         Drawer
	Notify         Notify
	Chip           Chips
	Progress       Progress
	Spinner        Spinner
	Diff           Diff
	Segmented      Segmented
	Switch         Switch
	Kbd            Kbd
	CommandPalette CommandPalette
	TerminalIsland TerminalIsland
	Chat           Chat

	// UI is the theme mygo's built-in controls draw with (§4.2). Its
	// address is what Apply sets and what Of looks up.
	UI ui.Theme
}

// key is what the tokens depend on.
type key struct {
	dark, highContrast, reduced bool
	paused                      bool
	textScale                   float32
	accent                      ui.Color // Transparent for kiln red
	uiFont, monoFont            string
	uiFontSize                  float32
}

func keyOf(dark bool, p ui.Preferences, s Settings) key {
	k := key{
		dark:         dark,
		highContrast: p.HighContrast,
		reduced:      p.ReduceMotion || s.Motion == MotionReduced,
		paused:       s.Paused,
		textScale:    p.TextScale,
		uiFont:       s.UIFont,
		monoFont:     s.MonoFont,
		uiFontSize:   s.UIFontSize,
	}
	if !(k.textScale > 0) {
		k.textScale = 1
	}
	if k.uiFontSize == 0 {
		k.uiFontSize = DefaultUIFontSize
	}
	k.uiFontSize = max(MinUIFontSize, min(k.uiFontSize, MaxUIFontSize))
	if s.SystemAccent && p.Accent.A > 0 {
		k.accent = p.Accent
		k.accent.A = 255
	}
	return k
}

// build resolves the tokens of a key.
func build(k key) *Tokens {
	c := neutralColors(k.dark)
	if k.highContrast {
		// The accent's forms are derived on the final surfaces and text.
		c = c.highContrast()
	}
	accent := kiln(k.dark)
	if k.accent != ui.Transparent {
		accent = deriveAccent(k.accent, c, k.dark)
	}
	c = c.withAccent(k.dark, accent)

	t := &Tokens{
		Dark:         k.dark,
		HighContrast: k.highContrast,
		Color:        c,
		Font: Fonts{
			UI:   fontList(k.uiFont, SansFamily, sansFallbacks),
			Mono: fontList(k.monoFont, MonoFamily, monoFallbacks),
		},
		Type:      typeScale(k.uiFontSize * k.textScale),
		Radius:    radii(),
		Height:    heights(),
		Layout:    layout(),
		Icon:      Icons{Small: 13, Medium: 16, Large: 20, Stroke: 1.5},
		Opacity:   Opacities{Disabled: .5, Dim: .6},
		Focus:     Focus{Width: 2, Offset: 1},
		Elevation: elevations(k.dark),
		Motion:    motion(k.reduced, k.paused),
	}
	tc := terminalColors(c, k.dark)
	t.Terminal = Terminal{
		Colors:  tc,
		Theme:   terminalTheme(tc, k.dark),
		Font:    t.Font.Mono,
		Padding: terminal.Padding{X: t.Layout.TerminalPadding.X, Y: t.Layout.TerminalPadding.Y},
	}
	t.Code = code(c, tc)
	components(t)
	t.UI = uiTheme(t, k.uiFontSize*k.textScale)
	return t
}

// uiTheme maps the tokens onto mygo's flat theme, for the built-in
// controls Phroura still uses (TextInput, Scroll, Checkbox, Slider,
// Tooltip). Built-in controls fill selected states with Accent, so Accent
// is the inverse color (principle 2). Solid hover and pressed colors are
// worked out here, not blended at run time.
func uiTheme(t *Tokens, fontSize float32) ui.Theme {
	c := t.Color
	return ui.Theme{
		Dark:           t.Dark,
		Background:     c.Base,
		Surface:        c.Raised,
		SurfaceHover:   colorx.Over(c.StateHover, c.Raised),
		SurfacePressed: colorx.Over(c.StateActive, c.Raised),
		Border:         c.Border,
		Text:           c.Text,
		TextMuted:      c.TextMuted,
		Accent:         c.Inverse,
		AccentHover:    t.Button.Primary.Hover,
		AccentPressed:  t.Button.Primary.Pressed,
		AccentText:     c.OnInverse,
		Danger:         c.Danger,
		Warning:        c.Warning,
		Success:        c.Success,
		Selection:      c.Selection,
		Focus:          c.FocusRing,
		Inverse:        c.Inverse,
		InverseText:    c.OnInverse,
		Scrollbar:      c.Scrollbar,
		ScrollbarWidth: 8,
		Radius:         t.Radius.Md,
		Spacing:        Spacing,
		FontSize:       fontSize,
		Font:           t.Font.UI,
	}
}

// cacheSize bounds the resolved tokens kept: one per mode in use, plus a
// few for settings previews and recent changes.
const cacheSize = 16

// cache holds resolved tokens, so that their pointers (and the terminal
// theme's) stay the same from frame to frame, and the registry from
// *ui.Theme to tokens, which Of reads. The UI thread is the only user in
// the app; the lock is for tests that run windows in parallel.
var cache struct {
	sync.Mutex
	entries  map[key]*Tokens
	order    []key // least recently used first
	registry map[*ui.Theme]*Tokens
}

// Resolve returns the tokens for a mode, the desktop's preferences and the
// user's settings. Equal arguments return the same pointer. Tokens to
// preview settings (the font preview of §11.1) are resolved here too and
// set with ui.Themed(c, &tok.UI); Of then finds them inside it.
func Resolve(dark bool, p ui.Preferences, s Settings) *Tokens {
	k := keyOf(dark, p, s)
	cache.Lock()
	defer cache.Unlock()
	if cache.entries == nil {
		cache.entries = make(map[key]*Tokens)
		cache.registry = make(map[*ui.Theme]*Tokens)
	}
	if t, ok := cache.entries[k]; ok {
		touch(k)
		return t
	}
	t := build(k)
	if len(cache.order) >= cacheSize {
		old := cache.order[0]
		cache.order = cache.order[1:]
		delete(cache.registry, &cache.entries[old].UI)
		delete(cache.entries, old)
	}
	cache.entries[k] = t
	cache.order = append(cache.order, k)
	cache.registry[&t.UI] = t
	return t
}

// touch moves k to the most recently used end. cache is locked.
func touch(k key) {
	for i, o := range cache.order {
		if o == k {
			copy(cache.order[i:], cache.order[i+1:])
			cache.order[len(cache.order)-1] = k
			return
		}
	}
}

// Apply sets the frame's theme from the settings and returns its tokens.
// Call it at the top of the root view every frame: mygo resets the theme
// to the system's at the start of each frame (§4.2). It reads the mode
// and the desktop's preferences from c, resolves the tokens, sets their
// ui.Theme, and turns animations off when the setting reduces motion.
func Apply(c *ui.Context, s Settings) *Tokens {
	dark := false
	if th := c.Theme(); th != nil {
		dark = th.Dark
	}
	t := Resolve(dark, c.Preferences(), s)
	c.SetTheme(&t.UI)
	if s.Motion == MotionReduced {
		c.DisableAnimations()
	}
	return t
}

// Of returns the tokens of the theme c builds with: those Apply set, or
// those of the ui.Themed being built. A theme that did not come from
// Resolve gets the default tokens of its mode.
func Of(c *ui.Context) *Tokens {
	th := c.Theme()
	if th != nil {
		cache.Lock()
		t, ok := cache.registry[th]
		cache.Unlock()
		if ok {
			return t
		}
	}
	dark := th != nil && th.Dark
	return Resolve(dark, ui.Preferences{TextScale: 1}, Settings{})
}

// WindowBackground returns the CSS color of mygo.WindowOptions.BackgroundColor:
// the Base of both modes, so that the window does not flash white before
// the first frame (§2.1).
func WindowBackground() string {
	return "light-dark(" + css(neutralColors(false).Base) + ", " + css(neutralColors(true).Base) + ")"
}

func css(c ui.Color) string {
	const digits = "0123456789abcdef"
	b := []byte{'#', 0, 0, 0, 0, 0, 0}
	for i, v := range []uint8{c.R, c.G, c.B} {
		b[1+2*i], b[2+2*i] = digits[v>>4], digits[v&15]
	}
	return string(b)
}
