package helper

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// Different launch words and native event names catch brand assumptions in core.
type fakeTurnAgent struct {
	outcome *turnOutcome
	calls   *int
	reply   *string
	asked   *string
}

func (fakeTurnAgent) Kind() string                    { return "fakeagent" }
func (fakeTurnAgent) SpawnWords(file string) []string { return []string{"--task-file", file} }
func (fakeTurnAgent) HookSource(args []string) hookSource {
	if len(args) > 0 {
		return hookLastArg
	}
	return hookStdin
}
func (fakeTurnAgent) HookEvents(hookSource) []hookEvent { return nil }
func (a fakeTurnAgent) ParseTurn(_ hookSource, input []byte) (*turnReport, error) {
	var r turnReport
	if err := json.Unmarshal(input, &r); err != nil {
		return nil, err
	}
	return &r, nil
}
func (a fakeTurnAgent) ParseHook(_ hookSource, input []byte) (*proto.SessionStatusParams, error) {
	var r turnReport
	if err := json.Unmarshal(input, &r); err != nil {
		return nil, err
	}
	p := &proto.SessionStatusParams{Agent: &proto.StatusAgent{SessionID: r.SessionID, TranscriptPath: r.Transcript}}
	switch r.Event {
	case "turn_open", "tool_done":
		p.State = proto.StateRunning
	case "approval":
		p.State = proto.StateWaiting
	case "turn_done":
		p.State, p.TurnEnd = proto.StateIdle, true
	default:
		return nil, nil
	}
	return p, nil
}
func (a fakeTurnAgent) ReplyFromTranscript(_, turnID string) (string, bool) {
	if a.asked != nil {
		*a.asked = turnID
	}
	if a.reply != nil {
		return *a.reply, *a.reply != ""
	}
	return "", false
}
func (a fakeTurnAgent) OutcomeFromTranscript(_, turnID string) (turnOutcome, bool) {
	if a.calls != nil {
		*a.calls++
	}
	if a.asked != nil {
		*a.asked = turnID
	}
	if a.outcome != nil {
		return *a.outcome, a.outcome.Ended || a.outcome.Interrupted || a.outcome.Failed
	}
	return turnOutcome{}, false
}
func registerFakeTurnAgent(t *testing.T, a fakeTurnAgent) {
	t.Helper()
	oldAdapters, oldSpecs := agentAdapters, proto.Agents
	agentAdapters = append(append([]agentAdapter{}, oldAdapters...), a)
	proto.Agents = append(append([]proto.AgentSpec{}, oldSpecs...), proto.AgentSpec{Kind: a.Kind(), Spawn: true, Hooks: true})
	t.Cleanup(func() { agentAdapters, proto.Agents = oldAdapters, oldSpecs })
}
func turnEvent(phase, turn string) proto.SpawnEvent {
	e := proto.SpawnEvent{E: spawnEventID(), At: "2026-11-04T10:00:00Z", Via: proto.SpawnViaHook, Event: "turn_open", SessionID: "child", Transcript: "/not-read/transcript", Phase: phase, TurnID: turn, State: proto.StateRunning}
	if phase == "" {
		e.Event, e.State, e.TurnEnd = "turn_done", proto.StateIdle, true
	}
	return e
}
func turnReply(id string) proto.SpawnEvent { e := turnEvent("", id); e.Reply = true; return e }

// turnWork is an event of a turn at work, that is neither its start nor its end.
func turnWork(state, id string) proto.SpawnEvent {
	e := turnEvent("", id)
	e.Event, e.State, e.TurnEnd = "tool_done", state, false
	e.At = "2026-11-04T10:00:01Z"
	return e
}

