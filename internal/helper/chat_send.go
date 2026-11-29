package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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

// captureChatAgent rechecks the session's current pane and foreground, while
// callers continue to address input to the locked pane ID.
func (s *serveState) captureChatAgent(ctx context.Context, session, kind string, initial chatReadyPane, screen bool) (chatReadyPane, string, error) {
	pane, err := s.captureChatActionPane(ctx, session, screen, true)
	if err != nil {
		return pane, "", chatActionError(err)
	}
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, kind)
	if reason != "" || err != nil {
		return pane, reason, chatActionMaybeError(err)
	}
	if pane.pid != initial.pid || pane.paneID != initial.paneID || initial.agentPID != 0 && pid != initial.agentPID {
		return pane, proto.ChatReadyNoAgent, nil
	}
	pane.agentPID = pid
	return pane, "", nil
}

func (s *serveState) chatSendAgent(ctx context.Context, pane chatReadyPane, kind, transcript string) proto.PaneAgent {
	agent := proto.PaneAgent{Kind: kind, PID: pane.agentPID}
	adapter := lookupAdapter(kind)
	var screen *agentScreen
	if _, ok := adapter.(screenStateReader); ok {
		screen = pane.plainScreen()
	}
	readChatAgentSelfState(s.cli.env, &s.selfStates, &agent, screen)
	if _, ok := adapter.(chatScreenReadiness); ok && transcript != "" {
		// Hooks can be late. The live composer and running row decide readiness.
		readAgentHookState(readHookStates(ctx, s.cli.env), &agent)
		agent.State = ""
	}
	return agent
}

// chatConversationChanged tells whether the agent's record is no longer the one the
// caller wants.
func chatConversationChanged(want string, agent proto.PaneAgent) bool {
	return want != "" && agent.TranscriptPath != "" && !chatSameRecordFile(want, agent.TranscriptPath)
}

