package app

import (
	"reflect"
	"slices"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func (h *chatHarness) sendViaServe(t *testing.T, pane *view.ChatPane, text string, afterTurn bool) {
	t.Helper()
	pane.Draft = text
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: text, On: afterTurn})
	if !pane.Sending {
		t.Fatal("send did not start")
	}
	until(t, h.p.drain, func() bool { return !pane.Sending })
}

func steerSnapshot(kind, state, path, steer string) proto.TmuxSnapshot {
	sessions := chatSessions(kind)
	pane := &sessions[0].Windows[0].Panes[0]
	pane.Agent.State, pane.Agent.TranscriptPath, pane.Agent.Steer = state, path, steer
	return proto.TmuxSnapshot{Sessions: sessions}
}

func TestChatSteerFromForegroundSnapshot(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	for _, steer := range []string{proto.SteerReady, proto.SteerSetup, proto.SteerRestart, ""} {
		h.a.applyTmux(steerSnapshot(proto.AgentClaude, proto.StateRunning, chatRecord, steer))
		if pane.Steer != steer {
			t.Fatalf("steer %q, want %q", pane.Steer, steer)
		}
	}
	// A different foreground agent does not lend its keys to the Chat of Claude.
	h.a.applyTmux(steerSnapshot(proto.AgentAgy, "", "", proto.SteerReady))
	if pane.Agent != proto.AgentClaude || pane.Steer != "" {
		t.Fatalf("agent %s, steer %q", pane.Agent, pane.Steer)
	}
	// A matching agent without ChatSteer cannot offer it either.
	h.a.applyTmux(steerSnapshot(proto.AgentPi, proto.StateRunning, piChatRecord, proto.SteerReady))
	if pane.Agent != proto.AgentPi || pane.Steer != "" {
		t.Fatalf("agent %s, steer %q", pane.Agent, pane.Steer)
	}
	snapshot := steerSnapshot(proto.AgentClaude, proto.StateRunning, chatRecord, proto.SteerReady)
	h.a.applyTmux(snapshot)
	if pane.Steer != proto.SteerReady {
		t.Fatalf("steer %q", pane.Steer)
	}
	shell := steerSnapshot(proto.AgentClaude, "", "", "")
	shell.Sessions[0].Windows[0].Panes[0].Agent = nil
	h.a.applyTmux(shell)
	if pane.Steer != "" {
		t.Fatalf("steer %q with no foreground agent", pane.Steer)
	}
}

func TestChatSteerSendsWithoutTerminal(t *testing.T) {
	for _, agent := range []struct{ kind, path string }{
		{proto.AgentClaude, chatRecord},
		{proto.AgentCodex, codexChatRecord},
		// agy before its first message has no record (ADR-0062); alt+m sends both ways (ADR-0100).
		{proto.AgentAgy, agyRecord},
	} {
		t.Run(agent.kind, func(t *testing.T) {
			h := chatApp(t)
			h.a.applyTmux(steerSnapshot(agent.kind, proto.StateIdle, agent.path, proto.SteerSetup))
			pane := h.a.m.Chats["one"]
			h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
			if h.a.terminals["one"] != nil || pane.Send != view.ChatSendReady {
				t.Fatalf("terminal %v, send %v", h.a.terminals["one"] != nil, pane.Send)
			}
			h.sendViaServe(t, pane, "first\r\nline\t ", false)
			h.a.applyTmux(steerSnapshot(agent.kind, proto.StateRunning, agent.path, proto.SteerReady))
			if pane.Send != view.ChatSendRunning || pane.Steer != proto.SteerReady {
				t.Fatalf("running send %v, steer %q", pane.Send, pane.Steer)
			}
			h.f.answerSend(proto.ChatSendResult{Sent: true, Queued: true}, nil)
			h.sendViaServe(t, pane, "while running", false)
			h.sendViaServe(t, pane, "after this turn", true)
			after := proto.ChatRunningStep
			if agent.kind == proto.AgentCodex {
				after = proto.ChatRunningTurn
			}
			want := []proto.ChatSendParams{
				{Session: "one", Agent: agent.kind, TranscriptPath: agent.path, Text: "first\nline"},
				{Session: "one", Agent: agent.kind, TranscriptPath: agent.path, Text: "while running", Running: proto.ChatRunningStep},
				{Session: "one", Agent: agent.kind, TranscriptPath: agent.path, Text: "after this turn", Running: after},
			}
			chatReadyAttachments(h, "/uploads/a.png")
			pane.Draft = "with attachment"
			h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: pane.Draft})
			if pane.Sending || pane.Sent != 3 || pane.Draft != "with attachment" || len(pane.Attachments) != 1 ||
				len(pane.Queue.Items) != 0 || len(h.f.readyChecks()) != 0 {
				t.Fatalf("sending %v, sent %d, draft %q, attachments %v, queue %+v, ready calls %v", pane.Sending, pane.Sent,
					pane.Draft, pane.Attachments, pane.Queue, h.f.readyChecks())
			}
			if got := h.f.sendCalls(); !reflect.DeepEqual(got, want) {
				t.Fatalf("sends %+v, want %+v", got, want)
			}
		})
	}
}