// stamped is the event, written at that time.
func stamped(e proto.SpawnEvent, at string) proto.SpawnEvent {
	e.At = at
	return e
}
func TestFoldSpawnTurns(t *testing.T) {
	start := turnEvent(proto.SpawnPhaseStart, "t1")
	done := turnReply("t1")
	bg := done
	bg.BgWork = true
	fallback := done
	fallback.Fallback, fallback.E = true, spawnEventID()
	start2 := turnEvent(proto.SpawnPhaseStart, "t2")
	continued := start2
	continued.TurnID = "t3"
	continued.Continues = true
	continuedAgain := continued
	continuedAgain.TurnID = "t4"
	lastOfSecond := turnReply("t4")
	stoppedInBackground := func(id string) proto.SpawnEvent {
		e := turnReply(id)
		e.BgWork = true
		return e
	}
	failed := turnEvent("", "t1")
	failed.Failed, failed.Error = true, "API failed"
	interrupt := turnEvent(proto.SpawnPhaseInterrupt, "t1")
	substart := turnEvent(proto.SpawnPhaseSubagentStart, "t1")
	substart.AgentID = "a"
	substop := substart
	substop.Phase = proto.SpawnPhaseSubagentStop
	emptyNotify := turnEvent("", "t1")
	emptyNotify.Fallback = true
	second := turnReply("t1")
	subagentWaiting := turnWork(proto.StateWaiting, "t1")
	subagentWaiting.AgentID = "a"
	for _, tc := range []struct {
		name   string
		events []proto.SpawnEvent
		check  func(*testing.T, spawnFold)
	}{
		{"binding ignores notify before hook", []proto.SpawnEvent{{Via: "hook", Event: "notify", TurnEnd: true, Reply: true, SessionID: "title"}, start, done}, func(t *testing.T, f spawnFold) {
			if f.SessionID != "child" || len(f.Turns) != 1 || f.Turns[0].ReplyE != done.E {
				t.Fatal(f)
			}
		}},
		{"other session ignored", []proto.SpawnEvent{start, {Via: "hook", Phase: "start", SessionID: "other", Transcript: "/other"}, done}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 1 || f.Transcript != start.Transcript || f.LastE != done.E {
				t.Fatal(f)
			}
		}},
		{"non hook ignored", []proto.SpawnEvent{{Via: "serve", Phase: "start", Transcript: "/x"}, {Via: "spawn", Phase: "start", Transcript: "/x"}}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 0 {
				t.Fatal(f)
			}
		}},
		{"end before first start ignored", []proto.SpawnEvent{done}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 0 {
				t.Fatal(f)
			}
		}},
		{"idle does not end or change turn", []proto.SpawnEvent{start, {Via: "hook", SessionID: "child", State: "idle"}}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].State != "running" || !f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"waiting then running", []proto.SpawnEvent{start, {Via: "hook", SessionID: "child", State: "waiting"}, {Via: "hook", SessionID: "child", State: "running"}}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].State != "running" {
				t.Fatal(f)
			}
		}},
		{"waiting", []proto.SpawnEvent{start, {Via: "hook", SessionID: "child", State: "waiting"}}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].State != "waiting" {
				t.Fatal(f)
			}
		}},
		{"reply replaces fallback", []proto.SpawnEvent{start, fallback, done}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].ReplyE != done.E {
				t.Fatal(f)
			}
		}},
		{"fallback only fills missing", []proto.SpawnEvent{start, done, fallback}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].ReplyE != done.E {
				t.Fatal(f)
			}
		}},
		{"background waits", []proto.SpawnEvent{start, bg}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].BgAt.IsZero() || !f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"continues targets background", []proto.SpawnEvent{start, bg, start2, continued}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 2 || len(f.Turns[0].TurnIDs) != 2 || !f.Turns[0].Background {
				t.Fatal(f)
			}
		}},
		{"continues the later of two with background work", []proto.SpawnEvent{start, bg, start2, stoppedInBackground("t2"), bg, continued}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 2 || len(f.Turns[0].TurnIDs) != 1 || len(f.Turns[1].TurnIDs) != 2 {
				t.Fatal(f)
			}
		}},
		{"continues a turn reopened since, not an earlier one", []proto.SpawnEvent{
			start, bg, start2, stoppedInBackground("t2"), continued, stamped(turnReply("t3"), "2026-11-04T10:00:00Z"),
			turnWork(proto.StateRunning, "t3"), stamped(turnReply("t3"), "2026-11-04T10:00:02Z"),
			stamped(continuedAgain, "2026-11-04T10:00:03Z"), stamped(lastOfSecond, "2026-11-04T10:00:04Z"),
		}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 2 || f.Turns[0].ReplyE != bg.E || f.Turns[1].ReplyE != lastOfSecond.E || len(f.Turns[1].TurnIDs) != 3 {
				t.Fatal(f)
			}
		}},
		{"continues current", []proto.SpawnEvent{start, continued}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 1 || len(f.Turns[0].TurnIDs) != 2 {
				t.Fatal(f)
			}
		}},
		{"continued end closes original", []proto.SpawnEvent{start, bg, continued, turnReply("t3")}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 1 || f.Turns[0].EndAt.IsZero() || f.Turns[0].Background {
				t.Fatal(f)
			}
		}},
		{"turn ids keep replies separate", []proto.SpawnEvent{start, done, start2, turnReply("t2"), done}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].ReplyE != done.E || f.Turns[1].ReplyE == done.E {
				t.Fatal(f)
			}
		}},
		{"another turn's end does not end this one", []proto.SpawnEvent{start, turnReply("lost")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].ReplyE != "" || !f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"another turn's end does not replace the reply", []proto.SpawnEvent{start, done, turnReply("lost")}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 1 || f.Turns[0].ReplyE != done.E {
				t.Fatal(f)
			}
		}},
		{"a turn without ids takes any end", []proto.SpawnEvent{turnEvent(proto.SpawnPhaseStart, ""), turnReply("t1")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].ReplyE == "" {
				t.Fatal(f)
			}
		}},
		{"no id uses current", []proto.SpawnEvent{start, turnReply("")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].ReplyE == "" {
				t.Fatal(f)
			}
		}},
		{"repeated start is one turn", []proto.SpawnEvent{start, start, done}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 1 || f.Turns[0].ReplyE != done.E || len(f.Turns[0].TurnIDs) != 1 {
				t.Fatal(f)
			}
		}},
		{"repeated start of an earlier turn takes nothing over", []proto.SpawnEvent{start, done, start2, start, turnReply("t2")}, func(t *testing.T, f spawnFold) {
			if len(f.Turns) != 2 || f.Turns[1].ReplyE == "" || f.Turns[0].ReplyE != done.E {
				t.Fatal(f)
			}
		}},
		{"failure", []proto.SpawnEvent{start, failed}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Failed || f.Turns[0].Error != "API failed" {
				t.Fatal(f)
			}
		}},
		{"failure after reply", []proto.SpawnEvent{start, bg, failed}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Failed || f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"success clears failure", []proto.SpawnEvent{start, failed, done}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Failed || f.Turns[0].Error != "" {
				t.Fatal(f)
			}
		}},
		{"a new turn ends one waiting on background work", []proto.SpawnEvent{start, bg, start2}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() || !f.Turns[0].Background {
				t.Fatal(f)
			}
		}},
		{"a new turn leaves one with no end open", []proto.SpawnEvent{start, start2}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].EndAt.IsZero() || f.Turns[0].Background {
				t.Fatal(f)
			}
		}},
		{"a later stop takes background back", []proto.SpawnEvent{start, bg, start2, done}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Background {
				t.Fatal(f)
			}
		}},
		{"interrupt", []proto.SpawnEvent{start, interrupt}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Interrupted {
				t.Fatal(f)
			}
		}},
		{"interrupt after end ignored", []proto.SpawnEvent{start, done, interrupt}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Interrupted {
				t.Fatal(f)
			}
		}},
		{"reply supersedes interrupt", []proto.SpawnEvent{start, interrupt, done}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Interrupted {
				t.Fatal(f)
			}
		}},
		{"subagents outstanding at end", []proto.SpawnEvent{start, substart, done, substop}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Subagents {
				t.Fatal(f)
			}
		}},
		{"paired subagents", []proto.SpawnEvent{start, substart, substop, done}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Subagents {
				t.Fatal(f)
			}
		}},
		{"second stop recalculates subagents", []proto.SpawnEvent{start, substart, done, substop, done}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Subagents {
				t.Fatal(f)
			}
		}},
		{"subagent after the end is not this turn's", []proto.SpawnEvent{start, done, substart, done}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Subagents {
				t.Fatal(f)
			}
		}},
		{"subagent stop ahead of its start", []proto.SpawnEvent{start, substop, substart, done}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Subagents {
				t.Fatal(f)
			}
		}},
		{"work after the end reopens the turn", []proto.SpawnEvent{start, done, turnWork(proto.StateRunning, "t1")}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].EndAt.IsZero() || !f.Turns[0].SettleFrom.IsZero() || f.Turns[0].State != proto.StateRunning {
				t.Fatal(f)
			}
		}},
		{"and nothing the end said stands", []proto.SpawnEvent{start, substart, bg, second, turnWork(proto.StateRunning, "t1")}, func(t *testing.T, f spawnFold) {
			turn := f.Turns[0]
			if !turn.BgAt.IsZero() || turn.ReplyE != "" || turn.Truncated || turn.Subagents || turn.Number != 1 || len(turn.TurnIDs) != 1 {
				t.Fatal(f)
			}
		}},
		{"nor its failure", []proto.SpawnEvent{start, failed, turnWork(proto.StateRunning, "t1")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].Failed || f.Turns[0].Error != "" {
				t.Fatal(f)
			}
		}},
		{"a failure after the turn was reopened is a failure", []proto.SpawnEvent{start, done, turnWork(proto.StateRunning, "t1"), failed}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Failed || f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"a subagent still out counts at the next end", []proto.SpawnEvent{start, substart, done, turnWork(proto.StateRunning, "t1"), second}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Subagents {
				t.Fatal(f)
			}
		}},
		{"a line older than the end does not reopen", []proto.SpawnEvent{start, stamped(done, "2026-11-04T10:00:02Z"), turnWork(proto.StateRunning, "t1")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() || f.Turns[0].ReplyE != done.E {
				t.Fatal(f)
			}
		}},
		{"a line with no time does not reopen", []proto.SpawnEvent{start, done, stamped(turnWork(proto.StateRunning, "t1"), "not a time")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"a line as old as the end does not reopen", []proto.SpawnEvent{start, done, stamped(turnWork(proto.StateRunning, "t1"), done.At)}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"work while waiting on background keeps the wait and the reply", []proto.SpawnEvent{start, bg, turnWork(proto.StateRunning, "t1")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].BgAt.IsZero() || f.Turns[0].ReplyE != bg.E {
				t.Fatal(f)
			}
		}},
		{"and the next end closes it", []proto.SpawnEvent{start, done, turnWork(proto.StateWaiting, "t1"), second}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() || f.Turns[0].ReplyE != second.E {
				t.Fatal(f)
			}
		}},
		{"work of a turn without ids reopens it", []proto.SpawnEvent{turnEvent(proto.SpawnPhaseStart, ""), turnReply(""), turnWork(proto.StateRunning, "")}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"a subagent's work does not reopen", []proto.SpawnEvent{start, done, subagentWaiting}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"another turn's work does not reopen", []proto.SpawnEvent{start, done, turnWork(proto.StateRunning, "lost")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"work without an id does not reopen a turn with ids", []proto.SpawnEvent{start, done, turnWork(proto.StateRunning, "")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"a repeated start does not reopen", []proto.SpawnEvent{start, done, stamped(start, "2026-11-04T10:00:01Z")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"an earlier turn's work does not reopen it", []proto.SpawnEvent{start, done, start2, turnWork(proto.StateRunning, "t1")}, func(t *testing.T, f spawnFold) {
			if f.Turns[0].EndAt.IsZero() {
				t.Fatal(f)
			}
		}},
		{"a notify with nothing leaves a failure", []proto.SpawnEvent{start, failed, emptyNotify}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Failed {
				t.Fatal(f)
			}
		}},
		{"notify keeps what stop saw of subagents", []proto.SpawnEvent{start, substart, done, substop, fallback}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Subagents {
				t.Fatal(f)
			}
		}},
		{"notify speaks for a turn without stop", []proto.SpawnEvent{start, substart, fallback}, func(t *testing.T, f spawnFold) {
			if !f.Turns[0].Subagents {
				t.Fatal(f)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.check(t, foldSpawnTurns(tc.events)) })
	}
}

