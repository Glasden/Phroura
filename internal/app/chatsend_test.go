package app

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// chatTerm is a session's terminal whose input the test reads: what reaches its PTY.
type chatTerm struct {
	mu   sync.Mutex
	got  []byte
	term *terminal.Terminal
}

func (ct *chatTerm) input() string {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	return string(ct.got)
}

// term gives name a real terminal on a pipe, its program asking for bracketed pastes
// as Claude Code's does.
func (h *chatHarness) term(t *testing.T, name string) *chatTerm {
	t.Helper()
	client, server := net.Pipe()
	tab := &terminalTab{id: "t_" + name}
	sessionName := name
	tab.session.Store(&sessionName)
	term, err := terminal.New(terminal.Options{
		Conn: client,
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			h.a.noteInput(h.a.tabName(tab))
			if h.a.terminalPromptKey(tab, mods, key) {
				return true
			}
			return h.a.terminalSearchKey(tab, mods, key)
		},
	})
	if err != nil {
		t.Skipf("libghostty-vt unavailable: %v", err)
	}
	tab.term = term
	ct := &chatTerm{term: term}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := server.Read(buf)
			ct.mu.Lock()
			ct.got = append(ct.got, buf[:n]...)
			ct.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		term.Close()
		server.Close()
	})
	term.Feed([]byte("\x1b[?2004h"))
	h.a.terminals[name] = tab
	return ct
}

// setupReport has the server's check find the Chat's hooks as status says.
func (h *chatHarness) setupReport(status string) {
	h.a.setup = &setupConnection{c: h.c, home: "/home/u", report: &proto.SetupReport{Targets: []proto.SetupTarget{
		{Agent: proto.AgentClaude, Kind: proto.SetupHooks, Path: "/home/u/.claude/settings.json", Status: status}}}}
}

func (f *chatServe) readyChecks() []proto.ChatReadyParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.readies)
}

func (f *chatServe) answerReady(res proto.ChatReadyResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ready = func(proto.ChatReadyParams) (proto.ChatReadyResult, error) { return res, err }
}

func TestPiChatSendsThroughHelper(t *testing.T) {
	h := chatApp(t)
	h.a.applySelf("one", proto.PaneAgent{
		Kind: proto.AgentPi, PID: 4712, State: proto.StateIdle,
		SessionID: "019a65de-02c0-7890-9012-345678901234", TranscriptPath: piChatRecord,
	}, h.a.now())
	pane := h.a.m.Chats["one"]
	if pane == nil || !pane.Available || pane.On {
		t.Fatalf("offered %+v", pane)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	sub := h.f.subscribes()[0]
	if sub.Agent != proto.AgentPi || sub.Session != "one" || sub.Path != piChatRecord {
		t.Fatalf("subscription %+v", sub)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Reset: true})
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })
	h.a.AfterFrame()
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", pane.Send)
	}

	h.f.mu.Lock()
	h.f.send = func(proto.ChatSendParams) (proto.ChatSendResult, error) {
		return proto.ChatSendResult{Reason: proto.ChatReasonUnknown}, nil
	}
	h.f.mu.Unlock()
	const message = "first line\nsecond line"
	pane.Draft = message
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: message})
	until(t, h.p.drain, func() bool { return !pane.Sending })
	if pane.Draft != message || pane.Sent != 0 || pane.Send != view.ChatSendUnconfirmed {
		t.Fatalf("uncertain send: draft %q, sent %d, state %v", pane.Draft, pane.Sent, pane.Send)
	}
	h.f.mu.Lock()
	first := slices.Clone(h.f.sends)
	h.f.send = nil
	h.f.mu.Unlock()
	if len(first) != 1 || first[0].Session != "one" || first[0].Agent != proto.AgentPi ||
		first[0].TranscriptPath != piChatRecord || first[0].Text != message {
		t.Fatalf("sent %+v", first)
	}

	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: message})
	until(t, h.p.drain, func() bool { return pane.Sent == 1 })
	if pane.Draft != "" || len(h.f.readyChecks()) != 0 || len(h.enterTimers()) != 0 {
		t.Fatalf("confirmed send: draft %q, PTY checks %+v, Enter timers %d", pane.Draft, h.f.readyChecks(), len(h.enterTimers()))
	}
}

