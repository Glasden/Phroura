package app

import (
	"context"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// While a Chat shows, the app has the server read its session's screen and the agent's
// own record (protocol §6.14). The record says what the agent is doing, sooner than the
// tmux snapshot and where no hook does (ADR-0034, applySelf); the screen says where the
// prompt is while the session waits, and the Chat shows those rows of the terminal
// (ADR-0023). For an agent that keeps no record, only the hook says that the session
// waits, and the screen that the prompt went, which nothing else tells after Esc.
const (
	// chatPromptEvery is how often the screen is read while a prompt is to come or
	// shows: it comes 310–410 ms after its hook (S10). As often while nothing told
	// what the agent is doing, and for a while after the Chat sent something.
	chatPromptEvery = 300 * time.Millisecond
	// chatPromptIdle is how often once the prompt went and the session waits still,
	// as after Esc: another can come with no hook between. As often with nothing
	// told of what the agent is doing, by an agent that may keep no record.
	chatPromptIdle = time.Second
	// chatPromptGrace is how long the session is believed to wait with no prompt
	// found: past it the screen holds one the adapter can't tell, which shows, all of
	// the screen, rather than none (ADR-0023).
	chatPromptGrace = 2 * time.Second
	// chatPromptGone is how many reads in a row find no prompt before one that showed
	// counts as gone.
	chatPromptGone = 2
	// chatProbeSoonFor is how long the reads stay frequent after the Chat sent
	// something: what it did shows in the agent's record within tens of
	// milliseconds, and a dialog it opened on the screen some 350 ms after (S18).
	chatProbeSoonFor = 2 * time.Second
)

// chatPromptState is the reading of one Chat's screen.
type chatPromptState struct {
	// on says that the screen is read. waits says that a prompt is looked for, since
	// the wait began; seen that one was found, and misses how many reads have not
	// found one since.
	on     bool
	waits  bool
	since  time.Time
	seen   bool
	misses int
	id     string
	// soon is until when the reads stay frequent (chatProbeSoonFor).
	soon time.Time
	// busy says that a read is on its way, and timer cancels the next. gen goes up as
	// reading stops, for a read that comes back after; stopped is set with it, for a
	// read still queued, which is then not sent. One already sent is left to answer:
	// a call given up on closes the serve (chanb's callCtx).
	busy    bool
	timer   func()
	gen     int
	stopped *atomic.Bool
	failed  bool
}

// chatAwaits says whether a Chat looks for a prompt on its session's screen: the
// session waits, or a command of the model picker waits for its result (ADR-0024).
func (a *App) chatAwaits(name string, cs *chatState) bool {
	return a.statuses[name].state == proto.StateWaiting || cs.send.switching != ""
}

// chatTold says whether a hook of the Chat's agent or its own record told what it is
// doing (ADR-0034).
func (a *App) chatTold(name string, cs *chatState) bool {
	st, ok := a.statuses[name]
	return ok && (st.hook || st.self) && st.kind == cs.agent
}

// chatProbes says whether a Chat's screen and its agent's record are read: while it
// looks for a prompt, while nothing told what the agent is doing, and for a while
// after the Chat did something there. The rest of the time the tmux snapshot brings the
// record, every two seconds, and the hooks what they tell.
func (a *App) chatProbes(name string, cs *chatState) bool {
	return a.chatAwaits(name, cs) || !a.chatTold(name, cs) || a.now().Before(cs.prompt.soon)
}

// chatPromptSync reads the screen of a Chat that shows while there is something to read
// it for (chatProbes), and stops as there no longer is. UI thread.
func (a *App) chatPromptSync(c *connection, name string, cs *chatState, shows bool) {
	spec, _ := proto.LookupAgent(cs.agent)
	if !shows || !spec.ChatPrompt || c == nil || !a.live(c) || c.chatQueue == nil || !a.chatProbes(name, cs) {
		a.chatPromptStop(cs)
		return
	}
	ps := &cs.prompt
	if !ps.on {
		*ps = chatPromptState{on: true, gen: ps.gen + 1, stopped: new(atomic.Bool), soon: ps.soon}
	}
	if waits := a.chatAwaits(name, cs); waits != ps.waits {
		ps.waits, ps.since, ps.seen, ps.misses, ps.id = waits, a.now(), false, 0, ""
		if !waits {
			cs.pane.Prompt = view.ChatPrompt{}
		}
		// Word of a wait came, or of its end: not at the pace of nothing awaited.
		a.chatProbeNow(c, cs)
		return
	}
	if !ps.busy && ps.timer == nil {
		a.chatPromptRead(c, cs)
	}
}

// chatProbeNow reads at once rather than when the timer would. UI thread.
func (a *App) chatProbeNow(c *connection, cs *chatState) {
	ps := &cs.prompt
	if !ps.on || ps.busy {
		return
	}
	if ps.timer != nil {
		ps.timer()
		ps.timer = nil
	}
	a.chatPromptRead(c, cs)
}

// chatProbeSoon has a Chat's reads come often for a while, the first at once: the Chat
// did something that the agent's record is to show. UI thread.
func (a *App) chatProbeSoon(cs *chatState) {
	cs.prompt.soon = a.now().Add(chatProbeSoonFor)
	if c := a.current; cs.prompt.on && c != nil && a.live(c) && c.chatQueue != nil {
		a.chatProbeNow(c, cs)
	}
	// With no reading yet, the frame starts one.
	a.AfterFrame()
}

// chatPromptStop ends the reading, and takes the prompt off the Chat. UI thread.
func (a *App) chatPromptStop(cs *chatState) {
	if cs.prompt.timer != nil {
		cs.prompt.timer()
	}
	if cs.prompt.stopped != nil {
		cs.prompt.stopped.Store(true)
	}
	if cs.prompt.on || cs.prompt.busy {
		cs.prompt = chatPromptState{gen: cs.prompt.gen + 1, soon: cs.prompt.soon}
	}
	cs.pane.Prompt = view.ChatPrompt{}
}

// chatName is the session a Chat is now of: renames move it.
func (a *App) chatName(cs *chatState) (string, bool) {
	for name, s := range a.chats {
		if s == cs {
			return name, true
		}
	}
	return "", false
}

func (a *App) chatPromptRead(c *connection, cs *chatState) {
	ps := &cs.prompt
	ps.timer = nil
	name, ok := a.chatName(cs)
	if !ok || !ps.on || ps.busy || !a.live(c) || c.chatQueue == nil {
		return
	}
	ps.busy = true
	gen, q, stopped, asked := ps.gen, c.chatQueue, ps.stopped, a.now()
	p := proto.ChatPromptParams{Session: name, Agent: cs.agent}
	q.add(a.worker, func() {
		if stopped.Load() {
			// Stopped while it waited its turn: the screen is read only while the Chat
			// shows and the session waits (protocol §6.14), and what stopped it took
			// the state this would come back to.
			return
		}
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		res, err := q.serve.Prompt(ctx, p)
		cancel()
		a.o.Platform.Post(func() { a.chatPromptFound(c, cs, gen, asked, res, err) })
	})
}

// chatPromptFound takes what a read found, asked for at the time asked. UI thread.
func (a *App) chatPromptFound(c *connection, cs *chatState, gen int, asked time.Time, res proto.ChatPromptResult, err error) {
	ps := &cs.prompt
	if gen != ps.gen || !ps.on {
		return
	}
	ps.busy = false
	name, ok := a.chatName(cs)
	if !ok {
		return
	}
	if err == nil && res.Agent != nil && proto.ShownAgentKind(res.Agent.Kind) == cs.agent {
		a.applySelf(name, *res.Agent, asked)
	}
	waiting := a.statuses[name].state == proto.StateWaiting
	if waits := a.chatAwaits(name, cs); waits != ps.waits {
		// What the agent's record just said began a wait, or ended one.
		ps.waits, ps.since, ps.seen, ps.misses, ps.id = waits, a.now(), false, 0, ""
	}
	if ps.waits {
		a.chatPromptPlace(cs, name, waiting, res, err)
	} else {
		ps.id = ""
		cs.pane.Prompt = view.ChatPrompt{}
		if err != nil && !ps.failed {
			a.logf("chat prompt failed (%s)", codeReason(err))
			ps.failed = true
		}
	}
	if !a.chatProbes(name, cs) {
		// The record told what the agent is doing, and it is nothing to read for.
		a.chatPromptStop(cs)
		a.AfterFrame()
		return
	}
	every := chatPromptIdle
	switch {
	case ps.waits && ps.seen && !cs.pane.Prompt.Open:
	case ps.waits, a.now().Before(ps.soon):
		every = chatPromptEvery
	}
	ps.timer = a.after(every, func() {
		if gen == cs.prompt.gen {
			cs.prompt.timer = nil
			a.chatPromptRead(c, cs)
		}
	})
	a.AfterFrame()
}

// chatPromptPlace shows the prompt a read found while the Chat looks for one, or takes
// away one that went. waiting says that the session waits, and not only a command of
// the picker for its result. UI thread.
func (a *App) chatPromptPlace(cs *chatState, name string, waiting bool, res proto.ChatPromptResult, err error) {
	ps := &cs.prompt
	// With no terminal yet nothing shows, whatever it is said to be.
	cols, rows := res.Cols, res.Rows
	if tab := a.terminals[name]; tab != nil && tab.term != nil {
		cols, rows = tab.term.Size()
	}
	// Only a hook or the agent's record says that a prompt is there: after the
	// picker's command there may be none, and the screen shows only one the adapter
	// tells (ADR-0024).
	unknown := waiting && !ps.seen && a.now().Sub(ps.since) >= chatPromptGrace
	switch {
	case err != nil:
		if !ps.failed {
			a.logf("chat prompt failed (%s)", codeReason(err))
			ps.failed = true
		}
		if unknown && !cs.pane.Prompt.Open {
			a.chatPromptShow(cs, 0, rows-1, "")
		}
	case (res.InMode || res.Cols != cols || res.Rows != rows) && (waiting || res.Open):
		// What shows is not what the agent drew, or not at these rows: all of it.
		a.chatPromptShow(cs, 0, rows-1, res.ID)
	case res.Open && res.First != nil:
		ps.seen, ps.misses = true, 0
		a.chatPromptShow(cs, *res.First, res.Last, res.ID)
	default:
		ps.misses++
		switch {
		case ps.seen && ps.misses >= chatPromptGone:
			ps.id = ""
			cs.pane.Prompt = view.ChatPrompt{}
		case unknown && res.Last >= 0:
			a.chatPromptShow(cs, 0, res.Last, "")
		case unknown:
			a.chatPromptShow(cs, 0, rows-1, "")
		}
	}
}

// chatPromptShow shows the rows first to last, from now if none showed or if another
// prompt replaced the one on screen between reads: a click or Enter on a prompt that
// comes under the pointer or focused terminal waits 500 ms (§3.2 rule 8, §9.20).
func (a *App) chatPromptShow(cs *chatState, first, last int, id string) {
	p := &cs.pane.Prompt
	if last < first {
		return
	}
	if !p.Open || id != "" && cs.prompt.id != "" && id != cs.prompt.id {
		p.Since = a.now()
	}
	if id != "" {
		cs.prompt.id = id
	}
	p.Open, p.First, p.Last = true, first, last
}
