package app

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func chatPromptAt(first, last int) proto.ChatPromptResult {
	return proto.ChatPromptResult{Open: true, First: &first, Last: last, Cols: 120, Rows: 40}
}

func chatPromptNone(last int) proto.ChatPromptResult {
	return proto.ChatPromptResult{Last: last, Cols: 120, Rows: 40}
}

// promptTimers are the next reads on their timers.
func (h *chatHarness) promptTimers() []*fakeTimer {
	var out []*fakeTimer
	for _, timer := range *h.timers {
		if !timer.stopped && (timer.d == chatPromptEvery || timer.d == chatPromptIdle) {
			out = append(out, timer)
		}
	}
	return out
}

// nextRead fires the next read's timer and waits for what it finds.
func (h *chatHarness) nextRead(t *testing.T) {
	t.Helper()
	timers := h.promptTimers()
	if len(timers) != 1 {
		t.Fatalf("%d reads on their timers", len(timers))
	}
	n := len(h.f.promptReads())
	timers[0].stopped = true
	timers[0].fn()
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) > n && len(h.promptTimers()) == 1 })
}

// waiting has "one", which shows its Chat, wait as of now, and the first read come back.
func (h *chatHarness) waiting(t *testing.T, now time.Time) {
	t.Helper()
	h.a.now = func() time.Time { return now }
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 1 && len(h.promptTimers()) == 1 })
}

// TestChatPromptOnlyWhileItWaitsAndShows: the screen is read while the hook says the
// agent waits and the Chat shows, and only then (ADR-0023: entering the wait trusts only
// the hook). The rows found show from then, and go as the hook says it runs again.
func TestChatPromptOnlyWhileItWaitsAndShows(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.p.drain()
	if reads := h.f.promptReads(); len(reads) != 0 {
		t.Fatalf("read while running: %v", reads)
	}
	h.f.answerPrompt(chatPromptAt(11, 22))
	now := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	h.waiting(t, now)
	if got := h.f.promptReads()[0]; got != (proto.ChatPromptParams{Session: "one", Agent: proto.AgentClaude}) {
		t.Fatalf("read %+v", got)
	}
	if pane.Prompt != (view.ChatPrompt{Open: true, First: 11, Last: 22, Since: now}) {
		t.Fatalf("prompt %+v", pane.Prompt)
	}
	// It stays as it came: the pointer waits from when it did.
	h.a.now = func() time.Time { return now.Add(time.Second) }
	h.nextRead(t)
	if !pane.Prompt.Since.Equal(now) {
		t.Fatalf("came again at %v", pane.Prompt.Since)
	}

	// Answered: PostToolUse says it runs, and the prompt goes at once, reading with it.
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.AfterFrame()
	if pane.Prompt.Open || len(h.promptTimers()) != 0 {
		t.Fatalf("prompt %+v, %d reads to come", pane.Prompt, len(h.promptTimers()))
	}
}

// TestChatPromptGoesAfterTwoReadsWithout: Esc closes a prompt with no hook, and the screen
// tells it, two reads in a row; one read is a frame of the agent's, which can miss it.
func TestChatPromptGoesAfterTwoReadsWithout(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.f.answerPrompt(chatPromptAt(11, 22), chatPromptNone(30), chatPromptNone(30))
	h.waiting(t, time.Now())
	h.nextRead(t)
	if !pane.Prompt.Open {
		t.Fatal("gone after one read without it")
	}
	h.nextRead(t)
	if pane.Prompt.Open {
		t.Fatalf("still there: %+v", pane.Prompt)
	}
	// The agent waits still, as it does for what to do instead: another prompt can
	// come with no hook, and is looked for less often.
	if timers := h.promptTimers(); timers[0].d != chatPromptIdle {
		t.Fatalf("next read in %v", timers[0].d)
	}
	h.f.answerPrompt(chatPromptAt(5, 18))
	h.nextRead(t)
	if pane.Prompt.First != 5 || pane.Prompt.Last != 18 || !pane.Prompt.Open {
		t.Fatalf("prompt %+v", pane.Prompt)
	}
}

