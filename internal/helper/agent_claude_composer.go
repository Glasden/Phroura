package helper

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Claude Code 2.1.322 draws its input box between two full-width rules, the upper one
// with a label let into it at times (claudeComposerTopRow). Its first row starts with
// this marker and a no-break space, further rows with two spaces.
const (
	claudeComposerMarker = "❯ "
	claudeComposerRule   = '─'
	// A box longer than this is not looked for: the walk from the cursor stops.
	maxClaudeComposerRows = 64
)

// ChatDraft reports text left in Claude's input box, which a paste would be appended
// to: Claude puts a prompt back there when its turn is interrupted before any output,
// and the user can have typed in the terminal. Only a box recognized for certain
// counts. Anything else, such as another input mode or a changed style, reports no
// draft, and the send goes as it did before this check existed.
//
// A draft is text in the default foreground. Dim or colored text is Claude's own: the
// suggestion it shows in an empty box. The cell under Claude's drawn cursor is inverse
// and decides nothing.
func (claudeAgent) ChatDraft(rows []string, cols, cursorY int) bool {
	first, last, ok := claudeComposerBox(rows, cols, cursorY)
	if !ok {
		return false
	}
	for i := first; i <= last; i++ {
		if claudeComposerText(rows[i]) {
			return true
		}
	}
	return false
}

var claudeImageChip = regexp.MustCompile(`\[Image #[0-9]+\]`)

// ChatImageChips counts non-dim image placeholders in a recognized input box.
// Joining its rows with a space also recognizes a placeholder wrapped at its space.
func (claudeAgent) ChatImageChips(rows []string, cols, cursorY int) (count int, ok bool) {
	first, last, ok := claudeComposerBox(rows, cols, cursorY)
	if !ok {
		return 0, false
	}
	text := make([]string, 0, last-first+1)
	for i := first; i <= last; i++ {
		var row strings.Builder
		cell := 0
		claudeStyledRow(rows[i], func(r rune, style claudeCellStyle) {
			cell++
			if cell > 2 && !style.dim {
				row.WriteRune(r)
			}
		})
		text = append(text, strings.TrimRightFunc(row.String(), unicode.IsSpace))
	}
	return len(claudeImageChip.FindAllStringIndex(strings.Join(text, " "), -1)), true
}

// claudeComposerBox returns the inclusive row bounds of the box containing the
// cursor, requiring its rules and the two-cell prefix on continuation rows.
func claudeComposerBox(rows []string, cols, cursorY int) (first, last int, ok bool) {
	if cols <= 0 || cursorY <= 0 || cursorY >= len(rows) {
		return 0, 0, false
	}
	first = -1
	for i := cursorY; i >= 0 && cursorY-i < maxClaudeComposerRows; i-- {
		plain := claudePlainRow(rows[i])
		if strings.HasPrefix(plain, claudeComposerMarker) {
			first = i
			break
		}
		if !claudeComposerContinuation(plain) {
			return 0, 0, false
		}
	}
	if first <= 0 || !claudeComposerTopRow(claudePlainRow(rows[first-1]), cols) {
		return 0, 0, false
	}
	last = -1
	for i := cursorY + 1; i < len(rows) && i-cursorY < maxClaudeComposerRows; i++ {
		plain := claudePlainRow(rows[i])
		if claudeComposerRuleRow(plain, cols) {
			last = i - 1
			break
		}
		if !claudeComposerContinuation(plain) {
			return 0, 0, false
		}
	}
	if last < 0 {
		return 0, 0, false
	}
	return first, last, true
}

// A row of the box below its first: empty, or indented as the first row's text is.
func claudeComposerContinuation(plain string) bool {
	return plain == "" || strings.HasPrefix(plain, "  ")
}

func claudeComposerRuleRow(plain string, cols int) bool {
	if utf8.RuneCountInString(plain) != cols {
		return false
	}
	for _, r := range plain {
		if r != claudeComposerRule {
			return false
		}
	}
	return true
}

// claudeComposerTopRow reports the rule above the box: a full one, or one with a label
// let into it as Ink draws a box's border text, the row still the pane's width. Claude
// 2.1.323 labels it " ultracode " (and its other mode tags) at the end, and " History
// 3/12 " near the start while the box shows a prompt from the history. At least one
// rule cell stays on each side, and spaces set the label off. A session's name can be
// the label, and the Go standard library has no character widths: tmux prints a wide
// character once and a combining one besides the character it joins, so the label's
// marks, format characters and variation selectors are taken as none or one cell,
// its other characters from U+1100 on, where the wide ones start, as one or two.
func claudeComposerTopRow(plain string, cols int) bool {
	if claudeComposerRuleRow(plain, cols) {
		return true
	}
	rule := string(claudeComposerRule)
	inner := strings.TrimLeft(plain, rule)
	label := strings.TrimRight(inner, rule)
	if len(inner) == len(plain) || len(label) == len(inner) ||
		!strings.HasPrefix(label, " ") || !strings.HasSuffix(label, " ") || strings.TrimSpace(label) == "" {
		return false
	}
	least := utf8.RuneCountInString(plain)
	most := least
	for _, r := range label {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc, unicode.Cf, unicode.Variation_Selector):
			least--
		case r >= 0x1100:
			most++
		}
	}
	return least <= cols && cols <= most
}

