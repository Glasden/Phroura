package helper

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func agyFixtureRows(t *testing.T, name string, reader chatReader) []proto.ChatRow {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata/agy", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []proto.ChatRow
	offset := int64(0)
	for line := range strings.SplitSeq(string(data), "\n") {
		got, meta, model := reader.ChatRecord([]byte(line))
		if meta != nil || model != nil {
			t.Fatal("unexpected metadata/model")
		}
		for i := range got {
			got[i].Offset = offset
			got[i].Index = i
			if got[i].At == "" || got[i].Images != 0 && got[i].Kind != proto.ChatKindUser && got[i].Kind != proto.ChatKindToolResult {
				t.Fatal("timestamp or image count")
			}
		}
		rows = append(rows, got...)
		offset += int64(len(line) + 1)
	}
	return rows
}

func TestAgyChatFixtures(t *testing.T) {
	for _, tc := range []struct{ name, want, unmatched string }{
		{"parent", "user thinking toolUse:s2 toolUse:s3 toolUse:s4 toolUse:s5 toolUse:s6 toolResult:s2 toolResult:s3 toolResult:s4 toolResult:s5 toolResult:s6 text notice:turnEnd user thinking text toolUse:s10 toolUse:s11 toolUse:s12 toolResult:s10 toolResult:s11 toolResult:s12 text notice:turnEnd notice:task text notice:turnEnd user toolUse:s18 toolUse:s19 toolUse:s20 toolResult:s18 toolResult:s19 notice:task user toolUse:s24 toolUse:s25 toolUse:s26 toolResult:s24 user toolUse:s29 toolResult:s29 text notice:turnEnd notice:task text notice:turnEnd", "s20 s25 s26"},
		{"child", "user toolUse:s2 toolResult:s2 text notice:turnEnd", ""},
		{"afterclear", "user text notice:turnEnd", ""},
		{"printmode", "user toolUse:s2 toolUse:s3 toolResult:s2 toolResult:s3 toolUse:s5 toolUse:s6 toolResult:s5 toolResult:s6 text notice:turnEnd", ""},
		{"extra", "user thinking notice:apiError toolUse:s4 toolResult:s4 text notice:turnEnd user notice:compacted user notice:info toolUse:s11 toolUse:s12 toolResult:s11 notice:task text notice:turnEnd", "s12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reader chatReader = agyAgent{}
			if tc.name == "child" {
				reader = agySubagentChat{}
			}
			rows := agyFixtureRows(t, tc.name, reader)
			var sequence []string
			uses := make(map[string]bool)
			for _, r := range rows {
				key := r.Kind
				if r.Kind == proto.ChatKindNotice {
					key += ":" + r.Notice
				}
				if r.Kind == proto.ChatKindToolUse || r.Kind == proto.ChatKindToolResult {
					key += ":" + r.ToolID
				}
				sequence = append(sequence, key)
				if r.Kind == proto.ChatKindToolUse {
					uses[r.ToolID] = true
				}
				if r.Kind == proto.ChatKindToolResult {
					if !uses[r.ToolID] {
						t.Fatalf("result %s has no call", r.ToolID)
					}
					delete(uses, r.ToolID)
				}
				if r.Kind == proto.ChatKindUser && (strings.Contains(r.Text, "<USER_") || strings.Contains(r.Text, "<ADDITIONAL_METADATA>")) {
					t.Fatal("user envelope leaked")
				}
			}
			if got := strings.Join(sequence, " "); got != tc.want {
				t.Fatalf("rows:\n%s\nwant:\n%s", got, tc.want)
			}
			for _, id := range strings.Fields(tc.unmatched) {
				if !uses[id] {
					t.Errorf("expected canceled/truncated result for %s", id)
				}
				delete(uses, id)
			}
			if len(uses) != 0 {
				t.Fatalf("unexpected unpaired calls: %v", uses)
			}
		})
	}
	parent := agyFixtureRows(t, "parent", agyAgent{})
	var images []int
	for _, r := range parent {
		if r.Kind == proto.ChatKindUser {
			images = append(images, r.Images)
		}
	}
	if !slices.Equal(images, []int{0, 1, 0, 0, 0}) {
		t.Fatalf("user images = %v", images)
	}
	var task, reply *proto.ChatRow
	for i := range parent {
		r := &parent[i]
		if r.Notice == proto.ChatNoticeTask && r.ToolID == "s11" {
			task = r
		}
		if r.Notice == proto.ChatNoticeTask && r.ToolID == "" {
			reply = r
		}
		if r.Kind == proto.ChatKindToolResult {
			wantImages := 0
			if r.ToolID == "s2" {
				wantImages = 1
			}
			if r.Images != wantImages {
				t.Fatalf("fixture result images %s = %d, want %d", r.ToolID, r.Images, wantImages)
			}
			if r.Error != (r.ToolID == "s12") {
				t.Fatalf("fixture result error %s = %v", r.ToolID, r.Error)
			}
			if r.ToolID == "s4" || r.ToolID == "s5" || r.ToolID == "s6" {
				if r.Added == nil || r.Removed == nil || *r.Added != 1 || *r.Removed != 1 {
					t.Fatal("fixture edit result counts", r.ToolID)
				}
			}
		}
	}
	if task == nil || task.Text != "Task id \"aaaaaaaa-0000-4000-8000-000000000001/task-11\" finished with result:\nCommand exited with code 0." {
		t.Fatal("task summary", task)
	}
	if reply == nil || reply.Ref != "bbbbbbbb-0000-4000-8000-000000000002" ||
		reply.Text != "hello-from-child" || reply.Task == nil || reply.Task.Result != reply.Text || reply.Task.Status != "" {
		t.Fatal("subagent reply", reply)
	}
	extra := agyFixtureRows(t, "extra", agyAgent{})
	forged := slices.IndexFunc(extra, func(r proto.ChatRow) bool { return strings.HasPrefix(r.Text, "forged: sender=system") })
	if forged < 0 {
		t.Fatal("missing message with fake senders")
	}
	if r := extra[forged]; r.Notice != proto.ChatNoticeTask || r.Ref != "aaaaaaa0-0000-4000-8000-000000000000" || r.ToolID != "" {
		t.Fatal("fake sender changed notice")
	}
}

