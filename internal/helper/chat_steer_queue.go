package helper

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"phroura/internal/proto"
)

type chatQueueTarget struct {
	pane     chatReadyPane
	agent    proto.PaneAgent
	screen   chatSteerScreen
	composer chatSteerComposer
}

func (s *serveState) checkChatQueue(ctx context.Context, p proto.ChatQueueParams, initial chatReadyPane, composer chatSteerComposer) (chatQueueTarget, string, error) {
	var target chatQueueTarget
	pane, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, true)
	if reason != "" || err != nil {
		return target, reason, err
	}
	agent := s.chatSendAgent(ctx, pane, p.Agent, p.TranscriptPath)
	screen := composer.ChatSteerScreen(pane, agent.State)
	if readiness, ok := composer.(chatScreenReadiness); ok {
		reason = readiness.ChatScreenReady(screen, true)
	} else {
		reason = chatRunningReason(agent.State)
	}
	if reason != "" {
		return target, reason, nil
	}
	if chatConversationChanged(p.TranscriptPath, agent) {
		return target, proto.ChatReasonConversation, nil
	}
	if screen.prompt {
		return target, proto.ChatReadyWaiting, nil
	}
	if !screen.composer {
		return target, proto.ChatReadyComposer, nil
	}
	if !screen.empty {
		return target, proto.ChatReadyDraft, nil
	}
	return chatQueueTarget{pane: pane, agent: agent, screen: screen, composer: composer}, "", nil
}

func (s *serveState) chatSendNow(ctx context.Context, p proto.ChatSendNowParams) (proto.ChatActionResult, error) {
	var result proto.ChatActionResult
	spec, _ := proto.LookupAgent(p.Agent)
	adapter := lookupAdapter(p.Agent)
	queue, ok := adapter.(chatQueueImmediateSender)
	if !ok || !spec.ChatSendNow {
		return result, proto.Errorf(proto.CodeUnsupported, "agent chat send now is unavailable")
	}
	initial, lock, busy, err := s.beginChatAction(ctx, p.Session)
	if err != nil {
		return result, err
	}
	if busy {
		return proto.ChatActionResult{Reason: proto.ChatReasonBusy}, nil
	}
	defer lock.Close()
	target, reason, err := s.checkChatQueue(ctx, p, initial, queue)
	if err != nil || reason != "" {
		return proto.ChatActionResult{Reason: reason}, err
	}

	keys, reason := queue.ChatSendNowKeys(s.cli.env, target, func() agentSteerState {
		return s.agentSteer(p.Agent, target.agent.PID)
	})
	if reason != "" {
		return proto.ChatActionResult{Reason: reason}, nil
	}
	if err := s.sendChatKeyTo(ctx, target.pane.paneID, keys...); err != nil {
		return result, err
	}
	s.recordChatInput(initial.pid)
	return proto.ChatActionResult{Sent: true}, nil
}

func (s *serveState) chatWithdraw(ctx context.Context, p proto.ChatWithdrawParams) (proto.ChatWithdrawResult, error) {
	result := proto.ChatWithdrawResult{Withdrawn: []string{}}
	spec, _ := proto.LookupAgent(p.Agent)
	adapter := lookupAdapter(p.Agent)
	queue, ok := adapter.(chatQueueWithdrawer)
	if !ok || !spec.ChatWithdraw {
		return result, proto.Errorf(proto.CodeUnsupported, "agent chat withdraw is unavailable")
	}
	initial, lock, busy, err := s.beginChatAction(ctx, p.Session)
	if err != nil {
		return result, err
	}
	if busy {
		result.Reason = proto.ChatReasonBusy
		return result, nil
	}
	defer lock.Close()
	target, reason, err := s.checkChatQueue(ctx, p, initial, queue)
	if err != nil || reason != "" {
		result.Reason = reason
		return result, err
	}

	err = queue.ChatWithdraw(ctx, s, p, target, &result)
	if len(result.Withdrawn) == 0 && result.Reason == "" {
		result.Reason = proto.ChatReasonEmpty
	}
	return result, err
}

// Leave room for the JSON-RPC envelope and any final reason. Once a draft has
// been cleared, the client must be able to receive the text it replaced.
func chatWithdrawFits(texts []string) bool {
	const envelopeBytes = 128
	data, err := json.Marshal(texts)
	return err == nil && len(data) <= proto.MaxMessageSize-envelopeBytes
}

func chatWithdrawTooLarge() error {
	return proto.Errorf(proto.CodeTooLarge, "chat withdrawal exceeds response limit")
}

