package app

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// While a Chat shows, the app has the server read its session's screen and the agent's
// own record (protocol §6.14). The record says what the agent is doing, sooner than the
// tmux snapshot and where no hook does (ADR-0034, applySelf). The screen supplies
// the form for a native panel (ADR-0124), or the terminal rows for its fallback
// (ADR-0023).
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
	// chatPromptHoldSettle is how long after Enter or Escape in the embedded prompt the
	// screen is next read, keys held till then: the key goes to the agent by the PTY and
	// the read by the serve, so a read sent at once can find the prompt the key is about
	// to take away. One drawn in its place by then has another id, and is armed anew
	// (DESIGN §3.2 rule 8, §9.20).
	chatPromptHoldSettle = 150 * time.Millisecond
	// chatPromptAnsweredFor is how long after the panel's keys or words went in a box
	// read without a form keeps the panel, held: an agent draws its box once more on the
	// answer before taking it away, the words in an amended No or a Write-in..., or
	// leaves its rows a moment as it goes (S24, S33). Past it the terminal shows.
	chatPromptAnsweredFor = 3 * time.Second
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
	// id is the prompt's that shows (protocol §6.14), and fallback says that what
	// shows is the whole screen, for want of a prompt the adapter tells.
	id       string
	fallback bool
	panePID  int
	// logged records the terminal fallback for the box that is showing.
	logged bool
	// holdAfter, set by Enter or Escape in the embedded prompt, holds the keys till
	// a read asked for from then comes back (chatPromptHoldSettle). holdGap says that
	// a read found no prompt since one showed (held or not, or showed the whole screen
	// for one), so the next is another, whatever its id.
	holdAfter  time.Time
	holdGap    bool
	holdMisses int
	// answered is when the panel's keys or words last went in, till a form or no
	// prompt is read (chatPromptAnsweredFor).
	answered time.Time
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
	action  *chatPanelAction
}

// chatAwaits says whether a Chat looks for a prompt on its session's screen: the
// session waits, or a command of the model picker waits for its result (ADR-0024).
func (a *App) chatAwaits(name string, cs *chatState) bool {
	// A subagent's wait for approval is no prompt of the Chat's (ADR-0110 §7).
	st := a.statuses[name]
	return st.state == proto.StateWaiting && st.waiting != proto.AgentWaitingSubagent || cs.send.switching != ""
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
	return a.chatAwaits(name, cs) || cs.pane.Prompt.Native() || !a.chatTold(name, cs) || a.now().Before(cs.prompt.soon)
}

