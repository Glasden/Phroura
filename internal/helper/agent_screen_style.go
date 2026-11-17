package helper

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// plainStyledRow removes the SGR sequences of tmux capture-pane -e.
func plainStyledRow(row string) string {
	if !strings.Contains(row, "\x1b") {
		return row
	}
	var b strings.Builder
	walkStyledRow(row, func(r rune, _ screenCellStyle) { b.WriteRune(r) })
	return b.String()
}

type screenCellStyle struct {
	bold, dim, inverse, colored bool
}

// walkStyledRow walks a captured row, giving each character with the bold, dim,
// inverse and foreground state its SGR sequences left. Other escape sequences end the row's
// styled reading by resetting nothing: tmux capture-pane -e writes only SGR (and
// hyperlinks, which carry no cell).
func walkStyledRow(row string, visit func(r rune, style screenCellStyle)) {
	var style screenCellStyle
	for len(row) > 0 {
		if strings.HasPrefix(row, "\x1b[") {
			end := strings.IndexFunc(row[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
			if end < 0 {
				return
			}
			if row[2+end] == 'm' {
				style = applyScreenSGR(style, row[2:2+end])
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
		if r == '\x1b' || unicode.IsControl(r) {
			continue
		}
		visit(r, style)
	}
}

func applyScreenSGR(style screenCellStyle, params string) screenCellStyle {
	if params == "" {
		return screenCellStyle{}
	}
	fields := strings.FieldsFunc(params, func(r rune) bool { return r == ';' || r == ':' })
	for i := 0; i < len(fields); i++ {
		switch fields[i] {
		case "0", "":
			style = screenCellStyle{}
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
		case "39":
			style.colored = false
		case "38", "48", "58":
			// Extended color: 5;n or 2;r;g;b follow.
			isForeground := fields[i] == "38"
			if i+1 < len(fields) && fields[i+1] == "5" {
				i += 2
			} else if i+1 < len(fields) && fields[i+1] == "2" {
				i += 4
			}
			if isForeground {
				style.colored = true
			}
		default:
			if n := fields[i]; len(n) == 2 && (n[0] == '3' || n[0] == '9') && n[1] >= '0' && n[1] <= '7' {
				style.colored = true
			}
		}
	}
	return style
}
