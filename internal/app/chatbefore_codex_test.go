package app

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// codexOptions is the catalog serve reads for a Codex pane (protocol §6.16).
var codexOptions = []proto.ChatModelOption{
	{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Efforts: []string{"low", "high", "xhigh"}},
	{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Efforts: []string{"high", "xhigh"}},
}

// codexPane is serve answering for "one"'s Codex pane: the catalog, and the model its
// status line shows, nil while it shows none. asks are the reads asked for.
type codexPane struct {
	mu      sync.Mutex
	current *proto.ChatModelSelection
	asks    []proto.ChatModelsParams
	sets    []proto.ChatModelParams
	// answer is chat.model's answer.
	answer proto.ChatModelResult
}

func (h *chatHarness) codexPane(current *proto.ChatModelSelection) *codexPane {
	cp := &codexPane{current: current}
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		cp.mu.Lock()
		defer cp.mu.Unlock()
		cp.asks = append(cp.asks, p)
		r := proto.ChatModelsResult{Models: []proto.ChatModelOption{}}
		if cp.current != nil {
			c := *cp.current
			r.Current = &c
		}
		if !p.CurrentOnly {
			r.Models = codexOptions
		}
		return r, nil
	}
	h.f.model = func(p proto.ChatModelParams) (proto.ChatModelResult, error) {
		cp.mu.Lock()
		defer cp.mu.Unlock()
		cp.sets = append(cp.sets, p)
		return cp.answer, nil
	}
	return cp
}

func (cp *codexPane) reads() []proto.ChatModelsParams {
	cp.mu.Lock()
	defer cp.mu.Unlock()
	return append([]proto.ChatModelsParams(nil), cp.asks...)
}

func (cp *codexPane) switches() []proto.ChatModelParams {
	cp.mu.Lock()
	defer cp.mu.Unlock()
	return append([]proto.ChatModelParams(nil), cp.sets...)
}

// codexSnapshot is the snapshot of "one" and "two" with a Codex of pid in "one"'s
// pane: nothing of its own, as it tells nothing before its first message.
func codexSnapshot(pid int) proto.TmuxSnapshot {
	sessions := chatSessions(proto.AgentCodex)
	sessions[0].Windows[0].Panes[0].Agent = &proto.PaneAgent{Kind: proto.AgentCodex, PID: pid}
	return proto.TmuxSnapshot{Sessions: sessions}
}

func (h *chatHarness) codex(s proto.TmuxSnapshot) {
	h.a.applyTmux(s)
	h.a.AfterFrame()
	h.p.drain()
}

func codexHookNames(record string, pid int) chana.Status {
	st := chatHook("one", proto.StateRunning, record)
	st.Params.Agent.Kind = proto.AgentCodex
	st.Origin.Agent = &proto.AgentOrigin{Kind: proto.AgentCodex, PID: pid}
	return st
}

