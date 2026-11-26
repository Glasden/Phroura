package helper

import (
	"errors"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

type resultOutcome struct {
	Reply, SessionID, Error string
	Interrupted, Failed     bool
}
type resultReader interface {
	agentAdapter
	ReadResult([]byte) resultOutcome
}

// Callers retain empty-children observations and bounded transcript probes.
// Evaluation returns the next probe; it never mutates files or sleeps.
type spawnProbe struct {
	EmptyAt           time.Time
	ShellStart        string
	TranscriptAt      time.Time
	TranscriptEvent   string // the last hook when it was read
	TranscriptOutcome turnOutcome
	TranscriptKnown   bool
	TranscriptGone    bool // read once more since the process went
}
type spawnOutcome struct {
	proto.SpawnJoinResult
	Probe                       spawnProbe
	Restricted                  bool
	Error                       string
	ProcessState, ProcessReason string
	ProcState                   bool
	ReplyE                      string
	BackgroundPending           bool
	QuietEvent                  string
}
type spawnProcess struct {
	Comm, State, Start string
	Parent             int
}

func spawnStat(e Env, pid int) (spawnProcess, error) {
	if e.ProcRoot == "" || pid <= 0 {
		return spawnProcess{}, os.ErrPermission
	}
	dir := path.Join(e.ProcRoot, strconv.Itoa(pid))
	b, err := readFileLimit(path.Join(dir, "stat"), maxStatSize)
	if err != nil {
		// A hidden/missing stat inside a still-visible process directory is not
		// evidence of process death (S7's covered /proc/<pid> case).
		if errors.Is(err, os.ErrNotExist) {
			if _, de := os.Stat(dir); de == nil {
				return spawnProcess{}, os.ErrPermission
			} else {
				return spawnProcess{}, de
			}
		}
		return spawnProcess{}, err
	}
	begin, end := strings.IndexByte(string(b), '('), strings.LastIndexByte(string(b), ')')
	if begin < 0 || end < begin {
		return spawnProcess{}, os.ErrInvalid
	}
	fields := strings.Fields(string(b[end+1:]))
	if len(fields) < 20 {
		return spawnProcess{}, os.ErrInvalid
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return spawnProcess{}, os.ErrInvalid
	}
	return spawnProcess{Comm: string(b[begin+1 : end]), State: fields[0], Start: fields[19], Parent: ppid}, nil
}

// spawnServerStart is the start time of the tmux server at pid, or "" when this
// process cannot see it: the pid comes from tmux, and a sandbox's PID namespace
// may show nothing or an unrelated process there.
func spawnServerStart(e Env, pid int) string {
	p, err := spawnStat(e, pid)
	if err != nil || !strings.HasPrefix(p.Comm, "tmux") {
		return ""
	}
	return p.Start
}
func spawnShell(e Env, start *proto.SpawnEvent) (alive, trusted bool) {
	if start == nil {
		return false, false
	}
	ns, err := os.Readlink(path.Join(e.ProcRoot, "self/ns/pid"))
	if e.ProcRoot == "" || err != nil || ns != start.PidNS || ns == "" {
		return false, false
	}
	p, err := spawnStat(e, start.Shell)
	if errors.Is(err, os.ErrNotExist) {
		return false, true
	}
	if err != nil {
		return false, false
	}
	return p.Start == start.ShellStart && p.State != "Z", true
}
func spawnChildren(e Env, shell int) (live, suspended, known bool) {
	// Include all threads' children; failing any read invalidates the empty
	// observation. The helper itself is a child and must not count at exited.
	tasks, err := os.ReadDir(path.Join(e.ProcRoot, strconv.Itoa(shell), "task"))
	if err != nil || len(tasks) == 0 {
		return false, false, false
	}
	read := false
	for _, task := range tasks {
		if _, err := strconv.Atoi(task.Name()); err != nil {
			continue
		}
		b, err := readFileLimit(path.Join(e.ProcRoot, strconv.Itoa(shell), "task", task.Name(), "children"), 64<<10)
		if err != nil || len(b) >= 64<<10 {
			return false, false, false
		}
		read = true
		for _, word := range strings.Fields(string(b)) {
			pid, err := strconv.Atoi(word)
			if err != nil {
				return false, false, false
			}
			p, err := spawnStat(e, pid)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return false, false, false
			}
			if p.State == "Z" {
				continue
			}
			live = true
			if p.State == "T" || p.State == "t" {
				suspended = true
			}
		}
	}
	return live, suspended, read
}

