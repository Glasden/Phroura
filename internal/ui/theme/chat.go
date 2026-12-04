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
	// ResultMarkdown is what a subagent's result shows in on its card (ADR-0046):
	// Markdown's, in Small and TextSecondary, as the rest of a card's body.
	ResultMarkdown *markdown.Theme
	// UserMarkdown is what the user's messages show in on their Raised bubble, and
	// BlockMarkdown what a tool call's plan or prompt shows in on its Raised block,
	// in Small (ADR-0107): their code blocks lie on Stage, which tells them from
	// the Raised around them.
	UserMarkdown, BlockMarkdown *markdown.Theme
	// Width is the most the column of text takes on the screen, divided by the
	// window's zoom (ADR-0026), whatever the Chat's own (ADR-0029), and Inset the
	// room around it.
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
	// Added and Removed fill the lines of a change's difference that it adds and
	// takes away; AddedText and RemovedText are their marks and text.
	Added, Removed, AddedText, RemovedText ui.Color
	// DiffLines is the most lines of a change's difference that its item shows.
	DiffLines int
	// Shot is how tall a tile of an image the agent read is, under its segment's
	// line (ADR-0039), and ShotMost how many tiles show before the last says how
	// many more there are.
	Shot     float32
	ShotMost int
	// ChangeFiles is how many files a turn's card of changes lists before the rest
	// fold away (ADR-0039), and ChangeMark how big the square of its mark is.
	ChangeFiles int
	ChangeMark  float32
	// RecapMark is how big the square of a recap card's mark is, beside its word
	// (ADR-0119): the size of a line of it.
	RecapMark float32
	// TableLeast is the narrowest, in ems of its text, that a column of a reply's
	// table wraps to as the table narrows to the room it has, from Markdown's
	// TableMaxColumn; one that still doesn't fit scrolls sideways (ADR-0137).
	// TableShot is the widest a picture of a table lays it out, in DIPs,
	// TableShotPad the room around it in the picture, and TableShotScale its
	// pixels to a DIP.
	TableLeast, TableShot, TableShotPad, TableShotScale float32
	// AgentRows is how many subagents show under a line of the work, and how many
	// agents in a workflow's card, before the rest fold away (ADR-0044).
	AgentRows int
	// PopRows is how many rows the box's popup of commands, skills and files shows
	// before the rest scroll in it (ADR-0131).
	PopRows int
	// ShellLines is how many lines of a command's output the quick shell's panel shows
	// before the rest scrolls in it, at ShellLeading times the size of its text; ShellMost
	// is the most of what the box leaves of the Chat's height that the panel takes, the
	// list keeping the rest (ADR-0134).
	ShellLines              int
	ShellLeading, ShellMost float32
	// ResultLines is how many lines tall what a subagent reported shows on its
	// result card before the rest fold away, and ResultRows how many rows of a
	// workflow's result as an outline (ADR-0046); BriefLines how many lines of a
	// delegation's brief its card shows (ADR-0045). Label is how wide the column
	// of a card's contract labels is: what it may write, what checks it.
	ResultLines, ResultRows, BriefLines int
	Label                               float32
	// Mark is how big the agent's mark is over the box of a Chat with nothing in it
	// yet, MarkGap the room under it, and MarkColor its silhouette's color. The
	// agent's name stands to its right in MarkName, MarkNameColor, MarkNameGap from it.
	Mark, MarkGap, MarkNameGap float32
	MarkName                   TextStyle
	MarkColor, MarkNameColor   ui.Color
	// Ring is how big the context ring's square is (ADR-0038): an outline
	// RingLine thick around a pie RingInset inside it. The outline is RingBudget
	// up to the auto-compact threshold and RingBeyond past it, or all
	// RingBeyond while the usage is not known. The pie is the context used,
	// RingUsed, or RingNear within the last tenth before auto-compaction (never
	// the kiln red: nothing waits on the user).
	Ring, RingLine, RingInset                  float32
	RingBudget, RingBeyond, RingUsed, RingNear ui.Color
}