// TestCodexBeforeRecordSendsTheFirstMessage: Codex tells nothing before its first
// message, no record nor hook (ADR-0082): its process in the pane offers the Chat with
// none, which shows the model the status line does, and sends that message by the
// server's check of the empty composer. The record its hook names then goes on from it,
// beginning with that model.
func TestCodexBeforeRecordSendsTheFirstMessage(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	sol := &proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"}
	cp := h.codexPane(sol)
	h.codex(codexSnapshot(4712))
	pane := h.a.m.Chats["one"]
	if pane == nil || !pane.Available || pane.On || pane.Agent != proto.AgentCodex || pane.Phase != view.ChatLive {
		t.Fatalf("offered %+v", pane)
	}
	if len(cp.reads()) != 0 {
		t.Fatal("read the pane of a Chat not shown")
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID != "" })
	if got := cp.reads(); len(got) != 1 || got[0] != (proto.ChatModelsParams{Session: "one", Agent: proto.AgentCodex, CurrentOnly: true}) {
		t.Fatalf("reads %+v", got)
	}
	if pane.AgentModel != (view.ChatModelState{ID: sol.ID, Name: sol.Name, Effort: sol.Effort}) || len(pane.ModelOptions) != 0 {
		t.Fatalf("model %+v, options %v", pane.AgentModel, pane.ModelOptions)
	}
	// Snapshots go on telling the same process: nothing starts over, nor reads again.
	cs := h.a.chats["one"]
	generation := cs.generation
	h.codex(codexSnapshot(4712))
	if cs.generation != generation || len(cp.reads()) != 1 || len(h.f.subscribes()) != 0 {
		t.Fatalf("generation %d of %d, reads %d, subscribed %v", cs.generation, generation, len(cp.reads()), h.f.subscribes())
	}
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", pane.Send)
	}
	h.sendViaServe(t, pane, "hello", false)
	want := []proto.ChatSendParams{{Session: "one", Agent: proto.AgentCodex, Text: "hello"}}
	if got := h.f.sendCalls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sends %+v, want %+v", got, want)
	}
	if ct.input() != "" || len(h.f.readyChecks()) != 0 {
		t.Fatalf("terminal input %q, ready calls %v", ct.input(), h.f.readyChecks())
	}
	// Its hook names the record, from the codex process under the pane's.
	h.a.applyStatus(codexHookNames(codexChatRecord, 100))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	if cs.path != codexChatRecord || cs.generation != generation || cs.base != pane.AgentModel || pane.AgentModel.ID != sol.ID {
		t.Fatalf("path %q, generation %d of %d, base %+v, model %+v", cs.path, cs.generation, generation, cs.base, pane.AgentModel)
	}
	if sub := h.f.subscribes()[0]; sub.Agent != proto.AgentCodex || sub.Path != codexChatRecord || sub.After != nil {
		t.Fatalf("subscribed %+v", sub)
	}
	// The record tells of the conversation now, and the pane's process no longer offers
	// one with none.
	h.codex(codexSnapshot(4712))
	if cs.path != codexChatRecord || len(cp.reads()) != 1 {
		t.Fatalf("path %q, reads %d", cs.path, len(cp.reads()))
	}
}

