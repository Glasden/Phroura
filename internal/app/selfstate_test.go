package app

import (
	"reflect"
	"testing"
	"time"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// selfAgent is "one"'s agent as channel B reads its own record (protocol §6.5).
func selfAgent(state, file string) proto.PaneAgent {
	return proto.PaneAgent{Kind: proto.AgentClaude, PID: 4712, State: state, SessionID: "8f3c2a", TranscriptPath: file}
}

// selfSnapshot is the tmux snapshot of "one" and "two" with what "one"'s agent says.
func selfSnapshot(ag proto.PaneAgent) proto.TmuxSnapshot {
	sessions := chatSessions(proto.AgentClaude)
	sessions[0].Windows[0].Panes[0].Agent = &ag
	return proto.TmuxSnapshot{Sessions: sessions}
}

func rowState(a *App, name string) (state widget.SessionState) {
	a.editSession(name, func(row *widget.Session) { state = row.State })
	return state
}

func TestHookStateSnapshotOffersCodexChatWithoutNotification(t *testing.T) {
	for _, kind := range []string{proto.AgentCodex, proto.AgentPi} {
		t.Run(kind, func(t *testing.T) {
			h := chatApp(t)
			h.term(t, "one")
			h.p.focused = false
			ag := proto.PaneAgent{Kind: kind, PID: 4712, State: proto.StateIdle, SessionID: "conversation"}
			if kind == proto.AgentCodex {
				ag.TranscriptPath = codexChatRecord
			}
			h.a.applyTmux(selfSnapshot(ag))
			st := h.a.statuses["one"]
			if st.kind != kind || st.state != proto.StateIdle || st.id != ag.SessionID || rowState(h.a, "one") != widget.SessionIdle {
				t.Fatal("snapshot did not establish the agent state and identity")
			}
			chat := h.a.m.Chats["one"]
			if kind == proto.AgentCodex && (chat == nil || !chat.Available || chat.On || st.chatRecord != codexChatRecord) {
				t.Fatal("Codex snapshot did not offer its Chat")
			}
			if kind == proto.AgentPi && chat != nil && chat.Available {
				t.Fatal("pi snapshot offered a Chat")
			}
			h.a.applyTmux(selfSnapshot(ag))
			if len(h.p.notifications) != 0 {
				t.Fatal("snapshot sent a system notification")
			}
		})
	}
}

// TestSelfStateOffersAChatWithNoHook: after a restart no hook has told of the sessions
// that sit idle, and the agents' own records do, in the first snapshot (ADR-0034): the
// row shows what the agent is doing, its Chat is on offer, and it can send, with no hook
// set up at all, as the record tells of the prompts.
func TestSelfStateOffersAChatWithNoHook(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	h.p.focused = false
	h.a.applyTmux(selfSnapshot(selfAgent(proto.StateWaiting, chatRecord)))
	pane := h.a.m.Chats["one"]
	if pane == nil || !pane.Available || pane.On {
		t.Fatalf("offered %+v", pane)
	}
	if got := rowState(h.a, "one"); got != widget.SessionWaiting {
		t.Fatalf("row %v", got)
	}
	// Told to no one: a hook that follows is the first to say so.
	if len(h.p.notifications) != 0 {
		t.Fatalf("the record notified: %v", h.p.notifications)
	}
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	if len(h.p.notifications) != 1 {
		t.Fatalf("%d notifications of the wait its hook told", len(h.p.notifications))
	}
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	if len(h.p.notifications) != 1 {
		t.Fatal("told twice")
	}

	h.a.applyTmux(selfSnapshot(selfAgent(proto.StateIdle, chatRecord)))
	if got := rowState(h.a, "one"); got != widget.SessionIdle {
		t.Fatalf("row after the wait %v", got)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	h.p.drain()
	if h.a.setup != nil && h.a.setup.report != nil {
		t.Fatal("the test means no setup report")
	}
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", pane.Send)
	}
}

// TestSelfStateTellsWhatNoHookDoes: Esc at a prompt, a turn interrupted and a tool running
// after its approval send no hook, and left the session waiting or running for good. The
// agent's record tells them.
func TestSelfStateTellsWhatNoHookDoes(t *testing.T) {
	h, pane, _ := chatSending(t)
	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	step := func(what string, apply func(), want view.ChatSend) {
		t.Helper()
		now = now.Add(time.Second)
		apply()
		h.a.AfterFrame()
		h.p.drain()
		if pane.Send != want {
			t.Fatalf("%s: send %v, want %v", what, pane.Send, want)
		}
	}
	self := func(state string) func() {
		return func() { h.a.applySelf("one", selfAgent(state, chatRecord), now) }
	}
	hook := func(state string) func() {
		return func() { h.a.applyStatus(chatHook("one", state, chatRecord)) }
	}
	step("PermissionRequest", hook(proto.StateWaiting), view.ChatSendWaiting)
	step("approved, the tool runs", self(proto.StateRunning), view.ChatSendRunning)
	step("another prompt", hook(proto.StateWaiting), view.ChatSendWaiting)
	step("Esc", self(proto.StateIdle), view.ChatSendReady)
	step("a turn", hook(proto.StateRunning), view.ChatSendRunning)
	step("interrupted", self(proto.StateIdle), view.ChatSendReady)
	step("the TUI's own dialog", self(proto.StateWaiting), view.ChatSendWaiting)
	step("closed", self(proto.StateIdle), view.ChatSendReady)
	// The two waits their hooks told, and nothing of what the record did.
	if len(h.p.notifications) != 2 {
		t.Fatalf("%d notifications", len(h.p.notifications))
	}
}

// TestSelfStateOlderThanAHookIsNotTaken: a hook takes some 300 ms to reach the terminal,
// and a read asked for before it came can tell of the time before it.
func TestSelfStateOlderThanAHookIsNotTaken(t *testing.T) {
	h, pane, _ := chatSending(t)
	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	asked := now.Add(-100 * time.Millisecond)
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	if h.a.applySelf("one", selfAgent(proto.StateRunning, chatRecord), asked) {
		t.Fatal("took what was read before the hook came")
	}
	h.a.AfterFrame()
	if pane.Send != view.ChatSendWaiting {
		t.Fatalf("send %v", pane.Send)
	}
	// What failed is idle after, and stays failed.
	failed := chatHook("one", proto.StateError, chatRecord)
	h.a.applyStatus(failed)
	now = now.Add(time.Second)
	h.a.applySelf("one", selfAgent(proto.StateIdle, chatRecord), now)
	if st := h.a.statuses["one"]; st.state != proto.StateError || !st.self {
		t.Fatalf("status %+v", st)
	}
}

// TestSelfStateKeepsTheRecordItHas: the same conversation by another spelling of its
// path, as with a configuration directory behind a link, is not another record: going
// between the two would start the Chat over at every read.
func TestSelfStateKeepsTheRecordItHas(t *testing.T) {
	h := chatApp(t)
	h.shown(t)
	subs := len(h.f.subscribes())
	linked := "/data/claude/projects/-home-u-proj/8f3c2a.jsonl"
	h.a.applySelf("one", selfAgent(proto.StateIdle, linked), time.Now())
	h.a.AfterFrame()
	h.p.drain()
	cs := h.a.chats["one"]
	if cs.path != chatRecord || len(h.f.subscribes()) != subs || h.a.statuses["one"].chatRecord != chatRecord {
		t.Fatalf("path %q, %d subscriptions, record %q", cs.path, len(h.f.subscribes()), h.a.statuses["one"].chatRecord)
	}
	// Another conversation is another record, as after /clear.
	other := selfAgent(proto.StateIdle, chatOther)
	other.SessionID = "9d4e1b"
	h.a.applySelf("one", other, time.Now())
	if cs.path != chatOther {
		t.Fatalf("path %q after /clear", cs.path)
	}
}

func TestSelfWithoutStateUpdatesOnlyIdentity(t *testing.T) {
	for _, self := range []bool{false, true} {
		t.Run(map[bool]string{false: "hook", true: "self"}[self], func(t *testing.T) {
			h := chatApp(t)
			h.shown(t)
			now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
			h.a.now = func() time.Time { return now }
			h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
			if self {
				h.a.applySelf("one", selfAgent(proto.StateRunning, chatRecord), now)
			}
			before, row := h.a.statuses["one"], h.a.row(t, "one")
			notifications := len(h.p.notifications)
			ag := selfAgent("", chatOther)
			ag.SessionID, ag.PID = "9d4e1b", 4812
			if !h.a.applySelf("one", ag, now.Add(time.Second)) {
				t.Fatal("identity change was ignored")
			}
			want := before
			want.id, want.chatRecord, want.chatProcess = ag.SessionID, chatOther, agentProcess{ag.Kind, ag.PID}
			if got := h.a.statuses["one"]; !reflect.DeepEqual(got, want) {
				t.Fatalf("status = %+v, want %+v", got, want)
			}
			if got := h.a.row(t, "one"); !reflect.DeepEqual(got, row) || len(h.p.notifications) != notifications {
				t.Fatal("identity-only self report changed the row or notified")
			}
			if cs := h.a.chats["one"]; cs.path != chatOther {
				t.Fatalf("Chat record = %q, want %q", cs.path, chatOther)
			}
			if h.a.applySelf("one", ag, now.Add(2*time.Second)) {
				t.Fatal("unchanged identity was reported as a change")
			}
		})
	}
}

func TestSelfWithoutStateDoesNotCreateStatus(t *testing.T) {
	for _, fields := range []string{"id", "record", "both"} {
		t.Run(fields, func(t *testing.T) {
			h := chatApp(t)
			ag := selfAgent("", chatRecord)
			if fields == "id" {
				ag.TranscriptPath = ""
			} else if fields == "record" {
				ag.SessionID = ""
			}
			row := h.a.row(t, "one")
			if h.a.applySelf("one", ag, time.Now()) {
				t.Fatal("identity-only self report created a status")
			}
			if _, ok := h.a.statuses["one"]; ok || h.a.chats["one"] != nil {
				t.Fatal("identity-only self report created an entry or a Chat")
			}
			if got := h.a.row(t, "one"); !reflect.DeepEqual(got, row) || len(h.p.notifications) != 0 {
				t.Fatal("identity-only self report changed the row or notified")
			}
		})
	}
}

// TestSelfStateGoneWithItsAgent: a record read as its agent was going can tell of it
// again after the hook said that it ended. The snapshot without the agent takes it back,
// and the Chat with it.
func TestSelfStateGoneWithItsAgent(t *testing.T) {
	h := chatApp(t)
	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	h.a.applyTmux(selfSnapshot(selfAgent(proto.StateIdle, chatRecord)))
	h.a.applyStatus(chatHook("one", proto.StateEnded, chatRecord))
	if h.a.m.Chats["one"] != nil {
		t.Fatal("the Chat outlived its agent")
	}
	h.a.applyTmux(selfSnapshot(selfAgent(proto.StateIdle, chatRecord)))
	if h.a.m.Chats["one"] == nil {
		t.Fatal("the test means the record to tell of the agent again")
	}
	gone := chatSessions(proto.AgentClaude)
	gone[0].Windows[0].Panes[0].Agent = nil
	now = now.Add(statusGrace + time.Second)
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: gone})
	if _, ok := h.a.statuses["one"]; ok || h.a.m.Chats["one"] != nil {
		t.Fatalf("status %v, Chat %v", ok, h.a.m.Chats["one"])
	}
}

