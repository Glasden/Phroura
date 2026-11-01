package helper

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"time"

	"glaterm/internal/proto"
)

const (
	maxHookInput     = 64 << 10
	hookInputTimeout = 300 * time.Millisecond
	hookBudget       = 800 * time.Millisecond
	maxHookLogSize   = 1 << 20
)

// hook bounds even filesystem I/O (including logging) that has no context API.
// A stuck reader may outlive Run; the short-lived CLI process owns its lifetime.
func (c *cli) hook(args []string) int {
	if len(args) == 0 || (args[0] != proto.AgentClaude && args[0] != proto.AgentCodex) {
		return proto.ExitOK
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookBudget)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Also contain a panic while attempting to log a recovered panic.
		defer func() { _ = recover() }()
		defer func() {
			if recover() != nil {
				c.writeHookLog(args[0], "hook failed", "panic")
			}
		}()
		c.reportHook(ctx, args)
	}()
	timer := time.NewTimer(hookBudget + 100*time.Millisecond)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
	return proto.ExitOK
}

func (c *cli) reportHook(ctx context.Context, args []string) {
	kind := args[0]
	var input []byte
	if kind == proto.AgentClaude {
		var err error
		input, err = readHookInput(c.env.Stdin)
		if err != nil {
			c.writeHookLog(kind, "input unavailable", hookErrorCategory(err))
			return
		}
	} else {
		if len(args) < 2 {
			return
		}
		input = []byte(args[len(args)-1])
	}
	p, err := parseHook(kind, input)
	if err != nil {
		c.writeHookLog(kind, "invalid input", "json")
		return
	}
	if p == nil {
		return
	}
	if err := p.Validate(); err != nil {
		c.writeHookLog(kind, "invalid status", strconv.Itoa(err.Code))
		return
	}
	if ctx.Err() != nil {
		return
	}
	s, err := c.connectHook(ctx)
	if err != nil {
		var ee *exitError
		if !errors.As(err, &ee) || ee.code != proto.ExitNotConnected {
			c.writeHookLog(kind, "connection failed", hookErrorCategory(err))
		}
		return
	}
	defer s.close()
	if !slices.Contains(s.hello.Methods, proto.MethodSessionStatus) {
		return
	}
	if err := s.conn.Call(ctx, proto.MethodSessionStatus, p, nil); err != nil {
		c.writeHookLog(kind, "status failed", hookErrorCategory(err))
	}
}

// Only fixed categories or numeric RPC codes reach the log, never Error(),
// Reason() or server-supplied error data.
func hookErrorCategory(err error) string {
	if e, ok := proto.AsError(err); ok {
		return strconv.Itoa(e.Code)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "io"
}

func readHookInput(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, io.EOF
	}
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if recover() != nil {
				done <- result{err: errors.New("input panic")}
			}
		}()
		b, err := io.ReadAll(io.LimitReader(r, maxHookInput))
		done <- result{b, err}
	}()
	timer := time.NewTimer(hookInputTimeout)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.data, r.err
	case <-timer.C:
		return nil, context.DeadlineExceeded
	}
}

func parseHook(kind string, input []byte) (*proto.SessionStatusParams, error) {
	p := &proto.SessionStatusParams{Agent: &proto.StatusAgent{Kind: kind}}
	if kind == proto.AgentCodex {
		var event struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread-id"`
			CWD      string `json:"cwd"`
		}
		if err := json.Unmarshal(input, &event); err != nil {
			return nil, err
		}
		if event.Type != "agent-turn-complete" {
			return nil, nil
		}
		p.State = proto.StateIdle
		p.Agent.SessionID, p.Agent.CWD = event.ThreadID, event.CWD
		return p, nil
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
	switch event.Event {
	case "SessionStart", "Stop":
		p.State = proto.StateIdle
	case "UserPromptSubmit", "PostToolUse":
		p.State = proto.StateRunning
	case "SessionEnd":
		p.State = proto.StateEnded
	case "Notification":
		p.State = proto.StateWaiting
		if len(event.NotificationType) == 0 {
			if event.Message == "Claude is waiting for your input" {
				p.State = proto.StateIdle
			}
		} else {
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
		message := []rune(event.Message)
		if len(message) > proto.MaxStatusMessageLen {
			message = message[:proto.MaxStatusMessageLen]
		}
		p.Message = string(message)
	default:
		return nil, nil
	}
	p.Agent.SessionID, p.Agent.TranscriptPath, p.Agent.CWD = event.SessionID, event.TranscriptPath, event.CWD
	return p, nil
}
