package helper

import (
	"encoding/json"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestStatuslineWindow(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{`1000000`, 1000000}, {`1`, 1}, {`100000000`, 100000000},
		{`0`, 0}, {`-1`, 0}, {`100000001`, 0}, {`1e3`, 0}, {`1.5`, 0}, {`"1000"`, 0}, {`null`, 0}, {`true`, 0},
	} {
		input := strings.TrimSuffix(statuslineInput, "}") + `,"context_window":{"context_window_size":` + tc.raw + `}}`
		got := parseStatusline([]byte(input))
		if got == nil || got.Model.ID != "claude-opus-5-5" || got.Model.Window != tc.want {
			t.Fatalf("window %s: %+v", tc.raw, got)
		}
	}
	// A window alone is a model setting; malformed context_window does not discard ID.
	input := `{"session_id":"s","transcript_path":"/record.jsonl","context_window":{"context_window_size":1000}}`
	got := parseStatusline([]byte(input))
	if got == nil || got.Model.Window != 1000 {
		t.Fatal("window-only status line rejected")
	}
	for _, raw := range []string{`null`, `[]`, `"bad"`} {
		input := strings.TrimSuffix(statuslineInput, "}") + `,"context_window":` + raw + `}`
		if got := parseStatusline([]byte(input)); got == nil || got.Model.ID == "" {
			t.Fatal("bad context window discarded model")
		}
	}
}

func TestStatuslineWindowDeduplication(t *testing.T) {
	requireHookLinux(t)
	f := newStatuslineTerminal(t, fakeOpts{})
	run := func(window string) {
		runStatusline(t, hookEnv(f), []byte(strings.TrimSuffix(statuslineInput, "}")+`,"context_window":{"context_window_size":`+window+`}}`))
	}
	run("1000000")
	run("1000000")
	if hookCallCount(f) != 1 || statuslineConnections(f) != 1 {
		t.Fatal("equal window was not deduplicated")
	}
	run("200000")
	if hookCallCount(f) != 2 {
		t.Fatal("changed window was deduplicated")
	}
	var got proto.AgentModelParams
	if json.Unmarshal(f.lastCall(t).params, &got) != nil || got.Model.Window != 200000 {
		t.Fatal("window missing from report")
	}
}
