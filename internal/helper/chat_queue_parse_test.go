package helper

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// Lines as Claude Code 2.1.330 wrote them (S34), the session id shortened.
var claudeQueueLines = []string{
	`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-11-22T13:25:48.402Z","sessionId":"cb04","content":"SCRIPT ack w1"}`,
	`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-11-22T13:25:48.809Z","sessionId":"cb04","content":"SCRIPT ack w2\nsecond line"}`,
	`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-11-22T11:58:14.292Z","sessionId":"7f46","content":"<task-notification>\n<task-id>br0azujhm</task-id>\n<status>completed</status>\n</task-notification>"}`,
	`{"type":"queue-operation","operation":"enqueue","timestamp":"2026-11-22T11:41:49.119Z","sessionId":"7f46","content":"<event kind=\"repl-eval\" at=\"2026-11-22T11:41:49.119Z\" eval=\"1\">\n<result>x</result>\n</event>"}`,
}

func TestClaudeQueueFollowsOperations(t *testing.T) {
	var q claudeQueue
	for _, line := range claudeQueueLines {
		if !q.line([]byte(line), time.Time{}) {
			t.Fatalf("not a queue operation: %s", line)
		}
	}
	if got, want := q.user(), []string{"SCRIPT ack w1", "SCRIPT ack w2\nsecond line"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("user entries = %q, want %q", got, want)
	}
	flags := agentSteerState{SendNow: true, Withdraw: true}
	shown := q.chatQueue(flags)
	if len(shown.Items) != 2 || !shown.SendNow || !shown.Items[0].Withdrawable || shown.Items[0].When != proto.ChatRunningStep || !shown.Valid() {
		t.Fatalf("chat queue = %+v", shown)
	}
	// remove takes the same content, dequeue the oldest entry (the first user one here).
	q.line([]byte(`{"type":"queue-operation","operation":"remove","content":"SCRIPT ack w2\nsecond line","reason":"absorbed_mid_turn"}`), time.Time{})
	q.line([]byte(`{"type":"queue-operation","operation":"dequeue"}`), time.Time{})
	if got := q.user(); len(got) != 0 || len(q.entries) != 2 {
		t.Fatalf("after remove and dequeue: user %q, entries %d", got, len(q.entries))
	}
	q.line([]byte(`{"type":"queue-operation","operation":"popAll","content":"no such entry"}`), time.Time{})
	if len(q.entries) != 2 {
		t.Fatal("an unmatched popAll changed the queue")
	}
	if empty := q.chatQueue(flags); empty.Items == nil || len(empty.Items) != 0 || empty.SendNow {
		t.Fatalf("harness entries alone = %+v", empty)
	}
	for _, line := range []string{
		`{"type":"user","message":{"content":"queue-operation"}}`,
		`{"type":"queue-operation","operation":"enqueue","content":"side","isSidechain":true}`,
		`{"type":"queue-operation","operation":"later","content":"x"}`,
		`{"type":"queue-operation",`,
	} {
		if q.line([]byte(line), time.Time{}) {
			t.Errorf("took %s", line)
		}
	}
}

func TestClaudeQueueFromTail(t *testing.T) {
	data := []byte("partial line\n" + strings.Join(claudeQueueLines[:2], "\n") + "\n" + claudeQueueLines[2])
	if got := claudeQueueFromTail(data, false, time.Time{}).user(); !reflect.DeepEqual(got, []string{"SCRIPT ack w1", "SCRIPT ack w2\nsecond line"}) {
		t.Fatalf("from tail = %q", got)
	}
	if got := claudeQueueFromTail([]byte(claudeQueueLines[0]+"\n"), true, time.Time{}).user(); len(got) != 1 {
		t.Fatalf("from the start = %q", got)
	}
}

func TestClaudeQueueKeepsDequeueOrderAtLimit(t *testing.T) {
	var q claudeQueue
	for _, text := range []string{"first", "removed", "popped", "first retained"} {
		q.apply(claudeQueueEnqueue, text)
	}
	for range maxClaudeQueueEntries - 1 {
		q.apply(claudeQueueEnqueue, "other")
	}
	if len(q.entries) != maxClaudeQueueEntries || q.dropped != 3 || len(q.chatQueue(agentSteerState{}).Items) != proto.MaxChatQueueItems {
		t.Fatalf("bounds: %d entries, %d dropped", len(q.entries), q.dropped)
	}
	q.apply(claudeQueueDequeue, "")
	q.apply(claudeQueueRemove, "removed")
	q.apply(claudeQueuePopAll, "popped")
	if q.dropped != 0 || q.entries[0].text != "first retained" {
		t.Fatalf("dropped=%d, first=%q", q.dropped, q.entries[0].text)
	}
	q.apply(claudeQueueDequeue, "")
	if q.entries[0].text != "other" {
		t.Fatal("dequeue did not resume after the dropped entries")
	}
}

