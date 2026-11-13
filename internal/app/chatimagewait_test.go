package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestChatImagePath(t *testing.T) {
	for p, want := range map[string]bool{
		"/u/a.png": true, "/u/a.PNG": true, "/u/a.jpg": true, "/u/a.jpeg": true, "/u/a.gif": true, "/u/a.webp": true,
		"/u/a.bmp": false, "/u/a.txt": false, "/u/png": false, "/u/a.png.txt": false, "/u/a": false,
	} {
		if got := chatImagePath(p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}

// pollTimers are the image placeholder checks on their way.
func (h *chatHarness) pollTimers() []*fakeTimer {
	var out []*fakeTimer
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatImagePoll {
			out = append(out, timer)
		}
	}
	return out
}

// poll lets the image check on its way go, and waits for what the server said of it.
func (h *chatHarness) poll(t *testing.T) {
	t.Helper()
	polls := h.pollTimers()
	if len(polls) != 1 {
		t.Fatalf("%d image checks on their way", len(polls))
	}
	n := len(h.f.readyChecks())
	polls[0].stopped = true
	polls[0].fn()
	until(t, h.p.drain, func() bool {
		return len(h.f.readyChecks()) > n && !h.a.chats["one"].send.busy || len(h.pollTimers()) > 0 || len(h.enterTimers()) > 0
	})
	h.p.drain()
	h.a.AfterFrame()
}

// sendImages is send for a send whose first paste is an image's path: what follows is a
// check on its way, not an Enter.
func (h *chatHarness) sendImages(t *testing.T, pane *view.ChatPane, text string) {
	t.Helper()
	n := len(h.f.readyChecks())
	pane.Draft = text
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: text})
	until(t, h.p.drain, func() bool {
		return len(h.f.readyChecks()) > n && (!h.a.chats["one"].send.busy || len(h.pollTimers()) > 0)
	})
	h.a.AfterFrame()
}

// placeholders has the server find this many image placeholders in the agent's box.
func (h *chatHarness) placeholders(n int) {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	h.f.ready = func(p proto.ChatReadyParams) (proto.ChatReadyResult, error) {
		if p.Images > n {
			return proto.ChatReadyResult{Reason: proto.ChatReadyImages}, nil
		}
		return proto.ChatReadyResult{Ready: true}, nil
	}
}

func readyImages(checks []proto.ChatReadyParams) []int {
	var out []int
	for _, c := range checks {
		out = append(out, c.Images)
	}
	return out
}

// TestChatSendWaitsForImagePlaceholders: Claude attaches a pasted image only once it has
// read it (ADR-0042). After each image's path the send asks the server until the box
// holds that many placeholders; other files and the text go after chatEnterAfter.
func TestChatSendWaitsForImagePlaceholders(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.placeholders(0)
	chatReadyAttachments(h, "/uploads/a.png", "/uploads/notes.txt", "/uploads/B.JPG")
	h.sendImages(t, pane, "body")
	want := bracketed("/uploads/a.png ")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	if len(h.enterTimers()) != 0 || len(h.pollTimers()) != 1 || !pane.Sending {
		t.Fatalf("after the image: enters %d, polls %d, sending %v", len(h.enterTimers()), len(h.pollTimers()), pane.Sending)
	}
	// Not there yet: asked again, nothing more pasted.
	h.poll(t)
	h.poll(t)
	if ct.input() != want || !pane.Sending {
		t.Fatalf("went on before the placeholder: %q", ct.input())
	}
	h.placeholders(1)
	h.poll(t)
	want += bracketed("/uploads/notes.txt ")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	h.enter(t)
	want += bracketed("/uploads/B.JPG ")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	h.poll(t)
	if ct.input() != want {
		t.Fatalf("went on with one placeholder for two images: %q", ct.input())
	}
	h.placeholders(2)
	h.poll(t)
	want += bracketed("body")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	h.enter(t)
	until(t, h.p.drain, func() bool { return ct.input() == want+"\r" })
	if pane.Sending || pane.Send != view.ChatSendReady {
		t.Fatalf("after Enter: sending %v, send %v", pane.Sending, pane.Send)
	}
	if got := readyImages(h.f.readyChecks()); !slices.Equal(got, []int{0, 1, 1, 1, 2, 2}) {
		t.Fatalf("checks asked for %v images", got)
	}
	for _, c := range h.f.readyChecks() {
		if c.Session != "one" || c.Agent != proto.AgentClaude || c.Interrupt {
			t.Fatalf("check %+v", c)
		}
	}
}