func tuiFixture(t *testing.T) (Env, *os.Root, proto.SpawnMeta, *time.Time) {
	t.Helper()
	e, d, m, now := spawnFixture(t)
	m.Mode, m.Kind = proto.SpawnModeTUI, "fakeagent"
	if err := spawnWriteJSON(d, proto.SpawnMetaFile, m); err != nil {
		t.Fatal(err)
	}
	spawnStarted(t, e, d)
	spawnFakeStat(t, e, 43, 42, "S", "101")
	spawnFakeChildren(t, e, "43")
	return e, d, m, now
}
func appendTurnEvents(t *testing.T, d *os.Root, es ...proto.SpawnEvent) {
	t.Helper()
	for _, ev := range es {
		if ev.Reply {
			if ok, _ := spawnHookReply(d, ev.E, "answer"); !ok {
				t.Fatal("reply write failed")
			}
		}
		if err := spawnAppend(d, ev); err != nil {
			t.Fatal(err)
		}
	}
}
func TestSpawnTUIStateAndJoinTable(t *testing.T) {
	backgroundStop := turnReply("t1")
	backgroundStop.BgWork = true
	oddReply := turnReply("t1")
	oddReply.E = "NOT-HEX"
	for _, tc := range []struct {
		name          string
		events        []proto.SpawnEvent
		age           time.Duration
		process       string
		target        int
		outcome       *turnOutcome
		state, reason string
		code          int
	}{
		{name: "first prompt pending", state: "starting", code: 5, target: 1},
		{name: "no signal", age: 60 * time.Second, state: "starting", reason: "no_signal", code: 5, target: 1},
		{name: "notify without transcript is no signal", events: []proto.SpawnEvent{{Via: "hook", Event: "notify", TurnEnd: true, Reply: true}}, age: 60 * time.Second, state: "starting", reason: "no_signal", code: 5, target: 1},
		{name: "running", events: []proto.SpawnEvent{turnEvent("start", "t1")}, state: "running", code: 5, target: 1},
		{name: "waiting", events: []proto.SpawnEvent{turnEvent("start", "t1"), {Via: "hook", SessionID: "child", State: "waiting", At: "2026-11-04T10:00:00Z"}}, state: "waiting", code: 5, target: 1},
		{name: "not settled", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1")}, age: 999 * time.Millisecond, state: "running", code: 5, target: 1},
		{name: "settled reply", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1")}, age: time.Second, state: "idle", code: 0, target: 1},
		{name: "no reply", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnEvent("", "t1")}, age: time.Second, state: "idle", code: 1, target: 1},
		{name: "done then exits", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1")}, process: "exit", state: "idle", code: 0, target: 1},
		{name: "done then closed", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1")}, process: "closed", state: "idle", code: 0, target: 1},
		{name: "snapshot done then exits", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1")}, process: "exit", state: "exited", code: 1},
		{name: "exit no conclusion", events: []proto.SpawnEvent{turnEvent("start", "t1")}, process: "exit", state: "exited", reason: "child_exited", code: 1, target: 1},
		{name: "closed no conclusion", events: []proto.SpawnEvent{turnEvent("start", "t1")}, process: "closed", state: "closed", reason: "session_closed", code: 4, target: 1},
		{name: "sigint no conclusion", events: []proto.SpawnEvent{turnEvent("start", "t1")}, process: "sigint", state: "interrupted", reason: "interrupted", code: 4, target: 1},
		{name: "future waits", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1")}, age: time.Second, state: "running", code: 5, target: 2},
		{name: "future missing on exit", events: []proto.SpawnEvent{turnEvent("start", "t1")}, process: "exit", state: "exited", reason: "not_found", code: 6, target: 2},
		{name: "future missing on close", process: "closed", state: "closed", reason: "not_found", code: 6, target: 2},
		{name: "superseded", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnEvent("start", "t2")}, state: "interrupted", reason: "interrupted", code: 4, target: 1},
		{name: "superseded transcript failure", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnEvent("start", "t2")}, outcome: &turnOutcome{Failed: true, Error: "failed API"}, state: "idle", reason: "turn_failed", code: 1, target: 1},
		{name: "superseded transcript end bypasses quiet", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnEvent("start", "t2")}, outcome: &turnOutcome{Ended: true, Reply: "transcript", MinQuiet: 30 * time.Second}, state: "idle", code: 0, target: 1},
		{name: "transcript quiet not reached", events: []proto.SpawnEvent{turnEvent("start", "t1")}, age: 4999 * time.Millisecond, outcome: &turnOutcome{Interrupted: true}, state: "running", code: 5, target: 1},
		{name: "transcript interrupt", events: []proto.SpawnEvent{turnEvent("start", "t1")}, age: 5 * time.Second, outcome: &turnOutcome{Interrupted: true}, state: "interrupted", reason: "interrupted", code: 4, target: 1},
		{name: "transcript end min quiet", events: []proto.SpawnEvent{turnEvent("start", "t1")}, age: 5 * time.Second, outcome: &turnOutcome{Ended: true, Reply: "transcript", MinQuiet: 30 * time.Second}, state: "running", code: 5, target: 1},
		{name: "transcript end quiet reached", events: []proto.SpawnEvent{turnEvent("start", "t1")}, age: 30 * time.Second, outcome: &turnOutcome{Ended: true, Reply: "transcript", MinQuiet: 30 * time.Second}, state: "idle", code: 0, target: 1},
		{name: "exit transcript no quiet", events: []proto.SpawnEvent{turnEvent("start", "t1")}, outcome: &turnOutcome{Ended: true, Reply: "transcript", MinQuiet: 30 * time.Second}, process: "exit", state: "idle", code: 0, target: 1},
		{name: "repeated start takes nothing over", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnEvent("start", "t1")}, state: "running", code: 5, target: 1},
		{name: "another turn's end ends nothing", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("lost")}, age: time.Second, state: "running", code: 5, target: 1},
		{name: "a new turn needs no settling", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1"), turnEvent("start", "t2")}, state: "idle", code: 0, target: 1},
		{name: "background, then exit", events: []proto.SpawnEvent{turnEvent("start", "t1"), backgroundStop}, process: "exit", state: "idle", code: 0, target: 1},
		{name: "background, then closed", events: []proto.SpawnEvent{turnEvent("start", "t1"), backgroundStop}, process: "closed", state: "idle", code: 0, target: 1},
		{name: "a reply no generated ID names", events: []proto.SpawnEvent{turnEvent("start", "t1"), oddReply}, age: time.Second, state: "idle", code: 1, target: 1},
		{name: "working again after the end", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1"), turnWork(proto.StateRunning, "t1")}, age: time.Second, state: "running", code: 5, target: 1},
		{name: "asking again after the end", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1"), turnWork(proto.StateWaiting, "t1")}, age: time.Second, state: "waiting", code: 5, target: 1},
		{name: "newest snapshot", events: []proto.SpawnEvent{turnEvent("start", "t1"), turnReply("t1"), turnEvent("start", "t2")}, state: "running", code: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registerFakeTurnAgent(t, fakeTurnAgent{outcome: tc.outcome})
			e, d, m, now := tuiFixture(t)
			appendTurnEvents(t, d, tc.events...)
			*now = now.Add(tc.age)
			switch tc.process {
			case "exit":
				spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
			case "sigint":
				spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 130})
			case "closed":
				os.RemoveAll(path.Join(e.ProcRoot, "42"))
			}
			r := spawnEvaluateTurn(e, d, m, spawnProbe{}, tc.target)
			if r.State != tc.state || r.Reason != tc.reason {
				t.Fatalf("got %+v, want %s/%s", r, tc.state, tc.reason)
			}
			if code := spawnJoinCode(&r); code != tc.code {
				t.Fatalf("code %d want %d: %+v", code, tc.code, r)
			}
		})
	}
}

