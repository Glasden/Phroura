package helper

import (
	"bytes"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func codexChatFixture(t *testing.T, mode string) []byte {
	t.Helper()
	b, err := os.ReadFile(path.Join("testdata", "chat", "codex-"+mode+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Reduced from Codex 0.167.0's isolated TUI rollout on ora1.
const codexChatTurnContextFixture = `{"type":"turn_context","payload":{"model":"gpt-6-sol","effort":"medium","collaboration_mode":{"mode":"default","settings":{"model":"gpt-6-sol","reasoning_effort":"medium"}}}}`
const codexChatSettingsAppliedFixture = `{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"id","thread_settings":{"model":"gpt-6-astra","reasoning_effort":"ultra","model_provider_id":"fixture","collaboration_mode":{"mode":"default","settings":{"model":"gpt-6-astra","reasoning_effort":"ultra"}}}}}`

func TestCodexChatModel(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		want       *proto.ChatModel
	}{
		{"turn context", codexChatTurnContextFixture, &proto.ChatModel{ID: "gpt-6-sol", Effort: proto.ChatEffortMedium}},
		{"settings applied", codexChatSettingsAppliedFixture, &proto.ChatModel{ID: "gpt-6-astra", Effort: proto.ChatEffortUltra}},
		{"older model-only record", `{"type":"turn_context","payload":{"model":"gpt-6-sol"}}`, &proto.ChatModel{ID: "gpt-6-sol"}},
		{"bad model", `{"type":"turn_context","payload":{"model":6,"effort":"none"}}`, &proto.ChatModel{Effort: proto.ChatEffortNone}},
		{"bad model text", `{"type":"turn_context","payload":{"model":"bad\ntext","effort":"ultra"}}`, &proto.ChatModel{Effort: proto.ChatEffortUltra}},
		{"bad UTF-8 model", "{\"type\":\"turn_context\",\"payload\":{\"model\":\"\xff\",\"effort\":\"ultra\"}}", &proto.ChatModel{Effort: proto.ChatEffortUltra}},
		{"bad effort", `{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"model":"gpt-6-astra","reasoning_effort":[]}}}`, &proto.ChatModel{ID: "gpt-6-astra"}},
		{"Claude-only effort", `{"type":"turn_context","payload":{"effort":"auto"}}`, nil},
		{"malformed settings", `{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":[]}}`, nil},
		{"unrelated event", `{"type":"event_msg","payload":{"type":"unknown","thread_settings":{"model":"gpt-6-astra","reasoning_effort":"ultra"}}}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, meta, model := (codexAgent{}).ChatRecord([]byte(tc.line))
			if len(rows) != 0 || meta != nil || !reflect.DeepEqual(model, tc.want) {
				t.Fatalf("rows=%+v, meta=%+v, model=%+v, want model=%+v", rows, meta, model, tc.want)
			}
		})
	}
}

func TestCodexChatModelSpeed(t *testing.T) {
	for _, tc := range []struct {
		tier, speed string
	}{
		{`"ultrafast"`, "ultrafast"}, {`"priority"`, "priority"}, {`"default"`, "standard"},
		{`"flex"`, ""}, {`"standard"`, ""}, {"false", ""}, {"null", ""},
	} {
		line := `{"timestamp":"2026-11-24T03:23:05.071Z","type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"fixture","thread_settings":{"model":"gpt-6.2-sol","model_provider_id":"mock","service_tier":` + tc.tier + `,"reasoning_effort":"high"}}}`
		rows, _, got := (codexAgent{}).ChatRecord([]byte(line))
		want := &proto.ChatModel{ID: "gpt-6.2-sol", Effort: "high", Speed: tc.speed}
		if len(rows) != 0 || !reflect.DeepEqual(got, want) {
			t.Errorf("tier %s: model = %+v, want %+v", tc.tier, got, want)
		}
	}
}

func TestCodexChatFixtures(t *testing.T) {
	type visible struct{ kind, text, notice string }
	wantTurn := []visible{
		{kind: proto.ChatKindUser, text: "S7:commentary"},
		{kind: proto.ChatKindThinking, text: "Fixture reasoning summary"},
		{kind: proto.ChatKindText, text: "COMMENTARY before tool"},
		{kind: proto.ChatKindToolUse, text: "echo hi"},
		{kind: proto.ChatKindToolResult, text: "hi"},
		{kind: proto.ChatKindText, text: "FINAL ONLY"},
		{kind: proto.ChatKindNotice, notice: proto.ChatNoticeTurnEnd},
	}
	for _, mode := range []string{"paginated", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			want := append([]visible(nil), wantTurn...)
			if mode == "paginated" {
				want = append(want,
					visible{kind: proto.ChatKindUser, text: "S7:err code=500"},
					visible{kind: proto.ChatKindNotice, notice: proto.ChatNoticeAPIError},
					visible{kind: proto.ChatKindUser, text: "S7:hang secs=25"},
					visible{kind: proto.ChatKindNotice, notice: proto.ChatNoticeInterrupted},
				)
			}
			var got []visible
			var callID string
			var haveMeta, haveWindow bool
			for line := range bytes.SplitSeq(codexChatFixture(t, mode), []byte{'\n'}) {
				rows, meta, model := (codexAgent{}).ChatRecord(line)
				if model != nil {
					if *model != (proto.ChatModel{Window: 258400}) {
						t.Fatal("unexpected model settings", model)
					}
					haveWindow = true
				}
				haveMeta = haveMeta || meta != nil && meta.CWD == "/workspace/demo"
				for _, row := range rows {
					if row.At == "" {
						t.Fatal("visible row lacks timestamp")
					}
					switch row.Kind {
					case proto.ChatKindToolUse:
						if row.Tool != "exec_command" || row.Summary != "echo hi" || row.ToolID == "" {
							t.Fatal("incorrect tool mapping", row)
						}
						callID = row.ToolID
					case proto.ChatKindToolResult:
						if row.ToolID != callID || row.Error || !strings.HasSuffix(strings.TrimSpace(row.Text), "\nhi") {
							t.Fatal("incorrect tool result", row)
						}
						row.Text = "hi"
					case proto.ChatKindNotice:
						if row.DurationMs == nil || *row.DurationMs <= 0 {
							t.Fatal("terminal event lacks duration", row)
						}
						if row.Notice == proto.ChatNoticeAPIError {
							if row.Text == "" {
								t.Fatal("terminal error lacks text")
							}
							row.Text = ""
						}
					}
					got = append(got, visible{row.Kind, row.Text, row.Notice})
				}
			}
			if !haveMeta || !haveWindow || !reflect.DeepEqual(got, want) {
				t.Fatalf("meta=%v, visible=%+v, want=%+v", haveMeta, got, want)
			}
		})
	}
}

func TestCodexChatPTCFixture(t *testing.T) {
	type toolRow struct {
		id, tool, summary, output string
		command, script           bool
	}
	want := []toolRow{
		{id: "call_one", tool: "exec_command", summary: "cat README.md", script: true},
		{id: "exec-00000000-0000-4000-a000-000000000001", tool: "exec_command", summary: "cat README.md", command: true},
		{id: "exec-00000000-0000-4000-a000-000000000001", output: "Demo project\n"},
		{id: "call_one", output: "Demo project\n"},
		{id: "call_mixed", tool: "exec", summary: "exec_command, web__run"},
		{id: "exec-00000000-0000-4000-a000-000000000002", tool: "exec_command", summary: "rg --files", command: true},
		{id: "exec-00000000-0000-4000-a000-000000000002", output: "README.md\nmain.go\n"},
		{id: "exec-00000000-0000-4000-a000-000000000003", tool: "exec_command", summary: "git status --short", command: true},
		{id: "exec-00000000-0000-4000-a000-000000000003"},
		{id: "call_mixed", output: "Found Go testing documentation."},
		{id: "call_clock", tool: "clock__curr_time"},
		{id: "call_clock", output: `{"current_time":"2026-11-10 08:00:03 UTC"}`},
		{id: "call_script", tool: "exec"},
		{id: "call_script", output: "3"},
		{id: "call_yield", tool: "exec_command", summary: "go test ./...", script: true},
		{id: "call_yield", output: "Output:\n"},
		{id: "exec-00000000-0000-4000-a000-000000000005", tool: "exec_command", summary: "go test ./...", command: true},
		{id: "exec-00000000-0000-4000-a000-000000000005", output: "ok demo\n"},
		{id: "call_wait", tool: "wait", script: true},
		{id: "call_wait", output: `{"exit_code":0,"output":"ok demo\n"}`},
	}
	var got []toolRow
	for line := range bytes.SplitSeq(codexChatFixture(t, "ptc"), []byte{'\n'}) {
		rows, _, _ := (codexAgent{}).ChatRecord(line)
		for _, row := range rows {
			if row.Kind == proto.ChatKindToolUse {
				if row.At == "" || row.Text == "" {
					t.Fatalf("missing original tool input or timestamp: %+v", row)
				}
				got = append(got, toolRow{id: row.ToolID, tool: row.Tool, summary: row.Summary, command: row.Command, script: row.Script})
			}
			if row.Kind == proto.ChatKindToolResult {
				index := len(got)
				if index >= len(want) || row.Error || !strings.HasSuffix(row.Text, want[index].output) || want[index].output == "" && row.Text != "" {
					t.Fatalf("unexpected tool output at %d: %+v", index, row)
				}
				got = append(got, toolRow{id: row.ToolID, output: want[index].output})
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tool rows = %+v, want %+v", got, want)
	}
}

func TestCodexChatCommandRows(t *testing.T) {
	const id = "exec-00000000-0000-4000-a000-000000000001"
	line := `{"timestamp":"2026-11-10T08:00:00Z","ordinal":1,"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"` + id + `","command":["/bin/bash","-lc","cat <<'EOF'\nα β\nEOF\n"],"status":"completed","exit_code":7,"aggregated_output":"α β\n... command output truncated for persistence ...\nlast\n"}}}`
	rows, _, _ := (codexAgent{}).ChatRecord([]byte(line))
	if len(rows) != 2 || rows[0].Kind != proto.ChatKindToolUse || !rows[0].Command || rows[0].ToolID != id || rows[0].Text != "cat <<'EOF'\nα β\nEOF\n" || rows[0].Summary != "cat <<'EOF'" ||
		rows[1].Kind != proto.ChatKindToolResult || rows[1].ToolID != id || !rows[1].Error || !rows[1].Truncated || !strings.HasSuffix(rows[1].Text, "last\n") || rows[0].At != rows[1].At {
		t.Fatalf("unexpected command pair: %+v", rows)
	}
	for _, record := range []string{
		strings.Replace(line, id, "call_direct", 1),
		strings.Replace(line, `"status":"completed"`, `"status":"in_progress"`, 1),
		strings.Replace(line, `"/bin/bash"`, `null`, 1),
	} {
		if rows, _, _ := (codexAgent{}).ChatRecord([]byte(record)); len(rows) != 0 {
			t.Fatalf("unexpected command rows: %+v", rows)
		}
	}
}

func TestCodexPTCLabels(t *testing.T) {
	for _, tc := range []struct {
		name, script, tool, summary string
		shellOnly                   bool
	}{
		{"literal shell command", `text(await tools.exec_command({cmd: 'git status'}));`, "exec_command", "git status", true},
		{"computed command", `text(await tools.exec_command({cmd: "cat " + path}));`, "exec_command", "", true},
		{"quoted strings and comments", "// tools.view_image({});\n/* tools.write_stdin({}); */\n" +
			"const note = 'tools.exec_command({})'; const pattern = /tools.exec_command[(]/; " +
			"text(await tools.mcp__server__search({q: `tools.apply_patch(...)`}));", "mcp__server__search", "", false},
		{"unrelated member", `const other = $tools.exec_command({}); const value = object.tools.apply_patch(1);`, "exec", "", false},
		{"dynamic name", `text(await tools[name]({}));`, "exec", "", false},
		{"command and computed tool", `await tools.exec_command(a); await tools["web__run"](b);`, "exec_command", "", false},
		{"command and tool alias", `const run = tools.web__run; await tools.exec_command(a); await run(b);`, "exec_command", "", false},
		{"template interpolation", "text(`prefix ${render(`tools.fake()`)}`);", "exec", "", false},
		{"repeated call", `await Promise.all([tools.exec_command(a), tools.exec_command(b)]);`, "exec_command", "", true},
		{"large script", strings.Repeat(" ", proto.MaxChatTextBytes) + `tools.exec_command({});`, "exec", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := proto.ChatRow{Tool: "exec", ToolID: "call_cell", Text: tc.script}
			if got := codexPTCLabel(&row); got != tc.shellOnly {
				t.Errorf("shell only = %v, want %v", got, tc.shellOnly)
			}
			if row.Tool != tc.tool || row.Summary != tc.summary || row.ToolID != "call_cell" || row.Text != tc.script {
				t.Fatalf("label = %q · %q, want %q · %q with unchanged input and ID", row.Tool, row.Summary, tc.tool, tc.summary)
			}
		})
	}
}

func TestCodexChatRecordVariants(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		want       []proto.ChatRow
	}{
		{"user attachments", `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"look "},{"type":"image","image_url":"private-payload"},{"type":"local_image","path":"/private.png"},{"type":"text","text":"here"}]}}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindUser, Text: "look here", Images: 2}}},
		{"pasted image with text", `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"local_image","path":"/uploads/plain.png"},{"type":"text","text":"[Image #1] attachment case one","text_elements":[{"byte_range":{"start":0,"end":10},"placeholder":"[Image #1]"}]}]}}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindUser, Text: "attachment case one", Images: 1}}},
		{"pasted image only", `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"local_image","path":"/uploads/plain.png"},{"type":"text","text":"[Image #1]","text_elements":[{"byte_range":{"start":0,"end":10},"placeholder":"[Image #1]"}]}]}}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindUser, Images: 1}}},
		{"image between text with literal label", `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"é [Image #1] keep [Image #2]","text_elements":[{"byte_range":{"start":3,"end":13},"placeholder":"[Image #1]"}]},{"type":"local_image","path":"/uploads/spaced image.png"}]}}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindUser, Text: "é keep [Image #2]", Images: 1}}},
		{"image label next to a word", `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"local_image","path":"/uploads/plain.png"},{"type":"text","text":"before[Image #1] after","text_elements":[{"byte_range":{"start":6,"end":16},"placeholder":"[Image #1]"}]}]}}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindUser, Text: "before after", Images: 1}}},
		{"invalid image label range", `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"local_image","path":"/uploads/plain.png"},{"type":"text","text":"[Image #1] keep","text_elements":[{"byte_range":{"start":0,"end":99},"placeholder":"[Image #1]"}]}]}}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindUser, Text: "[Image #1] keep", Images: 1}}},
		{"legacy attachments", `{"type":"event_msg","payload":{"type":"user_message","message":"look here","images":["private-payload"],"local_images":["/private.png"]}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindUser, Text: "look here", Images: 2}}},
		{"custom call", `{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"call_1","name":"apply_patch","input":"*** Begin Patch"}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindToolUse, ToolID: "call_1", Tool: "apply_patch", Text: "*** Begin Patch"}}},
		{"namespaced exec", `{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"call_1","name":"exec","namespace":"another_server","input":"tools.exec_command({})"}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindToolUse, ToolID: "call_1", Tool: "exec", Text: "tools.exec_command({})"}}},
		{"content output", `{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"call_1","output":[{"type":"input_text","text":"one"},{"type":"input_image","image_url":"private-payload"},{"type":"input_text","text":"two"}]}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindToolResult, ToolID: "call_1", Text: "one\ntwo"}}},
		{"compaction", `{"type":"compacted","payload":{"replacement_history":[{"role":"user","text":"old"}]}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCompacted}}},
		{"duration overflow", `{"type":"event_msg","payload":{"type":"turn_complete","duration_ms":1e80}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd}}},
		{"raw reasoning", `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"Reasoning","summary_text":[],"raw_content":["hidden"]}}}`, nil},
		{"unknown output", `{"type":"response_item","payload":{"type":"function_call_output","call_id":"call_1","output":{"text":"unrecognized"}}}`, nil},
		{"invalid JSON", `{"type":"event_msg","payload":`, nil},
		{"malformed content neighbor", `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":7},{"type":"Text","text":"kept"}]}}}`,
			[]proto.ChatRow{{Kind: proto.ChatKindText, Text: "kept"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, meta, model := (codexAgent{}).ChatRecord([]byte(tc.line))
			if meta != nil || model != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("rows=%+v, want=%+v, meta=%+v, model=%+v", got, tc.want, meta, model)
			}
		})
	}
}