// enterTimers are the Enters on their way after a paste.
func (h *chatHarness) enterTimers() []*fakeTimer {
	var out []*fakeTimer
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatEnterAfter {
			out = append(out, timer)
		}
	}
	return out
}

// chatSending is "one" showing its Chat, idle, its hooks as this helper's, its terminal
// there: nothing stands in the way.
func chatSending(t *testing.T) (*chatHarness, *view.ChatPane, *chatTerm) {
	t.Helper()
	h := chatApp(t)
	pane := h.shown(t)
	ct := h.term(t, "one")
	h.setupReport(proto.SetupOK)
	h.status(proto.StateIdle)
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", pane.Send)
	}
	return h, pane, ct
}

func (h *chatHarness) status(state string) {
	if h.a.chats["one"].agent == proto.AgentAgy {
		h.agy(agySelf(4712, state, agyRecord))
		return
	}
	h.a.applyStatus(chatHook("one", state, chatRecord))
	h.a.AfterFrame()
	h.p.drain()
}

func chatPTYSending(t *testing.T) (*chatHarness, *view.ChatPane, *chatTerm) {
	t.Helper()
	h := chatApp(t)
	ct := h.term(t, "one")
	h.agy(agySelf(4712, proto.StateIdle, agyRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Reset: true, File: "1:2"})
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send %v", pane.Send)
	}
	return h, pane, ct
}

// send has the user send text from "one"'s Chat, and waits for what came of the
// server's check: kept back, or pasted with its Enter on the way.
func (h *chatHarness) send(t *testing.T, pane *view.ChatPane, text string) {
	t.Helper()
	n, enters := len(h.f.readyChecks()), len(h.enterTimers())
	pane.Draft = text
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: text})
	until(t, h.p.drain, func() bool {
		return len(h.f.readyChecks()) > n && (!h.a.chats["one"].send.busy || len(h.enterTimers()) > enters)
	})
	h.a.AfterFrame()
}

// enter lets the Enter on its way after a paste go.
func (h *chatHarness) enter(t *testing.T) {
	t.Helper()
	enters := h.enterTimers()
	if len(enters) != 1 {
		t.Fatalf("%d Enters on their way", len(enters))
	}
	enters[0].stopped = true
	enters[0].fn()
	h.p.drain()
	h.a.AfterFrame()
}

// TestChatSendPastesThenEnter: with nothing in the way the server checks the pane, the
// text is pasted as typing would, the box empties, and Enter follows a moment after.
func TestChatSendPastesThenEnter(t *testing.T) {
	h, pane, ct := chatPTYSending(t)
	h.send(t, pane, "run the tests\nand tell me")
	if got := h.f.readyChecks(); len(got) != 1 || got[0] != (proto.ChatReadyParams{Session: "one", Agent: proto.AgentAgy}) {
		t.Fatalf("checks %+v", got)
	}
	paste := "\x1b[200~run the tests\nand tell me\x1b[201~"
	until(t, h.p.drain, func() bool { return len(ct.input()) >= len(paste) })
	if ct.input() != paste || pane.Draft != "" {
		t.Fatalf("input %q, draft %q", ct.input(), pane.Draft)
	}
	// Till Enter goes, another send waits: it would paste into this one.
	if !pane.Sending {
		t.Fatal("not sending till Enter")
	}
	h.send2(t, pane)
	h.enter(t)
	until(t, h.p.drain, func() bool { return ct.input() == paste+"\r" })
	if pane.Sending {
		t.Fatal("still sending after Enter")
	}
}