// TestCodexBeforeRecordSwitchesModel: the picker reads the catalog by pane and switches
// with no record to wait for: serve reads the status line after (ADR-0082). What it shows
// is the model; one other than asked for, Codex turning it down, says it did not switch.
// A status line with no model in it leaves what was asked for.
func TestCodexBeforeRecordSwitchesModel(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	sol := &proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"}
	cp := h.codexPane(sol)
	h.codex(codexSnapshot(4712))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID != "" })
	pane.Draft = "review the plan"
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return len(pane.ModelOptions) == 2 && !pane.ModelsLoading })
	if got := cp.reads(); got[len(got)-1] != (proto.ChatModelsParams{Session: "one", Agent: proto.AgentCodex}) {
		t.Fatalf("reads %+v", got)
	}
	cs := h.a.chats["one"]

	choose := func(id, effort string, answer proto.ChatModelResult) {
		t.Helper()
		cp.mu.Lock()
		cp.answer = answer
		cp.mu.Unlock()
		n := len(cp.switches())
		h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: id, Name: effort})
		until(t, h.p.drain, func() bool { return len(cp.switches()) == n+1 && !cs.send.busy })
		h.a.AfterFrame()
		if got := cp.switches()[n]; got != (proto.ChatModelParams{Session: "one", Agent: proto.AgentCodex, Model: id, Effort: effort}) {
			t.Fatalf("switched %+v", got)
		}
	}
	// Not in the catalog, or a level it doesn't have: nothing goes.
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "gpt-6.2-sol", Name: "low"})
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "gpt-9", Name: "high"})
	h.p.drain()
	if len(cp.switches()) != 0 || cs.send.busy {
		t.Fatalf("switched %+v", cp.switches())
	}

	sol2 := proto.ChatModelSelection{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Effort: "xhigh"}
	choose("gpt-6.2-sol", "xhigh", proto.ChatModelResult{Sent: true, Pasted: true, Command: "/model gpt-6.2-sol --reasoning=xhigh", Current: &sol2})
	if pane.AgentModel != (view.ChatModelState{ID: sol2.ID, Name: sol2.Name, Effort: sol2.Effort}) || cs.send.refused != view.ChatSendReady {
		t.Fatalf("model %+v, refused %v", pane.AgentModel, cs.send.refused)
	}
	if cs.send.switching != "" || pane.Draft != "review the plan" || pane.Sent != 0 || len(h.f.readyChecks()) != 0 {
		t.Fatalf("waits for %q, draft %q, sent %d, PTY checks %v", cs.send.switching, pane.Draft, pane.Sent, h.f.readyChecks())
	}

	// Codex turned it down: the status line still shows the model before.
	choose("gpt-6.1-sol", "low", proto.ChatModelResult{Sent: true, Pasted: true, Command: "/model gpt-6.1-sol --reasoning=low", Current: &sol2})
	if pane.AgentModel.ID != sol2.ID || pane.AgentModel.Effort != "xhigh" || cs.send.refused != view.ChatSendSwitchLost {
		t.Fatalf("model %+v, refused %v", pane.AgentModel, cs.send.refused)
	}

	// No model on the status line: what was asked for, by the catalog's name.
	choose("gpt-6.1-sol", "low", proto.ChatModelResult{Sent: true, Pasted: true, Command: "/model gpt-6.1-sol --reasoning=low"})
	if pane.AgentModel != (view.ChatModelState{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "low"}) || cs.send.refused != view.ChatSendReady {
		t.Fatalf("model %+v, refused %v", pane.AgentModel, cs.send.refused)
	}

	// The composer had a draft: refused as a send is, the model as it was.
	choose("gpt-6.2-sol", "high", proto.ChatModelResult{Reason: proto.ChatReadyDraft})
	if pane.AgentModel.ID != "gpt-6.1-sol" || cs.send.refused != view.ChatSendComposer {
		t.Fatalf("model %+v, refused %v", pane.AgentModel, cs.send.refused)
	}
}

// TestCodexBeforeRecordGoesWithItsProcess: the Chat offered by a process alone goes
// with it, as no status ends it; another Codex in the pane is another conversation that
// hasn't begun, whose model is read again.
func TestCodexBeforeRecordGoesWithItsProcess(t *testing.T) {
	h := chatApp(t)
	cp := h.codexPane(&proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"})
	h.codex(codexSnapshot(4712))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID != "" })
	cs := h.a.chats["one"]
	generation := cs.generation

	cp.mu.Lock()
	cp.current = &proto.ChatModelSelection{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Effort: "xhigh"}
	cp.mu.Unlock()
	h.codex(codexSnapshot(4800))
	if h.a.chats["one"] != cs || cs.generation == generation || cs.proc != (agentProcess{proto.AgentCodex, 4800}) || !pane.Available {
		t.Fatalf("another process: generation %d of %d, proc %v, pane %+v", cs.generation, generation, cs.proc, pane)
	}
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID == "gpt-6.2-sol" })
	if len(cp.reads()) != 2 {
		t.Fatalf("reads %+v", cp.reads())
	}

	// The shell again: the Chat stays for the user to read, and offers nothing.
	s := codexSnapshot(4800)
	s.Sessions[0].Windows[0].Panes[0].Agent = nil
	h.codex(s)
	if pane.Available || h.a.chats["one"] == nil || pane.Send != view.ChatSendEnded {
		t.Fatalf("gone: available %v, send %v", pane.Available, pane.Send)
	}
	// Off the Chat, it goes.
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	if h.a.chats["one"] != nil {
		t.Fatal("kept a Chat nothing offers")
	}
	// Not shown, a Codex's Chat is offered with no read of its pane.
	h.codex(codexSnapshot(4900))
	if h.a.m.Chats["one"] == nil || !h.a.m.Chats["one"].Available || len(cp.reads()) != 2 {
		t.Fatalf("offered %+v, reads %d", h.a.m.Chats["one"], len(cp.reads()))
	}
}

