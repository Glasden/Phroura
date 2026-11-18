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
	catalog, ok := chat.reader.(chatModelCatalog)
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
