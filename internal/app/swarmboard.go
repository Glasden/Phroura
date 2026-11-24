package app

import (
	"context"
	"strconv"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// The board of a conversation's swarm (ADR-0110 §6) shows in the session's subagents
// tab in place of its list, as the user opened it from the swarm's row or card. It is
// a subscription of its own beside the conversation's (protocol §6.38), only read:
// Phroura writes nothing to the board. As the tab's other subscriptions, it ends with
// its serve, and the next one subscribes again.

// swarmIDPrefix starts the board subscriptions' IDs (protocol §6.38).
const swarmIDPrefix = "sw_"

// swarmHistoryPage is how many older posts one history call asks for.
const swarmHistoryPage = 100

// swarmWatch is a session's board as its subagents tab shows it: open says that the
// user opened it; id names the subscription while there is one, and the retry is on
// its timer; gone says that the server can't show it. paging says that older posts
// are on their way, gen going up as what they would join goes.
type swarmWatch struct {
	open    bool
	id      string
	waiting bool
	retry   func()
	wait    time.Duration
	gone    bool
	paging  bool
	gen     int
}

// swarmShow takes the user's opening of the board of name's conversation's swarm:
// the session's subagents tab opens, or is chosen, and shows it in place of the list
// or a subagent's record. With on false, their going back to the list. UI thread.
func (a *App) swarmShow(name string, on bool) {
	cs := a.chats[name]
	if cs == nil {
		return
	}
	if !on {
		a.swarmClose(cs)
		return
	}
	if cs.path == "" || a.openAgentsTab(name) == nil {
		return
	}
	a.chatSubDrop(cs)
	if cs.swarm.open {
		return
	}
	cs.swarm.open = true
	cs.pane.SwarmBoard = &view.SwarmBoard{Phase: view.ChatLoading}
}

// swarmClose lets go of the board the subagents tab shows, if it does. UI thread.
func (a *App) swarmClose(cs *chatState) {
	if !cs.swarm.open {
		return
	}
	a.swarmEnd(cs)
	a.swarmStopRetry(cs)
	cs.swarm = swarmWatch{gen: cs.swarm.gen + 1}
	cs.pane.SwarmBoard = nil
}

// swarmSync keeps a subscription to the board while the subagents tab shows it, and
// none otherwise, as syncChats does for the conversation. UI thread.
func (a *App) swarmSync(c *connection, cs *chatState, shows, ready bool) {
	sw := &cs.swarm
	if !sw.open {
		return
	}
	switch {
	case !ready:
		if sw.id != "" {
			a.swarmLost(cs)
		}
	case shows && sw.id == "" && !sw.waiting && !sw.gone && cs.path != "":
		a.swarmSubscribe(c, cs)
	case !shows && sw.id != "":
		a.swarmEnd(cs)
	}
}

// swarmSubscribe registers the ID before the call, as the first event can come before
// its result.
func (a *App) swarmSubscribe(c *connection, cs *chatState) {
	a.swarmSerial++
	id := swarmIDPrefix + strconv.FormatUint(a.swarmSerial, 10)
	sw := &cs.swarm
	sw.id = id
	if a.swarmIDs == nil {
		a.swarmIDs = map[string]*chatState{}
	}
	a.swarmIDs[id] = cs
	p := proto.SwarmSubscribeParams{SubscriptionID: id, Agent: cs.agent, Path: cs.path}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		err := q.serve.SwarmSubscribe(ctx, p)
		if err == nil {
			return
		}
		a.logf("swarm subscribe failed (%s)", codeReason(err))
		a.o.Platform.Post(func() {
			if a.shutdown || sw.id != id {
				return
			}
			a.swarmLost(cs)
			// A serve that doesn't know the method won't by the next try.
			if e, ok := proto.AsError(err); ok && (chatFailureFinal(e.Code) || e.Code == proto.CodeMethodNotFound) {
				sw.gone = true
				if b := cs.pane.SwarmBoard; b != nil {
					b.Phase = view.ChatGone
				}
				a.AfterFrame()
				return
			}
			a.swarmRetryLater(cs)
		})
	})
}

// swarmRetryLater subscribes again in a while.
func (a *App) swarmRetryLater(cs *chatState) {
	sw := &cs.swarm
	sw.wait = min(max(sw.wait*2, chatRetryFirst), chatRetryMost)
	a.swarmStopRetry(cs)
	sw.waiting = true
	sw.retry = a.after(sw.wait, func() {
		sw.retry, sw.waiting = nil, false
		if !a.shutdown {
			a.AfterFrame()
		}
	})
}

func (a *App) swarmStopRetry(cs *chatState) {
	sw := &cs.swarm
	if sw.retry != nil {
		sw.retry()
		sw.retry = nil
	}
	sw.waiting = false
}

// swarmLost says that the subscription is gone with no word to the server: the board
// stays as it was last told, and a history call on its way is dropped.
func (a *App) swarmLost(cs *chatState) {
	sw := &cs.swarm
	if sw.id != "" {
		delete(a.swarmIDs, sw.id)
		sw.id = ""
	}
	sw.paging = false
	sw.gen++
	if b := cs.pane.SwarmBoard; b != nil {
		b.Live, b.Paging = false, false
	}
}

// swarmEnd ends a subscription still on the server. The unsubscribe needs no answer,
// and an event on the way is dropped with the ID.
func (a *App) swarmEnd(cs *chatState) {
	id := cs.swarm.id
	if id == "" {
		return
	}
	a.swarmLost(cs)
	c := a.current
	if c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		if err := q.serve.SwarmUnsubscribe(ctx, id); err != nil {
			a.logf("swarm unsubscribe failed (%s)", codeReason(err))
		}
	})
}

// swarmPosts takes an event of channel B: a reset in place of what the board held, or
// posts that follow it (protocol §6.38). UI thread.
func (a *App) swarmPosts(p proto.SwarmPostsParams) {
	cs := a.swarmIDs[p.SubscriptionID]
	if cs == nil || cs.swarm.id != p.SubscriptionID || cs.pane.SwarmBoard == nil {
		return
	}
	sw, b := &cs.swarm, cs.pane.SwarmBoard
	sw.wait = 0
	if p.Reset {
		// What older posts on their way would join is gone.
		sw.paging = false
		sw.gen++
		more := 0
		if p.More != nil {
			more = *p.More
		}
		b.Reset(p.Posts, more)
	} else {
		b.Append(p.Posts)
	}
	b.Live = true
	a.AfterFrame()
}

// swarmHistory asks for the posts before the oldest the board of name's subagents tab
// holds, as the user scrolls to its top. UI thread.
func (a *App) swarmHistory(name string) {
	cs := a.chats[name]
	if cs == nil || cs.pane.SwarmBoard == nil {
		return
	}
	sw, b := &cs.swarm, cs.pane.SwarmBoard
	c := a.current
	first := b.First()
	if !sw.open || sw.id == "" || sw.paging || b.More == 0 || first <= 0 || c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	sw.paging, b.Paging = true, true
	id, gen := sw.id, sw.gen
	p := proto.SwarmHistoryParams{SubscriptionID: id, Before: first, Limit: swarmHistoryPage}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		res, err := q.serve.SwarmHistory(ctx, p)
		if err != nil {
			a.logf("swarm history failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if a.shutdown || sw.id != id || sw.gen != gen || cs.pane.SwarmBoard != b {
				return
			}
			sw.paging, b.Paging = false, false
			if err == nil {
				b.Prepend(res.Posts, res.More)
			}
			a.AfterFrame()
		})
	})
}
