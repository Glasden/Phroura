package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// PTY-backed sending goes the way typing does (ADR-0023): the text is pasted into the
// session's terminal, and Enter follows. Enter at a prompt answers it, and text that
// reaches a shell runs there, so it goes only when nothing stands in the way: the agent
// idle, as its hooks or its own record last said (ADR-0034), and the server finding the
// agent in the pane's foreground and idle by its record right then (protocol §6.15).
// Not as it runs: a prompt can take keys before word of it reaches the terminal
// (spikes/11-chat-send), and an Enter sent in that moment answered it.
const (
	// chatEnterAfter is how long after the paste Enter goes: an Enter that comes with
	// the end of the paste can be taken as part of it.
	chatEnterAfter = 50 * time.Millisecond
	// chatRefusedFor is how long what kept a send back stays on the Chat's bar.
	chatRefusedFor = 8 * time.Second
	// chatClearAfter is how long after the clearing key the server looks again, for the
	// agent to have redrawn its box.
	chatClearAfter = 200 * time.Millisecond
	// chatClearEvery is the least time between two clearing keys in one terminal.
	// Claude's is Ctrl+C, and a second one within about a second of the first exits it
	// (S18: at 0.75 s it did, at 1.05 s not; typing in between does not disarm it).
	chatClearEvery = 3 * time.Second
	// chatImageWaitMost is how much longer than a call a send with images may take on the
	// server, which waits for the agent to attach each: Claude took 2.4 s for a 6 MB
	// screenshot (ADR-0042).
	chatImageWaitMost = 20 * time.Second
)

// chatSendState is the app's side of sending from one Chat.
type chatSendState struct {
	// busy says that a send is on its way, and gen goes up as one starts or the Chat
	// changes record, for what comes back of an earlier one.
	busy          bool
	gen           int
	modelApplying bool
	serverAction  bool // serve owns this action even if the user opens the terminal
	// refused is what kept the last send back, while it shows; clear cancels it.
	refused view.ChatSend
	clear   func()
	// switching is the model picker's command that went, "" while none waits for its
	// result (chatswitch.go); switchFrom is where the record ended as it went, and
	// switchTimer cancels the wait's end. switchNext are the commands that go after it,
	// one by one as each shows in the record (ADR-0113).
	switching   string
	switchFrom  int64
	switchTimer func()
	switchModel proto.ChatModel
	switchNext  []string
}

