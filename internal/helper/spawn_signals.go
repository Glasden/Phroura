package helper

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"slices"
	"time"

	"phroura/internal/proto"
)

func (c *cli) spawnSignal(args []string) int {
	// Filesystems may stall too. Keep the hidden helper under the hook budget.
	done := make(chan struct{})
	go func() { defer close(done); defer func() { _ = recover() }(); c.writeSpawnSignal(args) }()
	timer := time.NewTimer(hookBudget)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
	return 0
}
func (c *cli) writeSpawnSignal(args []string) {
	if len(args) < 2 || !proto.ValidSpawnID(args[0]) {
		return
	}
	dir, err := spawnDirectory(c.env, args[0])
	if err != nil {
		return
	}
	defer dir.Close()
	var meta proto.SpawnMeta
	if !spawnJSON(dir, proto.SpawnMetaFile, &meta) || meta.ID != args[0] {
		return
	}
	event := proto.SpawnEvent{At: c.env.now().UTC().Format(time.RFC3339Nano), Via: proto.SpawnViaSpawn, Event: args[1]}
	switch args[1] {
	case proto.SpawnEventStarted:
		if len(args) != 2 {
			return
		}
		pid := c.env.getppid()
		p, err := spawnStat(c.env, pid)
		if err != nil {
			return
		}
		ns, err := os.Readlink(path.Join(c.env.ProcRoot, "self/ns/pid"))
		if err != nil {
			return
		}
		event.Shell = pid
		event.ShellStart = p.Start
		event.PidNS = ns
	case proto.SpawnEventExited:
		if len(args) != 3 {
			return
		}
		code, err := spawnExitCode(args[2])
		if err != nil {
			return
		}
		event.Code = &code
		_, stopped, _ := spawnChildren(c.env, c.env.getppid())
		event.Suspended = stopped || code >= 147 && code <= 150
		if !event.Suspended {
			if spawnWriteJSON(dir, proto.SpawnExitFile, proto.SpawnExit{Code: code, At: event.At}) != nil {
				return
			}
			dir.Remove(proto.SpawnPromptFile)
			dir.Remove(proto.SpawnSystemFile)
		}
	default:
		return
	}
	_ = spawnAppend(dir, event)
}

