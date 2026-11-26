package helper

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"phroura/internal/proto"
)

const turnsUser = `{"type":"user","timestamp":"2026-11-14T06:00:00Z","message":{"content":"  fix\n\t the   tests  "}}` + "\n"
const turnsWork = `{"type":"assistant","timestamp":"2026-11-14T06:00:01Z","message":{"content":[{"type":"tool_use","id":"w1","name":"Write","input":{"file_path":"/srv/a.go","content":"one\ntwo\n"}}]}}` + "\n" +
	`{"type":"user","timestamp":"2026-11-14T06:00:02Z","message":{"content":[{"type":"tool_result","tool_use_id":"w1","content":"done"}]},"toolUseResult":{"type":"create","filePath":"/srv/a.go","content":"one\ntwo\n","structuredPatch":[]}}` + "\n"
const turnsReply = `{"type":"assistant","timestamp":"2026-11-14T06:00:03Z","message":{"content":[{"type":"text","text":"# Fixed\n\nAll tests pass."}]}}` + "\n"
const turnsEnd = `{"type":"system","timestamp":"2026-11-14T06:00:04Z","subtype":"turn_duration","durationMs":4000}` + "\n"
const turnsAPIError = `{"type":"assistant","timestamp":"2026-11-14T06:00:05Z","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"API Error: 529 Overloaded"}]}}` + "\n"
const turnsInterrupt = `{"type":"user","timestamp":"2026-11-14T06:00:06Z","interruptedMessageId":"x","message":{"content":"ignored"}}` + "\n"

func turnsParse(t *testing.T, lines string) []proto.ChatRow {
	t.Helper()
	var rows []proto.ChatRow
	for _, line := range strings.Split(strings.TrimSuffix(lines, "\n"), "\n") {
		r, _, _ := (claudeAgent{}).ChatRecord([]byte(line))
		rows = append(rows, r...)
	}
	return rows
}

func TestTurnsSummaries(t *testing.T) {
	for _, tc := range []struct {
		name, tail, end string
		idle            bool
		duration        *float64
	}{
		{"ordinary", turnsEnd, "done", false, turnsFloat(4000)},
		{"running", "", "", false, nil},
		{"idle without marker", "", "done", true, nil},
		{"interrupted", turnsInterrupt + turnsEnd, "interrupted", false, nil},
		{"api error", turnsAPIError + turnsEnd, "error", false, nil},
		{"interrupted wins", turnsInterrupt + turnsAPIError + turnsEnd, "interrupted", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := turnsParse(t, turnsUser+turnsWork+turnsReply+tc.tail)
			got := turnsSummarize(rows, false, tc.idle)
			if len(got) != 1 {
				t.Fatalf("got %d turns", len(got))
			}
			tr := got[0]
			if tr.Origin != "user" || tr.Prompt != "fix the tests" || tr.StartedAt != "2026-11-14T06:00:00Z" || tr.End != tc.end || !reflect.DeepEqual(tr.DurationMs, tc.duration) || tr.Steps != 1 || tr.Files != 1 || tr.Added != 2 || tr.Removed != 0 || tr.Reply != "# Fixed\n\nAll tests pass." {
				t.Fatalf("turn=%+v", tr)
			}
			if tc.end == "" {
				if tr.Step == nil || tr.Step.Tool != "Write" || tr.Step.At != "2026-11-14T06:00:01Z" || tr.EndedAt != "" {
					t.Fatalf("running=%+v", tr)
				}
			} else if tr.Step != nil || tr.EndedAt == "" {
				t.Fatalf("ended=%+v", tr)
			}
			if (tr.Error != "") != (tc.end == "error") {
				t.Fatalf("error=%q", tr.Error)
			}
		})
	}
}

func turnsFloat(v float64) *float64 { return &v }
func turnsInt(v int) *int           { return &v }

