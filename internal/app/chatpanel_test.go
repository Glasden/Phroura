package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func nativePrompt(id, token string) proto.ChatPromptResult {
	res := chatPromptAt(11, 22)
	res.ID = id
	res.Screen = &proto.ChatScreen{
		Token: strings.Repeat(token, proto.ChatTokenHexChars),
		Lines: [][]proto.ChatSpan{{{Text: "comment\x00"}}},
		Form: &proto.ChatForm{
			Question: "Which one?",
			Options:  []proto.ChatFormOption{{Label: "First", Keys: []string{"1"}}},
			Cancel:   []string{"Escape"},
		},
	}
	return res
}

func TestChatNativePromptPlacement(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	ct := h.term(t, "one")
	ct.term.Resize(120, 40)
	t0 := h.a.now()
	var logMu sync.Mutex
	var logs []string
	// Background requests log from their own goroutines.
	h.a.o.Logf = func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	before := nativePrompt("one", "a")
	before.Agent = &proto.PaneAgent{Kind: proto.AgentClaude, State: proto.StateWaiting, Waiting: proto.AgentWaitingQuestion}
	before.Cols, before.Rows = 70, 20
	redraw := nativePrompt("one", "b")
	redraw.Screen.Form.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer, Text: "a choice"}
	redraw.Screen.Form.Options[0].Current = true
	embedded := nativePrompt("one", "c")
	embedded.Screen.Form = nil
	mode := proto.ChatPromptResult{InMode: true, Cols: 120, Rows: 40, Last: 39}
	size := embedded
	size.Cols = 70
	h.f.answerPrompt(before, redraw, embedded, embedded, before, mode, mode, before, size, size)
	h.waiting(t, t0)
	p := &pane.Prompt
	if !p.Native() || p.Box != 1 || p.Hold || p.Waiting != proto.AgentWaitingQuestion || p.WaitedSince != t0 ||
		p.Screen.Lines[0][0].Text != "comment" || !h.f.promptReads()[0].Content {
		t.Fatalf("prompt %+v, reads %+v", p, h.f.promptReads())
	}
	tab := h.a.terminals["one"]
	pane.EnterPrompt()
	if !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) || !h.a.chats["one"].prompt.holdAfter.IsZero() {
		t.Fatal("native panel let a terminal key through or held PTY input")
	}
	now := t0.Add(time.Second)
	h.a.now = func() time.Time { return now }
	h.nextRead(t)
	if !p.Native() || p.Box != 1 || p.Since != t0 || p.Screen.Form.Input.Text != "a choice" {
		t.Fatalf("redrawn prompt %+v", p)
	}

	for _, tc := range []struct {
		native bool
		box    int
		first  int
		last   int
		rearm  bool
	}{
		{false, 2, 11, 22, true}, {false, 2, 11, 22, false},
		{true, 3, 0, 0, true}, {false, 4, 0, 39, true}, {false, 4, 0, 39, true},
		{true, 5, 0, 0, true}, {false, 6, 0, 39, true}, {false, 6, 0, 39, false},
	} {
		since := p.Since
		now = now.Add(time.Second)
		if tc.rearm {
			since = now
		}
		h.nextRead(t)
		if p.Native() != tc.native || p.Box != tc.box || p.Since != since || p.First != tc.first || p.Last != tc.last {
			t.Fatalf("box %d: %+v", tc.box, p)
		}
	}
	// Other parts of the app log as they please; what this tells is the fallback's. None
	// of them has what the screen showed, or its token (AGENTS.md invariant 3).
	logMu.Lock()
	defer logMu.Unlock()
	var fallbacks []string
	for _, l := range logs {
		if strings.HasPrefix(l, "chat prompt: terminal fallback") {
			fallbacks = append(fallbacks, l)
		}
		for _, s := range []string{"comment", "Which one?", "First", "a choice", before.Screen.Token, redraw.Screen.Token, embedded.Screen.Token} {
			if strings.Contains(l, s) {
				t.Fatalf("a log line has the screen's %q: %q", s, l)
			}
		}
	}
	if want := []string{"chat prompt: terminal fallback (claude, no-form)", "chat prompt: terminal fallback (claude, mode)", "chat prompt: terminal fallback (claude, size)"}; !slices.Equal(fallbacks, want) {
		t.Fatalf("fallback logs %v, want %v", fallbacks, want)
	}
}

func TestChatNativePromptIdentityAndDraft(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	now := h.a.now()
	h.waiting(t, now)
	permission := func(token string) proto.ChatPromptResult {
		res := nativePrompt("", token)
		res.Agent = &proto.PaneAgent{Kind: proto.AgentClaude, State: proto.StateWaiting, Waiting: proto.AgentWaitingPermission}
		return res
	}
	p1, p2 := permission("a"), permission("b")
	redraw := permission("b")
	redraw.Screen.Form.Options[0].Current = true
	h.f.answerPrompt(p1, p2, redraw, chatPromptNone(30), redraw, nativePrompt("third", "b"),
		nativePrompt("fourth", "b"), chatPromptNone(30), chatPromptNone(30))
	h.a.now = func() time.Time { return now }
	pane.Draft, pane.PromptWords = "another draft", "words for the prompt"
	// A read of none holds the panel as it holds the terminal's rows (ADR-0124): the
	// prompt after it may be another drawn alike, with the same token.
	for i, tc := range []struct {
		box   int
		rearm bool
		open  bool
		hold  bool
	}{
		{1, true, true, false}, {2, true, true, false}, {2, false, true, false}, {2, false, true, true},
		{3, true, true, false}, {3, false, true, false}, {4, true, true, false}, {4, false, true, true}, {4, false, false, false},
	} {
		since := pane.Prompt.Since
		now = now.Add(time.Second)
		if tc.rearm {
			since = now
		}
		h.nextRead(t)
		p := pane.Prompt
		if p.Native() != tc.open || p.Box != tc.box || p.Hold != tc.hold || tc.open && p.Since != since {
			t.Fatalf("read %d: %+v", i, p)
		}
	}
	if pane.PromptWords != "" || pane.Draft != "another draft\n\nwords for the prompt" {
		t.Fatalf("draft %q, words %q", pane.Draft, pane.PromptWords)
	}
}

