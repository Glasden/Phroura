package app

import (
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// switchTimers are the ends of a switch's wait on their timers.
func (h *chatHarness) switchTimers() []*fakeTimer {
	var out []*fakeTimer
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatSwitchWait {
			out = append(out, timer)
		}
	}
	return out
}

// command has the picker of "one"'s Chat send command, and lets its Enter go.
func (h *chatHarness) command(t *testing.T, command string) {
	t.Helper()
	n := len(h.f.readyChecks())
	h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Name: command})
	until(t, h.p.drain, func() bool { return len(h.f.readyChecks()) > n && len(h.enterTimers()) == 1 })
	h.enter(t)
}

// subID is the subscription of "one"'s Chat.
func (h *chatHarness) subID() string { return h.f.subscribes()[len(h.f.subscribes())-1].SubscriptionID }

// commandRows are what Claude writes as a command of the picker completes: the user's
// line, and the command's output.
func commandRows(at int64, command, output string) []proto.ChatRow {
	return []proto.ChatRow{{Offset: at, Kind: proto.ChatKindUser, Text: command},
		{Offset: at + 50, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCommand, Text: output}}
}

// TestChatCommandWaitsForItsResult: the picker's command goes as a send does, leaving the
// box as the user wrote it, and sending waits, the screen read, till the record shows the
// command (ADR-0024).
func TestChatCommandWaitsForItsResult(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.f.answerPrompt(chatPromptNone(30))
	pane.Draft = "half a thought"
	h.command(t, "/model opus")
	until(t, h.p.drain, func() bool { return ct.input() == "\x1b[200~/model opus\x1b[201~\r" })
	h.a.AfterFrame()
	if pane.Draft != "half a thought" || pane.Send != view.ChatSendSwitching {
		t.Fatalf("draft %q, send %v", pane.Draft, pane.Send)
	}
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 1 })

	// A send now could land in the agent's confirmation: it stays in the box.
	n := len(h.f.readyChecks())
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "half a thought"})
	h.p.drain()
	if len(h.f.readyChecks()) != n {
		t.Fatal("a send went while the switch waited")
	}

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Start: 300, End: 500,
		Rows: commandRows(300, "/model opus", "Set model to Opus 5.5"), Model: &proto.ChatModel{Name: "Opus 5.5"}})
	until(t, h.p.drain, func() bool { return pane.AgentModel.Name == "Opus 5.5" })
	h.a.AfterFrame()
	if pane.Send != view.ChatSendReady || len(h.promptTimers()) != 0 || len(h.switchTimers()) != 0 {
		t.Fatalf("send %v, %d reads, %d waits", pane.Send, len(h.promptTimers()), len(h.switchTimers()))
	}
}

// TestChatCommandShowsTheConfirmation: the agent's confirmation, which no hook tells of,
// shows in the Chat as the screen finds it, and the Chat waits for the user however long
// they take; Esc on it is a result too.
func TestChatCommandShowsTheConfirmation(t *testing.T) {
	h, pane, ct := chatSending(t)
	ct.term.Resize(120, 40)
	h.f.answerPrompt(chatPromptAt(31, 37))
	h.command(t, "/effort low")
	until(t, h.p.drain, func() bool { return pane.Prompt.Open })
	if pane.Prompt.First != 31 || pane.Prompt.Last != 37 {
		t.Fatalf("prompt %+v", pane.Prompt)
	}
	timers := h.switchTimers()
	if len(timers) != 1 {
		t.Fatalf("%d waits", len(timers))
	}
	timers[0].stopped = true
	timers[0].fn()
	h.a.AfterFrame()
	if pane.Send != view.ChatSendSwitching || len(h.switchTimers()) != 1 {
		t.Fatalf("gave up on a confirmation that shows: send %v", pane.Send)
	}

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Start: 300, End: 500,
		Rows: commandRows(300, "/effort low", "Kept effort level as high")})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 4 })
	h.a.AfterFrame()
	if pane.Send != view.ChatSendReady || pane.Prompt.Open {
		t.Fatalf("send %v, prompt %+v", pane.Send, pane.Prompt)
	}
}

