package helper

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

var (
	_ spawnLauncher          = agyAgent{}
	_ turnRefiner            = agyAgent{}
	_ resultReader           = agyAgent{}
	_ delegationCaller       = agyAgent{}
	_ chatConversationReader = agyAgent{}
)

func (agyAgent) SpawnWords(promptFile string) []string {
	return []string{"-i", `"$(cat ` + promptFile + `)"`}
}

func (a agyAgent) ParseTurn(src hookSource, input []byte) (*turnReport, error) {
	if src != hookStdin {
		return nil, nil
	}
	// Do not retain user input, errors or termination details from the payload.
	var e struct {
		Event      string `json:"hookEventName"`
		SessionID  string `json:"conversationId"`
		Transcript string `json:"transcriptPath"`
		Invocation int    `json:"invocationNum"`
		FullyIdle  *bool  `json:"fullyIdle"`
	}
	if err := json.Unmarshal(input, &e); err != nil {
		return nil, err
	}
	if e.Event != "PreInvocation" && e.Event != "Stop" {
		return nil, nil
	}
	spec, _ := proto.LookupAgent(a.Kind())
	if spec.TranscriptRoot(e.Transcript) == "" {
		e.Transcript = ""
	}
	r := &turnReport{Event: e.Event, SessionID: e.SessionID, Transcript: e.Transcript}
	if e.Event == "PreInvocation" && e.Invocation == 0 {
		r.Phase = proto.SpawnPhaseStart
	}
	if e.Event == "Stop" {
		r.BgWork = e.FullyIdle != nil && !*e.FullyIdle
	}
	return r, nil
}

type agyTurnLine struct {
	Step    *int            `json:"step_index"`
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content"`
	Calls   json.RawMessage `json:"tool_calls"`
}

func agySpawnLines(name string) ([]agyTurnLine, time.Time) {
	text, written := spawnTranscript(name)
	var lines []agyTurnLine
	for _, raw := range bytes.Split(text, []byte{'\n'}) {
		var l agyTurnLine
		if json.Unmarshal(raw, &l) == nil && l.Type != "" {
			lines = append(lines, l)
		}
	}
	return lines, written
}

func (l agyTurnLine) reply() (string, bool) {
	if l.Type != "PLANNER_RESPONSE" {
		return "", false
	}
	var content string
	if json.Unmarshal(l.Content, &content) != nil || content == "" {
		return "", false
	}
	if len(l.Calls) > 0 {
		var calls []json.RawMessage
		if json.Unmarshal(l.Calls, &calls) != nil || len(calls) > 0 {
			return "", false
		}
	}
	return content, true
}

func (agyAgent) RefineTurn(input []byte, r *turnReport) {
	if r.Transcript == "" || r.Phase != proto.SpawnPhaseStart && r.Event != "Stop" {
		return
	}
	lines, _ := agySpawnLines(r.Transcript)
	if r.Phase == proto.SpawnPhaseStart {
		var e struct {
			Initial int `json:"initialNumSteps"`
		}
		if json.Unmarshal(input, &e) != nil || e.Initial < 1 {
			return
		}
		for i := len(lines) - 1; i >= 0; i-- {
			l := lines[i]
			if l.Step == nil || *l.Step != e.Initial-1 {
				continue
			}
			if l.Type == "USER_INPUT" {
				r.TurnID = "u" + strconv.Itoa(*l.Step)
			} else {
				r.Continues = true
			}
			return
		}
		return
	}
	start := 0
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i].Type == "USER_INPUT" {
			if lines[i].Step != nil {
				r.TurnID = "u" + strconv.Itoa(*lines[i].Step)
			}
			start = i + 1
			break
		}
	}
	for i := len(lines) - 1; i >= start; i-- {
		if reply, ok := lines[i].reply(); ok {
			r.Reply, r.HasReply = reply, true
			return
		}
	}
}

