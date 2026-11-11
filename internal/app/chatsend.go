package app

import (
	"context"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/terminal"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// Sending from a Chat goes the way typing does (ADR-0023): the text is pasted into the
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
	// switching is the model picker's command that went, "" while none waits for its
	// result (chatswitch.go); switchFrom is where the record ended as it went, and
	// switchTimer cancels the wait's end.
	switching   string
	switchFrom  int64
	switchTimer func()
	switchModel proto.ChatModel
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
	st, ok := a.statuses[name]
	told := ok && (st.hook || st.self) && st.kind == cs.agent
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
	case st.state == proto.StateWaiting:
		return view.ChatSendWaiting
	case st.state != proto.StateIdle && st.state != proto.StateRunning:
		return view.ChatSendEnded
	case st.chatRecord != cs.path:
		return view.ChatSendUnknown
	}
	// An agent whose record tells of its prompts needs no hook for them.
	if !told || !st.self {
		if s := a.chatSetup(cs); s != view.ChatSendReady {
			return s
		}
	}
	if tab := a.terminals[name]; tab == nil || tab.term == nil {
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
	if (send == view.ChatSendReady || send == view.ChatSendRunning) && cs.send.refused != view.ChatSendReady {
		send = cs.send.refused
	}
	if p.Send != send || p.Sending != cs.send.busy {
		p.Send, p.Sending = send, cs.send.busy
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
	a.chatSwitchEnd(cs)
	cs.send.busy = false
	cs.send.gen++
}

// chatSend takes the user's send of text from a session's Chat. What stands in the way
// keeps it in the box; otherwise the server checks the pane first. UI thread.
func (a *App) chatSend(name, text string) {
	cs := a.chats[name]
	if cs == nil || cs.send.busy {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	if !spec.ChatSend {
		return
	}
	a.noteInput(name)
	// Newlines as the box writes them: a carriage return copied in from elsewhere would
	// press Enter, were the paste ever not bracketed.
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	// The terminal's paste encoder strips control characters. They must not hide a
	// leading command prefix from the check.
	first := chatFirstInputRune(text)
	if strings.ContainsRune(spec.ChatTerminalPrefixes, first) {
		a.chatSendRefused(cs, view.ChatSendCommand)
		return
	}
	var inputs []string
	if spec.ChatAttachments {
		var ok bool
		inputs, ok = a.chatAttachInputs(cs)
		if !ok {
			return
		}
	}
	if first != 0 {
		if spec.ChatCompletionPrefixes != "" {
			words := strings.Fields(text)
			if strings.ContainsRune(spec.ChatCompletionPrefixes, chatFirstInputRune(words[len(words)-1])) {
				text += " "
			}
		}
		inputs = append(inputs, text)
	}
	if len(inputs) == 0 {
		return
	}
	revision := cs.attach.revision
	a.chatChecked(name, cs, view.ChatSendReady, func(term *terminal.Terminal) {
		if spec.ChatAttachments {
			if cs.attach.revision != revision {
				return
			}
			if _, ok := a.chatAttachInputs(cs); !ok {
				return
			}
		}
		a.chatPaste(cs, term, inputs, nil)
		cs.pane.Draft = ""
		cs.pane.Sent++
		if spec.ChatAttachments {
			// Sent paths remain on the server for the agent and its record.
			cs.pane.Attachments = nil
			cs.attach.files = nil
			cs.attach.revision++
		}
	})
}

func chatFirstInputRune(text string) rune {
	leading := strings.TrimLeftFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	if leading == "" {
		return 0
	}
	first, _ := utf8.DecodeRuneInString(leading)
	return first
}

// chatCommand takes a command of the Chat's model picker: it goes as a send does, the
// box keeping what the user writes, and the Chat waits for its result (ADR-0024). Only
// the picker's own commands go, and only to an agent that has it. UI thread.
func (a *App) chatCommand(name, command string) {
	cs := a.chats[name]
	if cs == nil || cs.send.busy || !view.ChatCommandValid(command) {
		return
	}
	if spec, _ := proto.LookupAgent(cs.agent); !spec.ChatModel || spec.ChatModelCatalog || !spec.ChatSend {
		return
	}
	a.noteInput(name)
	a.chatChecked(name, cs, view.ChatSendReady, func(term *terminal.Terminal) {
		a.chatPaste(cs, term, []string{command}, func() { a.chatSwitchBegin(cs, command) })
	})
}

// chatPaste delivers one or more prepared inputs to a checked terminal, with Enter
// after the final paste. The caller owns the draft, attachments, and command state.
// UI thread.
func (a *App) chatPaste(cs *chatState, term *terminal.Terminal, inputs []string, submitted func()) {
	term.Paste(inputs[0])
	cs.send.busy = true
	gen, c := cs.send.gen, a.current
	step := 1
	var next func()
	next = func() {
		if cs.send.gen != gen {
			return
		}
		cs.send.busy = false
		if a.shutdown {
			return
		}
		defer a.AfterFrame()
		name, ok := a.chatName(cs)
		if !ok || a.current != c || !a.live(c) {
			return
		}
		if tab := a.terminals[name]; tab == nil || tab.term != term {
			return
		}
		// Every step can reach a prompt that appeared since the previous paste.
		if a.chatSendBlock(name, cs) != view.ChatSendReady {
			a.logf("chat send: Enter held back")
			a.chatSendRefused(cs, view.ChatSendHeld)
			return
		}
		if step < len(inputs) {
			term.Paste(inputs[step])
			step++
			cs.send.busy = true
			a.after(chatEnterAfter, next)
			return
		}
		term.Send([]byte{'\r'})
		a.chatProbeSoon(cs)
		if submitted != nil {
			submitted()
		}
	}
	a.after(chatEnterAfter, next)
}

// chatInterrupt presses Esc in a session's terminal while its agent runs: what the
// agent takes as the user stopping it. Only running, as Esc at a prompt answers it, and
// only with the agent in the pane's foreground, as a send. UI thread.
func (a *App) chatInterrupt(name string) {
	cs := a.chats[name]
	if cs == nil || a.statuses[name].state != proto.StateRunning {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	if !spec.ChatInterrupt {
		return
	}
	a.chatChecked(name, cs, view.ChatSendRunning, func(term *terminal.Terminal) {
		term.Send([]byte{0x1b})
		// No hook tells of a turn stopped this way: the agent's record does.
		a.chatProbeSoon(cs)
	})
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
			act(a.terminals[name].term)
		})
	})
}