func TestTurnsOriginsAndRetention(t *testing.T) {
	lines := turnsUser + turnsReply +
		`{"type":"user","timestamp":"2026-11-14T06:01:00Z","message":{"content":"<task-notification><summary>Finished</summary></task-notification>"}}` + "\n" + turnsReply +
		`{"type":"user","timestamp":"2026-11-14T06:02:00Z","isMeta":true,"turnOrigin":"system","message":{"content":[]}}` + "\n"
	got := turnsSummarize(turnsParse(t, lines), false, false)
	if len(got) != 3 || got[0].Origin != "user" || got[1].Origin != "task" || got[2].Origin != "wake" || got[0].End != "done" || got[1].End != "done" || got[2].End != "" || got[1].Prompt != "" || got[2].StartedAt != "2026-11-14T06:02:00Z" {
		t.Fatalf("turns=%+v", got)
	}
	rows := []proto.ChatRow{}
	for i := range 8 {
		rows = append(rows, proto.ChatRow{Kind: "user", Text: strings.Repeat("x", i+1)})
	}
	got = turnsSummarize(rows, false, false)
	if len(got) != 5 || got[0].Prompt != "xxxx" || got[4].Prompt != "xxxxxxxx" {
		t.Fatalf("retained=%+v", got)
	}
	got = turnsSummarize(turnsParse(t, turnsWork+turnsReply+turnsEnd), true, false)
	if len(got) != 1 || !got[0].Partial || got[0].Origin != "" || got[0].StartedAt != "" || got[0].Prompt != "" || got[0].End != "done" || got[0].Steps != 1 {
		t.Fatalf("partial=%+v", got)
	}
	images := turnsParse(t, `{"type":"user","message":{"content":[{"type":"image"}]}}`)
	got = turnsSummarize(images, false, false)
	if got[0].Images != 1 || got[0].Prompt != "" {
		t.Fatalf("images=%+v", got)
	}
}

func TestTurnsTextLimitsAndModes(t *testing.T) {
	rows := []proto.ChatRow{
		{Kind: "user", Text: " \n\t" + strings.Repeat("字 \t", 201), Images: 2},
		{Kind: "toolUse", Tool: "Bash", ToolID: "b", Summary: "ls", Title: "List files", At: "2026-11-14T06:00:01Z"},
		{Kind: "text", Text: strings.Repeat("答", 601)},
	}
	got := turnsSummarize(rows, false, false)[0]
	if utf8.RuneCountInString(got.Prompt) != 200 || strings.ContainsAny(got.Prompt, "\n\t") || utf8.RuneCountInString(got.Reply) != 600 || !utf8.ValidString(got.Reply) || got.Step.Title != "List files" {
		t.Fatalf("limits=%+v", got)
	}
	low := turnsProject([]proto.Turn{got}, false)[0]
	want := proto.Turn{Origin: "user", Prompt: got.Prompt, Images: 2}
	if !reflect.DeepEqual(low, want) {
		t.Fatalf("low=%+v", low)
	}
	if !reflect.DeepEqual(turnsProject([]proto.Turn{got}, true)[0], got) {
		t.Fatal("full mode changed turn")
	}
	rows = append(rows, proto.ChatRow{Kind: "notice", Notice: "apiError", Text: strings.Repeat("错", 301), DurationMs: turnsFloat(31)})
	got = turnsSummarize(rows, false, false)[0]
	if got.End != "error" || utf8.RuneCountInString(got.Error) != 300 || got.DurationMs == nil || *got.DurationMs != 31 {
		t.Fatalf("error=%+v", got)
	}
	if !reflect.DeepEqual(turnsProject([]proto.Turn{got}, false)[0], got) {
		t.Fatal("ended turn lost details")
	}
}