func TestCodexChatRecordBounds(t *testing.T) {
	line := `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[` +
		strings.Repeat(`{"type":"Text","text":"x"},`, proto.MaxChatLineBlocks) + `{"type":"Text","text":"extra"}]}}}`
	rows, _, _ := (codexAgent{}).ChatRecord([]byte(line))
	if len(rows) != 1 || !rows[0].Truncated || rows[0].Text != strings.Repeat("x", proto.MaxChatLineBlocks) {
		t.Fatalf("unexpected bounded rows: %+v", rows)
	}
	line = `{"type":"response_item","payload":{"type":"function_call","call_id":"` + strings.Repeat("x", proto.MaxChatToolBytes+1) + `","name":"tool","arguments":"{}"}}`
	if rows, _, _ := (codexAgent{}).ChatRecord([]byte(line)); len(rows) != 0 {
		t.Fatal("oversized ID was passed to Chat")
	}
}

func TestCodexChatMeta(t *testing.T) {
	for _, tc := range []struct {
		payload string
		want    *proto.ChatMeta
	}{
		{`{"cwd":"/repo","git":{"branch":"main"}}`, &proto.ChatMeta{CWD: "/repo", Branch: "main"}},
		{`{"cwd":"/repo"}`, &proto.ChatMeta{CWD: "/repo"}},
		{`{"cwd":"/repo/../other"}`, nil},
		{`{"cwd":"/repo","git":{"branch":"main\u0000"}}`, nil},
		{`{"cwd":"/repo","git":{"branch":4}}`, nil},
	} {
		line := `{"type":"session_meta","payload":` + tc.payload + `}`
		rows, got, model := (codexAgent{}).ChatRecord([]byte(line))
		if len(rows) != 0 || model != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("payload=%s, meta=%+v, want=%+v", tc.payload, got, tc.want)
		}
	}
}

