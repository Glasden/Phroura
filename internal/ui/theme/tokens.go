package theme

import (
	"math"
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
	// Scale sizes every length the tokens measure by it: type, spacing
	// (Tokens.Space), icons, heights, radii. The Chat draws with tokens
	// of its own scale, its zoom over the window's, as mygo zooms only
	// the whole window (ADR-0029). 0 is 1.
	Scale float32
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
	// Scale is Settings.Scale, 1 for none: what Space multiplies by.
	Scale float32
	// key is what they were resolved from, for Derive.
	key key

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
	ProjectCard    ProjectCard
	SessionCard    SessionCard
	Card           Card
	Drawer         Drawer
	Notify         Notify
	Chip           Chips
	Progress       Progress
	Usage          Usage
	Spinner        Spinner
	Diff           Diff
	Graph          Graph
	Segmented      Segmented
	Switch         Switch
	LevelSlider    LevelSlider
	Kbd            Kbd
	CommandPalette CommandPalette
	TerminalIsland TerminalIsland
	Chat           Chat
	Stats          Stats
	Series         Series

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
	scale                       float32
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
		scale:        s.Scale,
	}
	k.scale = roundScale(k.scale)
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

// roundScale is s as the tokens take it: between .25 and 5, 1 for none, and rounded,
// as it is a quotient of zooms and equal scales should share their tokens.
func roundScale(s float32) float32 {
	if !(s > 0) || math.IsInf(float64(s), 0) {
		return 1
	}
	return float32(math.Round(float64(max(.25, min(s, 5)))*1000) / 1000)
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

	sc := k.scale
	t := &Tokens{
		Dark:         k.dark,
		HighContrast: k.highContrast,
		Scale:        sc,
		key:          k,
		Color:        c,
		Font: Fonts{
			UI:   fontList(k.uiFont, SansFamily, sansFallbacks),
			Mono: fontList(k.monoFont, MonoFamily, monoFallbacks),
		},
		Type:   typeScale(k.uiFontSize * k.textScale).scaled(sc),
		Radius: radii().scaled(sc),
		Height: heights().scaled(sc),
		Layout: layout().scaled(sc),
		// Stroke is in the icons' own 24-unit grid: it scales with them.
		Icon:      Icons{Small: 13 * sc, Medium: 16 * sc, Large: 20 * sc, Stroke: 1.5},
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
	t.UI = uiTheme(t, k.uiFontSize*k.textScale*sc)
	return t
}

// Space returns n units of Spacing at the tokens' scale: Space(n) for the
// window's own, scaled for the Chat's (ADR-0029). What may draw in the Chat
// spaces with this, never the package's Space.
func (t *Tokens) Space(n float32) float32 {
	if t.Scale > 0 {
		return Space(n) * t.Scale
	}
	return Space(n)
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
		Spacing:        t.Space(1),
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
	return resolve(keyOf(dark, p, s))
}

// Derive returns the tokens of t's mode, preferences and settings, but for the
// interface font uiFont ("" keeps t's) and Settings.Scale scale: the Chat's, of its
// own font and zoom (ADR-0029). Equal arguments return the same pointer.
func (t *Tokens) Derive(uiFont string, scale float32) *Tokens {
	k := t.key
	if k == (key{}) {
		k = keyOf(t.Dark, ui.Preferences{TextScale: 1}, Settings{})
	}
	if uiFont != "" {
		k.uiFont = uiFont
	}
	k.scale = roundScale(scale)
	return resolve(k)
}

// resolve returns the tokens of k, from the cache when they are there.
func resolve(k key) *Tokens {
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
