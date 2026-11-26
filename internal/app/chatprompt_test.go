package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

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
		if !timer.stopped && (timer.d == chatPromptEvery || timer.d == chatPromptIdle || timer.d == chatPromptHoldSettle) {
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
	if got := h.f.promptReads()[0]; got != (proto.ChatPromptParams{Session: "one", Agent: proto.AgentClaude, Content: true}) {
		t.Fatalf("read %+v", got)
	}
	if pane.Prompt != (view.ChatPrompt{Open: true, First: 11, Last: 22, Since: now, Box: 1}) {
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
	if pane.Prompt != (view.ChatPrompt{Open: true, First: 0, Last: 30, Since: start.Add(chatPromptGrace), Box: 1}) {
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
	if reads := h.f.promptReads(); !slices.Equal(reads, []proto.ChatPromptParams{{Session: "one", Agent: proto.AgentClaude, Content: true}}) {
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

// TestChatPromptReadOfTheRecordBefore: a read asked for before the Chat went on to
// another conversation of the same agent places nothing, and the prompt of the new one
// is armed anew.
func TestChatPromptReadOfTheRecordBefore(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	pA := chatPromptAt(12, rows-2)
	pA.Cols, pA.Rows, pA.ID = cols, rows, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	pB := chatPromptAt(5, rows-2)
	pB.Cols, pB.Rows, pB.ID = cols, rows, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	h.f.answerPrompt(pA)
	t0 := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	if !pane.Prompt.Open || pane.Prompt.First != 12 {
		t.Fatalf("prompt = %+v", pane.Prompt)
	}

	block := make(chan struct{})
	h.f.mu.Lock()
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		<-block
		return pA, nil
	}
	h.f.mu.Unlock()
	t1 := t0.Add(time.Second)
	h.a.now = func() time.Time { return t1 }
	n := len(h.f.promptReads())
	timers := h.promptTimers()
	if len(timers) != 1 {
		t.Fatalf("%d reads on their timers", len(timers))
	}
	timers[0].stopped = true
	timers[0].fn()
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) > n })

	t2 := t1.Add(10 * time.Millisecond)
	h.a.now = func() time.Time { return t2 }
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatOther))
	h.a.AfterFrame()
	if pane.Prompt.Open {
		t.Fatalf("the conversation before's prompt still shows: %+v", pane.Prompt)
	}
	// And back, before the read comes: it is still of a conversation before.
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	h.a.AfterFrame()
	h.f.mu.Lock()
	h.f.prompt = nil
	h.f.mu.Unlock()
	h.f.answerPrompt(pB)
	close(block)
	until(t, h.p.drain, func() bool { return len(h.promptTimers()) >= 1 })
	if pane.Prompt.Open {
		t.Fatalf("a read of the conversation before placed its prompt: %+v", pane.Prompt)
	}
	t3 := t2.Add(chatPromptEvery)
	h.a.now = func() time.Time { return t3 }
	for _, timer := range h.promptTimers() {
		timer.stopped = true
		timer.fn()
	}
	until(t, h.p.drain, func() bool { return pane.Prompt.Open })
	if pane.Prompt.First != 5 || !pane.Prompt.Since.Equal(t3) {
		t.Fatalf("the new conversation's prompt: %+v", pane.Prompt)
	}
}

