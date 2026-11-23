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
	statuslineBudget   = 500 * time.Millisecond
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
	m := claudeChatModel(proto.ChatModel{
		ID: claudeModelText(model["id"]), Name: claudeModelText(model["display_name"]),
		Effort: claudeModelText(effort["level"]), Window: window,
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
	record := statuslineRecord{identity, reporterPID(c.env), p.Agent.TranscriptPath, p.Model}
	cache, err := c.openStatuslineCache()
	if err == nil {
		defer cache.Close()
		if cache.matches(p.Agent.SessionID, record) {
			return
		}
	}
	if ctx.Err() != nil {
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
	if !slices.Contains(s.hello.Methods, proto.MethodAgentModel) {
		return
	}
	if err := s.conn.Call(ctx, proto.MethodAgentModel, p, nil); err != nil {
		c.writeHookLog(proto.AgentClaude, "model failed", hookErrorCategory(err))
		return
	}
	if cache != nil && ctx.Err() == nil && !statuslineHoldsToken(sock, record) {
		cache.write(p.Agent.SessionID, record)
	}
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