// agyStopReply is the reply a Stop ends its turn with (§7.5): the record's last
// PLANNER_RESPONSE, when it has words and no tool calls. agy writes it before the
// hook runs and takes no empty one. A USER_INPUT or SYSTEM_MESSAGE before it
// starts the turn: one a background task or a subagent woke begins with the
// latter, and what lies past it is an earlier turn's, already told. "" when the
// turn has none.
func agyStopReply(name string) string {
	text, _ := spawnTranscript(name)
	lines := bytes.Split(text, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		var l agyTurnLine
		if json.Unmarshal(lines[i], &l) != nil {
			continue
		}
		switch l.Type {
		case "USER_INPUT", "SYSTEM_MESSAGE":
			return ""
		case "PLANNER_RESPONSE":
			reply, _ := l.reply()
			return reply
		}
	}
	return ""
}

func agyTurnLines(name, turnID string) ([]agyTurnLine, time.Time) {
	lines, written := agySpawnLines(name)
	start := 0
	if turnID == "" {
		for i := len(lines) - 1; i >= 0; i-- {
			if lines[i].Type == "USER_INPUT" {
				start = i + 1
				break
			}
		}
		return lines[start:], written
	}
	n, err := strconv.Atoi(strings.TrimPrefix(turnID, "u"))
	if !strings.HasPrefix(turnID, "u") || err != nil || n < 0 {
		return nil, written
	}
	start = -1
	for i := len(lines) - 1; i >= 0; i-- {
		if l := lines[i]; l.Type == "USER_INPUT" && l.Step != nil && *l.Step == n {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, written
	}
	end := start + 1
	for end < len(lines) && lines[end].Type != "USER_INPUT" {
		end++
	}
	return lines[start:end], written
}

func (agyAgent) ReplyFromTranscript(name, turnID string) (string, bool) {
	lines, _ := agyTurnLines(name, turnID)
	for i := len(lines) - 1; i >= 0; i-- {
		if reply, ok := lines[i].reply(); ok {
			return reply, true
		}
	}
	return "", false
}

func (agyAgent) OutcomeFromTranscript(name, turnID string) (turnOutcome, bool) {
	lines, written := agyTurnLines(name, turnID)
	if len(lines) > 0 {
		if reply, ok := lines[len(lines)-1].reply(); ok {
			return turnOutcome{Ended: true, Reply: reply, MinQuiet: 30 * time.Second, Since: written}, true
		}
	}
	return turnOutcome{}, false
}

func (agyAgent) ReadResult(data []byte) resultOutcome {
	var r struct {
		SessionID string          `json:"conversation_id"`
		Status    json.RawMessage `json:"status"`
		Response  string          `json:"response"`
		Error     string          `json:"error"`
	}
	if json.Unmarshal(data, &r) != nil {
		if bytes.HasPrefix(bytes.TrimSpace(data), []byte(`{"conversation_id"`)) {
			return resultOutcome{Failed: true, Error: "the result file is incomplete"}
		}
		return resultOutcome{Reply: string(data)}
	}
	if len(r.Status) == 0 {
		return resultOutcome{Reply: string(data)}
	}
	var status string
	_ = json.Unmarshal(r.Status, &status)
	out := resultOutcome{SessionID: r.SessionID}
	if status == "SUCCESS" {
		out.Reply = r.Response
	} else {
		out.Failed, out.Error = true, r.Error
		if out.Error == "" {
			out.Error = status
		}
	}
	return out
}

func (agyAgent) DelegationCaller(env Env) (conversation, task string) {
	conversation = env.getenv("ANTIGRAVITY_CONVERSATION_ID")
	if !proto.ValidChatAgentID(conversation) {
		conversation = ""
	}
	return
}

func (a agyAgent) ChatConversation(record string) (string, bool) {
	if !a.ChatPath(record) {
		return "", false
	}
	spec, _ := proto.LookupAgent(a.Kind())
	id := strings.TrimPrefix(spec.RecordID(record), "brain/")
	return id, proto.ValidChatAgentID(id)
}