// TestChatPromptHoldWhenOnlyShownWhole: a prompt only ever read at another size than the
// terminal's, so shown whole, still holds the keys after Enter through a read that finds
// none, and the next is armed anew.
func TestChatPromptHoldWhenOnlyShownWhole(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	pA := chatPromptAt(12, rows-2)
	pA.Cols, pA.Rows, pA.ID = cols+1, rows, id
	none := chatPromptNone(rows - 2)
	none.Cols, none.Rows = cols+1, rows
	h.f.answerPrompt(pA)
	t0 := time.Date(2026, 11, 21, 13, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	if !pane.Prompt.Open || pane.Prompt.First != 0 {
		t.Fatalf("prompt = %+v", pane.Prompt)
	}
	tab := h.a.terminals["one"]
	h.f.answerPrompt(none, pA)
	t1 := t0.Add(time.Second)
	h.a.now = func() time.Time { return t1 }
	pane.EnterPrompt()
	h.a.terminalPromptKey(tab, 0, ui.KeyEnter)
	h.a.now = func() time.Time { return t1.Add(chatPromptHoldSettle) }
	h.nextRead(t)
	if !pane.Prompt.Hold {
		t.Fatalf("a read of none ended the hold: %+v", pane.Prompt)
	}
	t2 := t1.Add(2 * chatPromptHoldSettle)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if pane.Prompt.Hold || !pane.Prompt.Since.Equal(t2) {
		t.Fatalf("the next prompt: %+v", pane.Prompt)
	}

	// A read of none, no key held, holds the keys till a read tells what shows; the
	// prompt found then is armed anew and takes keys again. Once a hold after a key
	// gives up, what shows is armed anew.
	h.f.answerPrompt(none, pA, none, none, none)
	t3 := t2.Add(time.Second)
	h.a.now = func() time.Time { return t3 }
	h.nextRead(t)
	if !pane.Prompt.Open || !pane.Prompt.Hold || !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatalf("after a read of none: %+v", pane.Prompt)
	}
	t35 := t3.Add(time.Second / 2)
	h.a.now = func() time.Time { return t35 }
	h.nextRead(t)
	if !pane.Prompt.Open || pane.Prompt.Hold || !pane.Prompt.Since.Equal(t35) {
		t.Fatalf("the prompt after a read of none: %+v", pane.Prompt)
	}
	t4 := t35.Add(time.Second)
	h.a.now = func() time.Time { return t4 }
	pane.EnterPrompt()
	if h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatalf("Enter did not go in to the prompt armed anew: %+v", pane.Prompt)
	}
	h.a.now = func() time.Time { return t4.Add(chatPromptHoldSettle) }
	h.nextRead(t)
	if !pane.Prompt.Hold {
		t.Fatalf("a read of none before the key ended the hold after it: %+v", pane.Prompt)
	}
	h.nextRead(t)
	t5 := t4.Add(3 * chatPromptHoldSettle)
	h.a.now = func() time.Time { return t5 }
	h.nextRead(t)
	if pane.Prompt.Open && (pane.Prompt.Hold || !pane.Prompt.Since.Equal(t5)) {
		t.Fatalf("the hold gave up without arming what shows: %+v", pane.Prompt)
	}
}

// TestChatPromptWholeScreenThenSameIDArmed: a read at another size than the terminal's
// that finds none shows the whole screen; the prompt recognized after it is armed anew,
// though its id is the one before (the same command asked again).
func TestChatPromptWholeScreenThenSameIDArmed(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	pA := chatPromptAt(12, rows-2)
	pA.Cols, pA.Rows, pA.ID = cols, rows, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	none := chatPromptNone(rows - 2)
	none.Cols, none.Rows = cols+1, rows
	h.f.answerPrompt(pA, none, pA)
	t0 := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	if !pane.Prompt.Open || pane.Prompt.First != 12 || !pane.Prompt.Since.Equal(t0) {
		t.Fatalf("prompt = %+v", pane.Prompt)
	}
	t1 := t0.Add(time.Second)
	h.a.now = func() time.Time { return t1 }
	h.nextRead(t)
	if !pane.Prompt.Open || pane.Prompt.First != 0 {
		t.Fatalf("after a read of none at another size: %+v", pane.Prompt)
	}
	t2 := t1.Add(time.Second)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if pane.Prompt.First != 12 || !pane.Prompt.Since.Equal(t2) {
		t.Fatalf("the prompt recognized after: %+v", pane.Prompt)
	}
}