// The process guards are shared by both modes; hook recording never folds turns.
func (c *cli) recordSpawnHook(parser hookParser, source hookSource, input []byte, p *proto.SessionStatusParams) {
	id := c.env.getenv(proto.SpawnEnvID)
	if !proto.ValidSpawnID(id) {
		return
	}
	dir, err := spawnDirectory(c.env, id)
	if err != nil {
		return
	}
	defer dir.Close()
	var meta proto.SpawnMeta
	if !spawnJSON(dir, proto.SpawnMetaFile, &meta) || meta.ID != id || meta.Kind != parser.Kind() {
		return
	}
	event := proto.SpawnEvent{At: c.env.now().UTC().Format(time.RFC3339Nano), Via: proto.SpawnViaHook}
	var report *turnReport
	if meta.Mode == proto.SpawnModeExec {
		if source != hookStdin || p == nil || p.Agent == nil {
			return
		}
		var native struct {
			Event   string `json:"hook_event_name"`
			AgentID string `json:"agent_id"`
		}
		if json.Unmarshal(input, &native) != nil || native.Event != "SessionStart" || native.AgentID != "" {
			return
		}
		event.Event, event.SessionID, event.Transcript = native.Event, p.Agent.SessionID, p.Agent.TranscriptPath
	} else if meta.Mode == proto.SpawnModeTUI {
		reporter, ok := parser.(turnReporter)
		if !ok {
			return
		}
		report, err = reporter.ParseTurn(source, input)
		if err != nil || report == nil {
			return
		}
		if report.AgentID != "" && report.Phase != proto.SpawnPhaseSubagentStart && report.Phase != proto.SpawnPhaseSubagentStop && (p == nil || p.State != proto.StateWaiting) {
			return
		}
		event.Event, event.Phase = report.Event, report.Phase
		event.SessionID, event.TurnID, event.AgentID, event.Transcript = report.SessionID, report.TurnID, report.AgentID, report.Transcript
		event.BgWork, event.Continues, event.Failed, event.Fallback = report.BgWork, report.Continues, report.Failed, report.Fallback
		event.Error, _ = cutSpawnText(report.Error, 1<<10)
		if p != nil {
			event.State, event.TurnEnd = p.State, p.TurnEnd
		}
	} else {
		return
	}
	if _, err := dir.Lstat(proto.SpawnExitFile); !os.IsNotExist(err) {
		return
	}
	if info, err := dir.Lstat(proto.SpawnEventsFile); err == nil {
		if info.Size() > maxSpawnHookHardBytes || info.Size() > maxSpawnHookSoftBytes && event.Phase == "" && !event.TurnEnd {
			return
		}
	}
	_, shared := findAgent(c.env.ProcRoot, c.env.getppid())
	if shared {
		return
	}
	var started *proto.SpawnEvent
	events := spawnEvents(dir)
	for i := range events {
		if events[i].Via == proto.SpawnViaSpawn && events[i].Event == proto.SpawnEventStarted {
			started = &events[i]
		}
	}
	alive, trusted := spawnShell(c.env, started)
	if !trusted || !alive {
		return
	}
	descendant := false
	pid := c.env.getppid()
	for range maxAncestors {
		if pid <= 1 {
			break
		}
		if pid == started.Shell {
			descendant = true
			break
		}
		stat, err := spawnStat(c.env, pid)
		if err != nil {
			break
		}
		pid = stat.Parent
	}
	if !descendant {
		return
	}
	if report != nil {
		if refiner, ok := parser.(turnRefiner); ok {
			refiner.RefineTurn(input, report)
			event.TurnID, event.Continues = report.TurnID, report.Continues
		}
	}
	if event.Phase == "" && !event.TurnEnd && (event.State == proto.StateRunning || event.State == proto.StateWaiting) && len(events) > 0 {
		last := events[len(events)-1]
		if last.Via == proto.SpawnViaHook && last.State == event.State {
			return
		}
	}
	event.E = spawnEventID()
	if event.E == "" {
		return
	}
	if report != nil && report.HasReply {
		event.Reply, event.Truncated = spawnHookReply(dir, event.E, report.Reply)
	}
	_ = spawnAppend(dir, event)
}

func spawnHookReply(dir *os.Root, id, text string) (bool, bool) {
	if err := dir.Mkdir(proto.SpawnRepliesDir, 0700); err != nil && !os.IsExist(err) {
		return false, false
	}
	replies, err := openCleanupRoot(dir, proto.SpawnRepliesDir)
	if err != nil {
		return false, false
	}
	defer replies.Close()
	reply, truncated := cutSpawnText(text, proto.MaxSpawnReplyBytes)
	if spawnAtomic(replies, id+".md", []byte(reply)) != nil {
		return false, false
	}
	return true, truncated
}

