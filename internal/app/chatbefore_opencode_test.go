package app

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const openCodeChatSession = "ses_demo"

// openCode reports what the TUI plugin sees in the same process (protocol §6.5).
func (h *chatHarness) openCode(state, sessionID string) {
	h.a.applyTmux(selfSnapshot(proto.PaneAgent{Kind: proto.AgentOpenCode, PID: 4712, State: state, SessionID: sessionID}))
	h.p.drain()
}

func TestOpenCodeChatBeforeRecordSendsFirstMessage(t *testing.T) {
	h := chatApp(t)
	h.openCode(proto.StateIdle, "")
	cs := h.a.chats["one"]
	if cs == nil || !cs.pane.Available || cs.pane.On || cs.agent != proto.AgentOpenCode || cs.path != "" {
		t.Fatalf("home Chat: %+v", cs)
	}
	pane := cs.pane
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	if cs.id != "" || len(h.f.subscribes()) != 0 || pane.Phase != view.ChatLive || pane.Send != view.ChatSendReady {
		t.Fatalf("home Chat: subscription %q, phase %v, send %v", cs.id, pane.Phase, pane.Send)
	}

	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	requests := make(chan proto.ChatSendParams, 1)
	h.f.mu.Lock()
	h.f.send = func(p proto.ChatSendParams) (proto.ChatSendResult, error) {
		requests <- p
		<-hold
		return proto.ChatSendResult{Sent: true}, nil
	}
	h.f.mu.Unlock()
	const message = "Check the bridge."
	pane.Draft = message
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: message})
	until(t, h.p.drain, func() bool { return len(requests) == 1 })
	if p := <-requests; p.AgentSessionID != "" || p.AgentPID != 4712 || p.Agent != proto.AgentOpenCode || p.Session != "one" || p.Text != message || p.TranscriptPath != "" {
		t.Fatalf("home send: %+v", p)
	}

	generation, sendGen := cs.generation, cs.send.gen
	h.openCode(proto.StateRunning, openCodeChatSession)
	if h.a.chats["one"] != cs || cs.path != openCodeChatSession || cs.generation != generation || cs.send.gen != sendGen || !pane.Sending || pane.Draft != message || pane.Phase != view.ChatLive {
		t.Fatalf("session observed during send: path %q, generation %d, send generation %d, sending %v, draft %q, phase %v", cs.path, cs.generation, cs.send.gen, pane.Sending, pane.Draft, pane.Phase)
	}
	release()
	until(t, h.p.drain, func() bool { return !pane.Sending && len(h.f.subscribes()) == 1 })
	if sub := h.f.subscribes()[0]; sub.Agent != proto.AgentOpenCode || sub.Session != "one" || sub.AgentSessionID != openCodeChatSession || sub.Path != "" || sub.After != nil {
		t.Fatalf("session subscription: %+v", sub)
	}
	if pane.Draft != "" || pane.Sent != 1 || pane.Send != view.ChatSendUnknown {
		t.Fatalf("after confirmation: draft %q, sent %d, send %v", pane.Draft, pane.Sent, pane.Send)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: cs.id, Reset: true, File: openCodeChatSession, State: proto.StateRunning, End: 1,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: message}}})
	until(t, h.p.drain, func() bool { return pane.Send == view.ChatSendRunning && len(pane.Rows()) == 1 })
	if pane.Sent != 1 || pane.Rows()[0].Text != message {
		t.Fatalf("after first rows: sent %d, rows %+v", pane.Sent, pane.Rows())
	}
}

func TestOpenCodeChatReturnsHomeInSameProcess(t *testing.T) {
	h := chatApp(t)
	h.openCode(proto.StateIdle, openCodeChatSession)
	cs := h.a.chats["one"]
	pane := cs.pane
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	id := h.f.subscribes()[0].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: openCodeChatSession, State: proto.StateIdle, End: 1,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "Earlier message"}}})
	until(t, h.p.drain, func() bool { return len(pane.Rows()) == 1 })

	h.openCode(proto.StateIdle, "")
	if h.a.chats["one"] != cs || cs.path != "" || cs.id != "" || !pane.Available || !pane.On || pane.Phase != view.ChatLive || len(pane.Rows()) != 0 || pane.Send != view.ChatSendReady {
		t.Fatalf("returned home: path %q, subscription %q, available %v, on %v, phase %v, rows %d, send %v", cs.path, cs.id, pane.Available, pane.On, pane.Phase, len(pane.Rows()), pane.Send)
	}
	if st := h.a.statuses["one"]; st.chatRecord != "" || st.chatProcess != cs.proc || st.id != "" {
		t.Fatalf("home status: %+v", st)
	}
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 1 })
	if got := h.f.unsubscribes()[0]; got != id || len(h.f.subscribes()) != 1 {
		t.Fatalf("unsubscribed %q, subscriptions %+v", got, h.f.subscribes())
	}
}