// send2 has the user send again at once, which must change nothing.
func (h *chatHarness) send2(t *testing.T, pane *view.ChatPane) {
	t.Helper()
	n := len(h.f.readyChecks())
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "again"})
	h.p.drain()
	if len(h.f.readyChecks()) != n || len(h.enterTimers()) != 1 {
		t.Fatalf("a send while one was on its way: %d checks, %d Enters", len(h.f.readyChecks()), len(h.enterTimers()))
	}
}

// TestChatSendStaysAPaste: text that holds the end of a bracketed paste, as text copied
// from a page into the box can, stays one paste: what follows it isn't typed, and its
// carriage return doesn't send it before the Enter that is checked.
func TestChatSendStaysAPaste(t *testing.T) {
	h, pane, ct := chatPTYSending(t)
	h.send(t, pane, "look\x1b[201~\rrm -rf x\r")
	until(t, h.p.drain, func() bool { return strings.HasSuffix(ct.input(), "\x1b[201~") })
	got := strings.TrimSuffix(strings.TrimPrefix(ct.input(), "\x1b[200~"), "\x1b[201~")
	if strings.ContainsAny(got, "\x1b\r") {
		t.Fatalf("input %q", ct.input())
	}
}

// TestChatSendKeptBack: what stands in the way keeps the text in the box, and nothing
// reaches the terminal: the app's own conditions, and the server's of the pane.
func TestChatSendKeptBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(h *chatHarness)
		want view.ChatSend
		asks bool
	}{
		{"waiting", func(h *chatHarness) { h.status(proto.StateWaiting) }, view.ChatSendWaiting, false},
		// A prompt can take keys before its hook reaches the terminal: an Enter sent as the
		// agent runs can answer one (spikes/11-chat-send).
		{"running", func(h *chatHarness) { h.status(proto.StateRunning) }, view.ChatSendRunning, false},
		{"older hooks", func(h *chatHarness) { h.setupReport(proto.SetupOutdated) }, view.ChatSendSetup, false},
		{"no hooks", func(h *chatHarness) { h.setupReport(proto.SetupMissing) }, view.ChatSendSetup, false},
		{"not checked", func(h *chatHarness) { h.a.setup = &setupConnection{c: h.c, busy: true} }, view.ChatSendChecking, false},
		{"no status", func(h *chatHarness) { delete(h.a.statuses, "one") }, view.ChatSendUnknown, false},
		// Anything in the session can run the CLI: it doesn't say that the prompt went.
		{"running by the CLI at a prompt", func(h *chatHarness) {
			h.status(proto.StateWaiting)
			h.a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "one"}, Origin: proto.Origin{Via: proto.ViaCLI},
				Params: proto.SessionStatusParams{State: proto.StateRunning}})
		}, view.ChatSendUnknown, false},
		{"idle by the CLI after a restart", func(h *chatHarness) {
			delete(h.a.statuses, "one")
			h.a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "one"}, Origin: proto.Origin{Via: proto.ViaCLI},
				Params: proto.SessionStatusParams{State: proto.StateIdle}})
		}, view.ChatSendUnknown, false},
		{"ended", func(h *chatHarness) { h.status(proto.StateEnded) }, view.ChatSendEnded, false},
		{"failed", func(h *chatHarness) { h.status(proto.StateError) }, view.ChatSendEnded, false},
		{"copy-mode", func(h *chatHarness) {
			h.f.answerSend(proto.ChatSendResult{Reason: proto.ChatReadyInMode}, nil)
		}, view.ChatSendMode, true},
		{"in the background", func(h *chatHarness) {
			h.f.answerSend(proto.ChatSendResult{Reason: proto.ChatReadyBackground}, nil)
		}, view.ChatSendAway, true},
		{"gone", func(h *chatHarness) { h.f.answerSend(proto.ChatSendResult{Reason: proto.ChatReadyNoAgent}, nil) }, view.ChatSendAway, true},
		{"a reason not known", func(h *chatHarness) { h.f.answerSend(proto.ChatSendResult{Reason: "later"}, nil) }, view.ChatSendFailed, true},
		{"the send RPC failed", func(h *chatHarness) {
			h.f.answerSend(proto.ChatSendResult{}, proto.Errorf(proto.CodeInternalError, "x"))
		}, view.ChatSendLeft, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, pane, ct := chatSending(t)
			tc.edit(h)
			h.a.AfterFrame()
			pane.Draft = "hello"
			h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "hello"})
			if tc.asks {
				until(t, h.p.drain, func() bool { return len(h.f.sendCalls()) == 1 && !h.a.chats["one"].send.busy })
			}
			h.p.drain()
			h.a.AfterFrame()
			if pane.Send != tc.want || pane.Draft != "hello" || ct.input() != "" || len(h.enterTimers()) != 0 {
				t.Fatalf("send %v, draft %q, input %q", pane.Send, pane.Draft, ct.input())
			}
			if !tc.asks && len(h.f.sendCalls()) != 0 {
				t.Fatalf("asked the server: %v", h.f.sendCalls())
			}
		})
	}
}

