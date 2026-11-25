package helper

import (
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// The idle capture is 0.170.0 with a recap rendered in the 0.172.0 format.
func codexRecapTestPane(t *testing.T, name string) chatReadyPane {
	t.Helper()
	screen, err := os.ReadFile(path.Join("testdata", "codex", "screens", name+".ansi"))
	if err != nil {
		t.Fatal(err)
	}
	rows := chatReadyRows(string(screen), 30)
	if rows == nil {
		t.Fatal("fixture has wrong row count")
	}
	cols := 120
	if name == "recap-wrapped" {
		cols = 48
	}
	return chatReadyPane{rows: rows, cols: cols, cursorX: 2, cursorY: 26, cursorVisible: true}
}

func TestCodexChatScreenRecap(t *testing.T) {
	for _, tc := range []struct {
		name, screen string
		edit         func(*chatReadyPane)
		want         proto.ChatRecap
	}{
		{"single line", "recap", nil, proto.ChatRecap{Text: "The focused tests passed."}},
		{"inherited composer marker style", "recap", func(p *chatReadyPane) {
			p.rows[25] = "\x1b[1m"
			p.rows[26] = strings.TrimPrefix(p.rows[26], "\x1b[1m")
		}, proto.ChatRecap{Text: "The focused tests passed."}},
		{"styled placeholder", "recap", func(p *chatReadyPane) {
			p.rows[26] = strings.Replace(p.rows[26], "\x1b[2m", "\x1b[3;2m", 1)
		}, proto.ChatRecap{Text: "The focused tests passed."}},
		{"concealed recap text", "recap", func(p *chatReadyPane) {
			p.rows[24] = "\x1b[2;3m" + codexRecapMarker + "\x1b[8mhidden\x1b[0m"
		}, proto.ChatRecap{}},
		{"next on first line", "recap", func(p *chatReadyPane) {
			p.rows[24] = "\x1b[2;3m" + codexRecapMarker + "Next: Review the changes.\x1b[0m"
		}, proto.ChatRecap{}},
		{"wrapped with next", "recap-wrapped", nil, proto.ChatRecap{
			Text: "已验证两个终端客户端的会话状态，定向测试都通过。", Next: "请在合并前确认移动端能正常打开会话和加载回顾。",
		}},
		{"new user cell", "recap-superseded", nil, proto.ChatRecap{}},
		{"running", "recap-running", nil, proto.ChatRecap{}},
		{"narrow", "recap", func(p *chatReadyPane) { p.cols = 12 }, proto.ChatRecap{}},
		{"hidden cursor", "recap", func(p *chatReadyPane) { p.cursorVisible = false }, proto.ChatRecap{}},
		{"scroll mode", "recap", func(p *chatReadyPane) { p.inMode = true }, proto.ChatRecap{}},
		{"missing marker", "recap-wrapped", func(p *chatReadyPane) { p.rows[21] = codexRecapIndent + "continued" }, proto.ChatRecap{}},
		{"missing body", "recap-wrapped", func(p *chatReadyPane) {
			p.rows[21], p.rows[22] = codexRecapMarker, codexRecapIndent+"Next: Choose a date."
		}, proto.ChatRecap{}},
		{"gap in cell", "recap-wrapped", func(p *chatReadyPane) { p.rows[22] = "" }, proto.ChatRecap{}},
		{"rocket and wide rune", "recap", func(p *chatReadyPane) {
			p.rows[23] = "\x1b[2;3m" + codexRecapMarker + "部署🚀"
			p.rows[24] = codexRecapIndent + "起飞。\x1b[0m"
		}, proto.ChatRecap{Text: "部署🚀起飞。"}},
		{"two byte caps", "recap", func(p *chatReadyPane) {
			p.rows[23] = codexRecapMarker + strings.Repeat("字", 1400)
			p.rows[24] = codexRecapIndent + "Next: " + strings.Repeat("界", 1400)
		}, proto.ChatRecap{Text: strings.Repeat("字", 1365), Next: strings.Repeat("界", 1365), Truncated: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pane := codexRecapTestPane(t, tc.screen)
			if tc.edit != nil {
				tc.edit(&pane)
			}
			if got := (codexAgent{}).ReadChatScreenRecap(pane); got != tc.want || !got.Valid() {
				t.Fatalf("recap = %+v, want %+v", got, tc.want)
			}
		})
	}
}
