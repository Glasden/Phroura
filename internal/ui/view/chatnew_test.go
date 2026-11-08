package view

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
)

// chatNewWhere is what the Chat of chatModel says under its box: where it moves, the box does.
const chatNewWhere = "~/atlas/web"

// chatNew has a new session's Chat: the agent idle, nothing in its record yet.
func chatNew(m *Model) {
	chatIdle(m)
	m.Chats[m.Shown].Reset(nil)
}

// chatRect is where the element showing text or labeled s is.
func chatRect(t *testing.T, tt *ui.Tester, s string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("no %q in %q", s, tt.Texts())
	}
	return r
}

// chatCount is how many of the last frame's texts and labels are s.
func chatCount(tt *ui.Tester, s string) int {
	n := 0
	for _, x := range tt.Texts() {
		if x == s {
			n++
		}
	}
	return n
}

// chatSent has the box's text reach the agent, as the app says it did.
func chatSent(p *ChatPane) { p.Draft, p.Sent = "", p.Sent+1 }

// TestChatNewHoldsTheBoxInTheMiddle: a Chat with nothing in it holds the box in the
// middle under the agent's mark, as much room over the mark as under the box. The first
// send takes the box down to the bottom over Motion.Slow where motion is not reduced and
// at once where it is, the keyboard staying in it, and the mark goes; it stays there, as
// the record is still empty and as the first row lands.
func TestChatNewHoldsTheBoxInTheMiddle(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name    string
		opts    []uitest.Option
		desktop bool
		moves   bool
	}{
		{"animated", []uitest.Option{uitest.Animated()}, false, true},
		{"setting", nil, false, false},
		{"desktop", []uitest.Option{uitest.Animated()}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, m, tok := chatRunWith(t, chatNew, tc.opts...)
			if tc.desktop {
				tt.SetPreferences(ui.Preferences{TextScale: 1, ReduceMotion: true})
				chatSettle(tt)
			}
			p := m.Chats[m.Shown]
			mark := AgentInfoOf(p.Agent).Name
			marks := chatCount(tt, mark)
			middle, list := chatRect(t, tt, chatNewWhere), chatRect(t, tt, tx.ChatList())
			if !tt.Focused(tx.ChatComposer()) {
				t.Fatal("the box in the middle has no keyboard")
			}
			tt.Type("hello")
			chatSent(p)
			tt.Frame()
			tt.Advance(tok.Motion.Slow.Duration / 2)
			tt.Frame()
			half := chatRect(t, tt, chatNewWhere)
			chatSettle(tt)
			down := chatRect(t, tt, chatNewWhere)
			// The room under the box in the middle is how far it went down.
			above, under := list.H, (down.Y+down.H)-(middle.Y+middle.H)
			if under < 200 || above-under > 2 || under-above > 2 {
				t.Fatalf("not in the middle: %v over the mark, %v under the box", above, under)
			}
			if n := chatCount(tt, mark); n != marks-1 {
				t.Fatalf("%d of %q down, %d in the middle: the mark stays", n, mark, marks)
			}
			moved := half.Y > middle.Y+20 && half.Y < down.Y-20
			if tc.moves != moved {
				t.Fatalf("halfway at %v, from %v to %v: moved %v, want %v", half.Y, middle.Y, down.Y, moved, tc.moves)
			}
			if !tc.moves && half.Y != down.Y {
				t.Fatalf("halfway at %v, not at once at %v", half.Y, down.Y)
			}
			if !tt.Focused(tx.ChatComposer()) {
				t.Fatal("the box lost the keyboard on its way down")
			}
			// The first row lands: the box stays where it is.
			p.Append([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindUser, Text: "hello"}})
			chatSettle(tt)
			if r := chatRect(t, tt, chatNewWhere); r.Y != down.Y {
				t.Fatalf("the box moved again, to %v from %v", r.Y, down.Y)
			}
		})
	}
}

// TestChatNewStaysForARefusedSend: a send that never reached the agent, the server
// finding it not at its prompt, leaves the box in the middle under the mark, as does a
// command of the model picker, which comes to no Sent either.
func TestChatNewStaysForARefusedSend(t *testing.T) {
	tt, m, _ := chatRunWith(t, chatNew, uitest.Animated())
	p := m.Chats[m.Shown]
	middle := chatRect(t, tt, chatNewWhere)
	mark := AgentInfoOf(p.Agent).Name
	marks := chatCount(tt, mark)
	for _, send := range []ChatSend{ChatSendAway, ChatSendSwitching} {
		p.Sending = true
		chatSettle(tt)
		p.Sending, p.Send = false, send
		chatSettle(tt)
		// The line over the box saying why makes it taller, by as much over it as under.
		if r := chatRect(t, tt, chatNewWhere); r.Y > middle.Y+40 || chatCount(tt, mark) != marks {
			t.Fatalf("send %d: the box went to %v from %v, %d of %q", send, r.Y, middle.Y, chatCount(tt, mark), mark)
		}
	}
}

