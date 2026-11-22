package helper

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"time"

	"phroura/internal/proto"
)

type chatQueueTarget struct {
	pane   chatReadyPane
	agent  proto.PaneAgent
	screen chatSteerScreen
}

func (s *serveState) checkChatQueue(ctx context.Context, p proto.ChatQueueParams, initial chatReadyPane) (chatQueueTarget, string, error) {
	var target chatQueueTarget
	pane, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, true)
	if reason != "" || err != nil {
		return target, reason, err
	}
	agent := s.chatSendAgent(ctx, pane, p.Agent, p.TranscriptPath)
	screen := pane.chatSteerScreen(p.Agent, agent.State)
	if p.Agent == proto.AgentCodex {
		switch {
		case screen.prompt || !screen.empty:
			return target, proto.ChatReadyComposer, nil
		case !screen.running:
			return target, proto.ChatReadyIdle, nil
		}
	} else if reason := chatRunningReason(agent.State); reason != "" {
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
	return chatQueueTarget{pane: pane, agent: agent, screen: screen}, "", nil
}

func (s *serveState) openClaudeChatQueue(agent proto.PaneAgent) (*os.File, int64, claudeQueue) {
	file, info, _, _ := openChatFile(agent.TranscriptPath, s.cli.env)
	if file == nil {
		return nil, 0, claudeQueue{}
	}
	size := info.Size()
	start := max(0, size-claudeQueueTail)
	return file, size, claudeQueueFromTail(readChatQueueRange(file, start, size), start)
}

func codexQueued(items []codexQueueItem, when string) bool {
	return slices.ContainsFunc(items, func(item codexQueueItem) bool { return item.when == when })
}

func (s *serveState) chatSendNow(ctx context.Context, p proto.ChatSendNowParams) (proto.ChatActionResult, error) {
	var result proto.ChatActionResult
	spec, ok := proto.LookupAgent(p.Agent)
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
	target, reason, err := s.checkChatQueue(ctx, p, initial)
	if err != nil || reason != "" {
		return proto.ChatActionResult{Reason: reason}, err
	}

	keys := []string{"Escape"}
	if p.Agent == proto.AgentClaude {
		record, _, queue := s.openClaudeChatQueue(target.agent)
		if record != nil {
			record.Close()
		}
		if len(queue.user()) == 0 {
			return proto.ChatActionResult{Reason: proto.ChatReasonEmpty}, nil
		}
		if !s.agentSteer(p.Agent, target.agent.PID).SendNow {
			return proto.ChatActionResult{Reason: proto.ChatReasonKeys}, nil
		}
		keys = []string{"C-x", "C-s"}
	} else if !codexQueued(target.screen.queue, proto.ChatRunningStep) || target.screen.turnQueueVisible {
		return proto.ChatActionResult{Reason: proto.ChatReasonEmpty}, nil
	}
	if err := s.sendChatKeyTo(ctx, target.pane.paneID, keys...); err != nil {
		return result, err
	}
	s.recordChatInput(initial.pid)
	return proto.ChatActionResult{Sent: true}, nil
}