// TestChatSendImageOnlyGoesWithItsPlaceholder: no text, Enter right after the last image
// is attached.
func TestChatSendImageOnlyGoesWithItsPlaceholder(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.placeholders(1)
	chatReadyAttachments(h, "/uploads/a.webp")
	h.sendImages(t, pane, "")
	want := bracketed("/uploads/a.webp ")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	h.poll(t)
	until(t, h.p.drain, func() bool { return ct.input() == want+"\r" })
	if pane.Sending {
		t.Fatal("still sending")
	}
}

// TestChatSendImageWaitStops: whatever else the server says, a failed call, or no
// placeholder in time leaves the rest unsent, the image's path in the agent's box.
func TestChatSendImageWaitStops(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  proto.ChatReadyResult
		err  error
		want view.ChatSend
	}{
		{"running", proto.ChatReadyResult{Reason: proto.ChatReadyRunning}, nil, view.ChatSendHeld},
		{"waiting", proto.ChatReadyResult{Reason: proto.ChatReadyWaiting}, nil, view.ChatSendHeld},
		{"no agent", proto.ChatReadyResult{Reason: proto.ChatReadyNoAgent}, nil, view.ChatSendImages},
		{"mode", proto.ChatReadyResult{Reason: proto.ChatReadyInMode}, nil, view.ChatSendImages},
		{"unknown", proto.ChatReadyResult{Reason: "future"}, nil, view.ChatSendImages},
		{"ready with a reason", proto.ChatReadyResult{Ready: true, Reason: "future"}, nil, view.ChatSendImages},
		{"failed", proto.ChatReadyResult{}, errors.New("gone"), view.ChatSendImages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, pane, ct := chatSending(t)
			chatReadyAttachments(h, "/uploads/a.png")
			h.sendImages(t, pane, "body")
			want := bracketed("/uploads/a.png ")
			until(t, h.p.drain, func() bool { return ct.input() == want })
			h.f.answerReady(tc.res, tc.err)
			h.poll(t)
			if ct.input() != want || pane.Sending || pane.Send != tc.want || len(h.pollTimers()) != 0 || len(h.enterTimers()) != 0 {
				t.Fatalf("input %q sending %v send %v", ct.input(), pane.Sending, pane.Send)
			}
			// The text never reached the agent: it is back in the box.
			if pane.Draft != "body" {
				t.Fatalf("draft %q", pane.Draft)
			}
		})
	}
}

func TestChatSendImageWaitGivesUp(t *testing.T) {
	h, pane, ct := chatSending(t)
	now := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	h.placeholders(0)
	chatReadyAttachments(h, "/uploads/a.png")
	h.sendImages(t, pane, "body")
	want := bracketed("/uploads/a.png ")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	now = now.Add(chatImageWaitMost - time.Millisecond)
	h.poll(t)
	if len(h.pollTimers()) != 1 || !pane.Sending {
		t.Fatal("gave up before the time")
	}
	now = now.Add(time.Millisecond)
	h.poll(t)
	if ct.input() != want || pane.Sending || pane.Send != view.ChatSendImages || len(h.pollTimers()) != 0 || pane.Draft != "body" {
		t.Fatalf("input %q sending %v send %v draft %q", ct.input(), pane.Sending, pane.Send, pane.Draft)
	}
}

// TestChatSendImageWaitHoldsWhenHookStarts: a turn that begins while the send waits stops
// it as between any two pastes, without asking the server.
func TestChatSendImageWaitHoldsWhenHookStarts(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.placeholders(0)
	chatReadyAttachments(h, "/uploads/a.png")
	h.sendImages(t, pane, "body")
	want := bracketed("/uploads/a.png ")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	n := len(h.f.readyChecks())
	h.status(proto.StateRunning)
	polls := h.pollTimers()
	if len(polls) != 1 {
		t.Fatalf("%d polls", len(polls))
	}
	polls[0].stopped = true
	polls[0].fn()
	h.p.drain()
	h.a.AfterFrame()
	if len(h.f.readyChecks()) != n || ct.input() != want || pane.Send != view.ChatSendHeld || pane.Sending || pane.Draft != "body" {
		t.Fatalf("checks %d→%d, input %q, send %v, draft %q", n, len(h.f.readyChecks()), ct.input(), pane.Send, pane.Draft)
	}
}

