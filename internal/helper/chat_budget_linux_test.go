package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestChatBudgetResetAndSubagents(t *testing.T) {
	env, record := chatAgentsFixture(t, "done", false)
	conversation := strings.TrimSuffix(path.Base(record), ".jsonl")
	writeTestFile(t, record, strings.Repeat(chatUserLine(strings.Repeat("x", 250<<10)), 3))
	for i := range 120 {
		file := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents", fmt.Sprintf("agent-%016x.meta.json", i))
		writeTestFile(t, file, `{"finished":true,"description":"`+strings.Repeat("<", proto.MaxChatAgentLabelBytes)+`"}`)
	}
	for i := range 2 {
		m := delegateCLIMeta(env, 2000+i, "task")
		m.Created = env.now().Add(time.Duration(i)*time.Second - time.Hour).Format(time.RFC3339Nano)
		chatDelegationWrite(t, env, m, delegation.Caller{Conversation: conversation}, delegation.Caller{}, "STATUS: done\nSummary.")
		root, err := spawnDirectory(env, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		checks := proto.ChecksFile{}
		for range proto.MaxDelegationChecks {
			checks.Results = append(checks.Results, proto.CheckResult{Cmd: "true", Tail: strings.Repeat("<", proto.MaxChatDelegationTail)})
		}
		if err := spawnWriteJSON(root, proto.SpawnChecksFile, checks); err != nil {
			t.Fatal(err)
		}
		if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: env.now().Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	p := newServePeer(t, env)
	p.hello(t)
	first := chatSubscribeTest(t, p, record, 100)
	second := chatEvent(t, p)
	if !first.Reset || first.File == "" || len(first.Rows) != 3 || first.Agents != nil || first.Delegations != nil || chatRowsSize(first.Rows) < 750<<10 {
		t.Fatal("first frame lost its reset or rows, or did not split the snapshots")
	}
	if second.Reset || second.File != "" || second.Start != first.End || second.End != first.End || second.Rows == nil || len(second.Rows) != 0 || second.Agents == nil || second.Delegations == nil {
		t.Fatal("snapshot frame did not follow at the reset cursor")
	}
	unseparated := first
	unseparated.Agents, unseparated.Delegations = second.Agents, second.Delegations
	if chatBudgetWireSize(t, unseparated) <= proto.MaxMessageSize {
		t.Fatal("fixture did not exceed the writer's frame limit")
	}
	checkChatBudgetEvents(t, first, second)
	if rows := second.Delegations.Rounds; len(rows) != 2 || rows[0].CheckResults[0].Tail != "" || rows[1].CheckResults[0].Tail == "" {
		t.Fatal("delegations were not trimmed oldest-first")
	}
	// The same subscription should see neither snapshot as changed now.
	chatAgentsNoEvent(t, p, 1200*time.Millisecond)
	standalone := subagentsSubscribeTest(t, p, record)
	if !reflect.DeepEqual(standalone.Delegations, second.Delegations) {
		t.Fatal("subagents and Chat delivered different trimmed rounds")
	}
}

func TestChatBudgetResumeSnapshotAvailability(t *testing.T) {
	for _, tc := range []struct {
		name       string
		unreadable bool
	}{{name: "empty"}, {name: "unreadable", unreadable: true}} {
		t.Run(tc.name, func(t *testing.T) {
			env, record := chatAgentsFixture(t, "done", false)
			conversation := strings.TrimSuffix(path.Base(record), ".jsonl")
			agentMeta := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents", "agent-a88e9e908d2e49469.meta.json")
			m := delegateCLIMeta(env, 2010, "task")
			chatDelegationWrite(t, env, m, delegation.Caller{Conversation: conversation}, delegation.Caller{}, "STATUS: done\nSummary.")
			dir, err := spawnPath(env, m.ID)
			if err != nil {
				t.Fatal(err)
			}
			p := newServePeer(t, env)
			p.hello(t)
			first := chatSubscribeTest(t, p, record, 100)
			if !first.Reset || first.Agents == nil || first.Agents.Empty() || first.Delegations == nil || first.Delegations.Empty() {
				t.Fatal("initial reset did not establish both snapshots")
			}
			if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
				t.Fatal(err)
			}
			if tc.unreadable {
				writeTestFile(t, agentMeta, "{")
				writeTestFile(t, path.Join(dir, proto.SpawnMetaFile), "{")
			} else {
				if err := os.Remove(agentMeta); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
			}
			params := proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: proto.AgentClaude, Path: record, After: &first.End, File: first.File}
			if err := p.call(proto.MethodChatSubscribe, params, nil); err != nil {
				t.Fatal(err)
			}
			if !tc.unreadable {
				clear := chatEvent(t, p)
				if clear.Reset || clear.Ended || clear.File != "" || clear.Start != first.End || clear.End != first.End || len(clear.Rows) != 0 ||
					clear.Agents == nil || !clear.Agents.Empty() || clear.Delegations == nil || !clear.Delegations.Empty() {
					t.Fatal("resume did not send both empty snapshots at the old cursor")
				}
				checkChatBudgetEvents(t, clear)
			}
			chatAgentsNoEvent(t, p, 1400*time.Millisecond)
		})
	}
}

