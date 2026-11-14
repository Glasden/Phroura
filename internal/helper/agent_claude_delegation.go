package helper

import (
	"os"
	"path"
	"strings"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func (claudeAgent) DelegationCaller(env Env) (conversation, task string) {
	conversation = env.getenv("CLAUDE_CODE_SESSION_ID")
	if !proto.ValidChatAgentID(conversation) {
		conversation = ""
	}
	if env.ProcRoot != "" {
		target, err := os.Readlink(path.Join(env.ProcRoot, "self/fd/1"))
		if err == nil && path.Base(path.Dir(target)) == "tasks" && strings.HasSuffix(target, ".output") {
			task = strings.TrimSuffix(path.Base(target), ".output")
			if !proto.ValidChatAgentID(task) {
				task = ""
			}
		}
	}
	return
}

func (a claudeAgent) ChatConversation(record string) (string, bool) {
	if !a.ChatPath(record) {
		return "", false
	}
	id := strings.TrimSuffix(path.Base(record), ".jsonl")
	return id, proto.ValidChatAgentID(id)
}

func (c *cli) delegationCaller() delegation.Caller {
	origin := DetectOrigin(c.env)
	if origin.Agent != nil {
		if reader, ok := lookupAdapter(origin.Agent.Kind).(delegationCaller); ok {
			conversation, task := reader.DelegationCaller(c.env)
			caller := delegation.Caller{Conversation: conversation, Task: task}
			if conversation != "" && !c.started.IsZero() {
				caller.At = c.started.UTC().Format(time.RFC3339Nano)
			}
			return caller
		}
	}
	return delegation.Caller{}
}
