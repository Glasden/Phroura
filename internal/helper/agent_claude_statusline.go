package helper

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	maxStatuslineInput = 64 << 10
	// statuslineBudget bounds a status line's report after its output's EOF. The
	// report is three round trips to the terminal or more (the forwarded
	// connection, hello, each call): 500 ms did not cover one over a link of
	// 200 ms, where every report timed out, its dedup cache took nothing and each
	// refresh connected and told it again. Only a refresh with something new to
	// tell connects at all, so the budget costs only a link that is that slow.
	statuslineBudget = 2 * time.Second
	// contextBudget bounds phroura context's report, run by the plugin's module.
	contextBudget = 500 * time.Millisecond
)

// statusline must deliver EOF to the user's command before any reporting I/O.
// The report runs separately so even filesystem stalls cannot extend its budget.
func (c *cli) statusline() (code int) {
	defer func() { _ = recover() }()
	stop := statuslinePipeSignals()
	defer stop()
	input, err := c.copyStatusline()
	if err != nil {
		return proto.ExitOK
	}
	ctx, cancel := context.WithTimeout(context.Background(), statuslineBudget)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		defer func() {
			if recover() != nil {
				c.writeHookLog(proto.AgentClaude, "statusline failed", "panic")
			}
		}()
		c.reportStatusline(ctx, input)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	return proto.ExitOK
}

