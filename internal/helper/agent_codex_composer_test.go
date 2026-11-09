package helper

import "testing"

func TestCodexEmptyChatComposer(t *testing.T) {
	const empty = "\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m"
	for _, tc := range []struct {
		name, row     string
		cols, cursorX int
		want          bool
	}{
		{"empty", empty, 80, 2, true},
		{"light background", "\x1b[1m›\x1b[0m\x1b[48;5;255m \x1b[2mAsk Codex to do anything\x1b[0m\x1b[48;5;255m", 79, 2, true},
		{"truecolor background", "\x1b[1m›\x1b[0m\x1b[48;2;10;12;14m \x1b[2mAsk Codex to do anything\x1b[0m\x1b[48;2;10;12;14m", 80, 2, true},
		{"clipped", "\x1b[1m›\x1b[0m \x1b[2mAsk Code\x1b[0m", 10, 2, true},
		{"draft at home", "\x1b[1m›\x1b[0m Ask Codex to do anything", 80, 2, false},
		{"draft on a light background", "\x1b[1m›\x1b[0m\x1b[48;5;255m Ask Codex to do anything", 79, 2, false},
		{"slash suggestions", "\x1b[1m›\x1b[0m /", 80, 3, false},
		{"picker", "\x1b[1;7m›\x1b[0m Select Model and Effort", 80, 2, false},
		{"unstyled", "› Ask Codex to do anything", 80, 2, false},
		{"unrecognized", "\x1b[1m›\x1b[0m \x1b[2mA different placeholder\x1b[0m", 80, 2, false},
		{"wrong cursor", empty, 80, 3, false},
		{"wrong width", empty, 10, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (codexAgent{}).EmptyChatComposer(tc.row, tc.cols, tc.cursorX); got != tc.want {
				t.Errorf("EmptyChatComposer() = %v, want %v", got, tc.want)
			}
		})
	}
}
