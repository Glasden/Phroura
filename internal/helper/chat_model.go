package helper

import (
	"context"

	"phroura/internal/proto"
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
	reason, err := s.checkChatSendDraft(ctx, target, initial, lock, "", spec)
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	if err := s.pasteChat(ctx, p.Session, command); err != nil {
		return result, err
	}
	result.Pasted = true
	_, reason, err = s.enterChatSend(ctx, target, initial, "")
	if err != nil {
		return result, err
	}
	if reason != "" {
		result.Reason = reason
		return result, nil
	}
	// A slash command may stay idle or open a dialog; it need not start a turn.
	return proto.ChatModelResult{Sent: true, Command: command}, nil
}
