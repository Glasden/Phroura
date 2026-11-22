package helper

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

type styledCell struct {
	r     rune
	style screenCellStyle
}

func styledCells(row string) []styledCell {
	var cells []styledCell
	walkStyledRow(row, func(r rune, style screenCellStyle) { cells = append(cells, styledCell{r, style}) })
	return cells
}

type chatScreenQueueItem struct {
	text, when string
	truncated  bool
}

func chatQueueItem(text, when string, withdrawable, truncated bool) proto.ChatQueueItem {
	cut := chatCut(strings.ToValidUTF8(text, ""), proto.MaxChatQueueTextBytes)
	return proto.ChatQueueItem{Text: cut, When: when, Withdrawable: withdrawable, Truncated: truncated || len(cut) < len(text)}
}

// chatFullText finds the most recent sent text matching the screen, ignoring
// whitespace. A truncated prefix must identify a single normalized text.
func chatFullText(shown string, allowPrefix bool, sent []string) (string, bool) {
	want := withoutSpace(shown)
	if want == "" {
		return "", false
	}
	var latest, normalized string
	for i := len(sent) - 1; i >= 0; i-- {
		have := withoutSpace(sent[i])
		if !allowPrefix && have == want {
			return sent[i], true
		}
		if allowPrefix && strings.HasPrefix(have, want) {
			if normalized == "" {
				latest, normalized = sent[i], have
			} else if normalized != have {
				return "", false
			}
		}
	}
	return latest, normalized != ""
}

func withoutSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// chatComposerHolds reports that the input box ends with text, whitespace
// aside, or with the agent's placeholder for a collapsed long paste.
func chatComposerHolds(adapter chatSteerComposer, composer, text string) bool {
	want := withoutSpace(text)
	if want != "" && strings.HasSuffix(withoutSpace(composer), want) {
		return true
	}
	return adapter.ChatPastePlaceholder(strings.TrimRightFunc(composer, unicode.IsSpace))
}

// ---- run/chat/<pane_pid>.sent (§6.20): what serve sent with the chord.

const (
	maxChatSentEntries = 16
	maxChatSentBytes   = 1 << 20
)

type chatSentEntry struct {
	Text string `json:"text"`
	At   int64  `json:"at"`
}

// decodeChatSent reads the file's texts, oldest first; anything unreadable is none.
func decodeChatSent(data []byte) []string {
	var entries []chatSentEntry
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	texts := make([]string, 0, len(entries))
	for _, entry := range entries {
		if utf8.ValidString(entry.Text) && entry.Text != "" {
			texts = append(texts, entry.Text)
		}
	}
	return texts
}

// appendChatSent adds text to the file's content, keeping the newest 16 entries
// within 1 MiB.
func appendChatSent(data []byte, text string, at int64) []byte {
	var entries []chatSentEntry
	_ = json.Unmarshal(data, &entries)
	entries = append(entries, chatSentEntry{Text: text, At: at})
	for {
		if len(entries) > maxChatSentEntries {
			entries = entries[len(entries)-maxChatSentEntries:]
		}
		out, err := json.Marshal(entries)
		if err == nil && len(out) <= maxChatSentBytes {
			return out
		}
		if len(entries) <= 1 {
			return []byte("[]")
		}
		entries = entries[1:]
	}
}
