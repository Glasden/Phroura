package app

import (
	"testing"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// agyRecord and agyNext are records of two of agy's conversations (protocol §5.2).
const (
	agyRecord = "/home/u/.gemini/antigravity-cli/brain/aaaaaaa0-0000-4000-8000-000000000000/.system_generated/logs/transcript_full.jsonl"
	agyNext   = "/home/u/.gemini/antigravity-cli/brain/bbbbbbb0-0000-4000-8000-000000000000/.system_generated/logs/transcript_full.jsonl"
)

// agySelf is what serve reads of "one"'s agy (protocol §6.5): the screen's state, and
// the conversation of its presence lock, none before the first message.
func agySelf(pid int, state, record string) proto.PaneAgent {
	ag := proto.PaneAgent{Kind: proto.AgentAgy, PID: pid, State: state}
	if record != "" {
		ag.SessionID, ag.TranscriptPath = "aaaaaaa0-0000-4000-8000-000000000000", record
	}
	return ag
}

func agySnapshot(ag proto.PaneAgent) proto.TmuxSnapshot {
	sessions := chatSessions(proto.AgentAgy)
	sessions[0].Windows[0].Panes[0].Agent = &ag
	return proto.TmuxSnapshot{Sessions: sessions}
}

func (h *chatHarness) agy(ag proto.PaneAgent) {
	h.a.applyTmux(agySnapshot(ag))
	h.a.AfterFrame()
	h.p.drain()
}

// TestChatBeforeRecordSendsTheFirstMessage: agy's conversation begins with the first
// message, and before it there is no record to name (ADR-0062). Its own record telling
// a state offers the Chat with none, which reads nothing and sends that message; the
// record named after goes on from it, with nothing of the Chat started over.
func TestChatBeforeRecordSendsTheFirstMessage(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	h.agy(agySelf(4712, proto.StateIdle, ""))
	pane := h.a.m.Chats["one"]
	if pane == nil || !pane.Available || pane.On || pane.Agent != proto.AgentAgy || pane.Phase != view.ChatLive {
		t.Fatalf("offered %+v", pane)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	h.p.drain()
	if len(h.f.subscribes()) != 0 || pane.Phase != view.ChatLive || len(pane.Items()) != 0 {
		t.Fatalf("subscribed %v, phase %v", h.f.subscribes(), pane.Phase)
	}
	// No hook is set up, nor any to look at: the agent's own record lets it through.
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", pane.Send)
	}
	// serve sends it (ADR-0100), and has no record to check it by.
	hold := make(chan struct{})
	h.f.mu.Lock()
	h.f.send = func(proto.ChatSendParams) (proto.ChatSendResult, error) {
		<-hold
		return proto.ChatSendResult{Sent: true}, nil
	}
	h.f.mu.Unlock()
	pane.Draft = "hello"
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "hello"})
	until(t, h.p.drain, func() bool { return len(h.f.sendCalls()) == 1 })
	if got := h.f.sendCalls()[0]; got.Session != "one" || got.Agent != proto.AgentAgy || got.TranscriptPath != "" || got.Text != "hello" || got.Running != "" {
		t.Fatalf("send %+v", got)
	}
	cs := h.a.chats["one"]
	generation := cs.generation
	// The record named while the send is on its way, as soon as it could be: it goes
	// on. The record comes by its PreInvocation hook, or the next snapshot's lock, as here.
	h.agy(agySelf(4712, proto.StateIdle, agyRecord))
	if cs.path != agyRecord || cs.generation != generation || !pane.Sending {
		t.Fatalf("path %q, generation %d of %d, sending %v", cs.path, cs.generation, generation, pane.Sending)
	}
	close(hold)
	until(t, h.p.drain, func() bool { return !pane.Sending })
	if pane.Draft != "" || pane.Sent != 1 || ct.input() != "" || len(h.f.readyChecks()) != 0 {
		t.Fatalf("draft %q, sent %d, terminal %q, ready calls %v", pane.Draft, pane.Sent, ct.input(), h.f.readyChecks())
	}
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	if sub := h.f.subscribes()[0]; sub.Agent != proto.AgentAgy || sub.Path != agyRecord || sub.After != nil {
		t.Fatalf("subscribed %+v", sub)
	}
	if pane.Phase != view.ChatLive {
		t.Fatalf("read again from loading: %v", pane.Phase)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.f.subscribes()[0].SubscriptionID, Reset: true, File: "1:2", Start: 0, End: 100,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "hello"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 1 })
}

