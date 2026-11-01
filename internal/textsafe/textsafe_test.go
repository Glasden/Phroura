package textsafe

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestClean(t *testing.T) {
	tests := []struct {
		name, input, line, block string
	}{
		{"empty", "", "", ""},
		{"invalid UTF-8", "a\xff\xfeb", "a��b", "a��b"},
		{"CRLF", "a\r\nb", "a b", "a\nb"},
		{"CR", "a\rb", "a b", "a\nb"},
		{"LF", "a\nb", "a b", "a\nb"},
		{"VT", "a\vb", "a b", "a\nb"},
		{"FF", "a\fb", "a b", "a\nb"},
		{"NEL", "a\u0085b", "a b", "a\nb"},
		{"line separator", "a\u2028b", "a b", "a\nb"},
		{"paragraph separator", "a\u2029b", "a b", "a\nb"},
		{"tab", "a\tb", "a b", "a b"},
		{"C0", "a\x00\x1b\x1fb", "ab", "ab"},
		{"DEL", "a\x7fb", "ab", "ab"},
		{"C1", "a\u0080\u009fb", "ab", "ab"},
		{"ALM", "a\u061cb", "ab", "ab"},
		{"marks", "a\u200e\u200fb", "ab", "ab"},
		{"embeddings", "a\u202a\u202b\u202c\u202d\u202eb", "ab", "ab"},
		{"isolates", "a\u2066\u2067\u2068\u2069b", "ab", "ab"},
		{"RLO attack", "evil\u202etxt.exe", "eviltxt.exe", "eviltxt.exe"},
		{"tags", "a\U000e0000\U000e0001\U000e0067\U000e007fb", "ab", "ab"},
		{"BOM", "a\ufeffb", "ab", "ab"},
		{"Unicode whitespace", "\u3000 a\u00a0\u2003 b \u3000", "a b", "a b"},
		{"ZWJ emoji", "👩‍💻", "👩‍💻", "👩‍💻"},
		{"skin tone", "👍🏽", "👍🏽", "👍🏽"},
		{"flag", "🇨🇳", "🇨🇳", "🇨🇳"},
		{"ZWNJ", "a\u200cb", "a\u200cb", "a\u200cb"},
		{"variation selectors", "a\ufe00\ufe0f\U000e0100\U000e01ef", "a\ufe00\ufe0f\U000e0100\U000e01ef", "a\ufe00\ufe0f\U000e0100\U000e01ef"},
		{"other Cf preserved", "a\u2060b", "a\u2060b", "a\u2060b"},
		{"blank lines", " \n first \t\r\n second  \n \t\n\n\n third \n ", "first second third", "first\nsecond\n\nthird"},
		{"only whitespace", " \n\t\r\n\v\f ", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Line(tt.input, 0); got != tt.line {
				t.Errorf("Line = %q, want %q", got, tt.line)
			}
			if got := Block(tt.input, 0); got != tt.block {
				t.Errorf("Block = %q, want %q", got, tt.block)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		name, input string
		max         int
		want        string
	}{
		{"empty", "", 1, ""},
		{"equal", "abcd", 4, "abcd"},
		{"greater", "abcd", 5, "abcd"},
		{"less", "abcd", 3, "ab…"},
		{"one", "abcd", 1, "…"},
		{"two", "abcd", 2, "a…"},
		{"zero", "abcd", 0, "abcd"},
		{"negative", "abcd", -1, "abcd"},
		{"Chinese", "你好世界", 3, "你好…"},
		{"Chinese two", "你好世界", 2, "你…"},
		{"emoji rune count", "😀😀😀", 2, "😀…"},
		{"trim whitespace", "ab \n\tcd", 6, "ab…"},
		{"Mn", "ae\u0301bc", 3, "a…"},
		{"Me", "aX\u20ddbc", 3, "a…"},
		{"multiple marks", "ae\u0301\u0308bc", 4, "a…"},
		{"ZWJ before cut", "a👩‍💻bc", 4, "a…"},
		{"ZWJ after cut", "a👩‍💻bc", 3, "a…"},
		{"whole ZWJ", "a👩‍💻bc", 5, "a👩‍💻…"},
		{"skin tone", "a👍🏽bc", 3, "a…"},
		{"whole skin tone", "a👍🏽bc", 4, "a👍🏽…"},
		{"flag", "a🇨🇳bc", 3, "a…"},
		{"whole flag", "a🇨🇳bc", 4, "a🇨🇳…"},
		{"paired flags", "🇨🇳🇺🇸xy", 4, "🇨🇳…"},
		{"odd regional run", "🇨🇳🇺xy", 4, "🇨🇳🇺…"},
		{"variation selector", "a✈️bc", 3, "a…"},
		{"supplementary selector", "a木\U000e0100bc", 3, "a…"},
		{"long cluster", "👩🏽‍💻bc", 2, "…"},
		// ZWJ joins no whitespace: trimming the space leaves whole clusters.
		{"ZWJ before space", "a‍ bc", 4, "a‍…"},
		{"ZWJ cluster before space", "a‍ bcd", 3, "a‍…"},
		{"invalid UTF-8", "a\xffb", 3, "a�b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Truncate(tt.input, tt.max)
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if tt.max > 0 && utf8.RuneCountInString(got) > tt.max {
				t.Fatalf("result exceeds %d rune", tt.max)
			}
		})
	}
}

func TestCleanLimits(t *testing.T) {
	for _, tt := range []struct {
		name string
		fn   func(string, int) string
		want string
	}{
		{"Line", Line, "a b…"},
		{"Block", Block, "a\nb…"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.fn(" a\r\nb\x00cdef ", 4); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMiddlePath(t *testing.T) {
	tests := []struct {
		name, input string
		max         int
		want        string
	}{
		{"short", "/src/main.go", 20, "/src/main.go"},
		{"equal", "main.go", 7, "main.go"},
		{"clean first", " \t/src/evil\u202etxt.exe\n", 0, "/src/eviltxt.exe"},
		{"long directory", "/very/long/directory/main.go", 12, "/v…y/main.go"},
		{"filename wins", "/very/long/directory/main.go", 9, "/…main.go"},
		{"filename uses entire budget", "/very/long/directory/main.go", 8, "…main.go"},
		{"long filename", "/src/abcdefghijklmnopqrstuvwxyz.txt", 16, "/sr…stuvwxyz.txt"},
		{"no extension", "abcdefghijklmnopqrstuvwxyz", 12, "ab…rstuvwxyz"},
		{"long extension ignored", "abcdefghijklmnopqrstuvwxyz.abcdefghijkl", 8, "a…ghijkl"},
		{"ten rune extension", "abcdefghijklmnopqrstuvwxyz.abcdefghi", 12, "a….abcdefghi"},
		{"extension wins", "/long/filename.txt", 5, "….txt"},
		{"smaller than extension", "/long/filename.txt", 3, "…xt"},
		{"two", "/long/filename.txt", 2, "…t"},
		{"one", "/long/filename.txt", 1, "…"},
		{"unlimited", "/long/filename.txt", -1, "/long/filename.txt"},
		{"Chinese", "/很长的目录/测试文件.txt", 10, "/…测试文件.txt"},
		{"suffix ZWJ", "abcdef👩‍💻", 4, "…👩‍💻"},
		{"suffix skin tone", "abcdef👍🏽", 3, "…👍🏽"},
		{"suffix flag", "abcdef🇨🇳", 3, "…🇨🇳"},
		{"suffix cluster too big", "abcdef👩‍💻", 3, "a…"},
		{"prefix ZWJ", "👩‍💻abcdefghijkl.txt", 12, "…fghijkl.txt"},
		{"prefix ZWJ before space", "a‍ abcdefghijklmnopqrstuvwxyz", 13, "a‍…qrstuvwxyz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MiddlePath(tt.input, tt.max)
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if tt.max > 0 && utf8.RuneCountInString(got) > tt.max {
				t.Fatalf("result exceeds %d rune", tt.max)
			}
		})
	}
}

func FuzzLine(f *testing.F) {
	for _, seed := range []string{
		"", "hello", "你好世界", "\xff\xfe", "\x00a\r\n\tb\u0085\u2028\u2029",
		"evil\u202etxt.exe", "a\u061c\u200e\u2066\u2069\ufeff\U000e007fb",
		"👩‍💻👍🏽🇨🇳", "e\u0301\u20dd✈️木\U000e0100", strings.Repeat("长", 1000),
	} {
		for _, limit := range []int{-1, 0, 1, 2, 10, 500} {
			f.Add(seed, limit)
		}
	}
	f.Fuzz(func(t *testing.T, input string, max int) {
		got := Line(input, max)
		if !utf8.ValidString(got) {
			t.Fatal("invalid UTF-8")
		}
		if max > 0 && utf8.RuneCountInString(got) > max {
			t.Fatalf("result exceeds %d rune", max)
		}
		for _, r := range got {
			// Keep the forbidden set independent of production helpers.
			if unicode.IsControl(r) || strings.ContainsRune("\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069\ufeff", r) ||
				r >= 0xe0000 && r <= 0xe007f || r == '\u2028' || r == '\u2029' {
				t.Fatalf("forbidden rune U+%04X", r)
			}
		}
	})
}