func panelHarness(t *testing.T, res proto.ChatPromptResult) (*chatHarness, *view.ChatPane) {
	t.Helper()
	h := chatApp(t)
	p := h.shown(t)
	h.f.answerPrompt(res)
	h.waiting(t, h.a.now())
	if !p.Prompt.Native() {
		t.Fatalf("expected native prompt: %+v", p.Prompt)
	}
	return h, p
}

func (h *chatHarness) panelTimer(t *testing.T, d time.Duration) *fakeTimer {
	t.Helper()
	var found []*fakeTimer
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == d {
			found = append(found, timer)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d timers at %v", len(found), d)
	}
	return found[0]
}

func (h *chatHarness) panelHasTimer(d time.Duration) bool {
	return slices.ContainsFunc(*h.timers, func(timer *fakeTimer) bool { return !timer.stopped && timer.d == d })
}

func (h *chatHarness) panelFire(t *testing.T, d time.Duration) {
	t.Helper()
	timer := h.panelTimer(t, d)
	timer.stopped = true
	timer.fn()
}

func (h *chatHarness) act(act view.ChatPromptAct) {
	h.a.do(view.Action{Kind: view.DoChatPromptAct, Session: "one", Prompt: &act})
}

func TestChatPanelKeys(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  view.ChatPromptActKind
		doing view.ChatPromptDoing
		keys  []string
	}{
		{"answer", view.ChatPromptKeysAnswer, view.ChatPromptAnswering, []string{"1"}},
		{"tick", view.ChatPromptKeysTick, view.ChatPromptTicking, []string{"1"}},
		{"next", view.ChatPromptKeysNext, view.ChatPromptNexting, []string{"Enter"}},
		{"close", view.ChatPromptKeysClose, view.ChatPromptClosing, []string{"Escape"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := nativePrompt("one", "a"), nativePrompt("one", "b")
			h, p := panelHarness(t, before)
			since := p.Prompt.Since
			now := since.Add(time.Second)
			h.a.now = func() time.Time { return now }
			calls := make(chan proto.ChatKeysParams, 2)
			h.f.mu.Lock()
			h.f.keys = func(req proto.ChatKeysParams) (proto.ChatActionResult, error) {
				calls <- req
				return proto.ChatActionResult{Sent: true}, nil
			}
			h.f.mu.Unlock()
			h.f.answerPrompt(before, after)
			act := view.ChatPromptAct{Kind: tc.kind, Token: before.Screen.Token, Keys: tc.keys, Option: 0}
			h.act(act)
			h.act(act)
			if p.Prompt.Doing != tc.doing || (p.Prompt.Ticking == 1) != (tc.kind == view.ChatPromptKeysTick) {
				t.Fatalf("during keys: %+v", p.Prompt)
			}
			until(t, h.p.drain, func() bool { return h.panelHasTimer(chatPanelReadEvery) })
			req := <-calls
			if req.Session != "one" || req.Agent != proto.AgentClaude || req.Token != act.Token || !slices.Equal(req.Keys, tc.keys) {
				t.Fatalf("keys %+v", req)
			}
			h.panelFire(t, chatPanelReadEvery)
			until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
			if tc.kind != view.ChatPromptKeysTick {
				since = now
			}
			if p.Prompt.Ticking != 0 || p.Prompt.Box != 1 || p.Prompt.Since != since ||
				p.Prompt.Screen.Token != after.Screen.Token || p.Prompt.Notice != view.ChatPromptNoNotice || len(calls) != 0 {
				t.Fatalf("after keys: %+v, %d extra calls", p.Prompt, len(calls))
			}
		})
	}
}

func TestChatPanelLateRegularReadDoesNotReplaceScreen(t *testing.T) {
	before, stale, after := nativePrompt("one", "a"), nativePrompt("stale", "b"), nativePrompt("next", "c")
	h, p := panelHarness(t, before)
	readRelease, keysRelease := make(chan struct{}), make(chan struct{})
	releaseRead := sync.OnceFunc(func() { close(readRelease) })
	releaseKeys := sync.OnceFunc(func() { close(keysRelease) })
	t.Cleanup(releaseRead)
	t.Cleanup(releaseKeys)
	keysHit := make(chan struct{}, 1)
	h.f.mu.Lock()
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) { <-readRelease; return stale, nil }
	h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
		keysHit <- struct{}{}
		<-keysRelease
		return proto.ChatActionResult{Sent: true}, nil
	}
	h.f.mu.Unlock()
	h.panelFire(t, chatPromptEvery)
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 2 })
	h.act(view.ChatPromptAct{Kind: view.ChatPromptKeysAnswer, Token: before.Screen.Token, Keys: []string{"1"}})
	h.f.answerPrompt(after)
	releaseRead()
	until(t, h.p.drain, func() bool { return len(keysHit) == 1 && !h.a.chats["one"].prompt.busy })
	if p.Prompt.Screen.Token != before.Screen.Token || p.Prompt.Box != 1 || p.Prompt.Doing != view.ChatPromptAnswering {
		t.Fatalf("during keys: %+v", p.Prompt)
	}
	releaseKeys()
	until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
	if p.Prompt.Screen.Token != after.Screen.Token || p.Prompt.Box != 2 {
		t.Fatalf("after keys: %+v", p.Prompt)
	}
}

