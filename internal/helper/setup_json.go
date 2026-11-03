package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

// jsonSpan records byte positions only; original values are never reserialized.
// member starts at an object key, start at its value. Array members use start.
type jsonSpan struct {
	start, end, member int
	kind               byte
	key                string
	children           []*jsonSpan
}

func scanSetupJSON(data []byte) (*jsonSpan, error) {
	if !json.Valid(data) {
		return nil, errors.New(proto.SetupMessageInvalidTarget)
	}
	i := 0
	space := func() {
		for i < len(data) && strings.ContainsRune(" \t\r\n", rune(data[i])) {
			i++
		}
	}
	var scan func() *jsonSpan
	stringEnd := func() {
		i++
		for i < len(data) {
			c := data[i]
			i++
			if c == '\\' {
				i++
			} else if c == '"' {
				break
			}
		}
	}
	scan = func() *jsonSpan {
		space()
		n := &jsonSpan{start: i, member: i, kind: data[i]}
		switch data[i] {
		case '{', '[':
			close := byte(']')
			if data[i] == '{' {
				close = '}'
			}
			i++
			space()
			for data[i] != close {
				member := i
				key := ""
				if n.kind == '{' {
					begin := i
					stringEnd()
					_ = json.Unmarshal(data[begin:i], &key)
					space()
					i++
				}
				child := scan()
				child.member, child.key = member, key
				n.children = append(n.children, child)
				space()
				if data[i] != ',' {
					break
				}
				i++
				space()
			}
			i++
		case '"':
			stringEnd()
		default:
			for i < len(data) && !strings.ContainsRune(" \t\r\n,]}", rune(data[i])) {
				i++
			}
		}
		n.end = i
		return n
	}
	return scan(), nil
}

func (n *jsonSpan) get(key string) *jsonSpan {
	if n != nil {
		for _, c := range n.children {
			if c.key == key {
				return c
			}
		}
	}
	return nil
}
func (n *jsonSpan) unique(recursive bool) bool {
	if n == nil {
		return true
	}
	seen := map[string]bool{}
	for _, c := range n.children {
		if n.kind == '{' {
			if seen[c.key] {
				return false
			}
			seen[c.key] = true
		}
		if recursive && !c.unique(true) {
			return false
		}
	}
	return true
}

type setupEdit struct {
	start, end int
	text       []byte
}

func setupEdits(old []byte, edits []setupEdit) []byte {
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var out []byte
	pos := 0
	for _, e := range edits {
		out = append(out, old[pos:e.start]...)
		out = append(out, e.text...)
		pos = e.end
	}
	return append(out, old[pos:]...)
}
func setupJSONEqual(a, b []byte) bool {
	var av, bv any
	// UseNumber avoids treating distinct large integer values as equal.
	da, db := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	da.UseNumber()
	db.UseNumber()
	return da.Decode(&av) == nil && db.Decode(&bv) == nil && reflect.DeepEqual(setupJSONNumbers(av), setupJSONNumbers(bv))
}

// JSON numbers compare by decimal value, without float64 rounding. Very
// large exponents stay lexical; they cannot equal our small fixed timeout.
func setupJSONNumbers(v any) any {
	switch value := v.(type) {
	case map[string]any:
		for k, child := range value {
			value[k] = setupJSONNumbers(child)
		}
	case []any:
		for i, child := range value {
			value[i] = setupJSONNumbers(child)
		}
	case json.Number:
		text := strings.ToLower(string(value))
		mantissa, exponent, hasExponent := strings.Cut(text, "e")
		scale := int64(0)
		if hasExponent {
			var err error
			scale, err = strconv.ParseInt(exponent, 10, 32)
			if err != nil {
				return value
			}
		}
		negative := strings.HasPrefix(mantissa, "-")
		mantissa = strings.TrimPrefix(mantissa, "-")
		if i := strings.IndexByte(mantissa, '.'); i >= 0 {
			scale -= int64(len(mantissa) - i - 1)
			mantissa = mantissa[:i] + mantissa[i+1:]
		}
		mantissa = strings.TrimLeft(mantissa, "0")
		if mantissa == "" {
			return json.Number("0")
		}
		trimmed := strings.TrimRight(mantissa, "0")
		scale += int64(len(mantissa) - len(trimmed))
		sign := ""
		if negative {
			sign = "-"
		}
		return json.Number(sign + trimmed + "e" + strconv.FormatInt(scale, 10))
	}
	return v
}