func (s *serveState) spawnSnapshot(ctx context.Context) (proto.TmuxSnapshot, error) {
	snap, err := s.tmux.snapshotWithScreens(ctx, true)
	if err != nil {
		return snap, err
	}
	s.fillSnapshotSteer(&snap)
	s.spawnMu.Lock()
	defer s.spawnMu.Unlock()
	if s.spawnProbes == nil {
		s.spawnProbes = map[string]spawnProbe{}
	}
	if s.spawnKnown == nil {
		s.spawnKnown = map[string]proto.SpawnMeta{}
	}
	index := s.spawnIndex()
	index.refresh(ctx, s.cli.env, s.spawnKnown, !s.spawnLoaded)
	s.spawnLoaded = s.spawnLoaded || index.unscanned == 0
	sessions := make(map[string]*proto.TmuxSession, len(snap.Sessions))
	for i := range snap.Sessions {
		session := &snap.Sessions[i]
		sessions[session.ID] = session
		if session.Spawn == nil {
			continue
		}
		id := session.Spawn.ID
		if _, known := s.spawnKnown[id]; known {
			continue
		}
		if dir, err := spawnDirectory(s.cli.env, id); err == nil {
			var meta proto.SpawnMeta
			if spawnJSON(dir, proto.SpawnMetaFile, &meta) && meta.ID == id {
				s.spawnKnown[id] = meta
			}
			dir.Close()
		}
	}
	var server spawnSnapshotServer
	if snap.Socket != "" && !index.overflow && index.unscanned == 0 {
		for _, entry := range index.rounds {
			meta := entry.meta
			parent := sessions[meta.Parent]
			if meta.Round > 0 && meta.ParentSocket == snap.Socket && parent != nil && !spawnRoundPresent(sessions[meta.TmuxID], meta, snap.Socket) {
				server = s.spawnCountServer(ctx, snap.Socket, parent)
				break
			}
		}
	}
	// Live children are always sampled. Rotate through offline leftovers so
	// even a large directory cannot fill a poll with round folds.
	var toProbe, offline []string
	for id, meta := range s.spawnKnown {
		if spawnRoundOpen(sessions[meta.TmuxID], meta, snap.Socket) {
			toProbe = append(toProbe, id)
		} else {
			offline = append(offline, id)
		}
	}
	slices.Sort(offline)
	start, exact := slices.BinarySearch(offline, index.lastOffline)
	if exact {
		start++
	}
	for i := range min(maxSnapshotOfflineSpawns, len(offline)) {
		id := offline[(start+i)%len(offline)]
		toProbe = append(toProbe, id)
		index.lastOffline = id
	}
	for _, id := range toProbe {
		if ctx.Err() != nil {
			break
		}
		meta := s.spawnKnown[id]
		dir, err := spawnDirectory(s.cli.env, meta.ID)
		if err != nil {
			delete(s.spawnKnown, meta.ID)
			delete(s.spawnProbes, meta.ID)
			s.forgetDelegation(meta.ID)
			continue
		}
		r := spawnEvaluate(s.cli.env, dir, meta, s.spawnProbes[meta.ID])
		s.spawnProbes[meta.ID] = r.Probe
		// Restricted readers use this only when they cannot trust /proc. Record
		// recovery to running too, so an earlier suspension cannot become sticky.
		if r.ProcState {
			processState, processReason := r.State, r.Reason
			if meta.Mode == proto.SpawnModeTUI {
				processState, processReason = r.ProcessState, r.ProcessReason
			}
			previous := proto.SpawnEvent{}
			for _, ev := range spawnEvents(dir) {
				if ev.Via == proto.SpawnViaServe && ev.Event == proto.SpawnEventState {
					previous = ev
				}
			}
			if previous.State != processState || previous.Reason != processReason {
				_ = spawnAppend(dir, proto.SpawnEvent{At: s.cli.env.now().UTC().Format(time.RFC3339Nano), Via: proto.SpawnViaServe, Event: proto.SpawnEventState, State: processState, Reason: processReason})
			}
		}
		session := sessions[meta.TmuxID]
		open := spawnRoundOpen(session, meta, snap.Socket)
		entry := index.rounds[id]
		if open {
			session.Spawn.State = r.State
			session.Spawn.Reason = r.Reason
			if meta.Round > 0 {
				at := s.annotateDelegation(dir, meta, session.Spawn)
				if entry != nil {
					entry.settledAt = at
				}
			}
		}
		closed := !open && !proto.SpawnRunning(r.State)
		waitingForDelegation := false
		if meta.Round > 0 && (closed || !open && server.matches(meta) && meta.ParentSocket == snap.Socket) {
			// The session is gone before a poll saw the round settle: take
			// the end snapshot once in-flight events have arrived (§7.8).
			var gone proto.TmuxSpawn
			at := s.annotateDelegation(dir, meta, &gone)
			if entry != nil && !at.IsZero() {
				entry.settledAt = at
			}
			closed = closed || !at.IsZero()
			waitingForDelegation = gone.Verdict == proto.VerdictWorking && !s.delegations[meta.ID].spawn.PinnedEnd
		}
		dir.Close()
		// Keep a closed round until its pending end snapshot has published so
		// a failed write can be retried even after the session has disappeared.
		if closed && !waitingForDelegation && !s.pendingEnd(meta.ID) {
			delete(s.spawnKnown, meta.ID)
			delete(s.spawnProbes, meta.ID)
			s.forgetDelegation(meta.ID)
		}
	}
	index.count(s.cli.env, snap.Socket, server, sessions)
	return snap, nil
}