// TestCodexBeforeRecordRetriesTheStatusLine: a TUI not drawn yet shows no model; a
// status line with none in it never does. The read goes again a few times, no more.
func TestCodexBeforeRecordRetriesTheStatusLine(t *testing.T) {
	h := chatApp(t)
	now := time.Unix(1_800_000_000, 0)
	h.a.now = func() time.Time { return now }
	cp := h.codexPane(nil)
	h.codex(codexSnapshot(4712))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return len(cp.reads()) == 1 && !h.a.chats["one"].paneModel.busy })
	h.a.AfterFrame()
	h.p.drain()
	if len(cp.reads()) != 1 {
		t.Fatalf("read again at once: %d", len(cp.reads()))
	}
	for want := 2; want <= paneModelTries; want++ {
		now = now.Add(paneModelRetry)
		h.fireTimers()
		h.a.AfterFrame()
		until(t, h.p.drain, func() bool { return len(cp.reads()) == want && !h.a.chats["one"].paneModel.busy })
	}
	now = now.Add(paneModelRetry)
	h.fireTimers()
	h.a.AfterFrame()
	h.p.drain()
	if len(cp.reads()) != paneModelTries || pane.AgentModel.ID != "" {
		t.Fatalf("reads %d, model %+v", len(cp.reads()), pane.AgentModel)
	}
	// The picker reads it with the catalog all the same.
	cp.mu.Lock()
	cp.current = &proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"}
	cp.mu.Unlock()
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID == "gpt-6.1-sol" && len(pane.ModelOptions) == 2 })
}

