package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"

	"phroura/internal/proto"
)

// statsTranscript identifies a checked record. For agy, CWD comes from the
// session indexes and Session is the conversation ID in the path.
type statsTranscript struct {
	Agent, Session, Parent, Subagent, CWD string
}

type statsExtractedRequest struct {
	proto.StatsLedgerLine
	Subagent, ErrorMessage string
}

type statsExtraction struct {
	Requests    []statsExtractedRequest
	Turns       []proto.StatsTurn
	Compactions []proto.StatsCompaction
	Live        *proto.StatsLiveRequest
	Pending     *statsExtractedRequest // Claude's trailing, potentially incomplete reply
	Window      int
	ReadBytes   int64
	From, To    time.Time
}

// The cursor contains only offsets and request metadata. User text and error
// messages are returned to the caller and never serialized here.
type statsExtractCursor struct {
	Offset   int64            `json:"offset"`
	Skipping bool             `json:"skipping,omitempty"`
	Turn     int64            `json:"turn,omitempty"`
	CWD      string           `json:"cwd,omitempty"`
	Claude   statsClaudeState `json:"claude,omitzero"`
	Codex    statsCodexState  `json:"codex,omitzero"`
	AgyRead  bool             `json:"agyRead,omitempty"`
	AgyChild bool             `json:"agyChild,omitempty"`
}

type statsDelegationState struct {
	FirstRequestSeen bool   `json:"firstRequestSeen,omitempty"`
	Origin           string `json:"origin,omitempty"`
	DelegatedBy      string `json:"delegatedBy,omitempty"`
}

func (s statsDelegationState) wantsPrompt() bool {
	return !s.FirstRequestSeen && s.Origin == ""
}

func (s *statsDelegationState) readPrompt(content json.RawMessage, blockType string) {
	prefix, suffix, _ := strings.Cut(proto.SpawnPromptSource, "%s")
	line, _, _ := strings.Cut(statsPromptText(content, blockType), "\n")
	rest, found := strings.CutPrefix(line, prefix)
	if !found {
		return
	}
	s.Origin = proto.StatsOriginDelegated
	parent, _, found := strings.Cut(rest, suffix)
	// The existing-session name check is the same one spawn uses for parentName.
	if found && (&proto.TmuxKillSessionParams{Name: parent}).Validate() == nil {
		s.DelegatedBy = strings.Clone(parent)
	}
}

func statsPromptText(content json.RawMessage, blockType string) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string
		Text json.RawMessage
	}
	if json.Unmarshal(content, &blocks) == nil {
		for _, block := range blocks {
			if block.Type == blockType {
				_ = json.Unmarshal(block.Text, &text)
				return text
			}
		}
	}
	return ""
}

// extractStats reads a snapshot of a regular file. The caller owns checking
// the identity and resetting the cursor after replacement or truncation.
func extractStats(ctx context.Context, f *os.File, info os.FileInfo, record statsTranscript, cursor statsExtractCursor, now time.Time, limit int64, display bool) (statsExtraction, statsExtractCursor, error) {
	var out statsExtraction
	c := statsExtractor{record: record, cursor: cursor, out: &out, display: display}
	if carry := cursor.Claude.Carry; carry != nil && carry.Offset >= cursor.Offset && carry.Offset <= info.Size() {
		c.pending = &statsClaudeRequest{row: statsExtractedRequest{StatsLedgerLine: carry.Row, Subagent: record.Subagent}, before: cursor,
			ref: carry.Ref, at: carry.At, stream: carry.Stream}
		c.pending.before.Claude.Carry = nil
		c.cursor.Offset, c.cursor.Skipping, c.cursor.CWD = carry.Offset, carry.Skipping, carry.CWD
		c.cursor.Claude.Awaiting = carry.Awaiting
	}
	c.cursor.Claude.Carry = nil
	start := c.cursor.Offset
	end := start + min(info.Size()-start, limit, proto.MaxStatsScanFileBytes)
	if end < start || start < 0 {
		return out, cursor, os.ErrInvalid
	}
	adapter, supported := statsRecordAdapters[record.Agent]
	if !supported {
		return out, cursor, os.ErrInvalid
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(f, start, end-start), 64<<10)
	skipping := c.cursor.Skipping
	var line []byte
	for at := start; at < end; {
		if err := ctx.Err(); err != nil {
			return out, cursor, err
		}
		part, err := reader.ReadSlice('\n')
		out.ReadBytes += int64(len(part))
		at += int64(len(part))
		if err != nil && err != bufio.ErrBufferFull && err != io.EOF {
			return out, cursor, err
		}
		if !skipping {
			size := len(line) + len(part)
			if err == nil {
				size-- // newline
			}
			if size <= proto.MaxStatsScanLineBytes {
				line = append(line, part...)
			} else {
				skipping = true
				line = nil
			}
		}
		if err == nil || skipping {
			if err == nil && !skipping {
				adapter.extract(&c, line, c.cursor.Offset)
			}
			c.cursor.Offset = at
			c.cursor.Skipping = skipping && err != nil
			skipping = c.cursor.Skipping
			line = nil
		}
		if err == io.EOF {
			break
		}
	}
	eof := end == info.Size() && out.ReadBytes == end-start
	c.finishClaude(now, info.ModTime(), eof, cursor.Claude.Carry != nil)
	out.Window = c.cursor.Codex.Window
	return out, c.cursor, nil
}

