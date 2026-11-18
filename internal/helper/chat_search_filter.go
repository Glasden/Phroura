package helper

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

type searchPrefilter struct {
	needle        []byte
	asciiFold     bool
	longS, kelvin bool
	assemble      [][]byte
	foldMarker    bool
	folded        []byte
}

func newSearchPrefilter(reader chatReader, text string, all bool) searchPrefilter {
	var f searchPrefilter
	var markers []string
	// These record types can assemble text across JSON fields or generate
	// visible content. Parse them even when a literal fragment is absent.
	switch reader.(type) {
	case claudeAgent, claudeSubagentChat:
		markers = []string{"user", "queued_command", "local_command"}
		if all {
			markers = append(markers, "tool_use")
		}
	case codexAgent:
		markers = []string{"item_completed"}
		if all {
			markers = append(markers, "response_item")
		}
	case agyAgent:
		if all {
			// This JSON field name is matched case-insensitively by the adapter.
			markers = []string{"tool_calls"}
			f.foldMarker = true
		}
	default:
		return f
	}
	for _, marker := range markers {
		f.assemble = append(f.assemble, []byte(`"`+marker+`"`))
	}
	fragment := searchLiteralFragment(text)
	f.needle = []byte(strings.ToLower(fragment))
	f.asciiFold = strings.ContainsFunc(fragment, func(r rune) bool {
		return r < utf8.RuneSelf && unicode.IsLetter(r)
	})
	f.longS = f.foldMarker || bytes.Contains(f.needle, []byte("s"))
	f.kelvin = bytes.Contains(f.needle, []byte("k"))
	return f
}

// Keep a fragment that stays literal in ordinary JSON strings. Also leave
// out '/' (JSON permits \/) and ASCII HTML characters (Go escapes them).
// Non-ASCII runes with case variants end the fragment.
func searchLiteralFragment(text string) string {
	best, start := "", 0
	for at, r := range text {
		if r == '"' || r == '\\' || r == '/' || r == '<' || r == '>' || r == '&' ||
			unicode.IsSpace(r) || r >= utf8.RuneSelf && unicode.SimpleFold(r) != r {
			if at-start > len(best) {
				best = text[start:at]
			}
			start = at + utf8.RuneLen(r)
		}
	}
	if len(text)-start > len(best) {
		return text[start:]
	}
	return best
}

func (f *searchPrefilter) possible(raw []byte) bool {
	// This also catches escapes inside encoded JSON strings, as used by Codex.
	if bytes.Contains(raw, []byte(`\u`)) ||
		f.longS && bytes.Contains(raw, []byte("ſ")) || f.kelvin && bytes.Contains(raw, []byte("K")) {
		return true
	}
	if bytes.Contains(raw, f.needle) {
		return true
	}
	for _, marker := range f.assemble {
		if bytes.Contains(raw, marker) {
			return true
		}
	}
	if !f.asciiFold && !f.foldMarker {
		return false
	}
	// ASCII folding leaves stable UTF-8 runes byte-identical and lets the
	// fragment search use bytes.Contains even on large records.
	if cap(f.folded) < len(raw) {
		f.folded = make([]byte, len(raw))
	}
	folded := f.folded[:len(raw)]
	for i, b := range raw {
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		folded[i] = b
	}
	if f.foldMarker && bytes.Contains(folded, f.assemble[0]) {
		return true
	}
	return bytes.Contains(folded, f.needle)
}
