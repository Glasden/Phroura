package helper

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	codexRecapMarker = "  ↳ Recap: "
	codexRecapIndent = "           "
)

func (codexAgent) ReadChatScreenRecap(pane chatReadyPane) proto.ChatRecap {
	if pane.cols < 13 || !pane.cursorVisible {
		return proto.ChatRecap{}
	}
	screen := pane.plainScreen()
	if screen == nil {
		return proto.ChatRecap{}
	}
	styles := newChatNoteScreen(pane.rows)
	top, ok := codexRecapComposer(pane, styles, screen.rows)
	if !ok || codexPromptFooter(screen.rows[top+1:]) {
		return proto.ChatRecap{}
	}
	bottom := top - 1
	for bottom >= 0 && strings.TrimSpace(screen.rows[bottom]) == "" {
		bottom--
	}
	for i := bottom; i >= 0; i-- {
		line := screen.rows[i]
		if chatNoteCellsConcealed(styles.cells(i)) {
			break
		}
		if first, found := strings.CutPrefix(line, codexRecapMarker); found {
			// The queue reader can report a prompt when it sees both a
			// running row and unexpected content above the composer.
			if _, running, _ := codexQueue(screen.rows, top); running {
				break
			}
			return codexRecap(first, screen.rows[i+1:bottom+1])
		}
		if !strings.HasPrefix(line, codexRecapIndent) || strings.TrimSpace(line) == "" {
			break
		}
	}
	return proto.ChatRecap{}
}

// Locate the composer to anchor a recap without using or changing the input
// checks that authorize keys and pastes.
func codexRecapComposer(pane chatReadyPane, screen chatNoteScreen, plain []string) (int, bool) {
	if pane.cursorY < 0 || pane.cursorY >= len(plain) {
		return 0, false
	}
	for i := pane.cursorY; i >= 0 && pane.cursorY-i < maxCodexComposerRows; i-- {
		cells := screen.cells(i)
		if chatNoteCellsConcealed(cells) {
			break
		}
		if len(cells) >= 2 && (cells[0].r == '›' || cells[0].r == '»') && cells[0].style.bold && cells[1].r == ' ' {
			if len(cells) > 2 && cells[2].style.dim &&
				(i != pane.cursorY || !codexRecapPlaceholder(cells, pane.cols, pane.cursorX)) {
				break
			}
			for j := pane.cursorY + 1; j < len(plain) && j-i < maxCodexComposerRows && strings.HasPrefix(plain[j], "  "); j++ {
				if chatNoteCellsConcealed(screen.cells(j)) {
					return 0, false
				}
			}
			return i, true
		}
		if !strings.HasPrefix(plain[i], "  ") {
			break
		}
	}
	return 0, false
}

func codexRecapPlaceholder(cells []chatNoteCell, cols, cursorX int) bool {
	const placeholder = "Ask Codex to do anything"
	width := cols - cursorX - 1
	if cursorX != 2 || width <= 0 {
		return false
	}
	visible := strings.TrimRight(placeholder[:min(width, len(placeholder))], " ")
	end := len(visible) + 2
	if len(cells) < end || cells[1] != (chatNoteCell{r: ' '}) {
		return false
	}
	marker := chatNoteStyle{bold: true}
	if cells[0].r == '»' {
		marker.colored, marker.indexedColor = true, true
	}
	if cells[0].style != marker {
		return false
	}
	for i, cell := range cells[2:end] {
		if cell.r != rune(visible[i]) || cell.style != (chatNoteStyle{dim: true}) {
			return false
		}
	}
	for _, cell := range cells[end:] {
		if cell != (chatNoteCell{r: ' '}) {
			return false
		}
	}
	return true
}

func codexRecap(first string, remaining []string) proto.ChatRecap {
	if strings.HasPrefix(first, "Next: ") {
		return proto.ChatRecap{}
	}
	body := []string{first}
	var next []string
	for _, row := range remaining {
		line := strings.TrimPrefix(row, codexRecapIndent)
		if next != nil {
			next = append(next, line)
		} else if text, ok := strings.CutPrefix(line, "Next: "); ok {
			next = []string{text}
		} else {
			body = append(body, line)
		}
	}
	text, action := joinChatScreenLines(body), joinChatScreenLines(next)
	if text == "" || !utf8.ValidString(text) || !utf8.ValidString(action) ||
		strings.ContainsFunc(text, unicode.IsControl) || strings.ContainsFunc(action, unicode.IsControl) {
		return proto.ChatRecap{}
	}
	return proto.ChatRecap{
		Text: chatCut(text, proto.MaxChatRecapBytes), Next: chatCut(action, proto.MaxChatRecapBytes),
		Truncated: len(text) > proto.MaxChatRecapBytes || len(action) > proto.MaxChatRecapBytes,
	}
}
