package helper

import (
	"encoding/json"
	"strings"

	"phroura/internal/proto"
)

type codexAgent struct{}

func (codexAgent) Kind() string { return proto.AgentCodex }

func (codexAgent) MatchProcess(comm, _ string) bool {
	return comm == "codex" || strings.HasPrefix(comm, "codex-")
}

// Until stdin hooks are supported, even a call without arguments is notify.
func (codexAgent) HookSource(_ []string) hookSource { return hookLastArg }

var codexHookEvents = []hookEvent{{"agent-turn-complete", proto.StateIdle}}

func (codexAgent) HookEvents(src hookSource) []hookEvent {
	if src == hookLastArg {
		return codexHookEvents
	}
	return nil
}

func (a codexAgent) ParseHook(src hookSource, input []byte) (*proto.SessionStatusParams, error) {
	if src != hookLastArg {
		return nil, nil
	}
	var event struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread-id"`
		CWD      string `json:"cwd"`
	}
	if err := json.Unmarshal(input, &event); err != nil {
		return nil, err
	}
	for _, hook := range a.HookEvents(src) {
		if hook.Name == event.Type {
			return &proto.SessionStatusParams{State: hook.State, Agent: &proto.StatusAgent{
				SessionID: event.ThreadID, CWD: event.CWD,
			}}, nil
		}
	}
	return nil, nil
}
