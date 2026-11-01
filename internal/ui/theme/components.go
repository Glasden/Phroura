package theme

import (
	"time"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/theme/colorx"
)

// The component layer (docs/DESIGN.md §4.1, §9): values grouped by
// component, taken from the semantic layer. Components that DESIGN.md
// gives no values for get their tokens when they are built.

// ButtonStyle is one button variant (§9.1). Hover and Pressed are the
// fill in those states; a translucent fill lies over what is behind the
// button.
type ButtonStyle struct {
	Background ui.Color
	Hover      ui.Color
	Pressed    ui.Color
	Text       ui.Color
	HoverText  ui.Color // the text while hovered or pressed
	Border     ui.Color // Transparent for none
}

// Buttons are the button variants and their shared metrics.
type Buttons struct {
	Primary   ButtonStyle // inverse
	Secondary ButtonStyle // outlined
	Ghost     ButtonStyle
	Danger    ButtonStyle
	// DangerSolid is the action of a dialog confirming what destroys:
	// next to an outlined Cancel, Danger text alone reads weaker than
	// Cancel. Hovered and pressed, its fill moves toward Text, away from
	// OnInverse: toward Base, the light one pressed falls to 4.2:1.
	DangerSolid ButtonStyle
	Height      float32 // Height.Control; an icon button is Height × Height
	Radius      float32
}

// SessionRow is a row of the session list (§9.2).
type SessionRow struct {
	Height    float32
	IconBlock float32 // the square icon block, with the status dot on its corner
	Radius    float32
	Hover     ui.Color
	Selected  ui.Color // the selected row; never the accent
	Title     ui.Color
	Subtitle  ui.Color
	// SubtitleSelected replaces Subtitle on the selected row, where muted
	// and status colors fall below 4.5:1 (§5.2).
	SubtitleSelected ui.Color
	// SubtitlePending is the subtitle of a row with a pending request of
	// glaterm's own.
	SubtitlePending ui.Color
	PendingDot      ui.Color
	// SubtitleError is the subtitle of a session in error, off the
	// selected row.
	SubtitleError ui.Color
	// The status dots but the pending one (§9.2): waiting for you is
	// PendingDot without the ring.
	RunningDot, IdleDot, ErrorDot ui.Color
	IconFill                      ui.Color // the icon block
	Icon                          ui.Color // the glyph in it
	Dot                           float32  // the status dot's diameter
	// DotCut is the width of the ring around the dot that cuts it out of
	// the icon block, in the row's surface: Surface, SurfaceHover or
	// SurfaceSelected, the row's background over Base, opaque.
	DotCut                                 float32
	Surface, SurfaceHover, SurfaceSelected ui.Color
	Badge                                  ui.Color // the unread count on the icon block
	BadgeText                              ui.Color
	BadgeHeight                            float32
}

// Card is a request card (§9.3–§9.5) and a floating card (§3.1).
type Card struct {
	Background ui.Color
	Border     ui.Color // the accent at 42%: the card waits for you
	Title      ui.Color
	Params     ui.Color // the parameter table's fill
	Radius     float32
	Width      float32 // a floating card
	Inset      float32 // from the terminal island's corner
	Elevation  Elevation
	// ArmDelay is how long buttons ignore the pointer after the card appears.
	ArmDelay time.Duration
}

// Drawer is the activity drawer (§3).
type Drawer struct {
	Background ui.Color
	Radius     float32 // the top corners
	Elevation  Elevation
	Scrim      ui.Color // over the preview while expanded
	BarHeight  float32  // the activity bar
	PeekHeight float32  // peeking with the oldest pending card
	// ExpandedFraction is the expanded height, a fraction of the right island's.
	ExpandedFraction float32
	CompactHeight    float32  // the compact bar in the status bar
	Count            ui.Color // the pending count
}

// NotifyLevel is the look of one notification level (§9.6).
type NotifyLevel struct {
	Background ui.Color // the icon's backdrop, the level's color at 16%
	Icon       ui.Color
}

// Notify holds the notification levels and toasts.
type Notify struct {
	Info, Success, Warning, Error NotifyLevel
	ToastBackground               ui.Color
	ToastWidth                    float32
	ToastRadius                   float32
	Elevation                     Elevation
}

// ChipStyle is one kind of chip.
type ChipStyle struct {
	Background, Text, Border ui.Color
}

// Chips are the small chips (§9.7).
type Chips struct {
	Height      float32
	Radius      float32
	NonLoopback ChipStyle // a target outside loopback
	Builtin     ChipStyle // "built-in" in the settings
	Port        ChipStyle // a port the user has seen
	NewPort     ChipStyle // a new port
}

