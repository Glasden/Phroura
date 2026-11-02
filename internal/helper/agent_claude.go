package helper

import (
	"encoding/json"
	"strings"

	"phroura/internal/proto"
)

type claudeAgent struct{}

func (claudeAgent) Kind() string { return proto.AgentClaude }

func (claudeAgent) MatchProcess(comm, cmdline string) bool {
	return comm == "claude" || strings.Contains(cmdline, "@anthropic-ai/claude-code")
}

func (claudeAgent) HookSource(_ []string) hookSource { return hookStdin }

var claudeHookEvents = []hookEvent{
	{"SessionStart", proto.StateIdle},
	{"UserPromptSubmit", proto.StateRunning},
	{"PostToolUse", proto.StateRunning},
	{"Notification", ""},
	{"Stop", proto.StateIdle},
	{"SessionEnd", proto.StateEnded},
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
		p := &proto.SessionStatusParams{State: hook.State, Agent: &proto.StatusAgent{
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
