package helper

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"regexp"
	"time"

	"phroura/internal/proto"
)

type statsCodexState struct {
	statsDelegationState
	Source, Parent, Account, InputAt, Model, Effort string
	Session                                         string
	Speed                                           string `json:"speed,omitempty"`
	Window                                          int
	First                                           *proto.StatsLedgerLine `json:"first,omitempty"`
}

type statsCodexUsage struct {
	Input     int64 `json:"input_tokens"`
	Cached    int64 `json:"cached_input_tokens"`
	Written   int64 `json:"cache_write_input_tokens"`
	Output    int64 `json:"output_tokens"`
	Reasoning int64 `json:"reasoning_output_tokens"`
}

func (u statsCodexUsage) counts() proto.StatsTokenCounts {
	input := int64(-1)
	if u.Input >= 0 && u.Cached >= 0 && u.Cached <= u.Input {
		input = u.Input - u.Cached
	}
	return proto.StatsTokenCounts{Input: input, CacheRead: u.Cached, CacheWrite: u.Written, Output: u.Output, Reasoning: u.Reasoning}
}

var statsCodexRolloutID = regexp.MustCompile(`-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.jsonl$`)

func statsCodexTranscript(name string) statsTranscript {
	r := statsTranscript{Agent: (codexAgent{}).Kind()}
	// A normal rollout name ends in the thread UUID. session_meta supplies
	// the definitive ID once it exists, including for older filename layouts.
	if suffix := statsCodexRolloutID.FindString(path.Base(name)); suffix != "" {
		r.Session = suffix[1 : len(suffix)-len(".jsonl")]
	}
	return r
}