func TestChatPanelFailureNotices(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		err          error
		reread       bool
		id           string
		want         view.ChatPromptNotice
		// rearm: the 500 ms run again. Not for the same prompt read again after serve
		// pressed nothing; for another, or after keys that may have gone.
		rearm bool
	}{
		{"changed same", proto.ChatReasonChanged, nil, true, "one", view.ChatPromptRedrawn, false},
		{"changed next", proto.ChatReasonChanged, nil, true, "two", view.ChatPromptChanged, true},
		{"idle", proto.ChatReadyIdle, nil, true, "one", view.ChatPromptRedrawn, false},
		{"running", proto.ChatReadyRunning, nil, true, "two", view.ChatPromptChanged, true},
		{"draft", proto.ChatReadyDraft, nil, true, "one", view.ChatPromptDraft, false},
		{"focus", proto.ChatReasonFocus, nil, true, "one", view.ChatPromptFocus, false},
		{"unconfirmed", proto.ChatReasonUnconfirmed, nil, true, "two", view.ChatPromptUnconfirmed, true},
		{"busy", proto.ChatReasonBusy, nil, false, "", view.ChatPromptBusy, false},
		{"copy-mode", proto.ChatReadyInMode, nil, false, "", view.ChatPromptTerminal, false},
		{"unknown", "future", nil, false, "", view.ChatPromptTerminal, false},
		{"refused before", "", proto.Errorf(proto.CodeInvalidParams, "answer sentinel"), false, "", view.ChatPromptTerminal, false},
		// An error may come after the keys: it isn't known whether they went.
		{"RPC error", "", proto.Errorf(proto.CodeInternalError, "answer sentinel"), true, "one", view.ChatPromptUncertain, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := nativePrompt("one", "a")
			h, p := panelHarness(t, before)
			start := p.Prompt.Since
			h.a.now = func() time.Time { return start.Add(time.Second) }
			h.f.answerPrompt(nativePrompt(tc.id, "b"))
			calls := make(chan struct{}, 2)
			h.f.mu.Lock()
			h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
				calls <- struct{}{}
				return proto.ChatActionResult{Reason: tc.reason}, tc.err
			}
			h.f.mu.Unlock()
			h.act(view.ChatPromptAct{Kind: view.ChatPromptKeysTick, Token: before.Screen.Token, Keys: []string{"1"}})
			until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
			if len(calls) != 1 || p.Prompt.Notice != tc.want || p.Prompt.Ticking != 0 {
				t.Fatalf("prompt %+v, calls %d", p.Prompt, len(calls))
			}
			read := len(h.f.promptReads()) == 2
			if read != tc.reread || (p.Prompt.Since != start) != tc.rearm || (p.Prompt.Box == 2) != (tc.id == "two") {
				t.Fatalf("reread %v, prompt %+v", read, p.Prompt)
			}
		})
	}
	t.Run("offline", func(t *testing.T) {
		before := nativePrompt("one", "a")
		h, p := panelHarness(t, before)
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		h.f.mu.Lock()
		h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
			<-release
			return proto.ChatActionResult{}, nil
		}
		h.f.mu.Unlock()
		h.act(view.ChatPromptAct{Kind: view.ChatPromptKeysAnswer, Token: before.Screen.Token, Keys: []string{"1"}})
		h.a.chatPanelFailed(h.a.chats["one"].prompt.action, "", proto.ErrClosed)
		if p.Prompt.Notice != view.ChatPromptOffline || p.Prompt.Doing != view.ChatPromptIdle {
			t.Fatalf("prompt %+v", p.Prompt)
		}
	})
}

func TestChatPanelWords(t *testing.T) {
	for _, tc := range []struct {
		name          string
		hasInput      bool
		fill          proto.ChatSendResult
		fillErr       error
		send          proto.ChatSendResult
		wantSendState view.ChatSend
	}{
		{"fill", true, proto.ChatSendResult{Sent: true}, nil, proto.ChatSendResult{}, view.ChatSendReady},
		{"escape and send", false, proto.ChatSendResult{}, nil, proto.ChatSendResult{Sent: true}, view.ChatSendReady},
		{"fill no input", true, proto.ChatSendResult{Reason: proto.ChatReasonNoInput}, nil, proto.ChatSendResult{Sent: true}, view.ChatSendReady},
		{"older helper", true, proto.ChatSendResult{}, proto.Errorf(proto.CodeMethodNotFound, "missing"), proto.ChatSendResult{Sent: true}, view.ChatSendReady},
		{"send refused", false, proto.ChatSendResult{}, nil, proto.ChatSendResult{Reason: proto.ChatReadyDraft}, view.ChatSendComposer},
		{"send pasted", false, proto.ChatSendResult{}, nil, proto.ChatSendResult{Pasted: true}, view.ChatSendLeft},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := nativePrompt("one", "a")
			if tc.hasInput {
				before.Screen.Form.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer, Submit: true}
			}
			h, p := panelHarness(t, before)
			p.Draft, p.PromptWords = "existing", "first\nsecond"
			keys, fill := make(chan proto.ChatKeysParams, 2), make(chan proto.ChatFillParams, 2)
			h.f.mu.Lock()
			h.f.keys = func(req proto.ChatKeysParams) (proto.ChatActionResult, error) {
				keys <- req
				return proto.ChatActionResult{Sent: true}, nil
			}
			h.f.fill = func(req proto.ChatFillParams) (proto.ChatSendResult, error) {
				fill <- req
				return tc.fill, tc.fillErr
			}
			h.f.mu.Unlock()
			h.f.answerSend(tc.send, nil)
			none := chatPromptNone(30)
			none.Agent = &proto.PaneAgent{Kind: proto.AgentClaude, PID: 4712, State: proto.StateIdle, TranscriptPath: chatRecord}
			h.f.answerPrompt(none)
			wantText := p.PromptWords
			h.act(view.ChatPromptAct{Kind: view.ChatPromptWords, Token: before.Screen.Token, Text: wantText})
			if p.Prompt.Doing != view.ChatPromptWording {
				t.Fatalf("doing %+v", p.Prompt)
			}
			until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
			if (len(fill) == 1) != tc.hasInput {
				t.Fatalf("fills %d", len(fill))
			}
			if tc.hasInput {
				if got := <-fill; got != (proto.ChatFillParams{Session: "one", Agent: proto.AgentClaude, Token: before.Screen.Token, Text: wantText}) {
					t.Fatalf("fill %+v", got)
				}
			}
			if tc.fill.Sent {
				if len(keys) != 0 || len(h.f.sendCalls()) != 0 {
					t.Fatal("filled the form and also sent a chat message")
				}
			} else {
				if len(keys) != 1 {
					t.Fatalf("got %d Esc calls", len(keys))
				}
				if req := <-keys; req.Token != before.Screen.Token || !slices.Equal(req.Keys, []string{"Escape"}) {
					t.Fatalf("keys %+v", req)
				}
				if got := h.f.sendCalls(); len(got) != 1 || got[0].TranscriptPath != chatRecord || got[0].Text != wantText {
					t.Fatalf("sends %+v", got)
				}
			}
			wantDraft := "existing"
			if tc.wantSendState != view.ChatSendReady {
				wantDraft += "\n\n" + wantText
			}
			if p.Prompt.Open || p.Draft != wantDraft || p.PromptWords != "" || h.a.chats["one"].send.refused != tc.wantSendState {
				t.Fatalf("prompt %+v, draft %q, words %q, refusal %v", p.Prompt, p.Draft, p.PromptWords, h.a.chats["one"].send.refused)
			}
		})
	}
}