// TestChatPromptNotToldShowsAll: the hook came, the screen holds no prompt the adapter
// can tell. A prompt comes 310–410 ms after its hook, so for a while that is nothing;
// after it, one the adapter can't tell, which shows, all of the screen (ADR-0023).
func TestChatPromptNotToldShowsAll(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.f.answerPrompt(chatPromptNone(30))
	start := time.Now()
	h.waiting(t, start)
	h.nextRead(t)
	if pane.Prompt.Open {
		t.Fatalf("shown before its time: %+v", pane.Prompt)
	}
	h.a.now = func() time.Time { return start.Add(chatPromptGrace) }
	h.nextRead(t)
	if pane.Prompt != (view.ChatPrompt{Open: true, First: 0, Last: 30, Since: start.Add(chatPromptGrace)}) {
		t.Fatalf("prompt %+v", pane.Prompt)
	}
	// Never told, it never goes by the screen: only the hook ends it.
	h.nextRead(t)
	h.nextRead(t)
	if !pane.Prompt.Open {
		t.Fatal("a prompt never told went by the screen")
	}
}

// TestChatPromptOtherScreensShowAll: rows of a screen in copy-mode, or of another size
// than the terminal's, don't say where the prompt is: all of the screen shows.
func TestChatPromptOtherScreensShowAll(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.f.answerPrompt(proto.ChatPromptResult{Last: 39, Cols: 120, Rows: 40, InMode: true})
	h.waiting(t, time.Now())
	if pane.Prompt.First != 0 || pane.Prompt.Last != 39 || !pane.Prompt.Open {
		t.Fatalf("prompt %+v", pane.Prompt)
	}
}

// TestChatPromptLateReadIsDropped: a read that comes back after the wait ended shows
// nothing, and reads no more. It is waited for, not given up on: chanb closes the serve
// for a call given up on, and the unsubscribe after it would find channel B gone.
func TestChatPromptLateReadIsDropped(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	hold := make(chan struct{})
	h.f.mu.Lock()
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		<-hold
		return chatPromptAt(11, 22), nil
	}
	h.f.mu.Unlock()
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 1 })
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.AfterFrame()
	close(hold)
	// The read's answer comes before what a call queued after it gets.
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 1 })
	h.p.drain()
	if pane.Prompt.Open || len(h.promptTimers()) != 0 {
		t.Fatalf("prompt %+v, %d reads to come", pane.Prompt, len(h.promptTimers()))
	}
}

// TestChatPromptDoesNotTakeOver: a prompt shows in a Chat the user has on screen, and
// does nothing else (AGENTS.md invariant 4): no other Chat shows, nothing reads the
// screens of the rest, and the shown session stays.
func TestChatPromptDoesNotTakeOver(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.f.answerPrompt(chatPromptAt(11, 22))
	// "two" waits with its Chat on offer, and not shown.
	h.a.applyStatus(chatHook("two", proto.StateWaiting, chatOther))
	h.a.AfterFrame()
	h.p.drain()
	if reads := h.f.promptReads(); len(reads) != 0 || h.a.m.Chats["two"].On || h.a.m.Shown != "one" {
		t.Fatalf("reads %v, two on %v, shown %q", reads, h.a.m.Chats["two"].On, h.a.m.Shown)
	}
	h.waiting(t, time.Now())
	if !pane.Prompt.Open || h.a.m.Shown != "one" || !pane.On || h.a.m.Chats["two"].On {
		t.Fatalf("prompt %+v, shown %q", pane.Prompt, h.a.m.Shown)
	}
	if reads := h.f.promptReads(); !slices.Equal(reads, []proto.ChatPromptParams{{Session: "one", Agent: proto.AgentClaude}}) {
		t.Fatalf("reads %v", reads)
	}
}

