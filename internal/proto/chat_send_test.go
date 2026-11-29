package proto

import (
	"encoding/json"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// chatSectionVectors decodes consecutive, possibly multiline values in jsonc
// blocks, removing only whole-line comments as used in the protocol examples.
func chatSectionVectors(t *testing.T, start, end string) []json.RawMessage {
	t.Helper()
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), start)
	if !ok {
		t.Fatalf("missing section %s", start)
	}
	section, _, ok = strings.Cut(section, end)
	if !ok {
		t.Fatalf("missing section boundary %s", end)
	}
	var values []json.RawMessage
	var block strings.Builder
	inBlock := false
	for _, line := range strings.Split(section, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "```jsonc" {
			if inBlock {
				t.Fatal("nested jsonc block")
			}
			inBlock = true
			continue
		}
		if !inBlock {
			continue
		}
		if trimmed != "```" {
			if !strings.HasPrefix(trimmed, "//") {
				block.WriteString(line)
				block.WriteByte('\n')
			}
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(block.String()))
		for {
			var raw json.RawMessage
			err := decoder.Decode(&raw)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s vector: %v", start, err)
			}
			values = append(values, raw)
		}
		block.Reset()
		inBlock = false
	}
	if inBlock {
		t.Fatal("unterminated jsonc block")
	}
	return values
}

func checkChatVector(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
	if p, ok := v.(interface{ Validate() *Error }); ok {
		if err := p.Validate(); err != nil {
			t.Fatalf("invalid %T vector: %v", v, err)
		}
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("roundtrip %s => %s", raw, out)
	}
}

func TestChatSendProtocolVectors(t *testing.T) {
	counts := map[string]int{}
	for _, raw := range chatSectionVectors(t, "### 6.20 ", "### 6.21 ") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var v any = &ChatSendResult{}
		kind := "result"
		if fields["text"] != nil || fields["attachments"] != nil {
			v, kind = &ChatSendParams{}, "send"
		} else if fields["session"] != nil {
			v, kind = &ChatInterruptParams{}, "interrupt"
		}
		counts[kind]++
		checkChatVector(t, raw, v)
	}
	if want := map[string]int{"send": 3, "interrupt": 1, "result": 10}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("got %v vectors, want %v; review section coverage", counts, want)
	}
}

func TestChatKeysProtocolVectors(t *testing.T) {
	counts := map[string]int{}
	for _, raw := range chatSectionVectors(t, "### 6.21 ", "### 6.22 ") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var v any = &ChatActionResult{}
		kind := "result"
		if fields["session"] != nil {
			v, kind = &ChatKeysParams{}, "params"
		}
		counts[kind]++
		checkChatVector(t, raw, v)
	}
	if want := map[string]int{"params": 1, "result": 2}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("got %v vectors, want %v; review section coverage", counts, want)
	}
}

func TestChatFillProtocolVectors(t *testing.T) {
	counts := map[string]int{}
	for _, raw := range chatSectionVectors(t, "### 6.29 ", "### 6.30 ") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		var v any = &ChatSendResult{}
		kind := "result"
		if fields["session"] != nil {
			v, kind = &ChatFillParams{}, "params"
		}
		counts[kind]++
		checkChatVector(t, raw, v)
	}
	if want := map[string]int{"params": 1, "result": 3}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("got %v vectors, want %v; review section coverage", counts, want)
	}
}

func TestChatFillValidation(t *testing.T) {
	valid := ChatFillParams{Session: "external session", Agent: "future", Token: strings.Repeat("a", ChatTokenHexChars)}
	for _, text := range []string{"!test", "/test", "@", "行\r\nline", strings.Repeat("字", MaxChatFillTextBytes/3) + "x"} {
		p := valid
		p.Text = text
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(*ChatFillParams){
		"empty":      func(p *ChatFillParams) { p.Text = "" },
		"blank":      func(p *ChatFillParams) { p.Text = "\r\n\t\x1b " },
		"too long":   func(p *ChatFillParams) { p.Text = strings.Repeat("x", MaxChatFillTextBytes+1) },
		"bad utf8":   func(p *ChatFillParams) { p.Text = "\xff" },
		"bad token":  func(p *ChatFillParams) { p.Token = strings.Repeat("A", ChatTokenHexChars) },
		"bad target": func(p *ChatFillParams) { p.Session = "x:y" },
	} {
		t.Run(name, func(t *testing.T) {
			p := valid
			p.Text = "answer"
			change(&p)
			if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
				t.Fatalf("validation = %v", err)
			}
		})
	}
}