// withdrawChatAll handles a single pull, with completion observed in the record.
func (s *serveState) withdrawChatAll(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, result *proto.ChatWithdrawResult, key string, readPops func(add func(string)) (complete, partial bool)) error {
	if err := s.withdrawChatKeys(ctx, target.pane, key); err != nil {
		return err
	}
	add := func(text string) { result.Withdrawn = append(result.Withdrawn, text) }
	err := s.pollChatSteer(ctx, chatTurnTimeout, func(poll context.Context) (bool, error) {
		_, reason, err := s.captureWithdrawScreen(poll, p, target)
		if err != nil {
			return false, err
		}
		complete, _ := readPops(add)
		result.Reason = reason
		return reason != "" || complete, nil
	})
	if err != nil {
		return err
	}
	_, partial := readPops(add)
	if !chatWithdrawFits(result.Withdrawn) {
		return chatWithdrawTooLarge()
	}
	if result.Reason != "" {
		result.Left = len(result.Withdrawn) > 0
		return nil
	}
	if partial {
		// A partially observed pull cannot prove that clearing the composer
		// would preserve all the pulled text in the response.
		result.Reason, result.Left = proto.ChatReadyComposer, true
		return nil
	}
	screen, reason, err := s.captureWithdrawScreen(ctx, p, target)
	if err == nil && reason == "" {
		_, reason, err = s.clearWithdrawnChat(ctx, p, target, screen)
	}
	result.Reason = reason
	result.Left = reason == proto.ChatReadyComposer || reason != "" && len(result.Withdrawn) > 0
	return err
}

const maxChatWithdrawClears = 256

type chatWithdrawPull struct {
	key          string
	timeout      time.Duration
	limit        int
	hasQueued    func(chatSteerScreen) bool
	composerText func(chatSteerScreen) string
}

// withdrawChatEach pulls from the end, clears each recognized draft, and
// returns the drafts in their original queue order.
func (s *serveState) withdrawChatEach(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, result *proto.ChatWithdrawResult, pull chatWithdrawPull, visible []string) error {
	defer func() { slices.Reverse(result.Withdrawn) }()
	screen := target.screen
	if !chatWithdrawFits(visible[max(0, len(visible)-pull.limit):]) {
		return chatWithdrawTooLarge()
	}
	for range pull.limit {
		if !pull.hasQueued(screen) {
			return nil
		}
		if err := s.withdrawChatKeys(ctx, target.pane, pull.key); err != nil {
			return err
		}
		var reason string
		var pulled bool
		err := s.pollChatSteer(ctx, pull.timeout, func(poll context.Context) (bool, error) {
			var err error
			screen, reason, err = s.captureWithdrawScreen(poll, p, target)
			pulled = screen.composer && !screen.empty
			return reason != "" || pulled, err
		})
		if pulled {
			withdrawn := append(result.Withdrawn, pull.composerText(screen))
			if !chatWithdrawFits(withdrawn) {
				// The full draft was larger than the screen's queue preview.
				// Keep it in the TUI and return the drafts already cleared.
				result.Reason, result.Left = proto.ChatReadyDraft, true
				return err
			}
			result.Withdrawn = withdrawn
		}
		if err != nil || reason != "" || !pulled {
			result.Reason, result.Left = reason, pulled && reason != ""
			return err
		}
		screen, reason, err = s.clearWithdrawnChat(ctx, p, target, screen)
		if err != nil || reason != "" {
			result.Reason, result.Left = reason, true
			return err
		}
	}
	return nil
}

func (s *serveState) captureWithdrawScreen(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget) (chatSteerScreen, string, error) {
	pane, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, target.pane, true)
	if err != nil || reason != "" {
		return chatSteerScreen{}, reason, err
	}
	agent := s.chatSendAgent(ctx, pane, p.Agent, p.TranscriptPath)
	screen := target.composer.ChatSteerScreen(pane, agent.State)
	if screen.prompt {
		return screen, proto.ChatReadyWaiting, nil
	}
	if chatConversationChanged(p.TranscriptPath, agent) {
		return screen, proto.ChatReasonConversation, nil
	}
	return screen, "", nil
}

func (s *serveState) clearWithdrawnChat(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, screen chatSteerScreen) (chatSteerScreen, string, error) {
	for range maxChatWithdrawClears {
		if screen.empty || !screen.composer {
			break
		}
		if err := s.withdrawChatKeys(ctx, target.pane, "C-u", "BSpace"); err != nil {
			return screen, "", err
		}
		if err := s.waitChat(ctx, chatTurnPoll); err != nil {
			return screen, "", chatActionError(err)
		}
		var reason string
		var err error
		screen, reason, err = s.captureWithdrawScreen(ctx, p, target)
		if err != nil || reason != "" {
			return screen, reason, err
		}
	}
	if !screen.empty {
		return screen, proto.ChatReadyComposer, nil
	}
	return screen, "", nil
}

func (s *serveState) withdrawChatKeys(ctx context.Context, pane chatReadyPane, keys ...string) error {
	if err := s.sendChatKeyTo(ctx, pane.paneID, keys...); err != nil {
		return err
	}
	s.recordChatInput(pane.pid)
	return nil
}
