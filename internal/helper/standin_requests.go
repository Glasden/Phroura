package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"phroura/internal/proto"
	"phroura/internal/spawnrules"
)

const (
	maxStandinRequests    = 256
	maxStandinPresetReads = 1024
	maxStandinIDs         = 4096
)

// standinIDs remembers the request IDs of one serve across stand-in instances,
// so a late spawns.answer cannot reach a new card that reuses an ID after the
// phone accepted again. It is a leaf lock: callers may hold standin.mu.
type standinIDs struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

// usable reports whether id was not used in the last two request lifetimes,
// and whether there is room to remember another one.
func (u *standinIDs) usable(id string, now time.Time) (fresh, room bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for known, at := range u.seen {
		if !now.Before(at.Add(2 * standinRequestTTL)) {
			delete(u.seen, known)
		}
	}
	_, used := u.seen[id]
	return !used, len(u.seen) < maxStandinIDs
}

func (u *standinIDs) add(id string, now time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.seen == nil {
		u.seen = make(map[string]time.Time)
	}
	u.seen[id] = now
}

type standinRequest struct {
	id      string
	source  standinSource
	offered bool
	summary string
	card    bool
	batch   *standinBatch

	expires    time.Time
	working    bool
	done       chan struct{}
	finishedAt time.Time
	result     any
	err        error
}

func (r *standinRequest) waiting() bool {
	return !r.working && !r.finished()
}

func (r *standinRequest) finished() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func newStandinRequestID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", proto.Errorf(proto.CodeInternalError, "cannot create request identity")
	}
	return "rq_" + hex.EncodeToString(id[:]), nil
}

func cancelledSpawn(reason string) *proto.Error {
	if reason == proto.SpawnEndedReasonSessionClosed {
		return proto.Errorf(proto.CodeCancelled, "session closed").With("cause", reason)
	}
	return proto.Errorf(proto.CodeCancelled, "request cancelled")
}

func (st *standin) finishLocked(r *standinRequest, result any, err error, reason string) {
	r.finishedAt, r.result, r.err = st.serve.cli.env.now(), result, err
	r.working, r.batch = false, nil
	close(r.done)
	if r.card && st.chanB.Err() == nil {
		_ = st.notify.Notify(proto.NotifySpawnsEnded, proto.SpawnsEndedParams{RequestID: r.id, Reason: reason})
	}
	decision := "confirmed"
	switch {
	case !r.card:
		decision = "auto"
	case reason == proto.SpawnEndedReasonDesktop:
		decision = "desktop"
	}
	st.serve.logStandinSpawn(st.tokens().safe(r.summary), decision, reason)
}

func (st *standin) expireLocked(now time.Time) {
	for id, r := range st.requests {
		switch {
		case r.waiting() && !now.Before(r.expires):
			st.finishLocked(r, nil, proto.Errorf(proto.CodeExpired, "request expired"), proto.SpawnEndedReasonExpired)
		case r.finished() && !now.Before(r.finishedAt.Add(standinRequestTTL)):
			delete(st.requests, id)
		}
	}
}

func (st *standin) checkRequestSpaceLocked(id string) *proto.Error {
	now := st.serve.cli.env.now()
	st.expireLocked(now)
	fresh, room := st.serve.standinIDs.usable(id, now)
	if st.requests[id] != nil || !fresh {
		return proto.Errorf(proto.CodeInvalidParams, "requestId is already in use")
	}
	if len(st.requests) >= maxStandinRequests || !room {
		return proto.Errorf(proto.CodeBusy, "too many spawn requests")
	}
	return nil
}

func (st *standin) prunePresetReadsLocked(now time.Time) {
	cutoff := now.Add(-time.Minute)
	for key, at := range st.presetReads {
		if len(at) == 0 || !at[len(at)-1].After(cutoff) {
			delete(st.presetReads, key)
		}
	}
}

