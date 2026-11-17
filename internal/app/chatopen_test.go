package app

import (
	"testing"
	"time"

	"phroura/internal/localsettings"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// chatOpenApp is chatApp with the setting to open sessions in Chat as on says.
func chatOpenApp(t *testing.T, on bool) *chatHarness {
	t.Helper()
	h := chatApp(t)
	h.a.m.Settings.ChatOpen = on
	return h
}

func (h *chatHarness) chatOn(name string) bool {
	p := h.a.m.Chats[name]
	return p != nil && p.On
}

// TestChatOpenDefaultShowsAChatOnOffer: a session the user opens shows the Chat its
// agent offers, with the setting on, and the terminal with it off.
func TestChatOpenDefaultShowsAChatOnOffer(t *testing.T) {
	for _, on := range []bool{false, true} {
		h := chatOpenApp(t, on)
		h.a.applyStatus(chatHook("two", proto.StateIdle, chatOther))
		h.a.do(view.Action{Kind: view.DoOpenSession, Session: "two"})
		if h.chatOn("two") != on {
			t.Fatalf("setting %v: Chat on %v", on, h.chatOn("two"))
		}
		if len(h.a.chatWant) != 0 {
			t.Fatalf("setting %v: still waits for %v", on, h.a.chatWant)
		}
	}
}

// TestChatOpenDefaultWaitsForTheRecord: a session opened before its agent named its
// record, as a new one, shows its Chat as the record is named; a hook of a session the
// user didn't open moves nothing (AGENTS.md invariant 4).
func TestChatOpenDefaultWaitsForTheRecord(t *testing.T) {
	h := chatOpenApp(t, true)
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "two"})
	if h.chatOn("two") {
		t.Fatal("showed a Chat with no record")
	}
	h.a.applyStatus(chatHook("one", proto.StateIdle, chatRecord))
	if h.chatOn("one") {
		t.Fatal("a hook of a session not opened showed its Chat")
	}
	h.a.applyStatus(chatHook("two", proto.StateRunning, chatOther))
	if !h.chatOn("two") {
		t.Fatal("the record named didn't show the Chat")
	}
	// Only once: back on the terminal, the next record stays there.
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "two", On: false})
	h.a.applyStatus(chatHook("two", proto.StateIdle, chatRecord))
	if h.chatOn("two") {
		t.Fatal("showed the Chat again")
	}
}

// TestChatOpenDefaultDoNotTakeOver: what the user did since opening the session, or
// time gone by, leaves the terminal where it is as the record comes.
func TestChatOpenDefaultDoNotTakeOver(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before func(h *chatHarness)
	}{
		{"typed", func(h *chatHarness) {
			h.a.chatWant["two"] = time.Now().Add(-time.Second)
			h.a.noteInput("two")
		}},
		{"chose the terminal", func(h *chatHarness) {
			h.a.do(view.Action{Kind: view.DoChatShow, Session: "two", On: false})
		}},
		{"too late", func(h *chatHarness) {
			h.a.chatWant["two"] = time.Now().Add(-chatOpenWait - time.Second)
		}},
		{"closed the tab", func(h *chatHarness) {
			h.a.do(view.Action{Kind: view.DoDetach, Session: "two"})
		}},
		{"turned the setting off", func(h *chatHarness) {
			h.a.m.Settings.ChatOpen = false
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := chatOpenApp(t, true)
			h.a.do(view.Action{Kind: view.DoOpenSession, Session: "two"})
			tc.before(h)
			h.a.applyStatus(chatHook("two", proto.StateIdle, chatOther))
			if h.chatOn("two") {
				t.Fatal("showed the Chat")
			}
		})
	}
}

// TestChatOpenDefaultKeepsAnOpenTab: a session already in a tab of its own keeps the
// view the user left it in, and an agent with no Chat leaves the terminal.
func TestChatOpenDefaultKeepsAnOpenTab(t *testing.T) {
	h := chatOpenApp(t, true)
	h.a.applyStatus(chatHook("two", proto.StateIdle, chatOther))
	h.a.terminals["two"] = &terminalTab{id: "t9"}
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "two"})
	if h.chatOn("two") || len(h.a.chatWant) != 0 {
		t.Fatal("an open tab changed its view")
	}

	h = chatOpenApp(t, true)
	unsupported := chatHook("two", proto.StateIdle, chatOther)
	unsupported.Params.Agent.Kind = proto.AgentGemini
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "two"})
	h.a.applyStatus(unsupported)
	if h.a.m.Chats["two"] != nil {
		t.Fatal("an agent with no Chat has one")
	}
}

// TestChatOpenSetting: off by default, which isn't saved; on is, and comes back on.
func TestChatOpenSetting(t *testing.T) {
	if d := defaultSettings(); d.ChatOpen {
		t.Fatal("on by default")
	}
	if saved := settingsProjection(defaultSettings()).Chat.OpenInChat; saved.Present {
		t.Fatalf("saved the default: %+v", saved)
	}
	s := defaultSettings()
	s.ChatOpen = true
	saved := settingsProjection(s).Chat
	if saved.OpenInChat != localsettings.Of(true) {
		t.Fatalf("saved %+v", saved)
	}
	if back := settingsFromDisk(localsettings.Snapshot{Chat: saved}); !back.ChatOpen {
		t.Fatal("came back off")
	}
}
