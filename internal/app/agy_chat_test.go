package app

import (
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func agySelfWithWaiting(state, waiting string) proto.PaneAgent {
	ag := agySelf(4712, state, agyRecord)
	ag.Waiting = waiting
	return ag
}

func agyHook(name, state string, turnEnd bool) chana.Status {
	return chana.Status{
		Session: proto.SessionInfo{Name: name},
		Origin:  proto.Origin{Via: proto.ViaHook},
		Params: proto.SessionStatusParams{
			State:   state,
			TurnEnd: turnEnd,
			Agent: &proto.StatusAgent{
				Kind:           proto.AgentAgy,
				SessionID:      "aaaaaaa0-0000-4000-8000-000000000000",
				TranscriptPath: agyRecord,
			},
		},
	}
}

func TestAgySelfWaitingNotifyWithoutDuplicateHookNotification(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	h.p.focused = false
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }

	// Initial snapshot in StateWaiting (!had) must not fire a notification on connect.
	h.a.applyTmux(agySnapshot(agySelfWithWaiting(proto.StateWaiting, proto.AgentWaitingPermission)))
	if got := rowState(h.a, "one"); got != widget.SessionWaiting {
		t.Fatalf("row = %v, want waiting", got)
	}
	if len(h.p.notifications) != 0 {
		t.Fatalf("initial snapshot notified: %v", h.p.notifications)
	}

	// Move to running, then transition to waiting via self-state alone (no statusLine): notifies once.
	now = now.Add(time.Second)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateRunning, ""), now)
	now = now.Add(time.Second)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateWaiting, proto.AgentWaitingPermission), now)
	if len(h.p.notifications) != 1 {
		t.Fatalf("self waiting notifications = %d, want 1", len(h.p.notifications))
	}

	// When statusLine is also enabled and reports the same wait moments later, do not double-notify.
	now = now.Add(200 * time.Millisecond)
	h.a.applyStatus(agyHook("one", proto.StateWaiting, false))
	if len(h.p.notifications) != 1 {
		t.Fatalf("duplicate notification after statusLine: %d", len(h.p.notifications))
	}

	// Next distinct wait notifies again.
	now = now.Add(time.Second)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateRunning, ""), now)
	now = now.Add(time.Second)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateWaiting, proto.AgentWaitingQuestion), now)
	if len(h.p.notifications) != 2 {
		t.Fatalf("second wait notifications = %d, want 2", len(h.p.notifications))
	}
}

func TestAgyChatInfersInterruptOnUnfinishedTurnAndClearsOnReplyOrStopHook(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	now := time.Date(2026, 11, 21, 12, 10, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }

	h.a.applyTmux(agySnapshot(agySelfWithWaiting(proto.StateRunning, "")))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	h.p.drain()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	sub := h.f.subscribes()[0]

	h.f.rows(t, proto.ChatRowsParams{
		SubscriptionID: sub.SubscriptionID,
		Reset:          true,
		File:           "1:2",
		Start:          0,
		End:            2,
		Rows: []proto.ChatRow{
			{Offset: 0, Kind: proto.ChatKindUser, Text: "sleep 10"},
			{Offset: 1, Kind: proto.ChatKindToolUse, ToolID: "s1", Tool: "run_command", Text: "sleep 10"},
		},
	})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 2 })
	if pane.LastTurnInterrupted() {
		t.Fatal("running turn marked interrupted prematurely")
	}

	// Screen transitions running -> idle without Stop hook: turn is inferred interrupted.
	now = now.Add(time.Second)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateIdle, ""), now)
	if !pane.LastTurnInterrupted() {
		t.Fatal("unfinished agy turn was not marked interrupted on running -> idle")
	}

	// Late text reply arriving from SQLite clears the inferred interrupted mark.
	h.f.rows(t, proto.ChatRowsParams{
		SubscriptionID: sub.SubscriptionID,
		Start:          2,
		End:            3,
		Rows:           []proto.ChatRow{{Offset: 2, Kind: proto.ChatKindText, Text: "done"}},
	})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
	if pane.LastTurnInterrupted() {
		t.Fatal("late reply did not clear interrupted mark")
	}

	// Next unfinished turn ended by Stop hook (TurnEnd: true) is NOT marked interrupted.
	now = now.Add(time.Second)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateRunning, ""), now)
	h.f.rows(t, proto.ChatRowsParams{
		SubscriptionID: sub.SubscriptionID,
		Start:          3,
		End:            4,
		Rows:           []proto.ChatRow{{Offset: 3, Kind: proto.ChatKindUser, Text: "second"}},
	})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 4 })
	now = now.Add(time.Second)
	h.a.applyStatus(agyHook("one", proto.StateIdle, true))
	if pane.LastTurnInterrupted() {
		t.Fatal("Stop hook turnEnd should not mark turn interrupted")
	}
}