// TestChatBeforeRecordKeepsItsProcessRecord: a process that named a record doesn't go
// back to no conversation, and a lock serve couldn't read once leaves the Chat on it.
// Another agy process in the pane is a conversation that hasn't begun.
func TestChatBeforeRecordKeepsItsProcessRecord(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	h.agy(agySelf(4712, proto.StateIdle, agyRecord))
	cs := h.a.chats["one"]
	if cs == nil || cs.path != agyRecord {
		t.Fatalf("chat %+v", cs)
	}
	generation := cs.generation
	h.agy(agySelf(4712, proto.StateRunning, ""))
	if cs.path != agyRecord || cs.generation != generation || h.a.statuses["one"].chatRecord != agyRecord {
		t.Fatalf("a missed read moved it: path %q, record %q", cs.path, h.a.statuses["one"].chatRecord)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	h.agy(agySelf(4800, proto.StateIdle, ""))
	if h.a.chats["one"] != cs || cs.path != "" || cs.id != "" || !cs.pane.Available || !cs.pane.On || cs.pane.Phase != view.ChatLive {
		t.Fatalf("another process: path %q, id %q, pane %+v", cs.path, cs.id, cs.pane)
	}
	if st := h.a.statuses["one"]; st.chatRecord != "" || st.chatProcess != (agentProcess{proto.AgentAgy, 4800}) {
		t.Fatalf("status %+v", st)
	}
	if cs.pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", cs.pane.Send)
	}
	// Its conversation: a record of its own, read from the start.
	h.agy(agySelf(4800, proto.StateRunning, agyNext))
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	if sub := h.f.subscribes()[1]; sub.Path != agyNext || sub.After != nil {
		t.Fatalf("subscribed %+v", sub)
	}
}

// TestChatBeforeRecordStartsOverForAnotherProcess: another agy process whose first
// snapshot names its record already is no going on of the Chat offered before: it starts
// over, and a send on its way to the process before goes.
func TestChatBeforeRecordStartsOverForAnotherProcess(t *testing.T) {
	h := chatApp(t)
	h.agy(agySelf(4712, proto.StateIdle, ""))
	cs := h.a.chats["one"]
	generation, sendGen := cs.generation, cs.send.gen
	h.agy(agySelf(4800, proto.StateIdle, agyRecord))
	if cs.path != agyRecord || cs.proc != (agentProcess{proto.AgentAgy, 4800}) || cs.generation == generation || cs.send.gen == sendGen {
		t.Fatalf("path %q, proc %v, generation %d of %d, send %d of %d", cs.path, cs.proc, cs.generation, generation, cs.send.gen, sendGen)
	}
	// A hook of its own process goes on as a snapshot does.
	h = chatApp(t)
	h.agy(agySelf(4712, proto.StateIdle, ""))
	cs = h.a.chats["one"]
	generation = cs.generation
	hook := chatHook("one", proto.StateRunning, agyRecord)
	hook.Params.Agent.Kind, hook.Params.Agent.SessionID = proto.AgentAgy, "aaaaaaa0-0000-4000-8000-000000000000"
	hook.Origin.Agent = &proto.AgentOrigin{Kind: proto.AgentAgy, Name: "agy", PID: 4712}
	h.a.applyStatus(hook)
	if cs.path != agyRecord || cs.generation != generation {
		t.Fatalf("its hook: path %q, generation %d of %d", cs.path, cs.generation, generation)
	}
}

