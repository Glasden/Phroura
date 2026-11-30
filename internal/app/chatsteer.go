package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// chatSendSteer leaves the draft and attachments in Chat until serve confirms that
// the TUI accepted them (§6.20). Serve owns the paste, screen checks and keystrokes.
func (a *App) chatSendSteer(name string, cs *chatState, spec proto.AgentSpec, text string, afterTurn bool) {
	if !cs.pane.On {
		return
	}
	p := proto.ChatSendParams{Session: name, Agent: cs.agent, Text: text, TranscriptPath: cs.path}
	switch a.chatSendBlock(name, cs) {
	case view.ChatSendReady:
	case view.ChatSendRunning:
		if cs.pane.Steer != proto.SteerReady || len(cs.pane.Attachments) != 0 {
			return
		}
		p.Running = proto.ChatRunningStep
		if afterTurn && spec.ChatSteerTurn {
			p.Running = proto.ChatRunningTurn
		}
	default:
		return
	}
	if spec.ChatAttachments {
		paths, ok := a.chatAttachPaths(cs)
		if !ok {
			return
		}
		p.Attachments = paths
	}
	if text == "" && (len(p.Attachments) == 0 || spec.ChatAttachmentsNeedText) {
		return
	}
	if p.Validate() != nil {
		a.chatSendRefused(cs, view.ChatSendFailed)
		return
	}
	timeout := chatCallTimeout
	if spec.ChatImageWait {
		for _, path := range p.Attachments {
			if spec.ChatImagePath(path) {
				timeout += chatImageWaitMost
			}
		}
	}
	draft := cs.pane.ComposerDraft()
	var attachments []int
	for _, card := range cs.pane.Attachments {
		attachments = append(attachments, card.ID)
	}
	chatSteerCall(a, cs, timeout, view.ChatSendLeft, func(ctx context.Context, serve *chanb.ChatCalls) (proto.ChatSendResult, error) {
		return serve.Send(ctx, p)
	}, func(res proto.ChatSendResult) {
		switch {
		case res.Sent:
			if cs.pane.ComposerDraft() == draft {
				cs.pane.SetPlainDraft("")
				cs.pane.Sent++
			}
			if len(attachments) != 0 {
				// Sent files stay on the server. Keep cards added while serve was sending.
				for _, id := range attachments {
					delete(cs.attach.files, id)
				}
				cs.pane.Attachments = slices.DeleteFunc(cs.pane.Attachments, func(card view.ChatAttachment) bool {
					return slices.Contains(attachments, card.ID)
				})
				cs.attach.revision++
			}
			a.chatProbeSoon(cs)
		case res.Pasted:
			a.chatSendRefused(cs, view.ChatSendLeft)
		default:
			why := chatSteerRefusal(res.Reason)
			a.chatSendRefused(cs, why)
			if why == view.ChatSendChanged {
				a.chatProbeSoon(cs)
			}
		}
	})
}

func (a *App) chatInterruptSteer(name string, cs *chatState) {
	if cs.send.busy || !cs.pane.On || a.chatSendBlock(name, cs) != view.ChatSendRunning {
		return
	}
	p := proto.ChatInterruptParams{Session: name, Agent: cs.agent}
	chatSteerCall(a, cs, chatCallTimeout, view.ChatSendFailed, func(ctx context.Context, serve *chanb.ChatCalls) (proto.ChatActionResult, error) {
		return serve.Interrupt(ctx, p)
	}, func(res proto.ChatActionResult) {
		if !res.Sent {
			a.chatSendRefused(cs, chatSteerRefusal(res.Reason))
		}
		a.chatProbeSoon(cs)
	})
}

// chatQueueAction operates on the TUI queue (§6.34). The next chat.rows event
// supplies the queue after the action.
func (a *App) chatQueueAction(name string, withdraw bool) {
	cs, c := a.chats[name], a.current
	if cs == nil || cs.send.busy || !cs.pane.On || !cs.pane.Available || c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	if withdraw && !spec.ChatWithdraw || !withdraw && !spec.ChatSendNow {
		return
	}
	a.noteInput(name)
	p := proto.ChatQueueParams{Session: name, Agent: cs.agent, TranscriptPath: cs.path}
	if !withdraw {
		chatSteerCall(a, cs, chatCallTimeout, view.ChatSendFailed, func(ctx context.Context, serve *chanb.ChatCalls) (proto.ChatActionResult, error) {
			return serve.SendNow(ctx, p)
		}, func(res proto.ChatActionResult) {
			if res.Sent {
				return
			}
			if res.Reason == proto.ChatReasonEmpty {
				a.chatSendRefused(cs, view.ChatQueueDelivered)
				return
			}
			a.chatSendRefused(cs, chatQueueRefusal(res.Reason))
		})
		return
	}
	// Codex can wait a second for each item it pulls back (§6.34).
	timeout := chatCallTimeout + proto.MaxChatQueueItems*time.Second
	chatSteerCall(a, cs, timeout, view.ChatQueueUnknown, func(ctx context.Context, serve *chanb.ChatCalls) (proto.ChatWithdrawResult, error) {
		return serve.Withdraw(ctx, p)
	}, func(res proto.ChatWithdrawResult) {
		if len(res.Withdrawn) != 0 {
			draft := cs.pane.ComposerDraft()
			if draft != "" {
				draft += "\n"
			}
			cs.pane.SetPlainDraft(draft + strings.Join(res.Withdrawn, "\n"))
		}
		switch {
		case res.Reason == proto.ChatReasonUnknown:
			a.chatSendRefused(cs, view.ChatQueueUnknown)
		case res.Left:
			a.chatSendRefused(cs, view.ChatQueueLeft)
		case len(res.Withdrawn) == 0 && res.Reason == proto.ChatReasonEmpty:
			a.chatSendRefused(cs, view.ChatQueueDelivered)
		case res.Reason != "":
			a.chatSendRefused(cs, chatQueueRefusal(res.Reason))
		}
	})
}

func chatQueueRefusal(reason string) view.ChatSend {
	if reason == proto.ChatReadyWaiting {
		return view.ChatSendWaiting
	}
	return chatSteerRefusal(reason)
}

func chatSteerRefusal(reason string) view.ChatSend {
	switch reason {
	case proto.ChatReasonKeys:
		return view.ChatSendKeys
	case proto.ChatReasonRestart:
		return view.ChatSendRestart
	case proto.ChatReadyImages:
		return view.ChatSendImages
	case proto.ChatReadyIdle, proto.ChatReasonChanged:
		return view.ChatSendChanged
	}
	if why := chatDirectRefusal(reason); why != view.ChatSendUnconfirmed {
		return why
	}
	return view.ChatSendFailed
}

// chatSteerCall keeps serve's action off the UI thread. The caller has checked the
// connection and Chat, and a result for a record that went away is discarded.
func chatSteerCall[T any](a *App, cs *chatState, timeout time.Duration, failure view.ChatSend, call func(context.Context, *chanb.ChatCalls) (T, error), done func(T)) {
	a.chatSendClear(cs)
	c := a.current
	serve := c.chatQueue.serve
	cs.send.busy, cs.send.serverAction = true, true
	cs.send.gen++
	gen := cs.send.gen
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, timeout)
		defer cancel()
		res, err := call(ctx, serve)
		a.o.Platform.Post(func() {
			if a.shutdown || cs.send.gen != gen {
				return
			}
			cs.send.busy, cs.send.serverAction = false, false
			defer a.AfterFrame()
			if err != nil {
				a.chatSendRefused(cs, failure)
				return
			}
			done(res)
		})
	})
}
