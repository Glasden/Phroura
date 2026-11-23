package helper

import (
	"regexp"
	"strconv"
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

// ChatComposerParked: the cursor is hidden on the input box's bottom line, as agy
// leaves it under the notice for a pasted GIF (ADR-0063). A panel or dialog opened
// over the box puts it elsewhere.
func (agyAgent) ChatComposerParked(pane chatReadyPane) bool {
	plain := pane.plainScreen()
	if plain == nil || plain.cursorVisible || plain.cursorX != 0 || plain.cursorY < 2 || plain.cursorY >= len(plain.rows) || !agyRule(plain.rows[plain.cursorY], plain.cols) {
		return false
	}
	for i := plain.cursorY - 1; i >= 0; i-- {
		if agyRule(plain.rows[i], plain.cols) {
			return i < plain.cursorY-1 && agyComposerFirst(plain.rows[i+1])
		}
	}
	return false
}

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
	spinner, _ := agyRunningArea(rows, cols, top)
	return spinner >= 0
}

// agyRunningArea finds the spinner above the composer. Queued rows can
// temporarily outlast it during a redraw, so also report their presence.
func agyRunningArea(rows []string, cols, top int) (spinner int, queueRows bool) {
	for i := top - 1; i >= 0 && top-i <= 10; i-- {
		row := rows[i]
		if strings.TrimSpace(row) == "" || agyRule(row, cols) {
			break
		}
		queueRows = queueRows || strings.HasPrefix(row, agyQueuePrefix)
		r, size := utf8.DecodeRuneInString(row)
		if r < 0x2800 || r > 0x28ff || !strings.HasPrefix(row[size:], "  ") {
			continue
		}
		next, n := utf8.DecodeRuneInString(row[size+2:])
		if n > 0 && !unicode.IsSpace(next) {
			return i, queueRows
		}
	}
	return -1, queueRows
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
		return agyScrolledWaitingState(rows, cols)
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
	return agyComposerPlaceholder(rows[cursorY]) && !agyComposerCompletion(plain, cols, bottom)
}

func agyComposerPlaceholder(row string) bool {
	marker, valid, cell := false, true, 0
	var text strings.Builder
	walkStyledRow(row, func(r rune, style screenCellStyle) {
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
	return marker && valid && !strings.HasPrefix(tail, "/") && !strings.HasPrefix(tail, "@")
}

func agyComposerCompletion(plain []string, cols, bottom int) bool {
	for i := bottom + 1; i < len(plain); i++ {
		if agyRule(plain[i], cols) {
			break
		}
		if i == bottom+1 && strings.HasPrefix(strings.TrimSpace(plain[i]), "> ") || strings.Contains(plain[i], " Navigate") {
			return true
		}
	}
	return false
}

// agy 1.5.9 lists what goes with the next message right above the composer's upper
// rule (ADR-0063): one row collapsed; expanded with Ctrl+O, a head, a row per file
// indented four cells and a row to collapse them. Under a sent message the line says
// "image(s)" instead, and a blank row always parts the transcript from the rule.
var (
	agyAttachedRow  = regexp.MustCompile(`^  ▸ 📎 ([0-9]+) media attached(?:\s|$)`)
	agyAttachedHead = regexp.MustCompile(`^  ▾ 📎 ([0-9]+) Media\(s\) attached$`)
)

const (
	agyAttachedCollapse = "  (ctrl+o to collapse)"
	// An expanded list longer than this is not looked through.
	maxAgyAttachedRows = 64
)

// agyComposerTop finds the composer's upper rule from the cursor up: the first
// full-width rule whose next row starts the composer. It also finds it from the
// hidden cursor agy leaves on the lower rule while a notice fills the composer.
func agyComposerTop(plain []string, cols, cursorY int) (int, bool) {
	if cols <= 0 || cursorY < 0 || cursorY >= len(plain) {
		return 0, false
	}
	for i := cursorY - 1; i >= 0; i-- {
		if agyRule(plain[i], cols) && agyComposerFirst(plain[i+1]) {
			return i, true
		}
	}
	return 0, false
}

func agyAttachedCount(digits string) (int, bool) {
	n, err := strconv.Atoi(digits)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// ChatImageChips counts the attachments agy shows waiting above its composer. A
// row that starts like an attachment row but reads otherwise, cut too narrow or
// changed, and a rule with nothing to see above it, are not recognized: neither
// the wait nor the draft check lets them by.
func (agyAgent) ChatImageChips(rows []string, cols, cursorY int) (count int, ok bool) {
	plain := make([]string, len(rows))
	for i, row := range rows {
		plain[i] = strings.TrimRight(plainStyledRow(row), " ")
	}
	top, ok := agyComposerTop(plain, cols, cursorY)
	if !ok || top == 0 {
		return 0, false
	}
	above := plain[top-1]
	if m := agyAttachedRow.FindStringSubmatch(above); m != nil {
		return agyAttachedCount(m[1])
	}
	if strings.HasPrefix(above, "  ▸ 📎") || strings.HasPrefix(above, "  ▾ 📎") {
		return 0, false
	}
	if above != agyAttachedCollapse {
		// The hint under the files cut short by a narrow pane: the files above it
		// can't be told from history.
		if cut := strings.TrimSuffix(above, "…"); len(cut) >= len("  (ctrl") && strings.HasPrefix(agyAttachedCollapse, cut) {
			return 0, false
		}
		return 0, true
	}
	for i := top - 2; i >= 0 && top-i <= maxAgyAttachedRows; i-- {
		if m := agyAttachedHead.FindStringSubmatch(plain[i]); m != nil {
			return agyAttachedCount(m[1])
		}
		if !strings.HasPrefix(plain[i], "    ") || strings.TrimSpace(plain[i]) == "" {
			return 0, false
		}
	}
	return 0, false
}

// ChatDraft reports attachments left waiting above the composer, which a send would
// carry along (ADR-0063). Attachment rows not recognized count as well.
func (a agyAgent) ChatDraft(rows []string, cols, cursorY int) bool {
	count, ok := a.ChatImageChips(rows, cols, cursorY)
	return !ok || count > 0
}
