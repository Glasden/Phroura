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
	"time"

	"phroura/internal/proto"
)

// Statusline passes through the input or renders agy's bar, then reports
// state and window and caches quota under the same budget.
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

type agyStatuslineInputFields struct {
	ID     string
	State  string
	Window int
	Quota  json.RawMessage
}

func parseAgyStatusline(input []byte) (agyStatuslineInputFields, bool) {
	var fields struct {
		ID      string          `json:"conversation_id"`
		State   json.RawMessage `json:"agent_state"`
		Pending json.RawMessage `json:"tool_confirmation_pending"`
		Context json.RawMessage `json:"context_window"`
		Quota   json.RawMessage `json:"quota"`
	}
	if json.Unmarshal(input, &fields) != nil || !agyUUID.MatchString(fields.ID) {
		return agyStatuslineInputFields{}, false
	}
	var window struct {
		Size json.RawMessage `json:"context_window_size"`
	}
	var size int
	if json.Unmarshal(fields.Context, &window) == nil {
		size, _ = chatTokenCount(window.Size)
	}
	return agyStatuslineInputFields{
		ID: fields.ID, State: agyStatuslineState(fields.State, fields.Pending), Window: size, Quota: fields.Quota,
	}, true
}

func agyStatuslineState(rawState, rawPending json.RawMessage) string {
	var state string
	var pending bool
	if json.Unmarshal(rawState, &state) != nil || len(rawPending) != 0 && json.Unmarshal(rawPending, &pending) != nil {
		return ""
	}
	switch state {
	case "idle":
		return proto.StateIdle
	case "working":
		if !pending {
			return proto.StateRunning
		}
	case "tool_use":
		if pending {
			return proto.StateWaiting
		}
		return proto.StateRunning
	}
	return ""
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

// statuslineKeepMargin is the end of the budget the calls to the terminal
// leave to writing the record of what it took.
const statuslineKeepMargin = 50 * time.Millisecond

type agyStatuslineRecord struct {
	Conn   string `json:"conn"`
	PID    int    `json:"pid"`
	State  string `json:"state,omitempty"`
	Window int    `json:"window,omitempty"`
}

func (c *cli) reportAgyStatusline(ctx context.Context, input []byte) {
	fields, ok := parseAgyStatusline(input)
	if !ok || ctx.Err() != nil {
		return
	}
	home := path.Join(c.env.getenv("HOME"), ".gemini")
	if !proto.ValidUsagePath(home) {
		return
	}
	sock, err := socketPath(c.env)
	c.reportAgyUsage(ctx, home, sock, fields)
	if err != nil || ctx.Err() != nil || fields.State == "" && fields.Window == 0 {
		return
	}
	transcript := agyTranscript(home, fields.ID)
	if !proto.ValidUsagePath(transcript) {
		return
	}
	identity, err := statuslineTokenIdentity(tokenPath(sock))
	if err != nil {
		return
	}
	pid := reporterPID(c.env)
	name := "agy-" + fields.ID
	var record agyStatuslineRecord
	cache, err := c.openStatuslineCache()
	if err == nil {
		defer cache.Close()
		var previous agyStatuslineRecord
		if cache.read(name, &previous) {
			record = previous
		}
	}
	newReporter := record.Conn != identity || record.PID != pid
	if newReporter {
		// What the reporter before was told is not known to this one: only what
		// this call sends goes into the record written for it.
		record.State, record.Window = "", 0
	}
	sendState := fields.State != "" && (newReporter || record.State != fields.State)
	sendWindow := fields.Window > 0 && (newReporter || record.Window != fields.Window)
	if (!sendState && !sendWindow) || ctx.Err() != nil {
		return
	}
	// The calls leave the last of the budget to keeping what the terminal took:
	// the process ends at the budget (Statusline does not wait past it).
	callCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancelCalls context.CancelFunc
		callCtx, cancelCalls = context.WithDeadline(ctx, deadline.Add(-statuslineKeepMargin))
		defer cancelCalls()
	}
	s, err := c.connectHook(callCtx)
	if err != nil {
		var ee *exitError
		if !errors.As(err, &ee) || ee.code != proto.ExitNotConnected {
			c.writeHookLog(proto.AgentAgy, "connection failed", hookErrorCategory(err))
		}
		return
	}
	defer s.close()
	// The record says what this connection has: what it took, and what it does
	// not take at all, so as not to connect at every refresh for nothing. An item
	// whose report failed, timing out included, goes from the record: the
	// terminal may have taken it, so the next one is told whatever it is.
	var newState *string
	var newWindow *int
	setState := func(v string) { newState = &v }
	setWindow := func(v int) { newWindow = &v }
	hasState := slices.Contains(s.hello.Methods, proto.MethodSessionStatus)
	hasModel := slices.Contains(s.hello.Methods, proto.MethodAgentModel)
	if sendState && !hasState {
		setState(fields.State)
	}
	if sendWindow && !hasModel {
		setWindow(fields.Window)
	}
	// Kept in the margin the calls leave. Only the items this call changed are
	// written, into the record as it is now: another refresh of the
	// conversation may have written since it was read.
	keep := func() {
		if newState == nil && newWindow == nil || cache == nil {
			return
		}
		token, err := readToken(tokenPath(sock))
		if err != nil || strings.Contains(strings.ToLower(name), strings.ToLower(token)) {
			return
		}
		var onDisk agyStatuslineRecord
		found := cache.read(name, &onDisk)
		next := onDisk
		if !found || onDisk.Conn != identity || onDisk.PID != pid {
			next = agyStatuslineRecord{Conn: identity, PID: pid}
		}
		if newState != nil {
			next.State = *newState
		}
		if newWindow != nil {
			next.Window = *newWindow
		}
		// No record and nothing to say is the same as an empty one.
		if found && next != onDisk || !found && (next.State != "" || next.Window != 0) {
			cache.write(name, next)
		}
	}
	if sendState && hasState {
		p := proto.SessionStatusParams{State: fields.State, Agent: &proto.StatusAgent{
			Kind: proto.AgentAgy, SessionID: fields.ID, TranscriptPath: transcript,
		}}
		if err := s.conn.Call(callCtx, proto.MethodSessionStatus, p, nil); err != nil {
			newWindow = nil
			setState("")
			keep()
			c.writeHookLog(proto.AgentAgy, "status failed", hookErrorCategory(err))
			return
		}
		setState(fields.State)
	}
	if sendWindow && hasModel {
		p := proto.AgentModelParams{
			Agent: proto.ModelAgent{Kind: proto.AgentAgy, SessionID: fields.ID, TranscriptPath: transcript},
			Model: proto.ChatModel{Window: fields.Window},
		}
		if err := s.conn.Call(callCtx, proto.MethodAgentModel, p, nil); err != nil {
			setWindow(0)
			keep()
			c.writeHookLog(proto.AgentAgy, "model failed", hookErrorCategory(err))
			return
		}
		setWindow(fields.Window)
	}
	keep()
}
