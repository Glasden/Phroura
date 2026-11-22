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

func (s *serveState) submitChatChord(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, running bool, text, lastInput string, images int, adapter chatChordSender) (proto.ChatSendResult, error) {
	result := proto.ChatSendResult{Pasted: true}
	pane, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, true)
	if err != nil || reason != "" {
		result.Reason = reason
		return result, err
	}
	agent := s.chatSendAgent(ctx, pane, p.Agent, p.TranscriptPath)
	if chatConversationChanged(p.TranscriptPath, agent) {
		result.Reason = proto.ChatReasonConversation
		return result, nil
	}
	screen := adapter.ChatSteerScreen(pane, agent.State)
	holds := chatComposerHolds(adapter, screen.text, lastInput)
	if chips, ok := adapter.(chatImageChips); ok && text == "" && images > 0 {
		count, recognized := chips.ChatImageChips(pane.rows, pane.cols, pane.cursorY)
		holds = holds || recognized && count >= images
	}
	if screen.prompt || !screen.composer || !holds {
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
		target := chatQueueTarget{pane: pane, agent: agent, screen: screen}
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
	return s.waitChatChord(ctx, p, initial, running, text, adapter, queued)
}

func (s *serveState) waitChatChord(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, running bool, text string, adapter chatChordSender, confirmsQueue func(chatSteerScreen) bool) (proto.ChatSendResult, error) {
	var accepted, queued bool
	var reason string
	err := s.pollChatSteer(ctx, chatTurnTimeout, func(poll context.Context) (bool, error) {
		pane, refused, err := s.captureChatAgent(poll, p.Session, p.Agent, initial, true)
		if err != nil || refused != "" {
			reason = refused
			return true, err
		}
		agent := s.chatSendAgent(poll, pane, p.Agent, "")
		screen := adapter.ChatSteerScreen(pane, agent.State)
		if screen.prompt {
			reason = proto.ChatReadyWaiting
			return true, nil
		}
		if running && !queued && confirmsQueue != nil {
			queued = confirmsQueue(screen)
		}
		accepted = accepted || screen.empty
		return accepted && (running || adapter.ChatChordStarted(screen, agent.State)), nil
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
	if key == "" {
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
