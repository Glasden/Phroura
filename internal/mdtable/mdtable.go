// Package mdtable exports the plain cell text of Markdown tables.
package mdtable

import (
	"bytes"
	"html"
	"strconv"
	"strings"
)

// CSV returns a UTF-8 CSV with a BOM and CRLF record endings for Excel.
func CSV(cells [][]string) []byte {
	var out bytes.Buffer
	out.WriteString("\xef\xbb\xbf")
	width := tableWidth(cells)
	for _, row := range cells {
		for col := range width {
			if col > 0 {
				out.WriteByte(',')
			}
			if col < len(row) {
				writeCSVCell(&out, row[col])
			}
		}
		out.WriteString("\r\n")
	}
	return out.Bytes()
}

func writeCSVCell(out *bytes.Buffer, cell string) {
	trimmed := strings.TrimSpace(cell)
	quoted := trimmed != cell || strings.ContainsAny(cell, ",\"\r\n")
	// A spreadsheet may evaluate formula-like text from the agent. Keep
	// signed numbers and single-character placeholders as they are.
	if len(cell) > 1 && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
		if _, err := strconv.ParseFloat(trimmed, 64); err != nil {
			cell = "'" + cell
		}
	}
	if quoted {
		out.WriteByte('"')
		out.WriteString(strings.ReplaceAll(cell, "\"", "\"\""))
		out.WriteByte('"')
		return
	}
	out.WriteString(cell)
}

// HTML returns a table fragment with the first row as the header.
func HTML(cells [][]string) string {
	var out strings.Builder
	out.WriteString(`<table border="1">`)
	width := tableWidth(cells)
	if len(cells) > 0 {
		out.WriteString("<thead>")
		writeHTMLRow(&out, cells[0], width, "<th>", "</th>")
		out.WriteString("</thead>")
		cells = cells[1:]
	}
	out.WriteString("<tbody>")
	for _, row := range cells {
		writeHTMLRow(&out, row, width, "<td>", "</td>")
	}
	out.WriteString("</tbody></table>")
	return out.String()
}

func writeHTMLRow(out *strings.Builder, row []string, width int, open, close string) {
	out.WriteString("<tr>")
	for col := range width {
		out.WriteString(open)
		if col < len(row) {
			out.WriteString(strings.ReplaceAll(html.EscapeString(row[col]), "\n", "<br>"))
		}
		out.WriteString(close)
	}
	out.WriteString("</tr>")
}

func tableWidth(cells [][]string) int {
	width := 0
	for _, row := range cells {
		width = max(width, len(row))
	}
	return width
}
