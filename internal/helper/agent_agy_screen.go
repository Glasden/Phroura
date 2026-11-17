package helper

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

func agyRule(row string, cols int) bool {
	return cols > 0 && utf8.RuneCountInString(row) == cols && strings.Trim(row, "─") == ""
}

// tmux trims blank cells at the right, including the blank after an empty >.
func agyComposerFirst(row string) bool { return row == ">" || strings.HasPrefix(row, "> ") }

// agyComposerBox locates the nearest rules enclosing the cursor. Task rows and
// their third rule are outside these bounds and do not describe the composer.
func agyComposerBox(rows []string, cols, x, y int) (top, bottom int, ok bool) {
	if cols <= 0 || x < 0 || x >= cols || y < 0 || y >= len(rows) {
		return
	}
	if agyRule(rows[y], cols) {
		return
	}
	top, bottom = -1, -1
	for i := y - 1; i >= 0; i-- {
		if agyRule(rows[i], cols) {
			top = i
			break
		}
	}
	for i := y + 1; i < len(rows); i++ {
		if agyRule(rows[i], cols) {
			bottom = i
			break
		}
	}
	ok = top >= 0 && bottom > y && agyComposerFirst(rows[top+1])
	return
}

func agySpinner(rows []string, cols, top int) bool {
	for i := top - 1; i >= 0 && top-i <= 10; i-- {
		row := rows[i]
		if strings.TrimSpace(row) == "" || agyRule(row, cols) {
			break
		}
		r, size := utf8.DecodeRuneInString(row)
		if r < 0x2800 || r > 0x28ff || !strings.HasPrefix(row[size:], "  ") {
			continue
		}
		next, n := utf8.DecodeRuneInString(row[size+2:])
		if n > 0 && !unicode.IsSpace(next) {
			return true
		}
	}
	return false
}

var agyQuestion = regexp.MustCompile(`^Question [0-9]+/[0-9]+:`)

func (agyAgent) ReadScreenState(rows []string, cols, cursorX, cursorY int, cursorVisible bool) (state, waiting string) {
	if cursorVisible {
		top, _, ok := agyComposerBox(rows, cols, cursorX, cursorY)
		if !ok {
			return "", ""
		}
		if agySpinner(rows, cols, top) {
			return proto.StateRunning, ""
		}
		return proto.StateIdle, ""
	}
	// Only the last full-width rule can head an open-ended waiting dialog.
	last := -1
	for i, row := range rows {
		if agyRule(row, cols) {
			last = i
		}
	}
	if last < 0 {
		return "", ""
	}
	for _, row := range rows[last+1:] {
		if strings.TrimSpace(row) == "" {
			continue
		}
		switch {
		case strings.HasPrefix(row, "Requesting permission for:"):
			return proto.StateWaiting, proto.AgentWaitingPermission
		case agyQuestion.MatchString(row):
			return proto.StateWaiting, proto.AgentWaitingQuestion
		}
		break
	}
	return "", ""
}

func (agyAgent) EmptyChatComposer(rows []string, cols, cursorX, cursorY int) bool {
	if cursorX != 2 {
		return false
	}
	plain := make([]string, len(rows))
	for i, row := range rows {
		plain[i] = plainStyledRow(row)
	}
	top, bottom, ok := agyComposerBox(plain, cols, cursorX, cursorY)
	if !ok || cursorY != top+1 || bottom != cursorY+1 || agySpinner(plain, cols, top) {
		return false
	}
	marker, valid, cell := false, true, 0
	var text strings.Builder
	walkStyledRow(rows[cursorY], func(r rune, style screenCellStyle) {
		if cell == 0 {
			marker = r == '>' && style.colored && !style.bold
		} else {
			text.WriteRune(r)
			if !unicode.IsSpace(r) && !style.colored {
				valid = false
			}
		}
		cell++
	})
	tail := strings.TrimSpace(text.String())
	if !marker || !valid || strings.HasPrefix(tail, "/") || strings.HasPrefix(tail, "@") {
		return false
	}
	for i := bottom + 1; i < len(plain); i++ {
		if agyRule(plain[i], cols) {
			break
		}
		if i == bottom+1 && strings.HasPrefix(strings.TrimSpace(plain[i]), "> ") || strings.Contains(plain[i], " Navigate") {
			return false
		}
	}
	return true
}
