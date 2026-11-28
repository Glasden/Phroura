package helper

import (
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

type pendingReviewRow struct {
	Name       string   `json:"name"`
	Blocks     []string `json:"blocks"`
	Waiting    []string `json:"waiting"`
	Registered string   `json:"registered"`
}

type reviewReadyBlock struct {
	meta proto.SpawnMeta
	env  proto.DelegationEnvelope
	base proto.FactsSnapshot
}

type reviewReadyRegistration struct {
	record   reviewRecord
	included []reviewReadyBlock
	excluded []delegation.ReviewExcludedBlock
}

type reviewWaitState struct {
	held    map[string]string // spawn ID to review name
	working map[string]bool
	failed  []reviewLaunchFailure
	started []string
	pending *proto.PendingResult
}

type reviewLaunchFailure struct {
	name, reason string
	round, code  int
	unconfirmed  bool
	blocks       []proto.DelegationEnvelope
}

func (f reviewLaunchFailure) exitCode() int {
	if len(f.blocks) > 0 {
		return proto.ExitOK
	}
	return f.code
}

func (f reviewLaunchFailure) next() string {
	if f.unconfirmed {
		return "phroura show"
	}
	return "phroura delegate <review-brief>"
}

func reviewBlockStatus(block delegation.ReviewRegistrationBlock, current map[string]proto.SpawnMeta, observed map[string]delegateObservation) (delegateObservation, string) {
	excluded := ""
	m, exists := current[block.Name]
	switch {
	case block.ID == "":
		excluded = "launch failed"
	case !exists:
		excluded = "round no longer available"
	case m.ID != block.ID:
		excluded = "superseded"
	default:
		if obs, ok := observed[block.ID]; ok {
			return obs, ""
		}
		excluded = "round no longer available"
	}
	return delegateObservation{}, excluded
}

func reviewPendingRoster(records []reviewRecord, current map[string]proto.SpawnMeta, observed map[string]delegateObservation) ([]pendingReviewRow, map[string]string) {
	rows := []pendingReviewRow{}
	held := map[string]string{}
	for _, record := range records {
		if !record.pending {
			continue
		}
		row := pendingReviewRow{Name: record.Name, Registered: record.Created, Waiting: []string{}}
		for _, block := range record.Blocks {
			row.Blocks = append(row.Blocks, block.Name)
			obs, reason := reviewBlockStatus(block, current, observed)
			if reason != "" {
				continue
			}
			switch obs.verdict {
			case proto.VerdictDone, proto.VerdictClaimed:
				held[block.ID] = record.Name
			default:
				if !delegationSettled(obs.verdict) {
					row.Waiting = append(row.Waiting, block.Name)
				}
			}
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b pendingReviewRow) int { return strings.Compare(a.Name, b.Name) })
	return rows, held
}

func (c *cli) advanceReviews(records []reviewRecord, current map[string]proto.SpawnMeta, observed map[string]delegateObservation, opts delegateWaitOptions, startedAt time.Time, rechecked map[string]bool) reviewWaitState {
	state := reviewWaitState{held: map[string]string{}, working: map[string]bool{}}
	// An approval card can stop this pass early. Reserve eligible blocks from
	// every registration before starting any reviewer.
	var ready []reviewReadyRegistration
	for _, record := range records {
		if !record.pending {
			if failure := c.recoverInterruptedReview(record, opts.asJSON); failure != nil {
				state.failed = append(state.failed, *failure)
			} else if reviewStarting(record, current) || record.launchMissing() {
				// Another waiter can hold the lock while announcing these
				// blocks. Do not report them incidentally in that interval.
				state.working[record.Name] = true
				for _, block := range record.Blocks {
					obs, reason := reviewBlockStatus(block, current, observed)
					if reason == "" && (obs.verdict == proto.VerdictDone || obs.verdict == proto.VerdictClaimed) {
						state.held[block.ID] = record.Name
					}
				}
			}
			continue
		}
		state.working[record.Name] = true
		var included []reviewReadyBlock
		var excluded []delegation.ReviewExcludedBlock
		waiting := false
		for _, block := range record.Blocks {
			obs, reason := reviewBlockStatus(block, current, observed)
			if reason != "" {
				excluded = append(excluded, delegation.ReviewExcludedBlock{Name: block.Name, ID: block.ID, Reason: reason})
				continue
			}
			if !delegationSettled(obs.verdict) {
				waiting = true
				continue
			}
			env := proto.DelegationEnvelope{Verdict: obs.verdict}
			recheck := opts.recheck && explicitlyNamed(opts, obs.meta.Name) && !rechecked[block.ID] && delegation.NeedsChecks(obs.outcome)
			if !opts.noCheck && len(obs.meta.Checks) != 0 && (obs.verdict == proto.VerdictClaimed || recheck) {
				env, _ = c.delegateEnvelope(obs, true, false, false, recheck)
				if recheck {
					rechecked[block.ID] = true
				}
			}
			if env.Verdict != proto.VerdictDone && env.Verdict != proto.VerdictClaimed {
				excluded = append(excluded, reviewExcludedResult(obs.meta, env.Verdict))
				continue
			}
			base := reviewBase(c.env, block.ID)
			if !path.IsAbs(base.Root) {
				excluded = append(excluded, delegation.ReviewExcludedBlock{Name: block.Name, ID: block.ID, Round: obs.meta.Round, Reason: "worktree no longer available", Verdict: env.Verdict})
				continue
			}
			included = append(included, reviewReadyBlock{obs.meta, env, base})
			state.held[block.ID] = record.Name
		}
		if !waiting {
			ready = append(ready, reviewReadyRegistration{record, included, excluded})
		}
	}
	for _, candidate := range ready {
		record, included, excluded := candidate.record, candidate.included, candidate.excluded
		// The lease lets others observe an in-flight launch without relying
		// on this process's PID being visible in their namespace.
		unlock, err := record.tryLaunchLock()
		if err != nil {
			continue
		}
		record.launched = delegation.ReviewLaunched{PID: os.Getpid(), At: c.env.now().UTC().Format(time.RFC3339Nano)}
		won, err := delegation.WriteReviewLaunched(record.dir, record.launched)
		if err != nil || !won {
			unlock()
			continue
		}
		latest := delegationCurrent(c.env)
		valid := included[:0]
		for _, block := range included {
			if m, ok := latest[block.meta.Name]; !ok || m.ID != block.meta.ID {
				reason := "round no longer available"
				if ok {
					reason = "superseded"
				}
				excluded = append(excluded, delegation.ReviewExcludedBlock{Name: block.meta.Name, ID: block.meta.ID, Round: block.meta.Round, Reason: reason})
				delete(state.held, block.meta.ID)
				continue
			}
			if block.env.ID == "" {
				block.env, _ = c.delegateEnvelope(observed[block.meta.ID], false, false, false, false)
			}
			if block.env.Verdict != proto.VerdictDone && block.env.Verdict != proto.VerdictClaimed {
				excluded = append(excluded, reviewExcludedResult(block.meta, block.env.Verdict))
				delete(state.held, block.meta.ID)
				continue
			}
			valid = append(valid, block)
		}
		wait := proto.MaxWait
		if opts.approvalWait != nil {
			wait = *opts.approvalWait
		}
		if opts.timeout != nil {
			wait = min(wait, max(0, int((*opts.timeout-time.Since(startedAt))/time.Second)))
		}
		if len(state.failed) > 0 || len(opts.initial) > 0 || c.reviewHasOtherResult(observed, state.held, opts) {
			wait = 0 // a card must not delay the delivery of an unrelated result
		}
		failure, started, pending := func() (*reviewLaunchFailure, string, *proto.PendingResult) {
			defer unlock()
			return c.launchReview(record, latest, valid, excluded, wait)
		}()
		switch {
		case pending != nil:
			state.pending = pending
			return state
		case started != "":
			state.started = append(state.started, started)
		case failure != nil:
			delete(state.working, record.Name)
			state.failed = append(state.failed, *failure)
		}
	}
	return state
}

func (r reviewRecord) launchMissing() bool {
	if r.launched.PID <= 0 || r.void {
		return false
	}
	_, err := os.Lstat(path.Join(r.dir, delegation.ReviewLaunchFile))
	return errors.Is(err, os.ErrNotExist)
}

func (c *cli) recoverInterruptedReview(record reviewRecord, asJSON bool) *reviewLaunchFailure {
	if !record.launchMissing() {
		return nil
	}
	unlock, err := record.tryLaunchLock()
	if err != nil {
		return nil
	}
	defer unlock()
	// A launcher may have published launch.json while this waiter was
	// reading records. Even a malformed existing file is not proof of death
	// before agent.spawn.
	_, record.void = delegation.ReadReviewVoid(record.dir)
	if !record.launchMissing() {
		return nil
	}
	failure, _ := c.voidReview(record, delegation.ReviewLaunchTree{}, "launch interrupted", proto.ExitError)
	started, _ := time.Parse(time.RFC3339Nano, record.launched.At)
	for _, block := range record.Blocks {
		meta, ok := c.reviewRoundMeta(block.ID, block.Name, 0)
		if !ok {
			continue
		}
		root, err := spawnDirectory(c.env, block.ID)
		if err != nil {
			continue
		}
		data, err := spawnRead(root, proto.SpawnAnnouncedFile, 4<<10)
		root.Close()
		caller := delegation.ReadCaller(data)
		at, timeErr := time.Parse(time.RFC3339Nano, caller.At)
		if err != nil || caller.Review != record.Name || timeErr != nil || at.Before(started) {
			continue
		}
		if env, ok := c.reviewBlockEnvelope(meta, asJSON); ok {
			failure.blocks = append(failure.blocks, env)
		}
	}
	return &failure
}

func (c *cli) reviewHasOtherResult(observed map[string]delegateObservation, held map[string]string, opts delegateWaitOptions) bool {
	for id, obs := range observed {
		if !delegationSettled(obs.verdict) {
			continue
		}
		if explicitlyNamed(opts, obs.meta.Name) {
			return true
		}
		if held[id] == "" {
			dir, err := spawnPath(c.env, id)
			if err == nil && !delegation.Claimed(dir) &&
				(slices.Contains(opts.names, obs.meta.Name) || !delegation.LeaseHeld(path.Join(dir, proto.SpawnMetaFile))) {
				return true
			}
		}
	}
	return false
}

func reviewExcludedResult(m proto.SpawnMeta, verdict string) delegation.ReviewExcludedBlock {
	return delegation.ReviewExcludedBlock{Name: m.Name, ID: m.ID, Round: m.Round, Reason: verdict, Verdict: verdict}
}

func explicitlyNamed(opts delegateWaitOptions, name string) bool {
	return opts.explicit && slices.Contains(opts.names, name)
}

func delegationNamesForSet(names map[string]bool) []string {
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	return out
}