// claudePlainRow removes the SGR sequences of tmux capture-pane -e.
func claudePlainRow(row string) string {
	if !strings.Contains(row, "\x1b") {
		return row
	}
	var b strings.Builder
	claudeStyledRow(row, func(r rune, _ claudeCellStyle) { b.WriteRune(r) })
	return b.String()
}

type claudeCellStyle struct {
	dim, inverse, colored bool
}

// claudeComposerText reports a visible character in the default style after the row's
// two-cell prefix.
func claudeComposerText(row string) bool {
	cell, found := 0, false
	claudeStyledRow(row, func(r rune, style claudeCellStyle) {
		cell++
		if cell <= 2 || unicode.IsSpace(r) || r == ' ' {
			return
		}
		if !style.dim && !style.inverse && !style.colored {
			found = true
		}
	})
	return found
}

// claudeStyledRow walks a captured row, giving each character with the dim, inverse
// and foreground state its SGR sequences left. Other escape sequences end the row's
// styled reading by resetting nothing: tmux capture-pane -e writes only SGR (and
// hyperlinks, which carry no cell).
func claudeStyledRow(row string, visit func(r rune, style claudeCellStyle)) {
	var style claudeCellStyle
	for len(row) > 0 {
		if strings.HasPrefix(row, "\x1b[") {
			end := strings.IndexFunc(row[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
			if end < 0 {
				return
			}
			if row[2+end] == 'm' {
				style = claudeApplySGR(style, row[2:2+end])
			}
			row = row[2+end+1:]
			continue
		}
		if strings.HasPrefix(row, "\x1b]") {
			// OSC, ended by BEL or ST.
			end := strings.Index(row, "\x07")
			skip := 1
			if st := strings.Index(row, "\x1b\\"); st >= 0 && (end < 0 || st < end) {
				end, skip = st, 2
			}
			if end < 0 {
				return
			}
			row = row[end+skip:]
			continue
		}
		r, size := utf8.DecodeRuneInString(row)
		row = row[size:]
		if r == '\x1b' || unicode.IsControl(r) {
			continue
		}
		visit(r, style)
	}
}

func claudeApplySGR(style claudeCellStyle, params string) claudeCellStyle {
	if params == "" {
		return claudeCellStyle{}
	}
	fields := strings.FieldsFunc(params, func(r rune) bool { return r == ';' || r == ':' })
	for i := 0; i < len(fields); i++ {
		switch fields[i] {
		case "0", "":
			style = claudeCellStyle{}
		case "2":
			style.dim = true
		case "22":
			style.dim = false
		case "7":
			style.inverse = true
		case "27":
			style.inverse = false
		case "39":
			style.colored = false
		case "38", "48", "58":
			// Extended color: 5;n or 2;r;g;b follow.
			isForeground := fields[i] == "38"
			if i+1 < len(fields) && fields[i+1] == "5" {
				i += 2
			} else if i+1 < len(fields) && fields[i+1] == "2" {
				i += 4
			}
			if isForeground {
				style.colored = true
			}
		default:
			if n := fields[i]; len(n) == 2 && (n[0] == '3' || n[0] == '9') && n[1] >= '0' && n[1] <= '7' {
				style.colored = true
			}
		}
	}
	return style
}

// ChatShellComposer recognizes Claude's ! mode between the composer's rules,
// even when the shell command is empty and its cursor is hidden.
func (claudeAgent) ChatShellComposer(rows []string, cols int) bool {
	for i := 1; i+1 < len(rows); i++ {
		if !strings.HasPrefix(claudePlainRow(rows[i]), "!") || !claudeComposerTopRow(claudePlainRow(rows[i-1]), cols) {
			continue
		}
		for j := i + 1; j < len(rows) && j-i < maxClaudeComposerRows; j++ {
			line := claudePlainRow(rows[j])
			if claudeComposerRuleRow(line, cols) {
				return true
			}
			if !claudeComposerContinuation(line) {
				break
			}
		}
	}
	return false
}
