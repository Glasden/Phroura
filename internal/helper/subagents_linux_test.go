package helper

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func subagentsSubscribeTest(t *testing.T, p *servePeer, record string) proto.SubagentsChangedParams {
	t.Helper()
	if err := p.call(proto.MethodSubagentsSubscribe, proto.SubagentsSubscribeParams{SubscriptionID: "sa_test", Agent: proto.AgentClaude, Path: record}, nil); err != nil {
		t.Fatal(err)
	}
	return subagentsEvent(t, p)
}

func subagentsEvent(t *testing.T, p *servePeer) proto.SubagentsChangedParams {
	t.Helper()
	var event proto.SubagentsChangedParams
	waitMethodNotification(t, p, proto.NotifySubagentsChanged, &event)
	if err := event.Validate(); err != nil {
		t.Fatal(err)
	}
	return event
}

func subagentsNoEvent(t *testing.T, p *servePeer, duration time.Duration) {
	t.Helper()
	timer := time.NewTimer(duration)
	defer timer.Stop()
	for {
		select {
		case event := <-p.notifications:
			if event.method == proto.NotifySubagentsChanged {
				t.Fatalf("unexpected subagents event: %s", event.raw)
			}
		case <-timer.C:
			return
		}
	}
}

func TestSubagentsEmptyReplyOrder(t *testing.T) {
	record := chatTestFile(t, "")
	env := testMethodEnv(t)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	env.Stdin = inR
	exited := make(chan int, 1)
	go func() { exited <- Run(env, []string{"serve", "--stdio"}, outW, io.Discard); outW.Close() }()
	defer func() {
		inW.Close()
		outR.Close()
		select {
		case <-exited:
		case <-time.After(time.Second):
			t.Error("serve did not stop")
		}
	}()
	scanner := bufio.NewScanner(outR)
	write := func(v any) { b, _ := json.Marshal(v); go func() { inW.Write(append(b, '\n')) }() }
	write(map[string]any{"jsonrpc": "2.0", "id": 0, "method": "hello", "params": proto.ServeHelloParams{Protocol: proto.Version}})
	if !scanner.Scan() {
		t.Fatal("hello missing")
	}
	write(map[string]any{"jsonrpc": "2.0", "id": 1, "method": proto.MethodSubagentsSubscribe, "params": proto.SubagentsSubscribeParams{SubscriptionID: "sa_test", Agent: "claude", Path: record}})
	if !scanner.Scan() || !strings.Contains(scanner.Text(), `"result":{}`) || !strings.Contains(scanner.Text(), `"id":1`) {
		t.Fatalf("result must be first: %s", scanner.Text())
	}
	if !scanner.Scan() {
		t.Fatal("first event missing")
	}
	var event struct {
		Method string                     `json:"method"`
		Params map[string]json.RawMessage `json:"params"`
	}
	if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Method != proto.NotifySubagentsChanged || len(event.Params) != 1 || string(event.Params["subscriptionId"]) != `"sa_test"` {
		t.Fatalf("empty snapshot must omit both fields: %s", scanner.Text())
	}
}

func TestSubagentsCompleteSnapshots(t *testing.T) {
	env, record := chatAgentsFixture(t, "done", false)
	conversation := strings.TrimSuffix(path.Base(record), ".jsonl")
	m := delegateCLIMeta(env, 1450, "task")
	chatDelegationWrite(t, env, m, delegation.Caller{Conversation: conversation}, delegation.Caller{}, "STATUS: done\nSummary.")
	root, err := spawnDirectory(env, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: env.now().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	p := newServePeer(t, env)
	p.hello(t)
	first := subagentsSubscribeTest(t, p, record)
	if first.Agents == nil || first.Delegations == nil || len(first.Agents.Subagents) != 1 || len(first.Delegations.Rounds) != 1 || first.Agents.Subagents[0].StartedAt == "" || first.Agents.Subagents[0].EndedAt == "" {
		t.Fatal("first snapshot missing data or times")
	}
	subagentsNoEvent(t, p, 1300*time.Millisecond)
	meta := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a88e9e908d2e49469.meta.json")
	writeTestFile(t, meta, `{"finished":true,"description":"changed"}`)
	next := subagentsEvent(t, p)
	if next.Agents == nil || next.Agents.Subagents[0].Label != "changed" || !reflect.DeepEqual(next.Delegations, first.Delegations) {
		t.Fatal("agents change omitted unchanged delegations")
	}
	if err := spawnAtomic(root, "brief.md", []byte("changed brief\n")); err != nil {
		t.Fatal(err)
	}
	subagentsNoEvent(t, p, 650*time.Millisecond)
	next = subagentsEvent(t, p)
	if next.Agents == nil || next.Agents.Subagents[0].Label != "changed" || next.Delegations == nil || next.Delegations.Rounds[0].Brief != "changed brief\n" {
		t.Fatal("delegations change omitted unchanged agents")
	}
	if err := os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	next = subagentsEvent(t, p)
	if next.Agents != nil || next.Delegations == nil {
		t.Fatal("removed agents did not clear independently")
	}
	if err := p.call(proto.MethodSubagentsUnsubscribe, proto.SubagentsUnsubscribeParams{SubscriptionID: "sa_test"}, nil); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, meta, `{"finished":true}`)
	subagentsNoEvent(t, p, 1200*time.Millisecond)
	requireCode(t, p.call(proto.MethodSubagentsUnsubscribe, proto.SubagentsUnsubscribeParams{SubscriptionID: "sa_test"}, nil), proto.CodeNotFound)
}

