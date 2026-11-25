package helper

import "testing"

func TestChatComposerSGRParameters(t *testing.T) {
	for _, tc := range []struct {
		name, params string
		want         chatNoteStyle
	}{
		{"double underline", "4:2", chatNoteStyle{}},
		{"underline and separate dim", "4:2;2", chatNoteStyle{dim: true}},
		{"colon RGB", "38:2:7:8:2", chatNoteStyle{colored: true}},
		{"colon RGB default color space", "38:2::7:8:2;8", chatNoteStyle{colored: true, concealed: true}},
		{"colon RGB explicit color space", "38:2:0:7:8:2", chatNoteStyle{colored: true}},
		{"colon indexed", "38:5:2", chatNoteStyle{colored: true, indexedColor: true}},
		{"colon background and underline color", "48:2::2:7:8;58:5:7", chatNoteStyle{}},
		{"semicolon color components", "38;2;7;8;2;48;5;2;58;2;8;8;7", chatNoteStyle{colored: true}},
		{"mixed color separators", "38;2::7:8:2;2", chatNoteStyle{colored: true, dim: true}},
		{"separate reveal", "8;4:28;28;1", chatNoteStyle{bold: true}},
		{"reveal subparameter", "8;4:28;2", chatNoteStyle{concealed: true, dim: true}},
		{"empty parameter resets", "2;8;;1", chatNoteStyle{bold: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := applyChatNoteSGR(chatNoteStyle{}, tc.params); got != tc.want {
				t.Fatalf("SGR %q = %+v, want %+v", tc.params, got, tc.want)
			}
		})
	}
}