// TestChatPromptGapThenSameIDArmed: a read of none between two prompts, no key held,
// makes the next another, armed anew though its id is the one before (two alike, as
// another client answered the first and opened the next's Write-in...).
func TestChatPromptGapThenSameIDArmed(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	pA := chatPromptAt(12, rows-2)
	pA.Cols, pA.Rows, pA.ID = cols, rows, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	none := chatPromptNone(rows - 2)
	none.Cols, none.Rows = cols, rows
	h.f.answerPrompt(pA, pA, none, pA)
	t0 := time.Date(2026, 11, 21, 15, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	if !pane.Prompt.Open || !pane.Prompt.Since.Equal(t0) {
		t.Fatalf("prompt = %+v", pane.Prompt)
	}
	// The same, read again: not armed anew.
	h.a.now = func() time.Time { return t0.Add(time.Second) }
	h.nextRead(t)
	if !pane.Prompt.Since.Equal(t0) {
		t.Fatalf("the same prompt read again was armed anew: %+v", pane.Prompt)
	}
	t1 := t0.Add(2 * time.Second)
	h.a.now = func() time.Time { return t1 }
	h.nextRead(t)
	if !pane.Prompt.Open || !pane.Prompt.Since.Equal(t0) {
		t.Fatalf("one read of none closed the prompt, or armed it anew: %+v", pane.Prompt)
	}
	// Till the next read, no key goes in: another prompt may be drawn already.
	tab := h.a.terminals["one"]
	if !pane.Prompt.Hold || !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatalf("Enter goes in after a read of none: %+v", pane.Prompt)
	}
	t2 := t1.Add(time.Second)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if !pane.Prompt.Open || !pane.Prompt.Since.Equal(t2) || pane.Prompt.Hold {
		t.Fatalf("the prompt after a read of none: %+v", pane.Prompt)
	}
}

// TestChatPromptGapHoldGivesUp: reads that keep finding none at another size leave
// the whole screen shown; the keys held after the first take keys again, armed anew,
// rather than for good.
func TestChatPromptGapHoldGivesUp(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	pA := chatPromptAt(12, rows-2)
	pA.Cols, pA.Rows, pA.ID = cols, rows, "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	none := chatPromptNone(rows - 2)
	none.Cols, none.Rows = cols+1, rows
	h.f.answerPrompt(pA, none, none, none)
	t0 := time.Date(2026, 11, 21, 16, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	tab := h.a.terminals["one"]
	t1 := t0.Add(time.Second)
	h.a.now = func() time.Time { return t1 }
	h.nextRead(t)
	if !pane.Prompt.Open || !pane.Prompt.Hold || !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatalf("after a read of none: %+v", pane.Prompt)
	}
	t2 := t1.Add(time.Second)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if !pane.Prompt.Open || pane.Prompt.Hold || !pane.Prompt.Since.Equal(t2) {
		t.Fatalf("the keys stayed held: %+v", pane.Prompt)
	}
	t3 := t2.Add(time.Second)
	h.a.now = func() time.Time { return t3 }
	h.nextRead(t)
	if pane.Prompt.Hold || !pane.Prompt.Since.Equal(t2) {
		t.Fatalf("armed anew again: %+v", pane.Prompt)
	}
	pane.EnterPrompt()
	if h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatalf("Enter did not go in: %+v", pane.Prompt)
	}
}

// TestChatPromptGapHoldEndsOnError: keys held for a read of none are not held for as
// long as reads fail: what shows is armed anew.
func TestChatPromptGapHoldEndsOnError(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	pA := chatPromptAt(12, rows-2)
	pA.Cols, pA.Rows, pA.ID = cols, rows, "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	none := chatPromptNone(rows - 2)
	none.Cols, none.Rows = cols, rows
	screens := []proto.ChatPromptResult{pA, none}
	h.f.mu.Lock()
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		h.f.mu.Lock()
		defer h.f.mu.Unlock()
		if len(screens) == 0 {
			return proto.ChatPromptResult{}, errors.New("read failed")
		}
		r := screens[0]
		screens = screens[1:]
		return r, nil
	}
	h.f.mu.Unlock()
	t0 := time.Date(2026, 11, 21, 17, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	tab := h.a.terminals["one"]
	t1 := t0.Add(time.Second)
	h.a.now = func() time.Time { return t1 }
	h.nextRead(t)
	if !pane.Prompt.Open || !pane.Prompt.Hold {
		t.Fatalf("after a read of none: %+v", pane.Prompt)
	}
	t2 := t1.Add(time.Second)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if !pane.Prompt.Open || pane.Prompt.Hold || !pane.Prompt.Since.Equal(t2) || pane.Prompt.First != 0 || pane.Prompt.Last != rows-1 {
		t.Fatalf("a failed read left the keys held, or not all of the screen shown: %+v", pane.Prompt)
	}
	pane.EnterPrompt()
	if h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatalf("Enter did not go in: %+v", pane.Prompt)
	}
}

