package helper

import (
	"context"
	"testing"
)

func TestChatTurnReversePatch(t *testing.T) {
	for _, tc := range []struct {
		name, after, diff, before string
		ok                        bool
	}{
		{"empty diff", "unchanged\n", "", "unchanged\n", true},
		{"exact", "new\nsame\n", "@@ -1,2 +1,2 @@\n-old\n+new\n same\n", "old\nsame\n", true},
		{"shifted", "inserted\nnew\nsame\n", "@@ -1,2 +1,2 @@\n-old\n+new\n same\n", "inserted\nold\nsame\n", true},
		{"ambiguous", "new\nx\nnew\n", "@@ -2 +2 @@\n-old\n+new\n", "", false},
		{"no match", "other\n", "@@ -1 +1 @@\n-old\n+new\n", "", false},
		{"new no newline", "new", "@@ -1 +1 @@\n-old\n+new\n\\ No newline at end of file\n", "old\n", true},
		{"old no newline", "new\n", "@@ -1 +1 @@\n-old\n\\ No newline at end of file\n+new\n", "old", true},
		{"both no newline", "new", "@@ -1 +1 @@\n-old\n\\ No newline at end of file\n+new\n\\ No newline at end of file\n", "old", true},
		{"context no newline", "new\nlast", "@@ -1,2 +1,2 @@\n-old\n+new\n last\n\\ No newline at end of file\n", "old\nlast", true},
		{"several hunks", "n1\nx\nx\nn2\n", "--- a\n+++ b\n@@ -1 +1 @@\n-o1\n+n1\n@@ -4 +4 @@\n-o2\n+n2\n", "o1\nx\nx\no2\n", true},
		{"add start", "one\ntwo\nold\n", "@@ -0,0 +1,2 @@\n+one\n+two\n", "old\n", true},
		{"add end", "old\none\ntwo\n", "@@ -1,0 +2,2 @@\n+one\n+two\n", "old\n", true},
		{"delete start", "last\n", "@@ -1,2 +0,0 @@\n-one\n-two\n", "one\ntwo\nlast\n", true},
		{"delete end", "first\n", "@@ -2,2 +1,0 @@\n-one\n-two\n", "first\none\ntwo\n", true},
		{"exact wins over duplicates", "new\nx\nnew\n", "@@ -1 +1 @@\n-old\n+new\n", "old\nx\nnew\n", true},
		{"far header", "new\n", "@@ -99999999 +99999999 @@\n-old\n+new\n", "old\n", true},
		{"nearest", "new\nx\nx\nnew\n", "@@ -2 +2 @@\n-old\n+new\n", "old\nx\nx\nnew\n", true},
		{"bad count", "new\n", "@@ -1,2 +1 @@\n-old\n+new\n", "", false},
		{"missing newline marker", "new", "@@ -1 +1 @@\n-old\n+new\n", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := chatTurnReversePatch(context.Background(), tc.after, tc.diff)
			if ok != tc.ok || ok && got != tc.before {
				t.Fatalf("ok=%v, got %q; want ok=%v, %q", ok, got, tc.ok, tc.before)
			}
		})
	}
}
