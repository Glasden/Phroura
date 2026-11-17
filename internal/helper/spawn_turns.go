package helper

import (
	"time"

	"phroura/internal/proto"
)

type spawnLauncher interface {
	agentAdapter
	// promptFile is already-quoted shell text expanding to the prompt path.
	SpawnWords(promptFile string) []string
}
type turnReport struct {
	Event, Phase                           string
	TurnID, AgentID, SessionID, Transcript string
	BgWork, Continues, Failed, Fallback    bool
	Error, Reply                           string
	HasReply                               bool
}
type turnOutcome struct {
	Ended, Interrupted, Failed bool
	Reply, Error               string
	// MinQuiet is how long the hooks and Since must have been silent for this to
	// stand. Since is when what it rests on was written, if the adapter knows.
	MinQuiet time.Duration
	Since    time.Time
}
type turnReporter interface {
	agentAdapter
	ParseTurn(src hookSource, input []byte) (*turnReport, error)
	ReplyFromTranscript(path, turnID string) (string, bool)
	OutcomeFromTranscript(path, turnID string) (turnOutcome, bool)
}

// turnRefiner optionally completes a spawned child's turn report from the
// agent's own files (ADR-0065). recordSpawnHook calls it in tui mode only,
// after every guard has passed and right before the event is written.
type turnRefiner interface {
	turnReporter
	RefineTurn(input []byte, r *turnReport)
}

type spawnTurn struct {
	Number                           int
	TurnIDs                          []string
	State                            string
	EndAt, BgAt                      time.Time
	Interrupted, Failed              bool
	Error                            string
	ReplyE                           string
	Truncated, Subagents, Background bool
	// SettleFrom is the last event in the second after the turn's end. Once that
	// second has passed quietly it stops moving: an event much later, such as an
	// agent's idle reminder, no longer reopens the question (§6.12).
	SettleFrom time.Time
	subagents  map[string]int
}

// lastID is the turn's most recent native ID: a continued turn has several, and an
// earlier one's end in the transcript is not this turn's.
func (t *spawnTurn) lastID() string {
	if len(t.TurnIDs) == 0 {
		return ""
	}
	return t.TurnIDs[len(t.TurnIDs)-1]
}

type spawnFold struct {
	Turns                        []spawnTurn
	SessionID, Transcript, LastE string
	LastAt                       time.Time
}

func spawnEventTime(e proto.SpawnEvent) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, e.At)
	return t
}

// Folding is independent of native hook event names and process inspection.
func foldSpawnTurns(events []proto.SpawnEvent) spawnFold {
	var f spawnFold
	owners := map[string]int{}
	// The latest turn with background work: a continuation is its, whatever has
	// become of that turn since.
	bgTurn := -1
	bound := false
	for _, e := range events {
		if e.Via != proto.SpawnViaHook {
			continue
		}
		if !bound {
			if e.Transcript == "" {
				continue
			}
			f.SessionID, f.Transcript, bound = e.SessionID, e.Transcript, true
		}
		if e.SessionID != f.SessionID {
			continue
		}
		// Lines are not in time's order when hooks write at once, and a time that
		// does not parse is no time: neither may reopen what has settled.
		if at := spawnEventTime(e); at.After(f.LastAt) {
			f.LastAt = at
		}
		f.LastE = e.E
		current := len(f.Turns) - 1
		owner := current
		if current >= 0 {
			if t := &f.Turns[current]; !t.SettleFrom.IsZero() && f.LastAt.Sub(t.SettleFrom) < time.Second {
				t.SettleFrom = f.LastAt
			}
		}
		known, owned := owners[e.TurnID]
		switch {
		case owned:
			// Its turn, wherever that has got to. A start told twice is one turn.
			owner = known
		case e.Phase == proto.SpawnPhaseStart:
			if !e.Continues {
				if current >= 0 {
					if t := &f.Turns[current]; t.EndAt.IsZero() && !t.BgAt.IsZero() {
						t.EndAt, t.Background = f.LastAt, true
					}
				}
				f.Turns = append(f.Turns, spawnTurn{Number: len(f.Turns) + 1, State: proto.SpawnStateRunning, subagents: map[string]int{}})
				owner = len(f.Turns) - 1
			} else if bgTurn >= 0 {
				owner = bgTurn
			}
			if owner >= 0 && e.TurnID != "" {
				f.Turns[owner].TurnIDs = append(f.Turns[owner].TurnIDs, e.TurnID)
				owners[e.TurnID] = owner
			}
		case e.TurnEnd && e.TurnID != "" && current >= 0 && len(f.Turns[current].TurnIDs) > 0:
			// The end of a turn whose start never reached the file. Its reply is
			// another task's.
			continue
		}
		if owner < 0 {
			continue
		}
		t := &f.Turns[owner]
		switch e.Phase {
		case proto.SpawnPhaseSubagentStart:
			if e.AgentID != "" && t.EndAt.IsZero() {
				t.subagents[e.AgentID]++
			}
		case proto.SpawnPhaseSubagentStop:
			if t.subagents[e.AgentID] > 0 {
				t.subagents[e.AgentID]--
			}
		case proto.SpawnPhaseInterrupt:
			if t.EndAt.IsZero() {
				t.Interrupted = true
			}
		}
		if e.TurnEnd {
			if e.Reply && (!e.Fallback || t.ReplyE == "") {
				t.ReplyE, t.Truncated = e.E, e.Truncated
			}
			if !e.Fallback {
				t.Failed = e.Failed && t.ReplyE == ""
				t.Error = ""
				if t.Failed {
					t.Error = e.Error
				}
			}
			if e.Reply {
				t.Interrupted = false
			}
			// As of the Stop. A notify comes after it, and speaks only for a turn
			// that has none.
			if !e.Fallback || t.EndAt.IsZero() {
				t.Subagents = false
				for _, n := range t.subagents {
					if n > 0 {
						t.Subagents = true
					}
				}
			}
			if e.BgWork {
				bgTurn = max(bgTurn, owner)
				if t.BgAt.IsZero() {
					t.BgAt = f.LastAt
				}
			} else {
				if t.EndAt.IsZero() {
					t.EndAt = f.LastAt
				}
				t.SettleFrom = f.LastAt
				t.Background = false
			}
		} else if e.State == proto.SpawnStateRunning || e.State == proto.SpawnStateWaiting {
			t.State = e.State
			// Work of its own since the end: a Stop hook of the user's held the turn and
			// it carries on, to another end. Nothing that end said stands any more. A
			// line from before it is one that lost the race to the file: no work since.
			if owner == len(f.Turns)-1 && !t.EndAt.IsZero() && spawnEventTime(e).After(t.EndAt) && e.Phase == "" && e.AgentID == "" && (owned || len(t.TurnIDs) == 0) {
				*t = spawnTurn{Number: t.Number, TurnIDs: t.TurnIDs, State: t.State, subagents: t.subagents}
			}
		}
	}
	return f
}