func TestSubagentsMissingRecordAndRecovery(t *testing.T) {
	env := testMethodEnv(t)
	record := path.Join(t.TempDir(), "projects/new/chat.jsonl")
	p := newServePeer(t, env)
	p.hello(t)
	first := subagentsSubscribeTest(t, p, record)
	if first.Agents != nil || first.Delegations != nil {
		t.Fatal(first)
	}
	meta := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a1.meta.json")
	// The main transcript never needs to exist, even when its siblings do.
	writeTestFile(t, meta, `{"finished":true,"description":"appeared"}`)
	if next := subagentsEvent(t, p); next.Agents == nil || next.Agents.Subagents[0].Label != "appeared" {
		t.Fatal(next)
	}
	writeTestFile(t, meta, "{broken")
	if next := subagentsEvent(t, p); next.Agents != nil || next.Delegations != nil {
		t.Fatal("failed read did not clear snapshot")
	}
	writeTestFile(t, meta, `{"finished":true}`)
	if next := subagentsEvent(t, p); next.Agents == nil {
		t.Fatal("failed read ended subscription")
	}
}

func TestSubagentsValidationAndLimits(t *testing.T) {
	env := testMethodEnv(t)
	p := newServePeer(t, env)
	p.hello(t)
	record := chatTestFile(t, chatUserLine("SUBAGENTS_TEXT_SENTINEL"))
	subscribe := func(id, agent, file string) error {
		return p.call(proto.MethodSubagentsSubscribe, proto.SubagentsSubscribeParams{SubscriptionID: id, Agent: agent, Path: file}, nil)
	}
	for _, invalid := range []proto.SubagentsSubscribeParams{
		{SubscriptionID: "bad", Agent: "claude", Path: record},
		{SubscriptionID: "sa_bad", Agent: "claude", Path: "relative.jsonl"},
		{SubscriptionID: "sa_bad", Agent: "claude", Path: path.Dir(record) + "/../chat.jsonl"},
		{SubscriptionID: "sa_bad", Agent: "bad kind", Path: record},
	} {
		requireCode(t, p.call(proto.MethodSubagentsSubscribe, invalid, nil), proto.CodeInvalidParams)
	}
	requireCode(t, p.call(proto.MethodSubagentsUnsubscribe, proto.SubagentsUnsubscribeParams{SubscriptionID: "bad"}, nil), proto.CodeInvalidParams)
	requireCode(t, p.call(proto.MethodSubagentsSubscribe, map[string]any{"subscriptionId": 42}, nil), proto.CodeInvalidParams)
	requireCode(t, subscribe("sa_bad", proto.AgentPi, record), proto.CodeNotFound)
	requireCode(t, subscribe("sa_bad", proto.AgentGemini, record), proto.CodeUnsupported)
	requireCode(t, subscribe("sa_bad", proto.AgentOpenCode, record), proto.CodeUnsupported)
	requireCode(t, subscribe("sa_bad", "unknown", record), proto.CodeUnsupported)

	// Pi has transcript Chat but no reader for native subagents or delegation
	// rounds. A valid transcript returns the same empty snapshot as any other
	// file-backed Chat with no subagent data.
	piRecord := path.Join(t.TempDir(), "sessions", "project", "chat.jsonl")
	if err := subscribe("sa_pi", proto.AgentPi, piRecord); err != nil {
		t.Fatal(err)
	}
	if event := subagentsEvent(t, p); event.SubscriptionID != "sa_pi" || event.Agents != nil || event.Delegations != nil {
		t.Fatalf("expected an empty Pi subagents snapshot: %+v", event)
	}
	if err := p.call(proto.MethodSubagentsUnsubscribe, proto.SubagentsUnsubscribeParams{SubscriptionID: "sa_pi"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"wrong layout", "subagent", "symlink", "FIFO", "directory"} {
		t.Run(kind, func(t *testing.T) {
			name := record + "-" + kind + ".jsonl"
			switch kind {
			case "wrong layout":
				name = path.Join(t.TempDir(), "wrong.jsonl")
			case "subagent":
				name = path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a1.jsonl")
				writeTestFile(t, name, "")
			case "symlink":
				if err := os.Symlink(record, name); err != nil {
					t.Fatal(err)
				}
			case "FIFO":
				if err := syscall.Mkfifo(name, 0600); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(name, 0700); err != nil {
					t.Fatal(err)
				}
			}
			e := requireCode(t, subscribe("sa_bad", "claude", name), proto.CodeNotFound)
			if strings.Contains(e.Message, name) {
				t.Fatal("error leaked path")
			}
		})
	}
	for i := range proto.MaxSubagentsSubscriptions {
		if err := subscribe(fmt.Sprintf("sa_%d", i), "claude", record); err != nil {
			t.Fatal(err)
		}
		subagentsEvent(t, p)
	}
	requireCode(t, subscribe("sa_0", "claude", record), proto.CodeInvalidParams)
	requireCode(t, subscribe("sa_overflow", "claude", record), proto.CodeTooLarge)
	// Chat has a separate limit and can still subscribe.
	chatSubscribeTest(t, p, record, 100)
	if err := p.call(proto.MethodSubagentsUnsubscribe, proto.SubagentsUnsubscribeParams{SubscriptionID: "sa_0"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := subscribe("sa_0", "claude", record); err != nil {
		t.Fatal(err)
	}
	subagentsEvent(t, p)
	if strings.Contains(p.logs.String(), record) || strings.Contains(p.logs.String(), "SUBAGENTS_TEXT_SENTINEL") {
		t.Fatal("logs leaked content or path")
	}
}

func TestSubagentsForeignOwner(t *testing.T) {
	env := testMethodEnv(t)
	env.Getuid = func() int { return os.Getuid() + 1 }
	p := newServePeer(t, env)
	p.hello(t)
	record := chatTestFile(t, "")
	requireCode(t, p.call(proto.MethodSubagentsSubscribe, proto.SubagentsSubscribeParams{SubscriptionID: "sa_foreign", Agent: "claude", Path: record}, nil), proto.CodeNotFound)
}

func TestSubagentsOtherChatAdapters(t *testing.T) {
	for _, agent := range []string{proto.AgentCodex, proto.AgentAgy} {
		t.Run(agent, func(t *testing.T) {
			env := testMethodEnv(t)
			conversation := "chat"
			record := path.Join(t.TempDir(), "sessions/2026/11/09/rollout-chat.jsonl")
			if agent == proto.AgentAgy {
				conversation = agySpawnConversation
				record = agyTranscript(t.TempDir(), conversation)
			}
			m := delegateCLIMeta(env, 1451, "task")
			chatDelegationWrite(t, env, m, delegation.Caller{Conversation: conversation}, delegation.Caller{}, "STATUS: done\nSummary.")
			p := newServePeer(t, env)
			p.hello(t)
			if err := p.call(proto.MethodSubagentsSubscribe, proto.SubagentsSubscribeParams{SubscriptionID: "sa_other", Agent: agent, Path: record}, nil); err != nil {
				t.Fatal(err)
			}
			first := subagentsEvent(t, p)
			if first.Agents != nil || (first.Delegations != nil) != (agent == proto.AgentAgy) {
				t.Fatal("adapter supplied wrong snapshot capabilities")
			}
		})
	}
}

func TestSubagentsAgyRejectsChildRecord(t *testing.T) {
	env := testMethodEnv(t)
	record := agyTranscript(t.TempDir(), agyRevisionSender)
	p := newServePeer(t, env)
	p.hello(t)
	params := proto.SubagentsSubscribeParams{SubscriptionID: "sa_gy", Agent: proto.AgentAgy, Path: record}

	if err := p.call(proto.MethodSubagentsSubscribe, params, nil); err != nil {
		t.Fatal(err)
	}
	if first := subagentsEvent(t, p); first.Agents != nil || first.Delegations != nil {
		t.Fatal("missing transcript supplied a snapshot")
	}
	if err := p.call(proto.MethodSubagentsUnsubscribe, proto.SubagentsUnsubscribeParams{SubscriptionID: params.SubscriptionID}, nil); err != nil {
		t.Fatal(err)
	}

	child := agyRevisionLine("SYSTEM_MESSAGE", 0, "DONE", agyRevisionMessage("system", "[swarm] new board message #1"))
	writeTestFile(t, record, child)
	requireCode(t, p.call(proto.MethodSubagentsSubscribe, params, nil), proto.CodeNotFound)

	first := agyRevisionLine("USER_INPUT", 0, "DONE", "<USER_REQUEST>prompt</USER_REQUEST>")
	writeTestFile(t, record, first+child)
	if err := p.call(proto.MethodSubagentsSubscribe, params, nil); err != nil {
		t.Fatal(err)
	}
	subagentsEvent(t, p)
}

func TestSubagentsPruneExitedWorkers(t *testing.T) {
	done := make(chan struct{})
	close(done)
	s := serveState{subagents: map[string]*subagentsSubscription{"sa_old": {done: done}, "sa_live": {done: make(chan struct{})}}}
	s.pruneSubagents()
	if len(s.subagents) != 1 || s.subagents["sa_live"] == nil {
		t.Fatal("prune retained exited worker or dropped live worker")
	}
}
