package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"strings"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/gitview"
	"phroura/internal/proto"
)

// delegationGit is the git the facts run (§6.12): the one on PATH, with the
// environment serve's own git calls get. A missing git leaves Path empty, which
// the snapshot reports as git being unavailable (invariant 7).
func delegationGit(e Env) delegation.Git {
	g := delegation.Git{}
	if executable, err := findExecutable(e, "git"); err == nil {
		g.Path = executable
	}
	for _, variable := range os.Environ() {
		if key, _, _ := strings.Cut(variable, "="); key != "HOME" {
			g.Env = append(g.Env, variable)
		}
	}
	if home, err := e.homeDir(); err == nil {
		g.Env = append(g.Env, "HOME="+home)
	}
	return g
}

func (s *serveState) delegationGit() delegation.Git {
	g := delegationGit(s.cli.env)
	root := gitViewRoot(s.cli.env)
	g.OpenReadView = func(ctx context.Context, executable, worktree string, env []string) (delegation.GitReadView, error) {
		view, err := gitview.Open(ctx, executable, worktree, root, env)
		if errors.Is(err, gitview.ErrPartialClone) {
			return nil, delegation.ErrPartialClone
		}
		if err != nil {
			return nil, err
		}
		return view, nil
	}
	return g
}

// delegationBlocked is when the block the first turn is in began, which tells
// one block from the next (§7.8's needs_user): the line that entered waiting,
// or, with no signal yet, the start.
func delegationBlocked(events []proto.SpawnEvent, reason string) time.Time {
	var at time.Time
	for _, ev := range events {
		switch {
		case reason == proto.SpawnReasonNoSignal && ev.Via == proto.SpawnViaSpawn && ev.Event == proto.SpawnEventStarted:
			at = spawnEventTime(ev)
		case reason == proto.SpawnReasonApproval && ev.Via == proto.SpawnViaHook && ev.State == proto.SpawnStateWaiting:
			if at.IsZero() {
				at = spawnEventTime(ev)
			}
		case reason == proto.SpawnReasonApproval && ev.Via == proto.SpawnViaHook && ev.State == proto.SpawnStateRunning && ev.AgentID == "":
			at = time.Time{}
		}
	}
	return at
}

// evaluateDelegationHookTurn applies the delegation rule after the shared fold
// has assigned the hook events and replies to the first turn.
func evaluateDelegationHookTurn(now time.Time, root *os.Root, fold spawnFold, t *spawnTurn, latest, gone bool, reader turnReporter, r spawnOutcome) spawnOutcome {
	d := t.delegation
	forced := !latest || gone || t.Interrupted || t.Failed
	if !forced && now.Sub(d.settleFrom) < time.Second {
		return r
	}
	r = spawnReadTurnReply(root, t, r)
	if r.Reply == "" && !d.active && !t.Failed && !t.Interrupted && latest && reader != nil {
		if reply, ok := reader.ReplyFromTranscript(fold.Transcript, t.lastID()); ok {
			r.Reply, r.ReplyTruncated = cutSpawnText(reply, proto.MaxSpawnReplyBytes)
			r.ReplyE = ""
		}
	}
	r.Background = d.background
	if !forced && delegation.WaitingForBackground(now, r.Reply, d.background || d.active, d.runningSubagents > 0, d.endAt, d.lastSubagentStop) {
		r.BackgroundPending = !d.active
		r.State, r.Reason = proto.SpawnStateRunning, ""
		return r
	}
	r.State, r.Reason = proto.SpawnStateIdle, ""
	if t.Interrupted {
		r.State, r.Reason = proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted
	} else if t.Failed {
		r.Reason = proto.SpawnReasonTurnFailed
		r.Error, _ = cutSpawnText(t.Error, maxSpawnErrorBytes)
	}
	return r
}

