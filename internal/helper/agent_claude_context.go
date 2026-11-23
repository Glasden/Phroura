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

const maxContextInput = 64 << 10

type contextRecord struct {
	Conn    string             `json:"conn"`
	PID     int                `json:"pid"`
	Context proto.AgentContext `json:"context"`
}

// Like hook, context has no observable failure: bound stdin and all reporting
// I/O independently, and never use the CLI's diagnostic writers.
func (c *cli) contextReport(args []string) (code int) {
	defer func() { _ = recover() }()
	done := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), hookInputTimeout+statuslineBudget)
	defer cancel()
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		defer func() {
			if recover() != nil {
				c.writeHookLog(proto.AgentClaude, "context failed", "panic")
			}
		}()
		if len(args) != 0 || c.env.Stdin == nil {
			return
		}
		inputDone := make(chan []byte, 1)
		go func() {
			defer func() {
				if recover() != nil {
					inputDone <- nil
				}
			}()
			b, err := io.ReadAll(io.LimitReader(c.env.Stdin, maxContextInput+1))
			if err != nil || len(b) > maxContextInput {
				b = nil
			}
			inputDone <- b
		}()
		var input []byte
		timer := time.NewTimer(hookInputTimeout)
		defer timer.Stop()
		select {
		case input = <-inputDone:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
		callCtx, stop := context.WithTimeout(ctx, statuslineBudget)
		defer stop()
		c.reportContext(callCtx, input)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	return proto.ExitOK
}

func (c *cli) reportContext(ctx context.Context, input []byte) {
	var p proto.AgentContextParams
	if json.Unmarshal(input, &p) != nil || p.Validate() != nil || ctx.Err() != nil {
		return
	}
	sock, err := socketPath(c.env)
	if err != nil {
		return
	}
	identity, err := statuslineTokenIdentity(tokenPath(sock))
	if err != nil {
		return
	}
	record := contextRecord{identity, reporterPID(c.env), p.Context}
	// The session ID is also the cache filename: do not even look it up if it
	// contains the token, so stale entries can never suppress such a report.
	token, err := readToken(tokenPath(sock))
	safe := err == nil && !strings.Contains(strings.ToLower(p.Agent.SessionID), strings.ToLower(token))
	var cache *statuslineCache
	if safe {
		cache, _ = c.openReportCache("context")
		if cache != nil {
			defer cache.Close()
			if cache.matches(p.Agent.SessionID, record) {
				return
			}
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
	if !slices.Contains(s.hello.Methods, proto.MethodAgentContext) {
		return
	}
	if err := s.conn.Call(ctx, proto.MethodAgentContext, json.RawMessage(input), nil); err != nil {
		c.writeHookLog(proto.AgentClaude, "context failed", hookErrorCategory(err))
		return
	}
	if cache != nil && ctx.Err() == nil {
		token, err := readToken(tokenPath(sock))
		if err != nil || strings.Contains(strings.ToLower(p.Agent.SessionID), strings.ToLower(token)) {
			return
		}
		cache.write(p.Agent.SessionID, record)
	}
}
