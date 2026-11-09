package theme

import (
	"math"
	"strings"
)

// Font families registered from the embedded fonts (docs/DESIGN.md §6.1).
// The font files are renamed to these, so that a full Inter or JetBrains
// Mono the user installed is not shadowed by the embedded subsets.
const (
	SansFamily = "Phroura Sans"
	MonoFamily = "Phroura Mono"
)

// Fallbacks after the chosen font (§6.2). mygo takes the first family that
// exists as the main font and the rest as per-glyph fallbacks; generic
// names do not take part in fallback. monospace comes before the Chinese
// font so that a missing terminal font falls back to a monospace one and
// the cells stay aligned.
const (
	sansFallbacks = "Microsoft YaHei UI, Segoe UI"
	monoFallbacks = "monospace, Microsoft YaHei UI"
)

// Fonts are the font family lists of the interface and of the terminal,
// in the syntax of ui.Theme.Font.
type Fonts struct {
	UI   string
	Mono string
}

// fontList puts the family the user chose before the embedded one and the
// fallbacks. A name that cannot be a single family (empty, or containing
// a comma) is ignored.
func fontList(chosen, embedded, fallbacks string) string {
	chosen = strings.TrimSpace(chosen)
	if chosen == "" || strings.Contains(chosen, ",") || strings.EqualFold(chosen, embedded) {
		return embedded + ", " + fallbacks
	}
	return chosen + ", " + embedded + ", " + fallbacks
}

// Font weights; the interface uses only these three (§6.3).
const (
	Regular  = 400
	Medium   = 500
	Semibold = 600
)

// TextStyle is one role of the type scale.
type TextStyle struct {
	Size   float32 // DIPs, already scaled by the interface font size and the desktop's text scale
	Weight int
}

// Type is the type scale (§6.3): every size is a multiple of the interface
// font size, so that changing it scales the whole interface.
type Type struct {
	Caption    TextStyle // status bar, shortcut hints, chips, group labels
	Small      TextStyle // subtitles, descriptions, timestamps
	Label      TextStyle // buttons, tabs
	Body       TextStyle // body text
	BodyStrong TextStyle // list row titles
	Title      TextStyle // card titles
	Heading    TextStyle // settings group headings
	Display    TextStyle // settings page title, empty states
	Reading    TextStyle // what Chat's replies read in (ADR-0023): long text, a little larger

	// LineHeight is the line height of running text, a multiple of the size.
	// Rows, tabs and buttons have fixed heights and center their text.
	LineHeight float32
	// Tabular turns on tabular figures for numbers that change: ports,
	// timers, counts (Element.FontFeatures(t.Type.Tabular...)).
	Tabular []string
}

// Interface font size: the default and the range of the setting (§11.1).
const (
	DefaultUIFontSize = 13
	MinUIFontSize     = 12
	MaxUIFontSize     = 18
)

// typeScale builds the type scale for an interface font size already
// multiplied by the desktop's text scale. Sizes are rounded to half DIPs.
func typeScale(base float32) Type {
	size := func(k float64) float32 {
		return float32(math.Round(float64(base)*k*2) / 2)
	}
	return Type{
		Caption:    TextStyle{size(.85), Regular},
		Small:      TextStyle{size(.92), Regular},
		Label:      TextStyle{size(.96), Medium},
		Body:       TextStyle{size(1), Regular},
		BodyStrong: TextStyle{size(1), Medium},
		Title:      TextStyle{size(1.08), Semibold},
		Heading:    TextStyle{size(1.23), Semibold},
		Display:    TextStyle{size(1.54), Semibold},
		Reading:    TextStyle{size(1.08), Regular},
		LineHeight: 1.45,
		Tabular:    []string{"tnum"},
	}
}

// scaled is the type scale s times as large (Settings.Scale), unrounded:
// the Chat's sizes keep their proportions to the window's.
func (t Type) scaled(s float32) Type {
	if s == 1 {
		return t
	}
	for _, st := range []*TextStyle{&t.Caption, &t.Small, &t.Label, &t.Body, &t.BodyStrong, &t.Title, &t.Heading, &t.Display, &t.Reading} {
		st.Size *= s
	}
	return t
}

// Spacing is the unit of all spacing: 4, 8, 12, 16, 20, 24 (§7.1).
const Spacing = 4

// Space returns n units of Spacing.
func Space(n float32) float32 { return n * Spacing }

// Radii are the corner radii (§7.1).
type Radii struct {
	Xs   float32 // shortcut hints
	Sm   float32 // segmented control options, chips
	Md   float32 // buttons, fields, tabs, session rows, icon buttons, the command entry
	Lg   float32 // islands, cards, toasts, popovers
	Xl   float32 // the command palette, dialogs
	Pill float32 // status chips, switches, progress bars
}

// Heights are the fixed heights of controls and rows (§7.1).
type Heights struct {
	Chip    float32 // chips
	Compact float32 // icon blocks, the compact activity bar, status bar buttons
	Control float32 // buttons, tabs, icon buttons
	Field   float32 // fields, selects
	Entry   float32 // the command entry in the title bar
	MenuRow float32 // rows of the command palette and menus
	TabBar  float32 // the tab bars on top of the islands
	Row     float32 // session rows, the drawer's activity bar, the title bar
}

// Range is a length the user can drag between Min and Max, starting at
// Default.
type Range struct {
	Default, Min, Max float32
}

