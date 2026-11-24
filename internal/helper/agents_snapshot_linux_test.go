package helper

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestAgentsSnapshotPrunesFinishedChildrenFirst(t *testing.T) {
	var snapshot proto.ChatAgents
	for i := range 20 {
		state := proto.ChatAgentDone
		if i == 0 {
			state = proto.ChatAgentRunning
		}
		w := proto.ChatWorkflow{Run: fmt.Sprintf("wf_%02d", i), State: state}
		for j := range 200 {
			w.Agents = append(w.Agents, proto.ChatWorkflowAgent{
				ID: fmt.Sprintf("a%03d", j), Label: strings.Repeat("x", 256), State: state,
			})
		}
		snapshot.Workflows = append(snapshot.Workflows, w)
	}
	limited := limitAgentsSnapshot(snapshot)
	if !limited.Valid() || len(limited.Workflows) != 20 || len(limited.Workflows[0].Agents) != 200 || len(snapshot.Workflows[1].Agents) != 200 {
		t.Fatal("snapshot dropped a workflow or modified the input")
	}
	for _, w := range limited.Workflows[1:] {
		if len(w.Agents) != 0 {
			t.Fatalf("finished workflow %s retained its children", w.Run)
		}
	}
}

func TestAgentsSnapshotRemovalUsesStateAndTimeAcrossKinds(t *testing.T) {
	active := proto.ChatWorkflow{Run: "active", State: proto.ChatAgentRunning}
	for i := range 200 {
		active.Agents = append(active.Agents, proto.ChatWorkflowAgent{
			ID: fmt.Sprintf("a%03d", i), Label: strings.Repeat("<", 256), State: proto.ChatAgentRunning,
		})
	}
	next := active
	next.Run = "newer"
	next.StartedAt = "2026-11-24T13:09:43Z"
	snapshot := proto.ChatAgents{
		Workflows: []proto.ChatWorkflow{next, active},
		Swarms:    []proto.ChatSwarm{{ID: "swarm", StartedAt: "2026-11-24T13:09:42Z", State: proto.ChatAgentIdle}},
		Subagents: []proto.ChatSubagent{{ID: "ended", StartedAt: "2026-11-24T13:09:44Z", State: proto.ChatAgentDone}},
	}
	limited := limitAgentsSnapshot(snapshot)
	if !limited.Valid() || len(limited.Subagents) != 0 || len(limited.Workflows) != 1 ||
		limited.Workflows[0].Run != next.Run || len(limited.Swarms) != 1 {
		t.Fatalf("unexpected retained entries: workflows=%d, subagents=%d, swarms=%d", len(limited.Workflows), len(limited.Subagents), len(limited.Swarms))
	}
}

func TestAgentsSnapshotSubscriptionsKeepRunningWorkflows(t *testing.T) {
	const journalWorkflows = 20
	const runningWorkflows = 10
	bigRow := chatUserLine(strings.Repeat("x", 210<<10))
	record := chatTestFile(t, strings.Repeat(bigRow, 3))
	config := path.Dir(path.Dir(path.Dir(record)))
	conversation := strings.TrimSuffix(path.Base(record), ".jsonl")
	base := strings.TrimSuffix(record, ".jsonl")
	env := testMethodEnv(t)
	env.ProcRoot = "/proc"
	chatAgentsLive(t, env, config, conversation)
	for i := range journalWorkflows {
		run := fmt.Sprintf("wf_%02d", i)
		var journal strings.Builder
		for j := range 200 {
			fmt.Fprintf(&journal, "{\"type\":\"started\",\"agentId\":\"a%03d\",\"label\":\"%s\"}\n", j, strings.Repeat("x", 256))
		}
		file := path.Join(base, "subagents", "workflows", run, "journal.jsonl")
		agyRewriteAt(t, file, journal.String(), time.Unix(int64(1795525600+i), 0))
		if i < journalWorkflows-runningWorkflows {
			writeTestFile(t, path.Join(base, "workflows", run+".json"), `{"status":"completed"}`)
		}
	}
	peer := newServePeer(t, env)
	peer.hello(t)

	assertSnapshot := func(snapshot *proto.ChatAgents) {
		t.Helper()
		if snapshot == nil || !snapshot.Valid() {
			t.Fatal("missing or invalid agents snapshot")
		}
		b, err := json.Marshal(snapshot)
		if err != nil || len(b) > maxAgentsSnapshotBytes {
			t.Fatalf("snapshot size=%d, err=%v", len(b), err)
		}
		pos := slices.IndexFunc(snapshot.Workflows, func(w proto.ChatWorkflow) bool { return w.Run == "wf_19" })
		if pos < 0 || snapshot.Workflows[pos].State != proto.ChatAgentRunning || len(snapshot.Workflows[pos].Agents) != 200 {
			t.Fatal("newest running workflow or its agents were discarded")
		}
		if len(snapshot.Workflows) >= journalWorkflows || snapshot.Workflows[0].State != proto.ChatAgentRunning {
			t.Fatal("finished entries did not go first")
		}
	}
	sub := subagentsSubscribeTest(t, peer, record)
	assertSnapshot(sub.Agents)
	wire, _ := json.Marshal(proto.Message{JSONRPC: "2.0", Method: proto.NotifySubagentsChanged, Params: mustAgentsSnapshotJSON(t, sub)})
	if len(wire) >= proto.MaxMessageSize {
		t.Fatalf("subagents.changed frame size=%d", len(wire))
	}
	first := chatSubscribeTest(t, peer, record, 8)
	checkChatEventSize(t, first)
	if !first.Reset || first.File == "" || len(first.Rows) != 3 || first.Agents != nil {
		t.Fatal("expected a reset containing the rows before the snapshot")
	}
	next := chatEvent(t, peer)
	checkChatEventSize(t, next)
	if next.Reset || next.Start != first.End || next.End != first.End || len(next.Rows) != 0 {
		t.Fatal("expected the separate snapshot at the reset cursor")
	}
	assertSnapshot(next.Agents)
}

func mustAgentsSnapshotJSON(t *testing.T, snapshot proto.SubagentsChangedParams) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