// maxSpawnErrorBytes bounds the text of a failed result on stderr.
const maxSpawnErrorBytes = 4 << 10

// cutSpawnText cuts s to at most limit bytes, on a character's start.
func cutSpawnText(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit], true
}

// spawnResult reads result.md and what it means. Cut before an adapter reads
// it, a long envelope would not parse: its verdict would be lost, and an
// interrupted child would read as a success with a piece of JSON for a reply.
func spawnResult(root *os.Root, kind string) (resultOutcome, bool) {
	reader, interprets := lookupAdapter(kind).(resultReader)
	limit := proto.MaxSpawnReplyBytes
	if interprets {
		limit = proto.MaxSpawnResultBytes
	}
	b, err := spawnRead(root, proto.SpawnResultFile, int64(limit)+1)
	if err != nil {
		return resultOutcome{}, false
	}
	if interprets && len(b) > limit {
		return resultOutcome{Failed: true, Error: "the result file is too large to read"}, false
	}
	out := resultOutcome{Reply: string(b)}
	if interprets {
		out = reader.ReadResult(b)
	}
	var truncated bool
	out.Reply, truncated = cutSpawnText(out.Reply, proto.MaxSpawnReplyBytes)
	out.Error, _ = cutSpawnText(out.Error, maxSpawnErrorBytes)
	return out, truncated
}
func spawnEvaluateProcess(e Env, root *os.Root, meta proto.SpawnMeta, prior spawnProbe, events []proto.SpawnEvent) spawnOutcome {
	r := spawnOutcome{SpawnJoinResult: proto.SpawnJoinResult{ID: meta.ID, Session: meta.Session, AgentSessionID: meta.Resume, Turn: 1}}
	var started *proto.SpawnEvent
	var served *proto.SpawnEvent
	suspended := false
	bound := false
	for i := range events {
		ev := &events[i]
		switch {
		case ev.Via == proto.SpawnViaSpawn && ev.Event == proto.SpawnEventStarted:
			started = ev
		case ev.Via == proto.SpawnViaSpawn && ev.Event == proto.SpawnEventExited && ev.Suspended:
			suspended = true
		case ev.Via == proto.SpawnViaServe && ev.Event == proto.SpawnEventState:
			served = ev
		case meta.Mode == proto.SpawnModeExec && ev.Via == proto.SpawnViaHook && ev.Event == "SessionStart" && ev.SessionID != "" && ev.Transcript != "":
			if !bound {
				r.AgentSessionID = ev.SessionID
				bound = true
			}
		}
	}
	var result resultOutcome
	var truncated bool
	if meta.Mode == proto.SpawnModeExec {
		result, truncated = spawnResult(root, meta.Kind)
	}
	r.Reply = result.Reply
	r.ReplyTruncated = truncated
	r.Error = result.Error
	if result.SessionID != "" {
		r.AgentSessionID = result.SessionID
	}
	alive, trusted := spawnShell(e, started)
	r.Restricted = started != nil && !trusted
	set := func(state, reason string) spawnOutcome { r.State = state; r.Reason = reason; return r }
	exited := func(code *int) spawnOutcome {
		if meta.Mode == proto.SpawnModeExec {
			result, truncated = spawnResult(root, meta.Kind)
		}
		r.Reply, r.ReplyTruncated, r.Error = result.Reply, truncated, result.Error
		if result.SessionID != "" {
			r.AgentSessionID = result.SessionID
		}
		if code != nil && *code == 130 || meta.Mode == proto.SpawnModeExec && result.Interrupted {
			return set(proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted)
		}
		if code != nil && (*code == 129 || *code == 143) && trusted && !alive {
			r.ProcState = true
			return set(proto.SpawnStateClosed, proto.SpawnReasonSessionClosed)
		}
		if code != nil && (*code == 129 || *code == 143) && !trusted && served != nil && served.State == proto.SpawnStateClosed {
			return set(proto.SpawnStateClosed, proto.SpawnReasonSessionClosed)
		}
		reason := ""
		if meta.Mode != proto.SpawnModeExec {
			reason = proto.SpawnReasonChildExited
		} else if result.Failed || code != nil && *code != 0 {
			reason = proto.SpawnReasonChildError
		}
		return set(proto.SpawnStateExited, reason)
	}
	var exit proto.SpawnExit
	if spawnJSON(root, proto.SpawnExitFile, &exit) {
		return exited(&exit.Code)
	}
	if started != nil && trusted && !alive {
		r.ProcState = true
		return set(proto.SpawnStateClosed, proto.SpawnReasonSessionClosed)
	}
	var stopped bool
	if started != nil && trusted && alive {
		live, stop, known := spawnChildren(e, started.Shell)
		stopped = stop
		if known && !live {
			if prior.ShellStart == started.ShellStart && !prior.EmptyAt.IsZero() && e.now().Sub(prior.EmptyAt) >= time.Second {
				r.Probe = prior
				// Re-read rules 1 and 2 after the second children observation.
				alive, trusted = spawnShell(e, started)
				r.Restricted = !trusted
				if spawnJSON(root, proto.SpawnExitFile, &exit) {
					return exited(&exit.Code)
				}
				if trusted && !alive {
					r.ProcState = true
					return set(proto.SpawnStateClosed, proto.SpawnReasonSessionClosed)
				}
				if trusted {
					r.ProcState = true
					if suspended {
						return exited(nil)
					}
					return set(proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted)
				}
			} else {
				r.Probe = spawnProbe{EmptyAt: e.now(), ShellStart: started.ShellStart}
				if prior.ShellStart == started.ShellStart && !prior.EmptyAt.IsZero() {
					r.Probe = prior
				}
			}
		}
	}
	if r.Restricted && served != nil {
		if meta.Mode == proto.SpawnModeTUI && (served.State == proto.SpawnStateIdle || served.State == proto.SpawnStateWaiting || served.State == proto.SpawnStateStarting || served.State == proto.SpawnStateFailed) {
			served = nil
		}
	}
	if r.Restricted && served != nil {
		switch served.State {
		case proto.SpawnStateStarting, proto.SpawnStateRunning, proto.SpawnStateWaiting, proto.SpawnStateExited, proto.SpawnStateInterrupted, proto.SpawnStateClosed, proto.SpawnStateFailed:
			r.State = served.State
			r.Reason = served.Reason
			return r
		}
	}
	if started == nil {
		created, _ := time.Parse(time.RFC3339, meta.Created)
		if !created.IsZero() && e.now().Sub(created) >= 30*time.Second {
			return set(proto.SpawnStateFailed, proto.SpawnReasonLaunchFailed)
		}
		return set(proto.SpawnStateStarting, "")
	}
	if stopped {
		r.ProcState = true
		return set(proto.SpawnStateRunning, proto.SpawnReasonSuspended)
	}
	r.ProcState = trusted
	return set(proto.SpawnStateRunning, "")
}

