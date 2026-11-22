package helper

import (
	"context"

	"phroura/internal/proto"
)

// The desktop's side of the phone stand-in: spawns.offer, spawns.wait and
// spawns.decide (protocol §6.32, ADR-0093).

func (s *serveState) spawnsOffer(ctx context.Context, req *proto.Request, p proto.SpawnsOfferParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "spawns.offer is not implemented")
}

func (s *serveState) spawnsWait(ctx context.Context, req *proto.Request, p proto.SpawnsWaitParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "spawns.wait is not implemented")
}

func (s *serveState) spawnsDecide(ctx context.Context, req *proto.Request, p proto.SpawnsDecideParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "spawns.decide is not implemented")
}
