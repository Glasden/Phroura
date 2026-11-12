package view

import (
	"encoding/json"
	"regexp"
	"strings"

	"phroura/internal/textsafe"
)

// A workflow's result is what its script returned, as JSON, in a shape each script
// makes up and often cut short (ADR-0046). Its card reads it by the grammar alone,
// token by token, as an outline: a key's row each, an array's items after "- ",
// what nests a step in. Nothing here knows a field's name.

// chatOutlineMost is the most rows an outline reads: a 4 KiB result of numbers
// would be two thousand rows, more than anyone reads on a card.
const chatOutlineMost = 400

// chatOutlineRow is a row of a result's outline.
type chatOutlineRow struct {
	// depth is how far in the row lies, in steps of two characters. A row with dash,
	// an array's item, shows "- " a step out, so that the keys after an object's
	// first line up under it.
	depth int
	dash  bool
	// keyed says that the row is an object's member, key its key, which may be "".
	// value is a scalar's text: a string as it reads, cleaned (textsafe.Reading), a
	// number as written, true, false, null; "{}" or "[]" for an empty object or
	// array, "" for one whose rows follow. str says that value is a string's, which
	// folds to its first line.
	keyed      bool
	key, value string
	str        bool
}

// chatOutlineFrame is an object or an array the reading is in.
type chatOutlineFrame struct {
	obj bool
	// depth is that of the frame's rows.
	depth int
	// key is the key read whose value comes next, if keyed.
	key   string
	keyed bool
	// opened is the row that names the frame, -1 for none: an object that is an
	// array's item has no row of its own, dash going to its first row instead.
	opened int
	dash   bool
	rows   int
}

// chatOutline reads s as JSON as far as it goes, as the rows of its outline. ok says
// that s is an object or an array, whole or cut short: what starts as one and then
// breaks off into something else, as "[done] 3 agents ran", shows as text. cut says
// that the rows stop before s's value ends, as it was cut short or ran past
// chatOutlineMost.
//
// Where it was cut, the string it was cut in still shows as far as it went, a value's
// first line being what a folded row shows; a number cut there does not, as its
// digits may be only the first of it.
func chatOutline(s string) (rows []chatOutlineRow, cut, ok bool) {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	tok, err := d.Token()
	open, isDelim := tok.(json.Delim)
	if err != nil || !isDelim || open != '{' && open != '[' {
		return nil, false, false
	}
	// The items of an array at the top show their "- " at the left edge, a step out
	// from their rows.
	top := 0
	if open == '[' {
		top = 1
	}
	stack := []chatOutlineFrame{chatOutlineOpen(open, top, -1)}
	emit := func(r chatOutlineRow) {
		f := &stack[len(stack)-1]
		if f.dash {
			r.dash, f.dash = true, false
		}
		f.rows++
		rows = append(rows, r)
	}
	// number is the row of the last number read, -1 when the last value wasn't one.
	number := -1
	for len(stack) > 0 {
		if len(rows) >= chatOutlineMost {
			return rows, true, true
		}
		tok, err := d.Token()
		if err != nil {
			rest := chatOutlineNext(s[d.InputOffset():])
			if !chatOutlineCutHere(rest) {
				return nil, false, false
			}
			if number == len(rows)-1 && chatOutlineCutAt(rest) {
				rows = rows[:number]
			}
			f := &stack[len(stack)-1]
			if partial, ok := chatOutlinePartial(rest); ok && (!f.obj || f.keyed) {
				if f.obj {
					emit(chatOutlineRow{depth: f.depth, keyed: true, key: f.key, value: partial, str: true})
				} else {
					emit(chatOutlineRow{depth: f.depth, dash: true, value: partial, str: true})
				}
			}
			return rows, true, true
		}
		number = -1
		f := &stack[len(stack)-1]
		switch v := tok.(type) {
		case json.Delim:
			if v == '}' || v == ']' {
				chatOutlineClose(&rows, f, v)
				stack = stack[:len(stack)-1]
				continue
			}
			if f.obj {
				key := f.key
				f.keyed = false
				emit(chatOutlineRow{depth: f.depth, keyed: true, key: key})
				// An array under a key lies a step further in than an object
				// does: its items' "- " stands a step in from the key.
				depth := f.depth + 1
				if v == '[' {
					depth++
				}
				stack = append(stack, chatOutlineOpen(v, depth, len(rows)-1))
				continue
			}
			if v == '{' {
				// An array's item that is an object: its first row takes the dash.
				// It counts as a row of the array's, having none of its own.
				f.rows++
				g := chatOutlineOpen(v, f.depth, -1)
				g.dash = true
				stack = append(stack, g)
				continue
			}
			emit(chatOutlineRow{depth: f.depth, dash: true})
			stack = append(stack, chatOutlineOpen(v, f.depth+1, len(rows)-1))
		default:
			if f.obj && !f.keyed {
				key, _ := v.(string)
				f.key, f.keyed = textsafe.Line(key, 0), true
				continue
			}
			value, str := chatOutlineScalar(v)
			if _, ok := v.(json.Number); ok {
				number = len(rows)
			}
			if f.obj {
				f.keyed = false
				emit(chatOutlineRow{depth: f.depth, keyed: true, key: f.key, value: value, str: str})
			} else {
				emit(chatOutlineRow{depth: f.depth, dash: true, value: value, str: str})
			}
		}
	}
	return rows, false, true
}

// chatOutlineOpen is the frame of an object or an array that opened, its rows at
// depth, named by row opened.
func chatOutlineOpen(open json.Delim, depth, opened int) chatOutlineFrame {
	return chatOutlineFrame{obj: open == '{', depth: depth, opened: opened}
}