// target == 0 observes the latest turn for snapshots/children/cleanup. A join
// uses a positive target and delivers its conclusion before process verdicts.
func spawnEvaluate(e Env, root *os.Root, meta proto.SpawnMeta, prior spawnProbe) spawnOutcome {
	return spawnEvaluateTurn(e, root, meta, prior, 0)
}
func spawnEvaluateTurn(e Env, root *os.Root, meta proto.SpawnMeta, prior spawnProbe, target int) spawnOutcome {
	var events []proto.SpawnEvent
	if meta.Mode == proto.SpawnModeTUI {
		events = spawnAllEvents(root)
	} else {
		events = spawnEvents(root)
	}
	return spawnEvaluateTurnEvents(e, root, meta, prior, target, events, false)
}

func spawnEvaluateTurnEvents(e Env, root *os.Root, meta proto.SpawnMeta, prior spawnProbe, target int, events []proto.SpawnEvent, delegate bool) spawnOutcome {
	var fold spawnFold
	if meta.Mode == proto.SpawnModeTUI {
		fold = foldSpawnTurnEvents(events, delegate)
	}
	// A concluded target is delivered without consulting /proc at all. This
	// also keeps offline/sandbox joins independent of process visibility.
	if meta.Mode == proto.SpawnModeTUI && target > 0 {
		pending := spawnOutcome{SpawnJoinResult: proto.SpawnJoinResult{ID: meta.ID, Session: meta.Session, AgentSessionID: meta.Resume, State: proto.SpawnStateRunning}, Probe: prior}
		pending = spawnEvaluateTUI(e, root, meta, prior, target, events, fold, pending, delegate)
		if pending.State == proto.SpawnStateIdle || pending.State == proto.SpawnStateInterrupted {
			return pending
		}
		prior = pending.Probe
	}
	r := spawnEvaluateProcess(e, root, meta, prior, events)
	if meta.Mode != proto.SpawnModeTUI {
		return r
	}
	return spawnEvaluateTUI(e, root, meta, prior, target, events, fold, r, delegate)
}
func spawnEvaluateTUI(e Env, root *os.Root, meta proto.SpawnMeta, prior spawnProbe, target int, events []proto.SpawnEvent, fold spawnFold, r spawnOutcome, delegate bool) spawnOutcome {
	r.ProcessState, r.ProcessReason = r.State, r.Reason
	// The process probe and transcript cache have independent invalidation rules.
	r.Probe.TranscriptAt, r.Probe.TranscriptEvent = prior.TranscriptAt, prior.TranscriptEvent
	r.Probe.TranscriptOutcome, r.Probe.TranscriptKnown, r.Probe.TranscriptGone = prior.TranscriptOutcome, prior.TranscriptKnown, prior.TranscriptGone
	if fold.Transcript != "" {
		r.AgentSessionID = fold.SessionID
	}
	if target == 0 && (r.State == proto.SpawnStateStarting || r.State == proto.SpawnStateFailed) {
		return r
	}
	reader, _ := lookupAdapter(meta.Kind).(turnReporter)
	gone := r.State == proto.SpawnStateExited || r.State == proto.SpawnStateClosed || r.State == proto.SpawnStateInterrupted
	number := target
	if number == 0 {
		number = len(fold.Turns)
	}
	r.Turn = number
	if number > 0 && number <= len(fold.Turns) {
		t := &fold.Turns[number-1]
		latest := number == len(fold.Turns)
		var state, reason, errText string
		var background bool
		if delegate {
			r.Subagents = t.delegation.subagentsAtReply()
		}
		if delegate && (!t.delegation.endAt.IsZero() || t.Interrupted) {
			r = evaluateDelegationHookTurn(e.now(), root, fold, t, latest, gone || r.State == proto.SpawnStateFailed, reader, r)
			if r.State == proto.SpawnStateIdle || r.State == proto.SpawnStateInterrupted {
				return r
			}
		} else {
			state, reason, r.Reply, errText, background = spawnTurnConclusion(e.now(), fold, t, latest, gone, reader, &r.Probe)
		}
		if state != "" {
			r.Background, r.Error = background, errText
			if !delegate {
				r.Subagents = t.Subagents
			}
			if target > 0 && t.ReplyE != "" {
				r = spawnReadTurnReply(root, t, r)
			}
			if target > 0 && r.Reply == "" && reason == "" && latest && reader != nil {
				if reply, ok := reader.ReplyFromTranscript(fold.Transcript, t.lastID()); ok {
					r.Reply = reply
				}
			}
			var truncated bool
			r.Reply, truncated = cutSpawnText(r.Reply, proto.MaxSpawnReplyBytes)
			r.ReplyTruncated = r.ReplyTruncated || truncated
			r.Error, _ = cutSpawnText(r.Error, maxSpawnErrorBytes)
			if target > 0 {
				r.State, r.Reason = state, reason
				return r
			}
			// Latest snapshots retain process rule precedence. A normal exit can
			// carry a completed turn, while signal exceptions retain their meaning.
			if r.State == proto.SpawnStateExited {
				r.Reason = ""
				if reason == proto.SpawnReasonTurnFailed {
					r.Reason = reason
				}
				return r
			}
			if gone || r.State == proto.SpawnStateFailed || r.Reason == proto.SpawnReasonSuspended {
				return r
			}
			r.State, r.Reason = state, reason
			return r
		}
		if !gone && r.State != proto.SpawnStateFailed && r.Reason != proto.SpawnReasonSuspended {
			r.State, r.Reason = t.State, ""
			if (!delegate && (!t.EndAt.IsZero() || !t.BgAt.IsZero())) ||
				(delegate && !t.delegation.endAt.IsZero() && !t.delegation.active) {
				r.State = proto.SpawnStateRunning
			}
		}
	} else {
		if target > 1 && gone {
			r.Reason = proto.SpawnReasonNotFound
			return r
		}
		if !gone && r.State != proto.SpawnStateFailed && r.Reason != proto.SpawnReasonSuspended {
			r.State, r.Reason = proto.SpawnStateRunning, ""
			if number <= 1 {
				r.State = proto.SpawnStateStarting
				for _, ev := range events {
					if ev.Via == proto.SpawnViaSpawn && ev.Event == proto.SpawnEventStarted && !spawnEventTime(ev).IsZero() && e.now().Sub(spawnEventTime(ev)) >= 60*time.Second {
						r.Reason = proto.SpawnReasonNoSignal
					}
				}
			}
		}
	}
	return r
}