func TestSpawnTUIBackgroundFailureAndQuiet(t *testing.T) {
	for _, scenario := range []string{"bg pending", "bg timeout", "bg new turn", "bg ended", "failure", "failure settles", "failure after reply", "failure replaced", "interrupt", "reply after interrupt"} {
		t.Run(scenario, func(t *testing.T) {
			registerFakeTurnAgent(t, fakeTurnAgent{})
			e, d, m, now := tuiFixture(t)
			start := turnEvent("start", "t1")
			stop := turnReply("t1")
			stop.BgWork = true
			appendTurnEvents(t, d, start)
			wantState, wantReason, wantCode, background := "idle", "", 0, false
			switch scenario {
			case "failure", "failure settles", "failure replaced":
				failed := turnEvent("", "t1")
				failed.Failed, failed.Error = true, "API failed"
				appendTurnEvents(t, d, failed)
				wantReason, wantCode = "turn_failed", 1
				if scenario == "failure" {
					wantState, wantReason, wantCode = "running", "", 5
				}
				if scenario == "failure replaced" {
					appendTurnEvents(t, d, turnReply("t1"))
					wantReason, wantCode = "", 0
				}
			case "interrupt", "reply after interrupt":
				appendTurnEvents(t, d, turnEvent("interrupt", "t1"))
				wantState, wantReason, wantCode = "interrupted", "interrupted", 4
				if scenario == "reply after interrupt" {
					appendTurnEvents(t, d, turnReply("t1"))
					wantState, wantReason, wantCode = "idle", "", 0
				}
			default:
				appendTurnEvents(t, d, stop)
				switch scenario {
				case "bg pending":
					wantState, wantCode = "running", 5
				case "bg timeout":
					*now = now.Add(59 * time.Second)
					background = true
				case "bg new turn":
					appendTurnEvents(t, d, turnEvent("start", "t2"))
					background = true
				case "bg ended":
					appendTurnEvents(t, d, turnReply("t1"))
				case "failure after reply":
					failed := turnEvent("", "t1")
					failed.Failed = true
					appendTurnEvents(t, d, failed)
				}
			}
			if scenario != "failure" {
				*now = now.Add(time.Second)
			}
			r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
			beforeReason := r.Reason
			if code := spawnJoinCode(&r); r.State != wantState || beforeReason != wantReason || code != wantCode || r.Background != background {
				t.Fatalf("%+v code %d", r, code)
			}
		})
	}
}