// TestCodexResumedSessionReadsItsRecord: a session made to resume a conversation reads
// that one's record before the first message names it, as Codex then names none
// (ADR-0082). Another process in the pane isn't resuming it.
func TestCodexResumedSessionReadsItsRecord(t *testing.T) {
	h := chatApp(t)
	cp := h.codexPane(nil)
	const id = "019a65de-02c0-7890-9012-345678901234"
	h.a.history = []proto.AgentSession{{Agent: proto.AgentCodex, ID: id, CWD: "/home/u/proj", TranscriptPath: codexChatRecord}}
	h.a.noteResumed("one", proto.AgentCodex, id)
	h.codex(codexSnapshot(4712))
	cs := h.a.chats["one"]
	if cs == nil || cs.path != codexChatRecord || !cs.pane.Available {
		t.Fatalf("chat %+v", cs)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	if sub := h.f.subscribes()[0]; sub.Path != codexChatRecord {
		t.Fatalf("subscribed %+v", sub)
	}
	if len(cp.reads()) != 0 {
		t.Fatalf("read the pane of a record: %+v", cp.reads())
	}
	h.codex(codexSnapshot(4712))
	if cs.path != codexChatRecord || len(h.f.subscribes()) != 1 {
		t.Fatalf("path %q, subscribed %v", cs.path, h.f.subscribes())
	}
	// Codex quit and another started: a conversation that hasn't begun.
	h.codex(codexSnapshot(4800))
	if cs.path != "" || cs.proc != (agentProcess{proto.AgentCodex, 4800}) || !cs.pane.Available {
		t.Fatalf("another process: path %q, proc %v", cs.path, cs.proc)
	}
	if _, ok := h.a.resumed["one"]; ok {
		t.Fatal("kept the resumed record for another process")
	}
	// A conversation of another agent, or none known, keeps nothing.
	h.a.noteResumed("two", proto.AgentClaude, id)
	h.a.noteResumed("two", proto.AgentCodex, "019a65de-0000-7000-8000-000000000000")
	if len(h.a.resumed) != 0 {
		t.Fatalf("resumed %+v", h.a.resumed)
	}
}

// codexSelf is a snapshot of "one"'s Codex of pid telling its state and record, as serve
// reads them from the record once there is one (protocol §6.5).
func codexSelf(pid int, record string) proto.TmuxSnapshot {
	s := codexSnapshot(pid)
	s.Sessions[0].Windows[0].Panes[0].Agent = &proto.PaneAgent{Kind: proto.AgentCodex, PID: pid, State: proto.StateIdle,
		SessionID: "019a65de-02c0-7890-9012-345678901234", TranscriptPath: record}
	return s
}

// TestCodexAnotherProcessDropsTheRecordBefore: a Codex that quit, and another started in
// its pane, with no snapshot of the shell between: the record and state told of the one
// before are not this one's, and no send goes by them to it (ADR-0082). A hook of the new
// one, which can come before a snapshot shows it, stays.
func TestCodexAnotherProcessDropsTheRecordBefore(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	now := time.Unix(1_800_000_000, 0)
	h.a.now = func() time.Time { return now }
	h.codexPane(nil)
	h.codex(codexSelf(4712, codexChatRecord))
	cs := h.a.chats["one"]
	if cs == nil || cs.path != codexChatRecord || h.a.statuses["one"].chatRecord != codexChatRecord {
		t.Fatalf("chat %+v", cs)
	}
	now = now.Add(time.Second)
	h.codex(codexSnapshot(9000))
	if _, ok := h.a.statuses["one"]; ok {
		t.Fatalf("kept the status of the process before: %+v", h.a.statuses["one"])
	}
	if cs.path != "" || cs.proc != (agentProcess{proto.AgentCodex, 9000}) || !cs.pane.Available || cs.pane.Send != view.ChatSendReady {
		t.Fatalf("path %q, proc %v, available %v, send %v", cs.path, cs.proc, cs.pane.Available, cs.pane.Send)
	}

	// The new process's hook came first: it stays, and so does the Chat on its record.
	h = chatApp(t)
	h.a.now = func() time.Time { return now }
	h.codex(codexSelf(4712, codexChatRecord))
	now = now.Add(time.Second)
	next := "/home/u/.codex/sessions/2026/11/09/rollout-2026-11-09T09-05-00-019a65de-0000-7000-8000-000000000001.jsonl"
	h.a.applyStatus(codexHookNames(next, 9001))
	now = now.Add(time.Second)
	h.codex(codexSnapshot(9000))
	if st := h.a.statuses["one"]; st.chatRecord != next || h.a.chats["one"].path != next {
		t.Fatalf("status %+v, path %q", st, h.a.chats["one"].path)
	}
}

// TestCodexAnotherProcessWithARecordStartsOver: the Chat offered for one process doesn't
// go on into a record another's snapshot names: a send on its way to the one before goes.
func TestCodexAnotherProcessWithARecordStartsOver(t *testing.T) {
	h := chatApp(t)
	h.codexPane(&proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"})
	h.codex(codexSnapshot(4712))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID != "" })
	cs := h.a.chats["one"]
	cs.send.busy = true
	gen := cs.send.gen
	h.codex(codexSelf(9000, codexChatRecord))
	if cs.path != codexChatRecord || cs.send.gen == gen || cs.send.busy || cs.base.ID != "" {
		t.Fatalf("path %q, send %d of %d, busy %v, base %+v", cs.path, cs.send.gen, gen, cs.send.busy, cs.base)
	}
}