func TestAgyInterruptFirstTurnBeforeInitialResetAndPreservesEarlierTurnOnNextStop(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	now := time.Date(2026, 11, 21, 12, 20, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }

	// 1. Empty pre-record agy Chat: running -> idle arrives BEFORE transcript path / initial Reset.
	emptyRun := proto.PaneAgent{Kind: proto.AgentAgy, PID: 4712, State: proto.StateRunning}
	emptyIdle := proto.PaneAgent{Kind: proto.AgentAgy, PID: 4712, State: proto.StateIdle}
	h.a.applyTmux(agySnapshot(emptyRun))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	h.p.drain()

	now = now.Add(500 * time.Millisecond)
	h.a.applySelf("one", emptyIdle, now)

	// Record path appears; initial subscription delivers empty reset first, then non-empty reset with Turn A.
	now = now.Add(200 * time.Millisecond)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateIdle, ""), now)
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	sub := h.f.subscribes()[0]

	h.f.rows(t, proto.ChatRowsParams{
		SubscriptionID: sub.SubscriptionID,
		Reset:          true,
		Rows:           []proto.ChatRow{},
	})
	h.p.drain()
	h.f.rows(t, proto.ChatRowsParams{
		SubscriptionID: sub.SubscriptionID,
		Reset:          true,
		File:           "1:9",
		Start:          0,
		End:            1,
		Rows:           []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "turn A interrupted early"}},
	})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 1 })
	if !pane.LastTurnInterrupted() {
		t.Fatal("first turn interrupted before initial Reset lost its Interrupted mark")
	}

	// 2. Turn B runs and its Stop hook (TurnEnd: true) arrives BEFORE Turn B's rows:
	// Turn A must NOT lose its Interrupted mark.
	now = now.Add(time.Second)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateRunning, ""), now)
	now = now.Add(time.Second)
	h.a.applyStatus(agyHook("one", proto.StateIdle, true))
	if !pane.LastTurnInterrupted() {
		t.Fatal("Turn B Stop hook arriving before Turn B rows erased Turn A's Interrupted mark")
	}

	h.f.rows(t, proto.ChatRowsParams{
		SubscriptionID: sub.SubscriptionID,
		Start:          1,
		End:            3,
		Rows: []proto.ChatRow{
			{Offset: 1, Kind: proto.ChatKindUser, Text: "turn B normal"},
			{Offset: 2, Kind: proto.ChatKindText, Text: "turn B reply"},
		},
	})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
	if pane.LastTurnInterrupted() {
		t.Fatal("Turn B with reply should not be marked interrupted")
	}
	if !pane.TurnInterrupted(0) {
		t.Fatal("Turn A lost its Interrupted state after Turn B arrived")
	}

	// 3. Switching from running Conversation A to idle Conversation B in the same tmux session
	// must NOT mark Conversation B's unanswered user turn as Interrupted.
	now = now.Add(time.Second)
	h.a.applySelf("one", agySelfWithWaiting(proto.StateRunning, ""), now)
	const agyRecordB = "/home/u/.gemini/antigravity-cli/brain/bbbbbbb0-0000-4000-8000-000000000000/.system_generated/logs/transcript_full.jsonl"
	agB := proto.PaneAgent{
		Kind:           proto.AgentAgy,
		PID:            4712,
		State:          proto.StateIdle,
		SessionID:      "bbbbbbb0-0000-4000-8000-000000000000",
		TranscriptPath: agyRecordB,
	}
	now = now.Add(time.Second)
	h.a.applySelf("one", agB, now)
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	subB := h.f.subscribes()[1]
	h.f.rows(t, proto.ChatRowsParams{
		SubscriptionID: subB.SubscriptionID,
		Reset:          true,
		File:           "1:10",
		Start:          0,
		End:            1,
		Rows:           []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "unanswered in record B"}},
	})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 1 })
	if pane.LastTurnInterrupted() {
		t.Fatal("switching from running record A to idle record B falsely marked record B interrupted")
	}
}

