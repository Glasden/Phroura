package helper

import (
	"bufio"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"unicode/utf8"

	"phroura/internal/proto"
)

func TestClaudeChatBackgroundBash(t *testing.T) {
	data, err := os.ReadFile("testdata/chat/claude-background-bash.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines=%d", len(lines))
	}
	result := (claudeAgent{}).ChatRows([]byte(lines[0]))
	if len(result) != 1 || result[0].Kind != proto.ChatKindToolResult || result[0].Ref != "byqmd2h63" || result[0].ToolID != "toolu_bash" {
		t.Fatal(result)
	}
	notice := (claudeAgent{}).ChatRows([]byte(lines[1]))
	if len(notice) != 1 || notice[0].Kind != proto.ChatKindNotice || notice[0].Ref != "byqmd2h63" || notice[0].ToolID != "toolu_bash" || notice[0].Task == nil || notice[0].Task.Status != "completed" || notice[0].Task.Result != "" {
		t.Fatal(notice)
	}
	for _, raw := range []string{`{"taskType":"local_workflow","runId":"wf_123","backgroundTaskId":"byqmd2h63"}`, `{"runId":17,"backgroundTaskId":"byqmd2h63"}`, `{"backgroundTaskId":123}`, `{"backgroundTaskId":"bad/id"}`} {
		ref := claudeChatResultRef([]byte(raw))
		switch {
		case strings.Contains(raw, `"wf_123"`):
			if ref != "wf_123" {
				t.Fatal(ref)
			}
		case strings.Contains(raw, `"byqmd2h63"`):
			if ref != "byqmd2h63" {
				t.Fatal(ref)
			}
		default:
			if ref != "" {
				t.Fatal(ref)
			}
		}
	}
}
func TestClaudeChatTaskNotification(t *testing.T) {
	for _, scenario := range []string{"done", "failed", "wf-done", "wf-failed"} {
		t.Run(scenario, func(t *testing.T) {
			dir := path.Join("testdata/chat/claude-agents", scenario, "projects/-home-u-proj")
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			record := ""
			for _, entry := range entries {
				if strings.HasSuffix(entry.Name(), ".jsonl") {
					record = path.Join(dir, entry.Name())
					break
				}
			}
			if record == "" {
				t.Fatal("missing notification fixture")
			}
			f, err := os.Open(record)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			scan := bufio.NewScanner(f)
			scan.Buffer(nil, proto.MaxChatLineBytes)
			found := false
			for scan.Scan() {
				for _, row := range (claudeAgent{}).ChatRows(scan.Bytes()) {
					if row.Notice != proto.ChatNoticeTask {
						continue
					}
					found = true
					if row.ToolID == "" || row.Ref == "" || row.Task == nil || !row.Task.Valid() {
						t.Fatal(row)
					}
					if strings.Contains(scenario, "failed") {
						if row.Task.Status != "failed" {
							t.Fatal(row.Task)
						}
					} else if row.Task.Status != "completed" || row.Task.Result == "" {
						t.Fatal(row.Task)
					}
					if scenario == "done" && (row.Task.Tokens != 110 || row.Task.ToolUses != 2 || row.Task.DurationMs != 10742) {
						t.Fatal(row.Task)
					}
				}
			}
			if err := scan.Err(); err != nil {
				t.Fatal(err)
			}
			if !found {
				t.Fatal("missing task notice")
			}
		})
	}
	text := "<task-notification><task-id>good</task-id><tool-use-id>tool</tool-use-id><status>completed</status><summary>done</summary><result>before </result><usage><subagent_tokens>999</subagent_tokens></usage> after\x00\x1b\u0085\n\t界</result><usage><subagent_tokens>12</subagent_tokens><tool_uses>3</tool_uses><duration_ms>42</duration_ms></usage></task-notification>"
	row := claudeTaskNotice(text, "done")
	if row.Task == nil || row.Task.Tokens != 12 || row.Task.ToolUses != 3 || row.Task.DurationMs != 42 || !strings.Contains(row.Task.Result, "</result><usage>") || strings.ContainsAny(row.Task.Result, "\x00\x1b\u0085") || !row.Task.Valid() {
		t.Fatal(row.Task)
	}
	long := "<task-notification><summary>done</summary><result>" + strings.Repeat("界", 2000) + "</result></task-notification>"
	row = claudeTaskNotice(long, "done")
	if row.Task == nil || !row.Task.ResultTruncated || !utf8.ValidString(row.Task.Result) || len(row.Task.Result) > proto.MaxChatTaskResult {
		t.Fatal("invalid truncation")
	}
	bad := "<task-notification><task-id>bad/id</task-id><tool-use-id>bad\nline</tool-use-id><status>bad status</status><summary>done</summary><usage><subagent_tokens>-1</subagent_tokens><tool_uses>999999999999999999999999</tool_uses></usage></task-notification>"
	row = claudeTaskNotice(bad, "done")
	if row.Task != nil || row.Ref != "" || row.ToolID != "" {
		t.Fatal(row)
	}
	raw, _ := json.Marshal(map[string]any{"type": "user", "origin": map[string]string{"kind": "task-notification"}, "message": map[string]string{"content": text}})
	rows := (claudeAgent{}).ChatRows(raw)
	if len(rows) != 1 || rows[0].Task == nil || rows[0].Task.Tokens != 12 {
		t.Fatal(rows)
	}
}

func TestClaudeChatTaskNoticeHeaderTags(t *testing.T) {
	quoted := "<task-id>quoted-task</task-id><tool-use-id>quoted-tool</tool-use-id><status>failed</status>"
	for _, tc := range []struct{ name, header, task, tool, status string }{
		{name: "outer absent"},
		{name: "outer present", header: "<task-id>outer-task</task-id><tool-use-id>outer-tool</tool-use-id><status>completed</status>", task: "outer-task", tool: "outer-tool", status: "completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "<task-notification>" + tc.header + "<summary>done</summary><result>" + quoted + "</result></task-notification>"
			row := claudeTaskNotice(text, "done")
			if row.Ref != tc.task || row.ToolID != tc.tool || row.Task == nil || row.Task.Status != tc.status || row.Task.Result != quoted || !row.Task.Valid() {
				t.Fatal("quoted result supplied header tags")
			}
		})
	}
}