// TestChatPromptKeyHoldErrorShowsWhole: after Enter, a read of none and then a failed
// read: the hold ends as for any failed read, and all of the screen shows, as the next
// prompt may be anywhere on it.
func TestChatPromptKeyHoldErrorShowsWhole(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	pA := chatPromptAt(3, 6)
	pA.Cols, pA.Rows, pA.ID = cols, rows, "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	none := chatPromptNone(rows - 2)
	none.Cols, none.Rows = cols, rows
	screens := []proto.ChatPromptResult{pA, none}
	h.f.mu.Lock()
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		h.f.mu.Lock()
		defer h.f.mu.Unlock()
		if len(screens) == 0 {
			return proto.ChatPromptResult{}, errors.New("read failed")
		}
		r := screens[0]
		screens = screens[1:]
		return r, nil
	}
	h.f.mu.Unlock()
	t0 := time.Date(2026, 11, 21, 18, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	if !pane.Prompt.Open || pane.Prompt.First != 3 {
		t.Fatalf("prompt = %+v", pane.Prompt)
	}
	tab := h.a.terminals["one"]
	t1 := t0.Add(time.Second)
	h.a.now = func() time.Time { return t1 }
	pane.EnterPrompt()
	if h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("the Enter that answers the prompt was held")
	}
	h.a.now = func() time.Time { return t1.Add(chatPromptHoldSettle) }
	h.nextRead(t)
	if !pane.Prompt.Hold || pane.Prompt.First != 3 {
		t.Fatalf("after a read of none: %+v", pane.Prompt)
	}
	t2 := t1.Add(2 * chatPromptHoldSettle)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if pane.Prompt.Hold || pane.Prompt.First != 0 || pane.Prompt.Last != rows-1 || !pane.Prompt.Since.Equal(t2) {
		t.Fatalf("after a failed read: %+v", pane.Prompt)
	}
}

// TestChatPromptGoneDropsKeys: the prompt the user went into goes (the wait ends)
// before a frame takes the keyboard back: keys the terminal still gets are dropped, as
// the Chat shows in its place.
func TestChatPromptGoneDropsKeys(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	pA := chatPromptAt(12, rows-2)
	pA.Cols, pA.Rows, pA.ID = cols, rows, "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	none := chatPromptNone(rows - 2)
	none.Cols, none.Rows = cols, rows
	h.f.answerPrompt(pA, none, none)
	t0 := time.Date(2026, 11, 21, 19, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	tab := h.a.terminals["one"]
	pane.EnterPrompt()
	for i := 1; i <= chatPromptGone; i++ {
		h.a.now = func() time.Time { return t0.Add(time.Duration(i) * time.Second) }
		h.nextRead(t)
	}
	if pane.Prompt.Open {
		t.Fatalf("prompt still open: %+v", pane.Prompt)
	}
	if !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("Enter went to the terminal of a prompt gone")
	}
	// With no tmux the terminal shows in place of the Chat, whatever was chosen: keys
	// go to it.
	h.a.m.NoTmux = true
	if h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("Enter dropped in the terminal shown with no tmux")
	}
}

