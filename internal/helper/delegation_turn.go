package helper

import (
	"os"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

type delegationReply struct {
	id                   string
	hasStatus, truncated bool
}

func validDelegationReplyID(id string) bool { return len(id) == 32 && spawnHexID(id) }

func readDelegationReply(replies *os.Root, id string) (string, bool, error) {
	if !validDelegationReplyID(id) {
		return "", false, os.ErrInvalid
	}
	data, err := spawnRead(replies, id+".md", proto.MaxSpawnReplyBytes+1)
	reply, truncated := cutSpawnText(string(data), proto.MaxSpawnReplyBytes)
	return reply, truncated, err
}

// Read bounded replies before folding so a STATUS can determine the deadline
// before a later event changes which reply is selected. Retain only metadata
// for each reply, then read the selected text when building the outcome.
func delegationReplyIndex(replies *os.Root, events []proto.SpawnEvent) map[string]delegationReply {
	index := make(map[string]delegationReply)
	if replies == nil {
		return index
	}
	for _, event := range events {
		if event.Via != proto.SpawnViaHook || !event.TurnEnd || !event.Reply || !validDelegationReplyID(event.E) {
			continue
		}
		if _, found := index[event.E]; found {
			continue
		}
		text, truncated, err := readDelegationReply(replies, event.E)
		if err == nil {
			status, _ := delegation.ParseClaim(text)
			index[event.E] = delegationReply{id: event.E, hasStatus: status != "", truncated: truncated}
		}
	}
	return index
}

type delegationSubagent struct {
	start, stop time.Time
	started     bool
}

func (a delegationSubagent) running() bool {
	return a.started && (a.stop.IsZero() || a.start.After(a.stop))
}

type delegationTurn struct {
	hooks                           spawnFold // binding and last-hook evidence for transcript reads
	started, superseded, laterTurn  bool
	stopped, continuing             bool
	segment, lastNamedSegment       string
	segments                        map[string]bool
	state                           string
	endAt, settleFrom, settledAt    time.Time
	takeoverAt                      time.Time
	background, failed, interrupted bool
	errText                         string
	reply                           delegationReply
	replyAt                         time.Time
	replySubagents                  bool
	subagents                       map[string]delegationSubagent
	running                         int
	lastSubagentStop                time.Time
}

func (t *delegationTurn) deadline() time.Time {
	if t.settleFrom.IsZero() {
		return time.Time{}
	}
	ready := t.settleFrom.Add(time.Second)
	if t.failed || t.interrupted {
		return ready
	}
	return delegation.SettlementDeadline(ready, t.endAt, t.lastSubagentStop, t.reply.hasStatus, t.background, t.running > 0)
}

func (t *delegationTurn) subagent(event proto.SpawnEvent, at time.Time) {
	if event.AgentID == "" {
		return
	}
	a := t.subagents[event.AgentID]
	wasRunning := a.running()
	if event.Phase == proto.SpawnPhaseSubagentStart {
		a.started = true
		if at.After(a.start) {
			a.start = at
		}
	} else if at.After(a.stop) {
		a.stop = at
	}
	t.subagents[event.AgentID] = a
	if running := a.running(); running != wasRunning {
		if running {
			t.running++
		} else {
			t.running--
			if a.stop.After(t.lastSubagentStop) {
				t.lastSubagentStop = a.stop
			}
		}
	}
}

func (t delegationTurn) acceptsEnd(id string) bool {
	if id == "" {
		return true
	}
	if t.segment != "" {
		return t.segment == id
	}
	// An anonymous continuation can reuse the original round's ID.
	return t.lastNamedSegment == "" || t.segments[id]
}

func (t *delegationTurn) startSegment(id string) {
	t.started, t.state = true, proto.SpawnStateRunning
	t.segment = id
	if id != "" {
		t.segments[id], t.lastNamedSegment = true, id
	}
	t.endAt, t.settleFrom = time.Time{}, time.Time{}
	t.failed, t.interrupted, t.errText = false, false, ""
}

func (t delegationTurn) manualStart(event proto.SpawnEvent) bool {
	return event.Via == proto.SpawnViaHook && event.SessionID == t.hooks.SessionID &&
		event.Phase == proto.SpawnPhaseStart && !event.Continues && !t.segments[event.TurnID]
}

// foldDelegationTurn stops at the first deadline, before applying the line
// whose effective time reaches it. A manual prompt also ends the first turn.
// Spawn/join keep their separate fold and can still replace later replies.
func foldDelegationTurn(events []proto.SpawnEvent, index map[string]delegationReply, now time.Time) delegationTurn {
	t := delegationTurn{segments: map[string]bool{}, subagents: map[string]delegationSubagent{}}
	var lineAt time.Time
	for i, event := range events {
		at := spawnEventTime(event)
		if at.After(lineAt) {
			lineAt = at
		}
		if deadline := t.deadline(); !deadline.IsZero() && !deadline.After(lineAt) {
			t.settledAt = deadline
			// The suffix cannot change the frozen hook reply, but it can
			// make transcript reply recovery unsafe.
			for _, later := range events[i:] {
				if t.manualStart(later) {
					t.laterTurn = true
					break
				}
			}
			return t
		}
		if event.Via != proto.SpawnViaHook {
			continue
		}
		if t.hooks.Transcript == "" {
			if event.Transcript == "" {
				continue
			}
			t.hooks.SessionID, t.hooks.Transcript = event.SessionID, event.Transcript
		}
		if event.SessionID != t.hooks.SessionID {
			continue
		}
		t.hooks.LastAt, t.hooks.LastE = lineAt, event.E
		if !t.settleFrom.IsZero() && lineAt.Sub(t.settleFrom) < time.Second {
			t.settleFrom = lineAt
		}
		if event.Phase == proto.SpawnPhaseStart {
			if event.TurnID != "" && t.segments[event.TurnID] {
				continue
			}
			if t.started && t.manualStart(event) {
				t.superseded, t.laterTurn, t.takeoverAt = true, true, at
				return t
			}
			if t.started || !event.Continues {
				t.continuing = event.Continues && t.stopped
				t.startSegment(event.TurnID)
			}
			continue
		}
		if !t.started || event.TurnEnd && !t.acceptsEnd(event.TurnID) {
			continue
		}
		switch {
		case event.Phase == proto.SpawnPhaseSubagentStart || event.Phase == proto.SpawnPhaseSubagentStop:
			t.subagent(event, at)
		case event.Phase == proto.SpawnPhaseInterrupt && t.acceptsEnd(event.TurnID):
			t.endAt, t.settleFrom = lineAt, lineAt
			t.stopped, t.interrupted, t.failed = true, true, false
		case event.TurnEnd:
			t.stopped = true
			if reply, ok := index[event.E]; event.Reply && ok && (!event.Fallback || t.reply.id == "") {
				reply.truncated = reply.truncated || event.Truncated
				t.reply, t.replyAt, t.replySubagents = reply, lineAt, t.running > 0
				t.settleFrom = lineAt
			}
			if !event.Fallback || t.endAt.IsZero() {
				t.endAt, t.settleFrom = lineAt, lineAt
				t.background, t.interrupted = event.BgWork, false
				t.failed, t.errText = event.Failed && t.reply.id == "", event.Error
			}
		case event.State == proto.SpawnStateRunning || event.State == proto.SpawnStateWaiting:
			t.state = event.State
			if event.Phase == "" && event.AgentID == "" && (event.TurnID == "" || event.TurnID == t.lastNamedSegment) &&
				!t.interrupted && !t.endAt.IsZero() && at.After(t.endAt) {
				t.startSegment(t.segment)
				t.state, t.background = event.State, false
				t.reply, t.replyAt, t.replySubagents = delegationReply{}, time.Time{}, false
			}
		}
	}
	if deadline := t.deadline(); !deadline.IsZero() && !deadline.After(now) {
		t.settledAt = deadline
	}
	return t
}

func (t delegationTurn) hookReply(replies *os.Root, r spawnOutcome) spawnOutcome {
	r.Background = t.background
	r.Subagents = t.running > 0 || t.replySubagents || !t.replyAt.IsZero() && t.lastSubagentStop.After(t.replyAt)
	if t.reply.id != "" && replies != nil {
		if reply, truncated, err := readDelegationReply(replies, t.reply.id); err == nil {
			r.Reply, r.ReplyE, r.ReplyTruncated = reply, t.reply.id, truncated || t.reply.truncated
		}
	}
	return r
}

func (t delegationTurn) finishHook(replies *os.Root, reader turnReporter, r spawnOutcome) spawnOutcome {
	r = t.hookReply(replies, r)
	r.State, r.Reason = proto.SpawnStateIdle, ""
	switch {
	case t.interrupted:
		r.State, r.Reason = proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted
	case t.failed:
		r.Reason = proto.SpawnReasonTurnFailed
		r.Error, _ = cutSpawnText(t.errText, maxSpawnErrorBytes)
	default:
		r = t.hookTranscriptReply(reader, r)
	}
	return r
}

func (t delegationTurn) hookTranscriptReply(reader turnReporter, r spawnOutcome) spawnOutcome {
	if r.ReplyE == "" && !t.laterTurn && reader != nil {
		if reply, ok := reader.ReplyFromTranscript(t.hooks.Transcript, t.lastNamedSegment); ok {
			r.Reply, r.ReplyTruncated = cutSpawnText(reply, proto.MaxSpawnReplyBytes)
		}
	}
	return r
}

// exit.json precedes the exited row on disk. Include its timestamp so readers
// in that interval still allow the in-flight hooks to finish.
func delegationProcessReady(root *os.Root, events []proto.SpawnEvent) time.Time {
	var last time.Time
	if len(events) > 0 {
		last = spawnEventTime(events[len(events)-1])
	}
	var exit proto.SpawnExit
	if spawnJSON(root, proto.SpawnExitFile, &exit) {
		if at, err := time.Parse(time.RFC3339Nano, exit.At); err == nil && at.After(last) {
			last = at
		}
	}
	if last.IsZero() {
		return last
	}
	return last.Add(time.Second)
}

func spawnEvaluateDelegation(e Env, root *os.Root, meta proto.SpawnMeta, prior spawnProbe, events []proto.SpawnEvent) spawnOutcome {
	now := e.now()
	replies, err := openCleanupRoot(root, proto.SpawnRepliesDir)
	if err == nil {
		defer replies.Close()
	}
	t := foldDelegationTurn(events, delegationReplyIndex(replies, events), now)
	reader, _ := lookupAdapter(meta.Kind).(turnReporter)
	// The deadline cuts the event prefix. Publishing waits another second
	// for hooks that stamped their time before that cut to finish appending.
	if !t.settledAt.IsZero() && !now.Before(t.settledAt.Add(time.Second)) {
		r := spawnOutcome{SpawnJoinResult: proto.SpawnJoinResult{ID: meta.ID, Session: meta.Session, AgentSessionID: t.hooks.SessionID, Turn: 1}, SettledAt: t.settledAt}
		return t.finishHook(replies, reader, r)
	}

	r := spawnEvaluateProcess(e, root, meta, prior, events)
	if t.hooks.Transcript != "" {
		r.AgentSessionID = t.hooks.SessionID
	}
	gone := r.State == proto.SpawnStateExited || r.State == proto.SpawnStateClosed || r.State == proto.SpawnStateInterrupted
	forced := gone || t.superseded
	switch {
	case t.superseded:
		r.SettledAt = t.takeoverAt
	case gone:
		ready := delegationProcessReady(root, events)
		if now.Before(ready) {
			r.State, r.Reason = proto.SpawnStateRunning, ""
			return t.hookReply(replies, r)
		}
		r.SettledAt = ready
	}
	if !t.started {
		if !gone && r.State != proto.SpawnStateFailed && r.Reason != proto.SpawnReasonSuspended {
			r.State, r.Reason = proto.SpawnStateStarting, ""
			for _, event := range events {
				if at := spawnEventTime(event); event.Via == proto.SpawnViaSpawn && event.Event == proto.SpawnEventStarted &&
					!at.IsZero() && now.Sub(at) >= time.Minute {
					r.Reason = proto.SpawnReasonNoSignal
				}
			}
		}
		return r
	}
	if !t.endAt.IsZero() {
		if forced {
			return t.finishHook(replies, reader, r)
		}
		if r.State != proto.SpawnStateFailed && r.Reason != proto.SpawnReasonSuspended {
			r.State, r.Reason = proto.SpawnStateRunning, ""
		}
		r = t.hookReply(replies, r)
		r.BackgroundPending = t.settledAt.IsZero() && !t.failed && !t.interrupted && now.Sub(t.settleFrom) >= time.Second
		if r.BackgroundPending && r.ReplyE == "" {
			r = t.hookTranscriptReply(reader, r)
			if status, _ := delegation.ParseClaim(r.Reply); status != "" {
				r.State, r.Reason, r.BackgroundPending = proto.SpawnStateIdle, "", false
				r.SettledAt = now
			}
		}
		return r
	}

	// An unfinished segment can be missing its Stop. Use the ordinary
	// transcript probe with this segment's ID (or the latest named one).
	segment := spawnTurn{TurnIDs: []string{t.lastNamedSegment}}
	probe := prior
	state, reason, reply, errText, _ := spawnTurnConclusion(now, t.hooks, &segment, !t.superseded, gone, reader, &probe)
	r.Probe.TranscriptAt, r.Probe.TranscriptEvent = probe.TranscriptAt, probe.TranscriptEvent
	r.Probe.TranscriptKnown, r.Probe.TranscriptGone, r.Probe.TranscriptOutcome = probe.TranscriptKnown, probe.TranscriptGone, probe.TranscriptOutcome
	if state != "" && (probe.TranscriptKnown || t.reply.id == "") {
		r.State, r.Reason = state, reason
		if t.laterTurn {
			reply = ""
		}
		r.Reply, r.ReplyTruncated = cutSpawnText(reply, proto.MaxSpawnReplyBytes)
		r.Error, _ = cutSpawnText(errText, maxSpawnErrorBytes)
		written := probe.TranscriptOutcome.Since
		r.Subagents = t.running > 0 || t.lastSubagentStop.After(written)
		if state == proto.SpawnStateIdle && reason == "" && !forced {
			status, _ := delegation.ParseClaim(r.Reply)
			// Recognition supplies the ready time. When the adapter also knows
			// when the reply was written, only later subagent stops can extend
			// it. Without a timestamp, count every matched stop conservatively.
			deadline := delegation.SettlementDeadline(probe.TranscriptAt, written, t.lastSubagentStop, status != "", false, t.running > 0)
			if deadline.IsZero() || now.Before(deadline) {
				r.State, r.Reason, r.BackgroundPending = proto.SpawnStateRunning, "", true
			} else {
				r.SettledAt = deadline
			}
		}
		return r
	}
	if forced && t.reply.id != "" {
		return t.finishHook(replies, reader, r)
	}
	if !gone && r.State != proto.SpawnStateFailed && r.Reason != proto.SpawnReasonSuspended {
		r.State, r.Reason = t.state, ""
		r.BackgroundPending = t.continuing
	}
	return t.hookReply(replies, r)
}
