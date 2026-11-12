package helper

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// chatSubagentRecord is the one record of a subagent's that matches pattern beside
// the fixture's conversation.
func chatSubagentRecord(t *testing.T, record, pattern string) string {
	t.Helper()
	found, err := filepath.Glob(path.Join(strings.TrimSuffix(record, ".jsonl"), pattern))
	if err != nil || len(found) == 0 {
		t.Fatalf("no %s beside the record (%v)", pattern, err)
	}
	return found[0]
}

func chatRowTexts(rows []proto.ChatRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Kind+":"+r.Text)
	}
	return out
}

// TestChatSubagentRecord: a subscription to the record of one of Claude's own
// subagents gives its rows, which are all sidechain and which the conversation's
// reader passes over, and nothing of what is the conversation's: no agents, no
// model, no usage (§6.13, ADR-0044).
func TestChatSubagentRecord(t *testing.T) {
	env, record := chatAgentsFixture(t, "done", true)
	sub := chatSubagentRecord(t, record, "subagents/agent-*.jsonl")
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	if spec.SubagentTranscript(sub) != record {
		t.Fatalf("%q is not a subagent's record of the fixture's", sub)
	}
	p := newServePeer(t, env)
	p.hello(t)
	first := chatSubscribeTest(t, p, sub, 100)
	if !first.Reset || first.File == "" || len(first.Rows) == 0 {
		t.Fatalf("reset=%+v", first)
	}
	if first.Agents != nil || first.Model != nil || first.Context != nil {
		t.Fatalf("a subagent's record told of the conversation: %+v", first)
	}
	kinds := map[string]int{}
	for _, r := range first.Rows {
		kinds[r.Kind]++
	}
	if first.Rows[0].Kind != proto.ChatKindUser || kinds[proto.ChatKindText] == 0 || kinds[proto.ChatKindToolUse] == 0 || kinds[proto.ChatKindToolUse] != kinds[proto.ChatKindToolResult] {
		t.Fatalf("rows %q", chatRowTexts(first.Rows))
	}
	// The same lines are nothing to the conversation's reader, and the
	// conversation's nothing to this one.
	data, err := os.ReadFile(sub)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if rows := (claudeAgent{}).ChatRows([]byte(line)); len(rows) != 0 {
			t.Fatalf("the conversation's reader took a subagent's line: %q", chatRowTexts(rows))
		}
	}
	main, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(main)), "\n") {
		if rows, _, _ := (claudeSubagentChat{}).ChatRecord([]byte(line)); len(rows) != 0 {
			t.Fatalf("the subagent's reader took the conversation's line: %q", chatRowTexts(rows))
		}
	}

	// It follows the record as the conversation's does, and still tells no agents.
	chatAppend(t, sub, `{"type":"assistant","isSidechain":true,"agentId":"a88e9e908d2e49469","message":{"role":"assistant","content":[{"type":"text","text":"one more"}]}}`+"\n")
	next := chatEvent(t, p)
	if next.Reset || len(next.Rows) != 1 || next.Rows[0].Text != "one more" || next.Agents != nil {
		t.Fatalf("appended=%+v", next)
	}
	chatAgentsNoEvent(t, p, 1300*time.Millisecond)

	// A turn's changes are worked out from a conversation's record only.
	requireCode(t, p.call(proto.MethodChatTurnChanges, proto.ChatTurnChangesParams{Agent: proto.AgentClaude, Record: sub, File: first.File,
		Files: []proto.ChatTurnFileSpec{{Path: "/home/u/proj/a.txt", Changes: []proto.ChatTurnChange{{Offset: 0, ToolID: "t"}}}}}, nil), proto.CodeNotFound)
}

// TestChatSubagentPaths: only the two layouts, by their fixed names; and agents
// that keep no such records take none.
func TestChatSubagentPaths(t *testing.T) {
	env, record := chatAgentsFixture(t, "wf-done", true)
	base := strings.TrimSuffix(record, ".jsonl")
	p := newServePeer(t, env)
	p.hello(t)
	for _, name := range []string{
		base + "/subagents/workflows/wf_6f1cbf5f-b83/journal.jsonl",
		base + "/subagents/workflows/wf_6f1cbf5f-b83/agent-a238c3e5e660b20d7.meta.json",
		base + "/workflows/wf_6f1cbf5f-b83.json",
		base + "/subagents/workflows/wf_6f1cbf5f-b83/../wf_6f1cbf5f-b83/agent-a238c3e5e660b20d7.jsonl",
	} {
		err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_bad", Agent: proto.AgentClaude, Path: name}, nil)
		if e, ok := proto.AsError(err); !ok || e.Code != proto.CodeNotFound && e.Code != proto.CodeInvalidParams {
			t.Fatalf("%s: %v", strings.TrimPrefix(name, base), err)
		}
	}
	sub := base + "/subagents/workflows/wf_6f1cbf5f-b83/agent-a238c3e5e660b20d7.jsonl"
	requireCode(t, p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_codex", Agent: proto.AgentCodex, Path: sub}, nil), proto.CodeNotFound)
	// A symlink in its place is not followed.
	if err := os.Rename(sub, sub+".target"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sub+".target", sub); err != nil {
		t.Fatal(err)
	}
	requireCode(t, p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_link", Agent: proto.AgentClaude, Path: sub}, nil), proto.CodeNotFound)
}

// TestChatSubagentWorkflowFraming: the two messages a workflow's harness opens its
// agents' records with don't show as they are: the relayed request goes, and the
// task is its text alone.
func TestChatSubagentWorkflowFraming(t *testing.T) {
	env, record := chatAgentsFixture(t, "wf-done", true)
	sub := chatSubagentRecord(t, record, "subagents/workflows/*/agent-a238c3e5e660b20d7.jsonl")
	p := newServePeer(t, env)
	p.hello(t)
	first := chatSubscribeTest(t, p, sub, 100)
	got := chatRowTexts(first.Rows)
	if len(got) != 2 || got[0] != "user:SCRIPT wf_a please" || got[1] != "text:a answer" {
		t.Fatalf("rows %q", got)
	}

	user := func(text string) proto.ChatRow { return proto.ChatRow{Kind: proto.ChatKindUser, Text: text} }
	for _, tc := range []struct{ in, want string }{
		{claudeHarnessRequest + " framing:\n  the user's words", ""},
		{claudeHarnessTask + " framing:\n  first\n    indented\n\n  last", "first\n  indented\n\nlast"},
		{claudeHarnessTask + " framing with no task", ""},
		{claudeHarnessTask + " framing:\n  \n", ""},
		{"  " + claudeHarnessTask + " not at the start", "  " + claudeHarnessTask + " not at the start"},
		{"an ordinary task", "an ordinary task"},
	} {
		rows := claudeHarnessRows([]proto.ChatRow{user(tc.in), {Kind: proto.ChatKindText, Text: claudeHarnessRequest}})
		text := ""
		if len(rows) == 2 {
			text = rows[0].Text
		}
		if text != tc.want || rows[len(rows)-1].Text != claudeHarnessRequest {
			t.Errorf("%q: %q, want %q", tc.in, chatRowTexts(rows), tc.want)
		}
	}
}
