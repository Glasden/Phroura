package helper

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"phroura/internal/proto"
)

type claudeAgent struct{}

func (claudeAgent) Kind() string { return proto.AgentClaude }

func (claudeAgent) MatchProcess(comm, target string) bool {
	return comm == "claude" || strings.Contains(target, "@anthropic-ai/claude-code")
}

func (claudeAgent) FindTranscripts(s *sessionScan, root string, since time.Time) {
	s.claudeCandidates(root, since)
}

func (claudeAgent) ReadTranscript(s *sessionScan, c sessionCandidate) (sessionRecord, bool) {
	head, tail, ok := s.readWindows(c.name, c.info.Size(), sessionWindow, true)
	if !ok || s.ctx.Err() != nil {
		return sessionRecord{}, false
	}
	if c.info.Size() > 2*sessionWindow {
		if end := bytes.LastIndexByte(head, '\n'); end >= 0 {
			head = head[:end+1]
		} else {
			head = nil
		}
	}
	return claudeSession(c.name, head, tail, c.info.ModTime()), true
}

func (claudeAgent) SetupTargets(_ string, _ setupEnv) []setupTarget {
	return []setupTarget{
		{Kind: proto.SetupHooks, Name: "settings.json", Missing: []byte("{}"), Transform: setupClaudeHooks, Plan: func(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
			return setupPlanHooks(old, setupClaudeHookFile(), remove)
		}},
		{Kind: proto.SetupDocs, DeleteFile: true, Name: "skills/phroura/SKILL.md", Transform: func([]byte) ([]byte, error) { return setupSkill, nil }},
	}
}

func (claudeAgent) HookSource(_ []string) hookSource { return hookStdin }

var claudeHookEvents = []hookEvent{
	{Name: "SessionStart", State: proto.StateIdle},
	{Name: "UserPromptSubmit", State: proto.StateRunning},
	{Name: "PostToolUse", State: proto.StateRunning},
	{Name: "Notification"},
	{Name: "Stop", State: proto.StateIdle, TurnEnd: true},
	{Name: "SessionEnd", State: proto.StateEnded},
}

func (claudeAgent) HookEvents(src hookSource) []hookEvent {
	if src == hookStdin {
		return claudeHookEvents
	}
	return nil
}

func (a claudeAgent) ParseHook(src hookSource, input []byte) (*proto.SessionStatusParams, error) {
	if src != hookStdin {
		return nil, nil
	}
	var event struct {
		Event            string          `json:"hook_event_name"`
		SessionID        string          `json:"session_id"`
		TranscriptPath   string          `json:"transcript_path"`
		CWD              string          `json:"cwd"`
		Message          string          `json:"message"`
		NotificationType json.RawMessage `json:"notification_type"`
	}
	if err := json.Unmarshal(input, &event); err != nil {
		return nil, err
	}
	for _, hook := range a.HookEvents(src) {
		if hook.Name != event.Event {
			continue
		}
		p := &proto.SessionStatusParams{State: hook.State, TurnEnd: hook.TurnEnd, Agent: &proto.StatusAgent{
			SessionID: event.SessionID, TranscriptPath: event.TranscriptPath, CWD: event.CWD,
		}}
		if event.Event == "Notification" {
			p.State = proto.StateWaiting
			if len(event.NotificationType) == 0 {
				if event.Message == "Claude is waiting for your input" {
					p.State = proto.StateIdle
				}
			} else {
				// JSON null decodes to "" and sends nothing, like any unknown type.
				var notificationType string
				if err := json.Unmarshal(event.NotificationType, &notificationType); err != nil {
					return nil, err
				}
				switch notificationType {
				case "idle_prompt":
					p.State = proto.StateIdle
				case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
				default:
					return nil, nil
				}
			}
			p.Message = event.Message
		}
		return p, nil
	}
	return nil, nil
}

// ReadResult recognizes only the documented JSON result envelope. Custom
// presets producing another shape retain their literal output. An envelope that
// stops partway is not another shape: its outcome is lost, and it may have been a
// failure, so it does not count as a reply.
func (claudeAgent) ReadResult(data []byte) resultOutcome {
	var r struct {
		Type           string  `json:"type"`
		IsError        bool    `json:"is_error"`
		TerminalReason string  `json:"terminal_reason"`
		Result         *string `json:"result"`
		SessionID      string  `json:"session_id"`
	}
	if json.Unmarshal(data, &r) != nil {
		if claudeEnvelopeStart(data) {
			return resultOutcome{Failed: true, Error: "the result file is incomplete"}
		}
		return resultOutcome{Reply: string(data)}
	}
	if r.Type != "result" {
		return resultOutcome{Reply: string(data)}
	}
	out := resultOutcome{SessionID: r.SessionID}
	if r.Result != nil {
		out.Reply = *r.Result
	}
	if r.IsError {
		out.Interrupted = strings.HasPrefix(r.TerminalReason, "aborted_")
		out.Failed = !out.Interrupted
		out.Error = out.Reply
		if out.Error == "" {
			out.Error = r.TerminalReason
		}
		out.Reply = ""
	}
	return out
}

// claudeEnvelopeStart reports whether data, which does not parse, starts as the
// envelope: an object whose type is "result", or that stops at the type's value.
// By tokens, as neither spaces nor the order of the fields change what it is.
func claudeEnvelopeStart(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return false
		}
		if key == "type" {
			value, err := d.Token()
			return err != nil || value == "result"
		}
		var skipped json.RawMessage
		if d.Decode(&skipped) != nil {
			return false
		}
	}
	return false
}