func TestChatPanelWordsNext(t *testing.T) {
	for _, name := range []string{"already filled", "fill then next", "submit", "different ticks", "different box"} {
		t.Run(name, func(t *testing.T) {
			before, after := nativePrompt("one", "a"), nativePrompt("one", "b")
			const words = "another answer"
			for _, res := range []proto.ChatPromptResult{before, after} {
				f := res.Screen.Form
				f.Multi, f.Next = true, []string{"Enter"}
				f.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer, Submit: name == "submit"}
				f.Options[0].Checked = new(false)
			}
			after.Screen.Form.Input.Text, after.Screen.Form.Input.Checked = words, new(true)
			switch name {
			case "already filled":
				before.Screen.Form.Input.Text = words
			case "different ticks":
				after.Screen.Form.Options[0].Checked = new(true)
			case "different box":
				after.ID = "two"
			}
			h, p := panelHarness(t, before)
			p.PromptWords = words
			keys, fills := make(chan proto.ChatKeysParams, 2), make(chan proto.ChatFillParams, 2)
			h.f.mu.Lock()
			h.f.keys = func(req proto.ChatKeysParams) (proto.ChatActionResult, error) {
				keys <- req
				return proto.ChatActionResult{Sent: true}, nil
			}
			h.f.fill = func(req proto.ChatFillParams) (proto.ChatSendResult, error) {
				fills <- req
				return proto.ChatSendResult{Sent: true}, nil
			}
			h.f.mu.Unlock()
			switch name {
			case "already filled", "submit":
				h.f.answerPrompt(chatPromptNone(30))
			default:
				h.f.answerPrompt(after, chatPromptNone(30))
			}
			h.act(view.ChatPromptAct{Kind: view.ChatPromptWordsNext, Token: before.Screen.Token, Text: words})
			if p.Prompt.Doing != view.ChatPromptNexting {
				t.Fatalf("during next: %+v", p.Prompt)
			}
			until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
			if (len(fills) == 0) != (name == "already filled") {
				t.Fatalf("fills %d", len(fills))
			}
			if name == "different ticks" || name == "different box" {
				want := view.ChatPromptRedrawn
				if name == "different box" {
					want = view.ChatPromptChanged
				}
				if len(keys) != 0 || p.Prompt.Notice != want || p.PromptWords != words {
					t.Fatalf("unexpected next: %d presses, prompt %+v, words %q", len(keys), p.Prompt, p.PromptWords)
				}
				return
			}
			if name != "submit" {
				if len(keys) != 1 {
					t.Fatalf("next presses %d", len(keys))
				}
				req := <-keys
				want := after.Screen.Token
				if name == "already filled" {
					want = before.Screen.Token
				}
				if req.Token != want || !slices.Equal(req.Keys, []string{"Enter"}) {
					t.Fatalf("next params %+v", req)
				}
			}
			if p.Prompt.Open || p.PromptWords != "" || p.Draft != "" || len(keys) != 0 {
				t.Fatalf("after next: %+v, words %q, draft %q, %d presses", p.Prompt, p.PromptWords, p.Draft, len(keys))
			}
		})
	}
}

func TestChatPanelRereadStopsAtDeadline(t *testing.T) {
	before := nativePrompt("one", "a")
	h, p := panelHarness(t, before)
	old := p.Prompt.Since
	now := old.Add(chatPanelReadLimit)
	h.a.now = func() time.Time { return now }
	h.act(view.ChatPromptAct{Kind: view.ChatPromptKeysAnswer, Token: before.Screen.Token, Keys: []string{"1"}})
	until(t, h.p.drain, func() bool { return h.panelHasTimer(chatPanelReadEvery) })
	h.panelFire(t, chatPanelReadLimit)
	if p.Prompt.Doing != view.ChatPromptIdle || p.Prompt.Since != now ||
		p.Prompt.Box != 1 || p.Prompt.Notice != view.ChatPromptNoNotice || h.panelHasTimer(chatPanelReadEvery) {
		t.Fatalf("prompt after deadline %+v", p.Prompt)
	}
}

