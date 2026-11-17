package helper

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"path"
	"time"

	"phroura/internal/proto"
)

type piAgent struct{}

//go:embed agentdocs/pi-extension.ts
var piExtensionTemplate []byte

func piExtension() []byte {
	names := make([]string, 0, len(piHookEvents))
	for _, event := range piHookEvents {
		names = append(names, event.Name)
	}
	events, _ := json.Marshal(names)
	return bytes.Replace(piExtensionTemplate, []byte("/*EVENTS*/"), events, 1)
}

func setupPiExtension(old []byte) ([]byte, error) {
	marker, _, _ := bytes.Cut(piExtensionTemplate, []byte{'\n'})
	first, _, _ := bytes.Cut(old, []byte{'\n'})
	first = bytes.TrimSuffix(first, []byte("\r"))
	if !bytes.Equal(first, marker) {
		return nil, setupConflict(proto.SetupMessagePiConflict)
	}
	return piExtension(), nil
}

func (piAgent) SetupTargets(_ string, _ setupEnv) []setupTarget {
	return []setupTarget{
		{Kind: proto.SetupHooks, DeleteFile: true, Name: "extensions/phroura.ts", Missing: piExtension(), Transform: setupPiExtension},
		{Kind: proto.SetupDocs, DeleteFile: true, Name: "skills/phroura/SKILL.md", Transform: func([]byte) ([]byte, error) { return setupSkill, nil }},
	}
}

func (piAgent) Kind() string { return proto.AgentPi }

func (piAgent) MatchProcess(comm, _ string) bool { return comm == "pi" }

func (piAgent) HookSource(_ []string) hookSource { return hookLastArg }

var piHookEvents = []hookEvent{
	{Name: "session_start", State: proto.StateIdle},
	{Name: "agent_start", State: proto.StateRunning},
	{Name: "agent_settled", State: proto.StateIdle, TurnEnd: true},
	{Name: "ui_prompt_start", State: proto.StateWaiting},
	{Name: "ui_prompt_end"},
	{Name: "session_shutdown", State: proto.StateEnded},
}

// HookStateWaiting: the extension reports only its question dialogs (§7.5).
func (piAgent) HookStateWaiting(_ hookSource, input []byte) string {
	var event struct {
		Event string `json:"event"`
	}
	if json.Unmarshal(input, &event) == nil && event.Event == "ui_prompt_start" {
		return proto.AgentWaitingQuestion
	}
	return ""
}

func (piAgent) HookEvents(src hookSource) []hookEvent {
	if src == hookLastArg {
		return piHookEvents
	}
	return nil
}

func (a piAgent) ParseHook(src hookSource, input []byte) (*proto.SessionStatusParams, error) {
	if src != hookLastArg {
		return nil, nil
	}
	var event proto.PiHookEvent
	if err := json.Unmarshal(input, &event); err != nil {
		return nil, err
	}
	if event.Mode != "tui" {
		return nil, nil
	}
	for _, hook := range a.HookEvents(src) {
		if hook.Name != event.Event {
			continue
		}
		state := hook.State
		switch event.Event {
		case "ui_prompt_end":
			state = proto.StateRunning
			if event.Idle != nil && *event.Idle {
				state = proto.StateIdle
			}
		case "session_shutdown":
			if event.Reason != "quit" {
				return nil, nil
			}
		}
		return &proto.SessionStatusParams{State: state, TurnEnd: hook.TurnEnd, Agent: &proto.StatusAgent{
			SessionID: event.SessionID, TranscriptPath: event.SessionFile, CWD: event.CWD,
		}}, nil
	}
	return nil, nil
}

func (piAgent) FindTranscripts(s *sessionScan, root string, since time.Time) {
	s.groupedCandidates(root, "sessions", proto.AgentPi, since, false)
}

func (piAgent) ReadTranscript(s *sessionScan, c sessionCandidate) (sessionRecord, bool) {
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
	return piSession(head, tail, c.info.ModTime()), true
}

type piSessionLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Name      string `json:"name"`
	Message   struct {
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

func piSession(head, tail []byte, mtime time.Time) sessionRecord {
	first, _, _ := bytes.Cut(head, []byte{'\n'})
	var header struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		CWD       string `json:"cwd"`
		Timestamp string `json:"timestamp"`
	}
	if json.Unmarshal(first, &header) != nil || header.Type != "session" || !proto.ValidAgentSessionID(header.ID) || !path.IsAbs(header.CWD) {
		return sessionRecord{}
	}
	var headName, tailName, prompt string
	havePrompt := false
	for line := range bytes.SplitSeq(head, []byte{'\n'}) {
		var row piSessionLine
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		if row.Type == "session_info" && row.Name != "" {
			headName = row.Name
		}
		if !havePrompt && row.Type == "message" && row.Message.Role == "user" {
			havePrompt = true
			for _, block := range row.Message.Content {
				if block.Type == "text" {
					prompt = block.Text
					break
				}
			}
		}
	}
	var updated time.Time
	for line := range bytes.SplitSeq(tail, []byte{'\n'}) {
		var row piSessionLine
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		if row.Type == "session_info" && row.Name != "" {
			tailName = row.Name
		}
		if timestamp := sessionTime(row.Timestamp); !timestamp.IsZero() {
			updated = timestamp
		}
	}
	started := sessionTime(header.Timestamp)
	if started.IsZero() {
		started = mtime
	}
	if updated.IsZero() {
		updated = mtime
	}
	title := proto.SessionTitle(tailName)
	if title == "" {
		title = proto.SessionTitle(headName)
	}
	if title == "" {
		title = proto.SessionTitle(prompt)
	}
	return sessionRecord{value: proto.AgentSession{
		ID: header.ID, CWD: header.CWD, Title: title, StartedAt: sessionStamp(started), UpdatedAt: sessionStamp(updated),
	}, updated: updated}
}
