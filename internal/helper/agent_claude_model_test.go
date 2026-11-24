package helper

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// Reduced, sanitized Claude Code 2.1.319 transcript records from spike S12.
func TestClaudeChatModelRecords(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		name, line string
		want       *proto.ChatModel
	}{
		{"main request", `{"type":"api-request","sessionId":"s1","id":"r1","timestamp":"2026-11-08T03:49:46.183Z","version":"2.1.319","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","betas":["x"],"max_tokens":128000,"thinking":{"type":"adaptive","display":"summarized"},"output_config":{"effort":"xhigh"}}}`, &proto.ChatModel{ID: "claude-opus-5-5", Effort: proto.ChatEffortXHigh, Speed: "standard"}},
		{"fast request", `{"type":"api-request","version":"2.1.331","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","output_config":{"effort":"xhigh"},"speed":"fast"}}`, &proto.ChatModel{ID: "claude-opus-5-5", Effort: proto.ChatEffortXHigh, Speed: "fast"}},
		{"unknown request speed", `{"type":"api-request","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","speed":"standard"}}`, &proto.ChatModel{ID: "claude-opus-5-5"}},
		{"null request speed", `{"type":"api-request","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","speed":null}}`, &proto.ChatModel{ID: "claude-opus-5-5"}},
		{"null request parameters", `{"type":"api-request","querySource":"repl_main_thread","params":null}`, nil},
		{"other request", `{"type":"api-request","sessionId":"s1","id":"r2","timestamp":"2026-11-08T03:49:47.000Z","version":"2.1.319","querySource":"sdk","params":{"model":"claude-haiku-5-5","output_config":{"effort":"low"}}}`, nil},
		{"identity", `{"type":"attachment","isSidechain":false,"cwd":"/home/u/proj","gitBranch":"main","sessionId":"s1","timestamp":"2026-11-08T03:49:46.200Z","attachment":{"type":"model","identity":{"modelId":"claude-opus-5-5","marketingName":"Opus 5.5","knowledgeCutoff":"June 2026"},"text":"You are powered by the model named Opus 5.5."}}`, &proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5"}},
		{"enter", `{"type":"attachment","isSidechain":false,"cwd":"/home/u/proj","sessionId":"s1","timestamp":"2026-11-08T04:38:10.000Z","attachment":{"type":"ultra_effort_enter","reminderType":"full"}}`, &proto.ChatModel{Ultracode: &on}},
		{"exit", `{"type":"attachment","isSidechain":false,"cwd":"/home/u/proj","sessionId":"s1","timestamp":"2026-11-08T04:39:10.000Z","attachment":{"type":"ultra_effort_exit"}}`, &proto.ChatModel{Ultracode: &off}},
		{"command invocation", `{"type":"user","isSidechain":false,"cwd":"/home/u/proj","sessionId":"s1","timestamp":"2026-11-08T04:37:20.000Z","message":{"role":"user","content":"<command-name>/model</command-name>\n            <command-message>model</command-message>\n            <command-args>opus</command-args>"}}`, nil},
		{"system kept model", "{\"type\":\"system\",\"subtype\":\"local_command\",\"isSidechain\":false,\"cwd\":\"/home/u/proj\",\"sessionId\":\"s1\",\"timestamp\":\"2026-11-08T04:37:25.000Z\",\"content\":\"<local-command-stdout>Kept model as `Sonnet 5.5`</local-command-stdout>\"}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, model := (claudeAgent{}).ChatRecord([]byte(tc.line))
			if !reflect.DeepEqual(model, tc.want) {
				t.Fatalf("model = %+v, want %+v", model, tc.want)
			}
			var sidechain map[string]any
			if err := json.Unmarshal([]byte(tc.line), &sidechain); err != nil {
				t.Fatal(err)
			}
			sidechain["isSidechain"] = true
			raw, _ := json.Marshal(sidechain)
			rows, meta, model := (claudeAgent{}).ChatRecord(raw)
			if len(rows) != 0 || meta != nil || model != nil {
				t.Fatal("sidechain was not skipped")
			}
		})
	}
}

