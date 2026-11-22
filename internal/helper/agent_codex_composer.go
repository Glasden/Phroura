package helper

import (
	"regexp"
	"strings"
	"unicode"
)

// Codex uses the terminal's reported background. tmux can restore that color
// after resetting the marker or placeholder style. Ultra's animation can also
// draw background-only cells after the placeholder. Keep other attributes.
var codexChatBackground = regexp.MustCompile(`\x1b\[(?:4[0-9]|10[0-7]|48;5;[0-9]{1,3}|48;2;[0-9]{1,3};[0-9]{1,3};[0-9]{1,3})m`)

// Ultra's marker changes indexed foreground color during its animation.
var codexChatUltraMarker = regexp.MustCompile(`^\x1b\[1m\x1b\[38;5;[0-9]{1,3}m»$`)

// Codex 0.167.0 shows this dim placeholder only while its composer is empty.
// A draft can have its cursor at column 2 and spell the same text, but is not
// dim. Both markers take one cell plus one space. Codex reserves the rightmost
// column and tmux capture-pane -e trims trailing spaces from the row.
func (codexAgent) EmptyChatComposer(rows []string, cols, cursorX, cursorY int) bool {
	if cursorY < 0 || cursorY >= len(rows) {
		return false
	}
	row := rows[cursorY]
	const placeholder = "Ask Codex to do anything"
	width := cols - cursorX - 1
	if cursorX != 2 || width <= 0 {
		return false
	}
	visible := strings.TrimRight(placeholder[:min(width, len(placeholder))], " ")
	row = strings.TrimRight(codexChatBackground.ReplaceAllString(row, ""), " ")
	hint := "\x1b[0m \x1b[2m" + visible + "\x1b[0m"
	marker, ok := strings.CutSuffix(row, hint)
	return ok && (marker == "\x1b[1m›" || codexChatUltraMarker.MatchString(marker))
}

const codexClearNotesFooter = "tab or esc to clear notes"

func codexPromptFooter(rows []string) bool {
	for _, row := range rows {
		if strings.HasPrefix(strings.TrimSpace(row), codexClearNotesFooter) ||
			strings.Contains(row, "Press enter to confirm or esc to cancel") ||
			strings.Contains(row, "enter to submit answer") {
			return true
		}
	}
	return false
}

// codexPromptNotes recognizes the short, visible notes field above its footer.
func codexPromptNotes(rows []string, cursorRow int) (string, bool) {
	if cursorRow < 0 || cursorRow+1 >= len(rows) ||
		!strings.HasPrefix(strings.TrimSpace(rows[cursorRow+1]), codexClearNotesFooter) {
		return "", false
	}
	return strings.CutPrefix(rows[cursorRow], "  › ")
}

// A visible follow-up header prohibits Escape even if its entries could not
// be parsed. Only the rows between the composer and running row count.
func codexTurnQueueVisible(rows []string, composerTop int) bool {
	for i := composerTop - 1; i >= 0 && composerTop-i <= maxCodexQueueScan; i-- {
		row := strings.TrimRightFunc(rows[i], unicode.IsSpace)
		if strings.HasPrefix(row, codexQueueTurnHeader) {
			return true
		}
		if codexRunningRow.MatchString(row) {
			break
		}
	}
	return false
}
