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

// delegationOutcome is the common input to §7.8's verdict for serve, Chat and CLI.
func delegationOutcome(e Env, root *os.Root, meta proto.SpawnMeta, probe spawnProbe) (delegation.Outcome, spawnOutcome) {
	var events []proto.SpawnEvent
	if meta.Mode == proto.SpawnModeTUI {
		events = spawnAllEvents(root)
	} else {
		events = spawnEvents(root)
	}
	return delegationOutcomeWithEvents(e, root, meta, probe, events)
}

func delegationOutcomeWithEvents(e Env, root *os.Root, meta proto.SpawnMeta, probe spawnProbe, events []proto.SpawnEvent) (delegation.Outcome, spawnOutcome) {
	now := e.now()
	e.Now = func() time.Time { return now }
	var r spawnOutcome
	end, hasEnd := readDelegationEnd(root)
	if meta.Round > 0 && meta.Mode == proto.SpawnModeTUI && !hasEnd {
		r = spawnEvaluateDelegation(e, root, meta, probe, events)
	} else {
		if o, saved, ok := delegationOutcomeFromEnd(root, meta, events, end); ok {
			return o, saved
		}
		// Old and invalid ends use the live join fold.
		r = spawnEvaluateTurnEvents(e, root, meta, probe, 1, events)
	}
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

// Decode the optional pin independently so malformed fields do not hide the
// git facts or make an old end indistinguishable from a missing file.
func readDelegationEnd(root *os.Root) (proto.FactsSnapshot, bool) {
	var disk struct {
		proto.FactsSnapshot
		Reply      json.RawMessage `json:"reply"`
		Settlement json.RawMessage `json:"settlement"`
	}
	if !delegateReadJSON(root, proto.SpawnEndFile, &disk) {
		return proto.FactsSnapshot{}, false
	}
	end := disk.FactsSnapshot
	if disk.Reply != nil {
		var reply string
		if json.Unmarshal(disk.Reply, &reply) != nil || !validDelegationReplyID(reply) {
			return end, true
		}
		end.Reply = reply
	}
	if disk.Settlement != nil {
		var saved struct {
			proto.DelegationSettlement
			Exit *int `json:"exit"`
		}
		if json.Unmarshal(disk.Settlement, &saved) != nil || saved.Exit == nil || *saved.Exit < 0 || *saved.Exit > 5 {
			end.Reply = ""
			return end, true
		}
		saved.DelegationSettlement.Exit = *saved.Exit
		end.Settlement = &saved.DelegationSettlement
	}
	return end, true
}

func delegationOutcomeFromEnd(root *os.Root, meta proto.SpawnMeta, events []proto.SpawnEvent, end proto.FactsSnapshot) (delegation.Outcome, spawnOutcome, bool) {
	if meta.Mode != proto.SpawnModeTUI || end.Settlement == nil && end.Reply == "" {
		return delegation.Outcome{}, spawnOutcome{}, false
	}
	r := spawnOutcome{SpawnJoinResult: proto.SpawnJoinResult{ID: meta.ID, Session: meta.Session, AgentSessionID: meta.Resume, Turn: 1}, PinnedEnd: true}
	r.SettledAt, _ = time.Parse(time.RFC3339Nano, end.At)
	for _, event := range events {
		if event.Via == proto.SpawnViaHook && event.Transcript != "" {
			r.AgentSessionID = event.SessionID
			break
		}
	}
	if end.Reply != "" {
		replies, err := openCleanupRoot(root, proto.SpawnRepliesDir)
		if err != nil {
			return delegation.Outcome{}, spawnOutcome{}, false
		}
		defer replies.Close()
		text, truncated, err := readDelegationReply(replies, end.Reply)
		if err != nil {
			return delegation.Outcome{}, spawnOutcome{}, false
		}
		r.Reply, r.ReplyE, r.ReplyTruncated = text, end.Reply, truncated
	}
	if saved := end.Settlement; saved != nil {
		if saved.Exit < 0 || saved.Exit > 5 {
			return delegation.Outcome{}, spawnOutcome{}, false
		}
		r.Background, r.Subagents = saved.Background, saved.Subagents
		if end.Reply == "" {
			r.Reply, r.ReplyTruncated = cutSpawnText(saved.TranscriptReply, proto.MaxSpawnReplyBytes)
		}
		r.ReplyTruncated = r.ReplyTruncated || saved.ReplyTruncated
		return delegation.Outcome{Exit: saved.Exit, Reason: saved.Reason, Reply: r.Reply}, r, true
	}
	// A reply-only end gets its historical facts from the prefix containing it.
	for i, event := range events {
		if event.E == end.Reply {
			status, _ := delegation.ParseClaim(r.Reply)
			index := map[string]delegationReply{end.Reply: {id: end.Reply, hasStatus: status != ""}}
			t := foldDelegationTurn(events[:i+1], index, time.Time{})
			r.Background, r.Subagents = t.background, t.running > 0 || t.replySubagents
			r.ReplyTruncated = r.ReplyTruncated || event.Truncated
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
	if validDelegationReplyID(r.ReplyE) {
		end.Reply = r.ReplyE
	}
	end.Settlement = &proto.DelegationSettlement{Exit: o.Exit, Reason: o.Reason, Background: r.Background, Subagents: r.Subagents, ReplyTruncated: r.ReplyTruncated}
	if end.Reply == "" {
		reply, truncated := cutSpawnText(o.Reply, proto.MaxSpawnReplyBytes)
		end.Settlement.TranscriptReply = reply
		end.Settlement.ReplyTruncated = r.ReplyTruncated || truncated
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

// A pending write retains its first result, including process or transcript
// evidence that is only known to this observer. It can be retried on a poll.
type delegationRound struct {
	outcome   delegation.Outcome
	spawn     spawnOutcome
	settledAt time.Time
	tries     int // end.json writes started for this round
}

// maxDelegationEndTries bounds the git snapshots serve spends on an end.json
// it cannot write; a late CLI still writes one (§7.8).
const maxDelegationEndTries = 5

// pendingEnd: serve settled the round and may still publish its end.json, so
// it keeps following the round after the session has gone. Under spawnMu.
func (s *serveState) pendingEnd(id string) bool {
	round, known := s.delegations[id]
	return known && !round.spawn.PinnedEnd && round.tries < maxDelegationEndTries
}

// annotateDelegation fills a round's verdict, round and unread marker in the
// snapshot (§6.5), and has end.json written once it settles (§6.12). Under
// spawnMu; the facts run in their own goroutine, so a slow git does not hold
// the poll.
func (s *serveState) annotateDelegation(root *os.Root, meta proto.SpawnMeta, spawn *proto.TmuxSpawn) {
	now := s.cli.env.now()
	round, known := s.delegations[meta.ID]
	hasEnd := false
	// A pinned end.json never changes (WriteOnce): only checks and the claim
	// are read again. Anything else is folded again until it is pinned.
	if !known || !round.spawn.PinnedEnd {
		var end proto.FactsSnapshot
		end, hasEnd = readDelegationEnd(root)
		if hasEnd || !known {
			o, r := delegationOutcome(s.cli.env, root, meta, s.spawnProbes[meta.ID])
			at := r.SettledAt
			if at.IsZero() {
				at, _ = time.Parse(time.RFC3339Nano, end.At)
				if at.IsZero() {
					at = now
				}
			}
			round = delegationRound{outcome: o, spawn: r, settledAt: at, tries: round.tries}
		}
	}
	spawn.Round = meta.Round
	spawn.Verdict = delegation.Verdict(round.outcome, delegationChecks(root), now)
	if s.delegations == nil {
		s.delegations = map[string]delegationRound{}
	}
	switch {
	case round.spawn.PinnedEnd:
		s.delegations[meta.ID] = round
	case hasEnd:
		// An old end.json without a pin: fold it on every poll, as the CLI does.
		delete(s.delegations, meta.ID)
	case delegationSettled(spawn.Verdict):
		if round.tries < maxDelegationEndTries && s.writeDelegationEnd(meta, round.settledAt, round.outcome, round.spawn) {
			round.tries++
		}
		s.delegations[meta.ID] = round
	}
	dir, err := spawnPath(s.cli.env, meta.ID)
	spawn.Unread = delegationSettled(spawn.Verdict) && err == nil && now.Sub(round.settledAt) >= time.Minute &&
		!delegation.Claimed(dir) && !delegation.LeaseHeld(path.Join(dir, proto.SpawnMetaFile))
}

// writeDelegationEnd takes the end snapshot of a settled round once; the first
// writer wins (§6.12). Under spawnMu.
func (s *serveState) writeDelegationEnd(meta proto.SpawnMeta, at time.Time, o delegation.Outcome, r spawnOutcome) bool {
	if s.delegationEnding == nil {
		s.delegationEnding = map[string]bool{}
	}
	if s.delegationEnding[meta.ID] {
		return false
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
	return true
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