// TestChatCommandGivesUp: with no result and no prompt on the screen for a while, the
// Chat stops waiting and says so, and sending goes again. No prompt shows that the
// adapter didn't find, nor all of a screen of another size: only a hook says one is
// there. The same command earlier in the record is not its result.
func TestChatCommandGivesUp(t *testing.T) {
	h, pane, _ := chatSending(t)
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	h.f.answerPrompt(chatPromptNone(30))
	h.command(t, "/model opus")
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 1 && len(h.promptTimers()) == 1 })
	h.a.now = func() time.Time { return now.Add(3 * time.Second) }
	h.nextRead(t)
	if pane.Prompt.Open {
		t.Fatalf("prompt %+v with no hook", pane.Prompt)
	}

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Reset: true, File: "1:2", Start: 0, End: 300,
		Rows: commandRows(100, "/model opus", "Set model to Opus 5.5")})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 2 && pane.Items()[0].Text == "/model opus" })
	h.a.AfterFrame()
	if pane.Send != view.ChatSendSwitching {
		t.Fatalf("an earlier command ended the wait: send %v", pane.Send)
	}

	timers := h.switchTimers()
	if len(timers) != 1 {
		t.Fatalf("%d waits", len(timers))
	}
	timers[0].stopped = true
	timers[0].fn()
	h.a.AfterFrame()
	if pane.Send != view.ChatSendSwitchLost || len(h.promptTimers()) != 0 {
		t.Fatalf("send %v, %d reads", pane.Send, len(h.promptTimers()))
	}
	h.send(t, pane, "go on")
	if len(h.enterTimers()) != 1 {
		t.Fatal("sending didn't go again")
	}
}

// TestChatCommandOnlyThePickers: only the picker's own commands go, to an agent that has
// it, never text from elsewhere.
func TestChatCommandOnlyThePickers(t *testing.T) {
	h, _, ct := chatSending(t)
	for _, command := range []string{"/model claude-opus-4-1", "/effort ultracode", "hello", "/model opus\r/clear", ""} {
		h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Name: command})
	}
	h.p.drain()
	if len(h.f.readyChecks()) != 0 || ct.input() != "" {
		t.Fatalf("%d checks, input %q", len(h.f.readyChecks()), ct.input())
	}
}

// TestChatModelMerges: a reset says all the record does of the model, other events only
// what they carry (protocol §6.13), and another record knows nothing of this one's.
func TestChatModelMerges(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	if pane.AgentModel != (view.ChatModelState{}) {
		t.Fatalf("model %+v before any", pane.AgentModel)
	}
	on, off := true, false
	id := h.subID()
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 100, End: 300,
		Model: &proto.ChatModel{ID: "claude-opus-5-5", Effort: "high"}})
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 300, End: 400, Model: &proto.ChatModel{Name: "Opus 5.5", Ultracode: &on}})
	want := view.ChatModelState{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: "high", Ultracode: true}
	until(t, h.p.drain, func() bool { return pane.AgentModel == want })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 400, End: 500, Model: &proto.ChatModel{Ultracode: &off}})
	want.Ultracode = false
	until(t, h.p.drain, func() bool { return pane.AgentModel == want })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 100, End: 600})
	until(t, h.p.drain, func() bool { return pane.AgentModel == view.ChatModelState{} })

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 600, End: 700, Model: &proto.ChatModel{ID: "claude-sonnet-5-5"}})
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID == "claude-sonnet-5-5" })
	h.a.chatNote("one", proto.AgentClaude, "/home/u/.claude/projects/-home-u-proj/other.jsonl")
	if pane.AgentModel != (view.ChatModelState{}) {
		t.Fatalf("model %+v of another record", pane.AgentModel)
	}
}
