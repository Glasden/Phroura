package helper

import (
	"bytes"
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
		{Kind: proto.SetupKeys, Name: "config.toml", Optional: true, Plan: setupCodexKeys,
			AfterSetup: func(mode string, result proto.SetupTarget, now func() time.Time) {
				finishCodexKeysSetup(env.Home, mode, result, now)
			}},
		setupOTelTarget(env.Home, "config.toml", nil, setupCodexOTel),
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
	{Name: "SubagentStart"},
	{Name: "SubagentStop"},
	// The question dialog tells nothing else: it has no PermissionRequest (ADR-0017).
	{Name: "PreToolUse", State: proto.StateWaiting, Matcher: "^" + codexQuestionTool + "$"},
}

// codexQuestionTool is the tool behind Codex's question dialog, under this name for
// hooks too (spikes/07-spawn).
const codexQuestionTool = "request_user_input"

var codexNotifyEvents = []hookEvent{{Name: "agent-turn-complete", State: proto.StateIdle, TurnEnd: true}}

// HookStateWaiting reads what a waiting turn waits for (§7.5): its hooks
// tell a permission request and its question tool; notify tells neither.
func (codexAgent) HookStateWaiting(source hookSource, input []byte) string {
	if source != hookStdin {
		return ""
	}
	var event struct {
		HookEvent string `json:"hook_event_name"`
		Tool      string `json:"tool_name"`
	}
	if json.Unmarshal(input, &event) != nil {
		return ""
	}
	switch {
	case event.HookEvent == "PermissionRequest":
		return proto.AgentWaitingPermission
	case event.HookEvent == "PreToolUse" && event.Tool == "request_user_input":
		return proto.AgentWaitingQuestion
	}
	return ""
}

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
			Event          string          `json:"hook_event_name"`
			SessionID      string          `json:"session_id"`
			TranscriptPath string          `json:"transcript_path"`
			CWD            string          `json:"cwd"`
			AgentID        string          `json:"agent_id"`
			ToolName       string          `json:"tool_name"`
			Reply          json.RawMessage `json:"last_assistant_message"`
		}
		if err := json.Unmarshal(input, &event); err != nil {
			return nil, err
		}
		// A dialog is the user's, a subagent's too. A hand-written matcher wider than
		// ours must not say every tool is waiting.
		waits := event.Event == "PermissionRequest" || event.Event == "PreToolUse"
		if event.Event == "PreToolUse" && event.ToolName != codexQuestionTool {
			return nil, nil
		}
		if event.Event == "SubagentStart" || event.Event == "SubagentStop" || event.AgentID != "" && !waits {
			return nil, nil
		}
		if event.AgentID != "" {
			// A child can tell its parent to show waiting, but it owns a different rollout.
			event.TranscriptPath = ""
		}
		for _, hook := range a.HookEvents(src) {
			if hook.Name == event.Event {
				p := &proto.SessionStatusParams{State: hook.State, TurnEnd: hook.TurnEnd, Agent: &proto.StatusAgent{
					SessionID: event.SessionID, TranscriptPath: event.TranscriptPath, CWD: event.CWD,
				}}
				if hook.TurnEnd {
					p.Message = hookReply(event.Reply)
				}
				return p, nil
			}
		}
		return nil, nil
	}
	if src != hookLastArg {
		return nil, nil
	}
	var event struct {
		Type     string          `json:"type"`
		ThreadID string          `json:"thread-id"`
		CWD      string          `json:"cwd"`
		Reply    json.RawMessage `json:"last-assistant-message"`
	}
	if err := json.Unmarshal(input, &event); err != nil {
		return nil, err
	}
	for _, hook := range a.HookEvents(src) {
		if hook.Name == event.Type {
			return &proto.SessionStatusParams{State: hook.State, TurnEnd: hook.TurnEnd, Message: hookReply(event.Reply), Agent: &proto.StatusAgent{
				SessionID: event.ThreadID, CWD: event.CWD,
			}}, nil
		}
	}
	return nil, nil
}