func TestSpawnTranscriptProbeCachesAndInvalidates(t *testing.T) {
	out, calls := turnOutcome{}, 0
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out, calls: &calls})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"))
	*now = now.Add(5 * time.Second)
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	for i := 0; i < 9; i++ {
		*now = now.Add(500 * time.Millisecond)
		r = spawnEvaluateTurn(e, d, m, r.Probe, 1)
	}
	if calls != 1 {
		t.Fatal("reread too soon", calls)
	}
	out = turnOutcome{Ended: true, Reply: "cached", MinQuiet: 30 * time.Second}
	*now = now.Add(500 * time.Millisecond)
	r = spawnEvaluateTurn(e, d, m, r.Probe, 1)
	if calls != 2 || r.State != "running" {
		t.Fatal(calls, r)
	}
	// Its quiet has passed since that read: one more, and that one stands.
	*now = now.Add(20 * time.Second)
	r = spawnEvaluateTurn(e, d, m, r.Probe, 1)
	if calls != 3 || r.State != "idle" || r.Reply != "cached" {
		t.Fatal(calls, r)
	}
	*now = now.Add(time.Second)
	r = spawnEvaluateTurn(e, d, m, r.Probe, 1)
	if calls != 3 || r.State != "idle" || r.Reply != "cached" {
		t.Fatal(calls, r)
	}
	// New evidence discards the old conclusion and its read time.
	ev := turnEvent("start", "t2")
	ev.At = now.Format(time.RFC3339Nano)
	appendTurnEvents(t, d, ev)
	out = turnOutcome{}
	r = spawnEvaluateTurn(e, d, m, r.Probe, 2)
	if r.State != "running" {
		t.Fatal(r)
	}
	*now = now.Add(5 * time.Second)
	r = spawnEvaluateTurn(e, d, m, r.Probe, 2)
	if calls != 4 || r.State != "running" {
		t.Fatal(calls, r)
	}
}

// §6.12: a hook's time is when it began, its line can come later. What was read in
// between is the last turn's, whatever the times say.
func TestSpawnTranscriptReadBeforeALateHook(t *testing.T) {
	out, calls := turnOutcome{Failed: true, Error: "the last turn's"}, 0
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out, calls: &calls})
	e, d, m, now := tuiFixture(t)
	first := turnEvent("start", "t1")
	first.At = now.Format(time.RFC3339Nano)
	appendTurnEvents(t, d, first)
	*now = now.Add(10 * time.Second)
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 0)
	if r.State != proto.SpawnStateIdle || calls != 1 {
		t.Fatal(calls, r)
	}
	late := turnEvent("start", "t2")
	late.At = now.Add(-100 * time.Millisecond).Format(time.RFC3339Nano)
	appendTurnEvents(t, d, late)
	out = turnOutcome{}
	*now = now.Add(5 * time.Second)
	r = spawnEvaluateTurn(e, d, m, r.Probe, 0)
	if r.State != proto.SpawnStateRunning || r.Reason != "" || calls != 2 {
		t.Fatal(calls, r)
	}
}

// The same with a line whose time says nothing, so the quiet goes on: within the 5
// seconds to the next read, what was read of the last turn must not pass for this one's.
func TestSpawnTranscriptReadBeforeAHookOfNoTime(t *testing.T) {
	for _, at := range []string{"not a time", "2026-11-04T09:00:00Z"} {
		t.Run(at, func(t *testing.T) {
			out, calls := turnOutcome{Ended: true, Reply: "the last turn's"}, 0
			registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out, calls: &calls})
			e, d, m, now := tuiFixture(t)
			appendTurnEvents(t, d, stamped(turnEvent("start", "t1"), now.Format(time.RFC3339Nano)))
			*now = now.Add(10 * time.Second)
			r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 0)
			if r.State != proto.SpawnStateIdle || calls != 1 {
				t.Fatal(calls, r)
			}
			appendTurnEvents(t, d, stamped(turnEvent("start", "t2"), at))
			out = turnOutcome{}
			*now = now.Add(time.Second)
			r = spawnEvaluateTurn(e, d, m, r.Probe, 2)
			if r.State != proto.SpawnStateRunning || r.Reply != "" || calls != 2 {
				t.Fatal(calls, r)
			}
		})
	}
}

// §6.12: a time that does not parse, or goes back, is no news of the turn's end.
func TestSpawnSettlingKeepsTheLatestTime(t *testing.T) {
	for _, at := range []string{"not a time", "2026-11-04T09:00:00Z"} {
		registerFakeTurnAgent(t, fakeTurnAgent{})
		e, d, m, now := tuiFixture(t)
		stamp := func(ev proto.SpawnEvent, s string) proto.SpawnEvent {
			ev.At = s
			return ev
		}
		ended := now.Format(time.RFC3339Nano)
		reminder := turnEvent("", "t1")
		reminder.State, reminder.TurnEnd, reminder.Event = proto.StateIdle, false, "reminder"
		appendTurnEvents(t, d, stamp(turnEvent("start", "t1"), ended), stamp(turnReply("t1"), ended), stamp(reminder, at))
		*now = now.Add(100 * time.Millisecond)
		if r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1); r.State != proto.SpawnStateRunning {
			t.Fatalf("at %q, a tenth of a second after the end: %+v", at, r)
		}
		*now = now.Add(900 * time.Millisecond)
		if r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1); r.State != proto.SpawnStateIdle {
			t.Fatalf("at %q, a second after the end: %+v", at, r)
		}
	}
}

