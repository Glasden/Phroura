package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	chatPasteWait     = 50 * time.Millisecond
	chatImagePoll     = 150 * time.Millisecond
	chatImageTimeout  = 20 * time.Second
	chatClearWait     = 200 * time.Millisecond
	chatClearInterval = 3 * time.Second
	// Keys of one prompt action: 0, 10 and 50 ms all arrived in order (S24 A3).
	chatKeyInterval = 50 * time.Millisecond
	// After Enter Claude still says idle for a few hundred ms (S24 C1); the lock is held
	// until it does not, polling at this interval, for at most the timeout.
	chatTurnPoll    = 50 * time.Millisecond
	chatTurnTimeout = 2 * time.Second
)

func (s *serveState) chatTime() time.Time {
	if s.chatNow != nil {
		return s.chatNow()
	}
	return time.Now()
}
func (s *serveState) waitChat(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.chatDelay != nil {
		return s.chatDelay(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func chatActionError(err error) error {
	if e, ok := proto.AsError(err); ok && e.Code == proto.CodeUnsupported {
		return e
	}
	return proto.Errorf(proto.CodeInternalError, "chat action failed")
}

// The first read is deliberately small: a busy pane must not trigger state scans.
// bracket_paste_flag is read with pane identity, including an empty old-tmux value.
func (s *serveState) beginChatAction(ctx context.Context, session string) (chatReadyPane, *chatPaneLock, bool, error) {
	var zero chatReadyPane
	exists, err := s.tmux.exists(ctx, session)
	if err != nil {
		return zero, nil, false, chatActionError(err)
	}
	if !exists {
		return zero, nil, false, proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	out, err := s.tmux.runEscapedInLimit(ctx, "", 1024, "display-message", "-p", "-t", tmuxArg("="+session+":"), "#{pane_id} #{pane_pid} #{bracket_paste_flag}")
	if err != nil {
		return zero, nil, false, chatActionError(err)
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\n"), " ")
	if len(fields) != 3 || !strings.HasPrefix(fields[0], "%") {
		return zero, nil, false, chatActionError(nil)
	}
	_, validID := chatReadyDecimal(strings.TrimPrefix(fields[0], "%"))
	pid, validPID := chatReadyDecimal(fields[1])
	if !validID || !validPID || pid <= 0 || fields[2] != "" && fields[2] != "0" && fields[2] != "1" {
		return zero, nil, false, chatActionError(nil)
	}
	pane := chatReadyPane{pid: pid, paneID: fields[0], bracket: fields[2]}
	lock, busy, err := s.lockChatPane(pid)
	return pane, lock, busy, err
}

// checkChatSend shares chat.ready's foreground/process and adapter checks, adding
// the server-only self-state/conversation rules. Subsequent checks skip both draft
// and empty-composer detection: the current call has already pasted into it.
func (s *serveState) checkChatSend(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, first bool, text string) (chatReadyPane, string, error) {
	pane, err := s.captureChatActionPane(ctx, p.Session, true, true)
	if err != nil {
		return pane, "", chatActionError(err)
	}
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, p.Agent)
	if reason != "" || err != nil {
		return pane, reason, chatActionMaybeError(err)
	}
	if pane.pid != initial.pid || pane.paneID != initial.paneID || initial.agentPID != 0 && pid != initial.agentPID {
		return pane, proto.ChatReadyNoAgent, nil
	}
	pane.agentPID = pid
	agent := &proto.PaneAgent{Kind: p.Agent, PID: pid}
	readAgentSelfState(s.cli.env, &s.selfStates, agent, pane.plainScreen())
	switch agent.State {
	case proto.StateWaiting:
		return pane, proto.ChatReadyWaiting, nil
	case proto.StateRunning:
		return pane, proto.ChatReadyRunning, nil
	}
	if p.TranscriptPath != "" && agent.TranscriptPath != "" && p.TranscriptPath != agent.TranscriptPath {
		return pane, proto.ChatReasonConversation, nil
	}
	adapter := lookupAdapter(p.Agent)
	composer, hasComposer := adapter.(chatComposer)
	if agent.State == "" && !hasComposer {
		return pane, proto.ChatReasonUnknown, nil
	}
	// Without the screen, shell mode cannot be ruled out: fail closed.
	if shell, ok := adapter.(chatShellComposer); ok && (pane.rows == nil || shell.ChatShellComposer(pane.rows, pane.cols)) {
		return pane, proto.ChatReadyComposer, nil
	}
	if first && hasComposer && (!pane.cursorVisible || !composer.EmptyChatComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY)) {
		return pane, proto.ChatReadyComposer, nil
	}
	if first {
		if draft, ok := adapter.(chatDraft); ok && draft.ChatDraft(pane.rows, pane.cols, pane.cursorY) {
			return pane, proto.ChatReadyDraft, nil
		}
	}
	if strings.Contains(text, "\n") && pane.bracket == "0" {
		return pane, proto.ChatReasonPaste, nil
	}
	return pane, "", nil
}
func chatActionMaybeError(err error) error {
	if err == nil {
		return nil
	}
	return chatActionError(err)
}

func (s *serveState) chatSend(ctx context.Context, p proto.ChatSendParams) (proto.ChatSendResult, error) {
	var result proto.ChatSendResult
	spec, ok := proto.LookupAgent(p.Agent)
	if !ok || !spec.ChatSend || len(p.Attachments) > 0 && !spec.ChatAttachments {
		return result, proto.Errorf(proto.CodeUnsupported, "agent chat send is unavailable")
	}
	text, reason := proto.PrepareChatText(p.Text, spec)
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	if spec.ChatAPI {
		if p.AgentSessionID == "" {
			return s.openCodeFirst(ctx, p.Session, p.AgentPID, text)
		}
		sent, reason, err := s.openCodeAction(ctx, p.Session, p.AgentSessionID, text, false)
		return proto.ChatSendResult{Sent: sent, Reason: reason}, err
	}
	if len(p.Attachments) > 0 && text == "" && spec.ChatAttachmentsNeedText {
		return result, proto.Errorf(proto.CodeInvalidParams, "chat send needs text with attachments")
	}
	inputs := make([]string, 0, len(p.Attachments)+1)
	for _, attachment := range p.Attachments {
		input, ok := proto.ChatAttachmentInput(attachment)
		if !ok {
			return result, proto.Errorf(proto.CodeInvalidParams, "invalid chat attachment")
		}
		file, err := openRegularFile(attachment)
		if err != nil {
			return result, proto.Errorf(proto.CodeInvalidParams, "invalid chat attachment")
		}
		file.Close()
		inputs = append(inputs, input)
	}
	if text != "" {
		inputs = append(inputs, text)
	}
	if len(inputs) == 0 {
		return result, proto.Errorf(proto.CodeInvalidParams, "chat send needs text or attachments")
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
	if sender, ok := lookupAdapter(p.Agent).(chatDirectSender); ok {
		pane, err := s.captureChatActionPane(ctx, p.Session, false, true)
		if err != nil {
			return result, chatActionError(err)
		}
		if pane.pid != initial.pid || pane.paneID != initial.paneID {
			return proto.ChatSendResult{Reason: proto.ChatReadyNoAgent}, nil
		}
		pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, p.Agent)
		if err != nil || reason != "" {
			return proto.ChatSendResult{Reason: reason}, chatActionMaybeError(err)
		}
		result := sender.ChatDirectSend(ctx, s.cli.env, pid, pane.paneID, p.TranscriptPath, text)
		if result.Sent {
			s.recordChatInput(initial.pid)
		}
		return result, nil
	}
	_, reason, err = s.checkChatSendDraft(ctx, p, initial, lock, text, spec)
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	images := 0
	for i, input := range inputs {
		if i > 0 {
			_, reason, err = s.checkChatSend(ctx, p, initial, false, text)
			if err != nil {
				return result, err
			}
			if reason != "" {
				result.Reason = reason
				return result, nil
			}
		}
		if err := s.pasteChat(ctx, p.Session, input, false); err != nil {
			return result, err
		}
		result.Pasted = true
		image := i < len(p.Attachments) && spec.ChatImageWait && spec.ChatImagePath(p.Attachments[i])
		if !image {
			if err := s.waitChat(ctx, chatPasteWait); err != nil {
				return result, chatActionError(err)
			}
			continue
		}
		images++
		deadline := s.chatTime().Add(chatImageTimeout)
		for {
			remaining := deadline.Sub(s.chatTime())
			if remaining <= 0 {
				result.Reason = proto.ChatReadyImages
				return result, nil
			}
			if err := s.waitChat(ctx, min(chatImagePoll, remaining)); err != nil {
				return result, chatActionError(err)
			}
			pane, reason, err := s.checkChatSend(ctx, p, initial, false, text)
			if err != nil {
				return result, err
			}
			if reason != "" {
				result.Reason = reason
				return result, nil
			}
			chips, ok := lookupAdapter(p.Agent).(chatImageChips)
			if ok {
				if count, recognized := chips.ChatImageChips(pane.rows, pane.cols, pane.cursorY); recognized && count >= images {
					break
				}
			}
			if !s.chatTime().Before(deadline) {
				result.Reason = proto.ChatReadyImages
				return result, nil
			}
		}
	}
	last, reason, err := s.enterChatSend(ctx, p, initial, text)
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	s.recordChatInput(initial.pid)
	s.waitChatTurn(ctx, p.Agent, last.agentPID, last.paneID)
	return proto.ChatSendResult{Sent: true}, nil
}

// checkChatSendDraft applies the initial send/model checks and clears a draft
// at most once, using the same persisted interval across both methods and serves.
func (s *serveState) checkChatSendDraft(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, lock *chatPaneLock, text string, spec proto.AgentSpec) (chatReadyPane, string, error) {
	pane, reason, err := s.checkChatSend(ctx, p, initial, true, text)
	if err == nil && reason == proto.ChatReadyDraft && spec.ChatClear != "" && s.chatTime().Sub(lock.lastClear()) > chatClearInterval {
		// Persist before pressing: an interrupted/failed command must never allow a
		// second serve to send a rapid second Ctrl+C after a possibly delivered first.
		if err := lock.recordClear(s.chatTime()); err != nil {
			return pane, "", chatActionError(err)
		}
		key := spec.ChatClear
		if key == "\x03" {
			key = "C-c"
		}
		if err := s.sendChatKey(ctx, p.Session, key); err != nil {
			return pane, "", err
		}
		// And again once pressed: the press may come well after the first record,
		// and the next serve counts its 3 seconds from here.
		if err := lock.recordClear(s.chatTime()); err != nil {
			return pane, "", chatActionError(err)
		}
		if err := s.waitChat(ctx, chatClearWait); err != nil {
			return pane, "", chatActionError(err)
		}
		return s.checkChatSend(ctx, p, initial, true, text)
	}
	return pane, reason, err
}

// enterChatSend rechecks the foreground and self-state after pasting, then presses
// Enter. Only ordinary chat.send waits for the following turn to start.
func (s *serveState) enterChatSend(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, text string) (chatReadyPane, string, error) {
	last, reason, err := s.checkChatSend(ctx, p, initial, false, text)
	if err != nil || reason != "" {
		return last, reason, err
	}
	return last, "", s.sendChatKey(ctx, p.Session, "Enter")
}

// waitChatTurn holds the caller's lock until the agent's own state leaves idle,
// so that a second send right after this one sees running instead of going in
// behind it (S24 C1). An agent without a readable state is not waited for; a
// turn that never shows (a command that ends at once) costs the timeout.
func (s *serveState) waitChatTurn(ctx context.Context, kind string, pid int, paneID string) {
	ctx, cancel := context.WithTimeout(ctx, chatTurnTimeout)
	defer cancel()
	deadline := s.chatTime().Add(chatTurnTimeout)
	for {
		agent := &proto.PaneAgent{Kind: kind, PID: pid}
		var screen *agentScreen
		if _, ok := lookupAdapter(kind).(screenStateReader); ok {
			screen = s.tmux.captureAgentScreen(ctx, paneID)
		}
		readAgentSelfState(s.cli.env, &s.selfStates, agent, screen)
		if agent.State != proto.StateIdle || !s.chatTime().Before(deadline) {
			return
		}
		if s.waitChat(ctx, chatTurnPoll) != nil {
			return
		}
	}
}

func (s *serveState) pasteChat(ctx context.Context, session, text string, preserveLF bool) error {
	return s.pasteChatTo(ctx, "="+session+":", text, preserveLF)
}

func (s *serveState) pasteChatTo(ctx context.Context, target, text string, preserveLF bool) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return chatActionError(err)
	}
	buffer := "phroura-chat-" + hex.EncodeToString(nonce[:])
	// Always attempt bounded cleanup, including after caller cancellation. Only a
	// buffer is removed; no input is sent using this independent cleanup context.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		_, _ = s.tmux.run(cleanup, "delete-buffer", "-b", buffer)
	}()
	if err := ctx.Err(); err != nil {
		return chatActionError(err)
	}
	if _, err := s.tmux.runInput(ctx, text, "load-buffer", "-b", buffer, "-"); err != nil {
		return chatActionError(err)
	}
	if err := ctx.Err(); err != nil {
		return chatActionError(err)
	}
	args := []string{"paste-buffer", "-p"}
	if preserveLF {
		args = append(args, "-r")
	}
	args = append(args, "-d", "-b", buffer, "-t", target)
	if _, err := s.tmux.run(ctx, args...); err != nil {
		return chatActionError(err)
	}
	return nil
}

