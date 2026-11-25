package app

import (
	"context"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

type chatBarRecord struct{ agent, path string }

func (cs *chatState) barRecord() chatBarRecord { return chatBarRecord{cs.agent, cs.path} }

type chatBarStats struct {
	records     map[chatBarRecord]*chatBarStatsSub
	frame       uint64
	unsupported bool
}

type chatBarStatsSub struct {
	id        string
	lastShown uint64
	gone      bool
	data      *view.ChatBarStats
	statsBackoff
}

// syncChatBar runs alongside the Chat subscriptions. Turns describe the whole
// connection, so they still need syncing when there are no chats yet.
func (a *App) syncChatBar(c *connection, visible []string, ready bool) {
	bar := a.m.Settings.Bar()
	a.syncChatBarStats(c, visible, ready && bar.NeedsStats() && !a.barStats.unsupported)
	if ready {
		a.syncChatBarTurns(c, bar.NeedsTurns())
	}
	a.applyChatBar(ready && bar.NeedsTurns())
}

func (a *App) syncChatBarStats(c *connection, visible []string, needed bool) {
	if len(a.barStats.records) == 0 && (!needed || len(a.chats) == 0) {
		return
	}
	records := map[chatBarRecord]bool{} // values say whether any Chat shows it now
	for _, cs := range a.chats {
		if cs.path != "" && proto.SupportsStats(cs.agent) {
			records[cs.barRecord()] = false
		}
	}
	var shown []chatBarRecord
	page := a.m.Page
	if a.o.windowPage != nil {
		page = a.o.windowPage()
	}
	if needed && page == view.PageMain {
		for _, name := range visible {
			cs := a.chats[name]
			if cs == nil || !cs.pane.On || !a.chatPaneAlive(name) || cs.pane.ReadOnly() || cs.pane.Phase == view.ChatGone {
				continue
			}
			key := cs.barRecord()
			if seen, ok := records[key]; ok && !seen {
				shown = append(shown, key)
				records[key] = true
			}
		}
	}

	b := &a.barStats
	b.frame++
	active := 0
	for key, sub := range b.records {
		seen, kept := records[key]
		switch {
		case !kept || !needed && !sub.gone:
			a.removeChatBarStats(c, key, sub)
		case !sub.gone:
			active++
			if seen {
				sub.lastShown = b.frame
			}
		}
	}
	for _, key := range shown {
		sub := b.records[key]
		if sub == nil {
			if active == proto.MaxStatsSummaries {
				if !a.evictChatBarStats(c, records) {
					continue
				}
				active--
			}
			sub = &chatBarStatsSub{lastShown: b.frame}
			if b.records == nil {
				b.records = map[chatBarRecord]*chatBarStatsSub{}
			}
			b.records[key] = sub
			active++
		}
		if !sub.gone && sub.id == "" && sub.retry == nil {
			a.subscribeChatBarStats(c, key, sub)
		}
	}
}

func (a *App) evictChatBarStats(c *connection, shown map[chatBarRecord]bool) bool {
	var key chatBarRecord
	var oldest *chatBarStatsSub
	for record, sub := range a.barStats.records {
		if sub.gone || shown[record] {
			continue
		}
		if oldest == nil || sub.lastShown < oldest.lastShown ||
			sub.lastShown == oldest.lastShown && (record.agent < key.agent || record.agent == key.agent && record.path < key.path) {
			key, oldest = record, sub
		}
	}
	if oldest == nil {
		return false
	}
	a.removeChatBarStats(c, key, oldest)
	return true
}

func (a *App) removeChatBarStats(c *connection, key chatBarRecord, sub *chatBarStatsSub) {
	delete(a.barStats.records, key)
	sub.stopRetry()
	if sub.id != "" {
		a.statsUnsubscribe(c, sub.id)
	}
}

// chatBarMoved has the bar's numbers of a record follow it to where it went
// (chatMoved): what they show stays till the subscription at the new path tells them
// again.
func (a *App) chatBarMoved(from, to chatBarRecord) {
	b := &a.barStats
	sub := b.records[from]
	if sub == nil || from == to {
		return
	}
	a.removeChatBarStats(a.current, from, sub)
	sub.id, sub.wait, sub.gone = "", 0, false
	if _, taken := b.records[to]; !taken {
		b.records[to] = sub
	}
}

func (a *App) subscribeChatBarStats(c *connection, key chatBarRecord, sub *chatBarStatsSub) {
	id := a.nextStatsID()
	sub.id = id // The first event can arrive before the reply.
	p := proto.StatsSubscribeParams{SubscriptionID: id, Agent: key.agent, Path: key.path, Summary: true}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		err := q.serve.StatsSubscribe(ctx, p)
		if err == nil {
			return
		}
		a.logf("stats summary subscribe failed (%s)", codeReason(err))
		a.o.Platform.Post(func() {
			if !a.live(c) || c.chatQueue != q {
				return
			}
			e, _ := proto.AsError(err)
			// The serve lacks the method whatever became of the record meanwhile.
			if e != nil && e.Code == proto.CodeMethodNotFound {
				a.barStats.unsupported = true
			}
			if a.barStats.records[key] != sub || sub.id != id {
				return
			}
			sub.id, sub.data = "", nil
			switch {
			case e != nil && e.Code == proto.CodeMethodNotFound:
			case e != nil && chatFailureFinal(e.Code):
				sub.gone = true
			default:
				a.statsRetryLater(&sub.statsBackoff)
			}
			a.AfterFrame()
		})
	})
}

func (a *App) chatBarStatsChanged(p proto.StatsChangedParams) {
	if p.SubscriptionID == "" {
		return
	}
	for _, sub := range a.barStats.records {
		if sub.id != p.SubscriptionID {
			continue
		}
		if p.Summary == nil {
			// An older serve can accept the extra parameter and send full data.
			a.barStats.unsupported = true
		} else {
			sub.wait = 0
			sub.data = &view.ChatBarStats{OTel: p.OTel, Totals: p.Totals, Summary: *p.Summary}
		}
		a.AfterFrame()
		return
	}
}

func (a *App) applyChatBar(turnsNeeded bool) {
	changed := false
	for _, cs := range a.chats {
		var stats *view.ChatBarStats
		if sub := a.barStats.records[cs.barRecord()]; sub != nil {
			stats = sub.data
		}
		var turn *proto.Turn
		if w := a.barTurns; turnsNeeded && w != nil {
			turn = w.latest(cs.barRecord())
		}
		if cs.pane.BarStats != stats || cs.pane.BarTurn != turn {
			cs.pane.BarStats, cs.pane.BarTurn = stats, turn
			changed = true
		}
	}
	if changed && !a.shutdown {
		// AfterFrame may be running after the bar was drawn.
		a.o.Platform.Post(func() {})
	}
}

func (a *App) chatBarNotReady() {
	for _, sub := range a.barStats.records {
		sub.stopRetry()
	}
	a.barStats = chatBarStats{}
	if w := a.barTurns; w != nil {
		w.stopRetry()
		a.barTurns = nil
	}
	a.applyChatBar(false)
}