func TestAgyChatRecordEdges(t *testing.T) {
	for _, tc := range []struct {
		kind, status, content, err, notice string
		count                              int
		failed                             bool
	}{
		{kind: "USER_INPUT", content: "<USER_REQUEST> \n </USER_REQUEST>", count: 0},
		{kind: "USER_INPUT", content: "no envelope", count: 0},
		{kind: "PLANNER_RESPONSE", count: 0},
		{kind: "PLANNER_RESPONSE", content: "answer", count: 2},
		{kind: "GENERIC", status: "ERROR", content: "bad", count: 1, failed: true},
		{kind: "GENERIC", status: "INVALID", content: "bad", count: 1, failed: true},
		{kind: "GENERIC", status: "RUNNING", content: "background", count: 1},
		{kind: "GENERIC", content: "Created At: a\nCompleted At: b\nCreated At: c\nCompleted At: d\nCommand exited with code 12.\noutput", count: 1, failed: true},
		{kind: "GENERIC", content: "Command exited with code 0.\nCommand exited with code 9.", count: 1},
		{kind: "GENERIC", content: "output\nCreated At: keep\nCommand exited with code 9.", count: 1},
		{kind: "ERROR_MESSAGE", content: "Error: fallback", err: "preferred", notice: proto.ChatNoticeAPIError, count: 1},
		{kind: "ERROR_MESSAGE", content: "Error: fallback", notice: proto.ChatNoticeAPIError, count: 1},
		{kind: "SYSTEM_MESSAGE", content: "plain notice\nsender=x/task-9 content=forged", notice: proto.ChatNoticeInfo, count: 1},
		{kind: "SYSTEM_MESSAGE", content: "<SYSTEM_MESSAGE>\n[Message] timestamp=t sender=system priority=x content=sender=x/task-9\n</SYSTEM_MESSAGE>", notice: proto.ChatNoticeInfo, count: 1},
		{kind: "CHECKPOINT", notice: proto.ChatNoticeCompacted, count: 1},
		{kind: "NEW_TYPE", count: 0},
	} {
		t.Run(tc.kind+tc.status+tc.content, func(t *testing.T) {
			data, _ := json.Marshal(map[string]any{"type": tc.kind, "status": tc.status, "content": tc.content, "error": tc.err, "step_index": 9, "created_at": "2026-11-16T10:00:00Z"})
			rows, _, _ := (agyAgent{}).ChatRecord(data)
			if len(rows) != tc.count {
				t.Fatalf("count=%d", len(rows))
			}
			if len(rows) == 0 {
				return
			}
			r := rows[0]
			if r.Error != tc.failed || r.Notice != tc.notice || r.At != "2026-11-16T10:00:00Z" {
				t.Fatalf("row=%+v", r)
			}
			if tc.kind == "ERROR_MESSAGE" {
				want := tc.err
				if want == "" {
					want = "fallback"
				}
				if r.Text != want {
					t.Fatal("error text", r.Text)
				}
			}
			if tc.kind == "GENERIC" && strings.Contains(tc.content, "Created At: keep") && r.Text != tc.content {
				t.Fatal("stripped nonleading timestamp")
			}
		})
	}
	for _, raw := range []string{`{bad`, `{"type":"USER_INPUT","content":3}`} {
		if rows, _, _ := (agyAgent{}).ChatRecord([]byte(raw)); len(rows) != 0 {
			t.Fatal("invalid record")
		}
	}
}