// TestChatReadsTheRecordWhileNothingIsTold: a Chat that shows with nothing told of its
// agent, as one restored after a restart, asks the server at once, and stops as the
// agent's record told that there is nothing to look for.
func TestChatReadsTheRecordWhileNothingIsTold(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	h.f.answerPrompt(proto.ChatPromptResult{Last: 12, Cols: 120, Rows: 40, Agent: &proto.PaneAgent{
		Kind: proto.AgentClaude, PID: 4712, State: proto.StateIdle, SessionID: "8f3c2a", TranscriptPath: chatRecord}})
	h.a.chatNote("one", proto.AgentClaude, chatRecord, agentProcess{}, false, "")
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 1 && pane.Send == view.ChatSendReady })
	h.a.AfterFrame()
	h.p.drain()
	if n := len(h.promptTimers()); n != 0 || h.a.chats["one"].prompt.on {
		t.Fatalf("%d reads to come with the agent idle by its record", n)
	}
}

// TestChatPromptOfADialogNoHookTells: the TUI's own dialogs send no hook. The record says
// that the agent waits, and the dialog shows in the Chat as a prompt does; closed with
// Esc, the record says idle and it goes at once, with no second read to make sure.
func TestChatPromptOfADialogNoHookTells(t *testing.T) {
	h, pane, ct := chatSending(t)
	// At the size of the terminal that shows it.
	first := 2
	waiting := proto.ChatPromptResult{Open: true, First: &first, Last: 20, Cols: 80, Rows: 24}
	waiting.Agent = &proto.PaneAgent{Kind: proto.AgentClaude, PID: 4712, State: proto.StateWaiting, SessionID: "8f3c2a", TranscriptPath: chatRecord}
	idle := proto.ChatPromptResult{Last: 12, Cols: 80, Rows: 24}
	idle.Agent = &proto.PaneAgent{Kind: proto.AgentClaude, PID: 4712, State: proto.StateIdle, SessionID: "8f3c2a", TranscriptPath: chatRecord}
	h.f.answerPrompt(waiting, waiting, idle)
	// What the Chat sent opened it (a plugin's command: /config is the
	// terminal's, ADR-0131): the reads come for a while after a send.
	h.f.answerSend(proto.ChatSendResult{Sent: true}, nil)
	h.sendViaServe(t, pane, "/demo:dialog", false)
	want := []proto.ChatSendParams{{Session: "one", Agent: proto.AgentClaude, Text: "/demo:dialog", TranscriptPath: chatRecord}}
	if got := h.f.sendCalls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sends %+v, want %+v", got, want)
	}
	until(t, h.p.drain, func() bool { return pane.Prompt.Open })
	if pane.Prompt.First != 2 || pane.Prompt.Last != 20 || pane.Send != view.ChatSendWaiting {
		t.Fatalf("prompt %+v, send %v", pane.Prompt, pane.Send)
	}
	for range 2 {
		if !pane.Prompt.Open {
			break
		}
		h.nextRead(t)
	}
	h.a.AfterFrame()
	h.p.drain()
	if pane.Prompt.Open || pane.Send != view.ChatSendReady {
		t.Fatalf("after Esc: prompt %+v, send %v", pane.Prompt, pane.Send)
	}
	if ct.input() != "" || len(h.f.readyChecks()) != 0 {
		t.Fatalf("terminal input %q, ready checks %+v", ct.input(), h.f.readyChecks())
	}
}