func spawnReadTurnReply(root *os.Root, t *spawnTurn, r spawnOutcome) spawnOutcome {
	// E is untrusted file content. Only generated IDs can name a reply.
	if len(t.ReplyE) > 64 || !spawnHexID(t.ReplyE) {
		return r
	}
	replies, err := openCleanupRoot(root, proto.SpawnRepliesDir)
	if err != nil {
		return r
	}
	defer replies.Close()
	b, err := spawnRead(replies, t.ReplyE+".md", proto.MaxSpawnReplyBytes+1)
	if err == nil {
		r.ReplyE = t.ReplyE
		r.Reply, r.ReplyTruncated = cutSpawnText(string(b), proto.MaxSpawnReplyBytes)
		r.ReplyTruncated = r.ReplyTruncated || t.Truncated
	}
	return r
}
func spawnHexID(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return s != ""
}

// transcriptStands says whether the last read of the transcript can be concluded
// from: it was made once the outcome's quiet had passed, since the last hook and
// since what it rests on was written. What an earlier read found may be overtaken.
func (p spawnProbe) transcriptStands(lastHook time.Time) bool {
	since := p.TranscriptOutcome.Since
	if since.Before(lastHook) {
		since = lastHook
	}
	return p.TranscriptKnown && p.TranscriptAt.Sub(since) >= p.TranscriptOutcome.MinQuiet
}

