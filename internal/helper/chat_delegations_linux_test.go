package helper

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestChatDelegationsSubscription(t *testing.T) {
	env, record := chatAgentsFixture(t, "done", false)
	conversation := strings.TrimSuffix(path.Base(record), ".jsonl")
	m := delegateCLIMeta(env, 1400, "task")
	chatDelegationWrite(t, env, m, delegation.Caller{Conversation: conversation, Task: "task-id"}, delegation.Caller{}, "STATUS: done\nSummary.")
	// A stable settled snapshot requires serve's end.json. Before it exists,
	// the round keeps being evaluated, including its elapsed seconds.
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
	first := chatSubscribeTest(t, p, record, 100)
	if !first.Reset || first.File == "" || first.Delegations == nil || len(first.Delegations.Rounds) != 1 || first.Agents == nil {
		t.Fatal("reset missing snapshots")
	}
	var history map[string]json.RawMessage
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: first.End}, &history); err != nil {
		t.Fatal(err)
	}
	if _, exists := history["delegations"]; exists {
		t.Fatal("history carried delegations")
	}
	chatAgentsNoEvent(t, p, 1400*time.Millisecond)
	// Both independent directory snapshots change in the same poll.
	meta := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a88e9e908d2e49469.meta.json")
	writeTestFile(t, meta, `{"finished":true,"description":"changed label"}`)
	if err := spawnAtomic(root, "brief.md", []byte("new brief\n")); err != nil {
		t.Fatal(err)
	}
	event := chatEvent(t, p)
	if event.Reset || event.Start != first.End || event.End != first.End || event.Rows == nil || len(event.Rows) != 0 || event.Delegations == nil || event.Delegations.Rounds[0].Brief != "new brief\n" || event.Agents == nil || event.Agents.Subagents[0].Label != "changed label" {
		t.Fatal("changed event did not combine snapshots")
	}
	if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
		t.Fatal(err)
	}
	after := first.End
	if err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: proto.AgentClaude, Path: record, After: &after, File: first.File}, nil); err != nil {
		t.Fatal(err)
	}
	resumed := chatEvent(t, p)
	if resumed.Reset || resumed.Delegations == nil || resumed.Start != after || resumed.End != after || len(resumed.Rows) != 0 {
		t.Fatal("resume omitted first snapshot")
	}
	chatAgentsNoEvent(t, p, 1400*time.Millisecond)
	dir, _ := spawnPath(env, m.ID)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	empty := chatEvent(t, p)
	if empty.Delegations == nil || !empty.Delegations.Empty() || empty.Start != after || empty.End != after {
		t.Fatal("removed round did not clear snapshot")
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	ended := chatEvent(t, p)
	if !ended.Ended || ended.Delegations != nil {
		t.Fatal("ended carried delegations")
	}
}
func TestChatDelegationsMissingRecordReset(t *testing.T) {
	env := testMethodEnv(t)
	record := chatTestFile(t, chatUserLine("hello"))
	m := delegateCLIMeta(env, 1401, "task")
	chatDelegationWrite(t, env, m, delegation.Caller{Conversation: "chat"}, delegation.Caller{}, "STATUS: done\nSummary.")
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	p := newServePeer(t, env)
	p.hello(t)
	empty := chatSubscribeTest(t, p, record, 100)
	if !empty.Reset || empty.File != "" || empty.Delegations != nil {
		t.Fatal("fileless reset carried delegations")
	}
	writeTestFile(t, record, chatUserLine("created"))
	reset := chatEvent(t, p)
	if !reset.Reset || reset.File == "" || reset.Delegations == nil {
		t.Fatal("created record reset missing delegations")
	}
}
func TestChatDelegationsSubagentSubscription(t *testing.T) {
	env, record := chatAgentsFixture(t, "permission", false)
	sub := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a91171296a6e2724e.jsonl")
	m := delegateCLIMeta(env, 1402, "task")
	// Even a caller equal to the subagent filename must not enable this snapshot.
	chatDelegationWrite(t, env, m, delegation.Caller{Conversation: "agent-a91171296a6e2724e"}, delegation.Caller{}, "STATUS: done\nSummary.")
	p := newServePeer(t, env)
	p.hello(t)
	first := chatSubscribeTest(t, p, sub, 100)
	if !first.Reset || first.File == "" || first.Delegations != nil {
		t.Fatal("subagent carried delegations")
	}
	chatAgentsNoEvent(t, p, 1400*time.Millisecond)
}

func TestChatDelegationsSpecialFiles(t *testing.T) {
	for _, kind := range []string{"symlink", "FIFO"} {
		t.Run(kind, func(t *testing.T) {
			env := delegateCLIEnv(t)
			m := delegateCLIMeta(env, 1700, "task")
			chatDelegationWrite(t, env, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "STATUS: done\nSummary.")
			dir, _ := spawnPath(env, m.ID)
			target := path.Join(dir, "result.json")
			if kind == "symlink" {
				if err := os.Symlink(proto.SpawnResultFile, target); err != nil {
					t.Fatal(err)
				}
			} else if err := syscall.Mkfifo(target, 0600); err != nil {
				t.Fatal(err)
			}
			row := chatDelegationOne(t, env, "parent", &chatDelegationsCache{})
			if row.Changes != nil || row.GitError != "" {
				t.Fatal("special file supplied result")
			}
		})
	}
}
func TestChatDelegationsDirectoryDisappearsDuringRead(t *testing.T) {
	env := delegateCLIEnv(t)
	m := delegateCLIMeta(env, 1701, "task")
	chatDelegationWrite(t, env, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "")
	dir, _ := spawnPath(env, m.ID)
	now := env.now()
	removed := false
	env.Now = func() time.Time {
		if !removed {
			removed = true
			if err := os.RemoveAll(dir); err != nil {
				t.Error(err)
			}
		}
		return now
	}
	var cache chatDelegationsCache
	got := readChatDelegations(env, "parent", &cache)
	if !removed || !got.Empty() || len(cache.rounds) != 0 || !got.Valid() {
		t.Fatal("round removed during fold survived")
	}
}
