package app

import (
	"context"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// While a Chat shows and its session waits, the app reads the screen for the agent's
// prompt (protocol §6.14), and the Chat shows those rows of the terminal (ADR-0023).
// Only the hook says that the session waits; the screen says where the prompt is, and
// that it went, which nothing else tells after Esc.
const (
	// chatPromptEvery is how often the screen is read while a prompt is to come or
	// shows: it comes 310–410 ms after its hook (S10).
	chatPromptEvery = 300 * time.Millisecond
	// chatPromptIdle is how often once the prompt went and the session waits still,
	// as after Esc: another can come with no hook between.
	chatPromptIdle = time.Second
	// chatPromptGrace is how long the hook is believed with no prompt found: past it the
	// screen holds one the adapter can't tell, which shows, all of the screen, rather
	// than none (ADR-0023).
	chatPromptGrace = 2 * time.Second
	// chatPromptGone is how many reads in a row find no prompt before one that showed
	// counts as gone.
	chatPromptGone = 2
)

// chatPromptState is the reading of one Chat's screen.
type chatPromptState struct {
	// on says that the screen is read, since the wait began; seen that a prompt was
	// found in it, and misses how many reads have not found one since.
	on     bool
	since  time.Time
	seen   bool
	misses int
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

// chatPromptSync reads the screen of a Chat that shows while its session waits, or a
// command of the model picker waits for its result (ADR-0024), and stops as either ends.
// UI thread.
func (a *App) chatPromptSync(c *connection, name string, cs *chatState, shows bool) {
	spec, _ := proto.LookupAgent(cs.agent)
	waits := a.statuses[name].state == proto.StateWaiting || cs.send.switching != ""
	if !shows || !spec.ChatPrompt || c == nil || !a.live(c) || c.chatQueue == nil || !waits {
		a.chatPromptStop(cs)
		return
	}
	if cs.prompt.on {
		return
	}
	cs.prompt = chatPromptState{on: true, since: a.now(), gen: cs.prompt.gen + 1, stopped: new(atomic.Bool)}
	a.chatPromptRead(c, cs)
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
		cs.prompt = chatPromptState{gen: cs.prompt.gen + 1}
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
	gen, q, stopped := ps.gen, c.chatQueue, ps.stopped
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
		a.o.Platform.Post(func() { a.chatPromptFound(c, cs, gen, res, err) })
	})
}

// chatPromptFound takes what a read found. UI thread.
func (a *App) chatPromptFound(c *connection, cs *chatState, gen int, res proto.ChatPromptResult, err error) {
	ps := &cs.prompt
	if gen != ps.gen || !ps.on {
		return
	}
	ps.busy = false
	name, ok := a.chatName(cs)
	if !ok {
		return
	}
	// With no terminal yet nothing shows, whatever it is said to be.
	cols, rows := res.Cols, res.Rows
	if tab := a.terminals[name]; tab != nil && tab.term != nil {
		cols, rows = tab.term.Size()
	}
	// Only a hook says that a prompt is there: after the picker's command there may be
	// none, and the screen shows only one the adapter tells (ADR-0024).
	waiting := a.statuses[name].state == proto.StateWaiting
	unknown := waiting && !ps.seen && a.now().Sub(ps.since) >= chatPromptGrace
	switch {
	case err != nil:
		if !ps.failed {
			a.logf("chat prompt failed (%s)", codeReason(err))
			ps.failed = true
		}
		if unknown && !cs.pane.Prompt.Open {
			a.chatPromptShow(cs, 0, rows-1)
		}
	case (res.InMode || res.Cols != cols || res.Rows != rows) && (waiting || res.Open):
		// What shows is not what the agent drew, or not at these rows: all of it.
		a.chatPromptShow(cs, 0, rows-1)
	case res.Open && res.First != nil:
		ps.seen, ps.misses = true, 0
		a.chatPromptShow(cs, *res.First, res.Last)
	default:
		ps.misses++
		switch {
		case ps.seen && ps.misses >= chatPromptGone:
			cs.pane.Prompt = view.ChatPrompt{}
		case unknown && res.Last >= 0:
			a.chatPromptShow(cs, 0, res.Last)
		case unknown:
			a.chatPromptShow(cs, 0, rows-1)
		}
	}
	every := chatPromptEvery
	if ps.seen && !cs.pane.Prompt.Open {
		every = chatPromptIdle
	}
	ps.timer = a.after(every, func() {
		if gen == cs.prompt.gen {
			a.chatPromptRead(c, cs)
		}
	})
	a.AfterFrame()
}

// chatPromptShow shows the rows first to last, from now if none showed: a click on a
// prompt that comes under the pointer waits as long as one on a card (§3.2 rule 8).
func (a *App) chatPromptShow(cs *chatState, first, last int) {
	p := &cs.pane.Prompt
	if last < first {
		return
	}
	if !p.Open {
		p.Since = a.now()
	}
	p.Open, p.First, p.Last = true, first, last
}
