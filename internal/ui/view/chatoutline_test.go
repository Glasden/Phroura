package view

import (
	"strings"
	"testing"
)

// chatOutlineText is the outline as its rows show, folded: a line each.
func chatOutlineText(rows []chatOutlineRow) string {
	var lines []string
	for _, r := range rows {
		lines = append(lines, chatOutlineLead(r)+chatOutlineValue(r, true))
	}
	return strings.Join(lines, "\n")
}

// TestChatOutline: a workflow's result reads as an outline by the grammar alone
// (ADR-0046), as far as it goes.
func TestChatOutline(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
		cut, ok        bool
	}{
		{
			name: "object of an array of objects",
			in:   `{"results":[{"dir":"internal/proto","goFiles":58,"ok":true},{"dir":"internal/chana","goFiles":37,"note":null}],"summary":"done"}`,
			want: "results:\n  - dir: internal/proto\n    goFiles: 58\n    ok: true\n  - dir: internal/chana\n    goFiles: 37\n    note: null\nsummary: done",
			ok:   true,
		},
		{
			name: "array at the top",
			in:   `[{"key":"a","report":"x"},{"key":"b"}]`,
			want: "- key: a\n  report: x\n- key: b",
			ok:   true,
		},
		{
			name: "scalars, empties and arrays in arrays",
			in:   `{"n":[1,2.5,"three"],"e":{},"a":[],"m":[[1],[]],"o":[{}]}`,
			want: "n:\n  - 1\n  - 2.5\n  - three\ne: {}\na: []\nm:\n  -\n    - 1\n  - []\no:\n  - {}",
			ok:   true,
		},
		{
			name: "nested objects",
			in:   `{"verdict":{"agrees":true,"note":"I agree"}}`,
			want: "verdict:\n  agrees: true\n  note: I agree",
			ok:   true,
		},
		{
			// As Claude Code cuts what passes 8000 characters, and the helper at 4 KiB.
			name: "cut short",
			in:   `[{"key":"tmall","report":"# 调研\n\n标记：[官]"},{"key":"logist` + "\n... (truncated 74944 chars, full result in /tmp/x.output)",
			want: "- key: tmall\n  report: # 调研\n- key: logist…",
			cut:  true, ok: true,
		},
		{
			// The string it was cut in shows as far as it went: here all there is.
			name: "cut in the first string",
			in:   `{"summary":"abc def\nmore`,
			want: "summary: abc def",
			cut:  true, ok: true,
		},
		{
			name: "cut in an escape",
			in:   `{"e":"ok \ud83d\ude0`,
			want: "e: ok …",
			cut:  true, ok: true,
		},
		{
			name: "cut in a key",
			in:   `{"results":[{"dir":"a","repor`,
			want: "results:\n  - dir: a",
			cut:  true, ok: true,
		},
		{
			// Its digits may be only the first of it.
			name: "cut in a number",
			in:   `{"n":1,"goFiles":5`,
			want: "n: 1",
			cut:  true, ok: true,
		},
		{
			name: "a number before Claude Code's mark",
			in:   `{"a":[1,22` + "\n... (truncated 3 chars, full result in /tmp/x.output)",
			want: "a:\n  - 1",
			cut:  true, ok: true,
		},
		{
			name: "a number before the card's mark",
			in:   `{"a":1,"b":12…`,
			want: "a: 1",
			cut:  true, ok: true,
		},
		{name: "cut in a literal", in: `{"a":tru`, want: "", cut: true, ok: true},
		{name: "empty array at the top", in: `[]`, want: "[]", ok: true},
		{name: "text in brackets", in: "[done] 3 agents ran", ok: false},
		{name: "text with a number in brackets", in: "[1/3] reviewed\nok", ok: false},
		{name: "text in braces", in: "{count} files changed", ok: false},
		{
			name: "a string's later lines fold away",
			in:   `{"report":"first line\nsecond line"}`,
			want: "report: first line",
			ok:   true,
		},
		{name: "not JSON", in: "The search page has two ways in.", ok: false},
		{name: "a string at the top", in: `"just text"`, ok: false},
		{name: "a number at the top", in: `42`, ok: false},
		{name: "empty", in: "", ok: false},
		{name: "empty object", in: `{}`, want: "{}", ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, cut, ok := chatOutline(tc.in)
			if ok != tc.ok || cut != tc.cut {
				t.Fatalf("ok %v cut %v, want %v %v", ok, cut, tc.ok, tc.cut)
			}
			// A lead and its value lay out as two texts: the space between them
			// is the value's, a lead's trailing one taking no room.
			for _, r := range rows {
				if lead := chatOutlineLead(r); strings.HasSuffix(lead, " ") {
					t.Errorf("lead %q of %+v ends in a space", lead, r)
				}
			}
			if got := chatOutlineText(rows); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// TestChatOutlineCleans: what the escapes of a string spell is untrusted text like
// any other: the controls and the bidirectional overrides they make go, from keys
// and values both, and a key never spans lines.
func TestChatOutlineCleans(t *testing.T) {
	rows, _, ok := chatOutline(`{"k\u202eey\nx":"a\u0000b\u202ec\u001b[31md","n":"line\u2028two"}`)
	if !ok || len(rows) != 2 {
		t.Fatalf("rows %+v ok %v", rows, ok)
	}
	if rows[0].key != "key x" {
		t.Errorf("key %q", rows[0].key)
	}
	for _, r := range rows {
		for _, bad := range []string{"\u0000", "\u202e", "\u001b", "\u2028"} {
			if strings.Contains(r.key+r.value, bad) {
				t.Errorf("row %+v keeps %q", r, bad)
			}
		}
	}
	if rows[0].value != "abcd" {
		t.Errorf("value %q", rows[0].value)
	}
}

// TestChatOutlineMost: an outline stops at chatOutlineMost rows, and says so.
func TestChatOutlineMost(t *testing.T) {
	in := "[" + strings.Repeat("1,", chatOutlineMost+50) + "1]"
	rows, cut, ok := chatOutline(in)
	if !ok || !cut || len(rows) != chatOutlineMost {
		t.Errorf("rows %d cut %v ok %v", len(rows), cut, ok)
	}
}
