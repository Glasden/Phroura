package helper

import (
	"context"
	"time"

	"phroura/internal/proto"
)

const (
	chatModelStatusPoll    = 100 * time.Millisecond
	chatModelStatusTimeout = 2 * time.Second
)

func (s *serveState) chatModel(ctx context.Context, p proto.ChatModelParams) (proto.ChatModelResult, error) {
	if picker, ok := lookupAdapter(p.Agent).(liveChatPicker); ok {
		return picker.liveChatModel(ctx, s, p)
	}
	var result proto.ChatModelResult
	spec, ok := proto.LookupAgent(p.Agent)
	if !ok || !spec.ChatModel {
		return result, proto.Errorf(proto.CodeUnsupported, "agent chat model is unavailable")
	}
	command, ok := proto.ChatModelCommand(spec, p)
	if !ok {
		return result, proto.Errorf(proto.CodeInvalidParams, "invalid chat model selection")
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
	target := proto.ChatSendParams{Session: p.Session, Agent: p.Agent, TranscriptPath: p.TranscriptPath}
	// No user text is prepared: fixed single-line commands bypass terminal-prefix,
	// completion and multiline-paste checks.
	pane, reason, err := s.checkChatSendDraft(ctx, target, initial, lock, "", spec)
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	// With no record, nothing but the screen tells what the switch did (ADR-0082).
	reader, readStatus := lookupAdapter(p.Agent).(paneModelReader)
	readStatus = readStatus && p.TranscriptPath == ""
	var models []proto.ChatModelOption
	var before *proto.ChatModelSelection
	if readStatus {
		models = reader.paneChatModels(ctx, s.cli.env, pane.agentPID)
		// The bundled catalog can take time to read. Recheck the same agent and
		// composer before pasting, and use that fresh screen as the baseline.
		initial.agentPID = pane.agentPID
		pane, reason, err = s.checkChatSend(ctx, target, initial, true, "")
		if err != nil || reason != "" {
			result.Reason = reason
			return result, err
		}
		before = reader.paneChatModel(pane, models)
	}
	if err := s.pasteChatTo(ctx, chatPaneTarget(initial, p.Session), command, false); err != nil {
		return result, err
	}
	result.Pasted = true
	pane, reason, err = s.enterChatSend(ctx, target, initial, "")
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	// A slash command may stay idle or open a dialog; it need not start a turn.
	result = proto.ChatModelResult{Sent: true, Command: command}
	if readStatus {
		result.Current = s.waitPaneModel(ctx, p.Session, p.Agent, reader, pane, models, before)
	}
	return result, nil
}

// waitPaneModel reads the model the screen shows after a switch was entered, every
// chatModelStatusPoll for at most chatModelStatusTimeout, until it shows one other than
// before in its model, level or speed: the last read, nil when it showed none or the
// pane's agent is another. No capture starts once the time is up.
func (s *serveState) waitPaneModel(ctx context.Context, session, agent string, reader paneModelReader, target chatReadyPane, models []proto.ChatModelOption, before *proto.ChatModelSelection) *proto.ChatModelSelection {
	ctx, cancel := context.WithTimeout(ctx, chatModelStatusTimeout)
	defer cancel()
	deadline := s.chatTime().Add(chatModelStatusTimeout)
	var last *proto.ChatModelSelection
	for s.chatTime().Before(deadline) {
		if s.waitChat(ctx, chatModelStatusPoll) != nil || !s.chatTime().Before(deadline) {
			break
		}
		pane, err := s.captureChatActionPane(ctx, session, true, true)
		if ctx.Err() != nil {
			break
		}
		last = nil
		if err != nil || pane.pid != target.pid || pane.paneID != target.paneID {
			continue
		}
		pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, agent)
		if err != nil || reason != "" || pid != target.agentPID {
			continue
		}
		last = reader.paneChatModel(pane, models)
		if last != nil && (before == nil || last.ID != before.ID || last.Effort != before.Effort || last.Speed != before.Speed) {
			break
		}
	}
	return last
}
