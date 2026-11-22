package helper

import (
	"context"

	"phroura/internal/proto"
)

// The phone stand-in (protocol §5.8, §6.30–6.32, ADR-0093): presets.set,
// tmux.lastInput and spawns.accept / stop / answer.

func (s *serveState) presetsSet(ctx context.Context, req *proto.Request, p proto.PresetsSetParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "presets.set is not implemented")
}

func (s *serveState) tmuxLastInput(ctx context.Context, req *proto.Request, p proto.TmuxLastInputParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "tmux.lastInput is not implemented")
}

func (s *serveState) spawnsAccept(ctx context.Context, req *proto.Request, p proto.SpawnsAcceptParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "spawns.accept is not implemented")
}

func (s *serveState) spawnsStop(ctx context.Context, req *proto.Request, p proto.SpawnsStopParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "spawns.stop is not implemented")
}

func (s *serveState) spawnsAnswer(ctx context.Context, req *proto.Request, p proto.SpawnsAnswerParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "spawns.answer is not implemented")
}
