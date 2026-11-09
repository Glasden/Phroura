package theme

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"phroura/internal/ui/theme/colorx"
)

// Chat is how the Chat view reads (ADR-0023): a column of text as wide as reads
// well, on the terminal island's Stage, with the user's messages on Raised.
type Chat struct {
	// Markdown is what the agent's replies show in: every color set, so that none
	// falls back to mygo's (AGENTS.md invariant 9). A view tells a changed theme by
	// its pointer, which stays the same while the tokens do (Resolve caches them).
	Markdown *markdown.Theme
	// Width is the most the column of text takes on the screen, divided by the
	// window's zoom (ADR-0026), and Inset the room around it.
	Width, Inset float32
	// UserWidth is the most a user's message takes of the column, in percent.
	UserWidth float32
	// Attach is how tall an attachment's card in the box is, and how wide an image's
	// (ADR-0025); AttachName is the most a file's name takes of its card.
	Attach, AttachName float32
	// Line is how tall a line of a turn's work is (ADR-0026), its turn's, a
	// segment's or an item's, and Indent how far what a line opens on lies in from
	// it: past its chevron, under its text.
	Line, Indent float32
	// SegmentMost is the most of the list's height that an open segment's lines
	// take, a fraction, past which they scroll in place (ADR-0028): a segment of a
	// hundred calls, some open, would otherwise run on for screens. Past the edges
	// of its window what it holds fades into the Chat's ground, Fade, from FadeClear,
	// FadeHeight tall: cut off, the window would read as the segment's end.
	SegmentMost, FadeHeight float32
	Fade, FadeClear         ui.Color
	// Tracking is the room after every character of the Chat's text, in DIPs: Chinese
	// set solid reads crowded over a long reply (ADR-0028). Monospace text keeps its
	// cells, but Markdown's code inherits it.
	Tracking float32
	// Added and Removed fill the lines of a change's difference that it adds and
	// takes away; AddedText and RemovedText are their marks and text.
	Added, Removed, AddedText, RemovedText ui.Color
	// DiffLines is the most lines of a change's difference that its item shows.
	DiffLines int
	// Mark is how big the agent's mark is over the box of a Chat with nothing in it
	// yet, MarkGap the room under it, and MarkColor its silhouette's color. The
	// agent's name stands to its right in MarkName, MarkNameColor, MarkNameGap from it.
	Mark, MarkGap, MarkNameGap float32
	MarkName                   TextStyle
	MarkColor, MarkNameColor   ui.Color
}

// chat comes after the code's theme, whose colors the code blocks use, and the
// fonts, sizes and radii.
func chat(t *Tokens) Chat {
	c := t.Color
	heading := func(size float32, top, bottom float32) markdown.HeadingStyle {
		return markdown.HeadingStyle{Size: size, Weight: Semibold, Color: c.Text, Top: top, Bottom: bottom}
	}
	return Chat{
		Width: 840, Inset: Space(4), UserWidth: 85, Attach: Space(13), AttachName: Space(40),
		Line: t.Height.Compact + Space(1), Indent: t.Icon.Small + Space(2),
		SegmentMost: .5, FadeHeight: Space(8), Tracking: t.Type.Reading.Size * .05,
		// The terminal island's, which the Chat lies on.
		Fade: t.TerminalIsland.Background, FadeClear: colorx.WithAlpha(t.TerminalIsland.Background, 0),
		// The terminal's green and red, as the diff view's (§5.4), tinted on Raised.
		Added: colorx.WithAlpha(t.Terminal.Colors.Green, .14), Removed: colorx.WithAlpha(t.Terminal.Colors.Red, .14),
		AddedText: t.Terminal.Colors.Green, RemovedText: t.Terminal.Colors.Red,
		DiffLines: 200,
		// Muted as the room around it: it says whose Chat it is, nothing waits on it.
		// Shape and name in one color read as one mark; the name half as tall as it.
		Mark: Space(16), MarkGap: Space(6), MarkNameGap: Space(4),
		MarkName:  TextStyle{Size: t.Type.Body.Size * 2, Weight: Semibold},
		MarkColor: c.TextMuted, MarkNameColor: c.TextMuted,
		Markdown: &markdown.Theme{
			FontSize: t.Type.Reading.Size, Font: t.Font.UI, CodeFont: t.Font.Mono,
			LineHeight: 1.4, CodeLineHeight: 1.35,
			Text: c.Text, Muted: c.TextMuted, Strong: c.Text, StrongWeight: Semibold,
			// Links are never the kiln red (§5.3), and weigh more than the text
			// around them, for what their color alone doesn't tell.
			Link: c.Info, LinkWeight: Medium,
			Code: c.Text, CodeBackground: c.StateActive, CodeSize: .88,
			BlockSpacing: .8, ItemSpacing: .3, ListIndent: 1.5,
			Headings: [6]markdown.HeadingStyle{
				heading(1.3, 1.1, .5), heading(1.18, 1, .45), heading(1.08, .9, .4),
				heading(1, .8, .35), heading(1, .8, .35), heading(1, .8, .35),
			},
			QuoteBar: c.Border, QuoteText: c.TextSecondary, QuoteBarWidth: 2,
			Rule:                c.Hairline,
			CodeBlockBackground: c.Raised, CodeBlockBorder: c.Hairline, CodeBlockRadius: t.Radius.Md, CodeBlockPadding: .8,
			CodeColors:  t.Code.Theme,
			TableBorder: c.Hairline, TableHeader: c.StateHover, TableStripe: colorx.WithAlpha(c.StateHover, 0),
			TableCellPadding: [2]float32{.6, .35},
			Mark:             colorx.WithAlpha(c.Warning, .22), Checkbox: c.Inverse,
		},
	}
}
