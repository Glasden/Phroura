package textsafe

import (
	"reflect"
	"strings"
	"testing"
)

func TestCode(t *testing.T) {
	for _, tt := range sharedVectors(t).Code {
		t.Run(tt.Name, func(t *testing.T) {
			got, hidden := Code(tt.source())
			if got != tt.Want {
				t.Fatalf("Code(%q) = %q, want %q", tt.source(), got, tt.Want)
			}
			if len(hidden) != len(tt.Hidden) || len(hidden) > 0 && !reflect.DeepEqual(hidden, tt.Hidden) {
				t.Errorf("hidden = %+v, want %+v", hidden, tt.Hidden)
			}
			var runes []rune
			for _, h := range hidden {
				runes = append(runes, h.Rune)
				if want := "U+"; !strings.HasPrefix(got[h.Start:h.End], want) {
					t.Errorf("placeholder %d:%d is %q", h.Start, h.End, got[h.Start:h.End])
				}
			}
			if len(runes) != len(tt.Runes) || len(runes) > 0 && !reflect.DeepEqual(runes, tt.Runes) {
				t.Errorf("hidden runes = %U, want %U", runes, tt.Runes)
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
	for _, tt := range sharedVectors(t).Pasted {
		text, hidden := Pasted(tt.source())
		if text != tt.Want || !reflect.DeepEqual(hidden, tt.Hidden) {
			t.Fatalf("Pasted = %q %+v, want %q %+v", text, hidden, tt.Want, tt.Hidden)
		}
	}
}