// Layout holds the window structure (§2.1).
type Layout struct {
	TitleBar             float32 // height of the title bar
	WindowButton         float32 // width of each system window button
	StatusBar            float32 // height of the status bar
	Gap                  float32 // between islands, and between islands and the window's edges
	Sidebar              Range   // width of the left column
	RightPane            Range   // width of the right island; Max is unused, see RightPaneMaxFraction
	RightPaneMaxFraction float32 // the right island is at most this fraction of the window's width
	// CenterMin is the width the terminal island keeps as the window
	// narrows: the right island gives way first, then the left column,
	// each down to its Min.
	CenterMin      float32
	CommandEntry   struct{ Width, Height float32 }
	CommandPalette float32 // width of the command palette
	TermSearch     float32 // width of the terminal's search bar (§9.12)
	Dialog         float32 // width of a dialog, at most 90% of the window (§9)
	MenuMin        float32 // least width of a menu (§9)
	FontPicker     float32 // width of the font picker's popover, at least its trigger's (§9)
	NewSession     float32 // width of the new-session popover (§9.13)
	DirPicker      float32 // width of the folder picker's dialog (§9.13)
	StartPage      float32 // most width of the start page's column (§9.14)
	HostSwitcher   float32 // width of the title bar's host list popover (§9.14)
	PortPrompt     float32 // least width of the new port prompt (§9.11.6)
	TunnelPanel    float32 // width of the status bar's tunnel panel (§9.11.6)
	DiffBase       float32 // width of the diff header's base popover (§9.8)
	DiffWorktree   float32 // width of the diff header's worktree popover (§9.8)
	// TerminalPadding is the padding inside the terminal (terminal.Options.Padding),
	// a build-time constant: the plugin has no setter for it.
	TerminalPadding struct{ X, Y float32 }
	// MinWindow is the least size the window lays out in: its own, and the most
	// a zoom shrinks its content to (ADR-0026).
	MinWindow struct{ W, H float32 }
}

// Icons are the sizes and stroke of the Lucide icons (§7.1).
type Icons struct {
	Small, Medium, Large float32
	Stroke               float32 // stroke-width, replacing the files' own
}

// Opacities are the opacities of dimmed and disabled things.
type Opacities struct {
	// Disabled is what mygo draws a disabled element at, fixed in its
	// painter: components do not dim disabled controls again (§9.1).
	Disabled float32
	Dim      float32 // expired cards (§9.3), reconnecting and resumable session rows (§9.2)
}

// Focus is the keyboard focus ring (§5.1, §9.1). mygo draws it
// (Painter.FocusRing) in FocusRing, Width DIPs wide, Offset DIPs away from
// the element, and fixes both: these values say what it draws, so that
// layouts leave it room.
type Focus struct {
	Width, Offset float32
}

// Room is how far the ring reaches outside the element. A parent that
// clips (Clip, Scroll) pads its content by as much, or cuts the ring off.
func (f Focus) Room() float32 { return f.Width + f.Offset }

func radii() Radii {
	return Radii{Xs: 4, Sm: 6, Md: 8, Lg: 12, Xl: 14, Pill: 999}
}

// scaled is the radii s times as large; Pill stays a pill.
func (r Radii) scaled(s float32) Radii {
	return Radii{Xs: r.Xs * s, Sm: r.Sm * s, Md: r.Md * s, Lg: r.Lg * s, Xl: r.Xl * s, Pill: r.Pill}
}

// scaled is the heights s times as large.
func (h Heights) scaled(s float32) Heights {
	return Heights{Chip: h.Chip * s, Compact: h.Compact * s, Control: h.Control * s, Field: h.Field * s,
		Entry: h.Entry * s, MenuRow: h.MenuRow * s, TabBar: h.TabBar * s, Row: h.Row * s}
}

// scaled is the widths of what may show at a scale of its own s times as
// large: popovers, menus, dialogs. The window's own structure (MinWindow,
// TerminalPadding and the islands' ranges) belongs to the window's zoom and
// stays.
func (l Layout) scaled(s float32) Layout {
	if s == 1 {
		return l
	}
	for _, v := range []*float32{&l.CommandPalette, &l.TermSearch, &l.Dialog, &l.MenuMin, &l.FontPicker, &l.NewSession,
		&l.DirPicker, &l.StartPage, &l.HostSwitcher, &l.PortPrompt, &l.TunnelPanel, &l.DiffBase, &l.DiffWorktree,
		&l.CommandEntry.Width, &l.CommandEntry.Height} {
		*v *= s
	}
	return l
}

func heights() Heights {
	return Heights{Chip: 19, Compact: 24, Control: 28, Field: 32, Entry: 30, MenuRow: 34, TabBar: 40, Row: 44}
}

func layout() Layout {
	l := Layout{
		TitleBar:             44,
		WindowButton:         46,
		StatusBar:            32,
		Gap:                  8,
		Sidebar:              Range{Default: 240, Min: 200, Max: 360},
		RightPane:            Range{Default: 492, Min: 360},
		RightPaneMaxFraction: .5,
		CenterMin:            360,
		CommandPalette:       560,
		TermSearch:           340,
		Dialog:               420,
		MenuMin:              180,
		FontPicker:           300,
		NewSession:           320,
		DirPicker:            520,
		StartPage:            520,
		HostSwitcher:         400,
		PortPrompt:           340,
		TunnelPanel:          400,
		DiffBase:             280,
		DiffWorktree:         380,
	}
	l.CommandEntry.Width, l.CommandEntry.Height = 400, 30
	l.TerminalPadding.X, l.TerminalPadding.Y = 16, 12
	l.MinWindow.W, l.MinWindow.H = 960, 600
	return l
}
