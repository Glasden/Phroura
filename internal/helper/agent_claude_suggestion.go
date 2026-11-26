package helper

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

func (claudeAgent) ChatSuggestionIdle(env Env, cache *agentStateCache, pid int, record string) bool {
	row, state, config, start := readClaudeProcessState(env, pid)
	if state != proto.StateIdle || *row.Status != "idle" {
		return false
	}
	// Use the same cached choice as snapshots without changing which record
	// later sends will resolve.
	_, current := row.transcript(env, cache, config, start, pid, false)
	return chatSameRecordFile(current, record)
}

func (claudeAgent) ReadChatScreenSuggestion(pane chatReadyPane) proto.ChatSuggestion {
	if pane.inMode || pane.dead {
		return proto.ChatSuggestion{}
	}
	screen := newChatNoteScreen(pane.rows)
	first, last, ok := claudeSuggestionBox(screen, pane.cols, pane.cursorY)
	if !ok {
		return proto.ChatSuggestion{}
	}
	lines := make([]string, 0, last-first+1)
	seenText := false
	for row := first; row <= last; row++ {
		if !utf8.ValidString(pane.rows[row]) {
			return proto.ChatSuggestion{}
		}
		cells := screen.cells(row)
		if chatNoteCellsConcealed(cells) {
			return proto.ChatSuggestion{}
		}
		var line strings.Builder
		for i := 2; i < len(cells); i++ {
			cell := cells[i]
			if !unicode.IsSpace(cell.r) {
				cursor := !seenText && cell.style.inverse && i+1 < len(cells) &&
					cells[i+1].style.dim && !unicode.IsSpace(cells[i+1].r)
				if !cell.style.dim && !cell.style.colored && !cursor {
					return proto.ChatSuggestion{}
				}
				seenText = true
			}
			line.WriteRune(cell.r)
		}
		lines = append(lines, line.String())
	}
	text := joinChatScreenLines(lines)
	for _, prefix := range []string{
		`Try "`, "Message @", "Taking your message back", "Press up to ", "Press Enter to edit ",
		"Resend your message to try again", "Run /rewind to go back",
	} {
		if strings.HasPrefix(text, prefix) {
			return proto.ChatSuggestion{}
		}
	}
	suggestion := proto.ChatSuggestion{Text: text}
	if !suggestion.Valid() {
		return proto.ChatSuggestion{}
	}
	return suggestion
}

// A styled ordinary-space marker may inherit its foreground across rows.
// Keep that recognition local to the suggestion reader.
func claudeSuggestionBox(screen chatNoteScreen, cols, cursorY int) (first, last int, ok bool) {
	rows := screen.rows
	if cols <= 0 || cursorY <= 0 || cursorY >= len(rows) {
		return 0, 0, false
	}
	first = -1
	for i := cursorY; i >= 0 && cursorY-i < maxClaudeComposerRows; i-- {
		plain := plainStyledRow(rows[i])
		if strings.HasPrefix(plain, claudeComposerMarker) {
			first = i
			break
		}
		// Ink also draws the composer marker with an ordinary space when
		// styled. Require its foreground style to distinguish a menu arrow.
		if strings.HasPrefix(plain, "❯ ") && screen.cells(i)[0].style.colored {
			first = i
			break
		}
		if !claudeComposerContinuation(plain) {
			return 0, 0, false
		}
	}
	if first <= 0 || !claudeComposerTopRow(plainStyledRow(rows[first-1]), cols) {
		return 0, 0, false
	}
	last = -1
	for i := cursorY + 1; i < len(rows) && i-cursorY < maxClaudeComposerRows; i++ {
		plain := plainStyledRow(rows[i])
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

func joinChatScreenLines(lines []string) string {
	var text strings.Builder
	var previous rune
	for _, line := range lines {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		if line == "" {
			continue
		}
		first, _ := utf8.DecodeRuneInString(line)
		if text.Len() > 0 && !(wideTerminalRune(previous) && wideTerminalRune(first)) {
			text.WriteByte(' ')
		}
		text.WriteString(line)
		previous, _ = utf8.DecodeLastRuneInString(line)
	}
	return strings.TrimSpace(text.String())
}