// chatOutlineClose ends frame f, which close closed: one with no rows shows as
// empty, on the row that names it or else on a row of its own.
func chatOutlineClose(rows *[]chatOutlineRow, f *chatOutlineFrame, close json.Delim) {
	if f.rows > 0 {
		return
	}
	empty := "[]"
	if close == '}' {
		empty = "{}"
	}
	if f.opened >= 0 {
		(*rows)[f.opened].value = empty
		return
	}
	// An array's item, after its dash; else the value at the top, at the left edge.
	depth := f.depth
	if !f.dash {
		depth = 0
	}
	*rows = append(*rows, chatOutlineRow{depth: depth, dash: f.dash, value: empty})
}

// The marks of a cut: Claude Code's, on a line of its own after the 8000 characters
// it keeps of a background task's result, and the one the card adds to a result the
// helper cut (proto.ChatTask.ResultTruncated).
const (
	chatOutlineClaudeCut = "\n... (truncated "
	chatOutlineCardCut   = "…"
)

// chatOutlineNext is where the token the decoder could not read begins, from where
// the decoder stands: past the colon or the comma before it, which encoding/json
// has read since Go 1.25 (json/v2 beneath it) and had not before.
func chatOutlineNext(rest string) string {
	t := strings.TrimLeft(rest, " \t\r\n")
	if strings.HasPrefix(t, ":") || strings.HasPrefix(t, ",") {
		return strings.TrimLeft(t[1:], " \t\r\n")
	}
	return rest
}

// chatOutlineCutAt says that rest, what follows a token, is where the JSON was cut:
// nothing, or a mark of a cut.
func chatOutlineCutAt(rest string) bool {
	return rest == "" || strings.HasPrefix(rest, chatOutlineCardCut) || strings.HasPrefix(rest, chatOutlineClaudeCut) ||
		strings.HasPrefix(strings.TrimLeft(rest, " \t\r\n"), "... (truncated ")
}

// chatOutlineCutHere says that the token the decoder could not read, which rest
// starts with, broke off where the JSON was cut, rather than being no JSON at all:
// a string, a literal or a number running into the end or a mark of a cut.
func chatOutlineCutHere(rest string) bool {
	if chatOutlineCutAt(rest) || strings.HasPrefix(rest, `"`) {
		return true
	}
	if i := strings.Index(rest, chatOutlineClaudeCut); i >= 0 {
		rest = rest[:i]
	}
	rest = strings.TrimSuffix(rest, chatOutlineCardCut)
	for _, lit := range []string{"true", "false", "null"} {
		if strings.HasPrefix(lit, rest) {
			return true
		}
	}
	return strings.Trim(rest, "-+.0123456789eE") == ""
}

// chatOutlineHighSurrogate is an escape of the first half of a surrogate pair, at the
// end of a string.
var chatOutlineHighSurrogate = regexp.MustCompile(`\\u[dD][89abAB][0-9a-fA-F]{2}$`)

// chatOutlinePartial is the string that rest starts, cut short, as far as it can be
// read: its escapes undone up to one cut in two, cleaned, its line breaks as they
// were. A raw line break ends it, being no part of a JSON string: Claude Code's mark
// of the cut follows. ok is false when rest starts no string.
func chatOutlinePartial(rest string) (string, bool) {
	body, found := strings.CutPrefix(rest, `"`)
	if !found {
		return "", false
	}
	if i := strings.IndexByte(body, '\n'); i >= 0 {
		body = body[:i]
	}
	body = strings.TrimSuffix(body, chatOutlineCardCut)
	// An escape cut in two takes at most the 11 bytes of `\ud83d\ude0`.
	for k := 0; k <= min(len(body), 11); k++ {
		head := body[:len(body)-k]
		// A pair's first half alone would read as U+FFFD: the pair was cut.
		if chatOutlineHighSurrogate.MatchString(head) {
			continue
		}
		var v string
		if json.Unmarshal([]byte(`"`+head+`"`), &v) == nil {
			return textsafe.Reading(v) + chatOutlineCardCut, true
		}
	}
	return "", false
}

// chatOutlineScalar is the text of a scalar the decoder read, and whether it is a
// string's.
func chatOutlineScalar(v json.Token) (string, bool) {
	switch v := v.(type) {
	case string:
		return textsafe.Reading(v), true
	case json.Number:
		return v.String(), false
	case bool:
		if v {
			return "true", false
		}
		return "false", false
	}
	return "null", false
}

// chatOutlineLead is what a row shows before its value: its indent, its dash, its
// key and ":". It never ends in a space: a text's trailing space takes no room as it
// lays out, and "- " before a value would read as "-value", ": " as ":value" or end
// in an ellipsis. The space after the dash or the colon starts the value
// (chatOutlineValue).
func chatOutlineLead(r chatOutlineRow) string {
	var b strings.Builder
	depth := r.depth
	if r.dash {
		depth--
	}
	b.WriteString(strings.Repeat("  ", max(depth, 0)))
	if r.dash {
		b.WriteString("-")
	}
	if r.keyed {
		if r.dash {
			b.WriteString(" ")
		}
		b.WriteString(r.key)
		b.WriteString(":")
	}
	return b.String()
}

// chatOutlineFirst is the first line of a value, as a folded row shows it.
func chatOutlineFirst(value string) string {
	first, _, _ := strings.Cut(value, "\n")
	return textsafe.Line(first, 0)
}

// chatOutlineValue is a row's value as it shows after its lead: folded, a string's
// first line; after a key or a dash, past a space.
func chatOutlineValue(r chatOutlineRow, folded bool) string {
	v := r.value
	if folded && r.str {
		v = chatOutlineFirst(v)
	}
	if (r.keyed || r.dash) && v != "" {
		v = " " + v
	}
	return v
}