func TestChatSendValidation(t *testing.T) {
	valid := []ChatSendParams{
		{Session: "ph-web-1", Agent: AgentClaude, Text: "hello"},
		{Session: "external session", Agent: "future", Text: "hello"},
		{Session: "ph-web-1", Text: strings.Repeat("x", MaxChatTextBytes)},
		{Session: "ph-web-1", Text: strings.Repeat("字", MaxChatTextBytes/3) + "x"},
		{Session: "ph-web-1", Text: "\r\n\t你好\x1b\u0085"},
		{Session: "ph-web-1", Text: "/command"}, // agent prefix is a handler refusal
		{Session: "ph-web-1", Attachments: []string{"/" + strings.Repeat("x", MaxChatAttachmentPathBytes-1)}},
		{Session: "ph-web-1", Attachments: []string{"/home/u/../file", "/home/u/文件 'x'"}},
		{Session: "ph-web-1", Attachments: slices.Repeat([]string{"/file"}, MaxChatAttachments), TranscriptPath: "/home/u/record.jsonl"},
	}
	for i, p := range valid {
		if err := p.Validate(); err != nil {
			t.Errorf("valid case %d: %v", i, err)
		}
	}
	invalid := []ChatSendParams{
		{Session: "", Text: "hello"}, {Session: "bad.name", Text: "hello"},
		{Session: "bad\u0085name", Text: "hello"}, {Session: "ph-web-1"},
		{Session: "ph-web-1", Text: "\x00\x1b\u0085\t \n"},
		{Session: "ph-web-1", Text: string([]byte{0xff})},
		{Session: "ph-web-1", Text: strings.Repeat("x", MaxChatTextBytes+1)},
		{Session: "ph-web-1", Attachments: slices.Repeat([]string{"/file"}, MaxChatAttachments+1)},
	}
	for _, attachment := range []string{"", "relative", "/bad\x00path", "/bad\npath", "/bad\u0085path", "/bad\x7fpath", "/" + string([]byte{0xff}), "/" + strings.Repeat("x", MaxChatAttachmentPathBytes)} {
		invalid = append(invalid, ChatSendParams{Session: "ph-web-1", Attachments: []string{attachment}})
	}
	for _, transcript := range []string{"relative", "/home/u/../record", "/home/u/", "/" + strings.Repeat("x", 16384), "/bad\x00path", "/" + string([]byte{0xff})} {
		invalid = append(invalid, ChatSendParams{Session: "ph-web-1", Text: "hello", TranscriptPath: transcript})
	}
	for i, p := range invalid {
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("invalid case %d: %v", i, err)
		}
	}
}

func TestChatKeysAndInterruptValidation(t *testing.T) {
	token := strings.Repeat("a1", ChatTokenHexChars/2)
	for _, key := range []string{"Enter", "Escape", "Tab", "BTab", "Up", "Down", "Left", "Right", "Space", "0", "1", "2", "3", "4", "5", "6", "7", "8", "9"} {
		p := ChatKeysParams{Session: "external session", Agent: "future", Token: token, Keys: []string{key}}
		if !ValidChatKey(key) || p.Validate() != nil {
			t.Errorf("valid key rejected: %s", key)
		}
	}
	for _, key := range []string{"enter", "F1", "C-c", "", "1 ", "00", "\x1b"} {
		p := ChatKeysParams{Session: "ph-web-1", Token: token, Keys: []string{key}}
		if ValidChatKey(key) || p.Validate() == nil {
			t.Errorf("invalid key accepted: %q", key)
		}
	}
	for _, n := range []int{0, 1, MaxChatKeys, MaxChatKeys + 1} {
		p := ChatKeysParams{Session: "ph-web-1", Token: token, Keys: slices.Repeat([]string{"Down"}, n)}
		if (p.Validate() == nil) != (n > 0 && n <= MaxChatKeys) {
			t.Errorf("key count %d", n)
		}
	}
	for _, bad := range []string{"", token[:63], token + "a", strings.ToUpper(token), strings.Repeat("g", 64), strings.Repeat("字", 64), token[:63] + "\n"} {
		p := ChatKeysParams{Session: "ph-web-1", Token: bad, Keys: []string{"Enter"}}
		if ValidChatToken(bad) || p.Validate() == nil {
			t.Error("invalid token accepted")
		}
	}
	if !ValidChatToken(strings.Repeat("0", 64)) || !ValidChatToken(strings.Repeat("abcdef0123456789", 4)) {
		t.Error("valid token rejected")
	}
	for _, session := range []string{"external session", "x;", "-dash", strings.Repeat("字", 256), "", "bad.name", "bad:name", "bad\nname", strings.Repeat("字", 257)} {
		want := (&ChatPromptParams{Session: session}).Validate() == nil
		interrupt := ChatInterruptParams{Session: session, Agent: "future"}
		keys := ChatKeysParams{Session: session, Agent: "future", Token: token, Keys: []string{"Enter"}}
		if (interrupt.Validate() == nil) != want || (keys.Validate() == nil) != want {
			t.Errorf("inconsistent target validation for %q", session)
		}
	}
}