func (s *serveState) sendChatKey(ctx context.Context, session, key string) error {
	return s.sendChatKeyTo(ctx, "="+session+":", key)
}

func (s *serveState) sendChatKeyTo(ctx context.Context, target, key string) error {
	if err := ctx.Err(); err != nil {
		return chatActionError(err)
	}
	if _, err := s.tmux.run(ctx, "send-keys", "-t", target, key); err != nil {
		return chatActionError(err)
	}
	return nil
}

func (s *serveState) chatInterrupt(ctx context.Context, p proto.ChatInterruptParams) (proto.ChatActionResult, error) {
	var zero proto.ChatActionResult
	spec, ok := proto.LookupAgent(p.Agent)
	if !ok || !spec.ChatInterrupt {
		return zero, proto.Errorf(proto.CodeUnsupported, "agent chat interrupt is unavailable")
	}
	if spec.ChatAPI {
		sent, reason, err := s.openCodeAction(ctx, p.Session, p.AgentSessionID, "", true)
		return proto.ChatActionResult{Sent: sent, Reason: reason}, err
	}
	initial, lock, busy, err := s.beginChatAction(ctx, p.Session)
	if err != nil {
		return zero, err
	}
	if busy {
		return proto.ChatActionResult{Reason: proto.ChatReasonBusy}, nil
	}
	defer lock.Close()
	_, screenState := lookupAdapter(p.Agent).(screenStateReader)
	pane, err := s.captureChatActionPane(ctx, p.Session, screenState, true)
	if err != nil {
		return zero, chatActionError(err)
	}
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, p.Agent)
	if err != nil {
		return zero, chatActionError(err)
	}
	if reason != "" {
		return proto.ChatActionResult{Reason: reason}, nil
	}
	if pane.pid != initial.pid || pane.paneID != initial.paneID {
		return proto.ChatActionResult{Reason: proto.ChatReadyNoAgent}, nil
	}
	agent := &proto.PaneAgent{Kind: p.Agent, PID: pid}
	readAgentSelfState(s.cli.env, &s.selfStates, agent, pane.plainScreen())
	switch agent.State {
	case proto.StateWaiting:
		reason = proto.ChatReadyWaiting
	case proto.StateIdle:
		reason = proto.ChatReadyIdle
	case proto.StateRunning:
	default:
		reason = proto.ChatReasonUnknown
	}
	if reason != "" {
		return proto.ChatActionResult{Reason: reason}, nil
	}
	if err := s.sendChatKeyTo(ctx, pane.paneID, "Escape"); err != nil {
		return zero, err
	}
	return proto.ChatActionResult{Sent: true}, nil
}