func TestChatBudgetOrdinaryFrame(t *testing.T) {
	var agents proto.ChatAgents
	for i := range 120 {
		agents.Subagents = append(agents.Subagents, proto.ChatSubagent{ID: fmt.Sprintf("a%d", i), State: proto.ChatAgentDone, Label: strings.Repeat("<", proto.MaxChatAgentLabelBytes)})
	}
	var checks []proto.CheckResult
	for range proto.MaxDelegationChecks {
		checks = append(checks, proto.CheckResult{Cmd: "true", Tail: strings.Repeat("<", proto.MaxChatDelegationTail)})
	}
	delegations := proto.ChatDelegations{Rounds: []proto.ChatDelegation{{ID: testSpawnID, Name: "task", Round: 1, Verdict: proto.VerdictDone, CheckResults: checks}}}
	row := strings.Repeat("x", 200<<10)
	event := proto.ChatRowsParams{SubscriptionID: "cs_frame", Start: 5, End: 8, Agents: &agents, Delegations: &delegations, Rows: []proto.ChatRow{
		{Offset: 5, Kind: proto.ChatKindText, Text: row}, {Offset: 6, Kind: proto.ChatKindText, Text: row}, {Offset: 7, Kind: proto.ChatKindText, Text: row},
	}}
	if size := chatBudgetWireSize(t, event); size <= maxChatRowsWithSnapshotsBytes || size > proto.MaxMessageSize {
		t.Fatalf("fixture should require splitting before the writer limit, got %d bytes", size)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server, client := net.Pipe()
	var q *chatSubscriptionQueue
	serverConn := proto.NewConn(server, proto.ConnOptions{Handler: func(_ context.Context, req *proto.Request) (any, error) {
		if err := q.notifyChatRows(req, event, chatSubscriptionValues{}); err != nil {
			return nil, err
		}
		short := event
		short.Rows = short.Rows[:1]
		return nil, q.notifyChatRows(req, short, chatSubscriptionValues{})
	}})
	notifications := make(chan methodNotification, 4)
	clientConn := proto.NewConn(client, proto.ConnOptions{OnNotify: func(method string, raw json.RawMessage) {
		notifications <- methodNotification{method, raw}
	}})
	t.Cleanup(func() { clientConn.Close(); serverConn.Close() })
	go serverConn.Run()
	go clientConn.Run()
	p := &servePeer{conn: clientConn, ctx: ctx, notifications: notifications}
	if err := p.call("test.chatBudget", nil, nil); err != nil {
		t.Fatal(err)
	}
	first, second, short := chatEvent(t, p), chatEvent(t, p), chatEvent(t, p)
	if first.Reset || first.Start != event.Start || first.End != event.End || !reflect.DeepEqual(first.Rows, event.Rows) || first.Agents != nil || first.Delegations != nil {
		t.Fatal("ordinary frame did not preserve its rows and cursor")
	}
	if second.Reset || second.Start != event.End || second.End != event.End || second.Rows == nil || len(second.Rows) != 0 || !reflect.DeepEqual(second.Agents, &agents) || !reflect.DeepEqual(second.Delegations, &delegations) {
		t.Fatal("ordinary frame did not send both snapshots immediately afterwards")
	}
	if len(short.Rows) != 1 || short.Agents == nil || short.Delegations == nil {
		t.Fatal("a short event unnecessarily split snapshots")
	}
	checkChatBudgetEvents(t, first, second, short)
}

func chatBudgetWireSize(t *testing.T, event proto.ChatRowsParams) int {
	t.Helper()
	payload, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := json.Marshal(proto.Message{JSONRPC: "2.0", Method: proto.NotifyChatRows, Params: payload})
	if err != nil {
		t.Fatal(err)
	}
	return len(frame)
}

func checkChatBudgetEvents(t *testing.T, events ...proto.ChatRowsParams) {
	t.Helper()
	for i, event := range events {
		if size := chatBudgetWireSize(t, event); size > proto.MaxMessageSize || event.Validate() != nil {
			t.Fatalf("event %d invalid or too large (%d bytes)", i, size)
		}
	}
}