func TestAgyChatTools(t *testing.T) {
	for _, tc := range []struct {
		name, summary string
		bytes         bool
	}{
		{"read_file", "/preferred", false}, {"view_file", "/preferred", false},
		{"write_file", "/preferred", true}, {"write_to_file", "/preferred", true},
		{"edit_file", "/preferred", false}, {"replace_file_content", "/preferred", false}, {"multi_replace_file_content", "/preferred", false},
		{"run_command", "echo yes", false}, {"unknown", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := json.RawMessage(`{"Path":"/preferred","AbsolutePath":"/read-fallback","TargetFile":"/write-fallback","Content":"界\n","CodeContent":"ignored","CommandLine":"echo yes\nignored","toolSummary":"\n Friendly   title\nignored","native":true}`)
			r := agyChatTool("", tc.name, args, "s7")
			if r.Tool != tc.name || r.ToolID != "s7" || r.Summary != tc.summary || r.Title != "Friendly title" || (r.Bytes != nil) != tc.bytes || r.Bytes != nil && *r.Bytes != 4 {
				t.Fatalf("tool=%+v", r)
			}
			if !strings.HasPrefix(r.Text, "Path: /preferred\nAbsolutePath:") || !strings.HasSuffix(r.Text, "native: true") {
				t.Fatal("generic input", r.Text)
			}
		})
	}
	for _, name := range []string{"view_file", "write_to_file", "replace_file_content", "multi_replace_file_content"} {
		r := agyChatTool("", name, json.RawMessage(`{"AbsolutePath":"/old","TargetFile":"/old","CodeContent":""}`), "s1")
		if r.Summary != "/old" || name == "write_to_file" && (r.Bytes == nil || *r.Bytes != 0) {
			t.Fatal("legacy args", r)
		}
	}
	raw, _ := json.Marshal(map[string]any{"Content": strings.Repeat("界", proto.MaxChatTextBytes), "Path": "/a", "toolSummary": "title"})
	r := agyChatTool("", "write_file", raw, "s1")
	if !r.Truncated || len(r.Text) > proto.MaxChatTextBytes || r.Bytes == nil || *r.Bytes != 3*proto.MaxChatTextBytes || r.Title != "title" || r.Summary != "/a" {
		t.Fatal("input bounds")
	}
	data := []byte(`{"type":"GENERIC","step_index":8,"content":"Saved (+12/-3 lines)"}`)
	rows, _, _ := (agyAgent{}).ChatRecord(data)
	if rows[0].Added == nil || *rows[0].Added != 12 || rows[0].Removed == nil || *rows[0].Removed != 3 {
		t.Fatal("result counts")
	}
}

