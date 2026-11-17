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
		{"ultra", "\x1b[1m\x1b[38;5;141m»\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m", 200, 2, true},
		{"ultra light animation", "\x1b[1m\x1b[38;5;55m\x1b[48;5;255m»\x1b[0m\x1b[48;5;255m \x1b[2mAsk Codex to do anything\x1b[0m\x1b[48;5;255m    \x1b[48;5;189m \x1b[48;5;255m", 200, 2, true},
		{"ultra light native frame", "\x1b[1m\x1b[38;5;53m»\x1b[0m\x1b[48;5;255m \x1b[2mAsk Codex to do anything\x1b[0m\x1b[48;5;255m", 80, 2, true},
		{"ultra clipped", "\x1b[1m\x1b[38;5;141m»\x1b[0m \x1b[2mAsk Codex to d\x1b[0m", 17, 2, true},
		{"ultra draft at home", "\x1b[1m\x1b[38;5;141m»\x1b[0m Ask Codex to do anything", 200, 2, false},
		{"ultra light draft at home", "\x1b[1m\x1b[38;5;53m\x1b[48;5;255m»\x1b[0m\x1b[48;5;255m Ask Codex to do anything\x1b[0m\x1b[48;5;255m", 200, 2, false},
		{"ultra unbold marker", "\x1b[38;5;53m»\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m", 80, 2, false},
		{"light background", "\x1b[1m›\x1b[0m\x1b[48;5;255m \x1b[2mAsk Codex to do anything\x1b[0m\x1b[48;5;255m", 79, 2, true},
		{"truecolor background", "\x1b[1m›\x1b[0m\x1b[48;2;10;12;14m \x1b[2mAsk Codex to do anything\x1b[0m\x1b[48;2;10;12;14m", 80, 2, true},
		{"clipped", "\x1b[1m›\x1b[0m \x1b[2mAsk Cod\x1b[0m", 10, 2, true},
		{"clipped at space", "\x1b[1m›\x1b[0m \x1b[2mAsk\x1b[0m", 7, 2, true},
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
			if got := (codexAgent{}).EmptyChatComposer([]string{tc.row}, tc.cols, tc.cursorX, 0); got != tc.want {
				t.Errorf("EmptyChatComposer() = %v, want %v", got, tc.want)
			}
		})
	}
}