// The plain screen of Codex 0.170.0 with a steer and a follow-up queued (S34).
var codexQueueScreen = []string{
	"  >_ OpenAI Codex (v0.170.0)",
	"",
	"› SCRIPT long go",
	"",
	"• Working (2s • esc to interrupt) · 1 background terminal running · /ps to view · /stop to close",
	"",
	"• Messages to be submitted after next tool call (press esc to interrupt and send immediately)",
	"  ↳ SCRIPT ack steer-enter",
	"",
	"• Queued follow-up inputs",
	"  ↳ SCRIPT ack queued-tab",
	"    second line…",
	"    shift+← edit last queued message",
	"",
	"› Ask Codex to do anything",
	"",
	"  mock-model default · /home/u/proj",
}

func TestCodexQueueAndRunningRow(t *testing.T) {
	top := 14
	items, running, recognized := codexQueue(codexQueueScreen, top)
	want := []chatScreenQueueItem{
		{text: "SCRIPT ack steer-enter", when: proto.ChatRunningStep},
		{text: "SCRIPT ack queued-tab\nsecond line", when: proto.ChatRunningTurn, truncated: true},
	}
	if !recognized || !running || !reflect.DeepEqual(items, want) {
		t.Fatalf("queue = %+v, running %v", items, running)
	}
	shown := chatQueueFromCodex(items, []string{"SCRIPT ack queued-tab\nsecond line and the rest", "older"}, true)
	if len(shown.Items) != 2 || shown.Items[0].Withdrawable || !shown.Items[1].Withdrawable || shown.Items[1].Truncated ||
		shown.Items[1].Text != "SCRIPT ack queued-tab\nsecond line and the rest" || shown.SendNow || !shown.Valid() {
		t.Fatalf("chat queue = %+v", shown)
	}
	if steps := chatQueueFromCodex(items[:1], nil, false); !steps.SendNow {
		t.Fatal("steers alone can be sent now")
	}
	for _, row := range []string{
		"• Working (1m 05s • esc to interrupt)",
		"• Exploring the repository (1h 02m 03s • esc to interrupt)",
		"• Working (0s • esc to interrupt) · 1 background terminal running",
	} {
		screen := []string{row, "", "› Ask Codex to do anything"}
		if _, running, recognized := codexQueue(screen, 2); !running || !recognized {
			t.Errorf("not running: %q", row)
		}
	}
	for _, tc := range []struct {
		rows       []string
		running    bool
		recognized bool
	}{
		{[]string{"• Ack.", "  Worked for 6s • 12:17", "› Ask Codex to do anything"}, false, true},
		{[]string{"• Working (1h 2s • esc to interrupt)", "", "› Ask Codex to do anything"}, false, true},
		{[]string{"• Working (1h 112m 2s • esc to interrupt)", "", "› Ask Codex to do anything"}, false, true},
		{[]string{"• Working (1m 123s • esc to interrupt)", "", "› Ask Codex to do anything"}, false, true},
		{[]string{"• Working (2s • esc to interrupt)", "• Ran sleep 6", "› Ask Codex to do anything"}, true, false},
		{[]string{"• Working (2s • esc to interrupt)", "  ↳ an item under no header", "› Ask Codex to do anything"}, true, false},
		// What /compact shows for its first moments (0.172.0, S44 level 3).
		{[]string{"• Compacting context (0s • esc to interrupt)", "  └ Making room to continue.", "› Ask Codex to do anything"}, true, true},
		{[]string{"• Working (2s • esc to interrupt)", "  └ Booting the MCP servers: a long", "    list that wraps", "› Ask Codex to do anything"}, true, true},
		{[]string{"• Working (2s • esc to interrupt)", "", "  └ not under the status row", "› Ask Codex to do anything"}, true, false},
		{[]string{"• Working (2s • esc to interrupt)", "    indented without a detail", "› Ask Codex to do anything"}, true, false},
	} {
		if items, running, recognized := codexQueue(tc.rows, len(tc.rows)-1); len(items) != 0 || running != tc.running || recognized != tc.recognized {
			t.Errorf("%q: items %+v running %v recognized %v", tc.rows, items, running, recognized)
		}
	}
}

