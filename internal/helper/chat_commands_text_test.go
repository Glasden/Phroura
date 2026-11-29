package helper

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestChatCommandDetail(t *testing.T) {
	for _, tc := range []struct {
		in    string
		limit int
		want  string
	}{
		{"plain", 10, "plain"},
		{"  Reference for the API.\nTRIGGER — read FIRST\r\n\tthen act ", 100, "Reference for the API. TRIGGER — read FIRST then act"},
		{"bell\u0007 and\u0000nul", 100, "bell andnul"},
		{"a\u00a0b", 100, "a b"},
		{"€€€", 7, "€€"},
		{"ab\n\ncd", 4, "ab c"},
		{"\n\t", 10, ""},
	} {
		if got := chatCommandDetail(tc.in, tc.limit); got != tc.want || !utf8.ValidString(got) || len(got) > tc.limit {
			t.Errorf("chatCommandDetail(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
		}
	}
	long := strings.Repeat("x\n", 1<<20)
	if got := chatCommandDetail(long, 1024); len(got) != 1024 || strings.ContainsAny(got, "\n") {
		t.Errorf("long input: %d bytes", len(got))
	}
}

func TestClaudeMCPCommandName(t *testing.T) {
	for in, want := range map[string]string{
		"s44mcp:s44prompt (MCP)":                "mcp__s44mcp__s44prompt",
		"plugin:context7:docs:lookup (MCP)":     "mcp__plugin_context7_docs__lookup",
		"my server.v2:ask (MCP)":                "mcp__my_server_v2__ask",
		"claude.ai  Google Drive :search (MCP)": "mcp__claude_ai_Google_Drive__search",
		"emoji😀srv:p (MCP)":                     "mcp__emoji__srv__p",
		"ask":                                   "ask",
		"demo":                                  "demo",
		":p (MCP)":                              "",
		"srv: (MCP)":                            "",
	} {
		if got := claudeMCPCommandName(in); got != want {
			t.Errorf("claudeMCPCommandName(%q) = %q, want %q", in, got, want)
		}
	}
}
