package app

import (
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// clearTimers are the second looks on their way after a clearing key.
func (h *chatHarness) clearTimers() []*fakeTimer {
	var out []*fakeTimer
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatClearAfter {
			out = append(out, timer)
		}
	}
	return out
}

// commandOverDraft has the user pick a model with the server finding a
// draft in the agent's box the first drafts times it looks, and follows the send till
// it is kept back or pasted with its Enter on the way.
func (h *chatHarness) commandOverDraft(t *testing.T, pane *view.ChatPane, text string, drafts int32) {
	t.Helper()
	var asked atomic.Int32
	h.f.mu.Lock()
	h.f.ready = func(proto.ChatReadyParams) (proto.ChatReadyResult, error) {
		if asked.Add(1) <= drafts {
			return proto.ChatReadyResult{Reason: proto.ChatReadyDraft}, nil
		}
		return proto.ChatReadyResult{Ready: true}, nil
	}
	h.f.mu.Unlock()
	enters := len(h.enterTimers())
	pane.Draft = text
	h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Commands: &[]string{"/model sonnet"}})
	for {
		until(t, h.p.drain, func() bool {
			return !h.a.chats["one"].send.busy || len(h.enterTimers()) > enters || len(h.clearTimers()) > 0
		})
		clears := h.clearTimers()
		if len(clears) == 0 {
			break
		}
		if len(clears) != 1 || !pane.Sending {
			t.Fatalf("%d looks after a clearing key, sending %v", len(clears), pane.Sending)
		}
		clears[0].stopped = true
		clears[0].fn()
	}
	h.a.AfterFrame()
}

// TestChatCommandClearsWhatClaudeLeftInItsBox: Claude puts a prompt back in its input box
// when its turn is interrupted before it wrote anything, and what the Chat sends next
// would be appended to it. The Chat's send replaces it: one clearing key, another look
// by the server, then the paste (protocol §6.15).
func TestChatCommandClearsWhatClaudeLeftInItsBox(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.commandOverDraft(t, pane, "the other file", 1)
	if got := h.f.readyChecks(); len(got) != 2 {
		t.Fatalf("%d checks", len(got))
	}
	want := "\x03" + bracketed("/model sonnet")
	until(t, h.p.drain, func() bool { return len(ct.input()) >= len(want) })
	if ct.input() != want || pane.Draft != "the other file" {
		t.Fatalf("input %q, draft %q", ct.input(), pane.Draft)
	}
	h.enter(t)
	until(t, h.p.drain, func() bool { return ct.input() == want+"\r" })
}

// TestChatCommandClearsOnlyOnce: a second Ctrl+C within a second of the first exits Claude
// (S18). A draft that the key did not clear keeps the send back, and no send presses it
// again in that terminal till the time is well over.
func TestChatCommandClearsOnlyOnce(t *testing.T) {
	h, pane, ct := chatSending(t)
	now := time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	h.commandOverDraft(t, pane, "hello", 2)
	if pane.Send != view.ChatSendComposer || pane.Draft != "hello" || ct.input() != "\x03" {
		t.Fatalf("draft stayed: send %v, draft %q, input %q", pane.Send, pane.Draft, ct.input())
	}
	// Again at once, and again just short of the time: kept back with no key.
	for _, later := range []time.Duration{0, chatClearEvery - time.Millisecond} {
		now = now.Add(later)
		h.commandOverDraft(t, pane, "hello", 1)
		if pane.Send != view.ChatSendComposer || pane.Draft != "hello" || ct.input() != "\x03" {
			t.Fatalf("%v later: send %v, draft %q, input %q", later, pane.Send, pane.Draft, ct.input())
		}
	}
	now = now.Add(time.Millisecond)
	h.commandOverDraft(t, pane, "hello", 1)
	want := "\x03\x03" + bracketed("/model sonnet")
	until(t, h.p.drain, func() bool { return len(ct.input()) >= len(want) })
	if ct.input() != want {
		t.Fatalf("input %q", ct.input())
	}
}

// TestChatCommandDoesNotClearAtAPrompt: the clearing key is for the agent's input box. A
// prompt that word came of while the server looked takes no key from the Chat.
func TestChatCommandDoesNotClearAtAPrompt(t *testing.T) {
	h, pane, ct := chatSending(t)
	release := h.holdReady()
	h.f.mu.Lock()
	hold := h.f.ready
	h.f.ready = func(p proto.ChatReadyParams) (proto.ChatReadyResult, error) {
		hold(p)
		return proto.ChatReadyResult{Reason: proto.ChatReadyDraft}, nil
	}
	h.f.mu.Unlock()
	pane.Draft = "hello"
	h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Commands: &[]string{"/model sonnet"}})
	until(t, h.p.drain, func() bool { return len(h.f.readyChecks()) == 1 })
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	release()
	until(t, h.p.drain, func() bool { return !h.a.chats["one"].send.busy })
	h.a.AfterFrame()
	if ct.input() != "" || len(h.clearTimers()) != 0 || pane.Draft != "hello" {
		t.Fatalf("input %q, %d looks, draft %q", ct.input(), len(h.clearTimers()), pane.Draft)
	}
}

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
	if pane.Send != view.ChatSendComposer || ct.input() != "" || len(h.clearTimers()) != 0 {
		t.Fatalf("send %v, input %q", pane.Send, ct.input())
	}
}
