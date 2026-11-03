package helper

import (
	"bytes"
	"errors"
	"phroura/internal/proto"
	"regexp"
	"strconv"
	"strings"
)

var setupNotifyKey = regexp.MustCompile(`^(notify|"(?:\\.|[^"\\])*"|'[^']*')\s*([=.])`)
var setupNotifyTable = regexp.MustCompile(`^\[\[?\s*(notify|"(?:\\.|[^"\\])*"|'[^']*')\s*[.\]]`)
var setupNotifyArray = regexp.MustCompile(`(?s)^\s*(?:notify|"(?:\\.|[^"\\])*"|'[^']*')\s*=\s*\[\s*("(?:\\.|[^"\\])*"|'[^']*')\s*,\s*("(?:\\.|[^"\\])*"|'[^']*')\s*,\s*("(?:\\.|[^"\\])*"|'[^']*')\s*,?\s*\]\s*$`)

func setupTOMLString(text string) (string, error) {
	if text[0] == '\'' {
		return text[1 : len(text)-1], nil
	}
	return strconv.Unquote(text)
}

func setupTOMLIsNotify(key string) (bool, error) {
	if key == "notify" {
		return true, nil
	}
	decoded, err := setupTOMLString(key)
	if err != nil {
		return false, errors.New(proto.SetupMessageInvalidTarget)
	}
	return decoded == "notify", nil
}

// Track only strings, comments and array/inline-table boundaries so a line
// inside a multiline value cannot be mistaken for a top-level key or table.
// This is a text splice, not a TOML decoder or reserializer.
type setupTOMLState struct {
	quote  byte
	triple bool
	depth  int
}

func (s setupTOMLState) clear() bool { return s.quote == 0 && s.depth == 0 }

func (s *setupTOMLState) line(line string) (string, error) {
	var clean strings.Builder
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if s.quote != 0 {
			clean.WriteByte(ch)
			if ch == '\\' && s.quote == '"' {
				if i+1 < len(line) {
					i++
					clean.WriteByte(line[i])
				}
				continue
			}
			if ch == s.quote {
				if !s.triple {
					s.quote = 0
				} else if i+2 < len(line) && line[i+1] == ch && line[i+2] == ch {
					// Up to two quotes may end the value right before
					// the closing three: """a""""" holds a"".
					n := 3
					for n < 5 && i+n < len(line) && line[i+n] == ch {
						n++
					}
					clean.WriteString(line[i+1 : i+n])
					i += n - 1
					s.quote, s.triple = 0, false
				}
			}
			continue
		}
		if ch == '#' {
			break
		}
		clean.WriteByte(ch)
		switch ch {
		case '\'', '"':
			s.quote = ch
			if i+2 < len(line) && line[i+1] == ch && line[i+2] == ch {
				s.triple = true
				clean.WriteString(line[i+1 : i+3])
				i += 2
			}
		case '[', '{':
			s.depth++
		case ']', '}':
			s.depth--
			if s.depth < 0 {
				return "", errors.New(proto.SetupMessageInvalidTarget)
			}
		}
	}
	if s.quote != 0 && !s.triple {
		return "", errors.New(proto.SetupMessageInvalidTarget)
	}
	return clean.String(), nil
}

// utf8BOM may start a file saved by some Windows editors; it is not part
// of the first line's text.
var utf8BOM = []byte("\xef\xbb\xbf")

func setupCodexNotify(old []byte, helper string) ([]byte, error) {
	next, _, err := setupCodexNotifyAt(old, helper)
	return next, err
}

// The offset is into old, not the output: previews and writes share the
// exact insertion decision even when identical text occurs inside a string.
func setupCodexNotifyAt(old []byte, helper string) ([]byte, int, error) {
	state := setupTOMLState{}
	insert := len(old)
	var notify strings.Builder
	collecting, found := false, false
	top := true
	start := 0
	if bytes.HasPrefix(old, utf8BOM) {
		start = len(utf8BOM)
	}
	for offset := start; offset < len(old); {
		end := bytes.IndexByte(old[offset:], '\n')
		if end < 0 {
			end = len(old)
		} else {
			end += offset + 1
		}
		line := string(old[offset:end])
		trimmed := strings.TrimSpace(line)
		if state.clear() {
			if strings.HasPrefix(trimmed, "[") {
				if top {
					insert = offset
				}
				top = false
				if table := setupNotifyTable.FindStringSubmatch(trimmed); len(table) != 0 {
					isNotify, err := setupTOMLIsNotify(table[1])
					if err != nil {
						return nil, -1, err
					}
					if isNotify {
						return nil, -1, errSetupConflict
					}
				}
			}
			key := setupNotifyKey.FindStringSubmatch(trimmed)
			if top && len(key) != 0 {
				isNotify, err := setupTOMLIsNotify(key[1])
				if err != nil {
					return nil, -1, err
				}
				if !isNotify {
					key = nil
				}
			}
			if top && len(key) != 0 {
				if key[2] != "=" {
					return nil, -1, errSetupConflict
				}
				if found {
					return nil, -1, errSetupConflict
				}
				found, collecting = true, true
			}
		}
		clean, err := state.line(line)
		if err != nil {
			if collecting {
				return nil, -1, errSetupConflict
			}
			return nil, -1, err
		}
		if collecting {
			notify.WriteString(clean)
			notify.WriteByte('\n')
			if state.clear() {
				collecting = false
			}
		}
		offset = end
	}
	if !state.clear() {
		if found {
			return nil, -1, errSetupConflict
		}
		return nil, -1, errors.New(proto.SetupMessageInvalidTarget)
	}
	if found {
		parts := setupNotifyArray.FindStringSubmatch(notify.String())
		if len(parts) != 4 {
			return nil, -1, errSetupConflict
		}
		want := []string{helper, "hook", "codex"}
		for i, text := range parts[1:] {
			value, err := setupTOMLString(text)
			if err != nil || value != want[i] {
				return nil, -1, errSetupConflict
			}
		}
		return old, -1, nil
	}
	newline := "\n"
	if setupNewline(old) == "\r\n" {
		newline = "\r\n"
	}
	quoted := setupJSONEncode(helper)
	line := "notify = [" + string(quoted) + `, "hook", "codex"]` + newline
	next := bytes.Clone(old[:insert])
	if len(next) > start && next[len(next)-1] != '\n' {
		next = append(next, newline...)
	}
	next = append(next, line...)
	return append(next, old[insert:]...), insert, nil
}
