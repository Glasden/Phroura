package app

import (
	"context"
	"slices"
	"strconv"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// The chip on a stack's bar and a session's subagents tab (ADR-0067) read what the
// conversation's subagents, workflows and delegations are doing from a subscription
// of their own (protocol §6.25), apart from the Chat's: one for each session whose
// conversation the window knows while a stack shows it, its terminal or its Chat, or
// while its subagents tab shows. As the Chat's, it ends with its serve, and the next
// one subscribes again.

// subagentsIDPrefix starts the subscriptions' IDs (protocol §6.25).
const subagentsIDPrefix = "sa_"

// subagentsWatch is a session's subscription to its conversation's subagents: id
// while there is one, the retry on its timer, and gone once the server said that the
// record can't be watched, till the conversation changes or a serve is new.
type subagentsWatch struct {
	id      string
	waiting bool
	retry   func()
	wait    time.Duration
	gone    bool
}

// boardSync keeps the subscription of a session's subagents while shows, and none
// otherwise, as syncChats does for its Chat. UI thread.
func (a *App) boardSync(c *connection, cs *chatState, shows, ready bool) {
	w := &cs.board
	switch {
	case !ready:
		if w.id != "" {
			a.boardLost(cs)
		}
	case shows && w.id == "" && !w.waiting && !w.gone && cs.path != "":
		a.boardSubscribe(c, cs)
	case !shows && w.id != "":
		a.boardEnd(cs)
	}
}

// boardSubscribe registers the ID before the call, as the first event can come
// before its result.
func (a *App) boardSubscribe(c *connection, cs *chatState) {
	a.boardSerial++
	id := subagentsIDPrefix + strconv.FormatUint(a.boardSerial, 10)
	w := &cs.board
	w.id = id
	if a.boardIDs == nil {
		a.boardIDs = map[string]*chatState{}
	}
	a.boardIDs[id] = cs
	p := proto.SubagentsSubscribeParams{SubscriptionID: id, Agent: cs.agent, Path: cs.path}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		err := q.serve.SubagentsSubscribe(ctx, p)
		if err == nil {
			return
		}
		a.logf("subagents subscribe failed (%s)", codeReason(err))
		a.o.Platform.Post(func() {
			if a.shutdown || w.id != id {
				return
			}
			a.boardLost(cs)
			// A serve that doesn't know the method won't by the next try.
			if e, ok := proto.AsError(err); ok && (chatFailureFinal(e.Code) || e.Code == proto.CodeMethodNotFound) {
				w.gone = true
				a.AfterFrame()
				return
			}
			a.boardRetryLater(cs)
		})
	})
}

// boardRetryLater subscribes again in a while.
func (a *App) boardRetryLater(cs *chatState) {
	w := &cs.board
	w.wait = min(max(w.wait*2, chatRetryFirst), chatRetryMost)
	a.boardStopRetry(cs)
	w.waiting = true
	w.retry = a.after(w.wait, func() {
		w.retry, w.waiting = nil, false
		if !a.shutdown {
			a.AfterFrame()
		}
	})
}

func (a *App) boardStopRetry(cs *chatState) {
	w := &cs.board
	if w.retry != nil {
		w.retry()
		w.retry = nil
	}
	w.waiting = false
}

// boardLost says that the subscription is gone with no word to the server: what the
// tab and the chip show stays as it was last told, and stands still.
func (a *App) boardLost(cs *chatState) {
	w := &cs.board
	if w.id != "" {
		delete(a.boardIDs, w.id)
		w.id = ""
	}
	cs.pane.PauseBoard()
}

// boardEnd ends a subscription still on the server. The unsubscribe needs no
// answer, and an event on the way is dropped with the ID.
func (a *App) boardEnd(cs *chatState) {
	id := cs.board.id
	if id == "" {
		return
	}
	a.boardLost(cs)
	c := a.current
	if c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		if err := q.serve.SubagentsUnsubscribe(ctx, id); err != nil {
			a.logf("subagents unsubscribe failed (%s)", codeReason(err))
		}
	})
}

// boardForget lets go of the subscription and what it told, as the conversation
// changes: the next subscription is of the new one.
func (a *App) boardForget(cs *chatState) {
	a.boardEnd(cs)
	a.boardStopRetry(cs)
	cs.board.wait, cs.board.gone = 0, false
	cs.pane.ForgetBoard()
}

// subagentsChanged takes an event of channel B: every one is the whole of what the
// conversation's subagents are doing (protocol §6.25). UI thread.
func (a *App) subagentsChanged(p proto.SubagentsChangedParams) {
	cs := a.boardIDs[p.SubscriptionID]
	if cs == nil || cs.board.id != p.SubscriptionID {
		return
	}
	cs.board.wait = 0
	cs.pane.SetBoard(p.Agents, p.Delegations)
	a.AfterFrame()
}

// agentsTab is a session's subagents tab. What it shows is the session's: the
// snapshot its chatState holds, and the record of a subagent, which goes as the tab
// does.
type agentsTab struct {
	rightTabState
	model *view.AgentsTab
}

func (t *agentsTab) release(a *App) {
	if cs := a.chats[t.owner]; cs != nil {
		a.chatSubDrop(cs)
		a.swarmClose(cs)
	}
}

// agentsTabFor is owner's subagents tab, nil while it has none.
func (a *App) agentsTabFor(owner string) *agentsTab {
	for _, tab := range a.rightTabs {
		if t, ok := tab.(*agentsTab); ok && t.owner == owner {
			return t
		}
	}
	return nil
}

// openAgentsTab opens owner's subagents tab, or finds it, and chooses it, the right
// island showing: only the user's doing (ADR-0067, AGENTS.md invariant 4). UI
// thread.
func (a *App) openAgentsTab(owner string) *agentsTab {
	if a.shutdown || owner == "" || owner == unownedOwner {
		return nil
	}
	a.AfterFrame()
	right := a.rightPane(owner)
	tab := a.agentsTabFor(owner)
	if tab == nil {
		tab = &agentsTab{rightTabState: rightTabState{id: a.nextTab("s", &a.nextAgents), owner: owner}, model: &view.AgentsTab{Session: owner}}
		if err := a.registerRightTab(tab, view.RightTab{ID: tab.id, Kind: view.TabAgents, Agents: tab.model}); err != nil {
			return nil
		}
	}
	right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == tab.id })
	right.Inbox, a.m.Panes.RightHidden = false, false
	right.ForgetOpeners()
	return tab
}

// agentsTabShown says that name's subagents tab is what the right island shows.
func (a *App) agentsTabShown(name string) bool {
	if name == "" || name != a.rightSession || a.m.Panes.RightHidden {
		return false
	}
	rp := &a.m.Right
	return !rp.Inbox && rp.Chosen >= 0 && rp.Chosen < len(rp.Tabs) && rp.Tabs[rp.Chosen].Kind == view.TabAgents
}