func TestChatSteerRefusalsKeepDraft(t *testing.T) {
	h, pane, term := chatSending(t)
	for _, tc := range []struct {
		reason string
		pasted bool
		want   view.ChatSend
	}{
		{reason: proto.ChatReasonKeys, want: view.ChatSendKeys},
		{reason: proto.ChatReasonRestart, want: view.ChatSendRestart},
		{reason: proto.ChatReadyImages, want: view.ChatSendImages},
		{reason: proto.ChatReasonKeys, pasted: true, want: view.ChatSendLeft},
		{reason: proto.ChatReadyImages, pasted: true, want: view.ChatSendLeft},
		{reason: proto.ChatReadyWaiting, pasted: true, want: view.ChatSendLeft},
		{reason: proto.ChatReadyInMode, want: view.ChatSendMode},
		{reason: proto.ChatReadyComposer, want: view.ChatSendComposer},
		{reason: proto.ChatReadyDraft, want: view.ChatSendComposer},
		{reason: proto.ChatReadyBackground, want: view.ChatSendAway},
		{reason: proto.ChatReadyNoAgent, want: view.ChatSendAway},
		{reason: proto.ChatReadyWaiting, want: view.ChatSendChanged},
		{reason: proto.ChatReadyRunning, want: view.ChatSendChanged},
		{reason: proto.ChatReasonBusy, want: view.ChatSendChanged},
		{reason: proto.ChatReasonConversation, want: view.ChatSendChanged},
		{reason: proto.ChatReasonCommand, want: view.ChatSendCommand},
		{reason: "future", want: view.ChatSendFailed},
	} {
		h.f.answerSend(proto.ChatSendResult{Reason: tc.reason, Pasted: tc.pasted}, nil)
		h.sendViaServe(t, pane, "draft", false)
		if pane.Send != tc.want || pane.Draft != "draft" || pane.Sent != 0 {
			t.Fatalf("%s pasted=%v: send %v, draft %q, sent %d", tc.reason, tc.pasted, pane.Send, pane.Draft, pane.Sent)
		}
	}
	if term.input() != "" || len(h.f.readyChecks()) != 0 || len(h.clearTimers()) != 0 {
		t.Fatalf("terminal %q, ready calls %v, draft clears %d", term.input(), h.f.readyChecks(), len(h.clearTimers()))
	}
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatRefusedFor {
			timer.fn()
		}
	}
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send %v after refusal expired", pane.Send)
	}
}

func TestChatQueueFollowsSubscription(t *testing.T) {
	for _, end := range []string{"unsubscribe", "record", "ended", "disconnect"} {
		t.Run(end, func(t *testing.T) {
			h := chatApp(t)
			pane := h.shown(t)
			id := h.subID()
			queue := proto.ChatQueue{Items: []proto.ChatQueueItem{
				{Text: "first", When: proto.ChatRunningStep, Withdrawable: true},
			}, SendNow: true}
			h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 300, End: 300, Queue: &queue})
			until(t, h.p.drain, func() bool { return reflect.DeepEqual(pane.Queue, queue) })
			h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 300, End: 301})
			until(t, h.p.drain, func() bool { return h.a.chats["one"].end == 301 })
			if !reflect.DeepEqual(pane.Queue, queue) {
				t.Fatalf("queue after omission %+v", pane.Queue)
			}
			empty := proto.ChatQueue{Items: []proto.ChatQueueItem{}}
			h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 301, End: 301, Queue: &empty})
			until(t, h.p.drain, func() bool { return reflect.DeepEqual(pane.Queue, empty) })
			h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 301, End: 301, Queue: &queue})
			until(t, h.p.drain, func() bool { return reflect.DeepEqual(pane.Queue, queue) })
			switch end {
			case "unsubscribe":
				h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
			case "record":
				h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
			case "ended":
				h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 301, End: 301, Ended: true})
				until(t, h.p.drain, func() bool { return h.a.chats["one"].id == "" })
			case "disconnect":
				h.c.cancel()
				h.a.AfterFrame()
			}
			if pane.Queue.SendNow || len(pane.Queue.Items) != 0 {
				t.Fatalf("stale queue %+v", pane.Queue)
			}
		})
	}
}