// delegationOutcome is the common input to §7.8's verdict for serve and CLI.
func delegationOutcome(e Env, root *os.Root, meta proto.SpawnMeta, probe spawnProbe) (delegation.Outcome, spawnOutcome) {
	var events []proto.SpawnEvent
	delegate := meta.Round > 0 && meta.Mode == proto.SpawnModeTUI
	if meta.Mode == proto.SpawnModeTUI {
		events = spawnAllEvents(root)
		if delegate {
			var end proto.FactsSnapshot
			if delegateReadJSON(root, proto.SpawnEndFile, &end) {
				if o, r, ok := delegationOutcomeFromEnd(root, meta, events, end); ok {
					return o, r
				}
				// Old ends still use the join fold that originally settled them.
				delegate = false
			}
		}
	} else {
		events = spawnEvents(root)
	}
	now := e.now()
	e.Now = func() time.Time { return now }
	r := spawnEvaluateTurnEvents(e, root, meta, probe, 1, events, delegate)
	exit := spawnJoinCode(&r)
	o := delegation.Outcome{Exit: exit, Reason: r.Reason, Reply: r.Reply}
	if exit == 5 && (r.Reason == proto.SpawnReasonApproval || r.Reason == proto.SpawnReasonNoSignal) {
		o.Blocked = delegationBlocked(events, r.Reason)
	}
	if r.BackgroundPending && len(events) > 0 {
		last := events[len(events)-1]
		if at := spawnEventTime(last); !at.IsZero() && now.Sub(at) >= delegation.QuietAfter {
			r.QuietEvent = last.E
		}
	}
	return o, r
}

func delegationOutcomeFromEnd(root *os.Root, meta proto.SpawnMeta, events []proto.SpawnEvent, end proto.FactsSnapshot) (delegation.Outcome, spawnOutcome, bool) {
	if meta.Mode != proto.SpawnModeTUI || end.Settlement == nil && end.Reply == "" {
		return delegation.Outcome{}, spawnOutcome{}, false
	}
	fold := foldSpawnTurnEvents(events, true)
	r := spawnOutcome{SpawnJoinResult: proto.SpawnJoinResult{ID: meta.ID, Session: meta.Session, AgentSessionID: meta.Resume, Turn: 1}}
	if fold.Transcript != "" {
		r.AgentSessionID = fold.SessionID
	}
	if end.Reply != "" {
		r = spawnReadTurnReply(root, &spawnTurn{ReplyE: end.Reply}, r)
	}
	if saved := end.Settlement; saved != nil {
		r.Background, r.Subagents = saved.Background, saved.Subagents
		r.ReplyTruncated = r.ReplyTruncated || saved.ReplyTruncated
		if end.Reply == "" {
			r.Reply = saved.TranscriptReply
		}
		return delegation.Outcome{Exit: saved.Exit, Reason: saved.Reason, Reply: r.Reply}, r, true
	}
	// A reply-only end can be reconstructed up to its event without including
	// any later reply or changing a fact as that later turn runs.
	for i, event := range events {
		if event.E == end.Reply {
			atReply := foldSpawnTurnEvents(events[:i+1], true)
			if len(atReply.Turns) > 0 {
				t := atReply.Turns[0]
				r.Background, r.Subagents = t.delegation.background, t.delegation.subagentsAtReply()
				r.ReplyTruncated = r.ReplyTruncated || t.Truncated
			}
			break
		}
	}
	r.State = proto.SpawnStateIdle
	exit := spawnJoinCode(&r)
	return delegation.Outcome{Exit: exit, Reason: r.Reason, Reply: r.Reply}, r, true
}

func delegationEndReply(end *proto.FactsSnapshot, meta proto.SpawnMeta, o delegation.Outcome, r spawnOutcome) {
	if meta.Mode != proto.SpawnModeTUI {
		return
	}
	end.Reply = r.ReplyE
	end.Settlement = &proto.DelegationSettlement{Exit: o.Exit, Reason: o.Reason, Background: r.Background, Subagents: r.Subagents, ReplyTruncated: r.ReplyTruncated}
	if end.Reply == "" {
		end.Settlement.TranscriptReply = o.Reply
	}
}

// delegationChecks is what checks.json holds; nil when no CLI has run them.
func delegationChecks(root *os.Root) []proto.CheckResult {
	var f proto.ChecksFile
	if !delegateReadJSON(root, proto.SpawnChecksFile, &f) || f.Results == nil {
		return nil
	}
	return f.Results
}

// delegationSettled reports whether a verdict is final: a round that no longer
// works or waits for the user. "" is a round join cannot find.
func delegationSettled(verdict string) bool {
	return verdict != "" && verdict != proto.VerdictWorking && verdict != proto.VerdictNeedsUser
}

// delegationRound is what serve keeps of a round between polls: once settled,
// its outcome does not change, and only checks.json and the claim still do.
type delegationRound struct {
	outcome   delegation.Outcome
	settledAt time.Time
	published bool
}