func spawnTurnConclusion(now time.Time, f spawnFold, t *spawnTurn, latest, gone bool, reader turnReporter, probe *spawnProbe) (state, reason, reply, errText string, background bool) {
	if t.Interrupted {
		return proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted, "", "", false
	}
	quiet := now.Sub(f.LastAt)
	settled := !latest || gone || now.Sub(t.SettleFrom) >= time.Second
	if !t.BgAt.IsZero() && t.EndAt.IsZero() {
		if !latest || gone || now.Sub(t.BgAt) >= 60*time.Second {
			return proto.SpawnStateIdle, "", "", "", true
		}
		return "", "", "", "", false
	}
	if !t.EndAt.IsZero() {
		if settled {
			if t.Failed && t.ReplyE == "" {
				return proto.SpawnStateIdle, proto.SpawnReasonTurnFailed, "", t.Error, t.Background
			}
			return proto.SpawnStateIdle, "", "", "", t.Background
		}
		return "", "", "", "", false
	}
	if reader == nil {
		if !latest {
			return proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted, "", "", false
		}
		return "", "", "", "", false
	}
	if !latest || gone || quiet >= 5*time.Second {
		// A hook since the read, whatever time it gives: what was read may be the
		// last turn's.
		if probe.TranscriptEvent != f.LastE {
			probe.TranscriptAt, probe.TranscriptKnown, probe.TranscriptGone = time.Time{}, false, false
			probe.TranscriptEvent = f.LastE
		}
		// Every 5 seconds, even after a conclusion: a Stop hook of the user's can run
		// past the quiet and hold the turn, and a serve that has been up all along
		// must not say otherwise than a join just started. After the process went, one
		// last look: the transcript cannot change any more, and a session left open
		// must not cost a read a poll.
		due := probe.TranscriptAt.IsZero() || !probe.TranscriptGone && now.Sub(probe.TranscriptAt) >= 5*time.Second
		if !latest || gone && !probe.TranscriptGone || due {
			probe.TranscriptAt, probe.TranscriptGone = now, gone
			probe.TranscriptOutcome, probe.TranscriptKnown = turnOutcome{}, false
			// Without an ID an adapter can only read the end of the transcript,
			// which by now is a later turn's.
			if id := t.lastID(); latest || id != "" {
				probe.TranscriptOutcome, probe.TranscriptKnown = reader.OutcomeFromTranscript(f.Transcript, id)
			}
		}
		out := probe.TranscriptOutcome
		if probe.TranscriptKnown && (!latest || gone || probe.transcriptStands(f.LastAt)) {
			switch {
			case out.Interrupted:
				return proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted, "", "", false
			case out.Failed:
				return proto.SpawnStateIdle, proto.SpawnReasonTurnFailed, "", out.Error, false
			case out.Ended:
				return proto.SpawnStateIdle, "", out.Reply, "", false
			}
		}
		if !latest {
			return proto.SpawnStateInterrupted, proto.SpawnReasonInterrupted, "", "", false
		}
	}
	return "", "", "", "", false
}
