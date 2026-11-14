package helper

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// claudeCodeModeRows maps each line of the Code Mode fixture: records of Claude Code
// 2.1.325 in auto, bypass and acceptEdits mode, cut down and with paths replaced.
func claudeCodeModeRows(t *testing.T) [][]proto.ChatRow {
	t.Helper()
	f, err := os.Open("testdata/chat/claude-codemode.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var all [][]proto.ChatRow
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), proto.MaxChatLineBytes)
	for scan.Scan() {
		all = append(all, (claudeAgent{}).ChatRows(scan.Bytes()))
	}
	if scan.Err() != nil {
		t.Fatal(scan.Err())
	}
	return all
}

func TestClaudeChatCodeMode(t *testing.T) {
	all := claudeCodeModeRows(t)
	if len(all) != 46 {
		t.Fatalf("fixture has %d lines", len(all))
	}
	one := func(line int, kind string) proto.ChatRow {
		t.Helper()
		if len(all[line]) != 1 || all[line][0].Kind != kind {
			t.Fatalf("line %d: %+v", line, all[line])
		}
		return all[line][0]
	}
	// Harness lines: the mode, the background code's result as it was queued and
	// delivered. None is a row.
	for _, line := range []int{0, 3, 4} {
		if len(all[line]) != 0 {
			t.Fatalf("line %d: %+v", line, all[line])
		}
	}

	// The code: a script whose text is the code alone, titled by its description;
	// in the background its result only says that it went there.
	code := one(1, proto.ChatKindToolUse)
	if code.Tool != "REPL" || !code.Script || code.Nested || code.Title != "Read files, list, count lines, edit conf.txt" ||
		!strings.HasPrefix(code.Text, "const [a, b, ls, wc] = await Promise.all([") || strings.Contains(code.Text, "description:") {
		t.Fatalf("code: %+v", code)
	}
	if r := one(2, proto.ChatKindToolResult); r.ToolID != code.ToolID || r.Text != "(dispatched #1)" || r.Error {
		t.Fatalf("dispatch: %+v", r)
	}

	// The calls it made: nested, each result's text from the record's toolUseResult.
	read := one(5, proto.ChatKindToolUse)
	if read.Tool != "Read" || !read.Nested || read.Script || read.Summary != "/home/u/proj/a.txt" || !strings.HasPrefix(read.ToolID, "repl_") {
		t.Fatalf("nested read: %+v", read)
	}
	for _, tc := range []struct {
		line int
		text string
	}{
		{6, "a\n"},
		{12, " 1 a.txt\n 1 b.txt\n 1 conf.txt\n 3 total"},
		{20, "/home/u/proj"},
		{24, "new.txt:1:hello"},
		{28, "conf.txt:1:retries = 3"},
		{32, "slept"},
		{36, "a\n"},
		{42, "[image]"},
	} {
		if r := one(tc.line, proto.ChatKindToolResult); r.Text != tc.text || r.Error || r.Truncated || r.Images != 0 {
			t.Fatalf("line %d: %+v", tc.line, r)
		}
	}
	if r := one(10, proto.ChatKindToolResult); !strings.HasPrefix(r.Text, "total 20\n") || !strings.Contains(r.Text, "conf.txt") {
		t.Fatalf("ls: %+v", r)
	}
	// What changed files still comes from the patch, and gets no text of its own.
	edit := one(14, proto.ChatKindToolResult)
	if edit.Patch != "@@ -1,1 +1,1 @@\n-retries = 3\n+retries = 5" || edit.Added == nil || *edit.Added != 1 || edit.Removed == nil || *edit.Removed != 1 || edit.Text != "" {
		t.Fatalf("edit: %+v", edit)
	}
	if write := one(22, proto.ChatKindToolResult); write.Patch != "@@ -0,0 +1,1 @@\n+hello" || write.Text != "" {
		t.Fatalf("write: %+v", write)
	}
	// A call that failed says so in its own result.
	if r := one(26, proto.ChatKindToolResult); !r.Error || r.Text != "Exit code 2\nls: cannot access 'nonexistent': No such file or directory" {
		t.Fatalf("failed call: %+v", r)
	}

	// Waiting for code in the background is a script too; its result is the model's.
	poll := one(29, proto.ChatKindToolUse)
	if poll.Tool != "Poll" || !poll.Script || poll.Nested {
		t.Fatalf("poll: %+v", poll)
	}
	if r := one(30, proto.ChatKindToolResult); r.ToolID != poll.ToolID || !strings.HasPrefix(r.Text, "<system>") {
		t.Fatalf("poll result: %+v", r)
	}

	// Code that threw comes as a call of its own, nested, so that it shows.
	thrown := one(37, proto.ChatKindToolUse)
	if thrown.Tool != "REPL" || !thrown.Nested || thrown.Script || thrown.Text != "" || !strings.HasPrefix(thrown.ToolID, "repl-error-") {
		t.Fatalf("thrown: %+v", thrown)
	}
	if r := one(38, proto.ChatKindToolResult); !r.Error || r.Text != "Error: boom" {
		t.Fatalf("thrown result: %+v", r)
	}

	// Run in the foreground, the code's result holds its value and the image it read.
	if r := one(40, proto.ChatKindToolResult); r.Images != 1 || !strings.HasPrefix(r.Text, "<repl-output>") || r.Error {
		t.Fatalf("foreground result: %+v", r)
	}
}