// TestChatPromptKeyHoldFirstReadErrorShowsWhole: after Enter the first read fails:
// nothing tells what the key did, so all of the screen shows, armed anew.
func TestChatPromptKeyHoldFirstReadErrorShowsWhole(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()
	cols, rows := ct.term.Size()
	pA := chatPromptAt(3, 6)
	pA.Cols, pA.Rows, pA.ID = cols, rows, "abababababababababababababababababababababababababababababababab"
	reads := 0
	h.f.mu.Lock()
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		h.f.mu.Lock()
		defer h.f.mu.Unlock()
		reads++
		if reads == 2 {
			return proto.ChatPromptResult{}, errors.New("read failed")
		}
		return pA, nil
	}
	h.f.mu.Unlock()
	t0 := time.Date(2026, 11, 21, 20, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	tab := h.a.terminals["one"]
	t1 := t0.Add(time.Second)
	h.a.now = func() time.Time { return t1 }
	pane.EnterPrompt()
	if h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("the Enter that answers the prompt was held")
	}
	t2 := t1.Add(chatPromptHoldSettle)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if pane.Prompt.Hold || pane.Prompt.First != 0 || pane.Prompt.Last != rows-1 || !pane.Prompt.Since.Equal(t2) {
		t.Fatalf("after a failed read: %+v", pane.Prompt)
	}
	// Gone into whole, then the same prompt recognized: armed anew, as one in place of
	// a whole-screen fallback.
	t3 := t2.Add(time.Second)
	h.a.now = func() time.Time { return t3 }
	pane.EnterPrompt()
	h.nextRead(t)
	if pane.Prompt.First != 3 || !pane.Prompt.Since.Equal(t3) || pane.PromptEntered() {
		t.Fatalf("the prompt recognized after the whole screen: %+v", pane.Prompt)
	}
	if !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("Enter went into the prompt recognized after the whole screen")
	}
}