// TestChatSendRefusalPasses: what the server said shows for a while, then goes; another
// send asks again.
func TestChatSendRefusalPasses(t *testing.T) {
	h, pane, ct := chatPTYSending(t)
	h.f.answerReady(proto.ChatReadyResult{Reason: proto.ChatReadyInMode}, nil)
	h.send(t, pane, "hello")
	if pane.Send != view.ChatSendMode {
		t.Fatalf("send %v", pane.Send)
	}
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatRefusedFor {
			timer.stopped = true
			timer.fn()
		}
	}
	h.p.drain()
	if pane.Send != view.ChatSendReady {
		t.Fatalf("still %v", pane.Send)
	}
	h.f.answerReady(proto.ChatReadyResult{Ready: true}, nil)
	h.send(t, pane, "hello")
	until(t, h.p.drain, func() bool { return ct.input() != "" })
}

// holdReady has the server's check wait for the returned func.
func (h *chatHarness) holdReady() (release func()) {
	hold := make(chan struct{})
	h.f.mu.Lock()
	h.f.ready = func(proto.ChatReadyParams) (proto.ChatReadyResult, error) {
		<-hold
		return proto.ChatReadyResult{Ready: true}, nil
	}
	h.f.mu.Unlock()
	return func() { close(hold) }
}

// TestChatSendChecksAgainAfterTheServer: a hook that came while the server checked keeps
// the text back: the agent waits, and Enter would answer it, or runs, and can come to a
// prompt before the terminal knows.
func TestChatSendChecksAgainAfterTheServer(t *testing.T) {
	for _, tc := range []struct {
		state string
		want  view.ChatSend
	}{{proto.StateWaiting, view.ChatSendWaiting}, {proto.StateRunning, view.ChatSendRunning}} {
		t.Run(tc.state, func(t *testing.T) {
			h, pane, ct := chatPTYSending(t)
			release := h.holdReady()
			pane.Draft = "hello"
			h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "hello"})
			until(t, h.p.drain, func() bool { return len(h.f.readyChecks()) == 1 })
			h.a.AfterFrame()
			if !pane.Sending {
				t.Fatal("not on its way")
			}
			h.status(tc.state)
			release()
			until(t, h.p.drain, func() bool { return !h.a.chats["one"].send.busy })
			h.a.AfterFrame()
			if ct.input() != "" || pane.Draft != "hello" || pane.Send != tc.want {
				t.Fatalf("input %q, draft %q, send %v", ct.input(), pane.Draft, pane.Send)
			}
		})
	}
}

