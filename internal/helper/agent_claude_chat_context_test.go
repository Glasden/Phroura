package helper

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestClaudeChatContextFilters(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		used       int
		known      bool
	}{
		{"usage", `{"type":"assistant","message":{"usage":{"input_tokens":2,"output_tokens":179,"cache_read_input_tokens":52665,"cache_creation_input_tokens":2937}}}`, 55604, true},
		{"zero", `{"type":"assistant","message":{"usage":{}}}`, 0, true},
		{"not assistant", `{"type":"user","message":{"usage":{"input_tokens":1}}}`, 0, false},
		{"sidechain", `{"type":"assistant","isSidechain":true,"message":{"usage":{"input_tokens":1}}}`, 0, false},
		{"synthetic", `{"type":"assistant","message":{"model":"<synthetic>","usage":{"input_tokens":0}}}`, 0, false},
		{"unmetered", `{"type":"assistant","isUnmetered":true,"message":{"usage":{"input_tokens":1}}}`, 0, false},
		{"metered", `{"type":"assistant","isUnmetered":false,"message":{"usage":{"input_tokens":1}}}`, 1, true},
		{"missing usage", `{"type":"assistant","message":{}}`, 0, false},
		{"null usage", `{"type":"assistant","message":{"usage":null}}`, 0, false},
		{"array usage", `{"type":"assistant","message":{"usage":[]}}`, 0, false},
		{"string usage", `{"type":"assistant","message":{"usage":"bad"}}`, 0, false},
		{"maximum", `{"type":"assistant","message":{"usage":{"input_tokens":100000000}}}`, 100000000, true},
		{"sum overflow", `{"type":"assistant","message":{"usage":{"input_tokens":100000000,"cache_read_input_tokens":1}}}`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := (claudeAgent{}).ChatContext([]byte(tc.line))
			if (got != nil) != tc.known || got != nil && got.Used != tc.used {
				t.Fatalf("usage=%+v", got)
			}
		})
	}
	for _, field := range []string{"input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
		for _, bad := range []string{`1e3`, `1.5`, `-1`, `"1"`, `null`, `true`, `{}`} {
			line := `{"type":"assistant","cwd":"/repo","message":{"content":[{"type":"text","text":"kept"}],"usage":{"` + field + `":` + bad + `}}}`
			rows, meta, _ := (claudeAgent{}).ChatRecord([]byte(line))
			if (claudeAgent{}).ChatContext([]byte(line)) != nil || len(rows) != 1 || rows[0].Text != "kept" || meta == nil {
				t.Fatalf("malformed %s discarded rows or reported usage", field)
			}
		}
	}
	// These are existing sanitized real assistant records, independent of display mapping.
	data, err := os.ReadFile("testdata/chat/claude.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		var record struct {
			Type    string `json:"type"`
			Message struct {
				Usage struct {
					Input    int `json:"input_tokens"`
					Creation int `json:"cache_creation_input_tokens"`
					Read     int `json:"cache_read_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &record) != nil || record.Type != "assistant" {
			continue
		}
		want := record.Message.Usage.Input + record.Message.Usage.Creation + record.Message.Usage.Read
		if want == 0 {
			continue
		}
		got := (claudeAgent{}).ChatContext([]byte(line))
		if got == nil || got.Used != want {
			t.Fatal("sanitized real usage differs")
		}
		found = true
	}
	if !found {
		t.Fatal("fixture lost real usage records")
	}
}

// Multiple iterations and their kinds are constructed from Claude Code 2.1.322's
// selection rules; the single-message shape also matches a sanitized real record.
func TestClaudeChatContextIterationsConstructedFrom21322(t *testing.T) {
	message := `{"type":"message","input_tokens":2,"output_tokens":179,"cache_read_input_tokens":52665,"cache_creation_input_tokens":2937}`
	fallback := `{"type":"fallback_message","input_tokens":3,"output_tokens":2,"cache_read_input_tokens":4,"cache_creation_input_tokens":5}`
	for _, tc := range []struct {
		name, iterations string
		want             int
	}{
		{"not array", `{}`, 99},
		{"empty", `[]`, 99},
		{"last message", `[` + fallback + `,` + message + `]`, 55604},
		{"fallback message", `[` + message + `,` + fallback + `]`, 12},
		{"skip advisor and compaction", `[` + message + `,{"type":"advisor_message"},{"type":"compaction"}]`, 55604},
		{"only skipped kinds", `[{"type":"advisor_message"},{"type":"compaction"}]`, 99},
		{"unknown kind stops search", `[` + message + `,{"type":"unknown"}]`, 99},
		{"bad last message uses top level", `[` + message + `,{"type":"message","input_tokens":1}]`, 99},
		{"invalid numeric candidate", `[` + strings.Replace(message, `"output_tokens":179`, `"output_tokens":1e3`, 1) + `]`, 99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := `{"type":"assistant","message":{"usage":{"input_tokens":99,"iterations":` + tc.iterations + `}}}`
			got := (claudeAgent{}).ChatContext([]byte(line))
			if got == nil || got.Used != tc.want {
				t.Fatalf("usage=%+v, want %d", got, tc.want)
			}
		})
	}

	for _, field := range []string{"input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
		for _, bad := range []string{`1e3`, `1.5`, `-1`, `"1"`, `null`} {
			iteration := map[string]json.RawMessage{"type": json.RawMessage(`"message"`), "input_tokens": json.RawMessage(`2`), "output_tokens": json.RawMessage(`3`), "cache_creation_input_tokens": json.RawMessage(`4`), "cache_read_input_tokens": json.RawMessage(`5`)}
			iteration[field] = json.RawMessage(bad)
			raw, _ := json.Marshal(iteration)
			line := `{"type":"assistant","message":{"usage":{"input_tokens":99,"iterations":[` + string(raw) + `]}}}`
			if got := (claudeAgent{}).ChatContext([]byte(line)); got == nil || got.Used != 99 {
				t.Fatal("invalid iteration counter did not fall back")
			}
		}
	}

	for _, counters := range []string{
		`"input_tokens":100000001,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0`,
		`"input_tokens":100000000,"output_tokens":0,"cache_read_input_tokens":1,"cache_creation_input_tokens":0`,
		`"input_tokens":999999999999999999999999999999,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0`,
	} {
		line := `{"type":"assistant","message":{"usage":{"input_tokens":99,"iterations":[{"type":"message",` + counters + `}]}}}`
		if (claudeAgent{}).ChatContext([]byte(line)) != nil {
			t.Fatal("out-of-range selected iteration fell back to stale usage")
		}
	}
	// A valid selected iteration replaces invalid top-level counters.
	line := `{"type":"assistant","message":{"usage":{"input_tokens":"bad","iterations":[` + message + `]}}}`
	if got := (claudeAgent{}).ChatContext([]byte(line)); got == nil || got.Used != 55604 {
		t.Fatal("iteration did not replace top level")
	}
}

func TestClaudeChatModelWindowIndependentValidation(t *testing.T) {
	got := claudeChatModel(proto.ChatModel{ID: "kept", Window: -1})
	if got == nil || got.ID != "kept" || got.Window != 0 {
		t.Fatal("bad window discarded valid fields")
	}
}
