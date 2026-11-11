package helper

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func contextUsageLine(used int) string {
	b, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"usage": map[string]any{"input_tokens": used}}})
	return string(b) + "\n"
}

const contextCompactedLine = `{"type":"system","subtype":"compact_boundary"}` + "\n"

func TestChatResetContextScanRange(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		known         bool
		used          int
	}{
		{"empty", "", false, 0},
		{"usage only", contextUsageLine(10), true, 10},
		{"latest usage", contextUsageLine(10) + contextUsageLine(20), true, 20},
		{"outside range", contextUsageLine(10) + chatUserLine("last"), false, 0},
		{"after compaction", contextUsageLine(10) + contextCompactedLine, false, 0},
		{"first after compaction", contextUsageLine(10) + contextCompactedLine + contextUsageLine(0), true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := chatTestFile(t, tc.content)
			p := newServePeer(t, testMethodEnv(t))
			p.hello(t)
			event := chatSubscribeTest(t, p, name, 1)
			if !event.Reset || (event.Context != nil) != tc.known || event.Context != nil && event.Context.Used != tc.used {
				t.Fatalf("reset context=%+v", event.Context)
			}
		})
	}
}

func TestChatSubscriptionContextCompactionAndResume(t *testing.T) {
	name := chatTestFile(t, contextUsageLine(10))
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	first := chatSubscribeTest(t, p, name, 20)
	if first.Context == nil || first.Context.Used != 10 {
		t.Fatal("reset lost usage")
	}
	previous := first.End
	check := func(known bool, used, rows int) proto.ChatRowsParams {
		t.Helper()
		event := chatEvent(t, p)
		if event.Reset || event.Start != previous || event.End <= event.Start || len(event.Rows) != rows || (event.Context != nil) != known || event.Context != nil && event.Context.Used != used {
			t.Fatalf("unexpected context event: %+v", event)
		}
		previous = event.End
		return event
	}
	chatAppend(t, name, contextUsageLine(10))
	chatNoEvent(t, p)
	chatAppend(t, name, chatUserLine("same usage"))
	check(false, 0, 1)
	chatAppend(t, name, contextUsageLine(20))
	check(true, 20, 0)
	chatAppend(t, name, contextCompactedLine)
	check(false, 0, 1)
	// Equal to the last emitted pre-compaction value still must be sent.
	chatAppend(t, name, contextUsageLine(20))
	check(true, 20, 0)
	// Both fall in one event; the notice clears first, then the event restores usage.
	chatAppend(t, name, contextCompactedLine+contextUsageLine(20))
	check(true, 20, 1)
	if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: "claude", Path: name, After: &previous, File: first.File}, nil); err != nil {
		t.Fatal(err)
	}
	chatAppend(t, name, contextUsageLine(20))
	check(true, 20, 0)
	var history map[string]json.RawMessage
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: previous}, &history); err != nil {
		t.Fatal(err)
	}
	if history["context"] != nil {
		t.Fatal("history carried context")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	ended := chatEvent(t, p)
	if !ended.Ended || ended.Context != nil {
		t.Fatal("ended carried context")
	}
}

func TestChatPendingRecordContext(t *testing.T) {
	name := chatTestFile(t, "")
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	previous := chatSubscribeTest(t, p, name, 1).End
	large := strings.Repeat("x", chatBatchTargetBytes)
	line := func(used int) string {
		b, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"usage": map[string]any{"input_tokens": used}, "content": []any{map[string]any{"type": "text", "text": large}}}})
		return string(b) + "\n"
	}
	chatAppend(t, name, line(10)+line(20)+line(20))
	for _, want := range []*proto.ChatContext{{Used: 10}, {Used: 20}, nil} {
		event := chatEvent(t, p)
		if event.Start != previous || len(event.Rows) != 1 || (event.Context == nil) != (want == nil) || want != nil && *event.Context != *want {
			t.Fatal("context assigned to wrong batch")
		}
		previous = event.End
	}
}