func TestChatTextPreparation(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"a\r\nb\rc", "a\nb\nc"},
		{"a\x1bb\x00\x7f\u0085\u009fc", "abc"},
		{"\t中文\t正文\n  line\t \n\u3000", "\t中文\t正文\n  line"},
		{"  start  middle ", "  start  middle"},
		{"\x00\x1b\t\n", ""},
	} {
		if got := NormalizeChatText(tc.input); got != tc.want {
			t.Errorf("NormalizeChatText(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
	codex, _ := LookupAgent(AgentCodex)
	claude, _ := LookupAgent(AgentClaude)
	for _, input := range []string{"/model", "!ls", " \t\x1b/model", "\u0085\r !ls", "\x00\x1b\x7f\u009f/command"} {
		if text, reason := PrepareChatText(input, codex); text != "" || reason != ChatReasonCommand {
			t.Errorf("command %q => %q, %q", input, text, reason)
		}
		// Claude: ! is shell mode, a slash command goes to Claude.
		want := ""
		if strings.Contains(input, "!") {
			want = ChatReasonCommand
		}
		if text, reason := PrepareChatText(input, claude); reason != want || want == "" && text != NormalizeChatText(input) {
			t.Errorf("Claude command %q => %q, %q", input, text, reason)
		}
	}
	for _, tc := range []struct{ input, want string }{
		{"@foo", "@foo "}, {"use $skill\t\n", "use $skill "},
		{"use \x1b@foo", "use @foo "}, {"use @foo now", "use @foo now"},
		{"hello", "hello"}, {"\n\t", ""},
	} {
		if text, reason := PrepareChatText(tc.input, codex); text != tc.want || reason != "" {
			t.Errorf("Codex %q => %q, %q; want %q", tc.input, text, reason, tc.want)
		}
		if text, reason := PrepareChatText(tc.input, claude); text != NormalizeChatText(tc.input) || reason != "" {
			t.Errorf("Claude %q => %q, %q", tc.input, text, reason)
		}
	}
}

func TestChatTrailingBackslashPreparation(t *testing.T) {
	spec := AgentSpec{ChatTerminalPrefixes: "/", ChatCompletionPrefixes: "@", ChatTrailingBackslashSpace: true}
	for _, tc := range []struct{ input, want, reason string }{
		{"hello\\", "hello\\ ", ""},
		{"hello\\ \t\n\u3000", "hello\\ ", ""},
		{"hello\\\x1b", "hello\\ ", ""},
		{"hello @file\\ \n", "hello @file\\ ", ""},
		{"@file", "@file ", ""},
		{"!shell", "!shell", ""},
		{"hello\\\nworld", "hello\\\nworld", ""},
		{" /help\\", "", ChatReasonCommand},
		{" \n\t", "", ""},
	} {
		if got, reason := PrepareChatText(tc.input, spec); got != tc.want || reason != tc.reason {
			t.Errorf("PrepareChatText(%q) = %q/%q, want %q/%q", tc.input, got, reason, tc.want, tc.reason)
		}
	}
	spec.ChatTrailingBackslashSpace = false
	if got, _ := PrepareChatText("hello\\ \n", spec); got != "hello\\" {
		t.Fatal("flag affected an agent that did not declare it")
	}
}

func TestChatAttachmentInput(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"/home/u/file.png", "/home/u/file.png "},
		{"/home/u/a b.png", "'/home/u/a b.png' "},
		{"/home/u/a'b", "'/home/u/a'\\''b' "},
		{"/home/u/中文.png", "/home/u/中文.png "},
		{"/home/u/中文 空格", "'/home/u/中文 空格' "},
		{"/a_-./+@%,=:0", "/a_-./+@%,=:0 "},
		{"/home/u/$(cmd)", "'/home/u/$(cmd)' "},
	} {
		if got, ok := ChatAttachmentInput(tc.path); !ok || got != tc.want {
			t.Errorf("ChatAttachmentInput(%q) = %q, %v; want %q", tc.path, got, ok, tc.want)
		}
	}
	for _, p := range []string{"", "relative", "/bad\npath", "/bad\tpath", "/bad\u0085path", "/" + string([]byte{0xff})} {
		if got, ok := ChatAttachmentInput(p); ok || got != "" {
			t.Errorf("invalid path accepted: %q", p)
		}
	}
}

func TestChatActionCapabilitiesAndMethods(t *testing.T) {
	for _, spec := range Agents {
		wantPrompt := spec.Kind == AgentClaude || spec.Kind == AgentAgy
		if spec.ChatKeys != wantPrompt || spec.ChatKeys && !spec.ChatPrompt {
			t.Errorf("inconsistent ChatKeys capability: %s", spec.Kind)
		}
		if spec.ChatFill != wantPrompt || spec.ChatFill && !spec.ChatKeys {
			t.Errorf("inconsistent ChatFill capability: %s", spec.Kind)
		}
	}
	for _, method := range []string{MethodChatSend, MethodChatInterrupt, MethodChatKeys, MethodChatFill} {
		if !slices.Contains(ChannelBMethods, method) {
			t.Errorf("missing channel B method %s", method)
		}
	}
}
