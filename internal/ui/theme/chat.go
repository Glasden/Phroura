package theme

import (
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
	// Width is the most the column of text takes, and Inset the room around it.
	Width, Inset float32
	// UserWidth is the most a user's message takes of the column, in percent.
	UserWidth float32
	// Attach is how tall an attachment's card in the box is, and how wide an image's
	// (ADR-0025); AttachName is the most a file's name takes of its card.
	Attach, AttachName float32
}

// chat comes after the code's theme, whose colors the code blocks use, and the
// fonts, sizes and radii.
func chat(t *Tokens) Chat {
	c := t.Color
	heading := func(size float32, top, bottom float32) markdown.HeadingStyle {
		return markdown.HeadingStyle{Size: size, Weight: Semibold, Color: c.Text, Top: top, Bottom: bottom}
	}
	return Chat{
		Width: 760, Inset: Space(4), UserWidth: 85, Attach: Space(13), AttachName: Space(40),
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
