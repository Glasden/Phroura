package helper

import (
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func delegationCallerEnv(t *testing.T, env Env, conversation, task string) Env {
	t.Helper()
	old := env.Getenv
	env.Getenv = func(key string) string {
		if key == "CLAUDE_CODE_SESSION_ID" {
			return conversation
		}
		if old != nil {
			return old(key)
		}
		return ""
	}
	spawnFakeNamedStat(t, env, env.getppid(), "claude", 1, "S", "100")
	fd := path.Join(env.ProcRoot, "self/fd")
	if err := os.MkdirAll(fd, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/tmp/claude-1000/old-conversation/tasks/"+task+".output", path.Join(fd, "1")); err != nil {
		t.Fatal(err)
	}
	return env
}
func TestClaudeDelegationCaller(t *testing.T) {
	for _, tc := range []struct{ conversation, target, wantConversation, wantTask string }{
		{"current-session", "/tmp/old-session/tasks/byqmd2h63.output", "current-session", "byqmd2h63"},
		{"current-session", "pipe:[123]", "current-session", ""},
		{"bad/id", "/tmp/tasks/bad.id.output", "", ""},
		{strings.Repeat("x", 65), "/tmp/tasks/valid_1.output", "", "valid_1"},
		{"valid", "/tmp/not-tasks/t.output", "valid", ""},
		{"valid", "/tmp/tasks/t.output (deleted)", "valid", ""},
	} {
		t.Run(tc.target, func(t *testing.T) {
			e := Env{ProcRoot: t.TempDir(), Getenv: mapEnv(map[string]string{"CLAUDE_CODE_SESSION_ID": tc.conversation})}
			fd := path.Join(e.ProcRoot, "self/fd")
			if err := os.MkdirAll(fd, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(tc.target, path.Join(fd, "1")); err != nil {
				t.Fatal(err)
			}
			conversation, task := (claudeAgent{}).DelegationCaller(e)
			if conversation != tc.wantConversation || task != tc.wantTask {
				t.Fatalf("caller=%q/%q", conversation, task)
			}
		})
	}
	e := delegateCLIEnv(t)
	e = delegationCallerEnv(t, e, "conversation", "task")
	c := &cli{env: e}
	if got := c.delegationCaller(); got != (delegation.Caller{Conversation: "conversation", Task: "task"}) {
		t.Fatal(got)
	}
	spawnFakeNamedStat(t, e, e.getppid(), "codex", 1, "S", "100")
	if got := c.delegationCaller(); got != (delegation.Caller{}) {
		t.Fatal(got)
	}
	spawnFakeNamedStat(t, e, e.getppid(), "shell", 1, "S", "100")
	if got := c.delegationCaller(); got != (delegation.Caller{}) {
		t.Fatal(got)
	}
}
func TestClaudeChatConversation(t *testing.T) {
	for _, tc := range []struct {
		path, id string
		ok       bool
	}{
		{"/tmp/config/projects/-home-u-proj/main_1.jsonl", "main_1", true},
		{"/tmp/config/projects/-home-u-proj/invalid.id.jsonl", "", false},
		{"/tmp/config/projects/-home-u-proj/main/subagents/agent-child.jsonl", "", false},
		{"/tmp/config/projects/-home-u-proj/../main.jsonl", "", false},
	} {
		id, ok := (claudeAgent{}).ChatConversation(tc.path)
		if ok != tc.ok || ok && id != tc.id {
			t.Fatalf("%s: %q %v", tc.path, id, ok)
		}
	}
	// ADR-0065 added agy; a task id stays Claude's alone.
	var callers, conversations []string
	for _, a := range capable[delegationCaller]() {
		callers = append(callers, a.Kind())
	}
	for _, a := range capable[chatConversationReader]() {
		conversations = append(conversations, a.Kind())
	}
	want := []string{proto.AgentClaude, proto.AgentAgy}
	if !slices.Equal(callers, want) || !slices.Equal(conversations, want) {
		t.Fatalf("capability sets = %v, %v", callers, conversations)
	}
}
