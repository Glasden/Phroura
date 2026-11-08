package app

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/plugins/terminal"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// Sending from a Chat goes the way typing does (ADR-0023): the text is pasted into the
// session's terminal, and Enter follows. Enter at a prompt answers it, and text that
// reaches a shell runs there, so it goes only when nothing stands in the way: the agent
// idle or running as its hooks last said, the hooks new enough to say that it waits,
// and the server finding the agent in the pane's foreground (protocol §6.15).
const (
	// chatEnterAfter is how long after the paste Enter goes: an Enter that comes with
	// the end of the paste can be taken as part of it.
	chatEnterAfter = 50 * time.Millisecond
	// chatRefusedFor is how long what kept a send back stays on the Chat's bar.
	chatRefusedFor = 8 * time.Second
)

// chatSendState is the app's side of sending from one Chat.
type chatSendState struct {
	// busy says that a send is on its way, and gen goes up as one starts or the Chat
	// changes record, for what comes back of an earlier one.
	busy bool
	gen  int
	// refused is what kept the last send back, while it shows; clear cancels it.
	refused view.ChatSend
	clear   func()
}

// chatSendBlock is what stands in the way of sending from a session's Chat, as the app
// knows it: the server checks the pane besides. UI thread.
func (a *App) chatSendBlock(name string, cs *chatState) view.ChatSend {
	c := a.current
	if c == nil || !a.live(c) || c.chatQueue == nil {
		return view.ChatSendOffline
	}
	if !cs.pane.Available {
		return view.ChatSendEnded
	}
	st, ok := a.statuses[name]
	switch {
	case !ok || !st.hook || st.kind != cs.agent:
		// No hook of this agent's told what it is doing: it may wait at a prompt, where
		// Enter would answer, since before the app started. A status from the CLI tells
		// nothing of that, as anything in the session can run it.
		return view.ChatSendUnknown
	case st.state == proto.StateWaiting:
		return view.ChatSendWaiting
	case st.state != proto.StateIdle && st.state != proto.StateRunning:
		return view.ChatSendEnded
	}
	if s := a.chatSetup(cs); s != view.ChatSendReady {
		return s
	}
	if tab := a.terminals[name]; tab == nil || tab.term == nil {
		return view.ChatSendOffline
	}
	return view.ChatSendReady
}

// chatSetup says whether the hooks of the configuration directory holding the Chat's
// record are as this helper installs them: older ones lack the hook that tells of a
// prompt before it shows (ADR-0023), and the Chat is read only with them.
func (a *App) chatSetup(cs *chatState) view.ChatSend {
	s := a.setup
	if s == nil || !a.live(s.c) {
		return view.ChatSendChecking
	}
	report := s.report
	if report == nil && s.busy {
		report = s.seen
	}
	spec, ok := proto.LookupAgent(cs.agent)
	file, hooks := spec.SetupFileOf(proto.SetupHooks)
	root := chatConfigRoot(spec, cs.path)
	if !ok || !hooks || root == "" {
		return view.ChatSendSetup
	}
	if report == nil {
		return view.ChatSendChecking
	}
	want := path.Join(root, file)
	for _, t := range report.Targets {
		if t.Agent == cs.agent && t.Kind == proto.SetupHooks && t.Path == want {
			if t.Status == proto.SetupOK {
				return view.ChatSendReady
			}
			return view.ChatSendSetup
		}
	}
	if s.busy || !slices.Contains(s.opts.Dirs[cs.agent], root) {
		// The directory joins the next check, as its hook told of it (addHookRoot).
		return view.ChatSendChecking
	}
	return view.ChatSendSetup
}

// chatConfigRoot is the configuration directory a record lies in, by the agent's layout
// of them (protocol §6.7), "" when it doesn't fit it. addHookRoot reads it the same way.
func chatConfigRoot(spec proto.AgentSpec, record string) string {
	if spec.TranscriptDir == "" || !strings.HasPrefix(record, "/") {
		return ""
	}
	record = path.Clean(record)
	if path.Base(path.Dir(path.Dir(record))) != spec.TranscriptDir {
		return ""
	}
	if root := path.Dir(path.Dir(path.Dir(record))); root != "/" && proto.ValidSessionRoot(root) {
		return root
	}
	return ""
}

// chatSendSync shows what stands in the way of sending, and what the agent has still to
// read of what was sent. It runs after every frame, and asks for one more only if what
// shows changed. UI thread.
func (a *App) chatSendSync(name string, cs *chatState) {
	p := cs.pane
	send := a.chatSendBlock(name, cs)
	if send == view.ChatSendReady && cs.send.refused != view.ChatSendReady {
		send = cs.send.refused
	}
	queued := p.Queued
	if st := a.statuses[name].state; st != proto.StateRunning && st != proto.StateWaiting {
		// Idle, the agent has taken in what it queued: a turn's end reads the rest as
		// the next turn's prompt, which its record then holds. Ended, nothing will.
		queued = nil
	}
	if p.Send != send || p.Sending != cs.send.busy || len(p.Queued) != len(queued) {
		p.Send, p.Sending, p.Queued = send, cs.send.busy, queued
		a.o.Platform.Post(func() {})
	}
}

