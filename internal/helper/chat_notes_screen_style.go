package helper

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type chatNoteStyle struct {
	bold, dim, inverse, colored bool
	indexedColor, concealed     bool
}

type chatNoteCell struct {
	r     rune
	style chatNoteStyle
}

func chatNoteCellsConcealed(cells []chatNoteCell) bool {
	for _, cell := range cells {
		if cell.style.concealed && !unicode.IsSpace(cell.r) {
			return true
		}
	}
	return false
}

// tmux capture-pane -e keeps the current SGR attributes between rows. Cache
// each row's starting style so a composer can be located from the cursor up.
type chatNoteScreen struct {
	rows   []string
	starts []chatNoteStyle
}

func newChatNoteScreen(rows []string) chatNoteScreen {
	s := chatNoteScreen{rows: rows, starts: make([]chatNoteStyle, len(rows))}
	var style chatNoteStyle
	for i, row := range rows {
		s.starts[i] = style
		style.walkRow(row, nil)
	}
	return s
}

func (s chatNoteScreen) cells(index int) []chatNoteCell {
	var cells []chatNoteCell
	style := s.starts[index]
	style.walkRow(s.rows[index], func(r rune, style chatNoteStyle) {
		cells = append(cells, chatNoteCell{r, style})
	})
	return cells
}

// walkRow updates the inherited rendition, skipping escape sequences and
// visiting each visible character. A nil visitor collects only SGR changes.
func (style *chatNoteStyle) walkRow(row string, visit func(r rune, style chatNoteStyle)) {
	for len(row) > 0 {
		if visit == nil {
			i := strings.IndexByte(row, '\x1b')
			if i < 0 {
				return
			}
			row = row[i:]
		}
		if strings.HasPrefix(row, "\x1b[") {
			end := strings.IndexFunc(row[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
			if end < 0 {
				return
			}
			if row[2+end] == 'm' {
				*style = applyChatNoteSGR(*style, row[2:2+end])
			}
			row = row[2+end+1:]
			continue
		}
		if strings.HasPrefix(row, "\x1b]") {
			// OSC, ended by BEL or ST.
			end := strings.Index(row, "\x07")
			skip := 1
			if st := strings.Index(row, "\x1b\\"); st >= 0 && (end < 0 || st < end) {
				end, skip = st, 2
			}
			if end < 0 {
				return
			}
			row = row[end+skip:]
			continue
		}
		r, size := utf8.DecodeRuneInString(row)
		row = row[size:]
		if visit == nil || r == '\x1b' || unicode.IsControl(r) {
			continue
		}
		visit(r, *style)
	}
}

func applyChatNoteSGR(style chatNoteStyle, params string) chatNoteStyle {
	if strings.ContainsAny(params, "<=>?") {
		return style
	}
	fields := strings.Split(params, ";")
	for len(fields) != 0 {
		code, sub, grouped := strings.Cut(fields[0], ":")
		fields = fields[1:]
		code = strings.TrimLeft(code, "0")
		if code == "38" || code == "48" || code == "58" {
			color, rest := chatNoteSGRColor(fields, sub, grouped)
			fields = rest
			if code == "38" && color != "" {
				style.colored, style.indexedColor = true, color == "5"
			}
			continue
		}
		// Colon-separated subparameters belong to one operation. In
		// particular, an underline style such as 4:2 does not set dim.
		if grouped {
			continue
		}
		switch code {
		case "":
			style = chatNoteStyle{}
		case "1":
			style.bold = true
		case "2":
			style.dim = true
		case "22":
			style.bold, style.dim = false, false
		case "7":
			style.inverse = true
		case "27":
			style.inverse = false
		case "8":
			style.concealed = true
		case "28":
			style.concealed = false
		case "39":
			style.colored, style.indexedColor = false, false
		default:
			if n := code; len(n) == 2 && (n[0] == '3' || n[0] == '9') && n[1] >= '0' && n[1] <= '7' {
				style.colored, style.indexedColor = true, false
			}
		}
	}
	return style
}

// Extended colors use subparameters (ITU T.416). Terminals also emit legacy
// 5;n and 2;r;g;b sequences. Consume color components as a group either way.
func chatNoteSGRColor(fields []string, sub string, grouped bool) (mode string, rest []string) {
	rest = fields
	var color []string
	switch {
	case grouped:
		color = strings.Split(sub, ":")
	case len(fields) == 0:
		return "", rest
	case strings.Contains(fields[0], ":"):
		color, rest = strings.Split(fields[0], ":"), fields[1:]
		grouped = true
	default:
		n := 1
		switch strings.TrimLeft(fields[0], "0") {
		case "2":
			n = 4
		case "5":
			n = 2
		}
		n = min(n, len(fields))
		color, rest = fields[:n], fields[n:]
	}
	mode = strings.TrimLeft(color[0], "0")
	values := color[1:]
	switch mode {
	case "2":
		// RGB with an optional color space slot is the colon form.
		if grouped && len(values) >= 4 {
			values = values[1:]
		}
		if len(values) < 3 {
			return "", rest
		}
		values = values[:3]
	case "5":
		if len(values) != 1 {
			return "", rest
		}
	default:
		return "", rest
	}
	for _, value := range values {
		if _, err := strconv.ParseUint(value, 10, 8); err != nil {
			return "", rest
		}
	}
	return mode, rest
}
