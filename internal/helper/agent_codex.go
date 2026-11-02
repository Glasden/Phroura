package helper

import (
	"encoding/json"
	"path"
	"strings"
	"time"

	"phroura/internal/proto"
)

type codexAgent struct{}

func (codexAgent) Kind() string { return proto.AgentCodex }

func (codexAgent) MatchProcess(comm, _ string) bool {
	return comm == "codex" || strings.HasPrefix(comm, "codex-")
}

func (codexAgent) FindTranscripts(s *sessionScan, root string, since time.Time) {
	s.codexCandidates(root, path.Join(root, "sessions"), 0, since)
}

func (codexAgent) ReadTranscript(s *sessionScan, c sessionCandidate) (sessionRecord, bool) {
	head, _, ok := s.readWindows(c.name, c.info.Size(), sessionWindow, true)
	if !ok || s.ctx.Err() != nil {
		return sessionRecord{}, false
	}
	return codexSession(head, c.info.ModTime()), true
}

func (codexAgent) Titles(s *sessionScan, root string) map[string]string {
	return s.codexTitles(root)
}

func (codexAgent) SetupTargets(_ string, env setupEnv) []setupTarget {
	return []setupTarget{
		{Kind: proto.SetupHooks, Name: "config.toml", Transform: func(old []byte) ([]byte, error) { return setupCodexNotify(old, env.Helper) }},
		{Kind: proto.SetupDocs, Name: "AGENTS.md", Transform: setupAgentBlock},
	}
}

// Until stdin hooks are supported, even a call without arguments is notify.
func (codexAgent) HookSource(_ []string) hookSource { return hookLastArg }

var codexHookEvents = []hookEvent{{Name: "agent-turn-complete", State: proto.StateIdle, TurnEnd: true}}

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
			return &proto.SessionStatusParams{State: hook.State, TurnEnd: hook.TurnEnd, Agent: &proto.StatusAgent{
				SessionID: event.ThreadID, CWD: event.CWD,
			}}, nil
		}
	}
	return nil, nil
}