// Progress is the progress bar.
type Progress struct {
	Height float32
	Radius float32
	Track  ui.Color
	Fill   ui.Color
}

// Spinner is the loading spinner, colored as its text.
type Spinner struct {
	Small, Medium float32
	Stroke        float32
}

// Diff is the diff view (§5.4, §9.8).
type Diff struct {
	Added, Removed ui.Color // line fills
	AddedCount     ui.Color // the +n count
	RemovedCount   ui.Color // the -n count
	// Git status letters.
	Modified, Addition, Deletion, Renamed, Untracked ui.Color
}

// Segmented is the segmented control (§9).
type Segmented struct {
	Track          ui.Color
	Padding        float32
	ItemHeight     float32
	ItemRadius     float32
	Selected       ui.Color // the selected item's fill, with SelectedShadow
	SelectedText   ui.Color
	Text           ui.Color
	SelectedShadow Shadow
}

// Switch is the switch (§9). Off, it is an outlined track with a smaller
// knob in TextSecondary, as Windows draws it: a faint fill would fall
// short of the 3:1 a control's state needs. On, the track is Inverse.
type Switch struct {
	Width, Height float32
	OffBorder     ui.Color // the track's outline while off
	On            ui.Color // the track's fill while on
	Knob          float32
	KnobOff       ui.Color
	KnobOn        ui.Color
	// KnobOffScale is the knob's scale while off; it grows to its size as
	// the switch turns on.
	KnobOffScale float32
}

// Kbd is a shortcut hint. Its text is TextSecondary wherever it shows:
// highlighted rows carry hints too, and TextMuted falls short of 4.5:1
// there (§5.2).
type Kbd struct {
	Radius float32
	Border ui.Color
	Text   ui.Color
}

// CommandPalette is the command palette (§9.9).
type CommandPalette struct {
	Width     float32
	Radius    float32
	RowHeight float32
	Highlight ui.Color
	// HighlightText replaces muted text on the highlighted row (§5.2).
	HighlightText ui.Color
	Elevation     Elevation
}

// TerminalIsland is the island around the terminal (§2.1, §9).
type TerminalIsland struct {
	Background ui.Color
	Radius     float32
	Elevation  Elevation // with the focus
	Blurred    Elevation // without it
	// Offline lies over the terminal while the connection is down: the
	// Scrim at 30% (§9.12).
	Offline ui.Color
}

func buttons(c Colors, r Radii, h Heights) Buttons {
	none := ui.Transparent
	return Buttons{
		Primary: ButtonStyle{
			Background: c.Inverse,
			Hover:      colorx.Mix(c.Inverse, c.Base, .12),
			Pressed:    colorx.Mix(c.Inverse, c.Base, .20),
			Text:       c.OnInverse,
			HoverText:  c.OnInverse,
			Border:     none,
		},
		Secondary: ButtonStyle{
			Background: none, Hover: c.StateHover, Pressed: c.StateActive,
			Text: c.Text, HoverText: c.Text, Border: c.Border,
		},
		Ghost: ButtonStyle{
			Background: none, Hover: c.StateHover, Pressed: c.StateActive,
			Text: c.TextSecondary, HoverText: c.Text, Border: none,
		},
		Danger: dangerButton(c),
		DangerSolid: ButtonStyle{
			Background: c.Danger,
			Hover:      colorx.Mix(c.Danger, c.Text, .12),
			Pressed:    colorx.Mix(c.Danger, c.Text, .20),
			Text:       c.OnInverse,
			HoverText:  c.OnInverse,
			Border:     none,
		},
		Height: h.Control,
		Radius: r.Md,
	}
}

// dangerButton is the danger variant: Danger text, and the Danger color at
// 12% and 18% under it while hovered and pressed. Danger on its own tint
// falls below 4.5:1 (as low as 3.2:1 on the dark Overlay), so the text of
// those states is Danger mixed toward Text until it reads on both fills
// over every surface.
func dangerButton(c Colors) ButtonStyle {
	hover, pressed := colorx.WithAlpha(c.Danger, .12), colorx.WithAlpha(c.Danger, .18)
	var fills []ui.Color
	for _, bg := range buttonBackgrounds(c) {
		fills = append(fills, colorx.Over(hover, bg), colorx.Over(pressed, bg))
	}
	return ButtonStyle{
		Background: ui.Transparent,
		Hover:      hover,
		Pressed:    pressed,
		Text:       c.Danger,
		HoverText:  mixUntil(c.Danger, c.Text, 0, MinTextContrast, fills),
		Border:     ui.Transparent,
	}
}

