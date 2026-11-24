package helper

import (
	"encoding/json"
	"math"
	"path"
	"strings"
	"time"

	"phroura/internal/proto"
)

const statsClaudeQuiet = 10 * time.Minute

type statsClaudeAPI struct {
	ID, Start, Clock, Source, Model, Effort string
}

type statsClaudeState struct {
	statsDelegationState
	Account  string            `json:"account,omitempty"`
	Recent   []statsClaudeAPI  `json:"recent,omitempty"`
	Awaiting bool              `json:"awaiting,omitempty"`
	Carry    *statsClaudeCarry `json:"carry,omitempty"`
}

// A very long reply can cross the scan byte cap before the boundary is
// visible. Keep its aggregate and physical position while Offset remains at
// the first assistant line, so the next scan can make forward progress.
type statsClaudeCarry struct {
	Row                proto.StatsLedgerLine
	Ref, At, CWD       string
	Stream             *float64
	Offset             int64
	Skipping, Awaiting bool
}

type statsClaudeRequest struct {
	row    statsExtractedRequest
	before statsExtractCursor
	ref    string
	at     string
	stream *float64
}

type statsClaudeUsage struct {
	Input     int64  `json:"input_tokens"`
	Output    int64  `json:"output_tokens"`
	CacheRead int64  `json:"cache_read_input_tokens"`
	Created   int64  `json:"cache_creation_input_tokens"`
	Speed     string `json:"speed"`
	Creation  *struct {
		Short int64 `json:"ephemeral_5m_input_tokens"`
		Long  int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	OutputDetails struct {
		Thinking int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
	ToolUse struct {
		Search int64 `json:"web_search_requests"`
	} `json:"server_tool_use"`
}

func (u statsClaudeUsage) counts() proto.StatsTokenCounts {
	t := proto.StatsTokenCounts{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, Reasoning: u.OutputDetails.Thinking, WebSearch: u.ToolUse.Search}
	if u.Creation == nil {
		t.CacheWrite = u.Created
	} else {
		t.CacheWrite5m, t.CacheWrite1h = u.Creation.Short, u.Creation.Long
	}
	return t
}

// statsClaudeTranscript accepts a main record or either supported layout of
// its subagent records. A subagent's own session is its record basename.
func statsClaudeTranscript(name string) statsTranscript {
	r := statsTranscript{Agent: (claudeAgent{}).Kind(), Session: strings.TrimSuffix(path.Base(name), ".jsonl")}
	dir := path.Dir(name)
	if path.Base(path.Dir(dir)) == "workflows" {
		dir = path.Dir(path.Dir(dir))
	}
	if path.Base(dir) == "subagents" {
		r.Parent = path.Base(path.Dir(dir))
		r.Subagent = strings.TrimPrefix(r.Session, "agent-")
	}
	return r
}

func (c *statsExtractor) claudeLine(line []byte, offset int64) {
	var l struct {
		Type, Subtype, CWD, Timestamp, UUID, ID, QuerySource, RequestID, RequestRef, Error string
		IsVirtual, IsAPIErrorMessage, IsMeta, IsCompactSummary, IsVisibleInTranscriptOnly  bool
		InterruptedMessageID                                                               string
		APIErrorStatus                                                                     int
		APIBlockIndex                                                                      *int
		ThinkingDurationMs, ToolInputStreamMs                                              *float64
		Params                                                                             json.RawMessage
		AccountUUID                                                                        json.RawMessage
		Message                                                                            struct {
			Model string
			Usage *struct {
				statsClaudeUsage
				Iterations []struct {
					Model string
					statsClaudeUsage
				}
			}
			Content json.RawMessage
		}
		CompactMetadata struct {
			Trigger               string
			PreTokens, PostTokens int64
		}
	}
	if json.Unmarshal(line, &l) != nil || l.Type == "" || l.IsVirtual {
		return
	}
	at := statsRecordStamp(l.Timestamp, time.Millisecond)
	c.observe(at)
	reply := l.Type == "assistant" && !l.IsAPIErrorMessage && l.RequestID != "" && l.Message.Usage != nil && l.Message.Model != "<synthetic>" && at != ""
	if l.Type == "assistant" && !reply && !l.IsAPIErrorMessage && l.RequestID != "" && c.pending != nil && c.pending.row.ID == l.RequestID {
		return
	}
	// Claude Code starts tools while a reply is still streaming and writes
	// their results between the reply's blocks, so a result does not end it.
	if c.pending != nil && (!reply || c.pending.row.ID != l.RequestID) && (l.Type != "user" || !claudeOnlyToolResults(l.Message.Content)) {
		c.emitClaude()
	}
	state := &c.cursor.Claude
	if l.Type == "assistant" && l.RequestID != "" {
		// A carried reply resumes past this line, so its checkpoint must
		// already close the window for recognizing the delegation prompt.
		state.FirstRequestSeen = true
	}
	before := c.cursor
	before.Offset = offset
	if cwd := statsCWD(l.CWD); cwd != "" {
		c.cursor.CWD = cwd
	}
	switch l.Type {
	case "session-owner":
		// Claude writes one as the record starts and again as it is resumed:
		// each says whose the requests after it are, and a later one, after
		// logging in again, can name another account.
		var uuid string
		if json.Unmarshal(l.AccountUUID, &uuid) == nil {
			if account := proto.ClaudeStatsAccount(uuid); account != "" {
				state.Account = account
			}
		}
	case "api-request":
		if at == "" || l.ID == "" || len(l.ID) > proto.MaxStatsRequestIDBytes {
			return
		}
		api := statsClaudeAPI{ID: l.ID, Start: at, Clock: l.Timestamp, Source: statsClaudeSource(l.QuerySource)}
		if model := claudeRequestModel(l.Params); model != nil {
			api.Model, api.Effort = model.ID, model.Effort
		}
		if c.record.Subagent != "" {
			api.Source = "subagent"
		}
		// Copy before modifying the slice since a pending reply can hold a checkpoint.
		recent := state.Recent[max(0, len(state.Recent)-63):]
		state.Recent = append(append([]statsClaudeAPI(nil), recent...), api)
		state.Awaiting = true
	case "assistant":
		if n := len(state.Recent); n > 0 && (state.Recent[n-1].ID == l.RequestRef || l.IsAPIErrorMessage) {
			state.Awaiting = false
		}
		switch {
		case l.IsAPIErrorMessage:
			id := l.RequestID
			if id == "" && l.UUID != "" {
				id = "err:" + l.UUID
			}
			if id == "" {
				return
			}
			r := c.claudeRequest(id, at)
			c.claudeLink(&r, l.RequestRef)
			if l.Message.Model != "<synthetic>" {
				r.Model = statsModel(l.Message.Model)
			}
			r.Error = &proto.StatsLedgerError{}
			if l.APIErrorStatus >= 100 && l.APIErrorStatus <= 599 {
				r.Error.Status = l.APIErrorStatus
			}
			if statsErrorFormat.MatchString(l.Error) {
				r.Error.Type = l.Error
			}
			if c.display {
				r.ErrorMessage = statsText(claudeUserText(l.Message.Content), proto.MaxStatsErrorMessage)
			}
			c.request(r)
		case reply:
			if c.pending == nil {
				c.pending = &statsClaudeRequest{before: before}
			}
			p := c.pending
			p.row = c.claudeRequest(l.RequestID, at)
			p.row.Model = statsModel(l.Message.Model)
			if l.RequestRef != "" {
				p.ref = l.RequestRef
			}
			u := l.Message.Usage
			p.row.StatsTokenCounts = u.counts()
			if statsSpeedFormat.MatchString(u.Speed) {
				p.row.Speed = u.Speed
			}
			if len(u.Iterations) > 1 {
				p.row.Input, p.row.CacheRead, p.row.CacheWrite5m, p.row.CacheWrite1h, p.row.CacheWrite, p.row.Output = 0, 0, 0, 0, 0, 0
				for _, iteration := range u.Iterations {
					t := iteration.counts()
					// The iteration wire format has only the two cache-write tiers.
					t.CacheWrite5m += t.CacheWrite
					p.row.Iterations = append(p.row.Iterations, proto.StatsIteration{Model: statsModel(iteration.Model), Input: t.Input, CacheRead: t.CacheRead, CacheWrite5m: t.CacheWrite5m, CacheWrite1h: t.CacheWrite1h, Output: t.Output})
					p.row.Input += t.Input
					p.row.CacheRead += t.CacheRead
					p.row.CacheWrite5m += t.CacheWrite5m
					p.row.CacheWrite1h += t.CacheWrite1h
					p.row.Output += t.Output
				}
			}
			if l.APIBlockIndex != nil && *l.APIBlockIndex == 0 {
				p.stream = nil
				var blocks []struct{ Type string }
				_ = json.Unmarshal(l.Message.Content, &blocks)
				if len(blocks) > 0 {
					switch blocks[0].Type {
					case "thinking":
						p.stream = l.ThinkingDurationMs
					case "tool_use":
						p.stream = l.ToolInputStreamMs
					}
					p.at = l.Timestamp
				}
			}
		}
	case "user":
		if !l.IsMeta && c.record.Subagent == "" && c.record.Parent == "" && state.wantsPrompt() {
			state.readPrompt(l.Message.Content, "text")
		}
		if !c.display || l.IsMeta || l.IsCompactSummary || l.IsVisibleInTranscriptOnly || l.InterruptedMessageID != "" {
			return
		}
		userText, images, results, ok := claudeChatUserContent(l.Message.Content, &claudeChatBudget{}, nil)
		if ok && results == 0 {
			for _, row := range claudeChatUserImages(userText, images, "") {
				if row.Kind == proto.ChatKindUser {
					c.turn(at, row.Text)
				}
			}
		}
	}
	if c.display && l.Subtype == "compact_boundary" && at != "" {
		m := l.CompactMetadata
		x := proto.StatsCompaction{At: at}
		if m.Trigger == proto.StatsCompactAuto || m.Trigger == proto.StatsCompactManual {
			x.Trigger = m.Trigger
		}
		if m.PreTokens > 0 && m.PreTokens <= proto.MaxStatsTokens {
			x.Pre = m.PreTokens
		}
		if m.PostTokens > 0 && m.PostTokens <= proto.MaxStatsTokens {
			x.Post = m.PostTokens
		}
		c.out.Compactions = append(c.out.Compactions, x)
	}
}

func (c *statsExtractor) claudeRequest(id, at string) statsExtractedRequest {
	r := c.base(id, at)
	s := c.cursor.Claude
	r.Account, r.Origin, r.DelegatedBy = s.Account, s.Origin, s.DelegatedBy
	return r
}

func claudeOnlyToolResults(content json.RawMessage) bool {
	var blocks []struct{ Type string }
	if json.Unmarshal(content, &blocks) != nil || len(blocks) == 0 {
		return false
	}
	for _, b := range blocks {
		if b.Type != "tool_result" {
			return false
		}
	}
	return true
}

func (c *statsExtractor) claudeLink(r *statsExtractedRequest, ref string) {
	recent := c.cursor.Claude.Recent
	for i := len(recent) - 1; i >= 0; i-- {
		api := recent[i]
		if api.ID == ref {
			r.Start, r.Effort, r.Source = api.Start, api.Effort, api.Source
			if r.Model == "" {
				r.Model = api.Model
			}
			return
		}
	}
}

func (c *statsExtractor) claudePending() statsExtractedRequest {
	p := c.pending
	r := p.row
	c.claudeLink(&r, p.ref)
	if p.stream != nil && *p.stream >= 0 && r.Start != "" {
		first := sessionTime(p.at)
		recent := c.cursor.Claude.Recent
		for i := len(recent) - 1; i >= 0; i-- {
			api := recent[i]
			if api.ID == p.ref {
				ms := math.Round(float64(first.Sub(sessionTime(api.Clock)))/float64(time.Millisecond) - *p.stream)
				if ms > 0 && ms < float64(math.MaxInt64) {
					r.TTFT, r.TTFTKind = int64(ms), proto.StatsTTFTDerived
				}
				break
			}
		}
	}
	return r
}

func (c *statsExtractor) emitClaude() {
	c.request(c.claudePending())
	c.pending = nil
}

func (c *statsExtractor) finishClaude(now, modified time.Time, eof, carried bool) {
	recent := c.cursor.Claude.Recent
	if c.display && c.cursor.Claude.Awaiting && len(recent) > 0 {
		last := recent[len(recent)-1]
		if age := now.Sub(sessionTime(last.Start)); age >= 0 && age < statsClaudeQuiet {
			c.out.Live = &proto.StatsLiveRequest{Start: last.Start, Source: last.Source, Model: last.Model}
		}
	}
	if c.pending == nil {
		return
	}
	if eof && now.Sub(modified) >= statsClaudeQuiet {
		c.emitClaude()
		return
	}
	r := c.claudePending()
	if r.Validate() == nil {
		c.out.Pending = &r
	}
	p := c.pending
	before := p.before
	if (!eof || carried) && c.cursor.Offset > before.Offset {
		before.Claude.Carry = &statsClaudeCarry{
			Row: p.row.StatsLedgerLine, Ref: p.ref, At: p.at, CWD: c.cursor.CWD, Stream: p.stream,
			Offset: c.cursor.Offset, Skipping: c.cursor.Skipping, Awaiting: c.cursor.Claude.Awaiting,
		}
	}
	c.cursor = before
}
