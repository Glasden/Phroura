package app

import (
	"context"
	"slices"
	"strconv"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const statsIDPrefix = "st_"

type statsTab struct {
	rightTabState
	model        *view.StatsTab
	subscription string
	statsBackoff
}

func (t *statsTab) release(a *App) { a.statsEnd(t) }

func (a *App) statsTabFor(owner string) *statsTab {
	for _, tab := range a.rightTabs {
		if t, ok := tab.(*statsTab); ok && t.owner == owner {
			return t
		}
	}
	return nil
}

// openStatsTab is called only by DoStatsShow. Viewing the data leaves keyboard
// focus where the user had it.
func (a *App) openStatsTab(owner, page string) {
	if owner == "" || owner == unownedOwner {
		return
	}
	right := a.rightPane(owner)
	tab := a.statsTabFor(owner)
	if tab == nil {
		tab = &statsTab{rightTabState: rightTabState{id: a.nextTab("st", &a.nextStats), owner: owner}, model: &view.StatsTab{Session: owner}}
		if err := a.registerRightTab(tab, view.RightTab{ID: tab.id, Kind: view.TabStats, Stats: tab.model}); err != nil {
			return
		}
	}
	right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == tab.id })
	right.Inbox, a.m.Panes.RightHidden = false, false
	right.ForgetOpeners()
	if page != "" {
		tab.model.Open(page)
	}
}

func (a *App) statsTabShown() *statsTab {
	rp := &a.m.Right
	if a.m.Page != view.PageMain || a.m.Panes.RightHidden || rp.Inbox || rp.Chosen < 0 || rp.Chosen >= len(rp.Tabs) {
		return nil
	}
	if tab, ok := a.rightTabs[rp.Tabs[rp.Chosen].ID].(*statsTab); ok && tab.owner == a.rightSession {
		return tab
	}
	return nil
}

// syncStats ends hidden subscriptions before asking for the visible one.
func (a *App) syncStats() {
	shown := a.statsTabShown()
	for _, tab := range a.rightTabs {
		if t, ok := tab.(*statsTab); ok && t != shown {
			a.statsEnd(t)
		}
	}
	if shown == nil {
		return
	}
	cs := a.chats[shown.owner]
	c := a.current
	switch {
	case c == nil || !a.live(c) || c.chatQueue == nil:
		a.statsLost(shown)
		shown.stopRetry()
	case cs == nil || cs.path == "" || !proto.SupportsStats(cs.agent):
		a.statsEnd(shown)
	case cs.statsGone:
		shown.model.Data.Gone()
	case shown.subscription == "" && shown.retry == nil:
		a.statsSubscribe(c, shown, cs)
	}
}

func (a *App) nextStatsID() string {
	a.statsSerial++
	return statsIDPrefix + strconv.FormatUint(a.statsSerial, 10)
}

func (a *App) statsSubscribe(c *connection, tab *statsTab, cs *chatState) {
	id := a.nextStatsID()
	// A first event can arrive before the reply.
	tab.subscription = id
	if a.statsIDs == nil {
		a.statsIDs = map[string]*statsTab{}
	}
	a.statsIDs[id] = tab
	p := proto.StatsSubscribeParams{SubscriptionID: id, Agent: cs.agent, Path: cs.path}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		err := q.serve.StatsSubscribe(ctx, p)
		if err == nil {
			return
		}
		a.logf("stats subscribe failed (%s)", codeReason(err))
		a.o.Platform.Post(func() {
			if !a.live(c) || tab.subscription != id {
				return
			}
			a.statsLost(tab)
			if e, ok := proto.AsError(err); ok && (chatFailureFinal(e.Code) || e.Code == proto.CodeMethodNotFound) {
				cs.statsGone = true
				tab.model.Data.Gone()
			} else {
				a.statsRetryLater(&tab.statsBackoff)
			}
			a.AfterFrame()
		})
	})
}

type statsBackoff struct {
	retry func()
	wait  time.Duration
}

func (a *App) statsRetryLater(b *statsBackoff) {
	b.wait = min(max(b.wait*2, chatRetryFirst), chatRetryMost)
	pending := true
	cancel := a.after(b.wait, func() {
		if !pending {
			return
		}
		b.retry = nil
		if !a.shutdown {
			a.AfterFrame()
		}
	})
	b.retry = func() {
		pending = false
		cancel()
	}
}

func (b *statsBackoff) stopRetry() {
	if b.retry != nil {
		b.retry()
		b.retry = nil
	}
}

func (a *App) statsLost(tab *statsTab) {
	if tab.subscription != "" {
		delete(a.statsIDs, tab.subscription)
		tab.subscription = ""
	}
	tab.model.Data.Pause()
}

func (a *App) statsEnd(tab *statsTab) {
	tab.stopRetry()
	id := tab.subscription
	if id == "" {
		return
	}
	a.statsLost(tab)
	c := a.current
	a.statsUnsubscribe(c, id)
}

// statsUnsubscribeTries is how many times an unsubscribe is tried again on the serve
// it was for, the serve not having done it: one left there holds one of the serve's
// places (protocol §6.36) till the serve ends.
const statsUnsubscribeTries = 4

func (a *App) statsUnsubscribe(c *connection, id string) { a.statsUnsubscribeTry(c, id, 0) }

func (a *App) statsUnsubscribeTry(c *connection, id string, tries int) {
	if c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		err := q.serve.StatsUnsubscribe(ctx, id)
		if err == nil {
			return
		}
		a.logf("stats unsubscribe failed (%s)", codeReason(err))
		if e, _ := proto.AsError(err); e != nil && chatFailureFinal(e.Code) || tries >= statsUnsubscribeTries {
			return
		}
		a.o.Platform.Post(func() {
			if a.shutdown || !a.live(c) || c.chatQueue != q {
				return
			}
			a.after(chatRetryFirst<<tries, func() {
				if !a.shutdown && a.live(c) && c.chatQueue == q {
					a.statsUnsubscribeTry(c, id, tries+1)
				}
			})
		})
	})
}

func (a *App) statsNotReady() {
	for _, tab := range a.rightTabs {
		if t, ok := tab.(*statsTab); ok {
			a.statsLost(t)
			t.stopRetry()
			t.wait = 0
		}
	}
}

func (a *App) statsForget(name string) {
	if tab := a.statsTabFor(name); tab != nil {
		a.statsEnd(tab)
		tab.wait = 0
		tab.model.Data.Forget()
	}
}

func (a *App) statsChanged(p proto.StatsChangedParams) {
	if tab := a.statsIDs[p.SubscriptionID]; tab != nil {
		tab.wait = 0
		tab.model.Data.Apply(p, a.now())
		a.AfterFrame()
		return
	}
	a.chatBarStatsChanged(p)
}