func TestAgyTurnsTimestampAndChanges(t *testing.T) {
	data, _ := os.ReadFile("testdata/agy/printmode.jsonl")
	name := path.Join(t.TempDir(), "turns.jsonl")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	record, err := turnsReadInitial(context.Background(), f, agyAgent{}, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	turns := turnsSummarize(record.rows, false, false)
	if len(turns) != 1 || turns[0].StartedAt != "2026-11-16T15:00:22Z" || turns[0].EndedAt != record.lastAt || turns[0].Files != 2 {
		t.Fatalf("turns=%+v lastAt=%s", turns, record.lastAt)
	}
	reader := &turnsReader{chatReader: agyAgent{}}
	reader.ChatRecord([]byte(`{"type":"NEW","created_at":"2026-11-16T15:01:00Z","timestamp":"2020-01-01T00:00:00Z"}`))
	if reader.at != "2026-11-16T15:01:00Z" {
		t.Fatal("skipped native timestamp", reader.at)
	}
	for _, tool := range []string{"write_file", "write_to_file", "edit_file", "replace_file_content", "multi_replace_file_content"} {
		a, d := 2, 1
		got := turnsSummarize([]proto.ChatRow{{Kind: proto.ChatKindUser}, {Kind: proto.ChatKindToolUse, Tool: tool, ToolID: "s1", Summary: "/a"}, {Kind: proto.ChatKindToolResult, ToolID: "s1", Added: &a, Removed: &d}}, false, false)
		if !reflect.DeepEqual([]int{got[0].Files, got[0].Added, got[0].Removed}, []int{1, 2, 1}) {
			t.Fatal("change tool", tool, got)
		}
	}
}

func TestAgyChatBoundsToolNamesAndBlocks(t *testing.T) {
	long := strings.Repeat("a", 512<<10)
	rows, _, _ := (agyAgent{}).ChatRecord([]byte(`{"step_index":1,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"` + long + `","args":{"Path":"/x"}}]}`))
	if len(rows) != 1 || len(rows[0].Tool) > proto.MaxChatToolBytes {
		t.Fatal("tool name not bounded", len(rows))
	}
	calls := strings.TrimSuffix(strings.Repeat(`{"name":"x","args":{}},`, 3000), ",")
	rows, _, _ = (agyAgent{}).ChatRecord([]byte(`{"step_index":1,"type":"PLANNER_RESPONSE","content":"hi","tool_calls":[` + calls + `]}`))
	if len(rows) != proto.MaxChatLineBlocks || !rows[len(rows)-1].Truncated {
		t.Fatal("blocks of one record not bounded", len(rows))
	}
	// A field no adapter bounded must end the loop, not spin in it.
	done := make(chan proto.ChatRow, 1)
	go func() {
		row, _ := limitChatRowSized(proto.ChatRow{Kind: proto.ChatKindToolUse, Tool: strings.Repeat("a", proto.MaxChatRowBytes)})
		done <- row
	}()
	select {
	case row := <-done:
		if !row.Truncated || row.Tool != "" {
			t.Fatal("oversized row kept", len(row.Tool))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("limitChatRowSized did not return")
	}
}

func TestAgyChatUserImages(t *testing.T) {
	dir := t.TempDir()
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, "PRIVATE_IMAGE_SENTINEL"...)
	good := path.Join(dir, "brain", agyTestID, ".user_uploaded", "uploaded_media_1.png")
	outside := path.Join(dir, "brain", agyTestID, "uploaded_media_2.png")
	bmp := path.Join(dir, "brain", agyTestID, ".user_uploaded", "uploaded_media_3.bmp")
	for _, name := range []string{good, outside, bmp} {
		writeTestFile(t, name, string(png))
	}
	line := chatImageJSON(t, map[string]any{
		"step_index": 8, "type": "USER_INPUT", "created_at": "2026-11-17T04:44:09Z",
		"content": "<USER_REQUEST>\nwhat is it?\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe user has uploaded 1 image(s):\n- " + good + "\n</ADDITIONAL_METADATA>",
		"media": []any{
			map[string]any{"mime_type": "image/bmp", "uri": bmp},
			map[string]any{"mime_type": "image/png", "uri": nil},
			map[string]any{"mime_type": "image/png"},
			map[string]any{"mime_type": "image/png", "uri": good},
			map[string]any{"mime_type": "IMAGE/PNG", "uri": outside},
			map[string]any{"mime_type": "image/png", "uri": 42},
			map[string]any{"mime_type": "image/jpeg", "uri": "brain/.user_uploaded/uploaded_media_4.jpg"},
			"not an object",
		},
	})
	rows, _, _ := (agyAgent{}).ChatRecord(line)
	if len(rows) != 1 || rows[0].Kind != proto.ChatKindUser || rows[0].Text != "what is it?" || rows[0].Images != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	a := agyAgent{}
	requireUserImage(t, a, line, 0, png, 0)
	requireUserImage(t, a, line, 1, nil, proto.CodeNotFound)
	requireUserImage(t, a, line, 2, nil, proto.CodeNotFound)
	requireUserImage(t, a, line, 3, nil, proto.CodeNotFound)
	requireUserImage(t, a, line, -1, nil, proto.CodeNotFound)
	for _, other := range [][]byte{[]byte("{"), chatImageJSON(t, map[string]any{"type": "PLANNER_RESPONSE", "media": []any{map[string]any{"mime_type": "image/png", "uri": good}}})} {
		requireUserImage(t, a, other, 0, nil, proto.CodeNotFound)
	}
	if _, _, err := a.ChatImage(line, "s9", 0); err == nil || err.Code != proto.CodeNotFound {
		t.Fatal("tool result image served")
	}
	// Text alone, images alone, neither.
	for _, tc := range []struct {
		content string
		media   any
		want    int
	}{
		{"<USER_REQUEST>\nhi\n</USER_REQUEST>", nil, 1},
		{"", []any{map[string]any{"mime_type": "image/png", "uri": good}}, 1},
		{"", []any{map[string]any{"mime_type": "image/svg+xml", "uri": good}}, 0},
	} {
		rows, _, _ := a.ChatRecord(chatImageJSON(t, map[string]any{"type": "USER_INPUT", "created_at": "2026-11-17T04:44:09Z", "content": tc.content, "media": tc.media}))
		if len(rows) != tc.want {
			t.Fatalf("rows for %q = %+v", tc.content, rows)
		}
	}
}

func TestAgyChatContext(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		used       int // negative means there should be no sample
	}{
		{"all", `{"type":"PLANNER_RESPONSE","input_tokens":30,"cache_read_tokens":100,"output_tokens":3}`, 133},
		{"input only", `{"type":"PLANNER_RESPONSE","input_tokens":30}`, 30},
		{"cache only", `{"type":"PLANNER_RESPONSE","cache_read_tokens":100}`, 100},
		{"output only", `{"type":"PLANNER_RESPONSE","output_tokens":3}`, 3},
		{"missing input", `{"type":"PLANNER_RESPONSE","cache_read_tokens":100,"output_tokens":3}`, 103},
		{"missing cache", `{"type":"PLANNER_RESPONSE","input_tokens":30,"output_tokens":3}`, 33},
		{"missing output", `{"type":"PLANNER_RESPONSE","input_tokens":30,"cache_read_tokens":100}`, 130},
		{"zero", `{"type":"PLANNER_RESPONSE","output_tokens":0}`, 0},
		{"missing all", `{"type":"PLANNER_RESPONSE"}`, -1},
		{"checkpoint", `{"type":"CHECKPOINT","input_tokens":30}`, -1},
		{"negative", `{"type":"PLANNER_RESPONSE","cache_read_tokens":-1,"output_tokens":3}`, -1},
		{"fraction", `{"type":"PLANNER_RESPONSE","input_tokens":1.0}`, -1},
		{"exponent", `{"type":"PLANNER_RESPONSE","output_tokens":1e1}`, -1},
		{"string", `{"type":"PLANNER_RESPONSE","input_tokens":"12"}`, -1},
		{"null", `{"type":"PLANNER_RESPONSE","output_tokens":null,"input_tokens":30}`, -1},
		{"boolean", `{"type":"PLANNER_RESPONSE","cache_read_tokens":true}`, -1},
		{"limit", `{"type":"PLANNER_RESPONSE","input_tokens":99999999,"output_tokens":1}`, proto.MaxChatContextTokens},
		{"sum too large", `{"type":"PLANNER_RESPONSE","input_tokens":99999999,"output_tokens":2}`, -1},
		{"token count too large", `{"type":"PLANNER_RESPONSE","cache_read_tokens":100000001}`, -1},
		{"malformed", `{"type":"PLANNER_RESPONSE","input_tokens":5`, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := (agyAgent{}).ChatContext([]byte(tc.line))
			if tc.used < 0 && got != nil || tc.used >= 0 && (got == nil || got.Used != tc.used) {
				t.Fatalf("usage = %+v, want %d", got, tc.used)
			}
		})
	}
}