// TestAgyStaleStatuslineIdleDoesNotInterruptRunningTurn: agy runs its status line once
// per refresh, each a process of its own reporting on its own connection. Where a
// report takes longer than the user's next step, as over a slow link it does, the
// idle one read while the message was being pasted can come after the turn's
// running: the turn is not interrupted for it (ADR-0090 §3). An Esc is, whichever of
// the status line and the screen tells idle first.
func TestAgyStaleStatuslineIdleDoesNotInterruptRunningTurn(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	now := time.Date(2026, 11, 25, 8, 6, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	h.agy(agySelf(4712, proto.StateIdle, ""))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	h.p.drain()
	// Changing the model begins the conversation: its record is named, and the status
	// line, which reports from then on, says idle.
	now = now.Add(time.Second)
	h.agy(agySelf(4712, proto.StateIdle, agyRecord))
	h.a.applyStatus(agyHook("one", proto.StateIdle, false))
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	sub := h.f.subscribes()[0]
	pane := h.a.m.Chats["one"]
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Reset: true, File: "1:2", Rows: []proto.ChatRow{}})
	h.p.drain()

	// The first message: its row, the screen and the hook tell it running, then the
	// status line's idle from the paste comes.
	now = now.Add(80 * time.Second)
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Start: 0, End: 1,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "hello"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 1 })
	now = now.Add(200 * time.Millisecond)
	h.agy(agySelf(4712, proto.StateRunning, agyRecord))
	now = now.Add(300 * time.Millisecond)
	h.a.applyStatus(agyHook("one", proto.StateRunning, false))
	now = now.Add(100 * time.Millisecond)
	h.a.applyStatus(agyHook("one", proto.StateIdle, false))
	if pane.LastTurnInterrupted() {
		t.Fatal("a status line's late idle interrupted the running turn")
	}
	now = now.Add(2 * time.Second)
	h.a.applyStatus(agyHook("one", proto.StateRunning, false))
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Start: 1, End: 2,
		Rows: []proto.ChatRow{{Offset: 1, Kind: proto.ChatKindToolUse, ToolID: "s1", Tool: "run_command", Text: "sleep 10"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 2 })
	if pane.LastTurnInterrupted() {
		t.Fatal("the turn running on stands interrupted")
	}

	// Esc: the status line tells idle ahead of the screen this time.
	now = now.Add(5 * time.Second)
	h.a.applyStatus(agyHook("one", proto.StateIdle, false))
	if pane.LastTurnInterrupted() {
		t.Fatal("the status line's idle alone told an interrupt")
	}
	now = now.Add(300 * time.Millisecond)
	h.agy(agySelf(4712, proto.StateIdle, agyRecord))
	if !pane.LastTurnInterrupted() {
		t.Fatal("the screen going idle with no turnEnd did not tell the interrupt")
	}
}

// TestAgyStaleStatuslineRunningAfterStopDoesNotInterruptNextTurn: a status line's
// running read just before the turn ended can come after its Stop, and its idle after
// that: the next message is not taken for a turn interrupted ahead of its row.
func TestAgyStaleStatuslineRunningAfterStopDoesNotInterruptNextTurn(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	now := time.Date(2026, 11, 25, 8, 13, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	h.agy(agySelf(4712, proto.StateRunning, agyRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	sub := h.f.subscribes()[0]
	pane := h.a.m.Chats["one"]
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Reset: true, File: "1:2", Start: 0, End: 3,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "first"}, {Offset: 1, Kind: proto.ChatKindText, Text: "done"},
			{Offset: 2, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
	// The screen tells idle ahead of the Stop over a slow link.
	now = now.Add(time.Second)
	h.agy(agySelf(4712, proto.StateIdle, agyRecord))
	now = now.Add(400 * time.Millisecond)
	h.a.applyStatus(agyHook("one", proto.StateIdle, true))
	now = now.Add(100 * time.Millisecond)
	h.a.applyStatus(agyHook("one", proto.StateRunning, false))
	now = now.Add(2 * time.Second)
	h.a.applyStatus(agyHook("one", proto.StateIdle, false))

	now = now.Add(30 * time.Second)
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Start: 3, End: 4,
		Rows: []proto.ChatRow{{Offset: 3, Kind: proto.ChatKindUser, Text: "second"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 4 })
	now = now.Add(300 * time.Millisecond)
	h.agy(agySelf(4712, proto.StateRunning, agyRecord))
	if pane.LastTurnInterrupted() {
		t.Fatal("the next turn, running, stands interrupted")
	}
}