// TestChatSendKeptBackByTheRecord: the server reads the agent's record right before the
// paste, newer than what the app has. What it says otherwise keeps the text in the box.
func TestChatSendKeptBackByTheRecord(t *testing.T) {
	h, pane, ct := chatSending(t)
	for _, reason := range []string{proto.ChatReadyWaiting, proto.ChatReadyRunning} {
		h.f.answerSend(proto.ChatSendResult{Reason: reason}, nil)
		h.sendViaServe(t, pane, "hello", false)
		if pane.Send != view.ChatSendChanged || pane.Draft != "hello" || pane.Sent != 0 {
			t.Fatalf("%s: send %v, draft %q, sent %d", reason, pane.Send, pane.Draft, pane.Sent)
		}
	}
	request := proto.ChatSendParams{Session: "one", Agent: proto.AgentClaude, Text: "hello", TranscriptPath: chatRecord}
	if got := h.f.sendCalls(); !reflect.DeepEqual(got, []proto.ChatSendParams{request, request}) {
		t.Fatalf("sends %+v", got)
	}
	if ct.input() != "" || len(h.f.readyChecks()) != 0 {
		t.Fatalf("terminal input %q, ready checks %+v", ct.input(), h.f.readyChecks())
	}
}

// TestCodexChatSendsByItsComposerWithNothingTold: without a trusted report of state,
// chat.send goes by the composer's screen (ADR-0034, ADR-0098). An approval or a menu
// leaves no empty composer there.
func TestCodexChatSendsByItsComposerWithNothingTold(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	h.a.setup = &setupConnection{c: h.c, home: "/home/u", report: &proto.SetupReport{Targets: []proto.SetupTarget{
		{Agent: proto.AgentCodex, Kind: proto.SetupHooks, Path: "/home/u/.codex/hooks.json", Status: proto.SetupOK}}}}
	h.a.chatRestore(map[string]localstate.ChatRef{"one": {Agent: proto.AgentCodex, Path: codexChatRecord}}, []string{"one"})
	pane := h.a.m.Chats["one"]
	h.a.AfterFrame()
	h.p.drain()
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", pane.Send)
	}
	// Identity without a state still leaves the screen in charge, both before
	// any status exists and after a CLI status that cannot authorize sending.
	identity := proto.PaneAgent{Kind: proto.AgentCodex, PID: 4712, SessionID: "conversation", TranscriptPath: codexChatRecord}
	h.a.applySelf("one", identity, time.Now())
	h.a.applyStatus(status("one", proto.StateRunning, proto.AgentCodex, ""))
	h.a.applySelf("one", identity, time.Now())
	if st := h.a.statuses["one"]; st.hook || st.self {
		t.Fatalf("identity alone told a state: %+v", st)
	}
	if got := h.a.chatSendBlock("one", h.a.chats["one"]); got != view.ChatSendReady {
		t.Fatalf("identity-only self report blocked composer-based sending: %v", got)
	}
	h.f.answerSend(proto.ChatSendResult{Reason: proto.ChatReadyComposer}, nil)
	h.sendViaServe(t, pane, "hello", false)
	if pane.Send != view.ChatSendComposer || pane.Draft != "hello" || pane.Sent != 0 {
		t.Fatalf("no empty composer: send %v, draft %q, sent %d", pane.Send, pane.Draft, pane.Sent)
	}
	h.f.answerSend(proto.ChatSendResult{Sent: true}, nil)
	h.sendViaServe(t, pane, "hello", false)
	if pane.Draft != "" || pane.Sent != 1 {
		t.Fatalf("empty composer: draft %q, sent %d", pane.Draft, pane.Sent)
	}
	request := proto.ChatSendParams{Session: "one", Agent: proto.AgentCodex, Text: "hello", TranscriptPath: codexChatRecord}
	if got := h.f.sendCalls(); !reflect.DeepEqual(got, []proto.ChatSendParams{request, request}) {
		t.Fatalf("sends %+v", got)
	}
	if ct.input() != "" || len(h.f.readyChecks()) != 0 {
		t.Fatalf("terminal input %q, ready checks %+v", ct.input(), h.f.readyChecks())
	}
}
