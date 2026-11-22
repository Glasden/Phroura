package chana

import (
	"context"
	"encoding/json"
	"errors"

	"phroura/internal/proto"
	"phroura/internal/spawnrules"
)

// SpawnPhone is the desktop's channel B relay (§6.32). All calls run on
// workers outside request and policy locks. Context cancellation ends the
// desktop connection and its local request state.
type SpawnPhone interface {
	SpawnsOffer(context.Context, proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error)
	SpawnsWait(context.Context, proto.SpawnsWaitParams) (proto.SpawnsOfferResult, error)
	SpawnsDecide(context.Context, proto.SpawnsDecideParams) (proto.SpawnsDecideResult, error)
}

// All fields are guarded by requestsMu. Until the offer replies, retain
// local decisions so a click or cancellation cannot race a new phone card.
type spawnPhoneRequest struct {
	offer         proto.SpawnsOfferParams
	ready         bool
	waitDone      bool
	intent        *Resolution
	sessionClosed bool
}

func (a *Channel) spawnOffer(origin proto.Origin, parent spawnrules.SpawnParent, params proto.AgentSpawnParams) *proto.SpawnsOfferParams {
	if a.opts.SpawnPhone == nil || origin.Via != proto.ViaCLI && origin.Via != proto.ViaHook || parent.ID == "" || parent.Created == "" {
		return nil
	}
	params.Wait = 0
	return &proto.SpawnsOfferParams{
		Origin: origin, Parent: &proto.SpawnParentRef{ID: parent.ID, Created: parent.Created}, Params: params,
	}
}

func (a *Channel) relaySpawn(r *pendingRequest, req *proto.Request) {
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	if r.phone == nil || r.finished || a.requestCtx.Err() != nil {
		return
	}
	a.requestWG.Add(1)
	go func() {
		defer a.requestWG.Done()
		a.offerAndWait(r, req)
	}()
}

func (a *Channel) offerAndWait(r *pendingRequest, req *proto.Request) {
	a.requestsMu.Lock()
	if r.finished || a.requestCtx.Err() != nil {
		a.requestsMu.Unlock()
		return
	}
	phone := r.phone
	if phone.intent != nil {
		// The card ended before anything was sent to serve.
		a.unlockRequests(a.useLocalSpawnDecisionLocked(r))
		return
	}
	a.requestsMu.Unlock()

	outcome, err := a.sendSpawnOffer(phone.offer)
	a.requestsMu.Lock()
	if r.finished || a.requestCtx.Err() != nil {
		a.requestsMu.Unlock()
		return
	}
	wait := err == nil && outcome.Outcome == proto.SpawnOutcomePending
	var run func()
	switch {
	case err == nil && a.finishPhoneOutcomeLocked(r, outcome):
	case err == nil && outcome.Outcome == proto.SpawnOutcomeNone &&
		(outcome.Reason == proto.SpawnOfferReasonAbsent || outcome.Reason == proto.ReasonOf(proto.CodeBusy)),
		offerWasRejected(err):
		run = a.useLocalSpawnDecisionLocked(r)
	default:
		// The phone may already have claimed the batch when we receive an
		// inconclusive reply or lose the connection to serve.
		phone.ready, phone.waitDone = true, !wait
		if phone.intent != nil {
			a.claimSpawnLocked(r)
		}
	}
	a.unlockRequests(run)
	if !wait {
		return
	}
	id := phone.offer.RequestID
	_ = req.Notify(proto.NotifyRequestOffered, proto.RequestOfferedParams{RequestID: id})
	outcome, err = a.opts.SpawnPhone.SpawnsWait(a.requestCtx, proto.SpawnsWaitParams{RequestID: id})
	a.requestsMu.Lock()
	defer a.requestsMu.Unlock()
	if r.finished || r.running || a.requestCtx.Err() != nil || errors.Is(err, context.Canceled) {
		return
	}
	phone.waitDone = true
	if err == nil && a.finishPhoneOutcomeLocked(r, outcome) {
		return
	}
	if r.resolution.Reason == string(EndPhoneHandled) {
		a.finishPhoneLocked(r, EndPhoneHandled, nil)
	}
}

var errSpawnOfferNotSent = errors.New("spawn offer not sent")