func components(t *Tokens) {
	c, r, h := t.Color, t.Radius, t.Height
	t.Button = buttons(c, r, h)
	t.SessionRow = SessionRow{
		Height: h.Row, IconBlock: h.Compact, Radius: r.Md,
		Hover: c.StateHover, Selected: c.StateActive,
		Title: c.Text, Subtitle: c.TextMuted, SubtitleSelected: c.TextSecondary,
		SubtitlePending: c.AccentInk, PendingDot: c.AccentDot,
		SubtitleError: c.Danger,
		RunningDot:    c.Success, IdleDot: c.Idle, ErrorDot: c.Danger,
		IconFill: c.StateActive, Icon: c.TextSecondary,
		Dot: 8, DotCut: 2,
		Surface:         c.Base,
		SurfaceHover:    colorx.Over(c.StateHover, c.Base),
		SurfaceSelected: colorx.Over(c.StateActive, c.Base),
		Badge:           c.Inverse, BadgeText: c.OnInverse, BadgeHeight: 14,
	}
	t.Card = Card{
		Background: c.Overlay,
		Border:     colorx.WithAlpha(c.Accent, .42),
		Title:      c.AccentInk,
		Params:     c.StateHover,
		Radius:     r.Lg,
		Width:      360,
		Inset:      14,
		Elevation:  t.Elevation.Pop,
		ArmDelay:   500 * time.Millisecond,
	}
	t.Drawer = Drawer{
		Background:       c.Raised,
		Radius:           r.Lg,
		Elevation:        t.Elevation.Drawer,
		Scrim:            c.Scrim,
		BarHeight:        h.Row,
		PeekHeight:       236,
		ExpandedFraction: .72,
		CompactHeight:    h.Compact,
		Count:            c.AccentInk,
	}
	level := func(col ui.Color) NotifyLevel {
		return NotifyLevel{Background: colorx.WithAlpha(col, .16), Icon: col}
	}
	t.Notify = Notify{
		Info: level(c.Info), Success: level(c.Success), Warning: level(c.Warning), Error: level(c.Danger),
		ToastBackground: c.Overlay, ToastWidth: 360, ToastRadius: r.Lg, Elevation: t.Elevation.Pop,
	}
	t.Chip = Chips{
		Height:      h.Chip,
		Radius:      r.Pill,
		NonLoopback: ChipStyle{Background: ui.Transparent, Text: c.AccentInk, Border: colorx.WithAlpha(c.Accent, .42)},
		Builtin:     ChipStyle{Background: c.StateHover, Text: c.TextSecondary, Border: ui.Transparent},
		Port:        ChipStyle{Background: c.StateHover, Text: c.TextSecondary, Border: ui.Transparent},
		NewPort:     ChipStyle{Background: c.AccentSoft, Text: c.Text, Border: ui.Transparent},
	}
	t.Progress = Progress{Height: 4, Radius: r.Pill, Track: c.Hairline, Fill: c.Inverse}
	t.Spinner = Spinner{Small: 13, Medium: 16, Stroke: 1.5}
	t.Diff = Diff{
		Added:        colorx.WithAlpha(t.Terminal.Colors.Green, .13),
		Removed:      colorx.WithAlpha(t.Terminal.Colors.Red, .13),
		AddedCount:   c.Success,
		RemovedCount: c.Danger,
		Modified:     c.Warning,
		Addition:     c.Success,
		Deletion:     c.Danger,
		Renamed:      c.Info,
		Untracked:    c.TextMuted,
	}
	t.Segmented = Segmented{
		Track: c.Base, Padding: 2, ItemHeight: h.Compact, ItemRadius: r.Sm,
		Selected: c.Overlay, SelectedText: c.Text, Text: c.TextSecondary,
		SelectedShadow: Shadow{Y: 1, Blur: 2, Color: colorx.WithAlpha(raw.Black, .15)},
	}
	t.Switch = Switch{
		Width: 34, Height: 20, OffBorder: c.TextMuted, On: c.Inverse,
		Knob: 14, KnobOff: c.TextSecondary, KnobOn: c.OnInverse, KnobOffScale: 12.0 / 14,
	}
	t.Kbd = Kbd{Radius: r.Xs, Border: c.Border, Text: c.TextSecondary}
	t.CommandPalette = CommandPalette{
		Width: t.Layout.CommandPalette, Radius: r.Xl, RowHeight: h.MenuRow,
		Highlight: c.StateActive, HighlightText: c.TextSecondary, Elevation: t.Elevation.Pop,
	}
	t.TerminalIsland = TerminalIsland{
		Background: c.Stage, Radius: r.Lg,
		Elevation: t.Elevation.IslandFocus, Blurred: t.Elevation.Island,
		Offline: colorx.WithAlpha(c.Scrim, .30),
	}
}
