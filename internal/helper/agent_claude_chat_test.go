package helper

import (
	"bufio"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"phroura/internal/proto"
)

var updateChatGolden = flag.Bool("update-chat", false, "update the sanitized Claude chat golden")

func TestClaudeChatGolden(t *testing.T) {
	f, err := os.Open("testdata/chat/claude.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	all := [][]proto.ChatRow{}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), proto.MaxChatLineBytes)
	for scan.Scan() {
		rows := (claudeAgent{}).ChatRows(scan.Bytes())
		if rows == nil {
			rows = []proto.ChatRow{}
		}
		all = append(all, rows)
	}
	if scan.Err() != nil {
		t.Fatal(scan.Err())
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	name := "testdata/chat/claude.rows.json"
	if *updateChatGolden {
		if err := os.WriteFile(name, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != string(want) {
		t.Fatal("Claude chat golden differs; review before -update-chat")
	}
}
func TestClaudeChatMapping(t *testing.T) {
	tests := []struct {
		name, line, kind, text, notice string
		count                          int
	}{
		{"text", `{"type":"assistant","message":{"content":[{"type":"text","text":" hi "}]}}`, "text", " hi ", "", 1},
		{"empty text", `{"type":"assistant","message":{"content":[{"type":"text","text":" (no content) "},{"type":"text","text":"  "},{"type":"redacted_thinking"}]}}`, "", "", "", 0},
		{"thinking", `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"why"}]}}`, "thinking", "why", "", 1},
		{"empty thinking", `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":" "}]}}`, "", "", "", 0},
		{"api", `{"type":"assistant","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}}`, "notice", "ab", "apiError", 1},
		{"interrupted id", `{"type":"user","interruptedMessageId":"x","message":{"content":"ignored"}}`, "notice", "", "interrupted", 1},
		{"user string", `{"type":"user","message":{"content":" hi  there "}}`, "user", "hi  there", "", 1},
		{"user blocks", `{"type":"user","message":{"content":[{"type":"text","text":"one"},{"type":"text","text":"two"}]}}`, "user", "onetwo", "", 1},
		{"user images", `{"type":"user","message":{"content":[{"type":"image"}]}}`, "user", "", "", 1},
		{"meta", `{"type":"user","isMeta":true,"message":{"content":"<local-command-caveat>x</local-command-caveat>"}}`, "", "", "", 0},
		{"compact summary", `{"type":"user","isCompactSummary":true,"message":{"content":"hi"}}`, "", "", "", 0},
		{"visible only", `{"type":"user","isVisibleInTranscriptOnly":true,"message":{"content":"hi"}}`, "", "", "", 0},
		{"queued human", `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"human"},"prompt":"hello"}}`, "user", "hello", "", 1},
		{"queued default", `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":[{"type":"text","text":"hello"}]}}`, "user", "hello", "", 1},
		{"queued agent", `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"agent"},"prompt":"hello"}}`, "notice", "hello", "info", 1},
		{"queued task", `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"task-notification","prompt":"<task-notification><summary>done</summary></task-notification>"}}`, "notice", "done", "task", 1},
		{"other attachment", `{"type":"attachment","attachment":{"type":"other","prompt":"hello"}}`, "", "", "", 0},
		{"compacted", `{"type":"system","subtype":"compact_boundary"}`, "notice", "", "compacted", 1},
		{"turn end", `{"type":"system","subtype":"turn_duration","durationMs":42}`, "notice", "", "turnEnd", 1},
		{"local command", `{"type":"system","subtype":"local_command","content":"<command-name>/test</command-name>"}`, "user", "/test", "", 1},
		{"info", `{"type":"system","subtype":"informational","content":"hi"}`, "notice", "hi", "info", 1},
		{"other system", `{"type":"system","subtype":"stop_hook_summary"}`, "", "", "", 0},
		{"other type", `{"type":"mode"}`, "", "", "", 0},
		{"sidechain", `{"type":"user","isSidechain":true,"message":{"content":"hidden"}}`, "", "", "", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows := (claudeAgent{}).ChatRows([]byte(tc.line))
			if len(rows) != tc.count {
				t.Fatalf("rows=%+v", rows)
			}
			if len(rows) > 0 && (rows[0].Kind != tc.kind || rows[0].Text != tc.text || rows[0].Notice != tc.notice) {
				t.Fatalf("rows=%+v", rows)
			}
		})
	}
	rows := (claudeAgent{}).ChatRows([]byte(`{"type":"user","message":{"content":[{"type":"image"},{"type":"image"}]}}`))
	if rows[0].Images != 2 {
		t.Fatal(rows)
	}
}
func TestClaudeChatUserRules(t *testing.T) {
	for _, tc := range []struct{ in, kind, text, notice string }{
		{"<pasted_content>\nhello\n</pasted_content>", "user", "hello", ""},
		{"<pasted_content id=\"x\">\r\n<command-name>literal</command-name>\r\n</pasted_content id=\"x\">", "user", "<command-name>literal</command-name>", ""},
		{"<pasted_content>not wrapped</pasted_content>", "user", "<pasted_content>not wrapped</pasted_content>", ""},
		{"<bash-input>ls  -l</bash-input>", "user", "!ls  -l", ""},
		{"<bash-input><bash-input>x</bash-input></bash-input>", "", "", ""},
		{"<command-name>/test</command-name><command-args>  one two </command-args>", "user", "/test one two", ""},
		{"<command-name>  </command-name><command-args> args </command-args>", "", "", ""},
		{"<command-message>test</command-message><command-name>\n\t</command-name>", "", "", ""},
		{"<command-name>  /test  </command-name>", "user", "/test", ""},
		{"<command-message>test</command-message><command-name>/test</command-name>", "user", "/test", ""},
		{"<local-command-stdout>one</local-command-stdout><bash-stderr>two</bash-stderr>", "notice", "one\ntwo", "command"},
		{"<local-command-stderr>err</local-command-stderr>", "notice", "err", "command"},
		{"<bash-stdout>out</bash-stdout>", "notice", "out", "command"},
		{"<bash-stderr> </bash-stderr>", "", "", ""},
		{"<task-notification id=\"x\"><summary>done</summary></task-notification>", "notice", "done", "task"},
		{"<task-notification>nothing</task-notification>", "", "", ""},
		{"[ReQuest interrupted by user]", "notice", "", "interrupted"},
		{"<system-reminder>noise</system-reminder>", "", "", ""},
		// With no origin, retain the observed harness fallback for this prefix.
		{" a message arrived from bob", "", "", ""},
		{"<custom>literal</custom>", "user", "<custom>literal</custom>", ""},
		{" hi\n  there ", "user", "hi\n  there", ""},
		{" ", "", "", ""},
	} {
		rows := claudeChatUser(tc.in)
		if tc.kind == "" {
			if len(rows) != 0 {
				t.Errorf("%s: %+v", tc.in, rows)
			}
			continue
		}
		if len(rows) != 1 || rows[0].Kind != tc.kind || rows[0].Text != tc.text || rows[0].Notice != tc.notice {
			t.Errorf("%s: %+v", tc.in, rows)
		}
	}
	for _, text := range []string{"<pasted_content>\na<pasted_content>\n</pasted_content>", "<pasted_content id=\"a\">\nx\n</pasted_content id=\"b\">"} {
		if _, ok := unwrapClaudePastedContent(text); ok {
			t.Fatal(text)
		}
	}
}
func TestClaudeChatThinkingBoundaries(t *testing.T) {
	for _, tc := range []struct {
		duration string
		chars    int
		kind     string
	}{
		{"199", 399, "text"}, {"200", 399, "thinking"}, {"199", 400, "thinking"}, {"0", 1, "text"}, {"", 1, "thinking"},
	} {
		raw := `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"` + strings.Repeat("中", tc.chars) + `"}]}}`
		if tc.duration != "" {
			raw = strings.TrimSuffix(raw, "}") + `,"thinkingDurationMs":` + tc.duration + `}`
		}
		rows := (claudeAgent{}).ChatRows([]byte(raw))
		if len(rows) != 1 || rows[0].Kind != tc.kind || rows[0].FromThinking != (tc.kind == "text") {
			t.Fatalf("%+v: %+v", tc, rows)
		}
	}
}
func TestClaudeChatTools(t *testing.T) {
	line := `{"type":"assistant","timestamp":"2026-11-07T10:33:25.373Z","message":{"content":[{"type":"tool_use","id":"t","name":"Other","input":{"z":"one\ntwo","a": {"k":1},"b":false}}]}}`
	rows := (claudeAgent{}).ChatRows([]byte(line))
	if len(rows) != 1 || rows[0].Text != "z: one\ntwo\na: {\"k\":1}\nb: false" || rows[0].At == "" {
		t.Fatal(rows)
	}
	keys := map[string]string{"Bash": "command", "Read": "file_path", "Write": "file_path", "Edit": "file_path", "NotebookEdit": "notebook_path", "Grep": "pattern", "Glob": "pattern", "WebFetch": "url", "WebSearch": "query", "ToolSearch": "query", "Agent": "description", "Task": "description", "Skill": "skill"}
	for tool, key := range keys {
		r := claudeChatTool(claudeChatBlock{Name: tool, Input: json.RawMessage(`{"` + key + `":"\n  hello  world\nignored"}`)})
		if r.Summary != "hello world" {
			t.Fatal(r)
		}
		if tool == "Bash" && r.Text != "\n  hello  world\nignored" {
			t.Fatal(r)
		}
	}
	r := claudeChatTool(claudeChatBlock{Name: "Other", ID: strings.Repeat("中", 100), Input: json.RawMessage(`[ 1, "x" ]`)})
	if r.Text != `[1,"x"]` || len(r.ToolID) > 128 {
		t.Fatal(r)
	}
	r = claudeChatTool(claudeChatBlock{Name: "Other", Input: json.RawMessage(`{"":"unrelated"}`)})
	if r.Summary != "" || r.Text != ": unrelated" {
		t.Fatal(r)
	}

	for _, tc := range []struct{ content, text string }{{`"hi"`, "hi"}, {`[{"type":"text","text":"one"},{"type":"image"},{"type":"other"},{"type":"text","text":"two"}]`, "one\n[image]\ntwo"}, {`null`, ""}, {`[]`, ""}} {
		raw := `{"type":"user","isMeta":true,"message":{"content":[{"type":"tool_result","tool_use_id":"t","is_error":true,"content":` + tc.content + `}]}}`
		rows := (claudeAgent{}).ChatRows([]byte(raw))
		if len(rows) != 1 || rows[0].Kind != "toolResult" || rows[0].ToolID != "t" || !rows[0].Error || rows[0].Text != tc.text {
			t.Fatal(rows)
		}
	}
}
func TestClaudeChatBadLines(t *testing.T) {
	good := []byte(`{"type":"user","message":{"content":"good"}}`)
	want := (claudeAgent{}).ChatRows(good)
	for _, bad := range []string{"{", `{"type":1}`, `{"type":"assistant","message":{"content":42}}`, `{"type":"user","message":{"content":[{"type":"text","text":1}]}}`, `{"type":"assistant","thinkingDurationMs":"bad"}`, `{"type":"user","isMeta":"bad"}`, `{"type":"user","message":{"content":[{"type":"tool_result","content":{}}]}}`} {
		all := []proto.ChatRow{}
		for _, line := range [][]byte{good, []byte(bad), good} {
			all = append(all, (claudeAgent{}).ChatRows(line)...)
		}
		if !reflect.DeepEqual(all, append(append([]proto.ChatRow{}, want...), want...)) {
			t.Fatalf("bad line not skipped: %s", bad)
		}
	}
	for _, p := range []string{"/config/projects/dir/f.jsonl", "/a/b/projects/dir/f.jsonl"} {
		if !(claudeAgent{}).ChatPath(p) {
			t.Fatal(p)
		}
	}
	for _, p := range []string{"relative/projects/d/f.jsonl", "/config/projects/d/../f.jsonl", "/config/projects/d/f.txt", "/config/projects/f.jsonl", "/projects/d/f.jsonl"} {
		if (claudeAgent{}).ChatPath(p) {
			t.Fatal(p)
		}
	}
}

func TestClaudeChatHarnessRecognition(t *testing.T) {
	for _, tag := range []string{"agent-message", "bash-input", "bash-stderr", "bash-stdout", "command-args", "command-message", "command-name", "cross-session-message", "fork-boilerplate", "local-command-caveat", "local-command-stderr", "local-command-stdout", "mcp-polling-update", "mcp-resource-update", "system-reminder", "task-notification", "teammate-message", "user-memory-input", "user-prompt-submit-hook"} {
		for _, suffix := range []string{"", ">", " arg=\"x\">", "\u00a0x"} {
			if !knownClaudeHarness(" \t<" + strings.ToUpper(tag) + suffix) {
				t.Fatalf("missed harness tag %s%s", tag, suffix)
			}
		}
		if knownClaudeHarness("<" + tag + "-custom>") {
			t.Fatal("overbroad harness match")
		}
	}
	for _, prefix := range []string{"<channel source=", "a message arrived from ", "another claude session sent a message", "no response requested.", "caveat: the messages below were generated by the user while running local commands", "this session is being continued from a previous conversation"} {
		if !knownClaudeHarness(strings.ToUpper(prefix) + "x") {
			t.Fatal(prefix)
		}
	}
	if knownClaudeHarness(strings.Repeat("x", 256) + "<system-reminder>") {
		t.Fatal("scanned beyond the prefix")
	}
}

func TestClaudeChatNullFields(t *testing.T) {
	tests := []struct {
		name, line string
		want       []proto.ChatRow
	}{
		{"null thinking duration", `{"type":"assistant","thinkingDurationMs":null,"message":{"content":[{"type":"thinking","thinking":"reason"}]}}`, []proto.ChatRow{{Kind: proto.ChatKindThinking, Text: "reason"}}},
		{"null text block", `{"type":"assistant","message":{"content":[{"type":"text","text":null},{"type":"text","text":"kept"}]}}`, []proto.ChatRow{{Kind: proto.ChatKindText, Text: "kept"}}},
		{"null content element", `{"type":"assistant","message":{"content":[null,{"type":"text","text":"kept"}]}}`, []proto.ChatRow{{Kind: proto.ChatKindText, Text: "kept"}}},
		{"null meta flag", `{"type":"user","isMeta":null,"message":{"content":"kept"}}`, []proto.ChatRow{{Kind: proto.ChatKindUser, Text: "kept"}}},
		{"null error flag", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","is_error":null,"content":"done"}]}}`, []proto.ChatRow{{Kind: proto.ChatKindToolResult, ToolID: "t", Text: "done"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := (claudeAgent{}).ChatRows([]byte(tc.line))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("rows=%+v, want %+v", got, tc.want)
			}
		})
	}
}
func TestClaudeChatBranchFields(t *testing.T) {
	for _, line := range []string{
		`{"type":"user","content":[],"message":{"content":"kept"}}`,
		`{"type":"user","thinkingDurationMs":"unused","timestamp":{},"message":{"content":"kept"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"kept","is_error":{}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"unknown","name":{}},{"type":"text","text":"kept"}]}}`,
		`{"type":"user","attachment":42,"message":{"content":"kept"}}`,
		`{"type":"assistant","content":[],"attachment":"irrelevant","message":{"content":[{"type":"text","text":"kept"}]}}`,
		`{"type":"system","subtype":"informational","content":"kept","message":[],"attachment":42}`,
	} {
		rows := (claudeAgent{}).ChatRows([]byte(line))
		if len(rows) != 1 || rows[0].Text != "kept" {
			t.Fatalf("%s: %+v", line, rows)
		}
	}
	for _, line := range []string{
		`{"type":"attachment","attachment":{"type":"other","origin":"irrelevant","commandMode":[],"prompt":42}}`,
		`{"type":"system","subtype":"compact_boundary","content":[],"message":42}`,
	} {
		rows := (claudeAgent{}).ChatRows([]byte(line))
		if strings.Contains(line, "compact_boundary") {
			if len(rows) != 1 || rows[0].Notice != proto.ChatNoticeCompacted {
				t.Fatal(rows)
			}
		} else if len(rows) != 0 {
			t.Fatal(rows)
		}
	}
	for _, line := range []string{
		`{"type":"user","message":[]}`,
		`{"type":"assistant","message":42}`,
		`{"type":"system","subtype":"informational","content":[]}`,
	} {
		if rows := (claudeAgent{}).ChatRows([]byte(line)); len(rows) != 0 {
			t.Fatalf("%s: %+v", line, rows)
		}
	}
}
func TestClaudeChatQueuedImages(t *testing.T) {
	for _, tc := range []struct {
		prompt, text string
		images       int
	}{
		{`[{"type":"image"},{"type":"text","text":"hello"},{"type":"image"}]`, "hello", 2},
		{`[{"type":"image"}]`, "", 1},
	} {
		line := `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"human"},"prompt":` + tc.prompt + `}}`
		rows := (claudeAgent{}).ChatRows([]byte(line))
		if len(rows) != 1 || rows[0].Kind != proto.ChatKindUser || rows[0].Text != tc.text || rows[0].Images != tc.images {
			t.Fatal(rows)
		}
	}
}

func TestClaudeChatUserOrigins(t *testing.T) {
	texts := []struct {
		text                       string
		missingKind, missingNotice string
	}{
		{"No response requested. Please fix README", "", ""},
		{"A message arrived from customer support; please draft a reply", "", ""},
		{"[request interruptedness] 是日志原文", proto.ChatKindUser, ""},
		{"<task-notifications>literal</task-notifications>", proto.ChatKindUser, ""},
	}
	for _, tc := range texts {
		for _, recordType := range []string{"user", "queued_command"} {
			for _, origin := range []string{"human", ""} {
				value := map[string]any{"type": "user", "message": map[string]any{"content": tc.text}}
				originTarget := value
				if recordType == "queued_command" {
					attachment := map[string]any{"type": "queued_command", "commandMode": "prompt", "prompt": tc.text}
					value = map[string]any{"type": "attachment", "attachment": attachment}
					originTarget = attachment
				}
				if origin != "" {
					originTarget["origin"] = map[string]any{"kind": origin}
				}
				line, _ := json.Marshal(value)
				rows := (claudeAgent{}).ChatRows(line)
				kind, notice := tc.missingKind, tc.missingNotice
				if origin == "human" {
					kind = proto.ChatKindUser
					notice = ""
				}
				if kind == "" {
					if len(rows) != 0 {
						t.Fatalf("origin=%s: %+v", origin, rows)
					}
					continue
				}
				if len(rows) != 1 || rows[0].Kind != kind || rows[0].Notice != notice || rows[0].Text != tc.text {
					t.Fatalf("origin=%s: %+v", origin, rows)
				}
			}
		}
	}
	for _, tc := range []struct{ origin, text, kind, notice, want string }{
		{"human", "  No response requested.  ", "user", "", "  No response requested.  "},
		{"human", "<command-name>/test</command-name>", "user", "", "<command-name>/test</command-name>"},
		{"human", "<task-notification><summary>x</summary></task-notification>", "user", "", "<task-notification><summary>x</summary></task-notification>"},
		{"human", "[Request interrupted by user]", "user", "", "[Request interrupted by user]"},
		{"human", "<pasted_content>\nplain\n</pasted_content>", "user", "", "plain"},
		{"human", "<bash-input>ls</bash-input>", "user", "", "!ls"},
		{"task-notification", "unwrapped task", "notice", "task", "unwrapped task"},
		{"auto-continuation", "continue", "notice", "info", "continue"},
		{"unknown", "keep it", "notice", "info", "keep it"},
		{"", "[REQUEST INTERRUPTED BY USER]", "notice", "interrupted", ""},
		{"", "[Request interrupted by user for tool]", "notice", "interrupted", ""},
		{"", "[Request interrupted by userness]", "user", "", "[Request interrupted by userness]"},
	} {
		rows := claudeChatUserSource(tc.text, tc.origin)
		if len(rows) != 1 || rows[0].Kind != tc.kind || rows[0].Notice != tc.notice || rows[0].Text != tc.want {
			t.Fatalf("%+v: %+v", tc, rows)
		}
	}
	for _, origin := range []string{`"invalid"`, `[]`, `{"kind":42}`} {
		line := `{"type":"user","origin":` + origin + `,"message":{"content":"kept"}}`
		rows := (claudeAgent{}).ChatRows([]byte(line))
		if len(rows) != 1 || rows[0].Kind != "user" || rows[0].Text != "kept" {
			t.Fatal(rows)
		}
	}
	for _, origin := range []string{"", `,"origin":{"kind":"task-notification"}`} {
		line := `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"task-notification","prompt":"bare task"` + origin + `}}`
		rows := (claudeAgent{}).ChatRows([]byte(line))
		if len(rows) != 1 || rows[0].Notice != "task" || rows[0].Text != "bare task" {
			t.Fatal(rows)
		}
	}
	if knownClaudeHarness("[request interruptedness]") || knownClaudeHarness("[Request interrupted by userness]") || !knownClaudeHarness("[Request interrupted by user]") {
		t.Fatal("interruption prefix boundary")
	}
}
func TestClaudeChatStreamingBlocks(t *testing.T) {
	const prefix = `{"type":"assistant","message":{"content":[`
	const suffix = `]}}`
	count := (proto.MaxChatLineBytes - len(prefix) - len(suffix) - 2) / 3
	line := []byte(prefix + strings.Repeat("{},", count) + "{}" + suffix)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	rows := (claudeAgent{}).ChatRows(line)
	runtime.ReadMemStats(&after)
	if len(rows) != 0 {
		t.Fatal("empty blocks produced rows")
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated >= 256<<20 {
		t.Fatalf("empty block allocation = %d", allocated)
	}
	t.Logf("16 MiB empty block array allocated %d bytes", after.TotalAlloc-before.TotalAlloc)
	block := `{"type":"text","text":"kept"}`
	raw := prefix + strings.TrimSuffix(strings.Repeat(block+",", 2000), ",") + suffix
	rows = (claudeAgent{}).ChatRows([]byte(raw))
	if len(rows) != proto.MaxChatLineBlocks || !rows[len(rows)-1].Truncated {
		t.Fatalf("block cap: %d", len(rows))
	}

	raw = `{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"human"},"prompt":[` + strings.TrimSuffix(strings.Repeat(block+",", 2000), ",") + `]}}`
	rows = (claudeAgent{}).ChatRows([]byte(raw))
	if len(rows) != 1 || rows[0].Text != strings.Repeat("kept", proto.MaxChatLineBlocks) || !rows[0].Truncated {
		t.Fatal("queued prompt block cap")
	}
	raw = `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","content":[` + strings.TrimSuffix(strings.Repeat(block+",", 2000), ",") + `]}]}}`
	rows = (claudeAgent{}).ChatRows([]byte(raw))
	if len(rows) != 1 || len(strings.Split(rows[0].Text, "\n")) != proto.MaxChatLineBlocks-1 || !rows[0].Truncated {
		t.Fatal("shared nested block cap")
	}
	raw = `{"type":"assistant","message":{"content":[{"type":"text","text":42},{"type":"text","text":"kept"}]}}`
	rows = (claudeAgent{}).ChatRows([]byte(raw))
	if len(rows) != 1 || rows[0].Text != "kept" {
		t.Fatal(rows)
	}
}
func TestClaudeChatBoundedToolInput(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, json.RawMessage("null")} {
		if r := claudeChatTool(claudeChatBlock{Name: "Bash", Input: raw}); r.Text != "" {
			t.Fatal(r)
		}
	}
	raw := json.RawMessage("{" + strings.Repeat(`"k":0,`, 2000000) + `"last":0}`)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r := claudeChatTool(claudeChatBlock{Name: "Other", Input: raw})
	runtime.ReadMemStats(&after)
	if !r.Truncated || len(r.Text) > proto.MaxChatTextBytes {
		t.Fatal("tool input is unbounded")
	}
	if after.TotalAlloc-before.TotalAlloc >= 256<<20 {
		t.Fatalf("tool input allocated %d", after.TotalAlloc-before.TotalAlloc)
	}
}

func TestClaudeChatRecordMeta(t *testing.T) {
	f, err := os.Open("testdata/chat/claude.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	seen := map[string]bool{}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), proto.MaxChatLineBytes)
	for scan.Scan() {
		var record struct{ Type, CWD string }
		if err := json.Unmarshal(scan.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if record.CWD == "" {
			continue
		}
		_, meta, _ := (claudeAgent{}).ChatRecord(scan.Bytes())
		if meta == nil || *meta != (proto.ChatMeta{CWD: "/home/u/proj", Branch: "main"}) {
			t.Fatalf("missing fixture metadata for %s", record.Type)
		}
		seen[record.Type] = true
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"user", "assistant", "attachment"} {
		if !seen[kind] {
			t.Fatalf("missing %s fixture coverage", kind)
		}
	}

	for _, tc := range []struct {
		name, fields, branch string
		valid, sidechain     bool
	}{
		{"normal", `"cwd":"/home/u/proj","gitBranch":"main"`, "main", true, false},
		{"detached", `"cwd":"/home/u/proj","gitBranch":"HEAD"`, "HEAD", true, false},
		{"no branch", `"cwd":"/home/u/proj"`, "", true, false},
		{"empty branch", `"cwd":"/home/u/proj","gitBranch":""`, "", true, false},
		{"sidechain", `"cwd":"/home/u/proj","gitBranch":"main","isSidechain":true`, "", false, true},
		{"no cwd", `"gitBranch":"main"`, "", false, false},
		{"relative cwd", `"cwd":"relative","gitBranch":"main"`, "", false, false},
		{"unclean cwd", `"cwd":"/home/../proj","gitBranch":"main"`, "", false, false},
		{"cwd control", `"cwd":"/home/u/\nproj","gitBranch":"main"`, "", false, false},
		{"cwd utf8", `"cwd":"/home/u/` + string([]byte{0xff}) + `","gitBranch":"main"`, "", false, false},
		{"cwd wrong type", `"cwd":42,"gitBranch":"main"`, "", false, false},
		{"branch control", `"cwd":"/home/u/proj","gitBranch":"bad\nbranch"`, "", false, false},
		{"branch too long", `"cwd":"/home/u/proj","gitBranch":"` + strings.Repeat("x", proto.MaxChatMetaBranchBytes+1) + `"`, "", false, false},
		{"branch utf8", `"cwd":"/home/u/proj","gitBranch":"` + string([]byte{0xff}) + `"`, "", false, false},
		{"branch wrong type", `"cwd":"/home/u/proj","gitBranch":42`, "", false, false},
		{"branch null", `"cwd":"/home/u/proj","gitBranch":null`, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := `{"type":"user","message":{"content":"hello"},` + tc.fields + `}`
			rows, meta, _ := (claudeAgent{}).ChatRecord([]byte(line))
			if tc.sidechain && len(rows) != 0 || !tc.sidechain && len(rows) != 1 {
				t.Fatal("metadata changed row parsing")
			}
			if (meta != nil) != tc.valid || meta != nil && *meta != (proto.ChatMeta{CWD: "/home/u/proj", Branch: tc.branch}) {
				t.Fatal("unexpected metadata")
			}
		})
	}
}
