package helper

import (
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestClaudeChatScreenSuggestion(t *testing.T) {
	const dim = "\x1b[2m"
	const colored = "\x1b[38;5;246m"
	const reset = "\x1b[0m"
	rule := strings.Repeat("─", 100)
	for _, tc := range []struct {
		name string
		rows []string
		want string
	}{
		{"inverse dim cursor", []string{"❯ \x1b[7m\x1b[2mr\x1b[27mun the tests" + reset}, "run the tests"},
		{"inverse cursor before dim", []string{"❯ \x1b[7mr\x1b[27m" + dim + "un the tests" + reset}, "run the tests"},
		{"colored marker and text", []string{colored + "❯ " + reset + colored + "check the logs" + reset}, "check the logs"},
		{"colored with default spaces", []string{"❯ " + colored + "check" + reset + " " + colored + "logs" + reset}, "check logs"},
		{"English wrap", []string{"❯ " + dim + "run all " + reset, "  " + dim + "focused tests" + reset}, "run all focused tests"},
		{"dim continues across rows", []string{"❯ " + dim + "review the", "  changes" + reset}, "review the changes"},
		{"Chinese wrap", []string{"❯ " + dim + "检查终端" + reset, "  " + dim + "的输入框" + reset}, "检查终端的输入框"},
		{"mixed wrap", []string{"❯ " + dim + "检查" + reset, "  " + dim + "Codex" + reset}, "检查 Codex"},
		{"rocket and wide rune", []string{"❯ " + dim + "部署🚀", "  起飞" + reset}, "部署🚀起飞"},
		{"fullwidth Latin letter", []string{"❯ " + dim + "按Ａ", "  继续" + reset}, "按Ａ继续"},
		{"ambiguous width glyph", []string{"❯ " + dim + "检查─", "  结果" + reset}, "检查─ 结果"},
		{"draft", []string{"❯ " + dim + "fix " + reset + "these tests"}, ""},
		{"draft at cursor", []string{"❯ \x1b[7mx" + reset}, ""},
		{"inverse draft followed by dim space", []string{"❯ \x1b[7mx\x1b[27m" + dim + " " + reset}, ""},
		{"inverse draft in suggestion", []string{"❯ " + dim + "review \x1b[22;7mx\x1b[27;2myz" + reset}, ""},
		{"inverse draft on continuation", []string{"❯ " + dim + "review", "  \x1b[22;7mx\x1b[27;2myz" + reset}, ""},
		{"inherited inverse first visible cell", []string{"❯ \x1b[7m", "  x\x1b[27;2myz" + reset}, "xyz"},
		{"concealed suggestion", []string{"❯ " + dim + "\x1b[8mreview" + reset}, ""},
		{"conceal canceled before text", []string{"❯ " + dim + "\x1b[8;28mreview" + reset}, "review"},
		{"shell", []string{"! " + dim + "run the tests" + reset}, ""},
		{"unrecognized", []string{"? " + dim + "run the tests" + reset}, ""},
		{"empty", []string{"❯ \x1b[7m " + reset}, ""},
		{"initial hint", []string{"❯ " + dim + `Try "fix lint"` + reset}, ""},
		{"agent hint", []string{"❯ " + dim + "Message @reviewer" + reset}, ""},
		{"undo hint", []string{"❯ " + dim + "Taking your message back…" + reset}, ""},
		{"queue up hint", []string{"❯ " + dim + "Press up to edit" + reset}, ""},
		{"queue enter hint", []string{"❯ " + dim + "Press Enter to edit that message" + reset}, ""},
		{"resend hint", []string{"❯ " + dim + "Resend your message to try again" + reset}, ""},
		{"rewind hint", []string{"❯ " + dim + "Run /rewind to go back" + reset}, ""},
		{"over limit", []string{"❯ " + dim + strings.Repeat("字", 342) + reset}, ""},
		{"invalid encoding", []string{"❯ " + dim + "\xff" + reset}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := append([]string{"", rule}, tc.rows...)
			rows = append(rows, rule, "  footer")
			pane := chatReadyPane{rows: rows, cols: 100, cursorX: 2, cursorY: 2}
			want := proto.ChatSuggestion{Text: tc.want}
			if got := (claudeAgent{}).ReadChatScreenSuggestion(pane); got != want || !got.Valid() {
				t.Fatalf("suggestion = %+v, want %+v", got, want)
			}
		})
	}
}