func TestClaudeChatVirtualResultShapes(t *testing.T) {
	long := strings.Repeat("x", proto.MaxChatTextBytes+10)
	longJSON, _ := json.Marshal(long)
	for _, tc := range []struct {
		name, raw, text string
		truncated       bool
	}{
		{"bash", `{"stdout":"out","stderr":"err","interrupted":false}`, "out\nerr", false},
		{"bash stderr only", `{"stdout":"","stderr":"err"}`, "err", false},
		{"bash empty", `{"stdout":"","stderr":""}`, "", false},
		{"read", `{"type":"text","file":{"filePath":"/p","content":"one\ntwo"}}`, "one\ntwo", false},
		{"read image", `{"type":"image","file":{"base64":"…","type":"image/png"}}`, "[image]", false},
		{"grep content", `{"mode":"content","numFiles":0,"filenames":[],"content":"a:1:x"}`, "a:1:x", false},
		{"grep count", `{"mode":"count","content":"a:2","numMatches":2}`, "a:2", false},
		{"grep files", `{"mode":"files_with_matches","filenames":["a","b"],"numFiles":2}`, "a\nb", false},
		{"glob", `{"filenames":["a",1,null,"b"],"numFiles":2,"truncated":false}`, "a\nb", false},
		{"write", `{"type":"create","filePath":"/p","content":"hello\n","structuredPatch":[]}`, "", false},
		{"edit", `{"filePath":"/p","oldString":"a","newString":"b","structuredPatch":[]}`, "", false},
		{"nulls", `{"stdout":null,"type":null,"file":null,"mode":null,"content":null,"filenames":null}`, "", false},
		{"wrong types", `{"stdout":1,"type":"text","file":{"content":2}}`, "", false},
		{"not an object", `"done"`, "", false},
		{"long", `{"stdout":` + string(longJSON) + `}`, long[:proto.MaxChatTextBytes], true},
	} {
		text, truncated := claudeChatVirtualResult(json.RawMessage(tc.raw))
		if text != tc.text || truncated != tc.truncated {
			t.Errorf("%s: %q %v", tc.name, text, truncated)
		}
	}
}