func (codexAgent) SpawnWords(promptFile string) []string {
	return []string{"--", `"$(cat ` + promptFile + `)"`}
}
func (a codexAgent) ParseTurn(src hookSource, input []byte) (*turnReport, error) {
	if src == hookLastArg {
		var e struct {
			Event     string `json:"type"`
			SessionID string `json:"thread-id"`
			TurnID    string `json:"turn-id"`
			Reply     string `json:"last-assistant-message"`
		}
		if err := json.Unmarshal(input, &e); err != nil {
			return nil, err
		}
		if e.Event != "agent-turn-complete" {
			return nil, nil
		}
		return &turnReport{Event: e.Event, SessionID: e.SessionID, TurnID: e.TurnID, Reply: e.Reply, HasReply: e.Reply != "", Fallback: true}, nil
	}
	if src != hookStdin {
		return nil, nil
	}
	var e struct {
		Event      string `json:"hook_event_name"`
		SessionID  string `json:"session_id"`
		Transcript string `json:"transcript_path"`
		AgentID    string `json:"agent_id"`
		TurnID     string `json:"turn_id"`
		Reply      string `json:"last_assistant_message"`
		ToolName   string `json:"tool_name"`
	}
	if err := json.Unmarshal(input, &e); err != nil {
		return nil, err
	}
	if e.Event == "PreToolUse" && e.ToolName != codexQuestionTool {
		return nil, nil
	}
	known := false
	for _, h := range a.HookEvents(src) {
		known = known || h.Name == e.Event
	}
	if !known {
		return nil, nil
	}
	r := &turnReport{Event: e.Event, SessionID: e.SessionID, Transcript: e.Transcript, AgentID: e.AgentID, TurnID: e.TurnID}
	switch e.Event {
	case "UserPromptSubmit":
		r.Phase = proto.SpawnPhaseStart
	case "Stop":
		r.Reply, r.HasReply = e.Reply, e.Reply != ""
	case "Interrupt":
		r.Phase = proto.SpawnPhaseInterrupt
	case "SubagentStart":
		r.Phase, r.Transcript = proto.SpawnPhaseSubagentStart, ""
	case "SubagentStop":
		r.Phase, r.Transcript = proto.SpawnPhaseSubagentStop, ""
	}
	return r, nil
}

type codexTurnLine struct {
	Type      string          `json:"type"`
	Timestamp json.RawMessage `json:"timestamp"`
	Payload   struct {
		Type   string          `json:"type"`
		TurnID string          `json:"turn_id"`
		Reply  string          `json:"last_agent_message"`
		Error  json.RawMessage `json:"error"`
	} `json:"payload"`
}

func codexTurnLines(name string) []codexTurnLine {
	var lines []codexTurnLine
	text, _ := spawnTranscript(name)
	for _, raw := range bytes.Split(text, []byte{'\n'}) {
		var l codexTurnLine
		if json.Unmarshal(raw, &l) == nil && l.Type == "event_msg" {
			lines = append(lines, l)
		}
	}
	return lines
}
func (codexAgent) ReplyFromTranscript(name, turnID string) (string, bool) {
	lines := codexTurnLines(name)
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Payload.Type == "task_complete" && (turnID == "" || lines[i].Payload.TurnID == turnID) {
			s := lines[i].Payload.Reply
			return s, s != ""
		}
	}
	return "", false
}
func (codexAgent) OutcomeFromTranscript(name, turnID string) (turnOutcome, bool) {
	if turnID == "" {
		return turnOutcome{}, false
	}
	var out turnOutcome
	known := false
	for _, l := range codexTurnLines(name) {
		p := l.Payload
		if p.TurnID != turnID {
			continue
		}
		switch p.Type {
		case "turn_aborted":
			out, known = turnOutcome{Interrupted: true}, true
		case "task_complete":
			out, known = turnOutcome{}, false
			if len(p.Error) > 0 && string(p.Error) != "null" && string(p.Error) != `""` {
				var e struct {
					Message string `json:"message"`
				}
				if json.Unmarshal(p.Error, &e) != nil {
					continue
				}
				out, known = turnOutcome{Failed: true, Error: e.Message}, true
			} else if p.Reply != "" {
				var timestamp string
				_ = json.Unmarshal(l.Timestamp, &timestamp)
				since, _ := time.Parse(time.RFC3339Nano, timestamp)
				out, known = turnOutcome{Ended: true, Reply: p.Reply, Since: since}, true
			}
		}
	}
	return out, known
}