func TestChatQueueScreenFollowsRename(t *testing.T) {
	h := chatApp(t)
	snapshot := steerSnapshot(proto.AgentCodex, proto.StateRunning, codexChatRecord, proto.SteerReady)
	h.a.applyTmux(snapshot)
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	id := h.subID()
	queue := proto.ChatQueue{Items: []proto.ChatQueueItem{{Text: "first", When: proto.ChatRunningStep}}, SendNow: true}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Queue: &queue})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.Queue.SendNow })
	renamed := steerSnapshot(proto.AgentCodex, proto.StateRunning, codexChatRecord, proto.SteerReady)
	renamed.Sessions[0].Name = "renamed"
	h.a.applyTmux(renamed)
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 && len(h.f.unsubscribes()) == 1 })
	sub := h.f.subscribes()[1]
	if h.a.m.Chats["renamed"] != pane || sub.Session != "renamed" || sub.Path != codexChatRecord ||
		h.f.unsubscribes()[0] != id || len(pane.Queue.Items) != 0 || pane.Queue.SendNow {
		t.Fatalf("renamed subscription %+v, unsubscribes %v, queue %+v", sub, h.f.unsubscribes(), pane.Queue)
	}
}

func TestChatQueueUpdatesBeforeRecordExists(t *testing.T) {
	h := chatApp(t)
	h.a.applyTmux(steerSnapshot(proto.AgentCodex, proto.StateRunning, codexChatRecord, proto.SteerReady))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	id := h.subID()
	cs := h.a.chats["one"]
	empty := proto.ChatQueue{Items: []proto.ChatQueueItem{}}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, Rows: []proto.ChatRow{}, Queue: &empty})
	until(t, h.p.drain, func() bool { return cs.pane.Phase == view.ChatLive })
	if cs.known || cs.file != "" || cs.end != 0 || cs.id != id {
		t.Fatalf("waiting before file: known=%t file=%q end=%d id=%q", cs.known, cs.file, cs.end, cs.id)
	}
	queue := proto.ChatQueue{Items: []proto.ChatQueueItem{{Text: "first", When: proto.ChatRunningStep}}, SendNow: true}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Rows: []proto.ChatRow{}, Queue: &queue})
	until(t, h.p.drain, func() bool { return cs.pane.Queue.SendNow || cs.id != id })
	if !reflect.DeepEqual(cs.pane.Queue, queue) || cs.id != id || cs.known || cs.end != 0 {
		t.Fatalf("queue while missing: %+v id=%q known=%t end=%d", cs.pane.Queue, cs.id, cs.known, cs.end)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", End: 20,
		Rows: []proto.ChatRow{{Kind: proto.ChatKindUser, Text: "first real row"}}})
	until(t, h.p.drain, func() bool { return cs.known })
	if cs.id != id || cs.end != 20 || !reflect.DeepEqual(cs.pane.Queue, queue) || len(h.f.unsubscribes()) != 0 {
		t.Fatalf("after creation: id=%q end=%d queue=%+v unsubscribes=%v", cs.id, cs.end, cs.pane.Queue, h.f.unsubscribes())
	}
}