func TestChatPanelEscapeWaitsForTheSameAgent(t *testing.T) {
	for _, name := range []string{"idle", "process changed", "record changed", "deadline"} {
		t.Run(name, func(t *testing.T) {
			before := nativePrompt("one", "a")
			agent := proto.PaneAgent{Kind: proto.AgentClaude, PID: 4712, State: proto.StateWaiting, TranscriptPath: chatRecord}
			before.Agent = &agent
			h, p := panelHarness(t, before)
			p.PromptWords = "words"
			running, idle := chatPromptNone(30), chatPromptNone(30)
			next := agent
			next.State = proto.StateRunning
			running.Agent = &next
			end := agent
			end.State = proto.StateIdle
			switch name {
			case "process changed":
				end.PID++
			case "record changed":
				end.TranscriptPath = chatOther
			}
			idle.Agent = &end
			h.f.answerPrompt(running, idle)
			h.act(view.ChatPromptAct{Kind: view.ChatPromptWords, Token: before.Screen.Token, Text: p.PromptWords})
			until(t, h.p.drain, func() bool { return h.panelHasTimer(chatPromptEvery) })
			if p.Prompt.Doing != view.ChatPromptWording || len(h.f.sendCalls()) != 0 {
				t.Fatalf("sent before idle: %+v, calls %v", p.Prompt, h.f.sendCalls())
			}
			if name == "deadline" {
				h.panelFire(t, chatPanelIdleLimit)
			} else {
				h.panelFire(t, chatPromptEvery)
			}
			until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
			switch name {
			case "idle":
				if len(h.f.sendCalls()) != 1 || p.Draft != "" || p.PromptWords != "" {
					t.Fatalf("calls %v, draft %q, words %q", h.f.sendCalls(), p.Draft, p.PromptWords)
				}
			default:
				if len(h.f.sendCalls()) != 0 || p.Draft != "words" || p.PromptWords != "" {
					t.Fatalf("calls %v, draft %q, words %q", h.f.sendCalls(), p.Draft, p.PromptWords)
				}
			}
		})
	}
}

func TestChatPanelResultAfterPromptStopIsDropped(t *testing.T) {
	for _, stop := range []string{"terminal", "rename", "record"} {
		t.Run(stop, func(t *testing.T) {
			before := nativePrompt("one", "a")
			h, p := panelHarness(t, before)
			hit, release := make(chan struct{}, 1), make(chan struct{})
			releaseKeys := sync.OnceFunc(func() { close(release) })
			t.Cleanup(releaseKeys)
			h.f.mu.Lock()
			h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
				hit <- struct{}{}
				<-release
				return proto.ChatActionResult{Sent: true}, nil
			}
			h.f.mu.Unlock()
			p.PromptWords = "a draft"
			h.act(view.ChatPromptAct{Kind: view.ChatPromptKeysAnswer, Token: before.Screen.Token, Keys: []string{"1"}})
			until(t, h.p.drain, func() bool { return len(hit) == 1 })
			cs := h.a.chats["one"]
			wantReads := len(h.f.promptReads())
			switch stop {
			case "terminal":
				h.a.chatShow("one", false)
			case "rename":
				h.a.chatRename("one", "renamed")
			case "record":
				h.a.chatFollow("one", cs, proto.AgentClaude, chatOther, view.ChatModelState{})
				wantReads++ // The new conversation starts a regular read.
			}
			h.f.answerPrompt(chatPromptNone(30))
			h.a.AfterFrame()
			q := h.c.chatQueue
			done := make(chan struct{})
			q.add(h.a.worker, func() { close(done) })
			releaseKeys()
			until(t, h.p.drain, func() bool {
				select {
				case <-done:
					return true
				default:
					return false
				}
			})
			h.p.drain()
			if reads := len(h.f.promptReads()); reads != wantReads || p.Prompt.Open || p.Prompt.Doing != view.ChatPromptIdle ||
				p.Draft != "a draft" || p.PromptWords != "" {
				t.Fatalf("reads %d (want %d), prompt %+v, draft %q, words %q", reads, wantReads, p.Prompt, p.Draft, p.PromptWords)
			}
		})
	}
}

func TestChatPanelNextBusyKeepsFilledScreen(t *testing.T) {
	before, filled := nativePrompt("one", "a"), nativePrompt("one", "b")
	const words = "another answer"
	for _, res := range []proto.ChatPromptResult{before, filled} {
		f := res.Screen.Form
		f.Multi, f.Next = true, []string{"Enter"}
		f.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer}
	}
	filled.Screen.Form.Input.Text, filled.Screen.Form.Input.Checked = words, new(true)
	h, p := panelHarness(t, before)
	p.PromptWords = words
	h.f.answerPrompt(filled)
	h.f.mu.Lock()
	h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
		return proto.ChatActionResult{Reason: proto.ChatReasonBusy}, nil
	}
	h.f.mu.Unlock()
	h.act(view.ChatPromptAct{Kind: view.ChatPromptWordsNext, Token: before.Screen.Token, Text: words})
	until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
	if p.Prompt.Screen.Token != filled.Screen.Token || p.Prompt.Screen.Form.Input.Text != words || p.Prompt.Notice != view.ChatPromptBusy {
		t.Fatalf("filled prompt %+v", p.Prompt)
	}
}

