package textsafe

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"
	"unicode"
)

// mobile/core's textsafe_unicode.dart is the Mn and Me tables of this
// toolchain's Unicode, which Dart's own may lag behind. A Go upgrade that
// changes them fails here.
func TestDartMarkRanges(t *testing.T) {
	data, err := os.ReadFile("../../mobile/core/lib/src/textsafe_unicode.dart")
	if err != nil {
		t.Fatal(err)
	}
	got := regexp.MustCompile(`0x[0-9a-f]+`).FindAllString(string(data), -1)
	var want []string
	mark := func(r int) bool { return unicode.Is(unicode.Mn, rune(r)) || unicode.Is(unicode.Me, rune(r)) }
	for start := 0; start <= unicode.MaxRune; start++ {
		if !mark(start) {
			continue
		}
		end := start
		for end < unicode.MaxRune && mark(end+1) {
			end++
		}
		want = append(want, fmt.Sprintf("0x%x", start), fmt.Sprintf("0x%x", end))
		start = end
	}
	if !slices.Equal(got, want) {
		t.Fatal("mobile/core/lib/src/textsafe_unicode.dart is stale: go run internal/textsafe/gen_dart_unicode.go from the repository root, then dart format it")
	}
}