// §6.12: a conclusion rests only on a read made once its quiet has passed. What an
// earlier read found may since have been overtaken.
func TestSpawnTranscriptConclusionRestsOnALateRead(t *testing.T) {
	out, calls := turnOutcome{Ended: true, Reply: "a candidate", MinQuiet: 30 * time.Second}, 0
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out, calls: &calls})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"))
	began := *now
	evaluate := func(after time.Duration, probe spawnProbe) spawnOutcome {
		t.Helper()
		*now = began.Add(after)
		return spawnEvaluateTurn(e, d, m, probe, 1)
	}

	t.Run("an interruption written since the read", func(t *testing.T) {
		out = turnOutcome{Ended: true, Reply: "a candidate", MinQuiet: 30 * time.Second}
		r := evaluate(25*time.Second, spawnProbe{})
		if r.State != proto.SpawnStateRunning {
			t.Fatal(r)
		}
		out = turnOutcome{Interrupted: true}
		if r = evaluate(30*time.Second, r.Probe); r.State != proto.SpawnStateInterrupted {
			t.Fatal(r)
		}
	})
	t.Run("quiet passes between reads", func(t *testing.T) {
		out = turnOutcome{Ended: true, Reply: "a candidate", MinQuiet: 30 * time.Second}
		r := evaluate(27*time.Second, spawnProbe{})
		calls = 0
		if r = evaluate(30*time.Second, r.Probe); r.State != proto.SpawnStateRunning || calls != 0 {
			t.Fatal(calls, r)
		}
		if r = evaluate(32*time.Second, r.Probe); r.State != proto.SpawnStateIdle || r.Reply != "a candidate" || calls != 1 {
			t.Fatal(calls, r)
		}
	})
	t.Run("counted from when it was written", func(t *testing.T) {
		out = turnOutcome{Ended: true, Reply: "a candidate", MinQuiet: 30 * time.Second, Since: began.Add(35 * time.Second)}
		r := evaluate(40*time.Second, spawnProbe{})
		if r.State != proto.SpawnStateRunning {
			t.Fatal(r)
		}
		if r = evaluate(64*time.Second, r.Probe); r.State != proto.SpawnStateRunning {
			t.Fatal(r)
		}
		if r = evaluate(69*time.Second, r.Probe); r.State != proto.SpawnStateIdle || r.Reply != "a candidate" {
			t.Fatal(r)
		}
	})
}

// A conclusion the transcript has since taken back, with no hook to say so: the
// user's Stop hook ran past the quiet and held the turn. A serve that read it all
// along comes to what a join just started comes to, within one read.
func TestSpawnTranscriptConclusionIsReadAgain(t *testing.T) {
	out, calls := turnOutcome{Ended: true, Reply: "a candidate", MinQuiet: 30 * time.Second}, 0
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out, calls: &calls})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"))
	began := *now
	serve := func(after time.Duration, probe spawnProbe) spawnOutcome {
		t.Helper()
		*now = began.Add(after)
		return spawnEvaluate(e, d, m, probe)
	}
	r := serve(30*time.Second, spawnProbe{})
	if r.State != proto.SpawnStateIdle || calls != 1 {
		t.Fatal(calls, r)
	}
	if r = serve(34*time.Second, r.Probe); r.State != proto.SpawnStateIdle || calls != 1 {
		t.Fatal("before the next read", calls, r)
	}
	out = turnOutcome{}
	r = serve(35*time.Second, r.Probe)
	if join := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1); r.State != proto.SpawnStateRunning || join.State != r.State || calls != 3 {
		t.Fatal(calls, r, join)
	}
}

// §6.12 "结束": a turn reopened waits for its next end, however long since the
// background wait it had before. A join in the meantime says it is still at work.
func TestSpawnReopenedTurnWaitsForItsNextEnd(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	began := *now
	at := func(ev proto.SpawnEvent, seconds int) proto.SpawnEvent {
		ev.At = began.Add(time.Duration(seconds) * time.Second).Format(time.RFC3339Nano)
		return ev
	}
	held := turnReply("t1")
	held.BgWork = true
	continued := turnEvent("start", "t3")
	continued.Continues = true
	draft := turnReply("t3")
	appendTurnEvents(t, d, at(turnEvent("start", "t1"), 0), at(held, 5), at(continued, 10), at(draft, 12), at(turnWork(proto.StateRunning, "t3"), 15))
	if ok, _ := spawnHookReply(d, draft.E, "a draft"); !ok {
		t.Fatal("reply write failed")
	}

	for _, seconds := range []int{65, 120} {
		*now = began.Add(time.Duration(seconds) * time.Second)
		r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
		if r.State != proto.SpawnStateRunning || r.Background || r.Reply != "" || spawnJoinCode(&r) != 5 {
			t.Fatal(seconds, r)
		}
	}
	appendTurnEvents(t, d, at(turnReply("t3"), 130))
	*now = began.Add(131 * time.Second)
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if r.State != proto.SpawnStateIdle || r.Background || r.Reply != "answer" || spawnJoinCode(&r) != 0 {
		t.Fatal(r)
	}
}

// A reopened turn whose next end never reached the file: the transcript has its last
// reply, and the one the held Stop wrote down does not get in its way.
func TestSpawnReopenedTurnEndsByTranscript(t *testing.T) {
	out := turnOutcome{Ended: true, Reply: "the last", MinQuiet: 30 * time.Second}
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out})
	e, d, m, now := tuiFixture(t)
	began := *now
	at := func(ev proto.SpawnEvent, seconds int) proto.SpawnEvent {
		ev.At = began.Add(time.Duration(seconds) * time.Second).Format(time.RFC3339Nano)
		return ev
	}
	appendTurnEvents(t, d, at(turnEvent("start", "t1"), 0), at(turnReply("t1"), 5), at(turnWork(proto.StateRunning, "t1"), 8))
	*now = began.Add(38 * time.Second)
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if r.State != proto.SpawnStateIdle || r.Reply != "the last" || spawnJoinCode(&r) != 0 {
		t.Fatal(r)
	}
}