func TestTurnsFileCountsAndPairing(t *testing.T) {
	rows := []proto.ChatRow{{Kind: "user"}}
	for i, tool := range []string{"Write", "Edit", "MultiEdit", "NotebookEdit", "apply_patch", "Bash", "Write", "Edit", "Write", "Edit"} {
		id := string(rune('a' + i))
		row := proto.ChatRow{Kind: "toolUse", Tool: tool, ToolID: id, Summary: "/srv/a", Script: i == 6}
		if i == 7 {
			row.Summary = ""
		}
		if i == 9 {
			row.Summary = "/srv/no-result"
		}
		rows = append(rows, row)
		if i == 9 {
			continue
		}
		result := proto.ChatRow{Kind: "toolResult", ToolID: id, Error: i == 8}
		if i < 4 {
			result.Added, result.Removed = turnsInt(2), turnsInt(1)
		}
		rows = append(rows, result)
	}
	got := turnsSummarize(rows, false, false)[0]
	if got.Files != 1 || got.Added != 8 || got.Removed != 4 || got.Steps != 10 {
		t.Fatalf("counts=%+v", got)
	}
	// A later duplicate result does not replace the first paired result.
	rows = append(rows, proto.ChatRow{Kind: "toolResult", ToolID: "a", Added: turnsInt(100), Removed: turnsInt(100)})
	if got := turnsSummarize(rows, false, false)[0]; got.Added != 8 {
		t.Fatalf("duplicate=%+v", got)
	}
}

func TestTurnsCodeModeFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/chat/claude-codemode.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	rows := turnsParse(t, string(data))
	got := turnsSummarize(rows, true, false)
	if len(got) != 2 || !got[0].Partial || got[1].Origin != "wake" {
		t.Fatalf("turns=%+v", got)
	}
	calls, wrappers := 0, 0
	for _, it := range turnsItems(rows) {
		if it.Kind == "toolUse" {
			calls++
			if it.completedScript() {
				wrappers++
			}
		}
	}
	if wrappers == 0 || got[0].Steps != calls-wrappers || got[0].Files != 2 || got[0].Added != 2 || got[0].Removed != 1 {
		t.Fatalf("calls=%d wrappers=%d turn=%+v", calls, wrappers, got[0])
	}
}

// TestTurnsCodeModeStep: while code runs, the Poll waiting for it is the last call;
// the step is what the code said it does.
func TestTurnsCodeModeStep(t *testing.T) {
	rows := []proto.ChatRow{
		{Kind: "user", Text: "go"},
		{Kind: "toolUse", ToolID: "c1", Tool: "REPL", Script: true, Title: "Read the config"},
		{Kind: "toolResult", ToolID: "c1", Text: "(dispatched #1)"},
		{Kind: "toolUse", ToolID: "p1", Tool: "Poll", Script: true},
		{Kind: "toolResult", ToolID: "p1", Text: "<system>…</system>"},
		{Kind: "toolUse", ToolID: "r1", Tool: "Read", Nested: true, Summary: "/p/conf.txt"},
		{Kind: "toolResult", ToolID: "r1", Text: "x"},
		{Kind: "toolUse", ToolID: "c2", Tool: "REPL", Script: true, Title: "Run the tests"},
		{Kind: "toolResult", ToolID: "c2", Text: "(dispatched #2)"},
		{Kind: "toolUse", ToolID: "p2", Tool: "Poll", Script: true, At: "2026-11-14T06:12:40Z"},
	}
	got := turnsSummarize(rows, false, false)[0]
	if want := (proto.TurnStep{Tool: "REPL", Title: "Run the tests", At: "2026-11-14T06:12:40Z"}); got.Step == nil || *got.Step != want || got.Steps != 2 {
		t.Fatalf("steps=%d step=%+v", got.Steps, got.Step)
	}
	// Once the calls the code made are in, the step is the last of them.
	rows = append(rows, proto.ChatRow{Kind: "toolResult", ToolID: "p2", Text: "<system>…</system>"},
		proto.ChatRow{Kind: "toolUse", ToolID: "b", Tool: "Bash", Nested: true, Summary: "go test ./..."})
	if got := turnsSummarize(rows, false, false)[0]; got.Step == nil || got.Step.Tool != "Bash" || got.Steps != 2 {
		t.Fatalf("after: steps=%d step=%+v", got.Steps, got.Step)
	}
	// A Poll with no code that says what it is for stays itself.
	if got := turnsSummarize([]proto.ChatRow{{Kind: "user"}, {Kind: "toolUse", Tool: "Poll", Script: true}}, false, false)[0]; got.Step == nil || got.Step.Tool != "Poll" {
		t.Fatalf("bare poll: %+v", got.Step)
	}
}