// TestChatPanelHeldAfterAReadOfNone: a read of none between two reads of a prompt holds
// the panel: nothing it asks goes, as the prompt there now may be another drawn alike,
// with the same token; the next read arms it anew (ADR-0124, protocol §6.14).
func TestChatPanelHeldAfterAReadOfNone(t *testing.T) {
	before := nativePrompt("", "a")
	h, p := panelHarness(t, before)
	calls := make(chan struct{}, 2)
	h.f.mu.Lock()
	h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
		calls <- struct{}{}
		return proto.ChatActionResult{Sent: true}, nil
	}
	h.f.mu.Unlock()
	h.f.answerPrompt(chatPromptNone(30), before)
	h.nextRead(t)
	if !p.Prompt.Native() || !p.Prompt.Hold {
		t.Fatalf("after a read of none: %+v", p.Prompt)
	}
	h.act(view.ChatPromptAct{Kind: view.ChatPromptKeysAnswer, Token: before.Screen.Token, Keys: []string{"1"}})
	h.p.drain()
	if len(calls) != 0 || p.Prompt.Doing != view.ChatPromptIdle {
		t.Fatalf("held, and %d presses, prompt %+v", len(calls), p.Prompt)
	}
	box := p.Prompt.Box
	h.nextRead(t)
	if p.Prompt.Hold || p.Prompt.Box != box+1 {
		t.Fatalf("the prompt after the gap isn't armed anew: %+v", p.Prompt)
	}
}

// TestChatPanelEscapeThenAnotherPrompt: words that close a prompt to go as a message go
// to the Chat's box when another prompt comes up before the agent is idle: not to it,
// nor after it.
func TestChatPanelEscapeThenAnotherPrompt(t *testing.T) {
	before := nativePrompt("one", "a")
	agent := proto.PaneAgent{Kind: proto.AgentClaude, PID: 4712, State: proto.StateWaiting, TranscriptPath: chatRecord}
	before.Agent = &agent
	h, p := panelHarness(t, before)
	p.Draft, p.PromptWords = "draft", "words for one"
	other := nativePrompt("two", "b")
	other.Agent = &agent
	idle := chatPromptNone(30)
	end := agent
	end.State = proto.StateIdle
	idle.Agent = &end
	h.f.answerPrompt(other, idle)
	h.act(view.ChatPromptAct{Kind: view.ChatPromptWords, Token: before.Screen.Token, Text: p.PromptWords})
	until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
	if len(h.f.sendCalls()) != 0 {
		t.Fatalf("sent past another prompt: %+v", h.f.sendCalls())
	}
	if !p.Prompt.Native() || p.Prompt.Box != 2 || p.PromptWords != "" || p.Draft != "draft\n\nwords for one" ||
		p.PromptSaid != view.ChatSendChanged {
		t.Fatalf("prompt %+v, words %q, draft %q, said %v", p.Prompt, p.PromptWords, p.Draft, p.PromptSaid)
	}
}

// TestChatPanelFilledOtherwise: words filled into a multiple choice page's field go on
// to its next page only if the field then holds them.
func TestChatPanelFilledOtherwise(t *testing.T) {
	before, after := nativePrompt("one", "a"), nativePrompt("one", "b")
	for _, res := range []proto.ChatPromptResult{before, after} {
		f := res.Screen.Form
		f.Multi, f.Next = true, []string{"Enter"}
		f.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer}
		f.Options[0].Checked = new(false)
	}
	after.Screen.Form.Input.Text, after.Screen.Form.Input.Checked = "someone else's", new(true)
	h, p := panelHarness(t, before)
	start := p.Prompt.Since
	h.a.now = func() time.Time { return start.Add(time.Second) }
	p.PromptWords = "my answer"
	keys := make(chan proto.ChatKeysParams, 2)
	h.f.mu.Lock()
	h.f.keys = func(req proto.ChatKeysParams) (proto.ChatActionResult, error) {
		keys <- req
		return proto.ChatActionResult{Sent: true}, nil
	}
	h.f.fill = func(proto.ChatFillParams) (proto.ChatSendResult, error) { return proto.ChatSendResult{Sent: true}, nil }
	h.f.mu.Unlock()
	h.f.answerPrompt(after)
	h.act(view.ChatPromptAct{Kind: view.ChatPromptWordsNext, Token: before.Screen.Token, Text: p.PromptWords})
	until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
	if len(keys) != 0 || p.Prompt.Notice != view.ChatPromptUnconfirmed || p.Prompt.Since != start || p.PromptWords != "my answer" {
		t.Fatalf("%d presses, prompt %+v, words %q", len(keys), p.Prompt, p.PromptWords)
	}
}

func TestChatPanelFilled(t *testing.T) {
	long := strings.Repeat("word ", 500)
	cut := string([]rune(long)[:proto.MaxChatFormTextChars-1]) + "…"
	for _, tc := range []struct {
		read, sent string
		want       bool
	}{
		{"my answer", "my answer", true},
		{"my\nanswer ", "my answer", true},
		{"", "", false},
		{"someone else's", "my answer", false},
		// Cut by the server: its start, to the limit.
		{cut, long, true},
		{cut, "other " + long, false},
		// Shorter than the limit, an ellipsis is what someone wrote.
		{long[:40] + "…", long, false},
		{"wait…", "wait for me", false},
		{"…", long, false},
	} {
		if got := chatPanelFilled(tc.read, tc.sent); got != tc.want {
			t.Errorf("chatPanelFilled(%q, %q) = %v", tc.read, tc.sent, got)
		}
	}
}

