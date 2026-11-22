package app

import (
	"context"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/proto"
)

func (s connectionSpawner) SpawnsOffer(ctx context.Context, p proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
	serve := s.c.serveClient()
	if serve == nil || s.c.ctx.Err() != nil {
		return proto.SpawnsOfferResult{}, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	if s.app.o.desktopInput != nil {
		p.Quiet = time.Since(time.Unix(0, s.app.o.desktopInput.Load())) < time.Minute
	}
	ctx, cancel := s.spawnCallContext(ctx, chanb.CallTimeout)
	defer cancel()
	return serve.SpawnsOffer(ctx, p)
}

func (s connectionSpawner) SpawnsWait(ctx context.Context, p proto.SpawnsWaitParams) (proto.SpawnsOfferResult, error) {
	if err := s.c.ctx.Err(); err != nil {
		return proto.SpawnsOfferResult{}, err
	}
	serve := s.c.serveClient()
	if serve == nil {
		return proto.SpawnsOfferResult{}, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	ctx, cancel := s.spawnCallContext(ctx, 10*time.Minute+chanb.CallTimeout)
	defer cancel()
	return serve.SpawnsWait(ctx, p)
}

func (s connectionSpawner) SpawnsDecide(ctx context.Context, p proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error) {
	if err := s.c.ctx.Err(); err != nil {
		return proto.SpawnsDecideResult{}, err
	}
	serve := s.c.serveClient()
	if serve == nil {
		return proto.SpawnsDecideResult{}, proto.Errorf(proto.CodeNotReady, "channel B is not ready")
	}
	ctx, cancel := s.spawnCallContext(ctx, chanb.CallTimeout)
	defer cancel()
	return serve.SpawnsDecide(ctx, p)
}

func (s connectionSpawner) spawnCallContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	stop := context.AfterFunc(s.c.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}