// chat comes after the code's theme, whose colors the code blocks use, and the
// fonts, sizes and radii.
func chat(t *Tokens) Chat {
	c := t.Color
	heading := func(size float32, top, bottom float32) markdown.HeadingStyle {
		return markdown.HeadingStyle{Size: size, Weight: Semibold, Color: c.Text, Top: top, Bottom: bottom}
	}
	md := &markdown.Theme{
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
		QuoteBar: c.Border, QuoteText: c.TextSecondary, QuoteBarWidth: 2 * t.Scale,
		Rule:                c.Hairline,
		CodeBlockBackground: c.Raised, CodeBlockBorder: c.Hairline, CodeBlockRadius: t.Radius.Md, CodeBlockPadding: .8,
		CodeColors:  t.Code.Theme,
		TableBorder: c.Hairline, TableHeader: c.StateHover, TableStripe: colorx.WithAlpha(c.StateHover, 0),
		// The widest a column grows before its cells wrap, mygo's own: the Chat narrows
		// it further as a table outgrows its room (ADR-0137).
		TableCellPadding: [2]float32{.6, .35}, TableMaxColumn: 24,
		Mark: colorx.WithAlpha(c.Warning, .22), Checkbox: c.Inverse,
	}
	result := *md
	result.FontSize, result.Text = t.Type.Small.Size, c.TextSecondary
	user := *md
	user.CodeBlockBackground = c.Stage
	block := user
	block.FontSize = t.Type.Small.Size
	return Chat{
		Markdown: md, ResultMarkdown: &result, UserMarkdown: &user, BlockMarkdown: &block,
		// Width is on the screen, at any zoom of the window's or the Chat's own.
		Width: 840, Inset: t.Space(4), UserWidth: 85, Attach: t.Space(13), AttachName: t.Space(40),
		Line: t.Height.Compact + t.Space(1), Indent: t.Icon.Small + t.Space(2),
		SegmentMost: .5, FadeHeight: t.Space(8),
		// The terminal island's, which the Chat lies on.
		Fade: t.TerminalIsland.Background, FadeClear: colorx.WithAlpha(t.TerminalIsland.Background, 0),
		// The terminal's green and red, as the diff view's (§5.4), tinted on Raised.
		Added: colorx.WithAlpha(t.Terminal.Colors.Green, .14), Removed: colorx.WithAlpha(t.Terminal.Colors.Red, .14),
		AddedText: t.Terminal.Colors.Green, RemovedText: t.Terminal.Colors.Red,
		DiffLines: 200,
		// Tall enough to tell one screenshot from another, low enough that a few
		// don't push the reply away; six fill the column's width.
		Shot: t.Space(24), ShotMost: 6,
		ChangeFiles: 3, ChangeMark: t.Space(8), RecapMark: t.Space(6),
		// A column narrower than eight characters breaks most of its words; past
		// that the table scrolls. A picture as wide as a wide screen's Chat, sharp
		// on a screen of twice the pixels.
		TableLeast: 8, TableShot: 1440, TableShotPad: t.Space(4), TableShotScale: 2,
		// A workflow's first phases at a glance, not a screen of them.
		AgentRows: 6, PopRows: 8,
		// A test run's failures and the summary under them, not a screen of its log; the
		// output's lines as the terminal spaces them.
		ShellLines: 14, ShellLeading: 1.4, ShellMost: .5,
		// The gist of a reply and of a brief, not the reply or the brief.
		ResultLines: 4, ResultRows: 6, BriefLines: 3, Label: t.Space(18),
		// Muted as the room around it: it says whose Chat it is, nothing waits on it.
		// Shape and name in one color read as one mark; the name half as tall as it.
		Mark: t.Space(16), MarkGap: t.Space(6), MarkNameGap: t.Space(4),
		MarkName:  TextStyle{Size: t.Type.Body.Size * 2, Weight: Semibold},
		MarkColor: c.TextMuted, MarkNameColor: c.TextMuted,
		// The size of an icon on the line. A pie, not an arc on a track: at this
		// size an arc reads as the spinner a working Chat shows.
		Ring: t.Icon.Medium, RingLine: 1.5 * t.Scale, RingInset: 1.75 * t.Scale,
		RingBudget: c.TextMuted, RingBeyond: c.Border, RingUsed: c.TextSecondary, RingNear: c.Warning,
	}
}