func (s *serveState) chatKeys(ctx context.Context, p proto.ChatKeysParams) (proto.ChatActionResult, error) {
	var zero proto.ChatActionResult
	spec, ok := proto.LookupAgent(p.Agent)
	if !ok || !spec.ChatKeys {
		return zero, proto.Errorf(proto.CodeUnsupported, "agent chat keys are unavailable")
	}
	initial, lock, busy, err := s.beginChatAction(ctx, p.Session)
	if err != nil {
		return zero, err
	}
	if busy {
		return proto.ChatActionResult{Reason: proto.ChatReasonBusy}, nil
	}
	defer lock.Close()
	capture, err := s.captureChatPrompt(ctx, p.Session, p.Agent, true)
	if err != nil {
		return zero, chatActionError(err)
	}
	reason, err := s.chatPromptActionReason(capture, p.Agent)
	if err != nil {
		return zero, chatActionError(err)
	}
	if reason != "" {
		return proto.ChatActionResult{Reason: reason}, nil
	}
	if !capture.matchesPane(initial) || capture.result.Screen == nil || capture.result.Screen.Token != p.Token {
		return proto.ChatActionResult{Reason: proto.ChatReasonChanged}, nil
	}
	if checker, ok := lookupAdapter(p.Agent).(promptKeyChecker); ok {
		if !checker.AllowPromptKeys(capture.promptLines, capture.result.Cols, p.Keys) {
			return zero, proto.Errorf(proto.CodeInvalidParams, "prompt keys are not allowed")
		}
	}
	if err := s.sendChatKeys(ctx, capture.pane.paneID, p.Keys); err != nil {
		return zero, err
	}
	s.recordChatInput(initial.pid)
	return proto.ChatActionResult{Sent: true}, nil
}

func (capture chatPromptCapture) matchesPane(pane chatReadyPane) bool {
	return capture.pane.pid == pane.pid && capture.pane.paneID == pane.paneID
}

func (s *serveState) chatPromptActionReason(capture chatPromptCapture, kind string) (string, error) {
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, capture.pane, kind)
	if err != nil || reason != "" {
		return reason, err
	}
	agent := capture.result.Agent
	if agent == nil || agent.PID != pid {
		return proto.ChatReasonUnknown, nil
	}
	switch agent.State {
	case proto.StateIdle:
		return proto.ChatReadyIdle, nil
	case proto.StateRunning:
		return proto.ChatReadyRunning, nil
	case proto.StateWaiting:
		return "", nil
	default:
		return proto.ChatReasonUnknown, nil
	}
}

func (s *serveState) sendChatKeys(ctx context.Context, target string, keys []string) error {
	for i, key := range keys {
		if i > 0 {
			if err := s.waitChat(ctx, chatKeyInterval); err != nil {
				return chatActionError(err)
			}
		}
		if err := s.sendChatKeyTo(ctx, target, key); err != nil {
			return err
		}
	}
	return nil
}
