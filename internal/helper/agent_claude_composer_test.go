package helper

import (
	"os"
	"path"
	"strings"
	"testing"
)

func claudeReadyScreen(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata", "chat", "ready", "claude-"+name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The screens are Claude Code 2.1.322 in a 100×30 pane (S18), with the cursor row tmux
// reported for each.
func TestClaudeChatDraft(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cursorY int
		want    bool
	}{
		{"empty", 27, false},
		{"draft", 27, true},
		{"draft-cursor-at-start", 27, true},
		{"two-lines", 27, true},
		{"two-lines-cursor-above", 26, true},
		// A prompt Claude put back after an interrupt that came before any output.
		{"restored", 27, true},
		// The command menu is open above the box. What was typed is still a draft.
		{"slash-menu", 27, true},
		{"running-typed-ahead", 27, true},
		// Another marker: not the box this reads.
		{"bash-mode", 27, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := chatReadyRows(claudeReadyScreen(t, tc.name), 30)
			if rows == nil {
				t.Fatal("fixture is not a 30-row screen")
			}
			if got := (claudeAgent{}).ChatDraft(rows, 100, tc.cursorY); got != tc.want {
				t.Fatalf("draft = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClaudeChatDraftOnlyInARecognizedBox(t *testing.T) {
	rule := strings.Repeat("─", 20)
	box := func(rows ...string) []string {
		return append(append([]string{"", "\x1b[38;5;244m" + rule + "\x1b[39m"}, rows...), "\x1b[38;5;244m"+rule, "  footer")
	}
	for _, tc := range []struct {
		name    string
		rows    []string
		cols    int
		cursorY int
		want    bool
	}{
		{"draft", box("\x1b[39m❯ fix it\x1b[7m \x1b[0m"), 20, 2, true},
		{"empty", box("\x1b[39m❯ \x1b[7m \x1b[0m"), 20, 2, false},
		// What Claude offers in an empty box is not the user's text, dim or colored.
		{"dim suggestion", box("\x1b[39m❯ \x1b[7m\x1b[2mr\x1b[27mun the tests\x1b[0m"), 20, 2, false},
		{"colored suggestion", box("\x1b[39m❯ \x1b[38;5;246mrun the tests\x1b[39m"), 20, 2, false},
		{"rgb suggestion", box("\x1b[39m❯ \x1b[38;2;2;2;2mrun the tests\x1b[39m"), 20, 2, false},
		{"text after a suggestion's color ends", box("\x1b[39m❯ \x1b[38;5;2m[Image #1]\x1b[39m see"), 20, 2, true},
		{"indexed color 2 is not dim", box("\x1b[39m❯ \x1b[48;5;2mfix\x1b[49m"), 20, 2, true},
		{"only the cursor's cell", box("\x1b[39m❯ \x1b[7mx\x1b[0m"), 20, 2, false},
		{"second row", box("\x1b[39m❯ ", "  more\x1b[7m \x1b[0m"), 20, 3, true},
		{"blank row between", box("\x1b[39m❯ one", "", "  two"), 20, 4, true},
		{"empty with blank rows", box("\x1b[39m❯ ", "", "  \x1b[7m \x1b[0m"), 20, 4, false},
		{"cursor above the box", box("\x1b[39m❯ fix it"), 20, 0, false},
		{"cursor below the box", box("\x1b[39m❯ fix it"), 20, 4, false},
		{"cursor out of the screen", box("\x1b[39m❯ fix it"), 20, 9, false},
		{"another pane width", box("\x1b[39m❯ fix it"), 21, 2, false},
		{"no rule above", []string{"", "  Do you want to proceed?", "❯ 1. Yes", rule}, 20, 2, false},
		{"no rule below", []string{"", rule, "❯ fix it", "  footer"}, 20, 2, false},
		{"marker with a plain space", box("❯ 1. Yes"), 20, 2, false},
		{"unindented row in the box", box("\x1b[39m❯ one", "two"), 20, 3, false},
		{"marker on the first row", []string{"❯ fix it", rule}, 20, 0, false},
		{"unfinished escape", box("\x1b[39m❯ fix \x1b[3"), 20, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (claudeAgent{}).ChatDraft(tc.rows, tc.cols, tc.cursorY); got != tc.want {
				t.Fatalf("draft = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClaudeChatImageChips(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		ok    bool
	}{
		{"image-one", 1, true},
		{"images-wrapped", 10, true},
		{"image-and-text", 1, true},
		{"image-path-text", 0, true},
		{"empty", 0, true},
		{"draft", 0, true},
		{"bash-mode", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := chatReadyRows(claudeReadyScreen(t, tc.name), 30)
			if rows == nil {
				t.Fatal("fixture is not a 30-row screen")
			}
			if count, ok := (claudeAgent{}).ChatImageChips(rows, 100, 27); count != tc.count || ok != tc.ok {
				t.Fatalf("image chips = (%d, %v), want (%d, %v)", count, ok, tc.count, tc.ok)
			}
		})
	}
}

func TestClaudeChatImageChipsStylesAndWrapping(t *testing.T) {
	rule := strings.Repeat("─", 20)
	for _, tc := range []struct {
		name  string
		rows  []string
		count int
	}{
		{"dim suggestion", []string{"❯ \x1b[2m[Image #1]\x1b[22m"}, 0},
		{"dim ends before image", []string{"❯ \x1b[2m[Image #1]\x1b[22m[Image #2]"}, 1},
		{"colored image", []string{"❯ \x1b[38;5;2m[Image #1]\x1b[39m"}, 1},
		{"inverse cursor on image", []string{"❯ \x1b[7m[\x1b[27mImage #1]"}, 1},
		{"wrapped image", []string{"❯ [Image   \t", "  #123]"}, 1},
		{"dim wrapped suggestion", []string{"❯ \x1b[2m[Image", "  \x1b[2m#1]\x1b[22m"}, 0},
		{"invalid placeholders", []string{"❯ [Image #] [Image #x]", "  [Image #-1] [Image #2"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := append([]string{"[Image #99]", rule}, tc.rows...)
			rows = append(rows, rule, "  [Image #100]")
			if count, ok := (claudeAgent{}).ChatImageChips(rows, 20, len(tc.rows)+1); count != tc.count || !ok {
				t.Fatalf("image chips = (%d, %v), want (%d, true)", count, ok, tc.count)
			}
		})
	}
}
