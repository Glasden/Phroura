package theme

import (
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme/colorx"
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

// SessionRow is a row of the session list (§9.2): one line, the agent's
// mark, the title and a status marker at its end.
type SessionRow struct {
	Height float32
	Radius float32
	Hover  ui.Color
	// Selected is the selected row, on the terminal island's color, and
	// SelectedBorder its outline (ADR-0092); never the accent. A row not
	// selected keeps a clear outline, lest it move as it is chosen.
	Selected, SelectedBorder ui.Color
	Title                    ui.Color
	// Mark is the agent's mark, MarkActive on the selected and the hovered
	// row.
	Mark, MarkActive ui.Color
	// The status markers, by priority (§9.2): a request of Phroura's own
	// pending is PendingDot with its ring, the agent waiting for you
	// PendingDot alone; then ErrorDot, the color of an error's circle-x,
	// Spinner for a running agent, and UpdatedDot for what happened while
	// the user was not looking.
	PendingDot, ErrorDot, UpdatedDot ui.Color
	Spinner                          ui.Color
	Dot                              float32 // the dots' diameter
	SpinnerSize                      float32
	// MarkerSlot is the square at the row's end a marker sits in.
	MarkerSlot float32
	// ChildIndent is how much further in a sub-agent's row starts than its
	// parent's: the mark then sits under the parent's title.
	ChildIndent float32
}

// ProjectCard is a project's card in the left column (§9.13, ADR-0092): its
// header, its worktrees' labels, its session rows and its history lie on it.
// Other's card is the outline alone, as it is no project.
type ProjectCard struct {
	Background ui.Color
	Border     ui.Color
	Radius     float32
	Padding    float32 // inside the outline
	Gap        float32 // between two cards
}

// SessionCard is a member's card in a stack's overview (§2.3): its markers are
// SessionRow's. Only Pending, the outline of a card that needs you, is the accent.
type SessionCard struct {
	MinWidth, MaxWidth, Height float32
	Radius, Padding            float32
	// Gap lies between the cards and Inset around them.
	Gap, Inset float32
	Mark       float32 // the agent's mark
	Background ui.Color
	Hover      ui.Color
	Border     ui.Color
	// Selected outlines the member the stack would show in its tabs, which the
	// right island and the left column follow.
	Selected ui.Color
	Pending  ui.Color
}

// Card is a request card (§9.3–§9.5) and a floating card (§3.1).
type Card struct {
	Background ui.Color
	Border     ui.Color // the accent at 42%: the card waits for you
	Title      ui.Color
	Params     ui.Color // the parameter table's fill
	// ListChrome is what a card with a list spends around it, its header and
	// its buttons, and ListMin the least its list keeps: the list scrolls so
	// that the buttons stay in the drawer's height.
	ListChrome, ListMin float32
	Radius              float32
	Width               float32 // a floating card
	Inset               float32 // from the terminal island's corner
	Elevation           Elevation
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
	Port        ChipStyle // quiet: a tunnel's source, a file's line
	Pending     ChipStyle // how many requests wait for the user
	// The names on a commit of History (§9.8): the branch checked out, a
	// local branch, and a remote branch or a tag.
	Head, Branch, Ref ChipStyle
}

// Progress is the progress bar.
type Progress struct {
	Height float32
	Radius float32
	Track  ui.Color
	Fill   ui.Color
}

// Usage is a window's bar in the status bar's usage (DESIGN §9.21,
// ADR-0043): Width by Height on Track, Fill the part used, Near in its place
// once the window is nearly used up; a Tick TickWidth wide and TickHeight
// high, centered on the bar, marks how much of the window's time has gone.
type Usage struct {
	Width, Height, Radius   float32
	TickWidth, TickHeight   float32
	Track, Fill, Tick, Near ui.Color
	// The usage page's bars (§11.7) are as wide as their row, PageHeight
	// high, with a tick PageTickWidth by PageTickHeight.
	PageHeight, PageTickWidth, PageTickHeight float32
}

// Spinner is the loading spinner, colored as its text.
type Spinner struct {
	Small, Medium float32
	Stroke        float32
}

// Diff is the diff view (§5.4, §9.8); its body's colors are Code's.
type Diff struct {
	AddedCount   ui.Color // the +n count
	RemovedCount ui.Color // the -n count
	// Git status letters.
	Modified, Addition, Deletion, Renamed, Untracked, Conflict ui.Color
}

// Graph is the commit graph of a Git tab's History (§9.8, ADR-0031).
type Graph struct {
	// Lanes are the lanes' colors: lane n is drawn in Lanes[n%len(Lanes)].
	// They tell the lanes apart and say nothing else (§5.5): no state is
	// shown with them, and the kiln red is not among them.
	Lanes []ui.Color
	// MaxLanes is how many lanes a row draws: those further right are
	// drawn in the last.
	MaxLanes int
	Lane     float32 // a lane's width
	Stroke   float32 // a line's width
	Dot      float32 // the radius of a commit's dot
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

// LevelSlider is the level slider of the model picker (§9, ADR-0113): a capsule
// track, a dot at each stop, the stretch up to the chosen stop filled in Inverse
// to a knob in OnInverse, the colors of a switch that is on. Cue is the flame a
// top level's knob carries.
type LevelSlider struct {
	Height   float32 // the track's
	KnobSize float32 // the knob's diameter
	Dot      float32 // a stop's dot's
	// End is how far the first and last stops' centers are in from the track's
	// ends: a knob there sits in the track's round end.
	End float32
	// Lead is the width of the capsule before the track for a choice off the
	// scale, Claude's "auto".
	Lead                                  float32
	Track, Fill, Knob, DotOff, DotOn, Cue ui.Color
	KnobShadow                            Shadow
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
	// DropFill and DropBorder paint the part of a pane a tab dragged would
	// take (§9.12): a neutral veil the terminal's text still reads through,
	// and none of the kiln red, which means "this needs you" (§5.3).
	DropFill, DropBorder ui.Color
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

// graphLanes are the commit graph's lane colors: the terminal's, which the
// changes under the graph are colored with too (§5.4), without its red,
// which stands too close to the kiln red; each mixed toward the text until
// it reads as a dot wherever a row of commits may lie.
func graphLanes(c Colors, tc TerminalColors) []ui.Color {
	lanes := []ui.Color{tc.Blue, tc.Green, tc.Magenta, tc.Yellow, tc.Cyan}
	for i, l := range lanes {
		lanes[i] = mixUntil(l, c.Text, 0, MinDotContrast, dotBackgrounds(c))
	}
	return lanes
}

func components(t *Tokens) {
	c, r, h := t.Color, t.Radius, t.Height
	// Lengths of their own scale with the tokens (Settings.Scale).
	px := func(v float32) float32 { return v * t.Scale }
	t.Button = buttons(c, r, h)
	t.SessionRow = SessionRow{
		Height: h.Field, Radius: r.Md,
		Hover: c.StateHover, Selected: c.Stage, SelectedBorder: c.Border,
		Title: c.Text, Mark: c.TextSecondary, MarkActive: c.Text,
		PendingDot: c.AccentDot, ErrorDot: c.Danger, UpdatedDot: c.Text,
		Spinner: c.TextMuted,
		Dot:     px(8), SpinnerSize: t.Icon.Small, MarkerSlot: t.Icon.Medium,
		ChildIndent: t.Icon.Medium + t.Space(2.5),
	}
	t.ProjectCard = ProjectCard{
		Background: c.Raised, Border: c.Hairline, Radius: r.Lg,
		Padding: t.Space(1), Gap: t.Space(1.5),
	}
	t.SessionCard = SessionCard{
		MinWidth: px(216), MaxWidth: px(320), Height: px(112),
		Radius: r.Lg, Padding: t.Space(3.5), Gap: t.Space(3), Inset: t.Space(4),
		Mark:       t.Icon.Large,
		Background: c.Raised, Hover: c.Overlay,
		Border: c.Hairline, Selected: c.TextMuted,
		Pending: colorx.WithAlpha(c.Accent, .42),
	}
	t.Card = Card{
		Background: c.Overlay,
		Border:     colorx.WithAlpha(c.Accent, .42),
		Title:      c.AccentInk,
		Params:     c.StateHover,
		ListChrome: px(190),
		ListMin:    px(240),
		Radius:     r.Lg,
		Width:      px(360),
		Inset:      px(14),
		Elevation:  t.Elevation.Pop,
		ArmDelay:   500 * time.Millisecond,
	}
	t.Drawer = Drawer{
		Background:       c.Raised,
		Radius:           r.Lg,
		Elevation:        t.Elevation.Drawer,
		Scrim:            c.Scrim,
		BarHeight:        h.Row,
		PeekHeight:       px(236),
		ExpandedFraction: .72,
		CompactHeight:    h.Compact,
		Count:            c.AccentInk,
	}
	level := func(col ui.Color) NotifyLevel {
		return NotifyLevel{Background: colorx.WithAlpha(col, .16), Icon: col}
	}
	t.Notify = Notify{
		Info: level(c.Info), Success: level(c.Success), Warning: level(c.Warning), Error: level(c.Danger),
		ToastBackground: c.Overlay, ToastWidth: px(360), ToastRadius: r.Lg, Elevation: t.Elevation.Pop,
	}
	t.Chip = Chips{
		Height:      h.Chip,
		Radius:      r.Pill,
		NonLoopback: ChipStyle{Background: ui.Transparent, Text: c.AccentInk, Border: colorx.WithAlpha(c.Accent, .42)},
		Builtin:     ChipStyle{Background: c.StateHover, Text: c.TextSecondary, Border: ui.Transparent},
		Port:        ChipStyle{Background: c.StateHover, Text: c.TextSecondary, Border: ui.Transparent},
		Pending:     ChipStyle{Background: c.AccentSoft, Text: c.Text, Border: ui.Transparent},
		Head:        ChipStyle{Background: c.StateActive, Text: c.Text, Border: c.Border},
		Branch:      ChipStyle{Background: c.StateHover, Text: c.TextSecondary, Border: ui.Transparent},
		Ref:         ChipStyle{Background: ui.Transparent, Text: c.TextSecondary, Border: c.Border},
	}
	t.Progress = Progress{Height: px(4), Radius: r.Pill, Track: c.Hairline, Fill: c.Inverse}
	t.Usage = Usage{Width: px(40), Height: px(4), Radius: r.Pill, TickWidth: px(1.5), TickHeight: px(10),
		Track: c.Border, Fill: c.TextSecondary, Tick: c.TextMuted, Near: c.Warning,
		PageHeight: px(6), PageTickWidth: px(2), PageTickHeight: px(12)}
	t.Spinner = Spinner{Small: px(13), Medium: px(16), Stroke: px(1.5)}
	t.Diff = Diff{
		AddedCount:   c.Success,
		RemovedCount: c.Danger,
		Modified:     c.Warning,
		Addition:     c.Success,
		Deletion:     c.Danger,
		Renamed:      c.Info,
		Untracked:    c.TextMuted,
		Conflict:     c.Danger,
	}
	t.Graph = Graph{Lanes: graphLanes(c, t.Terminal.Colors), MaxLanes: 6, Lane: px(14), Stroke: px(1.5), Dot: px(3.5)}
	t.Segmented = Segmented{
		Track: c.Base, Padding: px(2), ItemHeight: h.Compact, ItemRadius: r.Sm,
		Selected: c.Overlay, SelectedText: c.Text, Text: c.TextSecondary,
		SelectedShadow: Shadow{Y: 1, Blur: 2, Color: colorx.WithAlpha(raw.Black, .15)},
	}
	t.Switch = Switch{
		Width: px(34), Height: px(20), OffBorder: c.TextMuted, On: c.Inverse,
		Knob: px(14), KnobOff: c.TextSecondary, KnobOn: c.OnInverse, KnobOffScale: 12.0 / 14,
	}
	t.LevelSlider = LevelSlider{
		Height: h.Control, KnobSize: px(22), Dot: px(4), End: h.Control / 2, Lead: px(52),
		Track: c.Base, Fill: c.Inverse, Knob: c.OnInverse, DotOff: c.TextMuted,
		DotOn: colorx.WithAlpha(c.OnInverse, .5), Cue: c.Inverse, KnobShadow: t.Segmented.SelectedShadow,
	}
	t.Kbd = Kbd{Radius: r.Xs, Border: c.Border, Text: c.TextSecondary}
	t.CommandPalette = CommandPalette{
		Width: t.Layout.CommandPalette, Radius: r.Xl, RowHeight: h.MenuRow,
		Highlight: c.StateActive, HighlightText: c.TextSecondary, Elevation: t.Elevation.Pop,
	}
	t.TerminalIsland = TerminalIsland{
		Background: c.Stage, Radius: r.Lg,
		Elevation: t.Elevation.IslandFocus, Blurred: t.Elevation.Island,
		Offline:  colorx.WithAlpha(c.Scrim, .30),
		DropFill: colorx.WithAlpha(c.Inverse, .10), DropBorder: c.Border,
	}
	t.Chat = chat(t)
	t.Stats = stats(t)
	t.Series = series(t.Dark)
}