func TestChatQueueActions(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.a.applyTmux(steerSnapshot(proto.AgentClaude, proto.StateRunning, chatRecord, proto.SteerReady))
	queue := proto.ChatQueue{Items: []proto.ChatQueueItem{
		{Text: "first", When: proto.ChatRunningStep, Withdrawable: true},
	}, SendNow: true}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Start: 300, End: 300, Queue: &queue})
	until(t, h.p.drain, func() bool { return pane.Queue.SendNow })
	for _, tc := range []struct {
		name, draft, wantDraft string
		action                 view.ActionKind
		sendNow                proto.ChatActionResult
		withdraw               proto.ChatWithdrawResult
		err                    error
		want                   view.ChatSend
	}{
		{name: "send", action: view.DoChatSendNow, sendNow: proto.ChatActionResult{Sent: true}, want: view.ChatSendRunning},
		{name: "keys", action: view.DoChatSendNow, sendNow: proto.ChatActionResult{Reason: proto.ChatReasonKeys}, want: view.ChatSendKeys},
		{name: "sent already", action: view.DoChatSendNow, sendNow: proto.ChatActionResult{Reason: proto.ChatReasonEmpty}, want: view.ChatQueueDelivered},
		{name: "send waiting", action: view.DoChatSendNow, sendNow: proto.ChatActionResult{Reason: proto.ChatReadyWaiting}, want: view.ChatSendWaiting},
		{name: "send mode", action: view.DoChatSendNow, sendNow: proto.ChatActionResult{Reason: proto.ChatReadyInMode}, want: view.ChatSendMode},
		{name: "send error", action: view.DoChatSendNow, err: proto.Errorf(proto.CodeInternalError, "test"), want: view.ChatSendFailed},
		{name: "withdraw", action: view.DoChatWithdraw, withdraw: proto.ChatWithdrawResult{Withdrawn: []string{"first", "second\nline"}},
			draft: "writing", wantDraft: "writing\nfirst\nsecond\nline", want: view.ChatSendRunning},
		{name: "withdraw empty draft", action: view.DoChatWithdraw, withdraw: proto.ChatWithdrawResult{Withdrawn: []string{"first"}},
			wantDraft: "first", want: view.ChatSendRunning},
		{name: "left in TUI", action: view.DoChatWithdraw, withdraw: proto.ChatWithdrawResult{Withdrawn: []string{"first"}, Left: true, Reason: proto.ChatReadyWaiting},
			draft: "writing", wantDraft: "writing\nfirst", want: view.ChatQueueLeft},
		{name: "left and empty", action: view.DoChatWithdraw, withdraw: proto.ChatWithdrawResult{Left: true, Reason: proto.ChatReasonEmpty},
			want: view.ChatQueueLeft},
		{name: "withdraw empty queue", action: view.DoChatWithdraw, withdraw: proto.ChatWithdrawResult{Reason: proto.ChatReasonEmpty},
			want: view.ChatQueueDelivered},
		{name: "withdraw waiting", action: view.DoChatWithdraw, withdraw: proto.ChatWithdrawResult{Reason: proto.ChatReadyWaiting},
			want: view.ChatSendWaiting},
		{name: "withdraw away", action: view.DoChatWithdraw, withdraw: proto.ChatWithdrawResult{Reason: proto.ChatReadyBackground},
			want: view.ChatSendAway},
		{name: "withdraw error", action: view.DoChatWithdraw, err: proto.Errorf(proto.CodeInternalError, "test"),
			draft: "writing", wantDraft: "writing", want: view.ChatQueueUnknown},
		{name: "withdraw unknown after partial success", action: view.DoChatWithdraw,
			withdraw: proto.ChatWithdrawResult{Withdrawn: []string{"first"}, Left: true, Reason: proto.ChatReasonUnknown},
			draft:    "writing", wantDraft: "writing\nfirst", want: view.ChatQueueUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := make(chan proto.ChatQueueParams, 1)
			h.f.mu.Lock()
			h.f.sendNow, h.f.withdraw = nil, nil
			if tc.action == view.DoChatSendNow {
				h.f.sendNow = func(p proto.ChatSendNowParams) (proto.ChatActionResult, error) {
					args <- p
					return tc.sendNow, tc.err
				}
			} else {
				h.f.withdraw = func(p proto.ChatWithdrawParams) (proto.ChatWithdrawResult, error) {
					args <- p
					return tc.withdraw, tc.err
				}
			}
			h.f.mu.Unlock()
			pane.Draft = tc.draft
			action := view.Action{Kind: tc.action, Session: "one"}
			h.a.do(action)
			if !pane.Sending || pane.Draft != tc.draft {
				t.Fatalf("sending %v, draft %q", pane.Sending, pane.Draft)
			}
			gen := h.a.chats["one"].send.gen
			h.a.do(action)
			if h.a.chats["one"].send.gen != gen {
				t.Fatal("an action started while another was pending")
			}
			until(t, h.p.drain, func() bool { return !pane.Sending })
			select {
			case got := <-args:
				if want := (proto.ChatQueueParams{Session: "one", Agent: proto.AgentClaude, TranscriptPath: chatRecord}); got != want {
					t.Fatalf("params %+v, want %+v", got, want)
				}
			default:
				t.Fatal("no request")
			}
			if pane.Send != tc.want || pane.Draft != tc.wantDraft || pane.Sent != 0 || !slices.Equal(pane.Queue.Items, queue.Items) {
				t.Fatalf("send %v, draft %q, sent %d, queue %+v", pane.Send, pane.Draft, pane.Sent, pane.Queue)
			}
		})
	}
}