// chatSameRecordFile tells whether two paths name one record: the same path, or the
// same file reached another way. A hook names the record as the agent spells it, under
// a home reached through a link, say, and the agent's own state from /proc resolves
// the links. A copy of the conversation elsewhere, as a resumed one, is another file.
func chatSameRecordFile(a, b string) bool {
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// chatComposerParker is a screen-state TUI that can hide the cursor on its input
// box after a paste (agy's GIF notice): the box is still there, its state unknown.
type chatComposerParker interface {
	ChatComposerParked(pane chatReadyPane) bool
}

type chatSendCheck struct {
	pane    chatReadyPane
	running bool
}

// checkChatSend is also used to check the legacy model-switch sequence.
func (s *serveState) checkChatSend(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, first bool, text string) (chatReadyPane, string, error) {
	check, reason, err := s.checkChatSendPane(ctx, p, initial, first, text, nil)
	return check.pane, reason, err
}

// keys is set only for chat.send to a steering-capable agent. Subsequent checks
// keep its selected submit sequence and skip the draft check after pasting.
func (s *serveState) checkChatSendPane(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, first bool, text string, keys *agentSteerState) (chatSendCheck, string, error) {
	pane, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, true)
	check := chatSendCheck{pane: pane}
	if reason != "" || err != nil {
		return check, reason, err
	}
	agent := s.chatSendAgent(ctx, pane, p.Agent, p.TranscriptPath)
	if agent.State == proto.StateWaiting {
		return check, proto.ChatReadyWaiting, nil
	}
	adapter := lookupAdapter(p.Agent)
	readiness, screenReadiness := adapter.(chatScreenReadiness)
	_, screenState := adapter.(screenStateReader)
	check.running = agent.State == proto.StateRunning
	if screenReadiness {
		screen := readiness.ChatSteerScreen(pane, agent.State)
		if first && (screen.prompt || !screen.empty) || keys != nil && screen.prompt {
			return check, proto.ChatReadyComposer, nil
		}
		check.running = screen.running
	}
	if check.running && (keys == nil || p.Running == "" || len(p.Attachments) != 0) {
		return check, proto.ChatReadyRunning, nil
	}
	if keys != nil && first {
		*keys = s.agentSteer(p.Agent, pane.agentPID)
	}
	chord := keys != nil && keys.Steer == proto.SteerReady
	if check.running && !chord {
		reason := proto.ChatReasonKeys
		if keys.Steer == proto.SteerRestart {
			reason = proto.ChatReasonRestart
		}
		return check, reason, nil
	}
	// The screen is the only state such a TUI has: one not recognized, before the
	// paste or after it (a dialog or /help opened meanwhile), gets no Enter.
	if screenState && agent.State == "" {
		if parked, ok := adapter.(chatComposerParker); first || !ok || !parked.ChatComposerParked(pane) {
			return check, proto.ChatReadyComposer, nil
		}
	}
	if chatConversationChanged(p.TranscriptPath, agent) {
		return check, proto.ChatReasonConversation, nil
	}
	composer, hasComposer := adapter.(chatComposer)
	if agent.State == "" && !hasComposer {
		return check, proto.ChatReasonUnknown, nil
	}
	// Without the screen, shell mode cannot be ruled out: fail closed.
	if shell, ok := adapter.(chatShellComposer); ok && (pane.rows == nil || shell.ChatShellComposer(pane.rows, pane.cols)) {
		return check, proto.ChatReadyComposer, nil
	}
	steerComposer, hasSteerComposer := adapter.(chatSteerComposer)
	checkSteerComposer := hasSteerComposer && chord && !screenReadiness
	if checkSteerComposer {
		screen := steerComposer.ChatSteerScreen(pane, agent.State)
		if screen.prompt {
			return check, proto.ChatReadyWaiting, nil
		}
		if first && !screen.composer {
			return check, proto.ChatReadyComposer, nil
		}
		if first && !screen.empty {
			return check, proto.ChatReadyDraft, nil
		}
	}
	if first && hasComposer && !screenReadiness && !checkSteerComposer && (!pane.cursorVisible || !composer.EmptyChatComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY)) {
		return check, proto.ChatReadyComposer, nil
	}
	// A screen-state TUI may show pending attachments outside its composer.
	if first && (!checkSteerComposer || screenState) {
		if draft, ok := adapter.(chatDraft); ok && draft.ChatDraft(pane.rows, pane.cols, pane.cursorY) {
			return check, proto.ChatReadyDraft, nil
		}
	}
	if chord && p.Running != "" && pane.bracket != "1" || strings.Contains(text, "\n") && pane.bracket == "0" {
		return check, proto.ChatReasonPaste, nil
	}
	return check, "", nil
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
	if !ok || !spec.ChatSend || len(p.Attachments) > 0 && !spec.ChatAttachments || p.Running != "" && !spec.ChatSteer {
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
	// Commands and skills (§6.20, ADR-0131): what the list refuses goes before
	// the pane is touched; running is checked again once the pane says.
	commands := chatSendCommands{}
	if chatCommandText(spec, text) {
		// What no list can let through is refused without reading the pane.
		if spec.ChatCommandRefused(text) {
			result.Reason = proto.ChatReasonCommand
			return result, nil
		}
		commands = s.chatSendCommandList(ctx, p)
		var verdict proto.ChatCommandVerdict
		text, verdict = spec.CheckChatCommand(text, commands.list, commands.listed, p.Running, false)
		if verdict.Reason != "" {
			result.Reason = verdict.Reason
			return result, nil
		}
		commands.checked, commands.run = true, verdict.Kind == proto.ChatCommandRun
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
	adapter := lookupAdapter(p.Agent)
	if sender, ok := adapter.(chatDirectSender); ok {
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
	var keys *agentSteerState
	chordSender, canSteer := adapter.(chatChordSender)
	if spec.ChatSteer && canSteer {
		keys = new(agentSteerState)
	}
	check, reason, err := s.checkChatSendDraftPane(ctx, p, initial, lock, text, spec, keys)
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	initial.agentPID = check.pane.agentPID
	if commands.checked && check.running {
		if _, verdict := spec.CheckChatCommand(text, commands.list, commands.listed, p.Running, true); verdict.Reason != "" {
			result.Reason = verdict.Reason
			return result, nil
		}
	}
	chord := keys != nil && keys.Steer == proto.SteerReady
	target := chatPaneTarget(initial, p.Session)
	images := 0
	lastFile := ""
	for i, input := range inputs {
		if i > 0 {
			_, reason, err = s.checkChatSendPane(ctx, p, initial, false, text, keys)
			if err != nil {
				return result, err
			}
			if reason != "" {
				result.Reason = reason
				return result, nil
			}
		}
		if err := s.pasteChatTo(ctx, target, input, false); err != nil {
			return result, err
		}
		result.Pasted = true
		image := i < len(p.Attachments) && spec.ChatImageWait && spec.ChatImagePath(p.Attachments[i])
		if !image {
			if i < len(p.Attachments) {
				lastFile = input
			}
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
			current, reason, err := s.checkChatSendPane(ctx, p, initial, false, text, keys)
			pane := current.pane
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
	mixedFiles := text == "" && images > 0 && lastFile != ""
	files, confirmsFiles := adapter.(chatAttachmentComposer)
	holds := func(pane chatReadyPane, composer string) bool {
		if mixedFiles {
			return confirmsFiles && files.ChatLastFileVisible(composer, lastFile)
		}
		if chips, ok := adapter.(chatImageChips); ok && text == "" && images > 0 && images == len(p.Attachments) {
			count, recognized := chips.ChatImageChips(pane.rows, pane.cols, pane.cursorY)
			return recognized && count >= images
		}
		return chatComposerHolds(chordSender, composer, inputs[len(inputs)-1])
	}
	if chord {
		return s.submitChatChord(ctx, p, initial, check.running, commands.run, text, chordSender, holds)
	}
	if mixedFiles && confirmsFiles {
		current, refused, err := s.confirmChatSendComposer(ctx, p, initial, files, holds)
		if err != nil || refused != "" {
			result.Reason = refused
			return result, err
		}
		if current.screen.prompt {
			result.Reason = proto.ChatReadyWaiting
			return result, nil
		}
		if !current.screen.composer || !holds(current.pane, current.screen.text) {
			result.Reason = proto.ChatReadyComposer
			return result, nil
		}
	}
	last, reason, err := s.enterChatSendPane(ctx, p, initial, text, keys)
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	s.recordChatInput(initial.pid)
	if !commands.run {
		// Many commands start no turn (§6.20 step 7).
		s.waitChatTurn(ctx, p.Agent, last.agentPID, last.paneID)
	}
	return proto.ChatSendResult{Sent: true}, nil
}

// checkChatSendDraft applies the initial send/model checks and clears a draft
// at most once, using the same persisted interval across both methods and serves.
func (s *serveState) checkChatSendDraft(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, lock *chatPaneLock, text string, spec proto.AgentSpec) (chatReadyPane, string, error) {
	check, reason, err := s.checkChatSendDraftPane(ctx, p, initial, lock, text, spec, nil)
	return check.pane, reason, err
}

func (s *serveState) checkChatSendDraftPane(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, lock *chatPaneLock, text string, spec proto.AgentSpec, keys *agentSteerState) (chatSendCheck, string, error) {
	check, reason, err := s.checkChatSendPane(ctx, p, initial, true, text, keys)
	if err == nil && reason == proto.ChatReadyDraft && !check.running && spec.ChatClear != "" && s.chatTime().Sub(lock.lastClear()) > chatClearInterval {
		initial.agentPID = check.pane.agentPID
		// Persist before pressing: an interrupted/failed command must never allow a
		// second serve to send a rapid second Ctrl+C after a possibly delivered first.
		if err := lock.recordClear(s.chatTime()); err != nil {
			return check, "", chatActionError(err)
		}
		key := spec.ChatClear
		if key == "\x03" {
			key = "C-c"
		}
		target := "=" + p.Session + ":"
		if keys != nil && keys.Steer == proto.SteerReady {
			target = initial.paneID
		}
		if err := s.sendChatKeyTo(ctx, target, key); err != nil {
			return check, "", err
		}
		// And again once pressed: the press may come well after the first record,
		// and the next serve counts its 3 seconds from here.
		if err := lock.recordClear(s.chatTime()); err != nil {
			return check, "", chatActionError(err)
		}
		if err := s.waitChat(ctx, chatClearWait); err != nil {
			return check, "", chatActionError(err)
		}
		return s.checkChatSendPane(ctx, p, initial, true, text, keys)
	}
	return check, reason, err
}

// enterChatSend rechecks the foreground and self-state after pasting, then presses
// Enter. Only ordinary chat.send waits for the following turn to start.
func (s *serveState) enterChatSend(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, text string) (chatReadyPane, string, error) {
	return s.enterChatSendPane(ctx, p, initial, text, nil)
}

func (s *serveState) enterChatSendPane(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, text string, keys *agentSteerState) (chatReadyPane, string, error) {
	p.Running = ""
	last, reason, err := s.checkChatSendPane(ctx, p, initial, false, text, keys)
	if err != nil || reason != "" {
		return last.pane, reason, err
	}
	return last.pane, "", s.sendChatKeyTo(ctx, chatPaneTarget(last.pane, p.Session), "Enter")
}

// chatPaneTarget is the pane every check compared: keys go to it, not to whichever
// pane is active by the time they are sent.
func chatPaneTarget(pane chatReadyPane, session string) string {
	if pane.paneID != "" {
		return pane.paneID
	}
	return "=" + session + ":"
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
		readChatAgentSelfState(s.cli.env, &s.selfStates, agent, screen)
		if agent.State != proto.StateIdle || !s.chatTime().Before(deadline) {
			return
		}
		if s.waitChat(ctx, chatTurnPoll) != nil {
			return
		}
	}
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

func (s *serveState) sendChatKeyTo(ctx context.Context, target string, keys ...string) error {
	if err := ctx.Err(); err != nil {
		return chatActionError(err)
	}
	if _, err := s.tmux.run(ctx, append([]string{"send-keys", "-t", target}, keys...)...); err != nil {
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
	adapter := lookupAdapter(p.Agent)
	_, screenState := adapter.(screenStateReader)
	readiness, screenReadiness := adapter.(chatScreenReadiness)
	pane, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, screenState || screenReadiness)
	if err != nil || reason != "" {
		return proto.ChatActionResult{Reason: reason}, err
	}
	if screenReadiness {
		reason = readiness.ChatScreenReady(readiness.ChatSteerScreen(pane, ""), true)
	} else {
		agent := s.chatSendAgent(ctx, pane, p.Agent, "")
		reason = chatRunningReason(agent.State)
	}
	if reason != "" {
		return proto.ChatActionResult{Reason: reason}, nil
	}
	if checker, ok := adapter.(chatInterruptKeyChecker); ok && !checker.ChatInterruptKeyAllowed(s.agentSteer(p.Agent, pane.agentPID)) {
		return proto.ChatActionResult{Reason: proto.ChatReasonKeys}, nil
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

// chatSendCommands is what chat.send's command check had: the pane's list,
// whether it could be had, and what the first check said of the text.
type chatSendCommands struct {
	list    []proto.ChatCommand
	listed  bool
	checked bool
	// run: a run command does not wait for the agent to leave idle.
	run bool
}

// chatCommandText says whether §6.20's command check needs the pane's list
// for text: it starts with /, or has the skill prefix at its start or after
// a space with a name character after it ($HOME does, $5 and a$b do not).
func chatCommandText(spec proto.AgentSpec, text string) bool {
	c := spec.ChatCommands
	if c == nil {
		return false
	}
	if strings.HasPrefix(strings.TrimLeftFunc(text, unicode.IsSpace), "/") {
		return true
	}
	if c.SkillPrefix == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(text[i:], c.SkillPrefix)
		if j < 0 {
			return false
		}
		at := i + j
		i = at + len(c.SkillPrefix)
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		if at != 0 && !unicode.IsSpace(before) || i == len(text) {
			continue
		}
		if r := text[i]; r == '_' || r == ':' || r == '-' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' {
			return true
		}
	}
}

// chatSendCommandList is the pane's list for the check, fetched once when
// there is none yet; without it only the built-in table counts (§6.20).
func (s *serveState) chatSendCommandList(ctx context.Context, p proto.ChatSendParams) chatSendCommands {
	pid, reason, err := s.chatPaneAgentPID(ctx, p.Session, p.Agent)
	if err != nil || reason != "" {
		return chatSendCommands{}
	}
	result, listed := s.chatCommandList(ctx, p.Agent, pid, true)
	return chatSendCommands{list: result.Commands, listed: listed}
}
