package helper

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"phroura/internal/proto"
)

const (
	maxPendingSpawnRelays  = 32
	maxSpawnRelayOrigins   = 1024 // past this, offers no longer waited on are forgotten
	spawnRelayReplyTimeout = 6    // phone calls without a wait have 5 seconds to answer
	spawnRelayWaitTTL      = 60 * time.Second
)

// spawnRelays belongs to one desktop serve. Keep the origins after the wait
// ends so a desktop decision can still claim the request and duplicates are
// rejected. Only pending requests hold a connection.
type spawnRelays struct {
	mu      sync.Mutex
	started bool // the first offer starts the cleanup worker
	origins map[string]proto.Origin
	pending map[string]*spawnRelay
}

type spawnRelay struct {
	session *session
	token   string
	waiting bool
	expires *time.Timer
}

func (r *spawnRelays) close() {
	r.mu.Lock()
	pending := r.pending
	r.pending = nil
	for _, relay := range pending {
		if relay.expires != nil {
			relay.expires.Stop()
		}
	}
	r.mu.Unlock()
	for _, relay := range pending {
		relay.session.close()
	}
}

func (r *spawnRelays) expireWithoutWait(id string, relay *spawnRelay) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pending[id] != relay || relay.waiting {
		return
	}
	relay.expires = time.AfterFunc(spawnRelayWaitTTL, func() {
		r.mu.Lock()
		if r.pending[id] != relay || relay.waiting {
			r.mu.Unlock()
			return
		}
		delete(r.pending, id)
		r.mu.Unlock()
		relay.session.close()
	})
}

func (r *spawnRelays) takeForWait(id string) (*spawnRelay, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	relay := r.pending[id]
	if relay == nil {
		return nil, proto.Errorf(proto.CodeNotFound, "no pending spawn offer")
	}
	if relay.waiting {
		return nil, proto.Errorf(proto.CodeBusy, "spawn offer already has a waiter")
	}
	relay.waiting = true
	if relay.expires != nil {
		relay.expires.Stop()
	}
	return relay, nil
}

func (s *serveState) connectSpawnRelay(ctx context.Context, origin proto.Origin) (*session, string, error) {
	socket, err := defaultSocketPath(s.cli.env, phoneSocketName)
	if err != nil {
		return nil, "", err
	}
	token, err := readToken(phoneClientTokenPath(socket))
	if err != nil {
		return nil, "", err
	}
	origin.Via = proto.ViaOffer
	peer, err := connectChannelA(ctx, socket, token, origin, true, nil)
	return peer, token, err
}

func noSpawnOffer(reason string) proto.SpawnsOfferResult {
	return proto.SpawnsOfferResult{Outcome: proto.SpawnOutcomeNone, Reason: reason}
}

func (s *serveState) spawnRelayOutcome(raw json.RawMessage, err error, token string) proto.SpawnsOfferResult {
	rpcErr, ok := proto.AsError(err)
	if err != nil && !ok {
		return noSpawnOffer(proto.SpawnOfferReasonLost)
	}
	outcome := proto.SpawnOfferOutcome(raw, rpcErr)
	if outcome.Reason != "" || outcome.Result != nil {
		desktopToken := outputToken(s.cli.env)
		outcome.Reason = redactCommandOutput(outcome.Reason, token, desktopToken)
		if outcome.Result != nil {
			data, _ := json.Marshal(outcome.Result)
			data = []byte(redactCommandOutput(string(data), token, desktopToken))
			var result proto.AgentSpawnResult
			if json.Unmarshal(data, &result) != nil {
				return noSpawnOffer(proto.ReasonOf(proto.CodeInternalError))
			}
			outcome.Result = &result
		}
	}
	return outcome
}