// TestCodexSwitchWaitingItsTurnGoesWithItsProcess: a switch queued behind another call
// doesn't go once another process is the pane's: serve knows nothing of the one chosen for.
func TestCodexSwitchWaitingItsTurnGoesWithItsProcess(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	cp := h.codexPane(&proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"})
	gate, asked := make(chan struct{}), make(chan struct{}, 1)
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	h.f.mu.Lock()
	models := h.f.models
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		if p.Session == "two" {
			asked <- struct{}{}
			<-gate
		}
		return models(p)
	}
	h.f.mu.Unlock()
	h.codex(codexSnapshot(4712))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID != "" })
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return len(pane.ModelOptions) == 2 && !pane.ModelsLoading })
	// "two"'s read holds the queue.
	h.a.readPaneModel(h.c, "two", h.a.chats["two"], false)
	<-asked
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "gpt-6.2-sol", Name: "xhigh"})
	cs := h.a.chats["one"]
	if !cs.send.busy || cs.paneModel.switching == 0 {
		t.Fatal("no switch on its way")
	}
	h.codex(codexSnapshot(9000))
	release()
	until(t, h.p.drain, func() bool { return !cs.send.busy && len(cp.reads()) >= 3 })
	h.p.drain()
	if got := cp.switches(); len(got) != 0 {
		t.Fatalf("switched another process: %+v", got)
	}
}

// TestCodexLateReadsLeaveTheRecord: the record named while the picker's read is on its
// way: its wait ends, and what it brings back is not the record's Chat's.
func TestCodexLateReadsLeaveTheRecord(t *testing.T) {
	h := chatApp(t)
	cp := h.codexPane(&proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"})
	gate, asked := make(chan struct{}), make(chan struct{}, 1)
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	h.f.mu.Lock()
	models := h.f.models
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		if !p.CurrentOnly && p.SubscriptionID == "" {
			asked <- struct{}{}
			<-gate
			return models(p)
		}
		if p.SubscriptionID != "" {
			return proto.ChatModelsResult{Models: []proto.ChatModelOption{}}, nil
		}
		return models(p)
	}
	h.f.mu.Unlock()
	h.codex(codexSnapshot(4712))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID != "" })
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	<-asked
	if !pane.ModelsLoading {
		t.Fatal("not loading")
	}
	// Its hook names the record, from the process under the pane's.
	h.a.applyStatus(codexHookNames(codexChatRecord, 100))
	h.a.AfterFrame()
	h.p.drain()
	if pane.ModelsLoading {
		t.Fatal("the picker still waits for the pane's read")
	}
	release()
	until(t, h.p.drain, func() bool { return len(cp.reads()) == 2 })
	h.p.drain()
	if len(pane.ModelOptions) != 0 || pane.ModelsLoading {
		t.Fatalf("options %v, loading %v", pane.ModelOptions, pane.ModelsLoading)
	}
}

// TestCodexSwitchStaysOnItsWayToTheTerminal: the terminal shown while serve switches:
// what goes to the pane goes from serve, which holds the pane until it's done, and
// nothing can go from the Chat meanwhile.
func TestCodexSwitchStaysOnItsWayToTheTerminal(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	cp := h.codexPane(&proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"})
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	h.f.mu.Lock()
	model := h.f.model
	h.f.model = func(p proto.ChatModelParams) (proto.ChatModelResult, error) {
		<-gate
		return model(p)
	}
	h.f.mu.Unlock()
	cp.answer = proto.ChatModelResult{Sent: true, Pasted: true, Command: "/model gpt-6.2-sol --reasoning=xhigh",
		Current: &proto.ChatModelSelection{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Effort: "xhigh"}}
	h.codex(codexSnapshot(4712))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID != "" })
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return len(pane.ModelOptions) == 2 && !pane.ModelsLoading })
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "gpt-6.2-sol", Name: "xhigh"})
	cs := h.a.chats["one"]
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	if !cs.send.busy {
		t.Fatal("the switch was forgotten")
	}
	release()
	until(t, h.p.drain, func() bool { return !cs.send.busy })
	if pane.AgentModel.ID != "gpt-6.2-sol" {
		t.Fatalf("model %+v", pane.AgentModel)
	}
}

