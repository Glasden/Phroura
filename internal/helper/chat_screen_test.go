package helper

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestChatScreenSGR(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  []proto.ChatSpan
	}{
		{"a\x1b[0mb  ", []proto.ChatSpan{{Text: "ab"}}},
		{"\x1b[1;2;3;4:3;7mA\x1b[22;23;24;27mB", []proto.ChatSpan{{Text: "A", Bold: true, Dim: true, Italic: true, Underline: true, Reverse: true}, {Text: "B"}}},
		{"\x1b[31;104mA\x1b[39;49mB", []proto.ChatSpan{{Text: "A", FG: &proto.ChatColor{Index: 1}, BG: &proto.ChatColor{Index: 12}}, {Text: "B"}}},
		{"\x1b[38;5;201;48;2;1;2;3mA", []proto.ChatSpan{{Text: "A", FG: &proto.ChatColor{Index: 201}, BG: &proto.ChatColor{RGB: "#010203"}}}},
		{"\x1b[38:2::1:2:3;48:5:42mA", []proto.ChatSpan{{Text: "A", FG: &proto.ChatColor{RGB: "#010203"}, BG: &proto.ChatColor{Index: 42}}}},
		{"\x1b[38:2:1:2:3mA", []proto.ChatSpan{{Text: "A", FG: &proto.ChatColor{RGB: "#010203"}}}},
		{"a\x1b[5;9;999m\x1b[2K\x1b]8;;private\x07b\x1b]8;;\x1b\\\x1bPprivate\x1b\\\x00\t\x7f\u0080", []proto.ChatSpan{{Text: "ab"}}},
		{"a \x1b[44m  \x1b[49m ", []proto.ChatSpan{{Text: "a "}, {Text: "  ", BG: &proto.ChatColor{Index: 4}}}},
		{"  ", []proto.ChatSpan{}},
	} {
		got, _ := parseChatScreen([]string{tc.input})
		if !reflect.DeepEqual(got[0], tc.want) {
			t.Fatalf("SGR got %#v want %#v", got[0], tc.want)
		}
	}
	lines, _ := parseChatScreen([]string{"\x1b[31mred", "still red\x1b[0m"})
	if lines[1][0].FG.Index != 1 {
		t.Fatal("style did not carry across rows")
	}
}

func TestChatScreenToken(t *testing.T) {
	lines, _ := parseChatScreen([]string{"hello\x1b[31m world"})
	token := chatScreenToken("%1", 100, 200, 80, 24, 3, lines)
	if token != chatScreenToken("%1", 100, 200, 80, 24, 3, lines) || !proto.ValidChatToken(token) {
		t.Fatal("unstable token")
	}
	for _, other := range []string{
		chatScreenToken("%2", 100, 200, 80, 24, 3, lines), chatScreenToken("%1", 101, 200, 80, 24, 3, lines),
		chatScreenToken("%1", 100, 201, 80, 24, 3, lines), chatScreenToken("%1", 100, 200, 81, 24, 3, lines),
		chatScreenToken("%1", 100, 200, 80, 25, 3, lines), chatScreenToken("%1", 100, 200, 80, 24, 4, lines),
	} {
		if other == token {
			t.Fatal("metadata change kept token")
		}
	}
	for _, screen := range []string{"Hello\x1b[31m world", "hello\x1b[32m world"} {
		changed, _ := parseChatScreen([]string{screen})
		if token == chatScreenToken("%1", 100, 200, 80, 24, 3, changed) {
			t.Fatal("visible change kept token")
		}
	}
}

func TestChatScreenBound(t *testing.T) {
	first := 0
	styled, plain := parseChatScreen([]string{strings.Repeat("x", 300<<10), strings.Repeat("y", 300<<10), "Do you want to proceed?"})
	result := proto.ChatPromptResult{Open: true, First: &first, Last: 2, Cols: 80, Rows: 24}
	screen := makeChatScreen("%1", 100, result, styled, plain, claudeAgent{})
	raw, _ := json.Marshal(screen)
	if len(raw) > proto.MaxChatScreenBytes || screen.Cut != 1 || len(screen.Lines) != 2 {
		t.Fatal("screen bound/cut incorrect")
	}
	if screen.Token != chatScreenToken("%1", 100, 0, 80, 24, 0, styled) {
		t.Fatal("truncation lost original token")
	}
	if err := screen.Validate(); err != nil {
		t.Fatal(err)
	}
}
