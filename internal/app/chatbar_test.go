package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func (h *chatHarness) notifyBarStats(t *testing.T, id string, turns int64) {
	t.Helper()
	h.f.mu.Lock()
	server := h.f.server
	h.f.mu.Unlock()
	err := server.Notify(proto.NotifyStatsChanged, proto.StatsChangedParams{
		SubscriptionID: id, OTel: proto.StatsOTelOn,
		Totals:  proto.StatsTotals{Requests: 10},
		Summary: &proto.StatsSummary{Turns: turns, Compactions: 2, TTFT: 2900, Speed: 62},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestChatBarStatsVisibleSharedAndDisabled(t *testing.T) {
	h := chatApp(t)
	h.a.m.Settings.ChatBar = view.ChatBarOf(nil, []string{view.ChatBarRing})
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.applyStatus(chatHook("two", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	if len(h.a.barStats.records) != 0 {
		t.Fatal("subscribed for only the context ring")
	}

	h.a.m.Page = view.PageSettings
	h.a.m.Settings.ChatBar = view.ChatBarOf([]string{view.ChatBarCost}, nil)
	h.a.AfterFrame()
	if len(h.a.barStats.records) != 0 {
		t.Fatal("subscribed when Chat was hidden behind settings")
	}
	h.a.m.Page = view.PageMain
	h.a.AfterFrame()
	subs, _ := h.waitStatsCalls(t, 1, 0)
	first := subs[0]
	if !first.Summary || first.Path != chatRecord || first.Agent != proto.AgentClaude {
		t.Fatalf("summary subscribe: %+v", first)
	}

	layout := panes.New([]string{"one", "two"}, "one")
	layout.Split("two", "s1", panes.Right)
	h.a.m.RestoreTabs(layout, layout.Members(), "one")
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "two", On: true})
	if visible := h.a.m.VisibleSessions(); !slices.Contains(visible, "one") || !slices.Contains(visible, "two") {
		t.Fatalf("fixture did not show both chats: %v", visible)
	}
	one, two := h.a.m.Chats["one"], h.a.m.Chats["two"]
	h.notifyBarStats(t, first.SubscriptionID, 19)
	until(t, h.p.drain, func() bool { return one.BarStats != nil && two.BarStats != nil })
	if one.BarStats != two.BarStats || one.BarStats.OTel != proto.StatsOTelOn ||
		one.BarStats.Totals.Requests != 10 || one.BarStats.Summary != (proto.StatsSummary{Turns: 19, Compactions: 2, TTFT: 2900, Speed: 62}) {
		t.Fatalf("wrong shared summary: one=%+v two=%+v", one.BarStats, two.BarStats)
	}

	h.a.m.FocusStack(h.a.m.StackIDOf("one"))
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	subs, _ = h.waitStatsCalls(t, 2, 0)
	if subs[1].Summary || subs[1].SubscriptionID == first.SubscriptionID {
		t.Fatal("full tab reused the summary subscription")
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "two", On: false})
	if len(h.a.barStats.records) != 1 || two.BarStats == nil {
		t.Fatal("hiding both chats lost the shared subscription")
	}
	h.a.m.Settings.ChatBar = view.ChatBarOf(nil, nil)
	h.a.AfterFrame()
	_, unsubs := h.waitStatsCalls(t, 2, 1)
	if unsubs[0] != first.SubscriptionID || one.BarStats != nil || two.BarStats != nil || h.a.statsTabFor("one").subscription != subs[1].SubscriptionID {
		t.Fatal("disabling summaries did not clear both chats and preserve the full tab")
	}
	h.notifyBarStats(t, first.SubscriptionID, 20)
	h.p.drain()
	if one.BarStats != nil || two.BarStats != nil {
		t.Fatal("a retired summary event repopulated the bar")
	}
}

func TestChatBarStatsEvictsLeastRecentlyShown(t *testing.T) {
	h := chatApp(t)
	h.a.m.Settings.ChatBar = view.ChatBarOf([]string{view.ChatBarTurn}, nil)
	names := make([]string, proto.MaxStatsSummaries+1)
	for i := range names {
		names[i] = fmt.Sprintf("chat-%02d", i)
		record := fmt.Sprintf("/home/u/.claude/projects/-home-u-proj/record-%02d.jsonl", i)
		h.a.newChat(names[i], proto.AgentClaude, record).pane.On = true
	}
	h.a.m.Mounted = names
	for _, name := range names[:proto.MaxStatsSummaries] {
		h.a.m.Shown = name
		h.a.AfterFrame()
	}
	subs, _ := h.waitStatsCalls(t, proto.MaxStatsSummaries, 0)
	h.notifyBarStats(t, subs[1].SubscriptionID, 19)
	evicted := h.a.m.Chats[names[1]]
	until(t, h.p.drain, func() bool { return evicted.BarStats != nil })
	h.a.m.Shown = names[0]
	h.a.AfterFrame()
	h.a.m.Shown = names[proto.MaxStatsSummaries]
	h.a.AfterFrame()
	_, unsubs := h.waitStatsCalls(t, proto.MaxStatsSummaries+1, 1)
	if unsubs[0] != subs[1].SubscriptionID || evicted.BarStats != nil || len(h.a.barStats.records) != proto.MaxStatsSummaries {
		t.Fatal("summary capacity did not evict the oldest hidden record after revisiting the first")
	}
}

func TestChatBarStatsUsesSharedWindowPage(t *testing.T) {
	h := chatApp(t)
	windowPage := view.PageSettings
	h.a.o.windowPage = func() view.Page { return windowPage }
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	if h.a.m.Page != view.PageMain || len(h.a.barStats.records) != 0 {
		t.Fatal("a background server's own page started a summary behind window settings")
	}
	h.a.m.Page, windowPage = view.PageSettings, view.PageMain
	h.a.AfterFrame()
	h.waitStatsCalls(t, 1, 0)
}

func TestChatBarStatsRecordChangeAndReconnect(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	subs, _ := h.waitStatsCalls(t, 1, 0)
	h.notifyBarStats(t, subs[0].SubscriptionID, 19)
	until(t, h.p.drain, func() bool { return pane.BarStats != nil })
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
	subs, unsubs := h.waitStatsCalls(t, 2, 1)
	if pane.BarStats != nil || unsubs[0] != subs[0].SubscriptionID || subs[1].Path != chatOther {
		t.Fatal("record change carried old summary state")
	}
	h.notifyBarStats(t, subs[1].SubscriptionID, 20)
	until(t, h.p.drain, func() bool { return pane.BarStats != nil })

	h.f.mu.Lock()
	server := h.f.server
	h.f.mu.Unlock()
	_ = server.Close()
	until(t, h.p.drain, func() bool { return h.c.chatQueue == nil })
	if pane.BarStats != nil {
		t.Fatal("serve loss retained stale summary data")
	}
	subs, _ = h.waitStatsCalls(t, 3, 1)
	if subs[2].SubscriptionID == subs[1].SubscriptionID || subs[2].Path != chatOther || !subs[2].Summary {
		t.Fatalf("new serve did not renew the summary: %+v", subs[2])
	}
	h.a.dropSession("one")
	_, unsubs = h.waitStatsCalls(t, 3, 2)
	if unsubs[1] != subs[2].SubscriptionID {
		t.Fatal("ending the session did not retire its summary")
	}
}

func TestChatBarStatsTransientAndFinalFailures(t *testing.T) {
	h := chatApp(t)
	code := proto.CodeTooLarge
	h.f.statsAnswer = func(*proto.Request, proto.StatsSubscribeParams) error {
		h.f.mu.Lock()
		defer h.f.mu.Unlock()
		return proto.Errorf(code, "cannot subscribe")
	}
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	key := chatBarRecord{proto.AgentClaude, chatRecord}
	sub := h.a.barStats.records[key]
	until(t, h.p.drain, func() bool { return sub.retry != nil })
	if sub.wait != chatRetryFirst {
		t.Fatalf("first retry after %v", sub.wait)
	}
	h.f.mu.Lock()
	code = proto.CodeNotFound
	h.f.mu.Unlock()
	h.fireTimers()
	until(t, h.p.drain, func() bool { return sub.gone })
	h.a.AfterFrame()
	h.waitStatsCalls(t, 2, 0)
	if sub.retry != nil || sub.id != "" {
		t.Fatal("terminal failure remained subscribed or scheduled a retry")
	}
}

func TestChatBarStatsOldServe(t *testing.T) {
	for _, supportsFull := range []bool{false, true} {
		t.Run(fmt.Sprintf("full=%v", supportsFull), func(t *testing.T) {
			h := chatApp(t)
			if !supportsFull {
				h.f.statsAnswer = func(*proto.Request, proto.StatsSubscribeParams) error {
					return proto.Errorf(proto.CodeMethodNotFound, "unknown method")
				}
			}
			h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
			h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
			subs, _ := h.waitStatsCalls(t, 1, 0)
			if supportsFull {
				h.f.statsNotify(t, subs[0].SubscriptionID)
			}
			until(t, h.p.drain, func() bool { return h.a.barStats.unsupported })
			h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
			if len(h.a.barStats.records) != 0 || h.a.m.Chats["one"].BarStats != nil {
				t.Fatal("an unsupported serve should not get another summary subscription")
			}
			if supportsFull {
				h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
				subs, unsubs := h.waitStatsCalls(t, 2, 1)
				if subs[1].Summary || unsubs[0] != subs[0].SubscriptionID {
					t.Fatal("old serve kept the summary or could not open the full tab")
				}
			}
		})
	}
}

// pendingTimer reports whether a timer of d is on, not yet fired or stopped.
func (h *chatHarness) pendingTimer(d time.Duration) bool {
	return slices.ContainsFunc(*h.timers, func(x *fakeTimer) bool { return !x.stopped && x.d == d })
}

// TestChatBarStatsUnsubscribeRetried: an unsubscribe the serve did not do holds one
// of its places, so it is asked again on the same serve after a while; once done,
// no more.
func TestChatBarStatsUnsubscribeRetried(t *testing.T) {
	h := chatApp(t)
	h.a.m.Settings.ChatBar = view.ChatBarOf([]string{view.ChatBarCost}, nil)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	subs, _ := h.waitStatsCalls(t, 1, 0)
	h.f.mu.Lock()
	h.f.unsubsLimited = 1
	h.f.mu.Unlock()
	h.a.m.Settings.ChatBar = view.ChatBarOf(nil, nil)
	h.a.AfterFrame()
	h.waitStatsCalls(t, 1, 1)
	until(t, h.p.drain, func() bool { return h.pendingTimer(chatRetryFirst) })
	h.fireTimers()
	_, unsubs := h.waitStatsCalls(t, 1, 2)
	if unsubs[1] != subs[0].SubscriptionID {
		t.Fatalf("asked again for %q, want %q", unsubs[1], subs[0].SubscriptionID)
	}
	h.p.drain()
	if h.pendingTimer(2 * chatRetryFirst) {
		t.Fatal("an unsubscribe done was tried again")
	}
}

// TestChatBarStatsLateMethodNotFound: a serve that lacks the method lacks it however
// the record fared while the call was out.
func TestChatBarStatsLateMethodNotFound(t *testing.T) {
	h := chatApp(t)
	release := make(chan struct{})
	h.f.statsAnswer = func(*proto.Request, proto.StatsSubscribeParams) error {
		<-release
		return proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	}
	h.a.m.Settings.ChatBar = view.ChatBarOf([]string{view.ChatBarCost}, nil)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.waitStatsCalls(t, 1, 0)
	h.a.m.Settings.ChatBar = view.ChatBarOf(nil, nil)
	h.a.AfterFrame()
	if len(h.a.barStats.records) != 0 {
		t.Fatal("the record outlived the setting")
	}
	close(release)
	until(t, h.p.drain, func() bool { return h.a.barStats.unsupported })
	h.a.m.Settings.ChatBar = view.ChatBarOf([]string{view.ChatBarCost}, nil)
	h.a.AfterFrame()
	h.p.drain()
	if subs, _ := h.f.statsCalls(); len(subs) != 1 {
		t.Fatalf("asked a serve without the method again: %+v", subs)
	}
}
