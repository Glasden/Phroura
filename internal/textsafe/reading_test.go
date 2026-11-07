package textsafe

import "testing"

func TestReading(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"  keeps\tindent\n\n\nand  blank lines\n", "  keeps\tindent\n\n\nand  blank lines\n"},
		{"a\r\nb", "a\nb"},
		{"lone\rreturn", "lonereturn"},
		{"\x1b[31mred\x1b[0m plain", "red plain"},
		{"\x1b[38;5;196mcolor\x1b[m", "color"},
		{"\x1b]0;title\x07after", "after"},
		{"\x1b]8;;https://x\x1b\\link\x1b]8;;\x1b\\", "link"},
		{"bare \x1b escape", "bare  escape"},
		{"unended \x1b[12", "unended "},
		{"broken \x1b[1\nnext", "broken \nnext"},
		{"trailing \x1b", "trailing "},
		{"bi\u202edi \u2066x\u2069", "bidi x"},
		{"zero\u200bwidth \ufeffbom \u00adsoft", "zerowidth bom soft"},
		{"del\x7f and \x01 c0 \u0085", "del and  c0 "},
		{"tag\U000e0041", "tag"},
		{"bad \xff byte", "bad \ufffd byte"},
		{"中文 emoji 👩\u200d💻 keeps its joiner", "中文 emoji 👩\u200d💻 keeps its joiner"},
		{"", ""},
	} {
		if got := Reading(c.in); got != c.want {
			t.Errorf("Reading(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