func setupJSONEncode(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}
func setupJSONText(raw []byte) string {
	n, err := scanSetupJSON(raw)
	if err != nil {
		return ""
	}
	return string(renderSetupJSON(raw, n, "", "  ", "\n", true))
}
func renderSetupJSON(data []byte, n *jsonSpan, indent, unit, nl string, multi bool) []byte {
	if n.kind != '{' && n.kind != '[' {
		return bytes.Clone(data[n.start:n.end])
	}
	if len(n.children) == 0 {
		return []byte{n.kind, data[n.end-1]}
	}
	var parts []string
	for _, c := range n.children {
		text := string(renderSetupJSON(data, c, indent+unit, unit, nl, multi))
		if n.kind == '{' {
			text = string(setupJSONEncode(c.key)) + ": " + text
		}
		if multi {
			text = indent + unit + text
		}
		parts = append(parts, text)
	}
	if multi {
		return []byte(string(n.kind) + nl + strings.Join(parts, ","+nl) + nl + indent + string(data[n.end-1]))
	}
	return []byte(string(n.kind) + strings.Join(parts, ", ") + string(data[n.end-1]))
}
func setupNewline(old []byte) string {
	if i := bytes.IndexByte(old, '\n'); i > 0 && old[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}
func setupIndent(old []byte, offset int) string {
	begin := bytes.LastIndexByte(old[:offset], '\n') + 1
	end := begin
	for end < len(old) && (old[end] == ' ' || old[end] == '\t') {
		end++
	}
	return string(old[begin:end])
}

type setupJSONInsert struct {
	key string
	raw []byte
}

func setupJSONAppend(old []byte, n *jsonSpan, values []setupJSONInsert) setupEdit {
	multi := len(n.children) == 0
	prev := n.start + 1
	for _, c := range n.children {
		if bytes.Contains(old[prev:c.member], []byte("\n")) {
			multi = true
		}
		prev = c.end
	}
	indent := setupIndent(old, n.start)
	unit := "  "
	if strings.Contains(indent, "\t") {
		unit = "\t"
	}
	childIndent := indent + unit
	offset := n.start + 1
	end := offset
	if len(n.children) > 0 {
		last := n.children[len(n.children)-1]
		offset = last.end
		end = offset
		childIndent = setupIndent(old, last.member)
		if strings.Contains(childIndent, "\t") {
			unit = "\t"
		}
	} else {
		// Preserve even an empty container's original whitespace. It becomes
		// whitespace before the new member, while its closing line is inserted.
		offset = n.end - 1
		end = offset
	}
	nl := setupNewline(old)
	var parts []string
	for _, v := range values {
		vn, _ := scanSetupJSON(v.raw)
		text := string(renderSetupJSON(v.raw, vn, childIndent, unit, nl, multi))
		if n.kind == '{' {
			text = string(setupJSONEncode(v.key)) + ": " + text
		}
		if multi {
			text = childIndent + text
		}
		parts = append(parts, text)
	}
	sep := ", "
	prefix := sep
	suffix := ""
	if multi {
		sep = "," + nl
		prefix = "," + nl
	}
	if len(n.children) == 0 {
		prefix = nl
		suffix = nl + indent
	}
	return setupEdit{offset, end, []byte(prefix + strings.Join(parts, sep) + suffix)}
}

// Delete runs relative to the siblings that survive, so adjacent deletions
// never retain a comma or consume a comma required by two surviving values.
func setupJSONDeleteEdits(n *jsonSpan, deleted map[*jsonSpan]bool) []setupEdit {
	var edits []setupEdit
	for i := 0; i < len(n.children); {
		if !deleted[n.children[i]] {
			i++
			continue
		}
		first := i
		for i < len(n.children) && deleted[n.children[i]] {
			i++
		}
		begin, end := n.children[first].member, n.children[i-1].end
		if first > 0 {
			begin = n.children[first-1].end
		} else if i < len(n.children) {
			end = n.children[i].member
		} else {
			begin, end = n.start+1, n.end-1
		}
		edits = append(edits, setupEdit{begin, end, nil})
	}
	return edits
}
func setupJSONPointer(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}
func setupLine(old []byte, offset int) int { return 1 + bytes.Count(old[:offset], []byte("\n")) }
func setupLines(old []byte) int {
	if len(old) == 0 {
		return 0
	}
	n := bytes.Count(old, []byte("\n"))
	if old[len(old)-1] != '\n' {
		n++
	}
	return n
}
func setupJSONChange(old []byte, n *jsonSpan, pointer, op string) proto.SetupChange {
	return proto.SetupChange{Op: op, Line: setupLine(old, n.start), Lines: setupLine(old, n.end-1) - setupLine(old, n.start) + 1, Pointer: pointer}
}
func setupIndex(i int) string { return strconv.Itoa(i) }

func setupJSONAppendOffset(n *jsonSpan) int {
	if len(n.children) > 0 {
		return n.children[len(n.children)-1].end
	}
	return n.end - 1
}
