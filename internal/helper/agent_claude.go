package helper

import (
	"bytes"
	"context"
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
	// The windows hold all of a small transcript.
	var more func(bool) claudeStart
	if c.info.Size() > 2*sessionWindow {
		more = func(needTitle bool) claudeStart { return s.claudeHead(c.name, claudeHeadLimit, needTitle) }
	}
	// What the last read of the transcript found, before it grew.
	kept := ""
	if entry, ok := s.cache.files[c.name]; ok && entry.kind == c.agent && entry.size <= c.info.Size() {
		kept = entry.record.named
	}
	return claudeSession(c.name, head, tail, c.info.ModTime(), kept, more), true
}

func (claudeAgent) SetupTargets(_ string, env setupEnv) []setupTarget {
	return []setupTarget{
		{Kind: proto.SetupHooks, Name: "settings.json", Missing: []byte("{}"), Transform: setupClaudeHooks, Plan: func(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
			return setupPlanHooks(old, setupClaudeHookFile(), remove)
		}},
		{Kind: proto.SetupDocs, DeleteFile: true, Name: "skills/phroura/SKILL.md", Transform: func([]byte) ([]byte, error) { return setupSkill, nil }},
		{Kind: proto.SetupStatusline, Name: "settings.json", Optional: true, Missing: []byte("{}"), Transform: setupClaudeStatusline, Plan: setupStatuslinePlan},
		{Kind: proto.SetupPlugin, Name: "settings.json", Optional: true, Missing: []byte("{}"),
			Plan: func(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
				return setupPluginPlan(old, env.Home, remove)
			},
			BeforeWrite: func() error { return updateClaudePlugin(env.Home, true) },
			Transform: func(old []byte) ([]byte, error) {
				next, _, err := setupPluginPlan(old, env.Home, false)
				return next, err
			},
		},
		{Kind: proto.SetupKeys, Name: "keybindings.json", Optional: true, Missing: []byte("{}"), Plan: setupClaudeKeys},
		setupOTelTarget(env.Home, "settings.json", []byte("{}"), setupClaudeOTel),
	}
}

func (claudeAgent) HookSource(_ []string) hookSource { return hookStdin }

func (claudeAgent) FinishHook(ctx context.Context, env Env, p *proto.SessionStatusParams) bool {
	if ctx.Err() != nil {
		return false
	}
	if p.Agent != nil && p.Agent.TranscriptPath != "" {
		p.Agent.TranscriptPath = claudeHookTranscript(env, p.Agent.TranscriptPath)
	}
	return ctx.Err() == nil
}

var claudeHookEvents = []hookEvent{
	{Name: "SessionStart", State: proto.StateIdle},
	{Name: "UserPromptSubmit", State: proto.StateRunning},
	{Name: "PermissionRequest", State: proto.StateWaiting},
	{Name: "PostToolUse", State: proto.StateRunning},
	{Name: "Notification"},
	{Name: "Stop", State: proto.StateIdle, TurnEnd: true},
	{Name: "StopFailure", State: proto.StateIdle, TurnEnd: true},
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
		AgentID          string          `json:"agent_id"`
		Message          string          `json:"message"`
		NotificationType json.RawMessage `json:"notification_type"`
		Reply            json.RawMessage `json:"last_assistant_message"`
		Model            json.RawMessage `json:"model"`
		Reason           json.RawMessage `json:"reason"`
		Background       json.RawMessage `json:"background_tasks"`
	}
	if err := json.Unmarshal(input, &event); err != nil {
		return nil, err
	}
	for _, hook := range a.HookEvents(src) {
		if hook.Name != event.Event {
			continue
		}
		if event.Event == "SessionEnd" {
			// /clear and /resume change the conversation in the same process, and its
			// SessionStart follows with the new record: the agent did not end.
			switch claudeModelText(event.Reason) {
			case "clear", "resume":
				return nil, nil
			}
		}
		p := &proto.SessionStatusParams{State: hook.State, TurnEnd: hook.TurnEnd, Agent: &proto.StatusAgent{
			SessionID: event.SessionID, TranscriptPath: event.TranscriptPath, CWD: event.CWD,
		}}
		if event.Event == "SessionStart" {
			// Only a start tells the model, before the record does (protocol appendix B).
			if model := claudeModelText(event.Model); proto.ValidStatusModel(model) {
				p.Agent.Model = model
			}
		}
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
		if hook.TurnEnd {
			p.Message = hookReply(event.Reply)
			p.Background = claudeBackground(event.Background)
		}
		// A subagent's events carry the parent's session and record (S21): its
		// tool calls and its failure are not the parent's turn. Only its dialogs
		// are the user's, and they open in the parent's TUI.
		if event.AgentID != "" && p.State != proto.StateWaiting {
			return nil, nil
		}
		return p, nil
	}
	return nil, nil
}

