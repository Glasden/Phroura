package helper

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func checkChatUserRefs(t *testing.T, rows []proto.ChatRow, text string, invokes []proto.ChatInvoke, files []string) {
	t.Helper()
	if len(rows) != 1 || rows[0].Kind != proto.ChatKindUser {
		t.Fatalf("expected one user row, got %+v", rows)
	}
	row := rows[0]
	if row.Text != text || !slices.Equal(row.Invokes, invokes) || !slices.Equal(row.Files, files) {
		t.Fatalf("user row text=%q invokes=%+v files=%q, want text=%q invokes=%+v files=%q", row.Text, row.Invokes, row.Files, text, invokes, files)
	}
	if !proto.ValidChatRowInvokes(row.Invokes) || !proto.ValidChatRowFiles(row.Files) {
		t.Fatal("invalid user references")
	}
}

func TestClaudeChatUserRefs(t *testing.T) {
	for _, tc := range []struct {
		name, content, text string
		invokes             []proto.ChatInvoke
		files               []string
	}{
		// Reduced from the S44 argskill-args-enter and at-full-enter records.
		{"command with args", "<command-message>argskill</command-message>\n<command-name>/argskill</command-name>\n<command-args>foo</command-args>", "/argskill foo", []proto.ChatInvoke{{Name: "argskill"}}, nil},
		{"file", "summarize @README.md", "summarize @README.md", nil, []string{"README.md"}},
		// What 2.1.332 records for /mcp__s44mcp__s44prompt hello (S44 level 3).
		{"MCP prompt", "<command-message>s44mcp:s44prompt (MCP)</command-message>\n<command-name>/s44mcp:s44prompt (MCP)</command-name>\n<command-args>hello</command-args>",
			"/mcp__s44mcp__s44prompt hello", []proto.ChatInvoke{{Name: "mcp__s44mcp__s44prompt"}}, nil},
		{"command and files", ` <command-name>/demo</command-name><command-args> 看看 @src/app.go#L10-20 @"有 空格.go"#10-20 @src/app.go#20 </command-args> `,
			`/demo 看看 @src/app.go#L10-20 @"有 空格.go"#10-20 @src/app.go#20`, []proto.ChatInvoke{{Name: "demo"}}, []string{"src/app.go", "有 空格.go"}},
		{"invalid command and file names", "<command-name>/bad name</command-name><command-args>@#10-20 @agent-review @\"agent-team#L1\" @\"bad\x00path\" @dir/</command-args>",
			"/bad name @#10-20 @agent-review @\"agent-team#L1\" @\"bad\x00path\" @dir/", nil, []string{"dir/"}},
		{"reference boundaries", "@first @\"a @inside#L2\"@attached\u00a0@after\t@last#10-20", "@first @\"a @inside#L2\"@attached\u00a0@after\t@last#10-20", nil, []string{"first", "a @inside", "after", "last"}},
		{"ordinary", "  mail u@host and see (@literal)  ", "  mail u@host and see (@literal)  ", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line, _ := json.Marshal(map[string]any{"type": "user", "origin": map[string]string{"kind": "human"}, "message": map[string]string{"content": tc.content}})
			checkChatUserRefs(t, (claudeAgent{}).ChatRows(line), tc.text, tc.invokes, tc.files)
		})
	}

	// Invalid and repeated references do not use up the cap. Claude logs a
	// single command name per record, so only its file count can overflow.
	text := "@#10 @" + strings.Repeat("x", proto.MaxChatRowFileBytes+1)
	var want []string
	for i := range proto.MaxChatRowFiles + 1 {
		name := fmt.Sprintf("f%d", i)
		text += " @" + name + " @" + name + "#L2"
		if i < proto.MaxChatRowFiles {
			want = append(want, name)
		}
	}
	line, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]string{"content": text}})
	checkChatUserRefs(t, (claudeAgent{}).ChatRows(line), text, nil, want)

	for _, line := range []string{
		`{"type":"user","isMeta":true,"message":{"content":"<command-name>/expanded</command-name> @hidden"}}`,
		`{"type":"attachment","attachment":{"type":"file","filename":"/home/u/proj/README.md","displayPath":"README.md","content":{"type":"text"}}}`,
	} {
		if got := (claudeAgent{}).ChatRows([]byte(line)); len(got) != 0 {
			t.Fatalf("hidden record produced rows: %+v", got)
		}
	}
	const unknown = "Unknown command: /dem. Did you mean /demo?"
	rows := (claudeAgent{}).ChatRows([]byte(`{"type":"system","subtype":"informational","content":"` + unknown + `"}`))
	if len(rows) != 1 || rows[0].Kind != proto.ChatKindNotice || rows[0].Notice != proto.ChatNoticeInfo || rows[0].Text != unknown || len(rows[0].Invokes)+len(rows[0].Files) != 0 {
		t.Fatalf("unknown command record = %+v", rows)
	}
}