func TestAgyChatToolImageCount(t *testing.T) {
	media := []any{
		map[string]any{"mime_type": "image/png", "uri": 42},
		map[string]any{"mime_type": "image/tiff", "uri": "/home/u/step_3.tiff"},
		map[string]any{"mime_type": "image/jpeg", "uri": nil},
		map[string]any{"mime_type": "IMAGE/PNG", "uri": "/home/u/step_3.png"},
		"not an object",
		map[string]any{"mime_type": "image/webp", "uri": "/home/u/step_3.webp"},
	}
	for _, tc := range []struct {
		media []any
		want  int
	}{
		{media, 2},
		{slices.Repeat(media, proto.MaxChatAttachments), proto.MaxChatAttachments},
	} {
		line := chatImageJSON(t, map[string]any{"step_index": 3, "type": "GENERIC", "media": tc.media})
		rows, _, _ := (agyAgent{}).ChatRecord(line)
		if len(rows) != 1 || rows[0].Kind != proto.ChatKindToolResult || rows[0].ToolID != "s3" || rows[0].Images != tc.want {
			t.Fatalf("rows = %+v, want result with %d images", rows, tc.want)
		}
	}
}

// TestAgyChatSystemMessages: what agy says only to its models makes no row, and
// Orchestrator's handoffs carry the report or the plan alone (ADR-0112).
func TestAgyChatSystemMessages(t *testing.T) {
	want := []struct{ notice, text string }{
		{proto.ChatNoticeToExecutor, "# Remaining plan\n\n1. Add the worktree dialog in `internal/ui/view`.\n2. Run `go test ./internal/ui/view`.\n\nThe dialog quotes this line:\n</plan>\nand goes on."},
		{proto.ChatNoticeToPlanner, "Status report:\n\n1. Done: step 1 and step 2; `go test ./internal/helper` passed.\n2. Remaining: step 3."},
		{proto.ChatNoticeToPlanner, ""},
	}
	rows := agyFixtureRows(t, "orchestrator", agyAgent{})
	if len(rows) != len(want) {
		t.Fatalf("rows=%+v", rows)
	}
	for i, w := range want {
		if r := rows[i]; r.Kind != proto.ChatKindNotice || r.Notice != w.notice || r.Text != w.text || r.Truncated {
			t.Fatalf("row %d=%+v", i, r)
		}
	}
	if sub := agyFixtureRows(t, "orchestrator", agySubagentChat{}); !reflect.DeepEqual(sub, rows) {
		t.Fatalf("subagent rows=%+v", sub)
	}
	// Only the starts agy writes count: anything else is a notice as it is.
	for _, body := range []string{"Note. Reminder: x", "reminder: x", "[plan review]x", "[plan review due]", "Plan mode is on: x", "[Message] Reminder: x"} {
		if row, ok := agyChatNotice(body, false); !ok || row.Notice != proto.ChatNoticeInfo || row.Text != body {
			t.Fatalf("%q: %+v %v", body, row, ok)
		}
	}
	long := strings.Repeat("a", proto.MaxChatTextBytes+10)
	row, ok := agyChatNotice("Plan mode is off: go.\n\n<plan>\n"+long+"\n</plan>\n\nThe plan above.", false)
	if !ok || row.Notice != proto.ChatNoticeToExecutor || !row.Truncated || len(row.Text) > proto.MaxChatTextBytes || !strings.HasPrefix(long, row.Text) {
		t.Fatalf("long plan: truncated=%v len=%d", row.Truncated, len(row.Text))
	}
	if row, ok := agyChatNotice("[plan review] go.\n\n<report>\n</report>", false); !ok || row.Notice != proto.ChatNoticeToPlanner || row.Text != "" {
		t.Fatalf("empty report: %+v", row)
	}
}