// §6.12 "定下来": a second of quiet settles a turn for good. Without that, an
// agent's idle reminder a minute on would read as running again, and the row would
// tell the same turn's end twice. Inside the second, an event moves the wait along.
func TestSpawnSettledTurnStaysSettled(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	at := func(ev proto.SpawnEvent, after time.Duration) proto.SpawnEvent {
		ev.At = now.Add(after).Format(time.RFC3339Nano)
		return ev
	}
	reminder := turnEvent("", "t1")
	reminder.State, reminder.TurnEnd, reminder.Event = proto.StateIdle, false, "reminder"
	appendTurnEvents(t, d, at(turnEvent("start", "t1"), 0), at(turnReply("t1"), time.Second))
	appendTurnEvents(t, d, at(reminder, 1500*time.Millisecond))

	state := func(after time.Duration) string {
		t.Helper()
		saved := *now
		defer func() { *now = saved }()
		*now = now.Add(after)
		return spawnEvaluate(e, d, m, spawnProbe{}).State
	}
	if got := state(2 * time.Second); got != proto.SpawnStateRunning {
		t.Fatalf("a second after the end, half a second after an event: %s", got)
	}
	if got := state(2600 * time.Millisecond); got != proto.SpawnStateIdle {
		t.Fatalf("a second after the event: %s", got)
	}
	appendTurnEvents(t, d, at(reminder, 60*time.Second))
	if got := state(60*time.Second + 100*time.Millisecond); got != proto.SpawnStateIdle {
		t.Fatalf("just after a late reminder: %s", got)
	}
	// Another end of the turn is news of its own: its reply replaces the last.
	appendTurnEvents(t, d, at(turnReply("t1"), 70*time.Second))
	if got := state(70*time.Second + 100*time.Millisecond); got != proto.SpawnStateRunning {
		t.Fatalf("just after another end: %s", got)
	}
}

// A turn taken over by the next, with no ID to look it up by, cannot be read from
// the transcript: its end is by now the next turn's.
func TestSpawnSupersededWithoutID(t *testing.T) {
	calls := 0
	out := turnOutcome{Ended: true, Reply: "the next turn's"}
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out, calls: &calls})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", ""), turnEvent("start", "t2"))
	*now = now.Add(time.Minute)
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if calls != 0 || r.State != proto.SpawnStateInterrupted || r.Reply != "" {
		t.Fatal(calls, r)
	}
}

// When the process is gone the transcript has its last word: one look, not one a
// poll for as long as the session stays open.
func TestSpawnGoneReadsTranscriptOnce(t *testing.T) {
	calls := 0
	registerFakeTurnAgent(t, fakeTurnAgent{calls: &calls})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"))
	if err := spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: now.Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	probe := spawnProbe{}
	for range 10 {
		*now = now.Add(10 * time.Second)
		r := spawnEvaluate(e, d, m, probe)
		probe = r.Probe
		if r.State != proto.SpawnStateExited || r.Reason != proto.SpawnReasonChildExited {
			t.Fatal(r)
		}
	}
	if calls != 1 {
		t.Fatalf("%d reads", calls)
	}
}

// The process going is news, however lately the transcript was read.
func TestSpawnGoneReadsTranscriptAtOnce(t *testing.T) {
	calls := 0
	registerFakeTurnAgent(t, fakeTurnAgent{calls: &calls})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"))
	*now = now.Add(5 * time.Second)
	r := spawnEvaluate(e, d, m, spawnProbe{})
	if err := spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: now.Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	spawnEvaluate(e, d, m, r.Probe)
	if calls != 2 {
		t.Fatalf("%d reads", calls)
	}
}

// A continued turn is read by its latest attempt: an earlier one's end in the
// transcript is not the end of the turn.
func TestSpawnTranscriptAskedForTheLatestID(t *testing.T) {
	asked := ""
	registerFakeTurnAgent(t, fakeTurnAgent{asked: &asked})
	e, d, m, now := tuiFixture(t)
	continued := turnEvent("start", "t3")
	continued.Continues = true
	appendTurnEvents(t, d, turnEvent("start", "t1"), continued)
	*now = now.Add(5 * time.Second)
	spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if asked != "t3" {
		t.Fatalf("asked about %q", asked)
	}
}

// §6.12: 60 seconds from the first Stop that held the turn open, not the last.
func TestSpawnBackgroundWaitsFromTheFirst(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	stop := func(after time.Duration) proto.SpawnEvent {
		ev := turnReply("t1")
		ev.BgWork = true
		ev.At = now.Add(after).Format(time.RFC3339Nano)
		return ev
	}
	first := turnEvent("start", "t1")
	first.At = now.Format(time.RFC3339Nano)
	appendTurnEvents(t, d, first, stop(0), stop(30*time.Second))
	*now = now.Add(60 * time.Second)
	if r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1); r.State != proto.SpawnStateIdle || !r.Background {
		t.Fatal(r)
	}
}

