package app

import (
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// TestChatConversationLinks: a conversation:// link in agy's Chat opens that
// conversation's record in the session's subagents tab, read only, as the user's click
// on it (ADR-0110 §8): never the system's handler of URLs. One to the conversation
// itself does nothing; one not in the strict form, or in the Chat of an agent whose
// records don't lie side by side, is a link the terminal can't open.
func TestChatConversationLinks(t *testing.T) {
	const (
		child       = "a3ec5fca-df99-401c-8a7c-6c4b1088ea22"
		childRecord = "/home/u/.gemini/antigravity-cli/brain/" + child + "/.system_generated/logs/transcript_full.jsonl"
	)
	h := chatApp(t)
	h.term(t, "one")
	h.agy(agySelf(4712, proto.StateIdle, agyRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	pane := h.a.m.Chats["one"]
	link := func(url string) {
		h.a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: url})
		h.a.AfterFrame()
		h.p.drain()
	}

	link("conversation://aaaaaaa0-0000-4000-8000-000000000000")
	if pane.Sub != nil || len(h.f.subscribes()) != 1 || len(h.a.linkToasts) != 0 || h.p.externalCalls != 0 {
		t.Fatalf("the conversation's own link: sub %+v, %d subscribes, toasts %+v", pane.Sub, len(h.f.subscribes()), h.a.linkToasts)
	}
	for _, bad := range []string{
		"conversation://A3EC5FCA-DF99-401C-8A7C-6C4B1088EA22",
		"conversation://" + child + "/x",
		"conversation://../" + child,
		"conversation:" + child,
	} {
		link(bad)
	}
	if pane.Sub != nil || len(h.f.subscribes()) != 1 || h.p.externalCalls != 0 || len(h.a.linkToasts) != 4 {
		t.Fatalf("a link not of the form: sub %+v, %d subscribes, %d outside, toasts %+v", pane.Sub, len(h.f.subscribes()), h.p.externalCalls, h.a.linkToasts)
	}

	link("conversation://" + child)
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	if s := h.f.subscribes()[1]; s.Agent != proto.AgentAgy || s.Path != childRecord {
		t.Fatalf("subscribed %+v", s)
	}
	tab := h.a.agentsTabFor("one")
	if pane.Sub == nil || pane.Sub.ID != child || pane.Sub.Run != "" || tab == nil || pane.Sub.Pane.InTab != tab.id {
		t.Fatalf("the record: %+v, the tab %+v", pane.Sub, tab)
	}
	if h.p.externalCalls != 0 {
		t.Fatalf("handed to the system: %q", h.p.external)
	}

	// Claude names no conversations so: the link opens nothing.
	c := chatApp(t)
	c.shown(t)
	c.a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: "conversation://" + child})
	c.a.AfterFrame()
	c.p.drain()
	if c.a.m.Chats["one"].Sub != nil || len(c.f.subscribes()) != 1 || c.p.externalCalls != 0 || len(c.a.linkToasts) != 1 || !c.a.linkToasts[0].unsupported {
		t.Fatalf("Claude's: sub %+v, %d subscribes, toasts %+v", c.a.m.Chats["one"].Sub, len(c.f.subscribes()), c.a.linkToasts)
	}
}