// TestChatPanelOutcomes: what isn't known of an answer is said so; and when the prompt
// is gone after it, the status line says what came of it.
func TestChatPanelOutcomes(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		before := nativePrompt("one", "a")
		h, p := panelHarness(t, before)
		h.f.answerPrompt(before)
		// A call's own deadline, as the client's context ends it: the keys may or may
		// not have gone in.
		h.a.chatPanelFailed(h.panelOp(), "", context.DeadlineExceeded)
		until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
		if p.Prompt.Notice != view.ChatPromptUncertain {
			t.Fatalf("prompt %+v", p.Prompt)
		}
	})
	for _, tc := range []struct {
		name   string
		reason string
		err    error
		want   view.ChatSend
	}{
		{"kept back", proto.ChatReasonChanged, nil, view.ChatSendPromptMissed},
		{"unknown", "", context.DeadlineExceeded, view.ChatSendPromptUnsure},
	} {
		t.Run("gone "+tc.name, func(t *testing.T) {
			before := nativePrompt("one", "a")
			h, p := panelHarness(t, before)
			h.f.answerPrompt(chatPromptNone(30))
			h.a.chatPanelFailed(h.panelOp(), tc.reason, tc.err)
			until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
			if p.Prompt.Open || p.PromptSaid != tc.want {
				t.Fatalf("prompt %+v, said %v", p.Prompt, p.PromptSaid)
			}
		})
	}
}

// panelOp has the shown Chat's panel answering, as chatPromptAct would have it, with no
// call on its way: for a test to say how the call came out.
func (h *chatHarness) panelOp() *chatPanelAction {
	cs, c := h.a.chats["one"], h.a.current
	op := &chatPanelAction{c: c, q: c.chatQueue, cs: cs, name: "one", agent: cs.agent, path: cs.path,
		proc: cs.proc, panePID: cs.prompt.panePID, follows: cs.follows, before: cs.pane.Prompt, id: cs.prompt.id, started: h.a.now()}
	cs.prompt.action = op
	cs.pane.Prompt.Doing = view.ChatPromptAnswering
	return op
}

// TestChatPanelFilledThenGone: words filled into a multiple choice page whose prompt is
// gone at the next read may have gone with it, or not: the status line says it isn't known.
func TestChatPanelFilledThenGone(t *testing.T) {
	before := nativePrompt("one", "a")
	f := before.Screen.Form
	f.Multi, f.Next = true, []string{"Enter"}
	f.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer}
	f.Options[0].Checked = new(false)
	h, p := panelHarness(t, before)
	p.PromptWords = "my answer"
	keys := make(chan proto.ChatKeysParams, 2)
	h.f.mu.Lock()
	h.f.keys = func(req proto.ChatKeysParams) (proto.ChatActionResult, error) {
		keys <- req
		return proto.ChatActionResult{Sent: true}, nil
	}
	h.f.fill = func(proto.ChatFillParams) (proto.ChatSendResult, error) { return proto.ChatSendResult{Sent: true}, nil }
	h.f.mu.Unlock()
	h.f.answerPrompt(chatPromptNone(30))
	h.act(view.ChatPromptAct{Kind: view.ChatPromptWordsNext, Token: before.Screen.Token, Text: p.PromptWords})
	until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
	if len(keys) != 0 || p.Prompt.Open || p.PromptSaid != view.ChatSendPromptUnsure {
		t.Fatalf("%d presses, prompt %+v, said %v", len(keys), p.Prompt, p.PromptSaid)
	}
}

// TestChatPanelLateTimerIsDropped: a timer of an earlier step whose fn was posted as it
// was stopped does nothing: here the reread's deadline after the read came, as the
// filled page's next key is on its way, which must go once.
func TestChatPanelLateTimerIsDropped(t *testing.T) {
	before, filled := nativePrompt("one", "a"), nativePrompt("one", "b")
	const words = "my answer"
	for _, res := range []proto.ChatPromptResult{before, filled} {
		f := res.Screen.Form
		f.Multi, f.Next = true, []string{"Enter"}
		f.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer}
		f.Options[0].Checked = new(false)
	}
	filled.Screen.Form.Input.Text, filled.Screen.Form.Input.Checked = words, new(true)
	h, p := panelHarness(t, before)
	p.PromptWords = words
	var presses atomic.Int32
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	h.f.mu.Lock()
	h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
		presses.Add(1)
		<-release
		return proto.ChatActionResult{Sent: true}, nil
	}
	h.f.fill = func(proto.ChatFillParams) (proto.ChatSendResult, error) { return proto.ChatSendResult{Sent: true}, nil }
	h.f.mu.Unlock()
	h.f.answerPrompt(filled, chatPromptNone(30))
	h.act(view.ChatPromptAct{Kind: view.ChatPromptWordsNext, Token: before.Screen.Token, Text: words})
	until(t, h.p.drain, func() bool { return presses.Load() == 1 })
	var late *fakeTimer
	for _, timer := range *h.timers {
		if timer.d == chatPanelReadLimit && timer.stopped {
			late = timer
		}
	}
	if late == nil {
		t.Fatal("no stopped deadline of the reread")
	}
	late.fn()
	h.p.drain()
	release <- struct{}{}
	until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
	time.Sleep(20 * time.Millisecond)
	h.p.drain()
	if n := presses.Load(); n != 1 {
		t.Fatalf("the next key went %d times", n)
	}
}

// TestChatPanelEscapeThenAlike: after the Esc, a read of none, then a prompt just like
// the one closed, then idle: that prompt was another, and the words don't go past it.
func TestChatPanelEscapeThenAlike(t *testing.T) {
	before := nativePrompt("one", "a")
	agent := proto.PaneAgent{Kind: proto.AgentClaude, PID: 4712, State: proto.StateWaiting, TranscriptPath: chatRecord}
	before.Agent = &agent
	h, p := panelHarness(t, before)
	p.PromptWords = "words for one"
	running, idle := chatPromptNone(30), chatPromptNone(30)
	next, end := agent, agent
	next.State, end.State = proto.StateRunning, proto.StateIdle
	running.Agent, idle.Agent = &next, &end
	h.f.answerPrompt(running, before, idle)
	h.act(view.ChatPromptAct{Kind: view.ChatPromptWords, Token: before.Screen.Token, Text: p.PromptWords})
	until(t, h.p.drain, func() bool {
		if h.panelHasTimer(chatPromptEvery) {
			h.panelFire(t, chatPromptEvery)
		}
		return p.Prompt.Doing == view.ChatPromptIdle
	})
	if len(h.f.sendCalls()) != 0 || p.PromptSaid != view.ChatSendChanged || p.Draft != "words for one" {
		t.Fatalf("sends %+v, said %v, draft %q", h.f.sendCalls(), p.PromptSaid, p.Draft)
	}
}

