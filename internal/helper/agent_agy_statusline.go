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
		fmt.Fprintln(c.stdout, agyStatuslineBar(input, c.env))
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

func agyStatuslineBar(input []byte, env Env) string {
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
	if name == "" {
		return ""
	}
	var parts []string
	if fields.Mode != "" {
		parts = append(parts, fields.Mode)
	}
	if agyIsOrchestrator(name) {
		parts = append(parts, "Orchestrator")
		home := env.getenv("HOME")
		var planner string
		if path.IsAbs(home) {
			readAgyOrchestrator(env, path.Join(home, ".gemini"), &planner, nil)
		}
		if strings.ContainsAny(planner, "\r\n") {
			return ""
		}
		if strings.TrimSpace(planner) == "" {
			planner = agyDefaultPlanner
		}
		name, effort = splitAgyModelEffort(planner)
	} else if base, suffix := splitAgyModelEffort(name); effort != "" && strings.EqualFold(suffix, effort) {
		name = base
	}
	parts = append(parts, name)
	if effort != "" {
		parts = append(parts, effort)
	}
	return strings.Join(parts, " · ")
}

const (
	agyDefaultPlanner  = "Gemini 4 Neon (XHigh)"
	agyDefaultExecutor = "Gemini 4 Hydrogen (XHigh)"
)

func agyIsOrchestrator(name string) bool {
	return name == "Orchestrator" || strings.HasPrefix(name, "Orchestrator (")
}

// splitAgyModelEffort separates the trailing parenthesized word. Callers decide
// which levels they recognize and whether to keep the original display name.
func splitAgyModelEffort(value string) (name, effort string) {
	value = strings.TrimSpace(value)
	base, ok := strings.CutSuffix(value, ")")
	if ok {
		at := strings.LastIndex(base, " (")
		if at > 0 && at+2 < len(base) {
			name, effort = strings.TrimSpace(base[:at]), base[at+2:]
			if name != "" && !strings.ContainsAny(effort, " \t\r\n()") {
				return name, strings.ToLower(effort)
			}
		}
	}
	return value, ""
}

func readAgyOrchestrator(env Env, root string, planner, executor *string) {
	var settings struct {
		Orchestrator struct {
			Planner  json.RawMessage `json:"planner"`
			Executor json.RawMessage `json:"executor"`
		} `json:"orchestrator"`
	}
	if root == "" || json.Unmarshal(readSelfStateFile(env, path.Join(root, "antigravity-cli/settings.json"), 256<<10), &settings) != nil {
		return
	}
	if planner != nil {
		_ = json.Unmarshal(settings.Orchestrator.Planner, planner)
	}
	if executor != nil {
		_ = json.Unmarshal(settings.Orchestrator.Executor, executor)
	}
}

type agyStatuslineRecord struct {
	Conn  string `json:"conn"`
	PID   int    `json:"pid"`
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
	record := agyStatuslineRecord{Conn: identity, PID: reporterPID(c.env), State: p.State}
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
