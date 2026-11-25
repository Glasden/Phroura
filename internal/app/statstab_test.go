package app

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func (f *chatServe) statsCalls() ([]proto.StatsSubscribeParams, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.statsSubs), slices.Clone(f.statsUnsubs)
}

func (f *chatServe) statsNotify(t *testing.T, id string) {
	t.Helper()
	f.mu.Lock()
	s := f.server
	f.mu.Unlock()
	if err := s.Notify(proto.NotifyStatsChanged, proto.StatsChangedParams{SubscriptionID: id, Reset: true, OTel: proto.StatsOTelOff}); err != nil {
		t.Fatal(err)
	}
}

func (h *chatHarness) waitStatsCalls(t *testing.T, subs, unsubs int) (s []proto.StatsSubscribeParams, u []string) {
	t.Helper()
	until(t, h.p.drain, func() bool {
		s, u = h.f.statsCalls()
		return len(s) >= subs && len(u) >= unsubs
	})
	if len(s) != subs || len(u) != unsubs {
		t.Fatalf("stats calls: got %d subscribes and %d unsubscribes, want %d and %d", len(s), len(u), subs, unsubs)
	}
	return s, u
}

func TestStatsTabVisibleSubscription(t *testing.T) {
	h := chatApp(t)
	h.a.m.Panes.RightHidden = true
	h.a.m.KeepKeyboard = true
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	tab := h.a.statsTabFor("one")
	if tab == nil || h.a.statsTabShown() != tab || h.a.m.Panes.RightHidden || !h.a.m.KeepKeyboard {
		t.Fatal("opening stats did not choose and show the tab with keyboard focus unchanged")
	}
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	if len(h.a.m.Right.Tabs) != 1 || h.a.statsTabShown() != tab {
		t.Fatal("opening stats twice created another tab")
	}
	if tab.subscription != "" {
		t.Fatal("subscribed before receiving a record")
	}

	h.f.statsAnswer = func(r *proto.Request, p proto.StatsSubscribeParams) error {
		return r.Notify(proto.NotifyStatsChanged, proto.StatsChangedParams{SubscriptionID: p.SubscriptionID, Reset: true, OTel: proto.StatsOTelOff})
	}
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.applyStatus(chatHook("two", proto.StateRunning, chatOther))
	h.a.AfterFrame()
	subs, _ := h.waitStatsCalls(t, 1, 0)
	first := subs[0]
	if first.Agent != proto.AgentClaude || first.Path != chatRecord || !strings.HasPrefix(first.SubscriptionID, statsIDPrefix) {
		t.Fatalf("subscribed %+v", first)
	}
	until(t, h.p.drain, tab.model.Data.Live)
	if !tab.model.Data.Got() {
		t.Fatal("the first event arrived before the reply and was lost")
	}
	if len(h.f.subscribes()) != 0 {
		t.Fatal("stats opened the Chat transcript subscription")
	}

	h.a.do(view.Action{Kind: view.DoAgentsShow, Session: "one"})
	_, unsubs := h.waitStatsCalls(t, 1, 1)
	if unsubs[0] != first.SubscriptionID || !tab.model.Data.Got() || tab.model.Data.Live() {
		t.Fatal("choosing another tab did not pause stats and keep its snapshot")
	}
	h.a.statsChanged(proto.StatsChangedParams{SubscriptionID: first.SubscriptionID, Reset: true, OTel: proto.StatsOTelOff})
	if tab.model.Data.Live() {
		t.Fatal("an event from the hidden subscription was applied")
	}
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	subs, _ = h.waitStatsCalls(t, 2, 1)
	until(t, h.p.drain, tab.model.Data.Live)
	h.a.m.Panes.RightHidden = true
	h.a.AfterFrame()
	_, unsubs = h.waitStatsCalls(t, 2, 2)
	if unsubs[1] != subs[1].SubscriptionID || unsubs[1] == first.SubscriptionID || tab.model.Data.Live() {
		t.Fatal("collapsing the right pane did not end the renewed subscription")
	}

	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	subs, _ = h.waitStatsCalls(t, 3, 2)
	h.a.m.Page = view.PageSettings
	h.a.AfterFrame()
	_, unsubs = h.waitStatsCalls(t, 3, 3)
	if unsubs[2] != subs[2].SubscriptionID || tab.model.Data.Live() {
		t.Fatal("settings did not pause the hidden stats pane")
	}
	h.a.m.Page = view.PageMain
	h.a.AfterFrame()
	subs, _ = h.waitStatsCalls(t, 4, 3)
	h.a.m.Shown = "two"
	h.a.AfterFrame()
	_, unsubs = h.waitStatsCalls(t, 4, 4)
	if unsubs[3] != subs[3].SubscriptionID || tab.model.Data.Live() {
		t.Fatal("changing the shown session did not end the subscription")
	}
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "two"})
	subs, _ = h.waitStatsCalls(t, 5, 4)
	if subs[4].Path != chatOther {
		t.Fatal("stats followed the wrong session")
	}
	other := h.a.statsTabFor("two")
	h.a.renameView("two", "renamed")
	if other.model.Session != "renamed" || h.a.statsTabFor("renamed") != other {
		t.Fatal("stats did not follow the session rename")
	}
	h.a.do(view.Action{Kind: view.DoCloseTab, Tab: other.id})
	_, unsubs = h.waitStatsCalls(t, 5, 5)
	if unsubs[4] != subs[4].SubscriptionID || h.a.statsTabFor("renamed") != nil {
		t.Fatal("closing stats did not release its subscription")
	}
}