func TestSpawnNoSignalUsesStartedTime(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	m.Created = now.Add(-time.Hour).Format(time.RFC3339)
	for _, seconds := range []int{59, 60, 120} {
		*now = time.Date(2026, 11, 4, 10, 0, seconds, 0, time.UTC)
		r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
		if (r.Reason == "no_signal") != (seconds >= 60) {
			t.Fatal(seconds, r)
		}
	}
}
func TestSpawnTUIJoinCLI(t *testing.T) {
	for _, scenario := range []string{"reply", "exit", "close", "failure", "no reply", "future live", "future gone", "background", "subagents", "approval", "no_signal"} {
		t.Run(scenario, func(t *testing.T) {
			registerFakeTurnAgent(t, fakeTurnAgent{})
			e, d, m, now := tuiFixture(t)
			appendTurnEvents(t, d, turnEvent("start", "t1"))
			stop := turnReply("t1")
			code := 0
			turn := "1"
			want := "answer"
			note := ""
			switch scenario {
			case "failure":
				stop.Reply, stop.Failed, stop.Error = false, true, "test API failure"
				code, want, note = 1, "", "test API failure"
			case "no reply":
				stop.Reply = false
				code, want, note = 1, "", "no_reply"
			case "future live":
				turn, code, want = "2", 5, ""
			case "future gone":
				turn, code, want = "2", 6, ""
			case "background":
				stop.BgWork = true
				*now = now.Add(60 * time.Second)
				note = "background tasks are still running"
			case "subagents":
				ev := turnEvent("subagent_start", "t1")
				ev.AgentID = "a"
				appendTurnEvents(t, d, ev)
				note = "this turn ended with subagents still running"
			case "approval":
				stop = proto.SpawnEvent{Via: "hook", SessionID: "child", State: "waiting", At: now.Format(time.RFC3339)}
				code, want, note = 5, "", "approval"
			case "no_signal":
				d.Remove(proto.SpawnEventsFile)
				spawnFakeStat(t, e, 42, 1, "S", "100")
				ns, _ := os.Readlink(path.Join(e.ProcRoot, "self/ns/pid"))
				spawnAppend(d, proto.SpawnEvent{Via: "spawn", Event: "started", At: now.Add(-60 * time.Second).Format(time.RFC3339), Shell: 42, ShellStart: "100", PidNS: ns})
				code, want, note = 5, "", "no_signal"
			}
			if scenario != "no_signal" {
				appendTurnEvents(t, d, stop)
			}
			*now = now.Add(time.Second)
			if scenario == "exit" || scenario == "future gone" {
				spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
			}
			if scenario == "close" {
				os.RemoveAll(path.Join(e.ProcRoot, "42"))
			}
			got, out, stderr := runCLI(t, e, "join", m.ID, "--turn", turn, "--timeout", "0")
			if got != code || out != want || note != "" && !strings.Contains(stderr, note) {
				t.Fatalf("%d %q %q", got, out, stderr)
			}
		})
	}
}

func TestSpawnTUISandboxUsesFoldingAndProcessEvidence(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	e.ProcRoot = "/missing-proc"
	appendTurnEvents(t, d, turnEvent("start", "t1"), turnReply("t1"))
	*now = now.Add(time.Second)
	spawnAppend(d, proto.SpawnEvent{Via: "serve", Event: "state", State: "running"})
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if r.Restricted || r.State != "idle" || r.Reply != "answer" {
		t.Fatal(r)
	}
	// An earlier folded status is never authoritative process evidence.
	spawnAppend(d, proto.SpawnEvent{Via: "serve", Event: "state", State: "idle"})
	ev := turnEvent("start", "t2")
	ev.At = now.Format(time.RFC3339Nano)
	appendTurnEvents(t, d, ev)
	r = spawnEvaluateTurn(e, d, m, spawnProbe{}, 2)
	if r.State != "running" {
		t.Fatal(r)
	}
	spawnAppend(d, proto.SpawnEvent{Via: "serve", Event: "state", State: "closed", Reason: "session_closed"})
	r = spawnEvaluateTurn(e, d, m, spawnProbe{}, 2)
	if r.State != "closed" {
		t.Fatal(r)
	}
	r = spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if r.State != "idle" || r.Reply != "answer" {
		t.Fatal(r)
	}
}
func TestSpawnTUIReplyTranscriptOnlyForLatest(t *testing.T) {
	reply := "transcript last reply"
	registerFakeTurnAgent(t, fakeTurnAgent{reply: &reply})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"), turnEvent("", "t1"))
	*now = now.Add(time.Second)
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if r.State != "idle" || r.Reply != reply {
		t.Fatal(r)
	}
	appendTurnEvents(t, d, turnEvent("start", "t2"))
	r = spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if r.Reply != "" || spawnJoinCode(&r) != 1 || r.Reason != "no_reply" {
		t.Fatal(r)
	}
}

// §6.12: by the turn's own ID. The end of the transcript may be a turn nobody told of.
func TestSpawnTUIReplyTranscriptByID(t *testing.T) {
	reply, asked := "transcript reply", ""
	registerFakeTurnAgent(t, fakeTurnAgent{reply: &reply, asked: &asked})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"), turnEvent("", "t1"), turnReply("lost"))
	*now = now.Add(time.Second)
	if r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1); r.Reply != reply || asked != "t1" {
		t.Fatal(asked, r)
	}
}
func TestSpawnTUITranscriptReplyIsBounded(t *testing.T) {
	long := strings.Repeat("界", proto.MaxSpawnReplyBytes)
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &turnOutcome{Ended: true, Reply: long}})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"))
	*now = now.Add(5 * time.Second)
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if r.State != "idle" || !r.ReplyTruncated || len(r.Reply) > proto.MaxSpawnReplyBytes {
		t.Fatal(r.State, r.ReplyTruncated, len(r.Reply))
	}
}

func TestSpawnTurnEndLeavesWaitingWhileSettling(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	appendTurnEvents(t, d, turnEvent("start", "t1"), proto.SpawnEvent{Via: "hook", SessionID: "child", State: "waiting", At: now.Format(time.RFC3339)}, turnReply("t1"))
	if r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1); r.State != "running" {
		t.Fatal(r)
	}
	bg := turnReply("t1")
	bg.BgWork = true
	// A fresh turn ending with background work also runs, even if the previous
	// activity was waiting for permission.
	appendTurnEvents(t, d, turnEvent("start", "t2"), proto.SpawnEvent{Via: "hook", SessionID: "child", State: "waiting", At: now.Format(time.RFC3339)})
	bg.TurnID = "t2"
	appendTurnEvents(t, d, bg)
	if r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 2); r.State != "running" {
		t.Fatal(r)
	}
}

func TestSpawnReplyTruncationUsesEventFlag(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	start, stop := turnEvent("start", "t1"), turnReply("t1")
	stop.Truncated = true
	appendTurnEvents(t, d, start, stop)
	*now = now.Add(time.Second)
	r := spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if !r.ReplyTruncated || r.Reply != "answer" {
		t.Fatal(r)
	}
	// A full-sized reply without the event marker is not necessarily truncated.
	stop.Truncated = false
	stop.E = spawnEventID()
	ok, truncated := spawnHookReply(d, stop.E, strings.Repeat("a", proto.MaxSpawnReplyBytes))
	if !ok || truncated {
		t.Fatal(ok, truncated)
	}
	if err := spawnAppend(d, stop); err != nil {
		t.Fatal(err)
	}
	r = spawnEvaluateTurn(e, d, m, spawnProbe{}, 1)
	if r.ReplyTruncated || len(r.Reply) != proto.MaxSpawnReplyBytes {
		t.Fatal(r.ReplyTruncated, len(r.Reply))
	}
}