func (s *serveState) chatWithdraw(ctx context.Context, p proto.ChatWithdrawParams) (proto.ChatWithdrawResult, error) {
	result := proto.ChatWithdrawResult{Withdrawn: []string{}}
	spec, ok := proto.LookupAgent(p.Agent)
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
	target, reason, err := s.checkChatQueue(ctx, p, initial)
	if err != nil || reason != "" {
		result.Reason = reason
		return result, err
	}

	if p.Agent == proto.AgentClaude {
		err = s.withdrawClaudeChat(ctx, p, target, &result)
	} else {
		err = s.withdrawCodexChat(ctx, p, target, &result)
	}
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

func (s *serveState) withdrawClaudeChat(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, result *proto.ChatWithdrawResult) error {
	record, size, queue := s.openClaudeChatQueue(target.agent)
	if record == nil {
		return nil
	}
	defer record.Close()
	user := queue.user()
	if len(user) == 0 {
		return nil
	}
	if !chatWithdrawFits(user) {
		return chatWithdrawTooLarge()
	}
	appended := newChatQueueAppend(record, size)
	if err := s.withdrawChatKeys(ctx, target.pane, "Up"); err != nil {
		return err
	}

	pops, wantPops := 0, 0
	readPops := func() {
		appended.read(func(op, content string) {
			if op != claudeQueuePopAll {
				if pops == 0 {
					queue.apply(op, content)
				}
				return
			}
			if pops == 0 {
				wantPops = len(queue.entries)
			}
			pops++
			if !claudeQueueHarness(content) {
				result.Withdrawn = append(result.Withdrawn, content)
			}
		})
	}
	err := s.pollChatSteer(ctx, chatTurnTimeout, func(poll context.Context) (bool, error) {
		_, reason, err := s.captureWithdrawScreen(poll, p, target.pane)
		if err != nil {
			return false, err
		}
		readPops()
		result.Reason = reason
		return reason != "" || pops > 0 && pops >= wantPops, nil
	})
	if err != nil {
		return err
	}
	readPops()
	if !chatWithdrawFits(result.Withdrawn) {
		return chatWithdrawTooLarge()
	}
	if result.Reason != "" {
		result.Left = len(result.Withdrawn) > 0
		return nil
	}
	if pops > 0 && pops < wantPops {
		// A partially observed pull cannot prove that clearing the composer
		// would preserve all the pulled text in the response.
		result.Reason, result.Left = proto.ChatReadyComposer, true
		return nil
	}
	screen, reason, err := s.captureWithdrawScreen(ctx, p, target.pane)
	if err == nil && reason == "" {
		_, reason, err = s.clearWithdrawnChat(ctx, p, target.pane, screen)
	}
	result.Reason = reason
	result.Left = reason == proto.ChatReadyComposer || reason != "" && len(result.Withdrawn) > 0
	return err
}

const (
	chatWithdrawCodexTimeout = time.Second
	maxChatWithdrawClears    = 256
	maxChatWithdrawPulls     = 32
)

func (s *serveState) withdrawCodexChat(ctx context.Context, p proto.ChatWithdrawParams, target chatQueueTarget, result *proto.ChatWithdrawResult) error {
	defer func() { slices.Reverse(result.Withdrawn) }()
	screen := target.screen
	sent := s.chatSentTexts(target.pane.pid)
	var visible []string
	for _, item := range screen.queue {
		if item.when != proto.ChatRunningTurn {
			continue
		}
		text := item.text
		if full, ok := chatFullText(text, item.truncated, sent); ok {
			text = full
		}
		visible = append(visible, text)
	}
	// Pulls start at the end of the queue.
	if !chatWithdrawFits(visible[max(0, len(visible)-maxChatWithdrawPulls):]) {
		return chatWithdrawTooLarge()
	}
	for range maxChatWithdrawPulls {
		if !codexQueued(screen.queue, proto.ChatRunningTurn) {
			return nil
		}
		if err := s.withdrawChatKeys(ctx, target.pane, "S-Left"); err != nil {
			return err
		}
		var reason string
		var pulled bool
		err := s.pollChatSteer(ctx, chatWithdrawCodexTimeout, func(poll context.Context) (bool, error) {
			var err error
			screen, reason, err = s.captureWithdrawScreen(poll, p, target.pane)
			pulled = screen.composer && !screen.empty
			return reason != "" || pulled, err
		})
		if pulled {
			text := screen.text
			// The composer shows the pulled draft. A queue preview can be
			// truncated, but a composer prefix cannot identify a sent text.
			if full, ok := chatFullText(text, false, sent); ok {
				text = full
			}
			withdrawn := append(result.Withdrawn, text)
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
		screen, reason, err = s.clearWithdrawnChat(ctx, p, target.pane, screen)
		if err != nil || reason != "" {
			result.Reason, result.Left = reason, true
			return err
		}
	}
	return nil
}

func (s *serveState) captureWithdrawScreen(ctx context.Context, p proto.ChatWithdrawParams, initial chatReadyPane) (chatSteerScreen, string, error) {
	pane, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, true)
	if err != nil || reason != "" {
		return chatSteerScreen{}, reason, err
	}
	agent := s.chatSendAgent(ctx, pane, p.Agent, p.TranscriptPath)
	screen := pane.chatSteerScreen(p.Agent, agent.State)
	if screen.prompt {
		return screen, proto.ChatReadyWaiting, nil
	}
	if chatConversationChanged(p.TranscriptPath, agent) {
		return screen, proto.ChatReasonConversation, nil
	}
	return screen, "", nil
}

func (s *serveState) clearWithdrawnChat(ctx context.Context, p proto.ChatWithdrawParams, pane chatReadyPane, screen chatSteerScreen) (chatSteerScreen, string, error) {
	for range maxChatWithdrawClears {
		if screen.empty || !screen.composer {
			break
		}
		if err := s.withdrawChatKeys(ctx, pane, "C-u", "BSpace"); err != nil {
			return screen, "", err
		}
		if err := s.waitChat(ctx, chatTurnPoll); err != nil {
			return screen, "", chatActionError(err)
		}
		var reason string
		var err error
		screen, reason, err = s.captureWithdrawScreen(ctx, p, pane)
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