// TestChatBeforeRecordOnlyWhereItCanSend: an agent whose conversation has a record from
// its start, as Claude's, offers nothing with none, nor does agy with no state told:
// at a trust dialog or a panel nothing is sent.
func TestChatBeforeRecordOnlyWhereItCanSend(t *testing.T) {
	h := chatApp(t)
	h.a.applyTmux(selfSnapshot(proto.PaneAgent{Kind: proto.AgentClaude, PID: 4712, State: proto.StateIdle}))
	if p := h.a.m.Chats["one"]; p != nil {
		t.Fatalf("claude: %+v", p)
	}
	h = chatApp(t)
	h.agy(agySelf(4712, "", ""))
	if p := h.a.m.Chats["one"]; p != nil {
		t.Fatalf("no state: %+v", p)
	}
	// One offered stays as it is while a panel hides the state.
	h.agy(agySelf(4712, proto.StateIdle, ""))
	h.agy(agySelf(4712, "", ""))
	if p := h.a.m.Chats["one"]; p == nil || !p.Available {
		t.Fatalf("a panel took it away: %+v", p)
	}
}

// TestChatBeforeRecordSendsOnlyByItsOwnRecord: with no record there is no configuration
// directory whose hooks would let a send through, so only the agent's own record of its
// state does; after a reconnect, before the first snapshot, there is none yet.
func TestChatBeforeRecordSendsOnlyByItsOwnRecord(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	h.agy(agySelf(4712, proto.StateIdle, ""))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	h.p.drain()
	cs := h.a.chats["one"]
	if cs.pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", cs.pane.Send)
	}
	// As retire leaves it.
	st := h.a.statuses["one"]
	st.chatRecord, st.chatProcess = "", agentProcess{}
	st.hook, st.self, st.selfSet = false, false, false
	h.a.statuses["one"] = st
	if got := h.a.chatSendBlock("one", cs); got != view.ChatSendUnknown {
		t.Fatalf("nothing told: %v", got)
	}
	st.hook = true
	h.a.statuses["one"] = st
	if got := h.a.chatSendBlock("one", cs); got != view.ChatSendUnknown {
		t.Fatalf("a hook with no record: %v", got)
	}
	h.agy(agySelf(4712, proto.StateIdle, ""))
	if cs.path != "" || cs.pane.Send != view.ChatSendReady {
		t.Fatalf("after the snapshot: path %q, send %v", cs.path, cs.pane.Send)
	}
	// What anything in the session can say with the CLI doesn't take back a wait the
	// agent's own record told.
	h.agy(agySelf(4712, proto.StateWaiting, ""))
	h.a.applyStatus(status("one", proto.StateIdle, "", ""))
	if got := h.a.chatSendBlock("one", cs); got != view.ChatSendUnknown {
		t.Fatalf("the CLI's idle: %v", got)
	}
	h.agy(agySelf(4712, proto.StateIdle, ""))
	if got := h.a.chatSendBlock("one", cs); got != view.ChatSendReady {
		t.Fatalf("its own record again: %v", got)
	}
}

// TestChatBeforeRecordOpensInChat: with the setting on, a new agy session the user opened
// shows its Chat once the screen tells it waits for the first message (ADR-0054, 0062).
func TestChatBeforeRecordOpensInChat(t *testing.T) {
	h := chatOpenApp(t, true)
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "one"})
	if h.ChatOn("one") {
		t.Fatal("showed a Chat with nothing on offer")
	}
	h.agy(agySelf(4712, proto.StateIdle, ""))
	if !h.ChatOn("one") {
		t.Fatal("the Chat on offer didn't show")
	}
}

// TestChatBeforeRecordNotRestored: a Chat with no record has nothing to show again after
// a restart; the agent's own record offers it again.
func TestChatBeforeRecordNotRestored(t *testing.T) {
	h := chatApp(t)
	h.agy(agySelf(4712, proto.StateIdle, ""))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	if refs := h.a.chatRefs([]string{"one"}); len(refs) != 0 {
		t.Fatalf("refs %v", refs)
	}
	h.agy(agySelf(4712, proto.StateRunning, agyRecord))
	if refs := h.a.chatRefs([]string{"one"}); refs["one"] != (localstate.ChatRef{Agent: proto.AgentAgy, Path: agyRecord}) {
		t.Fatalf("refs %v", refs)
	}
}