func TestClaudeChatModelCommands(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		output string
		want   *proto.ChatModel
	}{
		{"Set model to `Opus 5.5` and saved as your default for new sessions", &proto.ChatModel{Name: "Opus 5.5"}},
		{"\x1b[38;5;208m↯\x1b[39m Fast mode ON · $8/$40 per Mtok", &proto.ChatModel{Speed: "fast"}},
		{"Fast mode OFF", &proto.ChatModel{Speed: "standard"}},
		{"\x1b[38;5;208m↯\x1b[39m Fast mode ON · model set to `Opus 5.5` · $8/$40 per Mtok", &proto.ChatModel{Name: "Opus 5.5", Speed: "fast"}},
		{"↯ Fast mode ON · Draws from usage credits", &proto.ChatModel{Speed: "fast"}},
		{"Set model to `Sonnet 5.5` and saved as your default for new sessions · Fast mode OFF", &proto.ChatModel{Name: "Sonnet 5.5", Speed: "standard"}},
		{"Set model to `Opus 5.5` and saved as your default for new sessions · Fast mode ON", &proto.ChatModel{Name: "Opus 5.5", Speed: "fast"}},
		{"Fast mode unavailable: Fast mode is currently unavailable", nil},
		{"↯ Fast mode ON · model set to `bad\x00name` · Draws from usage credits", &proto.ChatModel{Speed: "fast"}},
		{"Set effort level to high (saved as your default for new sessions): Comprehensive implementation with extensive testing and documentation", &proto.ChatModel{Effort: proto.ChatEffortHigh}},
		{"Set effort level to max (this session only): Maximum capability with deepest reasoning.", &proto.ChatModel{Effort: proto.ChatEffortMax}},
		{"Set effort level to medium (saved as your default for new sessions): Balanced · Ultracode off", &proto.ChatModel{Effort: proto.ChatEffortMedium, Ultracode: &off}},
		{"Set effort level to high: Comprehensive · Ultracode on", &proto.ChatModel{Effort: proto.ChatEffortHigh, Ultracode: &on}},
		{"Set effort level to low", &proto.ChatModel{Effort: proto.ChatEffortLow}},
		{"Set effort level to xhigh(this session)", &proto.ChatModel{Effort: proto.ChatEffortXHigh}},
		{"Set effort level to auto: adaptive", &proto.ChatModel{Effort: proto.ChatEffortAuto}},
		{"Kept effort level as high", &proto.ChatModel{Effort: proto.ChatEffortHigh}},
		{"Kept effort level as low (saved)", &proto.ChatModel{Effort: proto.ChatEffortLow}},
		{"Effort level set to auto", &proto.ChatModel{Effort: proto.ChatEffortAuto}},
		{"Effort set to auto", &proto.ChatModel{Effort: proto.ChatEffortAuto}},
		{"Ultracode on (this session only): dynamic workflows on every task. Effort stays max.", &proto.ChatModel{Ultracode: &on}},
		{"Ultracode off. Effort stays max.", &proto.ChatModel{Ultracode: &off}},
		{"Kept model as `Sonnet 5.5`", nil}, {"Error: Set effort level to high", nil}, {"Set effort level to invalid", nil},
		{"Set effort level to invalid · Ultracode off", &proto.ChatModel{Ultracode: &off}},
		{"Set model to Opus", nil}, {"Set model to `unfinished", nil}, {"Set model to ``", nil},
		{"Set model to `bad\x00name`", nil}, {"Set model to `bad\nname`", nil}, {"Set model to `" + strings.Repeat("n", proto.MaxChatModelNameBytes+1) + "`", nil},
	} {
		for _, kind := range []string{"user", "system"} {
			t.Run(kind+"/"+tc.output, func(t *testing.T) {
				content := "<local-command-stdout> \n" + tc.output + "\n </local-command-stdout>"
				record := map[string]any{"type": kind, "isSidechain": false, "cwd": "/home/u/proj", "sessionId": "s1", "timestamp": "2026-11-08T04:37:20.001Z"}
				if kind == "user" {
					record["message"] = map[string]any{"role": "user", "content": content}
				} else {
					record["subtype"], record["content"] = "local_command", content
				}
				raw, _ := json.Marshal(record)
				rows, meta, model := (claudeAgent{}).ChatRecord(raw)
				if !reflect.DeepEqual(model, tc.want) {
					t.Fatalf("model = %+v, want %+v", model, tc.want)
				}
				if meta == nil || meta.CWD != "/home/u/proj" || len(rows) != 1 || rows[0].Notice != proto.ChatNoticeCommand {
					t.Fatal("model parsing changed rows or metadata")
				}
				record["isSidechain"] = true
				raw, _ = json.Marshal(record)
				rows, meta, model = (claudeAgent{}).ChatRecord(raw)
				if len(rows) != 0 || meta != nil || model != nil {
					t.Fatal("sidechain command not skipped")
				}
			})
		}
	}
}

