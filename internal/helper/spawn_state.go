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

// The only history is evidence of an empty children read, never a persisted
// verdict. Callers pass it back; evaluation does not mutate files or sleep.
type spawnProbe struct {
	EmptyAt    time.Time
	ShellStart string
}
type spawnOutcome struct {
	proto.SpawnJoinResult
	Probe      spawnProbe
	Restricted bool
	Error      string
	ProcState  bool
}
type spawnProcess struct {
	State, Start string
	Parent       int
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
	end := strings.LastIndexByte(string(b), ')')
	if end < 0 {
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
	return spawnProcess{State: fields[0], Start: fields[19], Parent: ppid}, nil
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
func spawnEvaluate(e Env, root *os.Root, meta proto.SpawnMeta, prior spawnProbe) spawnOutcome {
	r := spawnOutcome{SpawnJoinResult: proto.SpawnJoinResult{ID: meta.ID, Session: meta.Session, AgentSessionID: meta.Resume, Turn: 1}}
	var started *proto.SpawnEvent
	var served *proto.SpawnEvent
	suspended := false
	bound := false
	events := spawnEvents(root)
	for i := range events {
		ev := &events[i]
		switch {
		case ev.Via == proto.SpawnViaSpawn && ev.Event == proto.SpawnEventStarted:
			started = ev
		case ev.Via == proto.SpawnViaSpawn && ev.Event == proto.SpawnEventExited && ev.Suspended:
			suspended = true
		case ev.Via == proto.SpawnViaServe && ev.Event == proto.SpawnEventState:
			served = ev
		case ev.Via == proto.SpawnViaHook && ev.Event == "SessionStart" && ev.SessionID != "" && ev.Transcript != "":
			if !bound {
				r.AgentSessionID = ev.SessionID
				bound = true
			}
		}
	}
	result, truncated := spawnResult(root, meta.Kind)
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
		result, truncated = spawnResult(root, meta.Kind)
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
	if meta.Mode == proto.SpawnModeExec {
		r.ProcState = trusted
		return set(proto.SpawnStateRunning, "")
	}
	// TUI turn folding (rule 8) belongs to the next implementation phase.
	return set(proto.SpawnStateStarting, "")
}
