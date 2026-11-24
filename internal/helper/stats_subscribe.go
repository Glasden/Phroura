package helper

import (
	"context"
	"errors"
	"sync"
	"time"

	"phroura/internal/proto"
)

const statsPoll = time.Second

type statsSubscription struct {
	cancel  context.CancelFunc
	ctx     context.Context
	summary bool
	wire    sync.Mutex
}

// Only the channel B handler owns the registry. Each worker owns the files,
// cursors, and last published snapshot of its subscription.
func (s *serveState) statsSubscribe(ctx context.Context, req *proto.Request, p proto.StatsSubscribeParams) (any, error) {
	count := 0
	for id, sub := range s.statsSubs {
		if sub.ctx.Err() != nil {
			delete(s.statsSubs, id)
		} else if sub.summary == p.Summary {
			count++
		}
	}
	if s.statsSubs[p.SubscriptionID] != nil {
		return nil, proto.Errorf(proto.CodeInvalidParams, "stats subscription already exists")
	}
	spec, ok := proto.LookupAgent(p.Agent)
	reader, readable := lookupAdapter(p.Agent).(chatReader)
	if !ok || !spec.Stats || !readable || statsRecordAdapters[p.Agent].describe == nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent does not support stats")
	}
	if !reader.ChatPath(p.Path) {
		return nil, statsTranscriptNotFound()
	}
	limit := proto.MaxStatsSubscriptions
	if p.Summary {
		limit = proto.MaxStatsSummaries
	}
	if count >= limit {
		return nil, proto.Errorf(proto.CodeTooLarge, "too many stats subscriptions")
	}

	// Even the validation open may wait on the filesystem. Reply once it
	// completes, then send the first reset on the same worker.
	ctx, cancel := context.WithCancel(ctx)
	sub := &statsSubscription{cancel: cancel, ctx: ctx, summary: p.Summary}
	if s.statsSubs == nil {
		s.statsSubs = make(map[string]*statsSubscription)
	}
	s.statsSubs[p.SubscriptionID] = sub
	reply := req.Defer()
	if !s.worker(ctx, func() {
		defer cancel()
		file, _, _, err := openChatFile(p.Path, s.cli.env)
		if file != nil {
			file.Close()
		}
		sub.wire.Lock()
		switch {
		case ctx.Err() != nil:
			reply(nil, proto.Errorf(proto.CodeNotReady, "stats subscription cancelled"))
		case err != nil && !errors.Is(err, errChatMissing):
			// Signal that this registry slot is reusable before the client
			// can retry after receiving the failure.
			cancel()
			reply(nil, statsTranscriptNotFound())
		default:
			reply(proto.StatsSubscribeResult{}, nil)
		}
		sub.wire.Unlock()
		if ctx.Err() == nil {
			s.statsSubscriptionLoop(ctx, req, sub, p, spec, reader)
		}
	}) {
		cancel()
		delete(s.statsSubs, p.SubscriptionID)
		return nil, proto.ErrClosed
	}
	return nil, nil
}

func (s *serveState) statsUnsubscribe(id string) (any, error) {
	sub := s.statsSubs[id]
	delete(s.statsSubs, id)
	if sub != nil && sub.ctx.Err() == nil {
		sub.cancel()
		// Serialize the reply with a notification already being written.
		// The cancelled worker skips all subsequent writes, even if a
		// transcript read is still blocked.
		sub.wire.Lock()
		sub.wire.Unlock()
		return proto.StatsUnsubscribeResult{}, nil
	}
	return nil, proto.Errorf(proto.CodeNotFound, "stats subscription does not exist")
}

func decodeStatsSubscribe(req *proto.Request, p *proto.StatsSubscribeParams) error {
	if req.Decode(p) != nil {
		return proto.Errorf(proto.CodeInvalidParams, "invalid method parameters")
	}
	if err := p.Validate(); err != nil {
		if proto.ValidStatsID(p.SubscriptionID) && proto.ValidAgentKind(p.Agent) {
			return statsTranscriptNotFound()
		}
		return err
	}
	return nil
}

func statsTranscriptNotFound() *proto.Error {
	return proto.Errorf(proto.CodeNotFound, "stats transcript does not exist")
}

func (s *serveState) statsSubscriptionLoop(ctx context.Context, req *proto.Request, sub *statsSubscription, p proto.StatsSubscribeParams, spec proto.AgentSpec, reader chatReader) {
	view := newStatsSessionView(p, spec, reader)
	var previous, previousSummary *proto.StatsChangedParams
	reset := true
	logged := false
	for ctx.Err() == nil {
		now := s.cli.env.now()
		changed, invalidated := view.poll(ctx, s.cli, now)
		reset = reset || invalidated
		if reset || changed || logged {
			next, err := view.snapshot(ctx, now)
			if err == nil && ctx.Err() == nil {
				delta, send := statsChanges(previous, next, reset)
				if p.Summary {
					delta, send = statsSummaryChanges(previousSummary, next, view.summary(next.Requests), delta.Reset)
				}
				if send {
					var events []proto.StatsChangedParams
					events, err = statsNotifications(next, delta)
					if err == nil {
						for _, event := range events {
							sub.wire.Lock()
							if ctx.Err() != nil {
								sub.wire.Unlock()
								return
							}
							err := req.Notify(proto.NotifyStatsChanged, event)
							sub.wire.Unlock()
							if err != nil {
								return
							}
						}
					}
				}
				if err == nil {
					if send || p.Summary {
						// Track the full snapshot for reset detection even when
						// a change to details alone leaves the summary unchanged.
						previous = &next
					}
					if p.Summary {
						previousSummary = &delta
					}
					reset = false
				}
			}
			if err != nil && !logged && ctx.Err() == nil {
				s.statsLog("stats subscription " + p.SubscriptionID + " could not build update")
			}
			logged = err != nil
		}

		// Wait after working/sending so delayed I/O cannot cause burst polling.
		timer := time.NewTimer(statsPoll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
