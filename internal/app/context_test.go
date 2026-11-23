package app

import (
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestChatContextMatchesRecordAndRename(t *testing.T) {
	h := chatApp(t)
	threshold := 367000
	report := chana.Context{Session: proto.SessionInfo{Name: "one"}, Params: proto.AgentContextParams{Agent: proto.ContextAgent{Kind: proto.AgentClaude, SessionID: strings.TrimSuffix(path.Base(chatRecord), ".jsonl")}, Context: proto.AgentContext{Window: 1000000, CompactWindow: 400000, AutoCompact: true, Threshold: &threshold}}}
	h.a.applyContext(report)
	if len(h.a.chats) != 0 || len(h.a.statuses) != 0 || len(h.a.m.Chats) != 0 {
		t.Fatal("context offered a chat or changed status")
	}
	h.a.applyStatus(chatHook("one", proto.StateIdle, chatRecord))
	h.p.drain()
	pane := h.a.m.Chats["one"]
	want := view.ChatCompaction{Known: true, Window: 1000000, CompactWindow: 400000, AutoCompact: true, Threshold: threshold}
	if !reflect.DeepEqual(pane.Compaction, want) {
		t.Fatal(pane.Compaction)
	}
	// A mismatched report clears the old record immediately; it is not carried
	// across /clear by process identity like model settings.
	report.Params.Agent.SessionID = "next"
	h.a.applyContext(report)
	if !reflect.DeepEqual(pane.Compaction, view.ChatCompaction{}) {
		t.Fatal("unmatched context retained")
	}
	h.a.chatNote("one", proto.AgentClaude, "/other/config/next.jsonl", agentProcess{}, true, "")
	if !reflect.DeepEqual(pane.Compaction, want) {
		t.Fatal("record switch did not recheck")
	}
	h.a.renameView("one", "renamed")
	if _, ok := h.a.liveContexts["one"]; ok {
		t.Fatal("old context key retained")
	}
	if h.a.liveContexts["renamed"].Agent.SessionID != "next" || !reflect.DeepEqual(h.a.m.Chats["renamed"].Compaction, want) {
		t.Fatal("rename lost context")
	}
	// A rebuilt Chat and an alternate config directory use the same basename.
	h.a.chatDrop("renamed")
	h.a.chatNote("renamed", proto.AgentClaude, "/linked/config/next.jsonl", agentProcess{}, false, "")
	if !reflect.DeepEqual(h.a.m.Chats["renamed"].Compaction, want) {
		t.Fatal("rebuilt chat lost context")
	}
	h.a.chatNote("renamed", proto.AgentCodex, codexChatRecord, agentProcess{}, false, "")
	if !reflect.DeepEqual(h.a.m.Chats["renamed"].Compaction, view.ChatCompaction{}) {
		t.Fatal("Claude context used by Codex")
	}
}

func TestChatContextCopiesCategories(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateIdle, chatRecord))
	categories := []proto.ContextCategory{{Name: "System prompt", Tokens: 20, Kind: proto.ContextCategoryUsed}, {Name: "Free space", Tokens: 80, Kind: proto.ContextCategoryFree}}
	p := proto.AgentContextParams{
		Agent:   proto.ContextAgent{Kind: proto.AgentClaude, SessionID: strings.TrimSuffix(path.Base(chatRecord), ".jsonl")},
		Context: proto.AgentContext{Window: 100, CompactWindow: 90, Categories: categories},
	}
	h.a.applyContext(chana.Context{Session: proto.SessionInfo{Name: "one"}, Params: p})
	got := h.a.m.Chats["one"].Compaction.Categories
	if !reflect.DeepEqual(got, categories) {
		t.Fatalf("got %+v, want %+v", got, categories)
	}
	categories[0].Tokens++
	if got[0].Tokens != 20 {
		t.Fatal("view categories share storage with the report")
	}
}

func TestChatContextAutoCompactOffAndSessionGone(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateIdle, chatRecord))
	h.p.drain()
	p := proto.AgentContextParams{Agent: proto.ContextAgent{Kind: proto.AgentClaude, SessionID: strings.TrimSuffix(path.Base(chatRecord), ".jsonl")}, Context: proto.AgentContext{Window: 100, CompactWindow: 90}}
	h.a.applyContext(chana.Context{Session: proto.SessionInfo{Name: "one"}, Params: p})
	pane := h.a.m.Chats["one"]
	if !pane.Compaction.Known || pane.Compaction.AutoCompact || pane.Compaction.Threshold != 0 {
		t.Fatal(pane.Compaction)
	}
	// Disappearing from tmux removes the per-session report, just like liveModels.
	h.a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Name: "one"}}}
	h.a.noteVanished(proto.TmuxSnapshot{}, map[string]string{"one": ""})
	if _, ok := h.a.liveContexts["one"]; ok {
		t.Fatal("vanished context retained")
	}
}