// TestCodexStateWithNoRecordOffersNothing: only the pane offers Codex's Chat with no
// record; a state told with none is no conversation that hasn't begun.
func TestCodexStateWithNoRecordOffersNothing(t *testing.T) {
	h := chatApp(t)
	s := codexSnapshot(4712)
	s.Sessions[0].Windows[0].Panes[0].Agent.State = proto.StateIdle
	h.codex(s)
	if h.a.m.Chats["one"] != nil {
		t.Fatalf("offered %+v", h.a.m.Chats["one"])
	}
}

// TestCodexResumedRecordEnds: the record a session was made to resume is its first Codex
// process's, in that instance of the session, until it names one; the Chat that process
// alone offered goes with it.
func TestCodexResumedRecordEnds(t *testing.T) {
	const id = "019a65de-02c0-7890-9012-345678901234"
	resumed := func(t *testing.T) *chatHarness {
		h := chatApp(t)
		h.codexPane(nil)
		h.a.history = []proto.AgentSession{{Agent: proto.AgentCodex, ID: id, CWD: "/home/u/proj", TranscriptPath: codexChatRecord}}
		h.a.noteResumed("one", proto.AgentCodex, id)
		if _, ok := h.a.resumed["one"]; !ok {
			t.Fatal("not noted")
		}
		return h
	}
	t.Run("another session of the name", func(t *testing.T) {
		h := resumed(t)
		s := codexSnapshot(4712)
		s.Sessions[0].Windows[0].Panes[0].Agent = nil
		h.codex(s)
		s = codexSnapshot(4712)
		s.Sessions[0].ID = "$9"
		h.codex(s)
		if cs := h.a.chats["one"]; cs == nil || cs.path != "" {
			t.Fatalf("chat %+v", cs)
		}
	})
	t.Run("named its record", func(t *testing.T) {
		h := resumed(t)
		h.codex(codexSelf(4712, codexChatRecord))
		if _, ok := h.a.resumed["one"]; ok {
			t.Fatal("kept it once named")
		}
		h.codex(codexSnapshot(9000))
		if cs := h.a.chats["one"]; cs == nil || cs.path != "" {
			t.Fatalf("chat %+v", cs)
		}
	})
	t.Run("its process went", func(t *testing.T) {
		h := resumed(t)
		h.codex(codexSnapshot(4712))
		cs := h.a.chats["one"]
		if cs == nil || cs.path != codexChatRecord || !cs.pane.Available {
			t.Fatalf("chat %+v", cs)
		}
		s := codexSnapshot(4712)
		s.Sessions[0].Windows[0].Panes[0].Agent = nil
		h.codex(s)
		if cs.pane.Available || len(h.a.resumed) != 0 {
			t.Fatalf("available %v, resumed %+v", cs.pane.Available, h.a.resumed)
		}
	})
	t.Run("not the agent's layout", func(t *testing.T) {
		h := chatApp(t)
		h.a.history = []proto.AgentSession{{Agent: proto.AgentCodex, ID: id, TranscriptPath: "/home/u/.codex/sessions/arbitrary/rollout-test.jsonl"}}
		h.a.noteResumed("one", proto.AgentCodex, id)
		if len(h.a.resumed) != 0 {
			t.Fatalf("resumed %+v", h.a.resumed)
		}
	})
}

