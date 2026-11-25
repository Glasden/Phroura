package helper

import (
	"context"

	"phroura/internal/proto"
)

type usageProbeFlight struct {
	done   chan struct{}
	result proto.UsageProbeResult // published by closing done
}

func (s *serveState) usageProbe(ctx context.Context, req *proto.Request, p proto.UsageProbeParams) (any, error) {
	spec, _ := proto.LookupAgent(p.Agent)
	prober, ok := lookupAdapter(p.Agent).(usageProber)
	if !spec.UsageProbe || !ok {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent usage probe is unavailable")
	}
	if ctx.Err() != nil {
		return nil, proto.ErrClosed
	}
	flight := s.startUsageProbe(prober)
	if flight == nil {
		return nil, proto.ErrClosed
	}
	reply := req.Defer()
	if !s.worker(ctx, func() {
		select {
		case <-ctx.Done():
		case <-flight.done:
			if ctx.Err() == nil {
				reply(flight.result, nil)
			}
		}
	}) {
		return nil, proto.ErrClosed
	}
	return nil, nil
}

// The probe lives with serve. Canceling one wait must leave it running for
// the other waiters, including requests arriving after that cancellation.
func (s *serveState) startUsageProbe(prober usageProber) *usageProbeFlight {
	agent := prober.Kind()
	s.usageProbeMu.Lock()
	defer s.usageProbeMu.Unlock()
	if flight := s.usageProbes[agent]; flight != nil {
		return flight
	}
	flight := &usageProbeFlight{done: make(chan struct{})}
	probeCtx := s.usageProbeCtx
	if probeCtx == nil {
		probeCtx = context.Background()
	}
	if !s.worker(probeCtx, func() {
		result := prober.ProbeUsage(probeCtx, s.cli.env)
		if !result.Valid(agent) {
			result = proto.UsageProbeResult{Reason: proto.UsageProbeFailed}
		}
		// Kept before the answer, for the read the terminal sends on it.
		if result.Usage != nil {
			s.cli.keepProbedUsage(probeCtx, *result.Usage)
		}
		s.usageProbeMu.Lock()
		defer s.usageProbeMu.Unlock()
		flight.result = result
		delete(s.usageProbes, agent)
		close(flight.done)
	}) {
		return nil
	}
	if s.usageProbes == nil {
		s.usageProbes = make(map[string]*usageProbeFlight)
	}
	s.usageProbes[agent] = flight
	return flight
}