// TestChatPanelRefusalReadDeadline: the one read after serve kept the keys back is
// bounded too, and what serve said stands when it doesn't come.
func TestChatPanelRefusalReadDeadline(t *testing.T) {
	before := nativePrompt("one", "a")
	h, p := panelHarness(t, before)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	h.f.mu.Lock()
	h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
		return proto.ChatActionResult{Reason: proto.ChatReasonChanged}, nil
	}
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		<-release
		return chatPromptNone(30), nil
	}
	h.f.mu.Unlock()
	h.act(view.ChatPromptAct{Kind: view.ChatPromptKeysAnswer, Token: before.Screen.Token, Keys: []string{"1"}})
	until(t, h.p.drain, func() bool { return h.panelHasTimer(chatPanelReadLimit) })
	h.panelFire(t, chatPanelReadLimit)
	if p.Prompt.Doing != view.ChatPromptIdle || !p.Prompt.Native() || p.Prompt.Notice != view.ChatPromptChanged {
		t.Fatalf("prompt after the deadline %+v", p.Prompt)
	}
}

// TestChatPanelUnread: keys that went, and a read after them that failed: the panel
// says the keys went and the rest isn't known, not that nothing was pressed.
func TestChatPanelUnread(t *testing.T) {
	before := nativePrompt("one", "a")
	h, p := panelHarness(t, before)
	h.f.mu.Lock()
	h.f.keys = func(proto.ChatKeysParams) (proto.ChatActionResult, error) {
		return proto.ChatActionResult{Sent: true}, nil
	}
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		return proto.ChatPromptResult{}, proto.Errorf(proto.CodeInternalError, "read sentinel")
	}
	h.f.mu.Unlock()
	h.act(view.ChatPromptAct{Kind: view.ChatPromptKeysAnswer, Token: before.Screen.Token, Keys: []string{"1"}})
	until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
	if p.Prompt.Notice != view.ChatPromptUnread {
		t.Fatalf("prompt %+v", p.Prompt)
	}
}

// TestChatPanelWordsAsEnterTook: what goes back to the panel's field is the words as
// Enter took them, not what the model had of the field before its last keys.
func TestChatPanelWordsAsEnterTook(t *testing.T) {
	before := nativePrompt("one", "a")
	before.Screen.Form.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer, Submit: true}
	h, p := panelHarness(t, before)
	p.PromptWords = "wait for"
	h.f.mu.Lock()
	h.f.fill = func(proto.ChatFillParams) (proto.ChatSendResult, error) {
		return proto.ChatSendResult{Reason: proto.ChatReadyDraft}, nil
	}
	h.f.mu.Unlock()
	h.f.answerPrompt(before)
	h.act(view.ChatPromptAct{Kind: view.ChatPromptWords, Token: before.Screen.Token, Text: "wait for me to check"})
	until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
	if p.PromptWords != "wait for me to check" || p.Prompt.Notice != view.ChatPromptDraft {
		t.Fatalf("words %q, prompt %+v", p.PromptWords, p.Prompt)
	}
}

// TestChatPanelHeldThroughABoxWithoutForm: after the panel's words went in, the agent
// draws its box once more with them and no form; the panel stays, held, and the terminal
// shows only if that lasts (chatPromptAnsweredFor). A box that then goes takes it away.
func TestChatPanelHeldThroughABoxWithoutForm(t *testing.T) {
	for _, gone := range []bool{false, true} {
		t.Run(fmt.Sprintf("gone %v", gone), func(t *testing.T) {
			before := nativePrompt("one", "a")
			before.Screen.Form.Input = &proto.ChatFormInput{Kind: proto.ChatFormInputDeny, Submit: true}
			h, p := panelHarness(t, before)
			now := h.a.now()
			h.a.now = func() time.Time { return now }
			h.f.mu.Lock()
			h.f.fill = func(proto.ChatFillParams) (proto.ChatSendResult, error) {
				return proto.ChatSendResult{Sent: true}, nil
			}
			h.f.mu.Unlock()
			written := nativePrompt("one", "b")
			written.Screen.Form = nil
			if gone {
				h.f.answerPrompt(written, written, chatPromptNone(30))
			} else {
				h.f.answerPrompt(written)
			}
			box := p.Prompt.Box
			h.act(view.ChatPromptAct{Kind: view.ChatPromptWords, Token: before.Screen.Token, Text: "not now"})
			until(t, h.p.drain, func() bool { return p.Prompt.Doing == view.ChatPromptIdle })
			if !p.Prompt.Native() || !p.Prompt.Hold || p.Prompt.Box != box {
				t.Fatalf("after the words, a box without a form: %+v", p.Prompt)
			}
			now = now.Add(chatPromptAnsweredFor - time.Millisecond)
			h.nextRead(t)
			if !p.Prompt.Native() || !p.Prompt.Hold || p.Prompt.Box != box {
				t.Fatalf("a read later: %+v", p.Prompt)
			}
			now = now.Add(time.Millisecond)
			h.nextRead(t)
			if gone {
				// Two reads of none in a row (chatPromptGone).
				h.nextRead(t)
				if p.Prompt.Open {
					t.Fatalf("the box went: %+v", p.Prompt)
				}
				return
			}
			if p.Prompt.Native() || p.Prompt.Hold || p.Prompt.Box != box+1 || p.Prompt.Since != now {
				t.Fatalf("past chatPromptAnsweredFor: %+v", p.Prompt)
			}
		})
	}
}
