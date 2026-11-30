package app

import (
	"context"
	"errors"
	"path"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const (
	// chatRefusedFor is how long what kept a send back stays on the Chat's bar.
	chatRefusedFor = 8 * time.Second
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
	// saidClear ends what the status line says of the prompt panel's last answer
	// (view.ChatPane.PromptSaid); said counts the sayings and their ends.
	saidClear func()
	said      int
	// switching is the model picker's command that went, "" while none waits for its
	// result (chatswitch.go); switchFrom is where the record ended as it went, and
	// switchTimer cancels the wait's end. switchNext are the commands that go after it,
	// one by one as each shows in the record (ADR-0113).
	switching     string
	switchPending *chatSwitchTarget
	switchFrom    int64
	switchTimer   func()
	switchModel   proto.ChatModel
	switchNext    []string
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

// chatPromptSay has the status line say what came of the prompt panel's answer, for as
// long as a refusal shows, over the wait. UI thread.
func (a *App) chatPromptSay(cs *chatState, why view.ChatSend) {
	a.chatPromptUnsay(cs)
	cs.pane.PromptSaid = why
	// A timer whose fn was posted as it was stopped must not end what came after.
	n := cs.send.said
	cs.send.saidClear = a.after(chatRefusedFor, func() {
		if cs.send.said != n {
			return
		}
		a.chatPromptUnsay(cs)
		if !a.shutdown {
			a.AfterFrame()
		}
	})
}

// chatPromptUnsay takes it back: another answer, or the Chat gone on. UI thread.
func (a *App) chatPromptUnsay(cs *chatState) {
	cs.send.said++
	if cs.send.saidClear != nil {
		cs.send.saidClear()
	}
	cs.pane.PromptSaid, cs.send.saidClear = view.ChatSendReady, nil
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
	a.chatPromptUnsay(cs)
	a.chatSwitchEnd(cs)
	cs.send.busy, cs.send.modelApplying, cs.send.serverAction = false, false, false
	cs.send.gen++
}

// chatSend takes the user's send of text from a session's Chat. What stands in the way
// keeps it in the box; otherwise the server checks the pane first. UI thread.
func (a *App) chatSend(name, text string, afterTurn bool) {
	cs := a.chats[name]
	if cs == nil || cs.send.busy || cs.prompt.action != nil {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	if !spec.ChatSend {
		return
	}
	a.noteInput(name)
	draft := proto.NormalizeChatText(text)
	text, reason := proto.PrepareChatText(draft, spec)
	// What serve's command check refuses whatever the pane's list holds stays
	// here; the rest it checks with the list (§6.20, ADR-0131).
	if reason == proto.ChatReasonCommand || spec.ChatCommandRefused(text) {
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
	draft := cs.pane.ComposerDraft()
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
				if cs.pane.ComposerDraft() == draft {
					cs.pane.SetPlainDraft("")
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
	serve, draft, id, kind := c.chatQueue.serve, cs.pane.ComposerDraft(), cs.path, cs.agent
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
			if !interrupt && cs.pane.ComposerDraft() == draft {
				cs.pane.SetPlainDraft("")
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
