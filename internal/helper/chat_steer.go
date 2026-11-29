package helper

import (
	"context"
	"time"

	"phroura/internal/proto"
)

type chatSteerScreen struct {
	composer, empty, prompt, running bool
	text                             string
	queue                            []chatScreenQueueItem
	turnQueueVisible                 bool
	queueUnrecognized                bool
}

func chatRunningReason(state string) string {
	switch state {
	case proto.StateRunning:
		return ""
	case proto.StateWaiting:
		return proto.ChatReadyWaiting
	case proto.StateIdle:
		return proto.ChatReadyIdle
	}
	return proto.ChatReasonUnknown
}

// confirmChatSendComposer checks the screen after the paste. An ordinary
// redraw can briefly show the old input, so keep checking until it catches up.
func (s *serveState) confirmChatSendComposer(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, adapter chatSteerComposer, holds func(chatReadyPane, string) bool) (target chatQueueTarget, reason string, err error) {
	check := func(poll context.Context) (bool, error) {
		pane, refused, err := s.captureChatAgent(poll, p.Session, p.Agent, initial, true)
		if err != nil || refused != "" {
			reason = refused
			return true, err
		}
		agent := s.chatSendAgent(poll, pane, p.Agent, p.TranscriptPath)
		if chatConversationChanged(p.TranscriptPath, agent) {
			reason = proto.ChatReasonConversation
			return true, nil
		}
		screen := adapter.ChatSteerScreen(pane, agent.State)
		target = chatQueueTarget{pane: pane, agent: agent, screen: screen}
		return screen.prompt || screen.composer && holds(pane, screen.text), nil
	}
	if done, captureErr := check(ctx); !done && captureErr == nil {
		err = s.pollChatSteer(ctx, chatTurnTimeout, check)
	} else {
		err = captureErr
	}
	return target, reason, err
}

func (s *serveState) submitChatChord(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, running, command bool, text string, adapter chatChordSender, holds func(chatReadyPane, string) bool) (proto.ChatSendResult, error) {
	result := proto.ChatSendResult{Pasted: true}
	target, reason, err := s.confirmChatSendComposer(ctx, p, initial, adapter, holds)
	if err != nil || reason != "" {
		result.Reason = reason
		return result, err
	}
	pane, agent, screen := target.pane, target.agent, target.screen
	if screen.prompt || !screen.composer || !holds(pane, screen.text) {
		return s.rejectChatChord(ctx, p, initial, pane, screen.prompt, text, adapter)
	}
	if _, screenReadiness := adapter.(chatScreenReadiness); !screenReadiness && agent.State != proto.StateIdle && agent.State != proto.StateRunning {
		result.Reason = proto.ChatReasonUnknown
		return result, nil
	}
	// A turn could start while the input was being pasted.
	if (agent.State == proto.StateRunning || screen.running) && (p.Running == "" || len(p.Attachments) != 0) {
		result.Reason = proto.ChatReadyRunning
		return result, nil
	}

	var queued func(chatSteerScreen) bool
	when := ""
	if running {
		when = p.Running
		var close func()
		queued, close = adapter.ChatQueueConfirmation(s.cli.env, target, when, text)
		if close != nil {
			defer close()
		}
	}
	if err := s.sendChatKeyTo(ctx, pane.paneID, adapter.ChatSubmitKeys(when)...); err != nil {
		return result, err
	}
	s.recordChatInput(initial.pid)
	return s.waitChatChord(ctx, p, initial, running, command, text, adapter, queued)
}

// chatQueueConfirmGrace is how long a running send keeps looking for its
// queue entry after the input box has cleared.
const chatQueueConfirmGrace = 500 * time.Millisecond

// command: a run command (§6.20) is sent once the input box clears, without
// waiting for a turn it may never start.
func (s *serveState) waitChatChord(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, running, command bool, text string, adapter chatChordSender, confirmsQueue func(chatSteerScreen) bool) (proto.ChatSendResult, error) {
	var accepted, queued bool
	var acceptedAt time.Time
	var reason string
	err := s.pollChatSteer(ctx, chatTurnTimeout, func(poll context.Context) (bool, error) {
		pane, refused, err := s.captureChatAgent(poll, p.Session, p.Agent, initial, true)
		if err != nil || refused != "" {
			if accepted {
				// The TUI took it; only the queue confirmation is cut short.
				return true, nil
			}
			reason = refused
			return true, err
		}
		agent := s.chatSendAgent(poll, pane, p.Agent, "")
		screen := adapter.ChatSteerScreen(pane, agent.State)
		if screen.prompt {
			if !accepted {
				reason = proto.ChatReadyWaiting
			}
			return true, nil
		}
		if running && !queued && confirmsQueue != nil {
			queued = confirmsQueue(screen)
		}
		if !accepted && screen.empty {
			accepted, acceptedAt = true, s.chatTime()
		}
		if !accepted {
			return false, nil
		}
		if !running {
			return command || adapter.ChatChordStarted(screen, agent.State), nil
		}
		// Claude writes its record in batches, so the enqueue can land a
		// little after the input box clears (§6.20 step 7).
		return queued || confirmsQueue == nil || s.chatTime().Sub(acceptedAt) >= chatQueueConfirmGrace, nil
	})
	if reason != "" || err != nil {
		return proto.ChatSendResult{Reason: reason, Pasted: true}, err
	}
	if !accepted {
		return proto.ChatSendResult{Reason: proto.ChatReasonKeys, Pasted: true}, nil
	}
	spec, _ := proto.LookupAgent(p.Agent)
	if spec.ChatQueueScreen && text != "" {
		s.recordChatSent(initial.pid, text)
	}
	return proto.ChatSendResult{Sent: true, Queued: queued}, nil
}

func (s *serveState) pollChatSteer(ctx context.Context, timeout time.Duration, check func(context.Context) (bool, error)) error {
	deadline := s.chatTime().Add(timeout)
	poll, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for remaining := deadline.Sub(s.chatTime()); remaining > 0; remaining = deadline.Sub(s.chatTime()) {
		if err := s.waitChat(poll, min(chatTurnPoll, remaining)); err != nil {
			if ctx.Err() == nil && poll.Err() != nil {
				return nil
			}
			return chatActionError(err)
		}
		done, err := check(poll)
		if ctx.Err() != nil {
			return chatActionError(ctx.Err())
		}
		if poll.Err() != nil {
			return nil
		}
		if done || err != nil {
			return err
		}
	}
	return nil
}

// rejectChatChord only clears an identified prompt's own field, never the
// main composer. The safe cleanup keys here are specific to those fields.
func (s *serveState) rejectChatChord(ctx context.Context, p proto.ChatSendParams, initial, pane chatReadyPane, prompt bool, text string, adapter chatSteerComposer) (proto.ChatSendResult, error) {
	result := proto.ChatSendResult{Reason: proto.ChatReadyComposer, Pasted: true}
	if !prompt {
		return result, nil
	}
	result.Reason = proto.ChatReadyWaiting
	if pane.rows == nil || text == "" {
		return result, nil
	}
	key := adapter.ChatPromptCleanupKey(pane, text)
	if key == "" || key == "C-u" && s.agentSteer(p.Agent, pane.agentPID).PromptClearRebound {
		return result, nil
	}
	if err := s.sendChatKeyTo(ctx, pane.paneID, key); err != nil {
		return result, err
	}
	if err := s.waitChat(ctx, chatPasteWait); err != nil {
		return result, chatActionError(err)
	}
	after, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, true)
	if err != nil || reason != "" || after.rows == nil {
		return result, err
	}
	result.Pasted = adapter.ChatPromptPasteRemains(after)
	return result, nil
}