func TestCodexChatPath(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"/home/u/.codex/sessions/2026/11/09/rollout-2026-11-09T10-30-00-id.jsonl", true},
		{"/custom root/sessions/2026/11/09/rollout-id.jsonl", true},
		{"/sessions/2026/11/09/rollout-id.jsonl", false},
		{"custom/sessions/2026/11/09/rollout-id.jsonl", false},
		{"/custom/../custom/sessions/2026/11/09/rollout-id.jsonl", false},
		{"/custom/sessions/2026/11/9/rollout-id.jsonl", false},
		{"/custom/sessions/2026/11/09/not-a-rollout.jsonl", false},
		{"/custom/sessions/2026/11/09/rollout-.jsonl", false},
		{"/custom/sessions/2026/11/09/rollout-\x00.jsonl", false},
		{"/custom/archived_sessions/rollout-id.jsonl", false},
	} {
		if got := (codexAgent{}).ChatPath(tc.name); got != tc.want {
			t.Errorf("ChatPath(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCodexChatContextAndWindow(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		used, window  int
		known         bool
	}{
		{"token count", `{"type":"token_count","info":{"total_token_usage":{"total_tokens":999},"last_token_usage":{"total_tokens":31583},"model_context_window":475000}}`, 31583, 475000, true},
		{"zero usage", `{"type":"token_count","info":{"last_token_usage":{"total_tokens":0}}}`, 0, 0, true},
		{"null info", `{"type":"token_count","info":null,"rate_limits":{}}`, 0, 0, false},
		{"missing last usage", `{"type":"token_count","info":{"total_token_usage":{"total_tokens":999},"model_context_window":475000}}`, 0, 475000, false},
		{"bad usage good window", `{"type":"token_count","info":{"last_token_usage":{"total_tokens":"10"},"model_context_window":475000}}`, 0, 475000, false},
		{"good usage bad window", `{"type":"token_count","info":{"last_token_usage":{"total_tokens":10},"model_context_window":1e3}}`, 10, 0, true},
		{"task started", `{"type":"task_started","turn_id":"t1","model_context_window":475000}`, 0, 475000, false},
		{"zero window", `{"type":"task_started","model_context_window":0}`, 0, 0, false},
		{"large window", `{"type":"task_started","model_context_window":100000001}`, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := []byte(`{"type":"event_msg","payload":` + tc.payload + `}`)
			rows, _, model := (codexAgent{}).ChatRecord(line)
			usage := (codexAgent{}).ChatContext(line)
			if len(rows) != 0 || (model != nil) != (tc.window != 0) || model != nil && model.Window != tc.window || (usage != nil) != tc.known || usage != nil && usage.Used != tc.used {
				t.Fatalf("model=%+v, usage=%+v", model, usage)
			}
		})
	}
	for _, bad := range []string{`1.5`, `1e3`, `-1`, `"1"`, `null`, `true`, `100000001`} {
		line := []byte(`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":` + bad + `},"model_context_window":475000}}}`)
		if (codexAgent{}).ChatContext(line) != nil {
			t.Fatal("bad usage accepted")
		}
	}
}
