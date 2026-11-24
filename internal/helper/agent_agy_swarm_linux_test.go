package helper

import (
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestAgySwarmSnapshotStates(t *testing.T) {
	env, root, brain := agyS38Fixture(t)
	record, sys := agyRecordPath(brain, agyS38Swarm), agySys(brain, agyS38Swarm)
	var cache chatAgentsCache
	next := func(state string) proto.ChatSwarm {
		t.Helper()
		got := (agyAgent{}).ChatAgents(env, record, &cache)
		if !got.Valid() || len(got.Swarms) != 1 || got.Swarms[0].State != state || len(got.Subagents) != 0 {
			t.Fatalf("want swarm state %q and no member in subagents: %+v", state, got)
		}
		return got.Swarms[0]
	}
	done := next(proto.ChatAgentDone)
	tzAt, err := time.ParseInLocation(agyBoardTimeLayout, "2026-11-24 13:09:43", time.Local)
	if err != nil {
		t.Fatal(err)
	}
	// The test machine can have any local timezone. A converted end that
	// predates the fixture's UTC start is omitted by normalization.
	endedAt := proto.ChatAgentTime(tzAt)
	if endedAt < done.StartedAt {
		endedAt = ""
	}
	if done.ID != agyS38Swarm || done.ToolID != "s5" || done.Title != "Document add.py and mul.py" ||
		done.Goal != "Write one-sentence descriptions for src/add.py and src/mul.py." ||
		done.Posts != 6 || done.EndedAt != endedAt || done.Last == nil || done.Last.Seq != 6 ||
		done.Last.Time != proto.ChatAgentTime(tzAt) || !strings.HasPrefix(done.Last.Text, "[done]") || done.Last.Kind != "" {
		t.Fatalf("done swarm: %+v", done)
	}
	names := func(s proto.ChatSwarm) []string {
		var names []string
		for _, m := range s.Members {
			names = append(names, m.Name)
		}
		return names
	}
	if !slices.Equal(names(done), []string{"adddoc", "muldoc", "monitor"}) ||
		done.Members[0].State != proto.ChatAgentStopped || done.Members[1].State != proto.ChatAgentStopped {
		t.Fatalf("ordered members: %+v", done.Members)
	}

	cut := agyS38Time(t, "2026-11-24T13:09:44Z")
	board := path.Join(sys, "swarm/board.jsonl")
	boardLines := strings.Split(strings.TrimSuffix(agyReadFixture(t, board), "\n"), "\n")
	agyRewriteAt(t, board, strings.Join(boardLines[:5], "\n")+"\n", cut)
	members := path.Join(sys, "swarm/members.json")
	// The captured running roster predates the adds and has only the
	// coordinator. Use the captured full roster with the kill flags cleared.
	active := strings.NewReplacer(`"KILLED"`, `"RUNNING"`, `"killed": true`, `"killed": false`).Replace(agyReadFixture(t, members))
	agyRewriteAt(t, members, active, cut)
	if err := os.Chtimes(record, cut, cut); err != nil {
		t.Fatal(err)
	}
	interrupted := next(proto.ChatAgentInterrupted)
	if interrupted.Posts != 5 {
		t.Fatalf("board truncation did not reset the count: %+v", interrupted)
	}
	const add = "d767f10e-a7d0-4de3-88f5-0a691ba39082"
	const mul = "90091f13-44bc-4568-8718-d1acf6709ee0"
	const monitor = "1f52a0e7-60d4-47c8-859a-cb52accd0906"
	addRecord := agyRecordPath(brain, add)
	if err := os.Chtimes(addRecord, cut, cut); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{add, mul} {
		file := path.Join(sys, "subagents", id+".json")
		raw := strings.Replace(agyReadFixture(t, file), "SUBAGENT_STATE_KILLED", "SUBAGENT_STATE_ALIVE", 1)
		agyRewriteAt(t, file, raw, cut)
	}
	monitorRecord := agyRecordPath(brain, monitor)
	agyRewriteAt(t, monitorRecord, `{"step_index":0,"type":"SYSTEM_MESSAGE"}`+"\n"+
		`{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-11-24T13:09:44Z"}`+"\n", cut)
	mulRecord := agyRecordPath(brain, mul)
	agyRewriteAt(t, mulRecord, `{"step_index":0,"type":"SYSTEM_MESSAGE","created_at":"2026-11-24T13:09:44Z"}`+"\n", cut)

	agyS38Process(t, env, root, agyS38Swarm, "2026-11-24T13:09:40Z")
	running := next(proto.ChatAgentRunning)
	if running.Members[0].State != proto.ChatAgentIdle || running.Members[1].State != proto.ChatAgentRunning ||
		running.Members[2].State != proto.ChatAgentIdle || running.Members[0].Model != "gemini-4-carbon-medium" {
		t.Fatalf("waiting or running members: %+v", running.Members)
	}
	agyRewriteAt(t, mulRecord, `{"step_index":0,"type":"SYSTEM_MESSAGE"}`+"\n"+
		`{"step_index":1,"type":"ERROR_MESSAGE","created_at":"2026-11-24T13:09:44Z"}`+"\n", cut)
	if idle := next(proto.ChatAgentIdle); idle.Members[1].State != proto.ChatAgentFailed {
		t.Fatalf("failed member did not stop swarm: %+v", idle)
	}
	agyS38Process(t, env, root, agyS38Swarm, "2026-11-24T13:09:45Z")
	next(proto.ChatAgentInterrupted)

	config := path.Join(sys, "swarm/swarm.json")
	agyRewriteAt(t, config, strings.Replace(agyReadFixture(t, config), `"local"`, `"other"`, 1), cut)
	snapshot := (agyAgent{}).ChatAgents(env, record, &cache)
	if len(snapshot.Swarms) != 0 || len(snapshot.Subagents) != 3 {
		t.Fatalf("nonlocal swarm suppressed native subagents: %+v", snapshot)
	}
}

func TestAgySwarmWaitRequiresAllResults(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	file := agyRecordPath(brain, agyS38Killed)
	cut := agyS38Time(t, "2026-11-24T13:09:44Z")
	const planner = `{"step_index":1,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"swarm_wait"},{"name":"other"}],"model":"test"}` + "\n"
	const wait = `{"step_index":2,"type":"GENERIC","status":"DONE"}` + "\n"
	const other = `{"step_index":3,"type":"GENERIC","status":"ERROR"}` + "\n"
	head := `{"step_index":0,"type":"SYSTEM_MESSAGE"}` + "\n"
	agyRewriteAt(t, file, head+planner+wait, cut)
	var c agyAgentsCache
	c.files, c.seen = make(map[string]chatAgentsFile), make(map[string]bool)
	if tail := c.agyRecord(env, file).tail; tail.idle() {
		t.Fatalf("incomplete batch parked member: %+v", tail)
	}
	agyAppendFixture(t, file, other)
	if tail := c.agyRecord(env, file).tail; !tail.idle() || tail.model != "test" {
		t.Fatalf("completed batch did not park member: %+v", tail)
	}
	agyAppendFixture(t, file, `{"step_index":4,"type":"SYSTEM_MESSAGE"}`+"\n")
	if tail := c.agyRecord(env, file).tail; tail.idle() {
		t.Fatalf("wake message left member parked: %+v", tail)
	}
}

func TestAgySwarmWaitOutOfOrder(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	file := agyRecordPath(brain, agyS38Killed)
	head := `{"step_index":0,"type":"SYSTEM_MESSAGE"}` + "\n"
	wait := `{"step_index":5,"type":"GENERIC","status":"DONE"}` + "\n"
	planner := `{"step_index":4,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"swarm_wait"},{"name":"other"}]}` + "\n"
	other := `{"step_index":6,"type":"GENERIC","status":"ERROR"}` + "\n"
	for _, tt := range []struct {
		name, rows string
		idle       bool
	}{
		{"5,4,6", wait + planner + other, true},
		{"5,4", wait + planner, false},
		{"5,6,4", wait + other + planner, true},
		{"failed wait", strings.Replace(wait, "DONE", "ERROR", 1) + planner + other, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			writeTestFile(t, file, head+tt.rows)
			f, info, _, err := openChatFile(file, env)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if tail := agyReadRecordTail(f, info); tail.idle() != tt.idle {
				t.Fatalf("tail idle=%t, want %t", tail.idle(), tt.idle)
			}
		})
	}
}