func TestOpenCodeChatBeforeRecordIgnoresSnapshotWithoutState(t *testing.T) {
	h := chatApp(t)
	h.openCode("", "")
	if h.a.chats["one"] != nil {
		t.Fatal("offered Chat without a session or state")
	}
	for _, sessionID := range []string{"", openCodeChatSession} {
		h.openCode(proto.StateIdle, sessionID)
		cs := h.a.chats["one"]
		generation := cs.generation
		st := h.a.statuses["one"]
		h.openCode("", "")
		if h.a.chats["one"] != cs || !cs.pane.Available || cs.path != sessionID || cs.generation != generation {
			t.Fatalf("snapshot without state changed Chat for %q: %+v", sessionID, h.a.chats["one"])
		}
		if got := h.a.statuses["one"]; got.chatRecord != st.chatRecord || got.chatProcess != st.chatProcess || got.state != st.state {
			t.Fatalf("snapshot without state changed status for %q: %+v", sessionID, got)
		}
	}
}

func TestOpenCodeChatBeforeRecordUsesSelfState(t *testing.T) {
	h := chatApp(t)
	h.openCode(proto.StateIdle, "")
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	cs := h.a.chats["one"]
	for _, tc := range []struct {
		state string
		want  view.ChatSend
	}{
		{proto.StateIdle, view.ChatSendReady},
		{proto.StateWaiting, view.ChatSendWaiting},
		{proto.StateRunning, view.ChatSendRunning},
	} {
		h.openCode(tc.state, "")
		if got := cs.pane.Send; got != tc.want {
			t.Fatalf("self state %q: send %v, want %v", tc.state, got, tc.want)
		}
	}
	sendGen := cs.send.gen
	h.a.do(view.Action{Kind: view.DoChatInterrupt, Session: "one"})
	if cs.send.gen != sendGen || cs.send.busy {
		t.Fatal("started an interrupt without a session")
	}
	h.a.applyStatus(status("one", proto.StateIdle, "", ""))
	if got := cs.pane.Send; got != view.ChatSendUnknown {
		t.Fatalf("CLI idle: send %v", got)
	}
	h.openCode(proto.StateIdle, "")
	if got := cs.pane.Send; got != view.ChatSendReady {
		t.Fatalf("self idle after CLI status: send %v", got)
	}
}

func TestOpenCodeChatBeforeRecordNotPersisted(t *testing.T) {
	h := chatApp(t)
	file := filepath.Join(t.TempDir(), "state.json")
	state, err := localstate.Open(file)
	defer func() { _ = state.Close(t.Context()) }()
	if err != nil {
		t.Fatal(err)
	}
	h.a.tabsReady = true
	h.a.o.TabsChanged = func(tabs localstate.Tabs) { state.SetTabs("dev", tabs) }
	h.openCode(proto.StateIdle, openCodeChatSession)
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	if got := state.Tabs("dev").Chat["one"]; got != (localstate.ChatRef{Agent: proto.AgentOpenCode, AgentSessionID: openCodeChatSession}) {
		t.Fatalf("session Chat: saved %+v", got)
	}
	h.openCode(proto.StateIdle, "")
	if err := state.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(`"chat"`)) {
		t.Fatalf("state.json retained Chat after returning home: %s", data)
	}
}

func TestOpenCodeChatBeforeRecordOpensInChat(t *testing.T) {
	h := chatOpenApp(t, true)
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "one"})
	h.openCode("", "")
	if h.ChatOn("one") {
		t.Fatal("showed Chat before the TUI offered it")
	}
	h.openCode(proto.StateIdle, "")
	if !h.ChatOn("one") {
		t.Fatal("home Chat did not open when it became available")
	}
}