// TestChatSendStopKeepsWhatTheUserWrote: the unsent text goes back only to an empty box,
// and not at all once it was pasted.
func TestChatSendStopKeepsWhatTheUserWrote(t *testing.T) {
	t.Run("written since", func(t *testing.T) {
		h, pane, ct := chatSending(t)
		h.placeholders(0)
		chatReadyAttachments(h, "/uploads/a.png")
		h.sendImages(t, pane, "body")
		until(t, h.p.drain, func() bool { return ct.input() == bracketed("/uploads/a.png ") })
		pane.Draft = "next"
		h.f.answerReady(proto.ChatReadyResult{Reason: proto.ChatReadyNoAgent}, nil)
		h.poll(t)
		if pane.Send != view.ChatSendImages || pane.Draft != "next" {
			t.Fatalf("send %v draft %q", pane.Send, pane.Draft)
		}
	})
	t.Run("pasted", func(t *testing.T) {
		h, pane, ct := chatSending(t)
		h.placeholders(1)
		chatReadyAttachments(h, "/uploads/a.png")
		h.sendImages(t, pane, "body")
		h.poll(t)
		want := bracketed("/uploads/a.png ") + bracketed("body")
		until(t, h.p.drain, func() bool { return ct.input() == want })
		h.status(proto.StateRunning)
		h.enter(t)
		if ct.input() != want || pane.Send != view.ChatSendHeld || pane.Draft != "" {
			t.Fatalf("input %q send %v draft %q", ct.input(), pane.Send, pane.Draft)
		}
	})
}

// TestChatSendImageWaitForgottenWithTheChat: what the server says after the Chat moved
// on to another record does nothing.
func TestChatSendImageWaitForgottenWithTheChat(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.placeholders(1)
	chatReadyAttachments(h, "/uploads/a.png")
	h.sendImages(t, pane, "body")
	want := bracketed("/uploads/a.png ")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	polls := h.pollTimers()
	h.a.chatSendForget(h.a.chats["one"])
	polls[0].stopped = true
	polls[0].fn()
	h.p.drain()
	h.a.AfterFrame()
	if ct.input() != want || pane.Sending || len(h.enterTimers()) != 0 {
		t.Fatalf("input %q sending %v", ct.input(), pane.Sending)
	}
}

// TestChatSendDroppedGivesBackUnsentText: a send on its way is dropped when the user goes
// to the terminal (ADR-0023), the tab closes, the Chat reads another record, or the
// terminal or the connection goes; what it pasted stays in the terminal, and the text it
// hadn't pasted goes back to the box, unless the user wrote there since. What comes of
// the send's timer afterwards does nothing.
func TestChatSendDroppedGivesBackUnsentText(t *testing.T) {
	for _, tc := range []struct {
		name string
		drop func(h *chatHarness)
	}{
		{"terminal", func(h *chatHarness) { h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false}) }},
		{"record", func(h *chatHarness) { h.a.chatForget(h.a.chats["one"]) }},
		{"closed", func(h *chatHarness) { h.a.chatClosed("one") }},
		{"terminal gone", func(h *chatHarness) { delete(h.a.terminals, "one") }},
		// Nothing forgets the send then: its next step finds the connection gone.
		{"connection", func(h *chatHarness) { h.c.cancel() }},
	} {
		for _, wrote := range []string{"", "next"} {
			t.Run(tc.name+"/wrote-"+wrote, func(t *testing.T) {
				h, pane, ct := chatSending(t)
				h.placeholders(1)
				chatReadyAttachments(h, "/uploads/a.png", "/uploads/b.png")
				h.sendImages(t, pane, "body")
				want := bracketed("/uploads/a.png ")
				until(t, h.p.drain, func() bool { return ct.input() == want })
				if pane.Draft != "" {
					t.Fatalf("draft %q while sending", pane.Draft)
				}
				pane.Draft = wrote
				polls := h.pollTimers()
				tc.drop(h)
				if len(polls) == 1 {
					polls[0].stopped = true
					polls[0].fn()
				}
				h.p.drain()
				h.a.AfterFrame()
				give := "body"
				if wrote != "" {
					give = wrote
				}
				if pane.Draft != give || pane.Sending || ct.input() != want || len(h.pollTimers()) != 0 {
					t.Fatalf("draft %q sending %v input %q", pane.Draft, pane.Sending, ct.input())
				}
				// Once back, it is the user's: emptied again, nothing brings it back.
				pane.Draft = ""
				h.a.chatSendForget(h.a.chats["one"])
				if pane.Draft != "" {
					t.Fatalf("came back twice: %q", pane.Draft)
				}
			})
		}
	}
}

// TestChatSendDroppedAfterTextPasted: the text is in the terminal already, for the user to
// see to there: nothing goes back to the box.
func TestChatSendDroppedAfterTextPasted(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.placeholders(2)
	chatReadyAttachments(h, "/uploads/a.png")
	h.sendImages(t, pane, "body")
	h.poll(t)
	want := bracketed("/uploads/a.png ") + bracketed("body")
	until(t, h.p.drain, func() bool { return ct.input() == want })
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	if pane.Draft != "" || ct.input() != want || pane.Sending {
		t.Fatalf("draft %q input %q sending %v", pane.Draft, ct.input(), pane.Sending)
	}
}