func TestChatPromptFallbackToRecognizedAndKeyHoldRearm(t *testing.T) {
	h := chatApp(t)
	ct := h.term(t, "one")
	pane := h.shown(t)
	h.p.drain()

	// The reads are of the terminal's size, or the whole screen shows.
	cols, rows := ct.term.Size()
	sized := func(r proto.ChatPromptResult) proto.ChatPromptResult {
		r.Cols, r.Rows = cols, rows
		return r
	}
	idA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	idB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	pA := sized(chatPromptAt(12, rows-2))
	pA.ID = idA
	pB := sized(chatPromptAt(12, rows-2))
	pB.ID = idB
	none := sized(chatPromptNone(rows - 2))

	// 1. Unknown whole-screen fallback (ID == "") followed by first recognized prompt (ID == idA)
	// must update Since so the newly recognized prompt gets its full 500ms guard.
	h.f.answerPrompt(none, none, pA)
	t0 := time.Date(2026, 11, 21, 11, 0, 0, 0, time.UTC)
	h.waiting(t, t0)
	t1 := t0.Add(chatPromptGrace)
	h.a.now = func() time.Time { return t1 }
	h.nextRead(t)
	if !pane.Prompt.Open || !pane.Prompt.Since.Equal(t1) {
		t.Fatalf("fallback prompt = %+v", pane.Prompt)
	}
	t2 := t1.Add(600 * time.Millisecond)
	h.a.now = func() time.Time { return t2 }
	h.nextRead(t)
	if !pane.Prompt.Since.Equal(t2) || pane.Prompt.First != 12 {
		t.Fatalf("transition from fallback to recognized prompt did not re-arm Since: %+v", pane.Prompt)
	}

	// 2. Enter in the embedded prompt goes through and holds the keys after it: the next
	// read comes chatPromptHoldSettle on, in place of the one on its timer.
	tab := h.a.terminals["one"]
	h.f.answerPrompt(pB, pB)
	t3 := t2.Add(600 * time.Millisecond)
	h.a.now = func() time.Time { return t3 }
	if !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("Enter went into a prompt the user did not go into")
	}
	pane.EnterPrompt()
	if h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("the Enter that answers the prompt was held")
	}
	if !pane.Prompt.Hold {
		t.Fatalf("no hold after Enter: %+v", pane.Prompt)
	}
	timers := h.promptTimers()
	if len(timers) != 1 || timers[0].d != chatPromptHoldSettle {
		t.Fatalf("read after Enter: %d timers, %+v", len(timers), timers)
	}
	for _, key := range []ui.Key{ui.KeyEnter, ui.Key1, ui.KeyEscape, ui.KeyDown} {
		if !h.a.terminalPromptKey(tab, 0, key) {
			t.Fatalf("key %v went through while held", key)
		}
	}

	// 3. The read after it finds another prompt in place: the keys go again, and the
	// prompt is armed anew, so the next Enter waits its 500 ms.
	t4 := t3.Add(chatPromptHoldSettle)
	h.a.now = func() time.Time { return t4 }
	h.nextRead(t)
	if pane.Prompt.Hold || !pane.Prompt.Since.Equal(t4) {
		t.Fatalf("after the read that found another prompt: %+v", pane.Prompt)
	}
	// Till the user goes into it, keys that come before the view takes the keyboard
	// back from the prompt answered are dropped (DESIGN §9.20).
	if !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("Enter went through to the prompt armed anew")
	}
	pane.EnterPrompt()
	if h.a.terminalPromptKey(tab, 0, ui.KeyDown) {
		t.Fatal("keys still held once gone into")
	}

	// 4. The same prompt after Enter (as a choice that changes nothing): the hold ends and
	// the prompt keeps its Since, so the user goes on in it.
	t5 := t4.Add(time.Second)
	h.a.now = func() time.Time { return t5 }
	h.a.terminalPromptKey(tab, 0, ui.KeyEnter)
	h.a.now = func() time.Time { return t5.Add(chatPromptHoldSettle) }
	h.nextRead(t)
	if pane.Prompt.Hold || !pane.Prompt.Since.Equal(t4) {
		t.Fatalf("after the read that found the same prompt: %+v", pane.Prompt)
	}

	// 5. A read asked for before the key comes back after it: it shows nothing of what
	// the key did, so it places nothing, and the hold waits for the next.
	block := make(chan struct{})
	h.f.mu.Lock()
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		<-block
		return pA, nil
	}
	h.f.mu.Unlock()
	t6 := t5.Add(time.Second)
	h.a.now = func() time.Time { return t6 }
	timers = h.promptTimers()
	if len(timers) != 1 {
		t.Fatalf("%d reads on their timers", len(timers))
	}
	n := len(h.f.promptReads())
	timers[0].stopped = true
	timers[0].fn()
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) > n })
	h.a.now = func() time.Time { return t6.Add(10 * time.Millisecond) }
	h.a.terminalPromptKey(tab, 0, ui.KeyEnter)
	if len(h.promptTimers()) != 0 {
		t.Fatal("a second read while one is on its way")
	}
	h.f.mu.Lock()
	h.f.prompt = nil
	h.f.mu.Unlock()
	h.f.answerPrompt(pB)
	close(block)
	until(t, h.p.drain, func() bool { return len(h.promptTimers()) == 1 })
	if !pane.Prompt.Hold || pane.Prompt.Since.Equal(t6) || !pane.Prompt.Since.Equal(t4) {
		t.Fatalf("a stale read placed what it found: %+v", pane.Prompt)
	}
	h.a.now = func() time.Time { return t6.Add(10*time.Millisecond + chatPromptHoldSettle) }
	h.nextRead(t)
	if pane.Prompt.Hold {
		t.Fatalf("hold outlived the fresh read: %+v", pane.Prompt)
	}

	// 6. The read after the key finds no prompt, as between two: the keys stay held and
	// the prompt shows, till the next read finds the next prompt, armed anew though it
	// reads as the one answered (the same command asked again).
	pC := sized(chatPromptAt(12, rows-2))
	pC.ID = idB
	h.f.answerPrompt(none, pC)
	t7 := t6.Add(time.Second)
	h.a.now = func() time.Time { return t7 }
	h.a.terminalPromptKey(tab, 0, ui.KeyEnter)
	h.a.now = func() time.Time { return t7.Add(chatPromptHoldSettle) }
	h.nextRead(t)
	if !pane.Prompt.Hold || !pane.Prompt.Open {
		t.Fatalf("a read between two prompts ended the hold: %+v", pane.Prompt)
	}
	if !h.a.terminalPromptKey(tab, 0, ui.KeyEnter) {
		t.Fatal("repeat Enter went through between two prompts")
	}
	t8 := t7.Add(2 * chatPromptHoldSettle)
	h.a.now = func() time.Time { return t8 }
	h.nextRead(t)
	if pane.Prompt.Hold || !pane.Prompt.Since.Equal(t8) {
		t.Fatalf("the next prompt: %+v", pane.Prompt)
	}

	// 6b. A read after the key at another size than the terminal's, which found no
	// prompt, tells no more: held still, and the next prompt is armed anew.
	mismatch := none
	mismatch.Cols = cols + 1
	h.f.answerPrompt(mismatch, pC)
	t8b := t8.Add(time.Second)
	h.a.now = func() time.Time { return t8b }
	pane.EnterPrompt()
	h.a.terminalPromptKey(tab, 0, ui.KeyEnter)
	h.a.now = func() time.Time { return t8b.Add(chatPromptHoldSettle) }
	h.nextRead(t)
	if !pane.Prompt.Hold {
		t.Fatalf("a read at another size ended the hold: %+v", pane.Prompt)
	}
	t8c := t8b.Add(2 * chatPromptHoldSettle)
	h.a.now = func() time.Time { return t8c }
	h.nextRead(t)
	if pane.Prompt.Hold || !pane.Prompt.Since.Equal(t8c) || pane.Prompt.First != 12 {
		t.Fatalf("the prompt after a read at another size: %+v", pane.Prompt)
	}

	// 7. A stale read that says the agent is idle neither ends the hold nor takes the
	// prompt away: only a read from after the key tells.
	idle := pC
	idle.Open, idle.First = false, nil
	idle.Agent = &proto.PaneAgent{Kind: proto.AgentClaude, PID: 4711, State: proto.StateIdle}
	block = make(chan struct{})
	h.f.mu.Lock()
	h.f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		<-block
		return idle, nil
	}
	h.f.mu.Unlock()
	t9 := t8c.Add(time.Second)
	h.a.now = func() time.Time { return t9 }
	timers = h.promptTimers()
	if len(timers) != 1 {
		t.Fatalf("%d reads on their timers", len(timers))
	}
	n = len(h.f.promptReads())
	timers[0].stopped = true
	timers[0].fn()
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) > n })
	h.a.now = func() time.Time { return t9.Add(10 * time.Millisecond) }
	pane.EnterPrompt()
	h.a.terminalPromptKey(tab, 0, ui.KeyEnter)
	close(block)
	until(t, h.p.drain, func() bool { return len(h.promptTimers()) == 1 })
	if !pane.Prompt.Hold || !pane.Prompt.Open {
		t.Fatalf("a stale read ended the hold: %+v", pane.Prompt)
	}
	h.f.mu.Lock()
	h.f.prompt = nil
	h.f.mu.Unlock()
	h.f.answerPrompt(pC)
	h.a.now = func() time.Time { return t9.Add(10*time.Millisecond + chatPromptHoldSettle) }
	h.nextRead(t)
	if pane.Prompt.Hold || !pane.Prompt.Open {
		t.Fatalf("after the fresh read: %+v", pane.Prompt)
	}
	// The same word of idle, read fresh, does end the wait: step 7 is not vacuous.
	h.f.answerPrompt(idle)
	timers = h.promptTimers()
	if len(timers) != 1 {
		t.Fatalf("%d reads on their timers", len(timers))
	}
	timers[0].stopped = true
	timers[0].fn()
	until(t, h.p.drain, func() bool { return !pane.Prompt.Open })
}
