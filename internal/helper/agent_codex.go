package helper

import (
	"encoding/json"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

type codexAgent struct{}

func (codexAgent) Kind() string { return proto.AgentCodex }

func (codexAgent) MatchProcess(comm, _ string) bool {
	return comm == "codex" || strings.HasPrefix(comm, "codex-")
}

// SharedProcess is Codex's app-server: by default the TUI starts one as a
// daemon that outlives it and that every later TUI uses, and hooks, notify
// and the agent's commands run there (spikes/04-codex-hooks). The
// subcommand is matched by position, so a prompt that mentions it, as in
// codex "fix the app-server", is still a TUI; a daemon is also told by its
// flag, whatever global options come first.
func (codexAgent) SharedProcess(argv []string) bool {
	return len(argv) > 1 && argv[1] == "app-server" || slices.Contains(argv, "--managed-daemon")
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

func (codexAgent) SetupTargets(dir string, env setupEnv) []setupTarget {
	return []setupTarget{
		{Kind: proto.SetupHooks, Name: "hooks.json", Missing: []byte("{}"),
			Transform: func(old []byte) ([]byte, error) { return setupCodexHooks(old, env.Helper) },
			Plan: func(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
				return setupPlanHooks(old, setupCodexHookFile(env.Helper), remove)
			},
			Approval: func(old, next []byte) (string, string) { return setupCodexApproval(dir, env.Helper, old, next) }},
		{Kind: proto.SetupNotify, Name: "config.toml", Plan: func(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
			return setupNotifyPlan(old, env.Helper, remove)
		}, Transform: func(old []byte) ([]byte, error) { return setupCodexNotify(old, env.Helper) }},
		{Kind: proto.SetupRules, DeleteFile: true, Name: "rules/phroura.rules", Missing: codexRules(), Transform: setupCodexRules},
		{Kind: proto.SetupDocs, Name: "AGENTS.md", Transform: setupAgentBlock, Plan: setupDocsPlan},
	}
}

func (codexAgent) HookSource(args []string) hookSource {
	if len(args) == 0 {
		return hookStdin
	}
	return hookLastArg
}

var codexHookEvents = []hookEvent{
	{Name: "SessionStart", State: proto.StateIdle},
	{Name: "UserPromptSubmit", State: proto.StateRunning},
	{Name: "PermissionRequest", State: proto.StateWaiting},
	{Name: "PostToolUse", State: proto.StateRunning},
	{Name: "Stop", State: proto.StateIdle, TurnEnd: true},
	{Name: "Interrupt", State: proto.StateIdle},
	{Name: "SessionEnd", State: proto.StateEnded},
}

var codexNotifyEvents = []hookEvent{{Name: "agent-turn-complete", State: proto.StateIdle, TurnEnd: true}}

func (codexAgent) HookEvents(src hookSource) []hookEvent {
	if src == hookLastArg {
		return codexNotifyEvents
	}
	if src == hookStdin {
		return codexHookEvents
	}
	return nil
}

func (a codexAgent) ParseHook(src hookSource, input []byte) (*proto.SessionStatusParams, error) {
	if src == hookStdin {
		var event struct {
			Event          string `json:"hook_event_name"`
			SessionID      string `json:"session_id"`
			TranscriptPath string `json:"transcript_path"`
			CWD            string `json:"cwd"`
			AgentID        string `json:"agent_id"`
		}
		if err := json.Unmarshal(input, &event); err != nil {
			return nil, err
		}
		if event.AgentID != "" && event.Event != "PermissionRequest" {
			return nil, nil
		}
		for _, hook := range a.HookEvents(src) {
			if hook.Name == event.Event {
				return &proto.SessionStatusParams{State: hook.State, TurnEnd: hook.TurnEnd, Agent: &proto.StatusAgent{
					SessionID: event.SessionID, TranscriptPath: event.TranscriptPath, CWD: event.CWD,
				}}, nil
			}
		}
		return nil, nil
	}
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