func TestCodexComposer(t *testing.T) {
	const cols = 120
	empty := []string{"", "\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m"}
	if top, _, isEmpty, ok := codexComposer(empty, cols, 2, 1); !ok || !isEmpty || top != 1 {
		t.Fatalf("empty composer: top %d empty %v ok %v", top, isEmpty, ok)
	}
	text := []string{"• Working (2s • esc to interrupt)", "", "\x1b[1m›\x1b[0m first line", "  second line"}
	top, got, isEmpty, ok := codexComposer(text, cols, 13, 3)
	if !ok || isEmpty || top != 2 || got != "first line\nsecond line" {
		t.Fatalf("text composer: top %d %q empty %v ok %v", top, got, isEmpty, ok)
	}
	for name, rows := range map[string][]string{
		"not bold":         {"› first line"},
		"notes field":      {"  › hello s34", "  tab or esc to clear notes | enter to submit answer"},
		"approval options": {"\x1b[1m›\x1b[0m 1. Yes, proceed (y)", "  2. No (esc)", "Press enter to confirm or esc to cancel"},
	} {
		cursorY := 0
		if name == "approval options" {
			cursorY = 2
		}
		if _, _, _, ok := codexComposer(rows, cols, 4, cursorY); ok {
			t.Errorf("%s: recognized a composer", name)
		}
	}
}

func TestChatComposerHolds(t *testing.T) {
	for _, tc := range []struct {
		kind, composer, text string
		want                 bool
	}{
		{proto.AgentCodex, "first line\nsecond line", "first line\nsecond   line", true},
		{proto.AgentClaude, "[Image #1] look at this", "look at this", true},
		{proto.AgentClaude, "[Pasted text #2 +40 lines]", strings.Repeat("x\n", 40), true},
		{proto.AgentCodex, "[Pasted Content 1520 chars]", strings.Repeat("y", 1520), true},
		{proto.AgentCodex, "[Pasted text #2 +40 lines]", "z", false},
		{proto.AgentClaude, "hello", "hello s34", false},
		{proto.AgentClaude, "", "x", false},
	} {
		if got := chatComposerHolds(lookupAdapter(tc.kind).(chatSteerComposer), tc.composer, tc.text); got != tc.want {
			t.Errorf("chatComposerHolds(%s, %q, %q) = %v", tc.kind, tc.composer, tc.text, got)
		}
	}
}

func TestClaudeComposerContent(t *testing.T) {
	rule := strings.Repeat("─", 60)
	for _, tc := range []struct{ name, row, want string }{
		{"dim placeholder", claudeComposerMarker + "\x1b[2mPress up to edit queued messages\x1b[0m", ""},
		{"queued placeholder on Claude 2.1.330", "\x1b[38;5;246m❯ \x1b[7m\x1b[39mP\x1b[0;2mress up to edit queued messages\x1b[0m", ""},
		{"inverse placeholder in NBSP composer", claudeComposerMarker + "\x1b[7mP\x1b[0;2mress up to edit queued messages\x1b[0m", ""},
		{"cursor at end", claudeComposerMarker + "hello\x1b[7m \x1b[0m", "hello"},
		{"cursor within text", claudeComposerMarker + "he\x1b[7ml\x1b[0mlo", "hello"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []string{"", rule, tc.row, rule}
			if got, ok := claudeComposerContent(rows, 60, 2); !ok || got != tc.want {
				t.Fatalf("composer = %q, %v, want %q", got, ok, tc.want)
			}
			if got := (claudeAgent{}).ChatDraft(rows, 60, 2); got != (tc.want != "") {
				t.Fatalf("legacy draft check = %t", got)
			}
		})
	}
	rows := []string{"", rule, claudeComposerMarker + "hello", "  world", rule}
	if got, ok := claudeComposerContent(rows, 60, 3); !ok || got != "hello\nworld" {
		t.Fatalf("box = %q, %v", got, ok)
	}
}

func TestChatSentEntries(t *testing.T) {
	var data []byte
	for i := range maxChatSentEntries + 2 {
		data = appendChatSent(data, strings.Repeat("a", i+1), int64(i))
	}
	got := decodeChatSent(data)
	if len(got) != maxChatSentEntries || got[0] != strings.Repeat("a", 3) || got[len(got)-1] != strings.Repeat("a", maxChatSentEntries+2) {
		t.Fatalf("kept %d entries, first %q", len(got), got[0])
	}
	big := strings.Repeat("b", maxChatSentBytes/2)
	data = appendChatSent(appendChatSent(appendChatSent(nil, big, 1), big, 2), "c", 3)
	if got := decodeChatSent(data); len(data) > maxChatSentBytes || len(got) != 2 || got[1] != "c" {
		t.Fatalf("size bound: %d bytes, %d entries", len(data), len(got))
	}
	if decodeChatSent([]byte("not json")) != nil {
		t.Fatal("decoded garbage")
	}
}

func TestChatFullTextRejectsAmbiguousPrefix(t *testing.T) {
	if full, ok := chatFullText("Fix docs", true, []string{"Fix docs for A", "Fix docs for B"}); ok || full != "" {
		t.Fatalf("ambiguous prefix returned %q", full)
	}
	if full, ok := chatFullText("Fix docs", true, []string{"Fix docs for A", "Fix docs\nfor A"}); !ok || full != "Fix docs\nfor A" {
		t.Fatalf("latest equivalent match = %q", full)
	}
}