type statsExtractor struct {
	record  statsTranscript
	cursor  statsExtractCursor
	out     *statsExtraction
	display bool
	pending *statsClaudeRequest
}

type statsRecordAdapter struct {
	kind        string
	defaultRoot func(Env, string) string
	find        func(context.Context, string, func(string, statsTranscript))
	extract     func(*statsExtractor, []byte, int64)
	describe    func(string) statsTranscript
}

var statsRecordAdapters = func() map[string]statsRecordAdapter {
	adapters := make(map[string]statsRecordAdapter)
	for _, a := range []statsRecordAdapter{
		{
			kind:        (claudeAgent{}).Kind(),
			defaultRoot: func(_ Env, home string) string { return path.Join(home, ".claude") },
			find:        statsClaudeCandidates,
			extract:     (*statsExtractor).claudeLine,
			describe:    statsClaudeTranscript,
		},
		{
			kind:        (codexAgent{}).Kind(),
			defaultRoot: statsCodexRoot,
			find: func(ctx context.Context, root string, add func(string, statsTranscript)) {
				statsCodexCandidates(ctx, path.Join(root, "sessions"), 0, add)
			},
			extract:  func(c *statsExtractor, line []byte, _ int64) { c.codexLine(line) },
			describe: statsCodexTranscript,
		},
		{
			kind:        (agyAgent{}).Kind(),
			defaultRoot: func(_ Env, home string) string { return path.Join(home, ".gemini") },
			find:        statsAgyCandidates,
			extract:     func(c *statsExtractor, line []byte, _ int64) { c.agyLine(line) },
			describe:    func(name string) statsTranscript { return statsAgyTranscript(name, "") },
		},
	} {
		adapters[a.kind] = a
	}
	return adapters
}()

func (c *statsExtractor) base(id, at string) statsExtractedRequest {
	r := statsExtractedRequest{Subagent: c.record.Subagent}
	r.Agent, r.Session, r.Parent = c.record.Agent, c.record.Session, c.record.Parent
	r.CWD, r.ID, r.End = c.cursor.CWD, id, at
	if r.CWD == "" {
		r.CWD = statsCWD(c.record.CWD)
	}
	r.Source = "main"
	if r.Parent != "" || r.Subagent != "" {
		r.Source = "subagent"
	}
	return r
}

func (c *statsExtractor) request(r statsExtractedRequest) {
	if r.Validate() == nil {
		c.out.Requests = append(c.out.Requests, r)
	}
}

func (c *statsExtractor) turn(at, text string) {
	if at == "" {
		return
	}
	c.cursor.Turn++
	if c.display {
		c.out.Turns = append(c.out.Turns, proto.StatsTurn{N: c.cursor.Turn, At: at, Text: statsText(text, proto.MaxStatsTurnText)})
	}
}

func statsBounds(from, to *time.Time, at time.Time) {
	if at.IsZero() {
		return
	}
	if from.IsZero() || at.Before(*from) {
		*from = at
	}
	if at.After(*to) {
		*to = at
	}
}

func (c *statsExtractor) observe(at string) {
	if c.display {
		statsBounds(&c.out.From, &c.out.To, sessionTime(at))
	}
}

func statsText(s string, limit int) string {
	var b strings.Builder
	for _, ch := range s {
		if unicode.IsControl(ch) {
			continue
		}
		if limit == 0 {
			break
		}
		b.WriteRune(ch)
		limit--
	}
	return b.String()
}

func statsStamp(t time.Time, precision time.Duration) string {
	return t.UTC().Truncate(precision).Format(time.RFC3339Nano)
}

func statsRecordStamp(at string, precision time.Duration) string {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return ""
	}
	return statsStamp(t, precision)
}

func statsCWD(cwd string) string {
	if !path.IsAbs(cwd) {
		return ""
	}
	if _, ok := proto.ChatMetaOf(path.Clean(cwd), ""); ok {
		return path.Clean(cwd)
	}
	return ""
}

func statsModel(model string) string {
	if (proto.ChatModel{ID: model}).Valid() {
		return model
	}
	return ""
}

var statsSourceFormat = regexp.MustCompile(`^[a-z0-9_.-]{1,64}$`)
var statsSpeedFormat = regexp.MustCompile(`^[a-z_]{1,32}$`)
var statsErrorFormat = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

func statsClaudeSource(source string) string {
	switch {
	case source == "repl_main_thread":
		return "main"
	case strings.HasPrefix(source, "agent:"):
		return "subagent"
	case statsSourceFormat.MatchString(source):
		return source
	case source == "":
		return "main"
	default:
		return "other"
	}
}