// TestChatPromptEndsWithTheChat: the terminal chosen again, or channel B gone, the prompt
// goes from the Chat and nothing reads for it.
func TestChatPromptEndsWithTheChat(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.f.answerPrompt(chatPromptAt(11, 22))
	h.waiting(t, time.Now())
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.a.AfterFrame()
	if pane.Prompt.Open || len(h.promptTimers()) != 0 {
		t.Fatalf("terminal chosen: prompt %+v, %d reads to come", pane.Prompt, len(h.promptTimers()))
	}

	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return pane.Prompt.Open })
	h.a.chatsNotReady(h.c)
	if pane.Prompt.Open || len(h.promptTimers()) != 0 {
		t.Fatalf("channel B gone: prompt %+v, %d reads to come", pane.Prompt, len(h.promptTimers()))
	}
}

// TestChatPromptQueuedAfterStopIsNotSent: a read waiting its turn behind a slow call is
// not sent once the Chat is put away: the screen is read only while it shows and the
// session waits (protocol §6.14).
func TestChatPromptQueuedAfterStopIsNotSent(t *testing.T) {
	h := chatApp(t)
	h.shown(t)
	h.p.drain()
	hold, started, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	q := h.c.chatQueue
	q.add(h.a.worker, func() { close(started); <-hold })
	<-started
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	h.a.AfterFrame()
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.a.AfterFrame()
	q.add(h.a.worker, func() { close(done) })
	close(hold)
	<-done
	h.p.drain()
	if reads := h.f.promptReads(); len(reads) != 0 {
		t.Fatalf("read with the Chat put away: %v", reads)
	}
}

// TestChatPromptRenameDropsTheRead: a read by the old name says nothing of the session
// renamed, as another can take the name by then; the next is by the new name.
func TestChatPromptRenameDropsTheRead(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	hold := make(chan struct{})
	h.f.mu.Lock()
	h.f.prompt = func(p proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		if p.Session == "one" {
			<-hold
			return chatPromptAt(11, 22), nil
		}
		return chatPromptNone(30), nil
	}
	h.f.mu.Unlock()
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 1 })
	h.a.renameView("one", "renamed")
	h.a.m.Shown = "renamed"
	close(hold)
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool {
		reads := h.f.promptReads()
		return pane.Prompt.Open || len(reads) >= 2 && reads[len(reads)-1].Session == "renamed"
	})
	h.p.drain()
	if pane.Prompt.Open {
		t.Fatalf("the old name's read shows: %+v", pane.Prompt)
	}
}

func TestChatPromptReplacementUpdatesSinceWhenIDChanges(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.p.drain()

	idA := "1111111111111111111111111111111111111111111111111111111111111111"
	idB := "2222222222222222222222222222222222222222222222222222222222222222"
	p1 := chatPromptAt(12, 24)
	p1.ID = idA
	p1Redraw := chatPromptAt(12, 25)
	p1Redraw.ID = idA
	p2 := chatPromptAt(12, 24)
	p2.ID = idB

	h.f.answerPrompt(p1, p1Redraw, p2)
	t0 := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	if !pane.Prompt.Since.Equal(t0) {
		t.Fatalf("initial Since = %v, want %v", pane.Prompt.Since, t0)
	}

	// Same prompt ID on next poll keeps Since unchanged (so user focus in embedded prompt stays).
	t1 := t0.Add(600 * time.Millisecond)
	h.a.now = func() time.Time { return t1 }
	h.nextRead(t)
	if !pane.Prompt.Since.Equal(t0) || pane.Prompt.Last != 25 {
		t.Fatalf("redraw with same ID mutated Since: %+v", pane.Prompt)
	}

	// Independent second prompt replacing the first between polls (both Open: true) resets Since,
	// triggering view/chat.go's 500ms re-arming guard and releasing terminal focus.
	t2 := t0.Add(1200 * time.Millisecond)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if !pane.Prompt.Since.Equal(t2) {
		t.Fatalf("replacement prompt kept stale Since %v, want %v", pane.Prompt.Since, t2)
	}
}
