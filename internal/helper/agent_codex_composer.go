package helper

import "regexp"

// Codex uses the terminal's reported background. tmux can restore that color
// after resetting the marker or placeholder style. Keep all other attributes.
var codexChatBackground = regexp.MustCompile(`\x1b\[(?:4[0-9]|10[0-7]|48;5;[0-9]{1,3}|48;2;[0-9]{1,3};[0-9]{1,3};[0-9]{1,3})m`)

// Codex 0.167.0 shows this dim placeholder only while its normal composer is
// empty. A draft can have its cursor at column 2 and spell the same text, but
// is not dim. The prompt marker takes one cell plus one space. tmux clips the
// placeholder to the remaining columns and renders its attributes with -e.
func (codexAgent) EmptyChatComposer(row string, cols, cursorX int) bool {
	const placeholder = "Ask Codex to do anything"
	if cursorX != 2 || cols <= cursorX {
		return false
	}
	visible := placeholder[:min(cols-cursorX, len(placeholder))]
	row = codexChatBackground.ReplaceAllString(row, "")
	return row == "\x1b[1m›\x1b[0m \x1b[2m"+visible+"\x1b[0m"
}