func (st *standin) findRequest(ctx context.Context, origin proto.Origin, id string) (*standinRequest, error) {
	notFound := proto.Errorf(proto.CodeNotFound, "request not found")
	if id != "" && !proto.ValidRequestID(id) {
		return nil, notFound
	}
	ctx, cancel := context.WithTimeout(ctx, standinIdle)
	defer cancel()
	snapshot, err := st.serve.spawnSnapshot(ctx)
	if err != nil {
		return nil, notFound
	}
	owner := standinSession(snapshot, origin.Tmux)
	if owner == nil {
		return nil, notFound
	}
	source := newStandinSource(snapshot, owner, origin)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.expireLocked(st.serve.cli.env.now())
	if id != "" {
		if r := st.requests[id]; r != nil && r.source == source {
			return r, nil
		}
	} else {
		var newest *standinRequest
		for _, r := range st.requests {
			if r.source == source && !r.finished() && (newest == nil || r.expires.After(newest.expires)) {
				newest = r
			}
		}
		if newest != nil {
			return newest, nil
		}
	}
	return nil, notFound
}

func (st *standin) waitRequest(ctx context.Context, r *standinRequest, wait time.Duration) (any, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.done:
	case <-timer.C:
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if r.finished() {
		return r.result, r.err
	}
	return proto.PendingResult{Pending: true, RequestID: r.id}, nil
}

func (p *standinPeer) requestWait(ctx context.Context, req *proto.Request) (any, error) {
	var params proto.RequestWaitParams
	if err := req.Decode(&params); err != nil {
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid request wait parameters")
	}
	if err := params.Validate(); err != nil {
		return nil, err
	}
	r, err := p.findRequest(ctx, p.origin, params.RequestID)
	if err != nil {
		return nil, err
	}
	return p.waitRequest(ctx, r, time.Duration(params.Seconds())*time.Second)
}

func (p *standinPeer) requestCancel(ctx context.Context, req *proto.Request) (any, error) {
	var params proto.RequestCancelParams
	if err := req.Decode(&params); err != nil {
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid request cancel parameters")
	}
	r, err := p.findRequest(ctx, p.origin, params.RequestID)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.waiting() && p.activeLocked() {
		reason, err := p.claim(r, false)
		if err == nil {
			reason, err = proto.SpawnEndedReasonCancelled, cancelledSpawn("cancelled")
			if r.offered {
				err = proto.Errorf(proto.CodeDenied, "request denied")
			}
		}
		p.finishLocked(r, nil, err, reason)
	}
	return struct{}{}, nil
}