// claudeBackground counts the tasks a Stop says still run behind the turn it ends
// (protocol appendix B, S21): those it says are running, or says nothing of, by
// their kind. It is nil for none, and for a list that isn't one: a status goes
// without it then, as from a version that has no such list.
func claudeBackground(raw json.RawMessage) *proto.StatusBackground {
	var tasks []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &tasks) != nil {
		return nil
	}
	var b proto.StatusBackground
	for _, one := range tasks {
		var task struct {
			Type   string  `json:"type"`
			Status *string `json:"status"`
		}
		// One that can't be read is skipped, and the rest count.
		if json.Unmarshal(one, &task) != nil || task.Status != nil && *task.Status != "running" {
			continue
		}
		n := &b.Other
		switch task.Type {
		case "subagent":
			n = &b.Subagents
		case "workflow":
			n = &b.Workflows
		}
		*n = min(*n+1, proto.MaxStatusBackground)
	}
	if b.Total() == 0 {
		return nil
	}
	return &b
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

func (claudeAgent) SpawnWords(promptFile string) []string {
	return []string{"--", `"$(cat ` + promptFile + `)"`}
}
func (a claudeAgent) ParseTurn(src hookSource, input []byte) (*turnReport, error) {
	if src != hookStdin {
		return nil, nil
	}
	var e struct {
		Event      string            `json:"hook_event_name"`
		SessionID  string            `json:"session_id"`
		Transcript string            `json:"transcript_path"`
		AgentID    string            `json:"agent_id"`
		TurnID     string            `json:"prompt_id"`
		Prompt     string            `json:"prompt"`
		Reply      string            `json:"last_assistant_message"`
		Error      string            `json:"error"`
		Background []json.RawMessage `json:"background_tasks"`
	}
	if err := json.Unmarshal(input, &e); err != nil {
		return nil, err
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
		r.Phase, r.Continues = proto.SpawnPhaseStart, strings.HasPrefix(e.Prompt, "<task-notification>")
	case "Stop":
		r.Reply, r.HasReply, r.BgWork = e.Reply, e.Reply != "", len(e.Background) > 0
	case "StopFailure":
		r.Failed, r.Error = true, e.Reply
		if r.Error == "" {
			r.Error = e.Error
		}
	}
	return r, nil
}

type claudeTurnLine struct {
	Type        string `json:"type"`
	PromptID    string `json:"promptId"`
	Sidechain   bool   `json:"isSidechain"`
	Meta        bool   `json:"isMeta"`
	Interrupted string `json:"interruptedMessageId"`
	Message     struct {
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
}

func claudeTurnLines(name, turnID string) ([]claudeTurnLine, time.Time) {
	var lines []claudeTurnLine
	prompt := ""
	text, written := spawnTranscript(name)
	for _, raw := range bytes.Split(text, []byte{'\n'}) {
		var l claudeTurnLine
		if json.Unmarshal(raw, &l) != nil || (l.Type != "user" && l.Type != "assistant") || l.Sidechain || l.Type == "user" && l.Meta {
			continue
		}
		// An interruption ends the prompt before it, whatever ID it carries:
		// a few real ones have a new one (Esc with a prompt queued). With no prompt
		// in the window yet, the turn's first lines are out of it, and nothing else
		// will say this one was interrupted. An end is another matter: nothing ties
		// it to the turn, and it can wait for the Stop.
		if l.Type == "user" && l.PromptID != "" && l.Interrupted == "" {
			prompt = l.PromptID
		}
		if turnID == "" || prompt == turnID || prompt == "" && l.Interrupted != "" {
			lines = append(lines, l)
		}
	}
	return lines, written
}
func (l claudeTurnLine) text() string {
	var s strings.Builder
	var content []struct{ Type, Text string }
	if json.Unmarshal(l.Message.Content, &content) != nil {
		return ""
	}
	for _, c := range content {
		if c.Type == "text" {
			s.WriteString(c.Text)
		}
	}
	return s.String()
}
func (claudeAgent) ReplyFromTranscript(name, turnID string) (string, bool) {
	lines, _ := claudeTurnLines(name, turnID)
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Type == "assistant" {
			s := lines[i].text()
			return s, s != ""
		}
	}
	return "", false
}
func (claudeAgent) OutcomeFromTranscript(name, turnID string) (turnOutcome, bool) {
	lines, written := claudeTurnLines(name, turnID)
	if len(lines) == 0 {
		return turnOutcome{}, false
	}
	l := lines[len(lines)-1]
	if l.Type == "user" && l.Interrupted != "" {
		return turnOutcome{Interrupted: true}, true
	}
	if l.Type == "assistant" && l.Message.StopReason == "end_turn" {
		return turnOutcome{Ended: true, Reply: l.text(), MinQuiet: 30 * time.Second, Since: written}, true
	}
	return turnOutcome{}, false
}

func setupClaudeStatusline(old []byte) ([]byte, error) {
	next, _, err := setupStatuslinePlan(old, false)
	return next, err
}

func setupStatuslineValue() []byte {
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	return setupAgentStatuslineValue(spec.Statusline)
}

// Plans expose only our fixed text, never the user's status line command.
func setupStatuslinePlan(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	return setupAgentStatuslinePlan(old, remove, spec.Statusline)
}
