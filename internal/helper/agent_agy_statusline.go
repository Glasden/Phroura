package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"phroura/internal/proto"
)

// Statusline is separate from Claude's model/usage reporter: no account fields
// are decoded, and only a state and the connection identity enter the cache.
func (agyAgent) Statusline(c *cli, args []string) (code int) {
	defer func() { _ = recover() }()
	bar := len(args) == 1 && args[0] == "--bar"
	if len(args) != 0 && !bar {
		return proto.ExitOK
	}
	stop := statuslinePipeSignals()
	defer stop()
	reader := c
	if bar {
		copy := *c
		copy.stdout = io.Discard
		reader = &copy
	}
	input, err := reader.copyStatusline()
	if bar {
		fmt.Fprintln(c.stdout, agyStatuslineBar(input))
		flush(c.stdout)
		if closer, ok := c.stdout.(io.Closer); ok {
			_ = closer.Close()
		}
	}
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
				c.writeHookLog(proto.AgentAgy, "statusline failed", "panic")
			}
		}()
		c.reportAgyStatusline(ctx, input)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	return proto.ExitOK
}

func parseAgyStatusline(input []byte, env Env) *proto.SessionStatusParams {
	var fields struct {
		ID      string `json:"conversation_id"`
		State   string `json:"agent_state"`
		Pending bool   `json:"tool_confirmation_pending"`
	}
	if json.Unmarshal(input, &fields) != nil || fields.ID == "" {
		return nil
	}
	home, err := env.homeDir()
	if err != nil {
		return nil
	}
	transcript := agyTranscript(path.Join(home, ".gemini"), fields.ID)
	if transcript == "" {
		return nil
	}
	var state string
	switch fields.State {
	case "idle":
		state = proto.StateIdle
	case "working":
		if !fields.Pending {
			state = proto.StateRunning
		}
	case "tool_use":
		state = proto.StateRunning
		if fields.Pending {
			state = proto.StateWaiting
		}
	}
	if state == "" {
		return nil
	}
	p := &proto.SessionStatusParams{State: state, Agent: &proto.StatusAgent{Kind: proto.AgentAgy, SessionID: fields.ID, TranscriptPath: transcript}}
	if p.Validate() != nil {
		return nil
	}
	return p
}

func agyStatuslineBar(input []byte) string {
	var fields struct {
		Mode  string `json:"cycle_mode"`
		Model struct {
			Name   string `json:"display_name"`
			Effort string `json:"effort"`
		} `json:"model"`
	}
	if json.Unmarshal(input, &fields) != nil || strings.ContainsAny(fields.Mode+fields.Model.Name+fields.Model.Effort, "\r\n") {
		return ""
	}
	name, effort := strings.TrimSpace(fields.Model.Name), strings.TrimSpace(fields.Model.Effort)
	if name == "" || effort == "" {
		return ""
	}
	// Display names capitalize the same effort that the effort field lowercases.
	if at := strings.LastIndex(name, " ("); at >= 0 && strings.HasSuffix(name, ")") && strings.EqualFold(name[at+2:len(name)-1], effort) {
		name = name[:at]
	}
	parts := []string{}
	if fields.Mode != "" {
		parts = append(parts, fields.Mode)
	}
	return strings.Join(append(parts, name, effort), " · ")
}

type agyStatuslineRecord struct {
	Conn  string `json:"conn"`
	State string `json:"state"`
}

func (c *cli) reportAgyStatusline(ctx context.Context, input []byte) {
	p := parseAgyStatusline(input, c.env)
	if p == nil || ctx.Err() != nil {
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
	record := agyStatuslineRecord{Conn: identity, State: p.State}
	cache, err := c.openStatuslineCache()
	name := "agy-" + p.Agent.SessionID
	if err == nil {
		defer cache.Close()
		if cache.matches(name, record) {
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
			c.writeHookLog(proto.AgentAgy, "connection failed", hookErrorCategory(err))
		}
		return
	}
	defer s.close()
	if !slices.Contains(s.hello.Methods, proto.MethodSessionStatus) {
		return
	}
	if err := s.conn.Call(ctx, proto.MethodSessionStatus, p, nil); err != nil {
		c.writeHookLog(proto.AgentAgy, "status failed", hookErrorCategory(err))
		return
	}
	if cache != nil && ctx.Err() == nil {
		token, err := readToken(tokenPath(sock))
		if err == nil && !strings.Contains(strings.ToLower(name), strings.ToLower(token)) {
			cache.write(name, record)
		}
	}
}