func (s *serveState) spawnsOffer(ctx context.Context, req *proto.Request, p proto.SpawnsOfferParams) (any, error) {
	relays := s.cli.spawnRelays
	relays.mu.Lock()
	_, duplicate := relays.origins[p.RequestID]
	full := len(relays.pending) >= maxPendingSpawnRelays
	relays.mu.Unlock()
	if duplicate {
		return nil, proto.Errorf(proto.CodeInvalidParams, "request already offered")
	}
	if full {
		return noSpawnOffer(proto.ReasonOf(proto.CodeBusy)), nil
	}
	peer, token, err := s.connectSpawnRelay(ctx, p.Origin)
	if err != nil {
		return noSpawnOffer(proto.SpawnOfferReasonAbsent), nil
	}
	retained := false
	defer func() {
		if !retained {
			peer.close()
		}
	}()
	raw, err := peer.callContext(ctx, proto.MethodAgentSpawnOffer, proto.AgentSpawnOfferParams{
		RequestID: p.RequestID, Parent: p.Parent, Params: p.Params, Quiet: p.Quiet,
	}, spawnRelayReplyTimeout)
	outcome := s.spawnRelayOutcome(raw, err, token)
	if outcome.Outcome == proto.SpawnOutcomePending {
		var pending proto.PendingResult
		if json.Unmarshal(raw, &pending) != nil || pending.RequestID != p.RequestID {
			outcome = noSpawnOffer(proto.ReasonOf(proto.CodeInternalError))
		}
	}

	relays.mu.Lock()
	start := !relays.started
	relays.started = true
	relays.mu.Unlock()
	if start && !s.worker(ctx, func() {
		<-ctx.Done()
		relays.close()
	}) {
		return nil, proto.ErrClosed
	}
	relays.mu.Lock()
	defer relays.mu.Unlock()
	if ctx.Err() != nil {
		return nil, proto.ErrClosed
	}
	if relays.origins == nil {
		relays.origins = make(map[string]proto.Origin)
		relays.pending = make(map[string]*spawnRelay)
	}
	if len(relays.origins) >= maxSpawnRelayOrigins {
		// A desktop decision on a forgotten offer fails closed (not_found).
		for id := range relays.origins {
			if relays.pending[id] == nil {
				delete(relays.origins, id)
			}
		}
	}
	relays.origins[p.RequestID] = p.Origin
	if outcome.Outcome == proto.SpawnOutcomePending {
		relay := &spawnRelay{session: peer, token: token}
		relays.pending[p.RequestID] = relay
		retained = true
		req.AfterReply(func() { relays.expireWithoutWait(p.RequestID, relay) })
	}
	return outcome, nil
}

func (s *serveState) spawnsWait(ctx context.Context, req *proto.Request, p proto.SpawnsWaitParams) (any, error) {
	relays := s.cli.spawnRelays
	relay, err := relays.takeForWait(p.RequestID)
	if err != nil {
		return nil, err
	}

	reply := req.Defer()
	if !s.worker(ctx, func() {
		result := s.waitSpawnRelay(ctx, relay, p.RequestID)
		relay.session.close()
		relays.mu.Lock()
		delete(relays.pending, p.RequestID)
		relays.mu.Unlock()
		reply(result, nil)
	}) {
		return nil, proto.ErrClosed
	}
	return nil, nil
}

func (s *serveState) waitSpawnRelay(ctx context.Context, relay *spawnRelay, id string) proto.SpawnsOfferResult {
	timeout := proto.MaxWait
	params := proto.RequestWaitParams{RequestID: id, Timeout: &timeout}
	for {
		raw, err := relay.session.callContext(ctx, proto.MethodRequestWait, params, timeout+pingTimeout)
		outcome := s.spawnRelayOutcome(raw, err, relay.token)
		if outcome.Outcome != proto.SpawnOutcomePending {
			return outcome
		}
		var pending proto.PendingResult
		if json.Unmarshal(raw, &pending) != nil || pending.RequestID != id {
			return noSpawnOffer(proto.ReasonOf(proto.CodeInternalError))
		}
	}
}

func (s *serveState) spawnsDecide(ctx context.Context, req *proto.Request, p proto.SpawnsDecideParams) (any, error) {
	relays := s.cli.spawnRelays
	relays.mu.Lock()
	origin, ok := relays.origins[p.RequestID]
	relays.mu.Unlock()
	if !ok {
		return nil, proto.Errorf(proto.CodeNotFound, "spawn offer not found")
	}
	claimed, existing, err := s.cli.claimSpawn(p.RequestID, spawnClaimDesktop, p.Allow)
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "cannot claim spawn offer")
	}
	result := proto.SpawnsDecideResult{Claimed: claimed}
	if claimed {
		if peer, _, err := s.connectSpawnRelay(ctx, origin); err == nil {
			defer peer.close()
			_, _ = peer.callContext(ctx, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: p.RequestID}, spawnRelayReplyTimeout)
		}
	} else if existing != nil {
		result.By, result.Allow = existing.By, &existing.Allow
	}
	return result, nil
}
