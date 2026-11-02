package theme

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"glaterm/internal/ui/theme/colorx"
)

// Code is what the file viewer and the diff view draw code with
// (docs/DESIGN.md §9.11.3, §9.8).
type Code struct {
	// Theme is the editor's theme: every field set, so that none falls
	// back to the editor's own colors (AGENTS.md invariant 9). The editor
	// tells a changed theme by its pointer, which stays the same while
	// the tokens do (Resolve caches them).
	Theme *editor.Theme
	// DiffTheme is Theme for the diff view's body (§9.8), its changes in
	// the terminal's green and red (§5.4), which the viewer mixes with
	// Stage to tint the lines.
	DiffTheme *editor.Theme
	// Target fills the line a link or file.open went to, fading to
	// TargetRest (§9.11.3).
	Target, TargetRest ui.Color
	// Hidden fills the placeholders of characters that do not show, as
	// bidirectional controls (§9.11.3).
	Hidden ui.Color
}

// codeTheme maps §5.4's terminal colors onto the editor's kinds of tokens.
// Most of the text keeps the
// terminal's foreground: a few kinds take a color, so that the code reads
// as quietly as the rest of the window (principle 1). It lies on Stage,
// inset in the island, as the terminal does: §5.4 is made for it.
func codeTheme(c Colors, tc TerminalColors) *editor.Theme {
	a := colorx.WithAlpha
	th := &editor.Theme{
		Background:        c.Stage,
		Text:              tc.Foreground,
		LineNumber:        c.TextMuted,
		ActiveLineNumber:  c.TextSecondary,
		ActiveLine:        lineRest(c),
		Selection:         c.Selection,
		InactiveSelection: a(c.Selection, float64(c.Selection.A)/255/2),
		Cursor:            c.Text,
		MatchingBracket:   c.Border,
		Match:             a(c.Warning, .22),
		CurrentMatch:      a(c.Warning, .45),
		Occurrence:        c.StateActive,
		IndentGuide:       c.Hairline,
		ActiveIndentGuide: c.Border,
		WrapGuide:         c.Hairline,
		Whitespace:        a(c.TextMuted, .45),
		Error:             c.Danger,
		Warning:           c.Warning,
		Info:              c.Info,
		Hint:              c.TextMuted,
		// git's colors (§9.8): M is Warning there too.
		Added:    c.Success,
		Deleted:  c.Danger,
		Modified: c.Warning,
	}
	set := func(color ui.Color, kinds ...editor.TokenKind) {
		for _, k := range kinds {
			th.Tokens[k].Color = color
		}
	}
	set(tc.Foreground, editor.TokenText, editor.TokenVariable, editor.TokenProperty)
	set(c.TextSecondary, editor.TokenOperator, editor.TokenPunctuation)
	set(tc.Magenta, editor.TokenKeyword)
	set(tc.Yellow, editor.TokenType, editor.TokenAttribute)
	set(tc.Blue, editor.TokenFunction, editor.TokenHeading)
	set(tc.Green, editor.TokenString, editor.TokenCode, editor.TokenInserted)
	set(tc.Red, editor.TokenConstant, editor.TokenNumber, editor.TokenTag, editor.TokenDeleted)
	set(tc.Cyan, editor.TokenEscape, editor.TokenRegexp, editor.TokenMeta, editor.TokenLink)
	set(tc.BrightBlack, editor.TokenComment)
	set(c.Danger, editor.TokenInvalid)
	set(tc.Foreground, editor.TokenEmphasis, editor.TokenStrong)
	th.Tokens[editor.TokenHeading].Bold = true
	th.Tokens[editor.TokenStrong].Bold = true
	th.Tokens[editor.TokenEmphasis].Italic = true
	return th
}

// lineRest marks a line at rest, the caret's or the one a link went to:
// StateHover's color, fainter, so that §5.4's red stays at 4.5:1 over
// Stage (StateHover itself leaves it at 4.47).
func lineRest(c Colors) ui.Color { return colorx.WithAlpha(c.StateHover, .035) }

func code(c Colors, tc TerminalColors) Code {
	th := codeTheme(c, tc)
	diff := *th
	diff.Added, diff.Deleted = tc.Green, tc.Red
	return Code{
		Theme:      th,
		DiffTheme:  &diff,
		Target:     c.StateActive,
		TargetRest: lineRest(c),
		Hidden:     colorx.WithAlpha(c.Warning, .22),
	}
}
