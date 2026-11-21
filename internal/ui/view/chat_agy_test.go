package view

import (
	"image/png"
	"os"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

func TestChatNoteTurnInterruptedAndUI(t *testing.T) {
	tx := locales.In("en")

	t.Run("user message alone renders Interrupted and clears on reply or reset", func(t *testing.T) {
		tt, m, _ := chatRunWith(t, func(m *Model) {
			m.Groups = groups("en", widget.SessionIdle)
			p := m.Chats[m.Shown]
			p.Agent = proto.AgentAgy
			p.Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindUser, Text: "stop right away"}})
			p.NoteTurnInterrupted()
		})
		p := m.Chats[m.Shown]
		if len(p.turns) != 1 || p.turns[0].state != chatTurnInterrupted {
			t.Fatalf("turns = %+v", p.turns)
		}
		if !tt.HasText(tx.ChatTurnInterrupted()) {
			t.Fatalf("missing %q in %v", tx.ChatTurnInterrupted(), tt.Texts())
		}

		// A late reply clears the client-side interrupted mark.
		p.Append([]proto.ChatRow{{Offset: 2, Kind: proto.ChatKindText, Text: "completed after all"}})
		tt.Frame()
		tt.Frame()
		if p.turns[0].state == chatTurnInterrupted || tt.HasText(tx.ChatTurnInterrupted()) {
			t.Fatalf("late reply did not clear interrupted state: %+v", p.turns[0])
		}

		// Reset clears any client-side interrupted state.
		p.Reset([]proto.ChatRow{{Offset: 10, Kind: proto.ChatKindUser, Text: "fresh"}})
		p.NoteTurnInterrupted()
		p.Reset([]proto.ChatRow{{Offset: 10, Kind: proto.ChatKindUser, Text: "fresh"}})
		p.laidOut()
		if p.turns[0].state == chatTurnInterrupted {
			t.Fatal("Reset preserved interrupted state")
		}
	})

	t.Run("an idle ahead of its turn's rows marks that turn, not a later one in the same batch", func(t *testing.T) {
		_, m, _ := chatRunWith(t, func(m *Model) {
			m.Groups = groups("en", widget.SessionRunning)
			p := m.Chats[m.Shown]
			p.Agent = proto.AgentAgy
			p.Reset([]proto.ChatRow{
				{Offset: 1, Kind: proto.ChatKindUser, Text: "earlier"},
				{Offset: 2, Kind: proto.ChatKindText, Text: "done"},
				{Offset: 3, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
			})
			p.NoteTurnInterrupted()
			p.Append([]proto.ChatRow{
				{Offset: 4, Kind: proto.ChatKindUser, Text: "stopped"},
				{Offset: 5, Kind: proto.ChatKindUser, Text: "next, still to start"},
			})
		})
		p := m.Chats[m.Shown]
		if len(p.turns) != 3 || p.turns[1].state != chatTurnInterrupted || p.turns[2].state != chatTurnRunning {
			t.Fatalf("turns = %+v", p.turns)
		}

		// A Stop from the turn after it (whose running never came) leaves it marked.
		p.ClearTurnInterrupted(true)
		p.laidOut()
		if p.turns[1].state != chatTurnInterrupted {
			t.Fatalf("a later turn's Stop unmarked it: %+v", p.turns)
		}

		// Older turns loaded from history before its rows come do not move it.
		p.Reset([]proto.ChatRow{
			{Offset: 10, Kind: proto.ChatKindUser, Text: "earlier"},
			{Offset: 11, Kind: proto.ChatKindText, Text: "done"},
			{Offset: 12, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
		})
		p.NoteTurnInterrupted()
		p.Prepend([]proto.ChatRow{
			{Offset: 1, Kind: proto.ChatKindUser, Text: "oldest"},
			{Offset: 2, Kind: proto.ChatKindText, Text: "old reply"},
			{Offset: 3, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
		})
		p.Append([]proto.ChatRow{{Offset: 13, Kind: proto.ChatKindUser, Text: "stopped"}})
		p.laidOut()
		if len(p.turns) != 3 || p.turns[2].state != chatTurnInterrupted {
			t.Fatalf("after history: %+v", p.turns)
		}

		// The first record of a Chat that had none, with two turns in it.
		p.Reset(nil)
		p.NoteTurnInterrupted()
		p.Reset([]proto.ChatRow{
			{Offset: 1, Kind: proto.ChatKindUser, Text: "stopped"},
			{Offset: 2, Kind: proto.ChatKindUser, Text: "next"},
		})
		p.RestorePendingInterrupt()
		p.laidOut()
		if len(p.turns) != 2 || p.turns[0].state != chatTurnInterrupted || p.turns[1].state != chatTurnRunning {
			t.Fatalf("first record turns = %+v", p.turns)
		}
	})

	t.Run("interrupted work turn stays interrupted when next turn starts", func(t *testing.T) {
		tt, m, _ := chatRunWith(t, func(m *Model) {
			m.Groups = groups("en", widget.SessionRunning)
			p := m.Chats[m.Shown]
			p.Agent = proto.AgentAgy
			p.Reset([]proto.ChatRow{
				{Offset: 1, Kind: proto.ChatKindUser, Text: "first"},
				{Offset: 2, Kind: proto.ChatKindToolUse, ToolID: "s1", Tool: "run_command", Text: "sleep 10"},
			})
			p.NoteTurnInterrupted()
			p.Append([]proto.ChatRow{{Offset: 3, Kind: proto.ChatKindUser, Text: "second"}})
		})
		p := m.Chats[m.Shown]
		if len(p.turns) != 2 || p.turns[0].state != chatTurnInterrupted || p.turns[1].state != chatTurnRunning {
			t.Fatalf("turns = %+v", p.turns)
		}
		if !tt.HasText(tx.ChatTurnInterrupted()) || !tt.HasText(tx.ChatTurnWorking()) {
			t.Fatalf("texts = %v", tt.Texts())
		}
		if out := os.Getenv("PHROURA_AGY_SHOT"); out != "" {
			f, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("agy running chat exposes Stop button", func(t *testing.T) {
		var actions []Action
		tt, m, _ := chatRunWith(t, func(m *Model) {
			m.Groups = groups("en", widget.SessionRunning)
			p := m.Chats[m.Shown]
			p.Agent = proto.AgentAgy
			p.Send = ChatSendRunning
			p.Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindUser, Text: "long task"}})
		})
		m.Do = func(a Action) { actions = append(actions, a) }
		if _, ok := tt.Find(tx.ChatInterrupt()); !ok {
			t.Fatalf("Stop button not rendered for agy running session; texts=%v", tt.Texts())
		}
		tt.Click(tx.ChatInterrupt())
		if len(actions) != 1 || actions[0].Kind != DoChatInterrupt || actions[0].Session != m.Shown {
			t.Fatalf("actions = %+v", actions)
		}
	})

	t.Run("interrupt arriving before new USER_INPUT marks the arriving user turn, and ignores wake/task turns", func(t *testing.T) {
		p := &ChatPane{Agent: proto.AgentAgy}
		p.Reset([]proto.ChatRow{
			{Offset: 1, Kind: proto.ChatKindUser, Text: "first"},
			{Offset: 2, Kind: proto.ChatKindText, Text: "done"},
			{Offset: 3, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
		})
		// running -> idle arrives before the second turn's USER_INPUT row.
		p.NoteTurnInterrupted()
		if p.LastTurnInterrupted() {
			t.Fatal("completed previous turn was marked interrupted")
		}
		p.Append([]proto.ChatRow{{Offset: 4, Kind: proto.ChatKindUser, Text: "second"}})
		if !p.LastTurnInterrupted() {
			t.Fatal("pending interrupt was lost when new USER_INPUT arrived after completed turn")
		}

		// wake/task turns are never marked interrupted by client-side inference.
		p.Reset([]proto.ChatRow{{Offset: 10, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeWake, Text: "subagent"}})
		p.NoteTurnInterrupted()
		if p.LastTurnInterrupted() {
			t.Fatal("wake turn should not be marked interrupted")
		}
	})
}
