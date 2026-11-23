package helper

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

type chatQueueTarget struct {
	pane     chatReadyPane
	agent    proto.PaneAgent
	screen   chatSteerScreen
	composer chatSteerComposer
}

type chatWithdrawal struct {
	proto.ChatWithdrawResult
	keysSent bool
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
	if _, readsState := composer.(screenStateReader); readsState && screen.composer && !screen.empty {
		return target, proto.ChatReadyDraft, nil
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

	if !s.agentSteer(p.Agent, target.agent.PID).SendNow {
		return proto.ChatActionResult{Reason: proto.ChatReasonKeys}, nil
	}
	keys, reason := queue.ChatSendNowKeys(s.cli.env, target)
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

	if !s.agentSteer(p.Agent, target.agent.PID).Withdraw {
		result.Reason = proto.ChatReasonKeys
		return result, nil
	}
	withdrawal := chatWithdrawal{ChatWithdrawResult: result}
	err = queue.ChatWithdraw(ctx, s, p, target, &withdrawal)
	result = withdrawal.ChatWithdrawResult
	if withdrawal.keysSent && err != nil {
		result.Reason, result.Left = proto.ChatReasonUnknown, true
		if e, ok := proto.AsError(err); ok && e.Code == proto.CodeTooLarge {
			result.Reason = proto.ChatReadyDraft
		}
		err = nil
	}
	if len(result.Withdrawn) == 0 && result.Reason == "" {
		result.Reason = proto.ChatReasonEmpty
	}
	return result, err
}

// Leave room for the JSON-RPC envelope, request ID and final reason.
const chatWithdrawPayloadLimit = proto.MaxMessageSize - (64 << 10)

func chatWithdrawFits(texts []string) bool {
	data, err := json.Marshal(texts)
	return err == nil && len(data) <= chatWithdrawPayloadLimit
}

func chatWithdrawTooLarge() error {
	return proto.Errorf(proto.CodeTooLarge, "chat withdrawal exceeds response limit")
}

// withdrawChatAll handles a single pull, with completion observed in the record.
func (s *serveState) withdrawChatAll(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, result *chatWithdrawal, key string, readPops func(add func(string)) (bool, error)) error {
	if err := s.withdrawChatKeys(ctx, target.pane, result, key); err != nil {
		return err
	}
	const quietPeriod = 300 * time.Millisecond
	payloadBytes := 2 // JSON array brackets
	var overflow bool
	var lastPop time.Time
	add := func(text string) {
		lastPop = s.chatTime()
		if overflow {
			return
		}
		encoded, _ := json.Marshal(text)
		payloadBytes += len(encoded)
		if len(result.Withdrawn) > 0 {
			payloadBytes++ // comma
		}
		if overflow = payloadBytes > chatWithdrawPayloadLimit; !overflow {
			result.Withdrawn = append(result.Withdrawn, text)
		}
	}
	var observeErr error
	err := s.pollChatSteer(ctx, chatTurnTimeout, func(poll context.Context) (bool, error) {
		enough, recordErr := readPops(add)
		if recordErr != nil || overflow {
			observeErr = recordErr
			return true, nil
		}
		_, result.Reason, observeErr = s.captureWithdrawScreen(poll, p, target)
		return observeErr != nil || result.Reason != "" || enough && s.chatTime().Sub(lastPop) >= quietPeriod, nil
	})
	enough, finalErr := readPops(add)
	if err := errors.Join(err, observeErr, finalErr); err != nil {
		return err
	}
	if overflow {
		result.Reason, result.Left = proto.ChatReadyDraft, true
		return nil
	}
	if result.Reason != "" {
		result.Left = true
		return nil
	}
	if !lastPop.IsZero() && (!enough || s.chatTime().Sub(lastPop) < quietPeriod) {
		result.Reason, result.Left = proto.ChatReadyComposer, true
		return nil
	}
	screen, reason, err := s.captureWithdrawScreen(ctx, p, target)
	if err == nil && reason == "" {
		withdrawnLen := 0
		for _, text := range result.Withdrawn {
			withdrawnLen += utf8.RuneCountInString(withoutSpace(text))
		}
		if utf8.RuneCountInString(withoutSpace(screen.text)) > withdrawnLen {
			reason = proto.ChatReadyComposer
		} else {
			_, reason, err = s.clearWithdrawnChat(ctx, p, target, result, screen)
		}
	}
	result.Reason, result.Left = reason, reason != ""
	return err
}

const maxChatWithdrawClears = 256

type chatWithdrawPull struct {
	key          string
	timeout      time.Duration
	limit        int
	hasQueued    func(chatSteerScreen) bool
	composerText func(chatSteerScreen) (string, bool)
}

// withdrawChatEach pulls from the end, clears each recognized draft, and
// returns the drafts in their original queue order.
func (s *serveState) withdrawChatEach(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, result *chatWithdrawal, pull chatWithdrawPull, visible []string) error {
	defer func() { slices.Reverse(result.Withdrawn) }()
	screen := target.screen
	if !chatWithdrawFits(visible[max(0, len(visible)-pull.limit):]) {
		return chatWithdrawTooLarge()
	}
	for range pull.limit {
		if !pull.hasQueued(screen) {
			return nil
		}
		if err := s.withdrawChatKeys(ctx, target.pane, result, pull.key); err != nil {
			return err
		}
		var reason string
		var captureErr error
		var pulled bool
		err := s.pollChatSteer(ctx, pull.timeout, func(poll context.Context) (bool, error) {
			screen, reason, captureErr = s.captureWithdrawScreen(poll, p, target)
			pulled = screen.composer && !screen.empty
			return captureErr != nil || reason != "" || pulled, nil
		})
		err = errors.Join(err, captureErr)
		if pulled {
			text, ok := pull.composerText(screen)
			withdrawn := append(result.Withdrawn, text)
			if !ok || !chatWithdrawFits(withdrawn) {
				result.Reason, result.Left = proto.ChatReadyDraft, true
				return err
			}
			result.Withdrawn = withdrawn
		}
		if err != nil || reason != "" || !pulled {
			result.Reason, result.Left = reason, reason != ""
			return err
		}
		screen, reason, err = s.clearWithdrawnChat(ctx, p, target, result, screen)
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
	if !screen.composer {
		return screen, proto.ChatReadyComposer, nil
	}
	if chatConversationChanged(p.TranscriptPath, agent) {
		return screen, proto.ChatReasonConversation, nil
	}
	return screen, "", nil
}

func (s *serveState) clearWithdrawnChat(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, result *chatWithdrawal, screen chatSteerScreen) (chatSteerScreen, string, error) {
	return s.clearWithdrawnChatOf(ctx, p, target, result, screen, "")
}

// clearWithdrawnChatOf with batch (the withdrawn texts without white space) stops
// once what is left is not the start of it: the user typed between two rounds.
func (s *serveState) clearWithdrawnChatOf(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, result *chatWithdrawal, screen chatSteerScreen, batch string) (chatSteerScreen, string, error) {
	for range maxChatWithdrawClears {
		if screen.empty || !screen.composer {
			break
		}
		if batch != "" && !strings.HasPrefix(batch, withoutSpace(screen.text)) {
			return screen, proto.ChatReadyComposer, nil
		}
		if err := s.withdrawChatKeys(ctx, target.pane, result, "C-u", "BSpace"); err != nil {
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

func (s *serveState) withdrawChatKeys(ctx context.Context, pane chatReadyPane, result *chatWithdrawal, keys ...string) error {
	if err := s.sendChatKeyTo(ctx, pane.paneID, keys...); err != nil {
		return err
	}
	result.keysSent = true
	s.recordChatInput(pane.pid)
	return nil
}