// chatSendRefused shows what kept a send back for a while. UI thread.
func (a *App) chatSendRefused(cs *chatState, why view.ChatSend) {
	a.chatSendClear(cs)
	cs.send.refused = why
	cs.send.clear = a.after(chatRefusedFor, func() {
		cs.send.refused, cs.send.clear = view.ChatSendReady, nil
		if !a.shutdown {
			a.AfterFrame()
		}
	})
}

func (a *App) chatSendClear(cs *chatState) {
	if cs.send.clear != nil {
		cs.send.clear()
	}
	cs.send.refused, cs.send.clear = view.ChatSendReady, nil
}

// chatSendForget drops a send on its way, and what the last one said: the Chat stopped,
// or reads another record. UI thread.
func (a *App) chatSendForget(cs *chatState) {
	a.chatSendClear(cs)
	cs.send.busy = false
	cs.send.gen++
	cs.pane.Queued = nil
}

// chatSend takes the user's send of text from a session's Chat. What stands in the way
// keeps it in the box; otherwise the server checks the pane first. UI thread.
func (a *App) chatSend(name, text string) {
	cs := a.chats[name]
	// Newlines as the box writes them: a carriage return copied in from elsewhere would
	// press Enter, were the paste ever not bracketed.
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	if cs == nil || cs.send.busy || strings.TrimSpace(text) == "" {
		return
	}
	a.chatChecked(name, cs, func(term *terminal.Terminal) {
		running := a.statuses[name].state == proto.StateRunning
		term.Paste(text)
		cs.pane.Draft = ""
		cs.pane.Sent++
		if running {
			cs.pane.Queued = append(slices.Clone(cs.pane.Queued), text)
		}
		// Busy till Enter goes: a send in the moment between would paste into this one.
		cs.send.busy = true
		gen := cs.send.gen
		a.after(chatEnterAfter, func() {
			if a.shutdown || cs.send.gen != gen {
				return
			}
			cs.send.busy = false
			defer a.AfterFrame()
			name, ok := a.chatName(cs)
			if !ok {
				return
			}
			if tab := a.terminals[name]; tab == nil || tab.term != term {
				return
			}
			// A prompt that came in these few milliseconds would take Enter as its
			// answer: the text stays in the agent's box, for the user to send there.
			if st := a.statuses[name].state; st != proto.StateIdle && st != proto.StateRunning {
				a.logf("chat send: Enter held back")
				a.chatSendRefused(cs, view.ChatSendHeld)
				return
			}
			term.Send([]byte{'\r'})
		})
	})
}

// chatInterrupt presses Esc in a session's terminal while its agent runs: what the
// agent takes as the user stopping it. Only running, as Esc at a prompt answers it, and
// only with the agent in the pane's foreground, as a send. UI thread.
func (a *App) chatInterrupt(name string) {
	cs := a.chats[name]
	if cs == nil || cs.send.busy || a.statuses[name].state != proto.StateRunning {
		return
	}
	a.chatChecked(name, cs, func(term *terminal.Terminal) {
		if a.statuses[name].state == proto.StateRunning {
			term.Send([]byte{0x1b})
		}
	})
}

// chatChecked has the server check the session's pane (protocol §6.15), and then, if it
// found the agent there and nothing changed meanwhile, does act with the session's
// terminal, on the UI thread. What kept it back shows for a while. UI thread.
func (a *App) chatChecked(name string, cs *chatState, act func(term *terminal.Terminal)) {
	a.chatSendClear(cs)
	if why := a.chatSendBlock(name, cs); why != view.ChatSendReady {
		a.chatSendSync(name, cs)
		return
	}
	c := a.current
	serve := c.chatQueue.serve
	cs.send.busy = true
	cs.send.gen++
	gen := cs.send.gen
	p := proto.ChatReadyParams{Session: name, Agent: cs.agent}
	a.chatSendSync(name, cs)
	// Not through the Chat's queue: nothing hangs on its order, and a page of history
	// before it would keep the user waiting.
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		res, err := serve.Ready(ctx, p)
		cancel()
		a.o.Platform.Post(func() {
			if a.shutdown || cs.send.gen != gen {
				return
			}
			cs.send.busy = false
			defer a.AfterFrame()
			now, ok := a.chatName(cs)
			switch {
			case !ok:
				return
			case err != nil:
				a.logf("chat send check failed (%s)", codeReason(err))
				a.chatSendRefused(cs, view.ChatSendFailed)
				return
			case now != name || a.current != c || !a.live(c):
				// What the server found is of the pane by the old name, which another
				// session can have taken, or of another connection.
				a.chatSendRefused(cs, view.ChatSendFailed)
				return
			case res.Ready && res.Reason == "":
			case res.Reason == proto.ChatReadyInMode:
				a.chatSendRefused(cs, view.ChatSendMode)
				return
			default:
				// Not ready, or ready with a reason, which no answer to a check says.
				a.chatSendRefused(cs, view.ChatSendAway)
				return
			}
			// Again, as a hook can have come in the time the server took.
			if a.chatSendBlock(name, cs) != view.ChatSendReady {
				return
			}
			act(a.terminals[name].term)
		})
	})
}
