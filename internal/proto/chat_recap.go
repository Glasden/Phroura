package proto

import (
	"unicode"
	"unicode/utf8"
)

// What an agent's TUI shows and its record does not: Claude's prompt suggestion
// and Codex's recap, read from the screen (§6.13, ADR-0119).
const (
	MaxChatSuggestionBytes = 1024
	MaxChatRecapBytes      = 4096
)

// ChatSuggestion is the prompt Claude offers in its empty input box; Text empty
// when there is none.
type ChatSuggestion struct {
	Text string `json:"text,omitempty"`
}

func (s ChatSuggestion) Valid() bool { return validChatLine(s.Text, MaxChatSuggestionBytes) }

// ChatRecap is the catch-up Codex draws in its TUI, its Next line apart; Text
// empty when there is none.
type ChatRecap struct {
	Text      string `json:"text,omitempty"`
	Next      string `json:"next,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

func (r ChatRecap) Valid() bool {
	if r.Text == "" && (r.Next != "" || r.Truncated) {
		return false
	}
	return validChatLine(r.Text, MaxChatRecapBytes) && validChatLine(r.Next, MaxChatRecapBytes)
}

// validChatLine: valid UTF-8 within limit bytes, without control characters.
func validChatLine(s string, limit int) bool {
	if len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