// TestChatSendHoldsEnterAsATurnBegins: a turn began between the paste and Enter, and can be
// at a prompt already: Enter stays back, and the Chat says so, as the agent runs too.
func TestChatSendHoldsEnterAsATurnBegins(t *testing.T) {
	for _, state := range []string{proto.StateWaiting, proto.StateRunning} {
		t.Run(state, func(t *testing.T) {
			h, pane, ct := chatPTYSending(t)
			h.send(t, pane, "hello")
			paste := "\x1b[200~hello\x1b[201~"
			until(t, h.p.drain, func() bool { return ct.input() == paste })
			h.status(state)
			h.enter(t)
			h.status(proto.StateRunning)
			if ct.input() != paste || pane.Send != view.ChatSendHeld {
				t.Fatalf("input %q, send %v", ct.input(), pane.Send)
			}
		})
	}
}

func TestChatSendHoldsEnterWhenSwitchingToTerminal(t *testing.T) {
	h, pane, ct := chatPTYSending(t)
	h.send(t, pane, "hello")
	paste := "\x1b[200~hello\x1b[201~"
	until(t, h.p.drain, func() bool { return ct.input() == paste })
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.enter(t)
	if ct.input() != paste || h.a.chats["one"].send.busy {
		t.Fatalf("terminal input %q, send still pending %v", ct.input(), h.a.chats["one"].send.busy)
	}
}

func TestChatSendLosesHookBindingOnDisconnect(t *testing.T) {
	h, _, _ := chatSending(t)
	h.a.retire(h.c)
	if st := h.a.statuses["one"]; st.state != proto.StateIdle || st.chatRecord != "" {
		t.Fatalf("status after disconnect: %+v", st)
	}
}

// TestChatInterruptChecksAgainAfterTheServer: the turn ended while the server checked:
// Esc would reach the agent's box, or a prompt, and doesn't go.
func TestChatInterruptChecksAgainAfterTheServer(t *testing.T) {
	h, _, ct := chatPTYSending(t)
	h.status(proto.StateRunning)
	release := h.holdReady()
	h.a.do(view.Action{Kind: view.DoChatInterrupt, Session: "one"})
	until(t, h.p.drain, func() bool { return len(h.f.readyChecks()) == 1 })
	h.status(proto.StateIdle)
	release()
	until(t, h.p.drain, func() bool { return !h.a.chats["one"].send.busy })
	if ct.input() != "" {
		t.Fatalf("input %q", ct.input())
	}
}

func TestChatInterrupt(t *testing.T) {
	h, pane, ct := chatSending(t)
	for _, state := range []string{proto.StateIdle, proto.StateWaiting} {
		h.status(state)
		h.a.do(view.Action{Kind: view.DoChatInterrupt, Session: "one"})
		if pane.Sending {
			t.Fatalf("%s: interrupt started", state)
		}
	}
	h.status(proto.StateRunning)
	h.f.mu.Lock()
	h.f.interrupt = func(proto.ChatInterruptParams) (proto.ChatActionResult, error) {
		return proto.ChatActionResult{Reason: proto.ChatReadyBackground}, nil
	}
	h.f.mu.Unlock()
	h.a.do(view.Action{Kind: view.DoChatInterrupt, Session: "one"})
	until(t, h.p.drain, func() bool { return !pane.Sending })
	if pane.Send != view.ChatSendAway {
		t.Fatalf("in the background: send %v", pane.Send)
	}
	h.f.mu.Lock()
	h.f.interrupt = nil
	h.f.mu.Unlock()
	h.a.do(view.Action{Kind: view.DoChatInterrupt, Session: "one"})
	until(t, h.p.drain, func() bool { return !pane.Sending })
	if got, want := h.f.interruptCalls(), (proto.ChatInterruptParams{Session: "one", Agent: proto.AgentClaude}); !slices.Equal(got, []proto.ChatInterruptParams{want, want}) {
		t.Fatalf("interrupts %+v", got)
	}
	if ct.input() != "" || len(h.f.readyChecks()) != 0 || h.a.chats["one"].prompt.soon.IsZero() {
		t.Fatalf("input %q, readiness checks %v, probe due %v", ct.input(), h.f.readyChecks(), h.a.chats["one"].prompt.soon)
	}
}