func (s *serveState) spawnsAnswer(_ context.Context, _ *proto.Request, p proto.SpawnsAnswerParams) (any, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	s.standinMu.Lock()
	st := s.standin
	s.standinMu.Unlock()
	if st == nil {
		return nil, proto.Errorf(proto.CodeNotFound, "request not found")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.expireLocked(s.cli.env.now())
	r := st.requests[p.RequestID]
	if r == nil || !r.waiting() || !st.activeLocked() {
		return nil, proto.Errorf(proto.CodeNotFound, "request not found")
	}
	out := proto.SpawnsAnswerResult{Trusted: []proto.SpawnsTrust{}, Places: []proto.SpawnsPlace{}}
	if p.Allow {
		if err := st.approveSettingsLocked(r.batch, p, &out); err != nil {
			return nil, err
		}
		st.startLaunchLocked(r, false, time.Time{})
	} else {
		reason, err := st.claim(r, false)
		if err == nil {
			reason, err = proto.SpawnEndedReasonDenied, proto.Errorf(proto.CodeDenied, "request denied")
		}
		st.finishLocked(r, nil, err, reason)
	}
	return out, nil
}

func (st *standin) approveSettingsLocked(batch *standinBatch, p proto.SpawnsAnswerParams, out *proto.SpawnsAnswerResult) error {
	next := proto.SpawnsAcceptParams{Trust: slices.Clone(st.accept.Trust), Places: slices.Clone(st.accept.Places)}
	for i, preset := range batch.presets {
		if p.Trust && preset.Level == string(spawnrules.Auto) && batch.rows[i].Level != spawnrules.Auto {
			trust := proto.SpawnsTrust{Kind: preset.Kind, Name: preset.Name, Fp: preset.execFp}
			match := func(t proto.SpawnsTrust) bool { return t.Kind == trust.Kind && t.Name == trust.Name }
			if index := slices.IndexFunc(next.Trust, match); index < 0 {
				next.Trust = append(next.Trust, trust)
				out.Trusted = append(out.Trusted, trust)
			} else if next.Trust[index] != trust {
				next.Trust[index] = trust
				out.Trusted = append(out.Trusted, trust)
			}
		}
		row := batch.rows[i]
		if p.AllowPlaces && !row.SameRepo && !row.Allowed {
			place := proto.SpawnsPlace{Dir: &row.CWD}
			if row.Repo != "" {
				place = proto.SpawnsPlace{Repo: &row.Repo}
			}
			if !slices.ContainsFunc(next.Places, func(known proto.SpawnsPlace) bool {
				return place.Dir != nil && known.Dir != nil && *place.Dir == *known.Dir ||
					place.Repo != nil && known.Repo != nil && *place.Repo == *known.Repo
			}) {
				next.Places = append(next.Places, place)
				out.Places = append(out.Places, place)
			}
		}
	}
	if err := next.Validate(); err != nil {
		return err
	}
	st.accept = next
	return nil
}

func (st *standin) activeLocked() bool {
	select {
	case <-st.stopped:
		return false
	default:
		return st.ctx.Err() == nil && st.socket.current()
	}
}

func standinClaimFailed() *proto.Error {
	return proto.Errorf(proto.CodeInternalError, "could not claim spawn request")
}

// Check for a desktop decision before reviewing the batch. The desktop may
// already have launched a child with the same name, which changes that review.
func (st *standin) existingClaim(r *standinRequest) (string, error) {
	if !r.offered {
		return "", nil
	}
	existing, err := st.serve.cli.standinClaim(r.id)
	switch {
	case err != nil:
		return proto.SpawnEndedReasonFailed, standinClaimFailed()
	case existing == nil:
		return "", nil
	case existing.By == spawnClaimDesktop:
		return proto.SpawnEndedReasonDesktop, cancelledSpawn("desktop")
	default:
		return proto.SpawnEndedReasonFailed, standinClaimFailed()
	}
}

func (st *standin) claim(r *standinRequest, allow bool) (string, error) {
	if !r.offered {
		return "", nil
	}
	claimed, existing, err := st.serve.cli.claimSpawn(r.id, spawnClaimPhone, allow)
	switch {
	case err != nil:
		return proto.SpawnEndedReasonFailed, standinClaimFailed()
	case claimed:
		return "", nil
	case existing != nil && existing.By == spawnClaimDesktop:
		return proto.SpawnEndedReasonDesktop, cancelledSpawn("desktop")
	default:
		return proto.SpawnEndedReasonFailed, standinClaimFailed()
	}
}

func (st *standin) reconcileRequests() {
	st.mu.Lock()
	now := st.serve.cli.env.now()
	st.expireLocked(now)
	requests := make([]*standinRequest, 0, len(st.requests))
	var offered []string
	for _, r := range st.requests {
		if r.waiting() {
			requests = append(requests, r)
			if r.offered {
				offered = append(offered, r.id)
			}
		}
	}
	st.prunePresetReadsLocked(now)
	st.mu.Unlock()
	if len(requests) == 0 {
		return
	}
	// A desktop claim whose request.cancel never arrived still ends the card.
	desktop := make(map[string]bool, len(offered))
	for _, id := range offered {
		if c, err := st.serve.cli.standinClaim(id); err == nil && c != nil && c.By == spawnClaimDesktop {
			desktop[id] = true
		}
	}
	ctx, cancel := context.WithTimeout(st.ctx, time.Second)
	defer cancel()
	snapshot, snapshotErr := st.serve.tmux.snapshot(ctx)
	file, fileErr := st.serve.readPublishedPresets()
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, r := range requests {
		if st.requests[r.id] != r || !r.waiting() {
			continue
		}
		if desktop[r.id] {
			st.finishLocked(r, nil, cancelledSpawn("desktop"), proto.SpawnEndedReasonDesktop)
			continue
		}
		present := snapshotErr != nil || snapshot.Socket == r.source.socket && slices.ContainsFunc(snapshot.Sessions, func(session proto.TmuxSession) bool {
			return session.ID == r.source.id && session.Created == r.source.created
		})
		if !present {
			st.finishLocked(r, nil, cancelledSpawn(proto.SpawnEndedReasonSessionClosed), proto.SpawnEndedReasonSessionClosed)
			continue
		}
		if reason, err := checkStandinBatchPresets(r.batch, file, fileErr); err != nil {
			st.finishLocked(r, nil, err, reason)
		}
	}
}
