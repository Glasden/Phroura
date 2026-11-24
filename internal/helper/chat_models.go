package helper

import (
	"context"

	"phroura/internal/proto"
)

func (s *serveState) chatModels(ctx context.Context, p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
	if p.Agent != "" {
		if picker, ok := lookupAdapter(p.Agent).(liveChatPicker); ok {
			return picker.liveChatModels(ctx, s, p)
		}
		if reader, ok := lookupAdapter(p.Agent).(paneModelReader); ok && p.SubscriptionID == "" {
			return s.chatModelsFromPane(ctx, p, reader)
		}
		return proto.ChatModelsResult{}, proto.Errorf(proto.CodeUnsupported, "agent live model catalog is unavailable")
	}
	result := proto.ChatModelsResult{Models: []proto.ChatModelOption{}}
	s.pruneChats()
	chat := s.chats[p.SubscriptionID]
	if chat == nil {
		return result, chatNotFound()
	}
	select {
	case <-chat.closed:
		return result, chatNotFound()
	default:
	}
	_, reader := chat.record()
	catalog, ok := reader.(chatModelCatalog)
	if !ok {
		return result, proto.Errorf(proto.CodeUnsupported, "agent model catalog is unavailable")
	}
	pane, err := s.captureChatReadyPane(ctx, p.Session, false)
	if err != nil {
		return result, err
	}
	env, kind := s.cli.env, catalog.Kind()
	pid, reason, err := chatReadyForeground(env.ProcRoot, pane, kind)
	if err != nil || reason != "" {
		return result, err
	}
	spec, _ := proto.LookupAgent(kind)
	if models := catalog.ChatModelOptions(ctx, env, pid, spec.TranscriptRoot(chat.path)); len(models) > 0 {
		result.Models = models
	}
	return result, nil
}

// chatModelsFromPane reads the catalog and the current model of the agent in p's pane,
// which no record tells yet (ADR-0082). Another agent in the foreground gets none.
func (s *serveState) chatModelsFromPane(ctx context.Context, p proto.ChatModelsParams, reader paneModelReader) (proto.ChatModelsResult, error) {
	result := proto.ChatModelsResult{Models: []proto.ChatModelOption{}}
	pane, err := s.captureChatReadyPane(ctx, p.Session, true)
	if err != nil {
		return result, err
	}
	env := s.cli.env
	pid, reason, err := chatReadyForeground(env.ProcRoot, pane, p.Agent)
	if err != nil || reason != "" {
		return result, err
	}
	models := reader.paneChatModels(ctx, env, pid)
	result.Current = reader.paneChatModel(pane, models)
	if !p.CurrentOnly && len(models) > 0 {
		result.Models = models
	}
	return result, nil
}