// TestCodexAnotherProcessByAWrapper: a hook of a Codex under a wrapper names a process
// no snapshot does: its status was the one before's once older than a hook can come
// before a snapshot shows its process. Nothing on its way from the Chat goes to the new
// one, its hook come first or not.
func TestCodexAnotherProcessByAWrapper(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	now := time.Unix(1_800_000_000, 0)
	h.a.now = func() time.Time { return now }
	h.codexPane(nil)
	h.codex(codexSnapshot(4712))
	h.a.applyStatus(codexHookNames(codexChatRecord, 100))
	now = now.Add(time.Minute)
	h.codex(codexSnapshot(9000))
	cs := h.a.chats["one"]
	if _, ok := h.a.statuses["one"]; ok || cs.path != "" || cs.proc != (agentProcess{proto.AgentCodex, 9000}) {
		t.Fatalf("status %+v, path %q, proc %v", h.a.statuses["one"], cs.path, cs.proc)
	}

	// The new one's hook comes first, a send to the one before still on its way.
	h = chatApp(t)
	h.a.now = func() time.Time { return now }
	h.codexPane(nil)
	h.codex(codexSnapshot(4712))
	cs = h.a.chats["one"]
	cs.send.busy = true
	gen := cs.send.gen
	h.a.applyStatus(codexHookNames(codexChatRecord, 9001))
	if cs.path != codexChatRecord || !cs.send.busy {
		t.Fatalf("path %q, busy %v", cs.path, cs.send.busy)
	}
	now = now.Add(time.Second)
	h.codex(codexSnapshot(9000))
	if cs.send.busy || cs.send.gen == gen || cs.path != codexChatRecord || h.a.statuses["one"].chatRecord != codexChatRecord {
		t.Fatalf("busy %v, send %d of %d, path %q, status %+v", cs.send.busy, cs.send.gen, gen, cs.path, h.a.statuses["one"])
	}
}

// TestCodexSwitchForgottenLeavesNoWayThrough: a switch the Chat forgot, as closing its
// tab does, doesn't keep the next send going on into the terminal.
func TestCodexSwitchForgottenLeavesNoWayThrough(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	h.codexPane(&proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high"})
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	h.f.mu.Lock()
	model := h.f.model
	h.f.model = func(p proto.ChatModelParams) (proto.ChatModelResult, error) {
		<-gate
		return model(p)
	}
	h.f.mu.Unlock()
	h.codex(codexSnapshot(4712))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID != "" })
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return len(pane.ModelOptions) == 2 && !pane.ModelsLoading })
	h.a.do(view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: "gpt-6.2-sol", Name: "xhigh"})
	cs := h.a.chats["one"]
	h.a.chatSendForget(cs)
	release()
	until(t, h.p.drain, func() bool { return cs.paneModel.switching == 0 })
	// A send of the Chat's own on its way: the terminal shown, it goes.
	cs.send.busy = true
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	if cs.send.busy {
		t.Fatal("a send went on into the terminal shown")
	}
}

// TestCodexResumedRecordInstance: the record resumed is that instance's of the session,
// and goes once a hook names one.
func TestCodexResumedRecordInstance(t *testing.T) {
	const id = "019a65de-02c0-7890-9012-345678901234"
	resumed := func(t *testing.T) *chatHarness {
		h := chatApp(t)
		h.codexPane(nil)
		h.a.history = []proto.AgentSession{{Agent: proto.AgentCodex, ID: id, CWD: "/home/u/proj", TranscriptPath: codexChatRecord}}
		h.a.noteResumed("one", proto.AgentCodex, id)
		return h
	}
	t.Run("made again at the same ID", func(t *testing.T) {
		h := resumed(t)
		s := codexSnapshot(4712)
		s.Sessions[0].Windows[0].Panes[0].Agent = nil
		s.Sessions[0].Created = "1800000000"
		h.codex(s)
		s = codexSnapshot(4712)
		s.Sessions[0].Created = "1800000100"
		h.codex(s)
		if cs := h.a.chats["one"]; cs == nil || cs.path != "" {
			t.Fatalf("chat %+v", cs)
		}
	})
	t.Run("a hook names its record", func(t *testing.T) {
		h := resumed(t)
		h.codex(codexSnapshot(4712))
		h.a.applyStatus(codexHookNames(codexChatRecord, 100))
		if _, ok := h.a.resumed["one"]; ok {
			t.Fatal("kept it once a hook named one")
		}
	})
}