func (c *statsExtractor) codexLine(line []byte) {
	var l struct {
		Type, Timestamp string
		Payload         json.RawMessage
	}
	if json.Unmarshal(line, &l) != nil {
		return
	}
	at := statsRecordStamp(l.Timestamp, time.Millisecond)
	c.observe(at)
	state := &c.cursor.Codex
	switch l.Type {
	case "session_meta":
		var meta codexSessionMeta
		// A subagent's rollout copies its parent's session_meta right after its
		// own (0.170.0): only the first says whose rollout this is.
		if state.Source != "" || json.Unmarshal(l.Payload, &meta) != nil {
			return
		}
		c.cursor.CWD = statsCWD(meta.CWD)
		if proto.ValidAgentSessionID(meta.ID) {
			state.Session = meta.ID
		}
		var source, parent string
		_ = json.Unmarshal(meta.Source, &source)
		_ = json.Unmarshal(meta.ParentThreadID, &parent)
		switch {
		case bytes.HasPrefix(bytes.TrimSpace(meta.Source), []byte("{")) || parent != "":
			state.Source = "subagent"
			if parent == "" {
				var detail struct {
					Subagent struct {
						ThreadSpawn struct {
							Parent string `json:"parent_thread_id"`
						} `json:"thread_spawn"`
					}
				}
				_ = json.Unmarshal(meta.Source, &detail)
				parent = detail.Subagent.ThreadSpawn.Parent
			}
			if proto.ValidAgentSessionID(parent) {
				state.Parent = parent
			}
		case source == "exec":
			state.Source = source
		default:
			state.Source = "main"
		}
		var account, user string
		if json.Unmarshal(meta.CreatorAccountID, &account) == nil && json.Unmarshal(meta.CreatorUserID, &user) == nil &&
			codexAccountPart(account) && codexAccountPart(user) {
			sum := sha256.Sum256([]byte(account + "\x00" + user))
			state.Account = hex.EncodeToString(sum[:proto.UsageAccountLen/2])
		}
	case "response_item":
		var p struct{ Type, Role string }
		if json.Unmarshal(l.Payload, &p) != nil {
			return
		}
		user := p.Type == "message" && p.Role == "user"
		if at != "" && (user || p.Type == "function_call_output" || p.Type == "custom_tool_call_output") {
			state.InputAt = at
		}
		if user && state.wantsPrompt() {
			var prompt struct{ Content json.RawMessage }
			if json.Unmarshal(l.Payload, &prompt) == nil {
				state.readPrompt(prompt.Content, "input_text")
			}
		}
	case "turn_context":
		_, _, model := (codexAgent{}).ChatRecord(line)
		state.apply(model)
		var p struct{ CWD string }
		if json.Unmarshal(l.Payload, &p) == nil {
			if cwd := statsCWD(p.CWD); cwd != "" {
				c.cursor.CWD = cwd
			}
		}
	case "token_usage_record":
		state.FirstRequestSeen = true
		var p struct {
			ID      string `json:"response_id"`
			Session string `json:"session_id"`
			Usage   *statsCodexUsage
		}
		if json.Unmarshal(l.Payload, &p) != nil || p.ID == "" || p.Usage == nil {
			return
		}
		r := c.base(p.ID, at)
		r.Session, r.Parent, r.Account = p.Session, state.Parent, state.Account
		r.Origin, r.DelegatedBy = state.Origin, state.DelegatedBy
		if state.Source != "" {
			r.Source = state.Source
		}
		r.Start, r.Model, r.Effort, r.Speed = state.InputAt, state.Model, state.Effort, state.Speed
		r.StatsTokenCounts = p.Usage.counts()
		if r.Validate() == nil {
			c.out.Requests = append(c.out.Requests, r)
			if state.First == nil {
				state.First = &r.StatsLedgerLine
			}
		}
	case "compacted":
		c.codexCompact(at)
	case "event_msg":
		var p struct {
			Type     string
			Message  string
			TTFT     int64           `json:"time_to_first_token_ms"`
			Settings json.RawMessage `json:"thread_settings"`
		}
		if json.Unmarshal(l.Payload, &p) != nil {
			return
		}
		switch p.Type {
		case "user_message":
			c.turn(at, p.Message)
		case "compacted":
			c.codexCompact(at)
		case "task_started":
			state.First = nil
			_, model := codexChatEvent(l.Payload)
			state.apply(model)
		case "thread_settings_applied":
			_, model := codexChatEvent(l.Payload)
			state.apply(model)
			var settings struct {
				ServiceTier string `json:"service_tier"`
			}
			state.Speed = ""
			if json.Unmarshal(p.Settings, &settings) == nil {
				state.Speed = statsCodexSpeed(settings.ServiceTier)
			}
		case "task_complete":
			if state.First != nil && p.TTFT > 0 {
				row := *state.First
				row.TTFT, row.TTFTKind = p.TTFT, proto.StatsTTFTTurn
				// The first request might have been returned in an earlier batch.
				// When it is in this batch, update it in place.
				for i := len(c.out.Requests) - 1; i >= 0; i-- {
					if c.out.Requests[i].ID == row.ID {
						c.out.Requests[i].StatsLedgerLine = row
						state.First = nil
						return
					}
				}
				c.request(statsExtractedRequest{StatsLedgerLine: row})
			}
			state.First = nil
		case "turn_complete", "turn_aborted":
			state.First = nil
		}
	}
}

func statsCodexSpeed(tier string) string {
	switch tier {
	case "priority":
		return "fast"
	case "default":
		return "standard"
	}
	if statsSpeedFormat.MatchString(tier) {
		return tier
	}
	return ""
}

func (c *statsExtractor) codexCompact(at string) {
	if c.display && at != "" {
		c.out.Compactions = append(c.out.Compactions, proto.StatsCompaction{At: at})
	}
}

func (s *statsCodexState) apply(model *proto.ChatModel) {
	if model == nil {
		return
	}
	if model.ID != "" {
		s.Model = model.ID
	}
	if model.Effort != "" {
		s.Effort = model.Effort
	}
	if model.Window > 0 {
		s.Window = model.Window
	}
}