// annotateDelegation fills a round's verdict, round and unread marker in the
// snapshot (§6.5), and has end.json written once it settles (§6.12). Under
// spawnMu; the facts run in their own goroutine, so a slow git does not hold
// the poll.
func (s *serveState) annotateDelegation(root *os.Root, meta proto.SpawnMeta, spawn *proto.TmuxSpawn) {
	now := s.cli.env.now()
	if s.delegations == nil {
		s.delegations = map[string]delegationRound{}
	}
	round, known := s.delegations[meta.ID]
	var r spawnOutcome
	if !known {
		var o delegation.Outcome
		o, r = delegationOutcome(s.cli.env, root, meta, s.spawnProbes[meta.ID])
		verdict := delegation.Verdict(o, nil, now)
		if !delegationSettled(verdict) {
			spawn.Round, spawn.Verdict = meta.Round, verdict
			return
		}
		round = delegationRound{outcome: o, settledAt: now}
	}
	if !round.published {
		var end proto.FactsSnapshot
		if delegateReadJSON(root, proto.SpawnEndFile, &end) {
			round.published = true
			if meta.Mode == proto.SpawnModeTUI {
				o, _, ok := delegationOutcomeFromEnd(root, meta, spawnAllEvents(root), end)
				round.published = ok
				if ok {
					round.outcome = o
				} else if known {
					round.outcome, _ = delegationOutcome(s.cli.env, root, meta, s.spawnProbes[meta.ID])
				}
			}
			if at, err := time.Parse(time.RFC3339Nano, end.At); err == nil {
				round.settledAt = at
			}
			if !round.published {
				// An old TUI end has no pinned reply. Keep reading the same
				// current fold as the CLI.
				delete(s.delegations, meta.ID)
			}
		} else if !known {
			s.writeDelegationEnd(meta, now, round.outcome, r)
			s.delegations[meta.ID] = round
		}
		if round.published {
			s.delegations[meta.ID] = round
		}
	}
	spawn.Round = meta.Round
	spawn.Verdict = delegation.Verdict(round.outcome, delegationChecks(root), now)
	dir, err := spawnPath(s.cli.env, meta.ID)
	spawn.Unread = delegationSettled(spawn.Verdict) && err == nil && now.Sub(round.settledAt) >= time.Minute &&
		!delegation.Claimed(dir) && !delegation.LeaseHeld(path.Join(dir, proto.SpawnMetaFile))
}

// writeDelegationEnd takes the end snapshot of a settled round once; the first
// writer wins (§6.12). Under spawnMu.
func (s *serveState) writeDelegationEnd(meta proto.SpawnMeta, at time.Time, o delegation.Outcome, r spawnOutcome) {
	if s.delegationEnding == nil {
		s.delegationEnding = map[string]bool{}
	}
	if s.delegationEnding[meta.ID] {
		return
	}
	s.delegationEnding[meta.ID] = true
	go func() {
		defer func() {
			s.spawnMu.Lock()
			delete(s.delegationEnding, meta.ID)
			s.spawnMu.Unlock()
		}()
		dir, err := spawnPath(s.cli.env, meta.ID)
		if err != nil {
			return
		}
		snapshot := s.delegationGit().Snapshot(context.Background(), meta.CWD, at)
		delegationEndReply(&snapshot, meta, o, r)
		data, err := json.Marshal(snapshot)
		if err != nil {
			return
		}
		_, _ = delegation.WriteOnce(dir, proto.SpawnEndFile, data)
	}()
}

// forgetDelegation drops what serve kept of a round it no longer follows.
// Under spawnMu.
func (s *serveState) forgetDelegation(id string) {
	delete(s.delegations, id)
}

// replaceSpawn closes the previous round's session before its next round
// starts (§6.12 step 1): Codex does not open a conversation that is open
// elsewhere. One already gone is no error; one that stays is.
func (s *serveState) replaceSpawn(ctx context.Context, r proto.SpawnReplace) error {
	err := s.killSessionIdentity(ctx, r.TmuxID, r.Created)
	if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		sessions, known := s.spawnCleanupSessions(ctx)
		present := !known
		for _, session := range sessions {
			if session.ID == r.TmuxID && session.Created == r.Created {
				present = true
			}
		}
		if !present {
			return nil
		}
		select {
		case <-ctx.Done():
			return proto.Errorf(proto.CodeInternalError, "the previous round's session did not close")
		case <-deadline.C:
			return proto.Errorf(proto.CodeInternalError, "the previous round's session did not close")
		case <-tick.C:
		}
	}
}
