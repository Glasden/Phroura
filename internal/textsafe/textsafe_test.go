package textsafe

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestClean(t *testing.T) {
	tests := sharedVectors(t).Clean
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			if got := Line(tt.source(), 0); got != tt.Line {
				t.Errorf("Line = %q, want %q", got, tt.Line)
			}
			if got := Block(tt.source(), 0); got != tt.Block {
				t.Errorf("Block = %q, want %q", got, tt.Block)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	tests := sharedVectors(t).Truncate
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			got := Truncate(tt.source(), tt.Max)
			if got != tt.Want {
				t.Fatalf("got %q, want %q", got, tt.Want)
			}
			if tt.Max > 0 && utf8.RuneCountInString(got) > tt.Max {
				t.Fatalf("result exceeds %d rune", tt.Max)
			}
		})
	}
}

func TestCleanLimits(t *testing.T) {
	for _, tt := range sharedVectors(t).Limits {
		t.Run(tt.Name, func(t *testing.T) {
			if got := map[string]func(string, int) string{"Line": Line, "Block": Block}[tt.Name](tt.Input, tt.Max); got != tt.Want {
				t.Fatalf("got %q, want %q", got, tt.Want)
			}
		})
	}
}

func TestMiddlePath(t *testing.T) {
	tests := sharedVectors(t).MiddlePath
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			got := MiddlePath(tt.source(), tt.Max)
			if got != tt.Want {
				t.Fatalf("got %q, want %q", got, tt.Want)
			}
			if tt.Max > 0 && utf8.RuneCountInString(got) > tt.Max {
				t.Fatalf("result exceeds %d rune", tt.Max)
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
