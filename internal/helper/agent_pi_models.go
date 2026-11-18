package helper

import (
	"context"

	"phroura/internal/proto"
)

// Look up the socket from the current foreground process every time. With a
// pane lock held, also verify that tmux still points to the locked pane.
func (s *serveState) piPickerCall(ctx context.Context, session string, locked *chatReadyPane, request piBridgeRequest) (piBridgeResponse, error) {
	pane, err := s.captureChatActionPane(ctx, session, false, true)
	if err != nil {
		return piBridgeResponse{}, chatActionError(err)
	}
	if locked != nil && (locked.pid != pane.pid || locked.paneID != pane.paneID) {
		return piBridgeResponse{Reason: proto.ChatReadyNoAgent}, nil
	}
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, proto.AgentPi)
	if err != nil || reason != "" {
		return piBridgeResponse{Reason: reason}, chatActionMaybeError(err)
	}
	request.Version, request.Pane = piBridgeVersion, pane.paneID
	ctx, cancel := context.WithTimeout(ctx, piSendTimeout)
	defer cancel()
	reply, ok := piBridgeCall(ctx, s.cli.env, pid, request)
	if !ok {
		return piBridgeResponse{Reason: proto.ChatReasonUnknown}, nil
	}
	// An old extension replies "unknown" to the two optional model operations.
	switch reply.Reason {
	case "", proto.ChatReasonUnknown, proto.ChatReadyRunning, proto.ChatReadyWaiting, proto.ChatReadyDraft,
		proto.ChatReasonBusy, proto.ChatReasonConversation, proto.ChatReasonChanged:
		return reply, nil
	}
	return piBridgeResponse{Reason: proto.ChatReasonUnknown}, nil
}

func (piAgent) liveChatModels(ctx context.Context, s *serveState, p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
	result := proto.ChatModelsResult{Models: []proto.ChatModelOption{}}
	if !piChatPath(p.TranscriptPath) {
		result.Reason = proto.ChatReasonConversation
		return result, nil
	}
	reply, err := s.piPickerCall(ctx, p.Session, nil, piBridgeRequest{
		Op: "models", TranscriptPath: p.TranscriptPath, CurrentOnly: p.CurrentOnly,
	})
	if err != nil || reply.Reason != "" {
		result.Reason = reply.Reason
		return result, err
	}
	if !proto.ValidChatModelBinding(reply.Binding) || !reply.Current.Valid() || reply.Current.Effort == "" || reply.Models == nil {
		result.Reason = proto.ChatReasonUnknown
		return result, nil
	}
	result.Current, result.Binding = reply.Current, reply.Binding
	seen := make(map[string]bool)
	for _, option := range reply.Models {
		if p.CurrentOnly || len(result.Models) >= proto.MaxLiveChatModels {
			break
		}
		if !seen[option.ID] && option.ValidLive() {
			seen[option.ID] = true
			result.Models = append(result.Models, option)
		}
	}
	return result, nil
}

func (piAgent) liveChatModel(ctx context.Context, s *serveState, p proto.ChatModelParams) (proto.ChatModelResult, error) {
	if !piChatPath(p.TranscriptPath) {
		return proto.ChatModelResult{Reason: proto.ChatReasonConversation}, nil
	}
	initial, lock, busy, err := s.beginChatAction(ctx, p.Session)
	if err != nil {
		return proto.ChatModelResult{}, err
	}
	if busy {
		return proto.ChatModelResult{Reason: proto.ChatReasonBusy}, nil
	}
	defer lock.Close()
	reply, err := s.piPickerCall(ctx, p.Session, &initial, piBridgeRequest{
		Op: "model", TranscriptPath: p.TranscriptPath, Binding: p.Binding, Model: p.Model, Effort: p.Effort,
	})
	if err != nil || reply.Reason != "" {
		return proto.ChatModelResult{Reason: reply.Reason}, err
	}
	if !reply.Sent || !reply.Current.Valid() || reply.Current.Effort == "" || reply.Current.ID != p.Model ||
		p.Effort != "" && reply.Current.Effort != p.Effort {
		return proto.ChatModelResult{Reason: proto.ChatReasonUnknown}, nil
	}
	return proto.ChatModelResult{Sent: true, Current: reply.Current}, nil
}
