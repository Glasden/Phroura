package app

import (
	"testing"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// TestCodexChatDraftKeepsTheSendBack: an agent with no clearing key takes none.
func TestCodexChatDraftKeepsTheSendBack(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	h.a.setup = &setupConnection{c: h.c, home: "/home/u", report: &proto.SetupReport{Targets: []proto.SetupTarget{
		{Agent: proto.AgentCodex, Kind: proto.SetupHooks, Path: "/home/u/.codex/hooks.json", Status: proto.SetupOK}}}}
	h.a.chatRestore(map[string]localstate.ChatRef{"one": {Agent: proto.AgentCodex, Path: codexChatRecord}}, []string{"one"})
	pane := h.a.m.Chats["one"]
	h.a.AfterFrame()
	h.p.drain()
	h.f.answerSend(proto.ChatSendResult{Reason: proto.ChatReadyDraft}, nil)
	h.sendViaServe(t, pane, "hello", false)
	if pane.Send != view.ChatSendComposer || ct.input() != "" {
		t.Fatalf("send %v, input %q", pane.Send, ct.input())
	}
}