// chatPromptSync reads the screen of a Chat that shows while there is something to read
// it for (chatProbes), and stops as there no longer is. UI thread.
func (a *App) chatPromptSync(c *connection, name string, cs *chatState, shows bool) {
	spec, _ := proto.LookupAgent(cs.agent)
	if !shows || !spec.ChatPrompt || c == nil || !a.live(c) || c.chatQueue == nil {
		a.chatPromptStop(cs)
		return
	}
	ps := &cs.prompt
	if op := ps.action; op != nil {
		if op.sameTarget(a) {
			return
		}
		a.chatPromptForget(cs)
	}
	if !a.chatProbes(name, cs) {
		a.chatPromptStop(cs)
		return
	}
	if !ps.on {
		*ps = chatPromptState{on: true, gen: ps.gen + 1, stopped: new(atomic.Bool), soon: ps.soon}
	}
	if waits := a.chatAwaits(name, cs); waits != ps.waits {
		a.chatPromptWait(cs, waits)
		if !waits {
			chatPromptClear(cs)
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

// chatPromptGapHold holds the keys after a read of none till a read tells what shows.
// Reads that keep finding none at another size than the terminal's leave the whole
// screen shown, not gone (chatPromptPlace): after chatPromptGone of them it takes keys
// again, armed anew, as a hold after a key gives up. A hold after a key is its own.
func (a *App) chatPromptGapHold(cs *chatState) {
	p := &cs.pane.Prompt
	// The panel holds too: it answers through serve with the token it showed, which a
	// prompt drawn alike after the gap would have as well.
	switch {
	case cs.prompt.misses < chatPromptGone:
		p.Hold = true
	case p.Hold && cs.prompt.holdAfter.IsZero():
		p.Hold, p.Since = false, a.now()
	}
}

// chatPromptStop ends the reading and takes the prompt off the Chat. UI thread.
func (a *App) chatPromptStop(cs *chatState) {
	chatPanelStop(cs)
	if cs.prompt.timer != nil {
		cs.prompt.timer()
	}
	if cs.prompt.stopped != nil {
		cs.prompt.stopped.Store(true)
	}
	if cs.prompt.on || cs.prompt.busy {
		cs.prompt = chatPromptState{gen: cs.prompt.gen + 1, soon: cs.prompt.soon}
	}
	chatPromptClear(cs)
}

// chatPromptForget takes the prompt off a Chat that went on to another conversation of
// the same agent, and looks for one anew: what showed was the one before's, and one
// that shows from now is another (§9.20). UI thread.
func (a *App) chatPromptForget(cs *chatState) {
	chatPanelStop(cs)
	ps := &cs.prompt
	ps.since, ps.seen, ps.misses = a.now(), false, 0
	ps.id, ps.fallback, ps.holdAfter, ps.holdGap = "", false, time.Time{}, false
	chatPromptClear(cs)
}

func chatPromptDraft(p *view.ChatPane) {
	if p.PromptWords == "" {
		return
	}
	draft := p.ComposerDraft()
	if draft != "" {
		draft += "\n\n"
	}
	p.SetPlainDraft(draft + p.PromptWords)
	p.PromptWords = ""
}

func chatPromptClear(cs *chatState) {
	chatPromptDraft(cs.pane)
	cs.pane.Prompt = view.ChatPrompt{Box: cs.pane.Prompt.Box}
	cs.prompt.logged, cs.prompt.panePID, cs.prompt.answered = false, 0, time.Time{}
}

func (a *App) chatPromptWait(cs *chatState, waits bool) {
	ps := &cs.prompt
	ps.waits, ps.since = waits, a.now()
	if waits && cs.pane.Prompt.Native() {
		cs.pane.Prompt.WaitedSince = ps.since
		return
	}
	ps.seen, ps.misses = false, 0
	ps.id, ps.fallback, ps.holdAfter, ps.holdGap = "", false, time.Time{}, false
}

func chatPromptParams(name, agent string) proto.ChatPromptParams {
	spec, _ := proto.LookupAgent(agent)
	return proto.ChatPromptParams{Session: name, Agent: agent, Content: spec.ChatKeys}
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
	if !ok || !ps.on || ps.busy || ps.action != nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	ps.busy = true
	gen, q, stopped, asked, follows := ps.gen, c.chatQueue, ps.stopped, a.now(), cs.follows
	p := chatPromptParams(name, cs.agent)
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
		a.o.Platform.Post(func() { a.chatPromptFound(c, cs, gen, asked, follows, res, err) })
	})
}

// chatPromptFound takes what a read found, asked for at the time asked while the Chat
// followed its record numbered follows. UI thread.
func (a *App) chatPromptFound(c *connection, cs *chatState, gen int, asked time.Time, follows int, res proto.ChatPromptResult, err error) {
	ps := &cs.prompt
	if gen != ps.gen || !ps.on {
		return
	}
	ps.busy = false
	if ps.action != nil {
		return
	}
	name, ok := a.chatName(cs)
	if !ok {
		return
	}
	// A read asked for before a key that holds the rest tells nothing of what the key
	// did: neither the prompt nor the agent's state is taken from it.
	staleHold := !ps.holdAfter.IsZero() && asked.Before(ps.holdAfter)
	// Nor one asked for in a conversation before, even one followed again since: the
	// prompt it found was that one's, at its rows.
	stale := staleHold || follows != cs.follows
	if !stale && err == nil && res.Agent != nil && proto.ShownAgentKind(res.Agent.Kind) == cs.agent {
		a.chatPromptApplySelf(name, *res.Agent, asked)
		if gen != ps.gen || follows != cs.follows {
			a.AfterFrame()
			return
		}
	}
	st := a.statuses[name]
	waits := a.chatAwaits(name, cs)
	ended := ps.waits && !waits
	if waits != ps.waits {
		// What the agent's record just said began a wait, or ended one.
		a.chatPromptWait(cs, waits)
	}
	if waits || !ended && st.waiting != proto.AgentWaitingSubagent &&
		(cs.pane.Prompt.Native() || err == nil && chatPromptHasForm(res)) {
		missed := false
		recognized := ps.seen && !ps.fallback
		if !stale {
			missed = a.chatPromptPlace(cs, name, st.state == proto.StateWaiting, res, err)
		}
		if !stale && !ps.holdAfter.IsZero() {
			switch {
			case err != nil:
				// Nothing tells what came of the key: the prompt is armed anew.
				ps.holdAfter, cs.pane.Prompt.Hold = time.Time{}, false
				if cs.pane.Prompt.Open {
					cs.pane.Prompt.Since = a.now()
				}
			case missed && recognized && ps.holdMisses < chatPromptGone:
				ps.holdMisses++
				// No prompt between the one answered and the next, or none for good:
				// held till one shows, armed anew, or this one counts as gone
				// (chatPromptGone).
				ps.holdGap = true
			default:
				ps.holdAfter, cs.pane.Prompt.Hold = time.Time{}, false
				if ps.holdGap && cs.pane.Prompt.Open {
					// Reads since the key found none, and still nothing tells that what
					// shows is the prompt answered: it is armed anew.
					cs.pane.Prompt.Since, ps.holdGap = a.now(), false
				}
			}
		}
	} else {
		ps.id, ps.fallback, ps.holdAfter, ps.holdGap = "", false, time.Time{}, false
		chatPromptClear(cs)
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
	if !ps.holdAfter.IsZero() && ps.waits {
		// Held: the next read as soon as it can tell what came of the key.
		if wait := ps.holdAfter.Sub(a.now()); !stale || wait <= 0 {
			a.chatPromptReadIn(c, cs, chatPromptHoldSettle)
		} else {
			a.chatPromptReadIn(c, cs, wait)
		}
		a.AfterFrame()
		return
	}
	every := chatPromptIdle
	switch {
	case ps.waits && ps.seen && !cs.pane.Prompt.Open:
	case ps.waits, cs.pane.Prompt.Native(), a.now().Before(ps.soon):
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
// the picker for its result. It says whether the read found no prompt where one still
// shows. UI thread.
func (a *App) chatPromptPlace(cs *chatState, name string, waiting bool, res proto.ChatPromptResult, err error) (missed bool) {
	ps := &cs.prompt
	if err == nil && chatPromptHasForm(res) {
		a.chatPromptShowNative(cs, name, res)
		return false
	}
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
			a.chatPromptShow(cs, 0, rows-1, "", true, "unknown")
		}
		if p := &cs.pane.Prompt; p.Open && (ps.holdGap || !ps.holdAfter.IsZero()) && rows > 0 {
			// A read of none came since what shows was placed, or a key that may have
			// answered it, and nothing tells what shows now: all of the screen. Keys
			// held for a read of none alone are not held for as long as reads fail:
			// armed anew, as after a key (chatPromptFound). One recognized after is
			// armed anew too, as one that replaces a whole-screen fallback.
			p.First, p.Last = 0, rows-1
			ps.holdGap = true
			if p.Hold && ps.holdAfter.IsZero() {
				p.Hold, p.Since = false, a.now()
			}
		}
	case (res.InMode || res.Cols != cols || res.Rows != rows) && (waiting || res.Open || cs.pane.Prompt.Native()):
		// What shows is not what the agent drew, or not at these rows: all of it.
		reason := "size"
		if res.InMode {
			reason = "mode"
		}
		if !res.Open {
			// Nor did it find a prompt: as a read of none, to a key held. What showed is
			// still what it was, if not where.
			ps.misses++
			if p := &cs.pane.Prompt; p.Open {
				if p.Native() {
					a.chatPromptShow(cs, 0, rows-1, "", true, reason)
				}
				// All of the screen shows for now: one recognized after is armed anew,
				// as one that replaces a whole-screen fallback, and no key goes in till
				// then.
				p.First, p.Last = 0, rows-1
				ps.holdGap = true
				a.chatPromptGapHold(cs)
				return true
			}
			a.chatPromptShow(cs, 0, rows-1, "", true, reason)
			return false
		}
		a.chatPromptShow(cs, 0, rows-1, res.ID, res.ID == "", reason)
		// It found one, if not where: one is there.
		ps.seen, ps.misses = true, 0
	case res.Open && cs.pane.Prompt.Native() && !ps.answered.IsZero() && a.now().Sub(ps.answered) < chatPromptAnsweredFor:
		// The panel's answer went in, and the agent draws its box once more on it with
		// no form to draw before it takes it away: the panel stays, held, for the reads
		// after to tell.
		ps.seen, ps.misses = true, 0
		cs.pane.Prompt.Hold = true
	case res.Open && res.First != nil:
		ps.seen, ps.misses = true, 0
		a.chatPromptShow(cs, *res.First, res.Last, res.ID, false, "no-form")
	case res.Open:
		ps.seen, ps.misses = true, 0
		a.chatPromptShow(cs, 0, rows-1, res.ID, false, "no-form")
	default:
		ps.misses++
		if ps.seen && cs.pane.Prompt.Open {
			// A read of none between a prompt and the next, held or not: the next is
			// another, armed anew whatever its id (protocol §6.14: two prompts alike
			// tell apart only by a read between them). Till a read tells what shows, no
			// key goes in: another may be drawn there already.
			ps.holdGap = true
			a.chatPromptGapHold(cs)
		}
		switch {
		case ps.seen && ps.misses >= chatPromptGone:
			ps.id, ps.fallback, ps.holdAfter, ps.holdGap = "", false, time.Time{}, false
			chatPromptClear(cs)
		case unknown && res.Last >= 0:
			a.chatPromptShow(cs, 0, res.Last, "", true, "unknown")
		case unknown:
			a.chatPromptShow(cs, 0, rows-1, "", true, "unknown")
		}
		return cs.pane.Prompt.Open
	}
	return false
}

// chatPromptShow shows the rows first to last, from now if none showed, if a real prompt
// replaced an unknown whole-screen fallback, or if another prompt replaced the one on
// screen between reads: a click or Enter waits 500 ms (§3.2 rule 8, §9.20).
func (a *App) chatPromptShow(cs *chatState, first, last int, id string, fallback bool, reason string) {
	p := &cs.pane.Prompt
	if last < first {
		return
	}
	ps := &cs.prompt
	native := p.Native()
	rearm := !p.Open || native || ps.fallback && !fallback ||
		id != "" && ps.id != "" && id != ps.id || ps.holdGap
	if native {
		chatPromptDraft(cs.pane)
		ps.holdAfter = time.Time{}
	}
	if rearm {
		p.Box++
		p.Since = a.now()
		p.Notice = view.ChatPromptNoNotice
		ps.logged = false
		if ps.holdAfter.IsZero() {
			// Keys held since a read of none go in again, to the prompt armed anew.
			p.Hold = false
		}
	}
	if !ps.logged {
		a.logf("chat prompt: terminal fallback (%s, %s)", cs.agent, reason)
		ps.logged = true
	}
	ps.holdGap = false
	ps.fallback = fallback
	if id != "" {
		ps.id = id
	} else if fallback {
		ps.id = ""
	}
	p.Open, p.First, p.Last = true, first, last
	p.Screen, p.Waiting, p.WaitedSince = nil, "", time.Time{}
}

func chatPromptHasForm(res proto.ChatPromptResult) bool {
	return res.Open && !res.InMode && res.Screen != nil && res.Screen.Form != nil && len(res.Screen.Form.Options) > 0
}

func (a *App) chatPromptWaiting(name string, res proto.ChatPromptResult) string {
	if res.Agent != nil && res.Agent.Waiting != "" {
		return res.Agent.Waiting
	}
	return a.statuses[name].waiting
}

func (a *App) chatPromptApplySelf(name string, agent proto.PaneAgent, asked time.Time) {
	if st := a.statuses[name]; agent.State == proto.StateWaiting && agent.Waiting == "" &&
		st.state == proto.StateWaiting && st.kind == proto.ShownAgentKind(agent.Kind) {
		agent.Waiting = st.waiting
	}
	a.applySelf(name, agent, asked)
}

func (a *App) chatPromptShowNative(cs *chatState, name string, res proto.ChatPromptResult) {
	ps, p := &cs.prompt, &cs.pane.Prompt
	waiting := a.chatPromptWaiting(name, res)
	screen := view.ChatScreenClean(res.Screen)
	if !p.Native() || ps.holdGap || !chatPromptSameForm(ps.id, *p, res.ID, waiting, screen) {
		p.Box++
		p.Since, p.Notice = a.now(), view.ChatPromptNoNotice
		ps.panePID = 0
	}
	if res.Agent != nil && proto.ShownAgentKind(res.Agent.Kind) == cs.agent && res.Agent.PID != 0 {
		ps.panePID = res.Agent.PID
	}
	p.Open, p.Screen, p.Waiting, p.WaitedSince = true, screen, waiting, ps.since
	p.First, p.Last, p.Hold = 0, 0, false
	ps.id, ps.seen, ps.misses, ps.fallback, ps.logged = res.ID, true, 0, false, false
	ps.holdAfter, ps.holdGap, ps.answered = time.Time{}, false, time.Time{}
}

// The id covers the whole box, including any rows outside the visible screen.
// With older helpers, identical permission choices can belong to different requests.
func chatPromptSameForm(id string, p view.ChatPrompt, nextID, waiting string, screen *proto.ChatScreen) bool {
	if id != "" && nextID != "" {
		return id == nextID
	}
	if p.Waiting == proto.AgentWaitingPermission || waiting == proto.AgentWaitingPermission {
		return p.Waiting == waiting && p.Screen.Token == screen.Token
	}
	f, g := p.Screen.Form, screen.Form
	if p.Waiting != waiting || f.Question != g.Question || f.Multi != g.Multi || len(f.Options) != len(g.Options) {
		return false
	}
	if (f.Input == nil) != (g.Input == nil) || f.Input != nil && f.Input.Kind != g.Input.Kind {
		return false
	}
	for i := range f.Options {
		if f.Options[i].Label != g.Options[i].Label {
			return false
		}
	}
	return true
}

// chatPromptReadIn has the next read come in d, in place of the one on its timer. UI
// thread.
func (a *App) chatPromptReadIn(c *connection, cs *chatState, d time.Duration) {
	ps := &cs.prompt
	if ps.timer != nil {
		ps.timer()
	}
	gen := ps.gen
	ps.timer = a.after(d, func() {
		if gen == cs.prompt.gen {
			cs.prompt.timer = nil
			a.chatPromptRead(c, cs)
		}
	})
}

// terminalPromptKey sees a key on its way to the terminal of a Chat's embedded prompt,
// on the UI thread, and says whether it is held. Enter or Escape answers or dismisses
// the prompt, and the keys after it are dropped till a read from chatPromptHoldSettle
// on tells what came of it: a repeat Enter would otherwise answer a prompt drawn in its
// place before the next read could arm it (DESIGN §3.2 rule 8, §9.20).
func (a *App) terminalPromptKey(tab *terminalTab, mods ui.Modifiers, key ui.Key) bool {
	if a.shutdown || tab == nil {
		return false
	}
	name := a.tabName(tab)
	cs := a.chats[name]
	if cs == nil || !a.m.ChatOn(name) {
		// The terminal shows, the Chat's choice or not (with no tmux).
		return false
	}
	ps := &cs.prompt
	if !cs.pane.Prompt.Open || cs.pane.Prompt.Native() || !ps.holdAfter.IsZero() || cs.pane.Prompt.Hold || !cs.pane.PromptEntered() {
		// The Chat shows in place of the terminal, which takes keys only in a prompt
		// the user went into as it shows now. The rest are left over from one gone or
		// held, or from one before another armed in its place, before a frame takes
		// the keyboard back: dropped.
		return true
	}
	c := a.current
	if mods != 0 || key != ui.KeyEnter && key != ui.KeyEscape || !ps.on || c == nil || !a.live(c) || c.chatQueue == nil {
		// With no read to come, nothing would end a hold.
		return false
	}
	ps.holdAfter, ps.holdMisses = a.now().Add(chatPromptHoldSettle), 0
	cs.pane.Prompt.Hold = true
	if !ps.busy {
		// One on its way comes back stale and asks again (chatPromptFound).
		a.chatPromptReadIn(c, cs, chatPromptHoldSettle)
	}
	a.AfterFrame()
	return false
}