// TestChatNewGoesDownForThePrompt: the agent's prompt in a Chat with nothing in it yet,
// as a hook's at a new session's first tool, takes the box down to its place over it.
func TestChatNewGoesDownForThePrompt(t *testing.T) {
	tt, m, _ := chatRunWith(t, chatNew)
	p := m.Chats[m.Shown]
	middle := chatRect(t, tt, chatNewWhere)
	p.Prompt.Open = true
	chatSettle(tt)
	down := chatRect(t, tt, chatNewWhere)
	if down.Y < middle.Y+200 {
		t.Fatalf("the box at %v, from %v in the middle", down.Y, middle.Y)
	}
	// Answered, the record still empty: the box stays down.
	p.Prompt.Open = false
	chatSettle(tt)
	if r := chatRect(t, tt, chatNewWhere); r.Y < down.Y-50 {
		t.Fatalf("the prompt gone, the box went back up to %v from %v", r.Y, down.Y)
	}
}

// TestChatNewLoadsAtOnce: rows the record held as the Chat loaded it, by a reset as it
// shows again or the connection comes back, put the box down at once; rows that come
// as it shows, the agent at work on its own, take it down over Motion.Slow. A page of
// history on its way is no empty Chat either.
func TestChatNewLoadsAtOnce(t *testing.T) {
	row := []proto.ChatRow{{Offset: 1, Kind: proto.ChatKindUser, Text: "hello"}}
	for _, tc := range []struct {
		name  string
		add   func(p *ChatPane)
		moves bool
	}{
		{"by a reset", func(p *ChatPane) { p.Reset(row) }, false},
		{"as they come", func(p *ChatPane) { p.Append(row) }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, m, tok := chatRunWith(t, chatNew, uitest.Animated())
			p := m.Chats[m.Shown]
			middle := chatRect(t, tt, chatNewWhere)
			tc.add(p)
			tt.Frame()
			tt.Advance(tok.Motion.Slow.Duration / 2)
			tt.Frame()
			half := chatRect(t, tt, chatNewWhere)
			chatSettle(tt)
			down := chatRect(t, tt, chatNewWhere)
			if down.Y < middle.Y+200 {
				t.Fatalf("the box at %v, from %v in the middle", down.Y, middle.Y)
			}
			if moved := half.Y > middle.Y+20 && half.Y < down.Y-20; moved != tc.moves || !tc.moves && half.Y != down.Y {
				t.Fatalf("halfway at %v, from %v to %v: moved %v, want %v", half.Y, middle.Y, down.Y, moved, tc.moves)
			}
		})
	}
	t.Run("history", func(t *testing.T) {
		tx := locales.In("en")
		tt, m, _ := chatRunWith(t, chatNew)
		p := m.Chats[m.Shown]
		middle := chatRect(t, tt, chatNewWhere)
		p.More = true
		chatSettle(tt)
		if r := chatRect(t, tt, chatNewWhere); r.Y < middle.Y+200 || !tt.HasText(tx.ChatLoading()) {
			t.Fatalf("a page on its way: the box at %v, from %v; %q", r.Y, middle.Y, tt.Texts())
		}
	})
}

// TestChatNewComesInTheMiddle: a Chat that finds its record empty as it loads shows the
// box in the middle at once, not coming up from the bottom; so does one whose record
// another took the place of, as /clear has it, after the first had begun.
func TestChatNewComesInTheMiddle(t *testing.T) {
	tt, m, _ := chatRunWith(t, func(m *Model) {
		chatNew(m)
		m.Chats[m.Shown].Phase = ChatLoading
	}, uitest.Animated())
	p := m.Chats[m.Shown]
	loading := chatRect(t, tt, chatNewWhere)
	at := func(what string) float32 {
		t.Helper()
		p.Phase = ChatLive
		tt.Frame()
		tt.Frame()
		first := chatRect(t, tt, chatNewWhere)
		chatSettle(tt)
		if last := chatRect(t, tt, chatNewWhere); first.Y != last.Y || last.Y > loading.Y-200 {
			t.Fatalf("%s: loading at %v, then %v, settled at %v", what, loading.Y, first.Y, last.Y)
		}
		return first.Y
	}
	middle := at("new")

	// Begun, then another record: the app clears the pane and loads it.
	chatSent(p)
	chatSettle(tt)
	p.Clear()
	p.Phase = ChatLoading
	chatSettle(tt)
	if r := chatRect(t, tt, chatNewWhere); r.Y != loading.Y {
		t.Fatalf("loading the next record, the box at %v, not %v", r.Y, loading.Y)
	}
	if y := at("the next record"); y != middle {
		t.Fatalf("the next record's box at %v, the first's at %v", y, middle)
	}
}

// TestChatFirstMessageAtTheTop: what a short conversation holds stands at the top of the
// Chat, not over the box.
func TestChatFirstMessageAtTheTop(t *testing.T) {
	tx := locales.In("en")
	const said = "Make the empty state look like the design."
	tt, _, _ := chatRunWith(t, func(m *Model) {
		chatIdle(m)
		m.Chats[m.Shown].Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindUser, Text: said}})
	})
	list, msg := chatRect(t, tt, tx.ChatList()), chatRect(t, tt, said)
	if msg.Y-list.Y > 48 {
		t.Fatalf("the message at %v, the list from %v to %v", msg.Y, list.Y, list.Y+list.H)
	}
}