func TestTurnsWrapperSegments(t *testing.T) {
	for _, tc := range []struct {
		name, tool, result  string
		nested, fail, split bool
		want                int
	}{
		{"repl", "REPL", "dispatched", true, false, false, 1},
		{"poll", "Poll", "ready", true, false, false, 1},
		{"failed repl", "REPL", "error", true, true, false, 2},
		{"codex done", "exec", "Script completed\noutput", true, false, false, 1},
		{"codex pending", "exec", "still running", true, false, false, 2},
		{"other segment", "REPL", "ready", true, false, true, 2},
		{"no nested", "REPL", "ready", false, false, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []proto.ChatRow{{Kind: "user"}, {Kind: "toolUse", ToolID: "s", Tool: tc.tool, Script: true}, {Kind: "toolResult", ToolID: "s", Text: tc.result, Error: tc.fail}}
			if tc.split {
				rows = append(rows, proto.ChatRow{Kind: "text", Text: "next"})
			}
			rows = append(rows, proto.ChatRow{Kind: "toolUse", Tool: "Read", Nested: tc.nested})
			got := turnsSummarize(rows, false, false)[0]
			if got.Steps != tc.want {
				t.Fatalf("steps=%d want=%d", got.Steps, tc.want)
			}
		})
	}
}

func TestTurnsDiffModes(t *testing.T) {
	base := proto.PaneTurns{Pane: "%3", Agent: "claude", Path: "/a", LastAt: "one", Turns: []proto.Turn{{Origin: "user", Prompt: "go"}}}
	last := turnsBaseline([]proto.PaneTurns{base})
	next := base
	next.LastAt = "two"
	if change := turnsDiff(last, []proto.PaneTurns{next}, false); len(change.Panes) != 0 {
		t.Fatal("timestamp alone woke background subscription")
	}
	if change := turnsDiff(last, []proto.PaneTurns{next}, true); len(change.Panes) != 1 {
		t.Fatal("full mode ignored timestamp")
	}
	next.Path = "/b"
	change := turnsDiff(last, []proto.PaneTurns{next}, false)
	if len(change.Panes) != 1 || !reflect.DeepEqual(change.Gone, []string{"%3"}) {
		t.Fatalf("replacement=%+v", change)
	}
	change = turnsDiff(last, nil, false)
	if !reflect.DeepEqual(change.Gone, []string{"%3"}) {
		t.Fatalf("gone=%+v", change)
	}
}

func TestTurnsRetainedText(t *testing.T) {
	// Ensure the cache's reduced rows give the same wire summary as full rows.
	rows := turnsParse(t, turnsUser+turnsWork+turnsReply+turnsEnd)
	want := turnsSummarize(rows, false, false)
	for i := range rows {
		rows[i] = turnsRetain(rows[i])
	}
	got := turnsSummarize(rows, false, false)
	a, _ := json.Marshal(want)
	b, _ := json.Marshal(got)
	if string(a) != string(b) {
		t.Fatalf("retained=%s want=%s", b, a)
	}
}

func TestTurnsPairingAcrossTurnBoundary(t *testing.T) {
	rows := []proto.ChatRow{
		{Kind: "user", Text: "first"},
		{Kind: "toolUse", Tool: "Write", ToolID: "write", Summary: "a"},
		{Kind: "user", Text: "second"},
		{Kind: "notice", Notice: "apiError", Text: "API Error"},
		{Kind: "toolResult", ToolID: "write", Added: turnsInt(3), Removed: turnsInt(0)},
		{Kind: "notice", Notice: "turnEnd"},
	}
	got := turnsSummarize(rows, false, false)
	if len(got) != 2 || got[0].Files != 1 || got[0].Added != 3 || got[0].End != "done" || got[1].End != "error" {
		t.Fatalf("paired across boundary=%+v", got)
	}
}

func TestTurnsClaudeChangeFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/chat/claude-turn.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := turnsUser
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var record struct {
			Message struct {
				Content []struct {
					ToolID string `json:"tool_use_id"`
				} `json:"content"`
			} `json:"message"`
			Result struct {
				Type string `json:"type"`
				Path string `json:"filePath"`
			} `json:"toolUseResult"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		tool := "Edit"
		if record.Result.Type == "create" {
			tool = "Write"
		}
		call, err := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": record.Message.Content[0].ToolID, "name": tool, "input": map[string]any{"file_path": record.Result.Path}}}}})
		if err != nil {
			t.Fatal(err)
		}
		lines += string(call) + "\n" + line + "\n"
	}
	got := turnsSummarize(turnsParse(t, lines+turnsReply+turnsEnd), false, false)[0]
	// The sanitized real results contain nine successful changes to seven
	// distinct files; main.py and style.css each occur twice.
	if got.Files != 7 || got.Steps != 9 || got.Added != 68 || got.Removed != 3 {
		t.Fatalf("real changes=%+v", got)
	}
}

// TestTurnsAgyParked: a turn the swarm's board woke that ends on swarm_wait
// parked, it did not reply (ADR-0127). The record is a real coordinator's.
func TestTurnsAgyParked(t *testing.T) {
	data, err := os.ReadFile("testdata/agy/swarm-parked.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	parse := func(lines []string) []proto.ChatRow {
		var rows []proto.ChatRow
		for _, line := range lines {
			r, _, _ := (agyAgent{}).ChatRecord([]byte(line))
			rows = append(rows, r...)
		}
		return rows
	}
	fixture := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	got := turnsSummarize(parse(fixture), false, true)
	if len(got) != 2 || got[0].Origin != "user" || got[0].End != "done" || !strings.HasPrefix(got[0].Reply, "Started a read-only review swarm") ||
		got[1].Origin != "wake" || got[1].End != "parked" || got[1].Reply != "" || got[1].EndedAt == "" || got[1].Step != nil {
		t.Fatalf("parked=%+v", got)
	}
	// Still running until the agent is idle or the next post wakes it.
	if got := turnsSummarize(parse(fixture), false, false); got[1].End != "" {
		t.Fatalf("running=%+v", got[1])
	}
	woken := `{"step_index":28,"source":"SYSTEM","type":"SYSTEM_MESSAGE","status":"DONE","created_at":"2026-11-26T15:33:13Z","content":"<SYSTEM_MESSAGE>\n[Message] timestamp=2026-11-26T15:33:12Z sender=system priority=MESSAGE_PRIORITY_HIGH content=[swarm] new board message #8\n</SYSTEM_MESSAGE>"}`
	if got := turnsSummarize(parse(append(slices.Clone(fixture), woken)), false, false); len(got) != 3 || got[1].End != "parked" || got[2].Origin != "wake" || got[2].End != "" {
		t.Fatalf("woken again=%+v", got)
	}
	// A swarm_wait that failed did not park the turn.
	failed := strings.Replace(fixture[27], `"status":"DONE"`, `"status":"ERROR"`, 1)
	if got := turnsSummarize(parse(append(slices.Clone(fixture[:27]), failed)), false, true); got[1].End != "done" {
		t.Fatalf("failed wait=%+v", got[1])
	}
	// Only the calls the turn ends with count.
	rows := []proto.ChatRow{
		{Kind: "notice", Notice: "wake"},
		{Kind: "toolUse", Tool: "swarm_wait", ToolID: "s1"},
		{Kind: "toolResult", ToolID: "s1"},
		{Kind: "text", Text: "Done."},
	}
	if got := turnsSummarize(rows, false, true); got[0].End != "done" {
		t.Fatalf("words after the wait=%+v", got[0])
	}
}
