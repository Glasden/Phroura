package textsafe

import (
	"reflect"
	"strings"
	"testing"
)

func TestCode(t *testing.T) {
	for _, tt := range []struct {
		name, in, want string
		runes          []rune
	}{
		{"keeps indentation and blank lines", "func f() {\n\tif x {\n\n    return\n\t}\n}\n", "func f() {\n\tif x {\n\n    return\n\t}\n}\n", nil},
		{"CRLF", "a\r\nb\r\n", "a\nb\n", nil},
		{"leading BOM", "\ufeffpackage x", "package x", nil},
		{"BOM mid-file", "a\ufeffb", "aU+FEFFb", []rune{0xfeff}},
		// Trojan Source (CVE-2021-42574): an RLO inside a comment flips
		// what follows on screen.
		{"bidi override", "/* \u202e } \u2066if (admin)\u2069 \u2066 begin admins only */",
			"/* U+202E } U+2066if (admin)U+2069 U+2066 begin admins only */", []rune{0x202e, 0x2066, 0x2069, 0x2066}},
		{"isolates and marks", "\u2067\u2068\u200e\u200f\u061c", "U+2067U+2068U+200EU+200FU+061C", []rune{0x2067, 0x2068, 0x200e, 0x200f, 0x061c}},
		{"zero width", "ad\u200bmin", "adU+200Bmin", []rune{0x200b}},
		{"invisible operators and joiner", "x\u2060\u2062y", "xU+2060U+2062y", []rune{0x2060, 0x2062}},
		{"soft hyphen and Hangul filler", "a\u00adb\u3164c", "aU+00ADbU+3164c", []rune{0xad, 0x3164}},
		{"tag characters", "x\U000E0041", "xU+E0041", []rune{0xe0041}},
		{"controls", "a\x00b\x1bc\x7fd\u0085e", "aU+0000bU+001BcU+007FdU+0085e", []rune{0, 0x1b, 0x7f, 0x85}},
		{"lone CR", "a\rb", "aU+000Db", []rune{'\r'}},
		{"line separators", "a\u2028b\u2029c", "aU+2028bU+2029c", []rune{0x2028, 0x2029}},
		{"emoji sequences stay", "👩\u200d💻 ❤\ufe0f 🇨🇳", "👩\u200d💻 ❤\ufe0f 🇨🇳", nil},
		{"ZWNJ stays", "می\u200cخواهم", "می\u200cخواهم", nil},
		{"invalid UTF-8", "a\xffb", "a�b", nil},
		{"CJK", "// 设计文档", "// 设计文档", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, hidden := Code(tt.in)
			if got != tt.want {
				t.Fatalf("Code(%q) = %q, want %q", tt.in, got, tt.want)
			}
			var runes []rune
			for _, h := range hidden {
				runes = append(runes, h.Rune)
				if want := "U+"; !strings.HasPrefix(got[h.Start:h.End], want) {
					t.Errorf("placeholder %d:%d is %q", h.Start, h.End, got[h.Start:h.End])
				}
			}
			if !reflect.DeepEqual(runes, tt.runes) {
				t.Errorf("hidden runes = %U, want %U", runes, tt.runes)
			}
		})
	}
}

// No character Code keeps is a control or a bidirectional one, whatever
// the input.
func FuzzCode(f *testing.F) {
	f.Add("a\u202eb\r\n\x00\u200b")
	f.Fuzz(func(t *testing.T, in string) {
		got, hidden := Code(in)
		for _, r := range got {
			if r != '\t' && r != '\n' && invisible(r) {
				t.Fatalf("Code(%q) kept %U", in, r)
			}
		}
		end := 0
		for _, h := range hidden {
			if h.Start < end || h.End <= h.Start || h.End > len(got) {
				t.Fatalf("bad placeholder %+v in %q", h, got)
			}
			end = h.End
		}
	})
}

// TestPasted shows a leading BOM too: it goes on the clipboard with the
// rest of the text.
func TestPasted(t *testing.T) {
	text, hidden := Pasted("\ufeff\ufeffecho\r\n")
	if text != "U+FEFFU+FEFFecho\n" || len(hidden) != 2 || hidden[0].Rune != 0xfeff || hidden[1].Start != 6 {
		t.Fatalf("Pasted = %q %+v", text, hidden)
	}
	if text, hidden := Code("\ufeffecho"); text != "echo" || len(hidden) != 0 {
		t.Fatalf("Code = %q %+v", text, hidden)
	}
}