func TestClaudeChatFastCommandRow(t *testing.T) {
	raw := []byte(`{"type":"user","message":{"role":"user","content":"<command-name>/fast</command-name>\n            <command-message>fast</command-message>\n            <command-args>on</command-args>"}}`)
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	on := true
	command, ok := proto.ChatModelCommand(spec, proto.ChatModelParams{Fast: &on})
	rows, _, model := (claudeAgent{}).ChatRecord(raw)
	if !ok || command != "/fast on" || len(rows) != 1 || rows[0].Kind != proto.ChatKindUser || rows[0].Text != command || model != nil {
		t.Fatalf("command %q, rows %+v, model %+v", command, rows, model)
	}
}

func TestClaudeChatModelMalformedFields(t *testing.T) {
	for _, tc := range []struct {
		fields string
		want   *proto.ChatModel
	}{
		{`"type":"api-request","querySource":"repl_main_thread","params":{"model":42,"output_config":{"effort":"high"}}`, &proto.ChatModel{Effort: proto.ChatEffortHigh, Speed: "standard"}},
		{`"type":"api-request","querySource":"repl_main_thread","params":{"model":"valid","output_config":{"effort":false}}`, &proto.ChatModel{ID: "valid", Speed: "standard"}},
		{`"type":"api-request","querySource":"repl_main_thread","params":{"model":"valid","output_config":[]}`, &proto.ChatModel{ID: "valid", Speed: "standard"}},
		{`"type":"api-request","querySource":"repl_main_thread","params":{"model":"bad\u0000id","output_config":{"effort":"auto"}}`, &proto.ChatModel{Effort: proto.ChatEffortAuto, Speed: "standard"}},
		{`"type":"api-request","querySource":"repl_main_thread","params":{"model":"` + strings.Repeat("i", proto.MaxChatModelIDBytes+1) + `","output_config":{"effort":"low"}}`, &proto.ChatModel{Effort: proto.ChatEffortLow, Speed: "standard"}},
		{`"type":"api-request","querySource":"repl_main_thread","params":{"model":"bad` + string([]byte{0xff}) + `","output_config":{"effort":"max"}}`, &proto.ChatModel{Effort: proto.ChatEffortMax, Speed: "standard"}},
		{`"type":"api-request","querySource":"repl_main_thread","params":{"model":"valid","output_config":{"effort":"unknown"}}`, &proto.ChatModel{ID: "valid", Speed: "standard"}},
		{`"type":"api-request","querySource":"repl_main_thread","params":{"model":"valid","output_config":{"effort":"high"},"speed":true}`, &proto.ChatModel{ID: "valid", Effort: proto.ChatEffortHigh}},
		{`"type":"api-request","querySource":42,"params":{"model":"ignored"}`, nil},
		{`"type":"api-request","params":{"model":"ignored"}`, nil},
		{`"type":"attachment","attachment":{"type":"model","identity":{"modelId":"valid","marketingName":[]}}`, &proto.ChatModel{ID: "valid"}},
		{`"type":"attachment","attachment":{"type":"model","identity":{"modelId":false,"marketingName":"Valid name"}}`, &proto.ChatModel{Name: "Valid name"}},
		{`"type":"attachment","attachment":{"type":"model","identity":{"modelId":"bad\nID","marketingName":"Valid name"}}`, &proto.ChatModel{Name: "Valid name"}},
		{`"type":"attachment","attachment":{"type":"model","identity":{"modelId":"valid","marketingName":"bad\u0085name"}}`, &proto.ChatModel{ID: "valid"}},
		{`"type":"attachment","attachment":{"type":"model","identity":{"modelId":"valid","marketingName":"bad` + string([]byte{0xff}) + `"}}`, &proto.ChatModel{ID: "valid"}},
		{`"type":"attachment","attachment":{"type":"model","identity":[]}`, nil},
		{`"type":"user","message":{"content":"<local-command-stderr>Set effort level to high</local-command-stderr>"}`, nil},
		{`"type":"user","message":{"content":"Set effort level to high"}`, nil},
		{`"type":"user","message":{"content":"<local-command-stdout>Set effort level to high"}`, nil},
		{`"type":"system","subtype":"informational","content":"<local-command-stdout>Set effort level to high</local-command-stdout>"`, nil},
	} {
		raw := []byte(`{"cwd":"/home/u/proj",` + tc.fields + `}`)
		_, meta, model := (claudeAgent{}).ChatRecord(raw)
		if meta == nil || meta.CWD != "/home/u/proj" || !reflect.DeepEqual(model, tc.want) {
			t.Fatalf("malformed model affected other fields: meta=%+v model=%+v want=%+v", meta, model, tc.want)
		}
	}
}