// TestClaudeChatCodeModeWake: what the background code told reaches the agent as
// events, mid-turn with the next request and nothing of its own in the record; to an
// idle agent as a turn Claude Code begins itself, with an empty meta message, which
// is a notice that starts a turn (protocol §6.13, ADR-0052).
func TestClaudeChatCodeModeWake(t *testing.T) {
	all := claudeCodeModeRows(t)
	for _, line := range []int{43, 45} {
		if len(all[line]) != 0 {
			t.Fatalf("events, line %d: %+v", line, all[line])
		}
	}
	if rows := all[44]; len(rows) != 1 || rows[0].Kind != proto.ChatKindNotice || rows[0].Notice != proto.ChatNoticeWake ||
		rows[0].Text != "" || rows[0].At != "2026-11-14T05:39:26.144Z" {
		t.Fatalf("wake: %+v", rows)
	}
	// Another meta message, one the user's turn began with or one Claude Code began
	// for another reason, is not a wake.
	for _, line := range []string{
		`{"type":"user","isMeta":true,"message":{"role":"user","content":[]}}`,
		`{"type":"user","isMeta":true,"turnOrigin":"auto_continuation","message":{"role":"user","content":[]}}`,
		`{"type":"user","turnOrigin":"system","message":{"role":"user","content":"hi"}}`,
	} {
		if rows := (claudeAgent{}).ChatRows([]byte(line)); slices.ContainsFunc(rows, func(r proto.ChatRow) bool { return r.Notice == proto.ChatNoticeWake }) {
			t.Fatalf("%s: %+v", line, rows)
		}
	}
}

// Only the calls Code Mode's code made take their text from toolUseResult: an
// ordinary result says what it says, empty or not.
func TestClaudeChatVirtualOnly(t *testing.T) {
	const result = `"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"","is_error":false}]},"toolUseResult":{"stdout":"out","stderr":""}}`
	if rows := (claudeAgent{}).ChatRows([]byte(`{"type":"user",` + result)); len(rows) != 1 || rows[0].Text != "" {
		t.Fatalf("ordinary result: %+v", rows)
	}
	if rows := (claudeAgent{}).ChatRows([]byte(`{"type":"user","isVirtual":true,` + result)); len(rows) != 1 || rows[0].Text != "out" {
		t.Fatalf("virtual result: %+v", rows)
	}
	// A failed call's own text stays, whatever toolUseResult holds.
	failed := `{"type":"user","isVirtual":true,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"","is_error":true}]},"toolUseResult":{"stdout":"out"}}`
	if rows := (claudeAgent{}).ChatRows([]byte(failed)); len(rows) != 1 || rows[0].Text != "" || !rows[0].Error {
		t.Fatalf("failed virtual result: %+v", rows)
	}
	for _, tc := range []struct {
		line           string
		script, nested bool
	}{
		{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t","name":"Bash","input":{"command":"ls"}}]}}`, false, false},
		{`{"type":"assistant","isVirtual":true,"message":{"content":[{"type":"tool_use","id":"t","name":"Bash","input":{"command":"ls"}}]}}`, false, true},
		{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t","name":"REPL","input":{"code":"1+1","description":"Add"}}]}}`, true, false},
		{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t","name":"Poll","input":{}}]}}`, true, false},
	} {
		rows := (claudeAgent{}).ChatRows([]byte(tc.line))
		if len(rows) != 1 || rows[0].Script != tc.script || rows[0].Nested != tc.nested {
			t.Fatalf("%s: %+v", tc.line, rows)
		}
	}
	// Code that isn't a string falls back to the input as fields, as any tool's.
	if r := claudeChatTool(claudeChatBlock{Name: "REPL", Input: json.RawMessage(`{"code":1}`)}); r.Text != "code: 1" {
		t.Fatalf("code not a string: %+v", r)
	}
	if r := claudeChatTool(claudeChatBlock{Name: "REPL", Input: json.RawMessage(`{"code":"` + strings.Repeat("y", proto.MaxChatTextBytes+1) + `"}`)}); len(r.Text) != proto.MaxChatTextBytes || !r.Truncated {
		t.Fatalf("long code: %d %v", len(r.Text), r.Truncated)
	}
}