func (a *Channel) sendSpawnOffer(p proto.SpawnsOfferParams) (proto.SpawnsOfferResult, error) {
	wire, err := json.Marshal(p)
	if err != nil || a.containsToken(string(wire)) {
		return proto.SpawnsOfferResult{}, errSpawnOfferNotSent
	}
	return a.opts.SpawnPhone.SpawnsOffer(a.requestCtx, p)
}

func offerWasRejected(err error) bool {
	if errors.Is(err, errSpawnOfferNotSent) || errors.Is(err, proto.ErrTooLarge) {
		return true
	}
	if e, ok := proto.AsError(err); ok {
		// Invalid params can mean a duplicate offer. A too-large response
		// can arrive after the phone has already processed the offer.
		switch e.Code {
		case proto.CodeUnsupported, proto.CodeMethodNotFound, proto.CodeNotReady:
			return true
		}
	}
	return false
}

func (a *Channel) queueSpawnDecisionLocked(r *pendingRequest, intent Resolution) bool {
	phone := r.phone
	if phone.intent != nil || a.requestCtx.Err() != nil {
		return false
	}
	phone.intent = &intent
	if phone.ready {
		a.claimSpawnLocked(r)
	}
	return true
}

func (a *Channel) claimSpawnLocked(r *pendingRequest) {
	phone := r.phone
	d := phone.intent.Decision
	p := proto.SpawnsDecideParams{RequestID: phone.offer.RequestID, Allow: d == Allow || d == AllowAlways}
	a.requestWG.Add(1)
	go func() {
		defer a.requestWG.Done()
		result, err := a.opts.SpawnPhone.SpawnsDecide(a.requestCtx, p)
		a.requestsMu.Lock()
		var run func()
		defer func() { a.unlockRequests(run) }()
		if r.finished || a.requestCtx.Err() != nil || errors.Is(err, context.Canceled) {
			// SSH teardown ends the card locally without changing the phone's.
			return
		}
		switch {
		case err != nil:
			a.finishPhoneLocked(r, EndSpawnClaimFailed, nil)
		case result.Claimed:
			run = a.useLocalSpawnDecisionLocked(r)
		case phone.waitDone:
			a.finishPhoneLocked(r, EndPhoneHandled, nil)
		default:
			r.expiry.Stop()
			r.resolution = Resolution{Decision: Cancel, Reason: string(EndPhoneHandled), Deferred: true}
			r.closeCardLocked()
		}
	}()
}

func (a *Channel) useLocalSpawnDecisionLocked(r *pendingRequest) func() {
	phone := r.phone
	r.phone = nil
	if phone.intent == nil {
		return nil
	}
	intent := *phone.intent
	if phone.sessionClosed && (intent.Decision == Allow || intent.Decision == AllowAlways) {
		intent = Resolution{Decision: Cancel, Reason: string(EndSessionClosed)}
	}
	_, run := a.decideLocked(r, intent.Decision, intent.Reason, nil)
	return run
}

// finishPhoneOutcomeLocked uses the phone's result as the original request's
// result. Closing the card this way never invokes its local launch worker.
func (a *Channel) finishPhoneOutcomeLocked(r *pendingRequest, outcome proto.SpawnsOfferResult) bool {
	switch outcome.Outcome {
	case proto.SpawnOutcomeAllowed:
		wire, err := json.Marshal(outcome.Result)
		if err != nil || outcome.Result == nil || len(outcome.Result.Children) == 0 || a.containsToken(string(wire)) {
			a.finishPhoneLocked(r, EndSpawnClaimFailed, nil)
		} else {
			a.finishPhoneLocked(r, EndPhoneAllowed, outcome.Result)
		}
	case proto.SpawnOutcomeDenied:
		a.finishPhoneLocked(r, EndPhoneDenied, nil)
	default:
		return false
	}
	return true
}

func (a *Channel) finishPhoneLocked(r *pendingRequest, reason EndReason, result *proto.AgentSpawnResult) {
	r.expiry.Stop()
	a.releaseBusyLocked(r)
	r.phone = nil
	r.resolution = Resolution{Decision: Cancel, Reason: string(reason)}
	var err error
	switch reason {
	case EndPhoneAllowed:
		r.resolution.Decision = Allow
	case EndPhoneDenied:
		r.resolution.Decision = Deny
		err = resolutionError(r.resolution)
	default:
		err = resolutionError(r.resolution)
	}
	r.closeCardLocked()
	a.finishRequest(r, result, err)
}