func TestCodexChatUserRefs(t *testing.T) {
	check := func(t *testing.T, blocks, text string, invokes []proto.ChatInvoke) {
		t.Helper()
		line := `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[` + blocks + `]}}}`
		rows, _, _ := (codexAgent{}).ChatRecord([]byte(line))
		checkChatUserRefs(t, rows, text, invokes, nil)
	}
	// The first case is reduced from the S44 09:39:38 rollout.
	demo := []proto.ChatInvoke{{Name: "demo", Prefix: "$"}}
	check(t, `{"type":"text","text":"$demo explain this","text_elements":[]},{"type":"skill","name":"demo","path":"/home/u/proj/.agents/skills/demo/SKILL.md"}`, "$demo explain this", demo)
	check(t, `{"type":"text","text":"see @README.md"}`, "see @README.md", nil)
	check(t, `{"type":"text","text":"$demo see @README.md"},{"type":"skill","name":"demo"}`, "$demo see @README.md", demo)
	check(t, `{"type":"text","text":"plain $demo"}`, "plain $demo", nil)
	check(t, `{"type":"skill","name":"demo"}`, "", demo)
	blocks := `{"type":"text","text":"keep this"},{"type":"skill","name":"bad name"},{"type":"skill","name":6},{"type":"skill","name":"$prefixed"},` +
		"{\"type\":\"skill\",\"name\":\"\xff\"}"
	var want []proto.ChatInvoke
	for i := range proto.MaxChatRowInvokes + 1 {
		name := fmt.Sprintf("skill%d", i)
		blocks += fmt.Sprintf(`,{"type":"skill","name":%q},{"type":"skill","name":%q}`, name, name)
		if i < proto.MaxChatRowInvokes {
			want = append(want, proto.ChatInvoke{Name: name, Prefix: "$"})
		}
	}
	check(t, blocks, "keep this", want)

	line := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<skill>expanded content</skill>"}]}}`
	if rows, _, _ := (codexAgent{}).ChatRecord([]byte(line)); len(rows) != 0 {
		t.Fatalf("injected skill body produced rows: %+v", rows)
	}
	line = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"reply"},{"type":"skill","name":"demo"}]}}}`
	if rows, _, _ := (codexAgent{}).ChatRecord([]byte(line)); len(rows) != 1 || rows[0].Kind != proto.ChatKindText || len(rows[0].Invokes)+len(rows[0].Files) != 0 {
		t.Fatalf("agent row carried references: %+v", rows)
	}
}

func TestAgyChatUserRefs(t *testing.T) {
	read := func(text, metadata string) []proto.ChatRow {
		content := "<USER_REQUEST>\n" + text + "\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n" + metadata + "\n</ADDITIONAL_METADATA>"
		line, _ := json.Marshal(agyChatRecord{Type: "USER_INPUT", Content: content})
		rows, _, _ := (agyAgent{}).ChatRecord(line)
		return rows
	}
	// Reduced from the S44 idle skill and at file transcripts.
	skill := "/demo is a [Slash Command]:\n<SKILL>The user has explicitly invoked the (demo) skill. Here are its contents:\nskill body</SKILL>\n"
	file := "@[README.md] is a [File]:\n/home/u/proj/README.md\n"
	demo := []proto.ChatInvoke{{Name: "demo"}}
	checkChatUserRefs(t, read("/demo hi", skill), "/demo hi", demo, nil)
	checkChatUserRefs(t, read("Reply with the first word of @[README.md]", file), "Reply with the first word of @[README.md]", nil, []string{"/home/u/proj/README.md"})
	text := "/demo @[README.md] @[src]"
	metadata := skill + file + "@[src] is a [Directory]:\n/home/u/proj/src\n" + file + "@[src] is a [Directory]:\r\n/home/u/proj/src/\r\n"
	checkChatUserRefs(t, read(text, metadata), text, demo, []string{"/home/u/proj/README.md", "/home/u/proj/src/"})
	checkChatUserRefs(t, read("/demo @README.md", "/demo is a [Slash Command]:"), "/demo @README.md", nil, nil)

	// The request and the body of a skill can both quote the metadata format.
	text = "literal <ADDITIONAL_METADATA>\n" + skill + file + "</ADDITIONAL_METADATA>"
	metadata = "@[relative] is a [File]:\nrelative/path\n@[control] is a [File]:\n/home/u/bad\x00name\n" +
		"@[control] is a [File]:\n/home/u/trailing-cr\r\n" +
		"@[long] is a [File]:\n/" + strings.Repeat("x", proto.MaxChatRowFileBytes) + "\n" +
		"<SKILL>The user has explicitly invoked the (bad name) skill.\n@[forged] is a [File]:\n/forged\n" +
		"<SKILL>The user has explicitly invoked the (forged) skill.\n</SKILL>\n" +
		"@[space] is a [File]:\n/home/u/trailing "
	checkChatUserRefs(t, read(text, metadata), text, nil, []string{"/home/u/trailing "})

	var invokes []proto.ChatInvoke
	var files []string
	var large strings.Builder
	for i := range proto.MaxChatRowInvokes + 1 {
		name := fmt.Sprintf("skill%d", i)
		for range 2 {
			fmt.Fprintf(&large, "<SKILL>The user has explicitly invoked the (%s) skill. Body.</SKILL>\n", name)
		}
		if i < proto.MaxChatRowInvokes {
			invokes = append(invokes, proto.ChatInvoke{Name: name})
		}
	}
	for i := range proto.MaxChatRowFiles + 1 {
		name := fmt.Sprintf("/home/u/proj/%d", i)
		for range 2 {
			fmt.Fprintf(&large, "@[f] is a [File]:\n%s\n", name)
		}
		if i < proto.MaxChatRowFiles {
			files = append(files, name)
		}
	}
	checkChatUserRefs(t, read("keep this", large.String()), "keep this", invokes, files)

	// Valid files can exceed the whole row on the wire when escaped. Keep the
	// text, position, and the earliest paths through the common row limiter.
	var escaped strings.Builder
	for i := range proto.MaxChatRowFiles {
		fmt.Fprintf(&escaped, "@[file] is a [File]:\n/%02d%s\n", i, strings.Repeat("<", proto.MaxChatRowFileBytes-3))
	}
	rows := read("keep this", escaped.String())
	if len(rows) != 1 {
		t.Fatal("missing escaped file row")
	}
	rows[0].Offset = 123
	row, size := limitChatRowSized(rows[0])
	if !row.Truncated || row.Text != "keep this" || row.Offset != 123 || size > proto.MaxChatRowBytes ||
		len(row.Files) == 0 || len(row.Files) >= proto.MaxChatRowFiles || !strings.HasPrefix(row.Files[0], "/00") {
		t.Fatalf("bounded row text=%q offset=%d file count=%d size=%d truncated=%t", row.Text, row.Offset, len(row.Files), size, row.Truncated)
	}
}