// TestChatSendAfterARename: what the server found by the session's old name is not of the
// session by its new one, as another can take the old: nothing goes, the text stays.
func TestChatSendAfterARename(t *testing.T) {
	h, pane, ct := chatPTYSending(t)
	hold := make(chan struct{})
	h.f.mu.Lock()
	h.f.ready = func(proto.ChatReadyParams) (proto.ChatReadyResult, error) {
		<-hold
		return proto.ChatReadyResult{Ready: true}, nil
	}
	h.f.mu.Unlock()
	pane.Draft = "hello"
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "hello"})
	until(t, h.p.drain, func() bool { return len(h.f.readyChecks()) == 1 })
	h.a.renameView("one", "two")
	close(hold)
	until(t, h.p.drain, func() bool { return !h.a.chats["two"].send.busy })
	h.a.AfterFrame()
	if ct.input() != "" || pane.Draft != "hello" || pane.Send != view.ChatSendFailed {
		t.Fatalf("input %q, draft %q, send %v", ct.input(), pane.Draft, pane.Send)
	}
}

// TestOpenCodeChatUncertainSendKeepsDraft: OpenCode may have queued a send whose answer
// never came, so the box keeps the text and asks the user to look before sending it
// again (protocol §6.20); what the server refused before it called OpenCode says so.
func TestOpenCodeChatUncertainSendKeepsDraft(t *testing.T) {
	h := chatApp(t)
	const sid = "ses_demo"
	h.a.applySelf("one", proto.PaneAgent{Kind: proto.AgentOpenCode, PID: 4712, State: proto.StateIdle, SessionID: sid}, h.a.now())
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.f.subscribes()[0].SubscriptionID, Reset: true, File: sid, State: proto.StateIdle})
	cs := h.a.chats["one"]
	until(t, h.p.drain, func() bool { return cs.pane.Phase == view.ChatLive })
	const prompt = "Check the bridge."
	for _, tc := range []struct {
		name   string
		result proto.ChatSendResult
		err    error
		want   view.ChatSend
	}{
		{"unknown", proto.ChatSendResult{Reason: proto.ChatReasonUnknown}, nil, view.ChatSendUnconfirmed},
		{"refused", proto.ChatSendResult{}, proto.Errorf(proto.CodeNotReady, "not attached"), view.ChatSendFailed},
		{"busy", proto.ChatSendResult{Reason: proto.ChatReasonBusy}, nil, view.ChatSendChanged},
	} {
		h.f.mu.Lock()
		h.f.send = func(proto.ChatSendParams) (proto.ChatSendResult, error) { return tc.result, tc.err }
		h.f.mu.Unlock()
		cs.pane.Draft = prompt
		h.a.chatSend("one", prompt, false)
		until(t, h.p.drain, func() bool { return !cs.send.busy })
		h.a.AfterFrame()
		if cs.pane.Draft != prompt || cs.pane.Sent != 0 || cs.pane.Send != tc.want {
			t.Fatalf("%s: draft %q, sent %d, send %v", tc.name, cs.pane.Draft, cs.pane.Sent, cs.pane.Send)
		}
	}
}

// TestChatAPIRefusalOfCallsCutOff: a call that never came back may have reached the
// service; one the server answered with an error did not.
func TestChatAPIRefusalOfCallsCutOff(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		interrupt bool
		want      view.ChatSend
	}{
		{"send timed out", context.DeadlineExceeded, false, view.ChatSendUnconfirmed},
		{"send cut off", proto.ErrClosed, false, view.ChatSendUnconfirmed},
		{"send refused", proto.Errorf(proto.CodeNotReady, "not attached"), false, view.ChatSendFailed},
		{"interrupt timed out", context.DeadlineExceeded, true, view.ChatSendFailed},
	} {
		if got := chatAPIRefusal("", tc.err, tc.interrupt); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