func TestStatsTabOpensRequestedPage(t *testing.T) {
	h := chatApp(t)
	check := func(page string) {
		t.Helper()
		tab := h.a.statsTabFor("one")
		want := &view.StatsTab{Session: "one"}
		want.Open(page)
		if h.a.statsTabShown() != tab || tab == nil || !reflect.DeepEqual(tab.model, want) {
			t.Fatalf("stats tab did not open page %q", page)
		}
	}
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one", Name: view.StatsPageTTFT})
	check(view.StatsPageTTFT)
	tab := h.a.statsTabFor("one")
	h.a.do(view.Action{Kind: view.DoAgentsShow, Session: "one"})
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one", Name: view.StatsPageRequests})
	check(view.StatsPageRequests)
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	check(view.StatsPageRequests)
	if h.a.statsTabFor("one") != tab {
		t.Fatal("selecting another page replaced the tab")
	}
}

func TestStatsTabFollowsRecordAndNewServe(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	tab := h.a.statsTabFor("one")
	subs, _ := h.waitStatsCalls(t, 1, 0)
	h.f.statsNotify(t, subs[0].SubscriptionID)
	until(t, h.p.drain, tab.model.Data.Live)

	h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
	h.a.AfterFrame()
	subs, unsubs := h.waitStatsCalls(t, 2, 1)
	if unsubs[0] != subs[0].SubscriptionID || subs[1].Path != chatOther || tab.model.Data.Got() {
		t.Fatal("record change did not discard the old snapshot and subscribe anew")
	}
	h.a.statsChanged(proto.StatsChangedParams{SubscriptionID: subs[0].SubscriptionID, Reset: true, OTel: proto.StatsOTelOff})
	if tab.model.Data.Got() {
		t.Fatal("a queued event for the old record restored the snapshot")
	}
	h.f.statsNotify(t, subs[1].SubscriptionID)
	until(t, h.p.drain, tab.model.Data.Live)

	h.f.mu.Lock()
	server := h.f.server
	h.f.mu.Unlock()
	_ = server.Close()
	until(t, h.p.drain, func() bool { return h.c.chatQueue == nil })
	if !tab.model.Data.Got() || tab.model.Data.Live() || tab.subscription != "" {
		t.Fatal("serve loss did not pause the retained snapshot")
	}
	subs, _ = h.waitStatsCalls(t, 3, 1)
	if subs[2].SubscriptionID == subs[1].SubscriptionID || subs[2].Path != chatOther {
		t.Fatal("the next serve did not get a fresh subscription")
	}
	h.f.statsNotify(t, subs[2].SubscriptionID)
	until(t, h.p.drain, tab.model.Data.Live)
}

// TestChatRecordMovedKeepsItsNumbers: the bar's numbers and the stats tab follow a
// conversation's record that moved (chatMoved): what they showed stays till the
// subscriptions at the new path tell them again, and what the old ones still send is
// nobody's.
func TestChatRecordMovedKeepsItsNumbers(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	subs, _ := h.waitStatsCalls(t, 1, 0)
	h.notifyBarStats(t, subs[0].SubscriptionID, 19)
	until(t, h.p.drain, func() bool { return pane.BarStats != nil })
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	tab := h.a.statsTabFor("one")
	subs, _ = h.waitStatsCalls(t, 2, 0)
	h.f.statsNotify(t, subs[1].SubscriptionID)
	until(t, h.p.drain, tab.model.Data.Live)
	shown := pane.BarStats

	h.a.applyStatus(chatHook("one", proto.StateRunning, chatMovedRecord))
	h.a.AfterFrame()
	if pane.BarStats != shown || !tab.model.Data.Got() {
		t.Fatal("what the numbers showed went as the record moved")
	}
	subs, unsubs := h.waitStatsCalls(t, 4, 2)
	if !slices.Contains(unsubs, subs[0].SubscriptionID) || !slices.Contains(unsubs, subs[1].SubscriptionID) {
		t.Fatalf("ended %q of %+v", unsubs, subs)
	}
	var summary string
	for _, s := range subs[2:] {
		if s.Path != chatMovedRecord {
			t.Fatalf("subscribed %+v", s)
		}
		if s.Summary {
			summary = s.SubscriptionID
		}
	}
	h.notifyBarStats(t, subs[0].SubscriptionID, 20)
	h.notifyBarStats(t, summary, 21)
	until(t, h.p.drain, func() bool { return pane.BarStats != nil && pane.BarStats.Summary.Turns == 21 })
}