// chatSendBlock is what stands in the way of sending from a session's Chat, as the app
// knows it: the server checks the pane besides. ChatSendRunning, only with nothing else
// in the way, is where the interrupt can go. UI thread.
func (a *App) chatSendBlock(name string, cs *chatState) view.ChatSend {
	spec, _ := proto.LookupAgent(cs.agent)
	if !spec.ChatSend && !spec.ChatInterrupt {
		return view.ChatSendReadOnly
	}
	c := a.current
	if c == nil || !a.live(c) || c.chatQueue == nil {
		return view.ChatSendOffline
	}
	if !cs.pane.Available {
		return view.ChatSendEnded
	}
	if spec.ChatAPI {
		state := cs.apiState
		if cs.path == "" {
			// Before OpenCode has a session to subscribe to, its own state must
			// come from the process that offered the Chat (ADR-0076).
			st := a.statuses[name]
			if !st.self || st.kind != cs.agent || st.chatRecord != "" || st.chatProcess != cs.proc {
				return view.ChatSendUnknown
			}
			state = st.state
		}
		switch state {
		case proto.StateIdle:
			if cs.pane.ModelConflict {
				return view.ChatModelConflict
			}
			return view.ChatSendReady
		case proto.StateRunning:
			return view.ChatSendRunning
		case proto.StateWaiting:
			return view.ChatSendWaiting
		default:
			return view.ChatSendUnknown
		}
	}
	st, ok := a.statuses[name]
	told := ok && (st.hook || st.self) && st.kind == cs.agent
	// A subagent of agy's waits for approval under the parent's composer, which is in
	// use: the server sends to it as the parent stands (ADR-0110 §7).
	subagent := st.state == proto.StateWaiting && st.waiting == proto.AgentWaitingSubagent
	switch {
	case !told:
		// Neither a hook of this agent's nor its own record told what it is doing: it
		// may wait at a prompt, where Enter would answer, since before the app started
		// or while it was not connected. A status from the CLI tells nothing of that,
		// as anything in the session can run it.
		if a.chatSetup(cs) == view.ChatSendUntrusted {
			return view.ChatSendUntrusted
		}
		if !spec.ChatComposer || !spec.ChatSend {
			return view.ChatSendUnknown
		}
		// The server lets a send of this agent's through only to its empty composer,
		// which no prompt leaves on the screen: that is what the send goes by (ADR-0034).
	case st.state == proto.StateWaiting && !subagent:
		return view.ChatSendWaiting
	case st.state != proto.StateIdle && st.state != proto.StateRunning && !subagent:
		return view.ChatSendEnded
	case st.chatRecord != cs.path:
		return view.ChatSendUnknown
	case cs.path == "" && st.chatProcess != cs.proc:
		// A conversation that hasn't begun has no record to bind what was told to: the
		// process is what the agent's own record told of, and a status that doesn't come
		// from it, as one of the CLI's, unbinds it (ADR-0062).
		return view.ChatSendUnknown
	}
	// Codex tells nothing of its own, and before its first message no hook tells either:
	// the server's check of its empty composer is all a send goes by (ADR-0082).
	byComposer := cs.path == "" && !told && spec.HookState
	// An agent whose record tells of its prompts needs no hook for them.
	if cs.path == "" && (!told || !st.self) && !byComposer {
		// A conversation that hasn't begun has no configuration directory to look at
		// the hooks of: only the agent's own record lets a send to it through (ADR-0062).
		return view.ChatSendUnknown
	}
	if (!told || !st.self) && !byComposer {
		if s := a.chatSetup(cs); s != view.ChatSendReady {
			return s
		}
	}
	if tab := a.terminals[name]; !spec.ChatDirectSend && !spec.ChatSteer && (tab == nil || tab.term == nil) {
		return view.ChatSendOffline
	}
	if cs.send.switching != "" {
		return view.ChatSendSwitching
	}
	if told && st.state == proto.StateRunning {
		return view.ChatSendRunning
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
	root := spec.TranscriptRoot(cs.path)
	if !ok || !hooks || root == "" {
		return view.ChatSendSetup
	}
	if report == nil {
		return view.ChatSendChecking
	}
	want := path.Join(root, file)
	for _, t := range report.Targets {
		if t.Agent == cs.agent && t.Kind == proto.SetupHooks && t.Path == want {
			switch t.Status {
			case proto.SetupOK:
				return view.ChatSendReady
			case proto.SetupUntrusted:
				return view.ChatSendUntrusted
			default:
				return view.ChatSendSetup
			}
		}
	}
	if s.busy || s.timer != nil {
		// The hook may just have added the directory to the next check (addHookRoot).
		return view.ChatSendChecking
	}
	return view.ChatSendSetup
}

// chatSendSync shows what stands in the way of sending. It runs after every frame, and
// asks for one more only if what shows changed. UI thread.
func (a *App) chatSendSync(name string, cs *chatState) {
	p := cs.pane
	send := a.chatSendBlock(name, cs)
	if cs.send.modelApplying {
		send = view.ChatSendSwitching
	} else if (send == view.ChatSendReady || send == view.ChatSendRunning) && cs.send.refused != view.ChatSendReady {
		send = cs.send.refused
	}
	steer := ""
	seen := a.panes[name]
	spec, _ := proto.LookupAgent(cs.agent)
	if spec.ChatSteer && seen.proc.kind == cs.agent && proto.ValidSteer(seen.steer) {
		steer = seen.steer
	}
	if p.Send != send || p.Sending != cs.send.busy || p.Steer != steer {
		p.Send, p.Sending, p.Steer = send, cs.send.busy, steer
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
// or reads another record, or the user went to the terminal. UI thread.
func (a *App) chatSendForget(cs *chatState) {
	a.chatSendClear(cs)
	a.chatSwitchEnd(cs)
	cs.send.busy, cs.send.modelApplying, cs.send.serverAction = false, false, false
	cs.send.gen++
}

// chatSend takes the user's send of text from a session's Chat. What stands in the way
// keeps it in the box; otherwise the server checks the pane first. UI thread.
func (a *App) chatSend(name, text string, afterTurn bool) {
	cs := a.chats[name]
	if cs == nil || cs.send.busy {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	if !spec.ChatSend {
		return
	}
	a.noteInput(name)
	draft := proto.NormalizeChatText(text)
	text, reason := proto.PrepareChatText(draft, spec)
	if reason == proto.ChatReasonCommand {
		a.chatSendRefused(cs, view.ChatSendCommand)
		return
	}
	if spec.ChatAPI {
		if text != "" {
			a.chatAPIAction(name, cs, text, false)
		}
		return
	}
	if spec.ChatSteer {
		a.chatSendSteer(name, cs, spec, draft, afterTurn)
		return
	}
	// Every agent that sends from Chat goes by one of these (TestChatSendHasAWay).
	if spec.ChatDirectSend {
		a.chatSendDirect(name, cs, text)
	}
}

// chatSendDirect submits once through the helper. Leave the draft in place until
// the agent's extension confirms seeing the message in the current conversation.
func (a *App) chatSendDirect(name string, cs *chatState, text string) {
	if text == "" || !cs.pane.On || cs.path == "" {
		return
	}
	a.chatSendClear(cs)
	if a.chatSendBlock(name, cs) != view.ChatSendReady {
		a.chatSendSync(name, cs)
		return
	}
	c := a.current
	serve := c.chatQueue.serve
	p := proto.ChatSendParams{Session: name, Agent: cs.agent, Text: text, TranscriptPath: cs.path}
	draft := cs.pane.Draft
	cs.send.busy = true
	cs.send.gen++
	gen := cs.send.gen
	a.chatSendSync(name, cs)
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		res, err := serve.Send(ctx, p)
		cancel()
		a.o.Platform.Post(func() {
			if a.shutdown || cs.send.gen != gen {
				return
			}
			cs.send.busy = false
			defer a.AfterFrame()
			if err != nil {
				a.logf("chat send failed (%s)", codeReason(err))
				a.chatSendRefused(cs, view.ChatSendUnconfirmed)
				return
			}
			if res.Sent && res.Reason == "" && !res.Pasted {
				if cs.pane.Draft == draft {
					cs.pane.Draft = ""
					cs.pane.Sent++
				}
				return
			}
			a.chatSendRefused(cs, chatDirectRefusal(res.Reason))
		})
	})
}

func chatDirectRefusal(reason string) view.ChatSend {
	switch reason {
	case proto.ChatReadyInMode:
		return view.ChatSendMode
	case proto.ChatReadyComposer, proto.ChatReadyDraft:
		return view.ChatSendComposer
	case proto.ChatReadyBackground, proto.ChatReadyNoAgent:
		return view.ChatSendAway
	case proto.ChatReadyWaiting, proto.ChatReadyRunning, proto.ChatReasonBusy, proto.ChatReasonConversation:
		return view.ChatSendChanged
	case proto.ChatReasonCommand:
		return view.ChatSendCommand
	default:
		return view.ChatSendUnconfirmed
	}
}

// chatCommand takes the commands of the Chat's model picker: the first goes as a send
// does, the box keeping what the user writes, and the Chat waits for its result
// (ADR-0024); each of the others goes as the one before shows in the record, and none
// after one that shows no result (ADR-0113). Only the picker's own commands go, and
// only to an agent that has it. UI thread.
func (a *App) chatCommand(name string, commands []string) {
	cs := a.chats[name]
	if cs == nil || cs.send.busy || len(commands) == 0 || slices.ContainsFunc(commands, func(cmd string) bool {
		return !view.ChatCommandValid(cmd)
	}) {
		return
	}
	if spec, _ := proto.LookupAgent(cs.agent); !spec.ChatModel || spec.ChatModelCatalog || !spec.ChatSend {
		return
	}
	command, next := commands[0], slices.Clone(commands[1:])
	a.noteInput(name)
	a.chatChecked(name, cs, view.ChatSendReady, func(term *terminal.Terminal) {
		a.chatPasteCommand(cs, term, command, func() {
			a.chatSwitchBegin(cs, command)
			cs.send.switchNext = next
		})
	})
}

// chatPasteCommand pastes a command of the model picker into a checked terminal, and
// Enter after chatEnterAfter if nothing came up in between: an Enter that comes with the
// end of the paste can be taken as part of it. The caller owns the command's state. UI
// thread.
func (a *App) chatPasteCommand(cs *chatState, term *terminal.Terminal, command string, submitted func()) {
	gen, c := cs.send.gen, a.current
	term.Paste(command)
	cs.send.busy = true
	a.after(chatEnterAfter, func() {
		if cs.send.gen != gen {
			return
		}
		cs.send.busy = false
		if a.shutdown {
			return
		}
		// Still the same session's terminal on the same connection.
		name, ok := a.chatName(cs)
		if !ok || a.current != c || !a.live(c) {
			return
		}
		if tab := a.terminals[name]; tab == nil || tab.term != term {
			return
		}
		defer a.AfterFrame()
		// A prompt can have come up since the paste.
		if a.chatSendBlock(name, cs) != view.ChatSendReady {
			a.logf("chat send: Enter held back")
			a.chatSendRefused(cs, view.ChatSendHeld)
			return
		}
		term.Send([]byte{'\r'})
		a.chatProbeSoon(cs)
		if submitted != nil {
			submitted()
		}
	})
}

// chatInterrupt asks the running agent in a session's foreground pane to stop. UI thread.
func (a *App) chatInterrupt(name string) {
	cs := a.chats[name]
	if cs == nil || a.statuses[name].state != proto.StateRunning {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	if !spec.ChatInterrupt {
		return
	}
	if spec.ChatAPI {
		a.chatAPIAction(name, cs, "", true)
		return
	}
	if spec.ChatSteer {
		a.chatInterruptSteer(name, cs)
	}
}

// chatAPIAction keeps the user's draft until the service confirms an admission.
func (a *App) chatAPIAction(name string, cs *chatState, text string, interrupt bool) {
	want := view.ChatSendReady
	if interrupt {
		if cs.path == "" {
			return
		}
		want = view.ChatSendRunning
	}
	if cs.send.busy || !cs.pane.On || a.chatSendBlock(name, cs) != want {
		return
	}
	a.chatSendClear(cs)
	c := a.current
	serve, draft, id, kind := c.chatQueue.serve, cs.pane.Draft, cs.path, cs.agent
	pid := 0
	if id == "" {
		// The first message from the home screen goes only to the TUI whose own
		// report allowed it (ADR-0076).
		pid = cs.proc.pid
	}
	cs.send.busy = true
	cs.send.gen++
	gen := cs.send.gen
	a.chatSendSync(name, cs)
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		var sent bool
		var reason string
		var err error
		if interrupt {
			var result proto.ChatActionResult
			result, err = serve.Interrupt(ctx, proto.ChatInterruptParams{Session: name, Agent: kind, AgentSessionID: id})
			sent, reason = result.Sent, result.Reason
		} else {
			var result proto.ChatSendResult
			result, err = serve.Send(ctx, proto.ChatSendParams{Session: name, Agent: kind, AgentSessionID: id, AgentPID: pid, Text: text})
			sent, reason = result.Sent, result.Reason
		}
		a.o.Platform.Post(func() {
			if a.shutdown || cs.send.gen != gen {
				return
			}
			cs.send.busy = false
			defer a.AfterFrame()
			if err != nil || !sent {
				a.chatSendRefused(cs, chatAPIRefusal(reason, err, interrupt))
				return
			}
			if !interrupt && cs.pane.Draft == draft {
				cs.pane.Draft = ""
				cs.pane.Sent++
			}
		})
	})
}

// chatAPIRefusal says why an API action did not go. A send whose outcome nobody knows,
// the server's unknown or a call cut off on its way, may have been queued all the
// same: the draft stays, and the box does not offer it again at once (§6.20).
func chatAPIRefusal(reason string, err error, interrupt bool) view.ChatSend {
	var pe *proto.Error
	switch {
	case errors.As(err, &pe):
		// The server refused before it called the service.
		return view.ChatSendFailed
	case err != nil || reason == proto.ChatReasonUnknown:
		if interrupt {
			return view.ChatSendFailed
		}
		return view.ChatSendUnconfirmed
	}
	switch reason {
	case proto.ChatReasonModelConflict:
		return view.ChatModelConflict
	case proto.ChatReadyNoAgent, proto.ChatReadyBackground:
		return view.ChatSendAway
	case proto.ChatReadyInMode:
		return view.ChatSendMode
	case proto.ChatReadyWaiting:
		return view.ChatSendWaiting
	case proto.ChatReadyRunning, proto.ChatReasonChanged, proto.ChatReasonConversation, proto.ChatReasonBusy:
		return view.ChatSendChanged
	case proto.ChatReasonCommand:
		return view.ChatSendCommand
	default:
		return view.ChatSendFailed
	}
}

// chatClearDraft empties the agent's input box for a send that found text left in it,
// and has the server look again: Claude puts a prompt back there when a turn is
// interrupted before it wrote anything, and what the Chat sends would be appended to
// it. One press of the agent's clearing key, and not again in this terminal for a
// while, whoever asks: see chatClearEvery. False when it pressed nothing, and the send
// is to be kept back as by any draft. The caller has seen that nothing else stands in
// the send's way. UI thread.
func (a *App) chatClearDraft(name string, cs *chatState, want view.ChatSend, act func(term *terminal.Terminal)) bool {
	spec, _ := proto.LookupAgent(cs.agent)
	tab := a.terminals[name]
	if spec.ChatClear == "" || want != view.ChatSendReady || tab == nil || tab.term == nil {
		return false
	}
	now := a.now()
	if !tab.chatCleared.IsZero() && now.Sub(tab.chatCleared) < chatClearEvery {
		return false
	}
	tab.chatCleared = now
	tab.term.Send([]byte(spec.ChatClear))
	a.logf("chat send: cleared the agent's input box")
	cs.send.busy = true
	gen, c := cs.send.gen, a.current
	a.after(chatClearAfter, func() {
		if cs.send.gen != gen {
			return
		}
		cs.send.busy = false
		if a.shutdown {
			return
		}
		defer a.AfterFrame()
		if now, ok := a.chatName(cs); !ok || now != name || a.current != c || !a.live(c) {
			return
		}
		a.chatChecked(name, cs, want, act)
	})
	return true
}

// chatChecked has the server check the session's pane (protocol §6.15), and then, if it
// found the agent there and nothing changed meanwhile, does act with the session's
// terminal, on the UI thread. want is what chatSendBlock is to say, before and after:
// ready for a send, running for the interrupt. What kept it back shows for a while.
// UI thread.
func (a *App) chatChecked(name string, cs *chatState, want view.ChatSend, act func(term *terminal.Terminal)) {
	if cs.send.busy || !cs.pane.On {
		return
	}
	a.chatSendClear(cs)
	if a.chatSendBlock(name, cs) != want {
		a.chatSendSync(name, cs)
		return
	}
	tab := a.terminals[name]
	if tab == nil || tab.term == nil {
		a.chatSendRefused(cs, view.ChatSendOffline)
		return
	}
	term := tab.term
	c := a.current
	serve := c.chatQueue.serve
	cs.send.busy = true
	cs.send.gen++
	gen := cs.send.gen
	p := proto.ChatReadyParams{Session: name, Agent: cs.agent, Interrupt: want == view.ChatSendRunning}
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
			case a.terminals[name] != tab || tab.term != term:
				return
			case res.Ready && res.Reason == "":
			case res.Reason == proto.ChatReadyInMode:
				a.chatSendRefused(cs, view.ChatSendMode)
				return
			case res.Reason == proto.ChatReadyComposer:
				a.chatSendRefused(cs, view.ChatSendComposer)
				return
			case res.Reason == proto.ChatReadyDraft:
				// Again, as below: the clearing key is not for a prompt.
				if a.chatSendBlock(name, cs) != want {
					return
				}
				if !a.chatClearDraft(name, cs, want, act) {
					a.chatSendRefused(cs, view.ChatSendComposer)
				}
				return
			case res.Reason == proto.ChatReadyWaiting || res.Reason == proto.ChatReadyRunning || res.Reason == proto.ChatReadyIdle:
				// The agent's own record says otherwise than the app knew: the next
				// read of it shows what it is doing, and that says why nothing went.
				a.chatSendRefused(cs, view.ChatSendChanged)
				a.chatProbeSoon(cs)
				return
			default:
				// Not ready, or ready with a reason, which no answer to a check says.
				a.chatSendRefused(cs, view.ChatSendAway)
				return
			}
			// Again, as a hook can have come in the time the server took.
			if a.chatSendBlock(name, cs) != want {
				return
			}
			act(term)
		})
	})
}
