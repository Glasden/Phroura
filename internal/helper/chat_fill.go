package helper

import (
	"context"
	"time"

	"phroura/internal/proto"
)

const (
	chatFillPoll    = 20 * time.Millisecond
	chatFillTimeout = time.Second
)

// chatFillScreen is the same crop used for the prompt token, with the
// terminal cursor row and reverse spans that screen trimming would remove.
// cursorVisible is known only for an agent whose screen state serve reads.
type chatFillScreen struct {
	lines                   []string
	styled                  [][]proto.ChatSpan
	reverse                 []chatScreenReverse
	cols                    int
	cursorColumn, cursorRow int
	cursorVisible           bool
}

type chatFillPlan struct {
	arrival   []string
	finish    string
	confirmed func(chatFillScreen, string) bool // empty text means check the empty, focused field
}

type promptFillReader interface {
	agentAdapter
	ChatPromptFill(screen chatFillScreen, input proto.ChatFormInput) (plan chatFillPlan, reason string)
}

func (s *serveState) chatFill(ctx context.Context, p proto.ChatFillParams) (proto.ChatSendResult, error) {
	var zero proto.ChatSendResult
	spec, allowed := proto.LookupAgent(p.Agent)
	adapter, supported := lookupAdapter(p.Agent).(promptFillReader)
	if !allowed || !spec.ChatFill || !supported {
		return zero, proto.Errorf(proto.CodeUnsupported, "agent chat fill is unavailable")
	}
	initial, lock, busy, err := s.beginChatAction(ctx, p.Session)
	if err != nil {
		return zero, err
	}
	if busy {
		return proto.ChatSendResult{Reason: proto.ChatReasonBusy}, nil
	}
	defer lock.Close()

	capture, err := s.captureChatPromptWithCursor(ctx, p.Session, p.Agent, true, true)
	if err != nil {
		return zero, chatActionError(err)
	}
	reason, err := s.chatPromptActionReason(capture, p.Agent)
	if err != nil {
		return zero, chatActionError(err)
	}
	if reason != "" {
		return proto.ChatSendResult{Reason: reason}, nil
	}
	screen := capture.result.Screen
	if !capture.matchesPane(initial) || screen == nil || screen.Token != p.Token {
		return proto.ChatSendResult{Reason: proto.ChatReasonChanged}, nil
	}
	if screen.Form == nil || screen.Form.Input == nil {
		return proto.ChatSendResult{Reason: proto.ChatReasonNoInput}, nil
	}
	input := *screen.Form.Input
	if input.Text != "" {
		return proto.ChatSendResult{Reason: proto.ChatReadyDraft}, nil
	}
	plan, reason := adapter.ChatPromptFill(capture.fill, input)
	if reason != "" {
		return proto.ChatSendResult{Reason: reason}, nil
	}
	target := capture.pane.paneID
	if err := s.sendChatKeys(ctx, target, plan.arrival); err != nil {
		return zero, err
	}
	focused, err := s.waitChatFill(ctx, p, capture, plan, "")
	if err != nil {
		return zero, err
	}
	if !focused {
		return proto.ChatSendResult{Reason: proto.ChatReasonFocus}, nil
	}

	inputText := proto.NormalizeChatText(p.Text)
	if err := s.pasteChatTo(ctx, target, inputText, true); err != nil {
		return zero, err
	}
	confirmed, err := s.waitChatFill(ctx, p, capture, plan, inputText)
	if err != nil && ctx.Err() != nil {
		return zero, err
	}
	if !confirmed {
		// Even if the confirmation read failed, the user's text may remain in the field.
		return proto.ChatSendResult{Reason: proto.ChatReasonUnconfirmed, Pasted: true}, nil
	}
	if err := s.sendChatKeyTo(ctx, target, plan.finish); err != nil {
		return zero, err
	}
	s.recordChatInput(initial.pid)
	return proto.ChatSendResult{Sent: true}, nil
}

func (s *serveState) waitChatFill(ctx context.Context, p proto.ChatFillParams, original chatPromptCapture, plan chatFillPlan, text string) (bool, error) {
	deadline := s.chatTime().Add(chatFillTimeout)
	poll, cancel := context.WithTimeout(ctx, chatFillTimeout)
	defer cancel()
	for remaining := deadline.Sub(s.chatTime()); remaining > 0; remaining = deadline.Sub(s.chatTime()) {
		if err := s.waitChat(poll, min(chatFillPoll, remaining)); err != nil {
			if ctx.Err() == nil && poll.Err() != nil {
				return false, nil
			}
			return false, chatActionError(err)
		}
		capture, err := s.captureChatPromptWithCursor(poll, p.Session, p.Agent, true, true)
		if poll.Err() != nil || s.chatTime().After(deadline) {
			break
		}
		if err != nil {
			return false, chatActionError(err)
		}
		agent := capture.result.Agent
		if !capture.matchesPane(original.pane) || agent == nil || agent.PID != original.result.Agent.PID ||
			capture.result.InMode || !capture.result.Open || agent.State != proto.StateWaiting {
			return false, nil
		}
		if !plan.confirmed(capture.fill, text) {
			continue
		}
		// tmux honors -p only when bracketed paste mode is enabled. Old tmux
		// releases can omit the flag, as with chat.send.
		if text == "" && capture.pane.bracket == "0" {
			return false, nil
		}
		reason, err := s.chatPromptActionReason(capture, p.Agent)
		if err != nil {
			return false, chatActionError(err)
		}
		return reason == "", nil
	}
	if err := ctx.Err(); err != nil {
		return false, chatActionError(err)
	}
	return false, nil
}