func TestStatsTabFinalFailureFollowsConversation(t *testing.T) {
	for _, code := range []int{proto.CodeNotFound, proto.CodeUnsupported, proto.CodeMethodNotFound, proto.CodeInvalidParams} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			h := chatApp(t)
			h.f.statsAnswer = func(_ *proto.Request, p proto.StatsSubscribeParams) error {
				if p.Path == chatRecord {
					return proto.Errorf(code, "cannot subscribe")
				}
				return nil
			}
			h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
			h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
			tab := h.a.statsTabFor("one")
			until(t, h.p.drain, func() bool { return h.a.chats["one"].statsGone })
			if tab.subscription != "" || tab.retry != nil || tab.model.Data.Live() {
				t.Fatal("final failure left a subscription or scheduled a retry")
			}
			h.a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
			h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
			if h.a.statsTabFor("one").subscription != "" {
				t.Fatal("reopening retried a final failure for the same record")
			}
			h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
			h.a.AfterFrame()
			subs, _ := h.waitStatsCalls(t, 2, 0)
			if subs[1].Path != chatOther || h.a.chats["one"].statsGone {
				t.Fatal("new conversation inherited the old failure")
			}
		})
	}
}

func TestStatsTabTransientFailureBackoff(t *testing.T) {
	h := chatApp(t)
	fail := func(*proto.Request, proto.StatsSubscribeParams) error {
		return proto.Errorf(proto.CodeTooLarge, "too many subscriptions")
	}
	h.f.statsAnswer = fail
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	tab := h.a.statsTabFor("one")
	waits := []time.Duration{chatRetryFirst, 2 * chatRetryFirst}
	for i, want := range waits {
		until(t, h.p.drain, func() bool { return tab.retry != nil })
		h.waitStatsCalls(t, i+1, 0)
		if tab.wait != want || tab.subscription != "" || tab.model.Data.Live() {
			t.Fatalf("retry %d: wait %v, subscription %q, live %v", i, tab.wait, tab.subscription, tab.model.Data.Live())
		}
		if i == 1 {
			h.f.mu.Lock()
			h.f.statsAnswer = nil
			h.f.mu.Unlock()
		}
		h.fireTimers()
	}
	subs, _ := h.waitStatsCalls(t, 3, 0)
	h.f.statsNotify(t, subs[2].SubscriptionID)
	until(t, h.p.drain, tab.model.Data.Live)
	if tab.wait != 0 {
		t.Fatal("a successful event did not reset backoff")
	}
}

func TestStatsChannelAActionsDoNotTakeOver(t *testing.T) {
	h := chatApp(t)
	channel := h.a.channelOptions(h.c)
	h.a.m.Panes.RightHidden = true
	chosen := h.a.m.Right.Chosen
	channel.OnStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.p.drain()
	if h.a.statsTabFor("one") != nil || h.a.m.Right.Chosen != chosen || !h.a.m.Panes.RightHidden {
		t.Fatal("channel A status opened or selected stats")
	}
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "one"})
	h.a.do(view.Action{Kind: view.DoAgentsShow, Session: "one"})
	chosen = h.a.m.Right.Chosen
	channel.OnStatus(chatHook("one", proto.StateRunning, chatOther))
	channel.OnStatus(chatHook("two", proto.StateRunning, chatRecord))
	h.p.drain()
	if h.a.m.Right.Chosen != chosen || h.a.statsTabShown() != nil || h.a.statsTabFor("two") != nil {
		t.Fatal("channel A record change opened or selected stats")
	}
}

func TestStatsBrowserCloseDoNotTakeOver(t *testing.T) {
	f := newBrowserFixture(t)
	h := f.h
	preview := f.tab(t, "T1", "")
	h.a.do(view.Action{Kind: view.DoStatsShow, Session: "ph-app-1"})
	stats := h.a.statsTabFor("ph-app-1")
	if stats == nil {
		t.Fatal("the user did not get a stats tab")
	}
	// The user has returned to the browser. Its agent can still close it.
	right := &h.a.m.Right
	right.Chosen = slices.IndexFunc(right.Tabs, func(t view.RightTab) bool { return t.ID == preview.id })
	if right.Chosen < 0 {
		t.Fatal("no preview to choose")
	}
	f.b.CloseTab(f.e.ep, "T1")
	h.p.drain()
	if h.a.previewTab(preview.id) != nil || h.a.statsTabFor("ph-app-1") != stats || right.Chosen != -1 {
		t.Fatal("the browser client's close chose the stats tab")
	}
}