func (c *cli) copyStatusline() ([]byte, error) {
	defer func() {
		flush(c.stdout)
		if closer, ok := c.stdout.(io.Closer); ok {
			_ = closer.Close()
		}
	}()
	if c.env.Stdin == nil {
		return nil, nil
	}
	var input []byte
	buf := make([]byte, 32<<10)
	writable := true
	for {
		n, err := c.env.Stdin.Read(buf)
		if n > 0 {
			input = append(input, buf[:min(n, maxStatuslineInput-len(input))]...)
			if writable {
				written, writeErr := c.stdout.Write(buf[:n])
				writable = writeErr == nil && written == n
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return input, err
		}
	}
}

// RawMessage keeps malformed fields independent, including wrong JSON types
// and invalid UTF-8 that encoding/json would otherwise replace with U+FFFD.
func parseStatusline(input []byte) *proto.AgentModelParams {
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil || fields == nil {
		return nil
	}
	id := claudeModelText(fields["session_id"])
	if !proto.ValidAgentSessionID(id) {
		return nil
	}
	var model, effort, contextWindow map[string]json.RawMessage
	_ = json.Unmarshal(fields["model"], &model)
	_ = json.Unmarshal(fields["effort"], &effort)
	_ = json.Unmarshal(fields["context_window"], &contextWindow)
	window, _ := chatTokenCount(contextWindow["context_window_size"])
	var speed string
	switch string(fields["fast_mode"]) {
	case "true":
		speed = proto.ChatSpeedFast
	case "false":
		speed = proto.ChatSpeedStandard
	}
	m := claudeChatModel(proto.ChatModel{
		ID: claudeModelText(model["id"]), Name: claudeModelText(model["display_name"]),
		Effort: claudeModelText(effort["level"]), Window: window, Speed: speed,
	})
	if m == nil {
		return nil
	}
	p := &proto.AgentModelParams{Agent: proto.ModelAgent{
		Kind: proto.AgentClaude, SessionID: id, TranscriptPath: claudeModelText(fields["transcript_path"]),
	}, Model: *m}
	if p.Validate() != nil {
		return nil
	}
	return p
}

type statuslineRecord struct {
	Conn           string          `json:"conn"`
	PID            int             `json:"pid"`
	TranscriptPath string          `json:"transcriptPath"`
	Model          proto.ChatModel `json:"model"`
}

func (c *cli) reportStatusline(ctx context.Context, input []byte) {
	c.reportUsage(ctx, input)
	p := parseStatusline(input)
	if p == nil || ctx.Err() != nil {
		return
	}
	sock, err := socketPath(c.env)
	if err != nil {
		return
	}
	// Only filesystem identity is used for deduplication, never token contents.
	identity, err := statuslineTokenIdentity(tokenPath(sock))
	if err != nil {
		return
	}
	pid := reporterPID(c.env)
	record := statuslineRecord{identity, pid, p.Agent.TranscriptPath, p.Model}
	known := false
	cache, err := c.openStatuslineCache()
	if err == nil {
		defer cache.Close()
		known = cache.matches(p.Agent.SessionID, record)
	}
	retell := c.contextToRetell(sock, identity, pid, p)
	if retell != nil {
		defer retell.cache.Close()
	}
	if known && retell == nil || ctx.Err() != nil {
		return
	}
	s, err := c.connectHook(ctx)
	if err != nil {
		var ee *exitError
		if !errors.As(err, &ee) || ee.code != proto.ExitNotConnected {
			c.writeHookLog(proto.AgentClaude, "connection failed", hookErrorCategory(err))
		}
		return
	}
	defer s.close()
	if !known && slices.Contains(s.hello.Methods, proto.MethodAgentModel) {
		if err := s.conn.Call(ctx, proto.MethodAgentModel, p, nil); err != nil {
			c.writeHookLog(proto.AgentClaude, "model failed", hookErrorCategory(err))
			return
		}
		if cache != nil && ctx.Err() == nil && !statuslineHoldsToken(sock, record) {
			cache.write(p.Agent.SessionID, record)
		}
	}
	if retell != nil && ctx.Err() == nil && slices.Contains(s.hello.Methods, proto.MethodAgentContext) {
		c.retellContext(ctx, s.conn, sock, retell)
	}
}

// contextRetell is an agent.context the terminal may not hold (§7.5). The
// module reports only at session start, turn ends, commands and setting
// changes (ADR-0038), and the terminal keeps the report in memory, so after a
// terminal restart or reconnect an idle conversation would show no compaction
// point until its next turn. The statusline runs on every redraw: it tells
// the terminal again what this agent process last reported.
type contextRetell struct {
	cache  *statuslineCache
	params proto.AgentContextParams
	next   contextRecord
}

// contextToRetell returns the last context this agent process reported for
// the conversation when it was told over another connection, or nil. A report
// from another process (a resumed conversation) is left to that process's own
// module, and one for another model window belongs to settings since changed.
func (c *cli) contextToRetell(sock, identity string, pid int, p *proto.AgentModelParams) *contextRetell {
	id := p.Agent.SessionID
	token, err := readToken(tokenPath(sock))
	if err != nil || strings.Contains(strings.ToLower(id), strings.ToLower(token)) {
		return nil
	}
	cache, err := c.lookupReportCache("context")
	if err != nil {
		return nil
	}
	var last contextRecord
	params := proto.AgentContextParams{Agent: proto.ContextAgent{Kind: proto.AgentClaude, SessionID: id}}
	if cache.read(id, &last) && last.PID == pid && last.Conn != identity && (p.Model.Window == 0 || p.Model.Window == last.Context.Window) {
		params.Context = last.Context
		if params.Validate() == nil {
			return &contextRetell{cache, params, contextRecord{identity, pid, last.Context}}
		}
	}
	cache.Close()
	return nil
}

func (c *cli) retellContext(ctx context.Context, conn *proto.Conn, sock string, r *contextRetell) {
	if err := conn.Call(ctx, proto.MethodAgentContext, r.params, nil); err != nil {
		c.writeHookLog(proto.AgentClaude, "context failed", hookErrorCategory(err))
		return
	}
	token, err := readToken(tokenPath(sock))
	if ctx.Err() != nil || err != nil || strings.Contains(strings.ToLower(r.params.Agent.SessionID), strings.ToLower(token)) {
		return
	}
	r.cache.write(r.params.Agent.SessionID, r.next)
}

// statuslineHoldsToken reports whether a field of r holds the token (or the
// token cannot be read): the terminal clears such a field (§5.5), and the
// cache keeps none either, so those settings are told again each time.
func statuslineHoldsToken(sock string, r statuslineRecord) bool {
	token, err := readToken(tokenPath(sock))
	if err != nil {
		return true
	}
	token = strings.ToLower(token)
	for _, s := range []string{r.TranscriptPath, r.Model.ID, r.Model.Name, r.Model.Effort} {
		if strings.Contains(strings.ToLower(s), token) {
			return true
		}
	}
	return false
}
