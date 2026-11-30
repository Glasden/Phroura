package helper

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"time"

	"phroura/internal/proto"
)

const (
	// maxHookStdin holds a whole Stop event: the agent's final reply is in
	// it, and a document cut short does not parse, so the turn's end would
	// be lost. maxHookArg stays under the kernel's limit for one argument
	// (131071 bytes with 4 KiB pages).
	maxHookStdin     = 1 << 20
	maxHookArg       = 128 << 10
	hookInputTimeout = 300 * time.Millisecond
	hookBudget       = 800 * time.Millisecond
	maxHookLogSize   = 1 << 20
	nestedHookBudget = 100 * time.Millisecond
)

// hook bounds even filesystem I/O (including logging) that has no context API.
// A stuck reader may outlive Run; the short-lived CLI process owns its lifetime.
func (c *cli) hook(args []string) int {
	if len(args) == 0 {
		return proto.ExitOK
	}
	parser, ok := lookupAdapter(args[0]).(hookParser)
	if !ok {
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
				c.writeHookLog(parser.Kind(), "hook failed", "panic")
			}
		}()
		c.reportHook(ctx, parser, args[1:])
	}()
	timer := time.NewTimer(hookBudget + 100*time.Millisecond)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
	return proto.ExitOK
}

// nestedHook bounds nestedAgent's walk, which reads /proc with no context API.
// A walk that runs late, like one that can't read /proc, lets the hook report.
func (c *cli) nestedHook(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, nestedHookBudget)
	defer cancel()
	done := make(chan bool, 1)
	go func() {
		nested := false
		defer func() {
			_ = recover()
			done <- nested
		}()
		nested = nestedAgent(c.env.ProcRoot, c.env.getppid())
	}()
	select {
	case nested := <-done:
		return nested
	case <-ctx.Done():
		return false
	}
}

func (c *cli) reportHook(ctx context.Context, parser hookParser, args []string) {
	kind := parser.Kind()
	source := parser.HookSource(args)
	var input []byte
	switch source {
	case hookStdin:
		var err error
		input, err = readHookInput(c.env.Stdin)
		if err != nil {
			c.writeHookLog(kind, "input unavailable", hookErrorCategory(err))
			return
		}
	case hookLastArg:
		if len(args) == 0 {
			return
		}
		input = []byte(args[len(args)-1])
		if len(input) > maxHookArg {
			c.writeHookLog(kind, "invalid input", "size")
			return
		}
	default:
		return
	}
	// An agent another one ran as a command, as pi or Claude run "agy -p", tells its
	// own conversation, not the pane's (§7.5): it would take over the session's row
	// and Chat while it runs. Read after the input, so that the agent's write ends.
	if c.nestedHook(ctx) {
		return
	}
	p, err := parseAgentHook(parser, source, input)
	if err != nil {
		c.writeHookLog(kind, "invalid input", "json")
		return
	}
	if p != nil {
		if finisher, ok := parser.(hookFinisher); ok && !finisher.FinishHook(ctx, c.env, p) {
			return
		}
		// Disk validates its own small field set: a malformed optional path must
		// not discard the state, even when terminal delivery rejects the event.
		ok, late := c.persistHookState(ctx, source, input, p)
		if !ok {
			return
		}
		if late {
			// Runs last, after the report and the directory write.
			defer c.writeHookLog(kind, "hook state failed", "timeout")
		}
		if err := p.Validate(); err != nil {
			c.writeHookLog(kind, "invalid status", strconv.Itoa(err.Code))
			return
		}
	} else {
		reporter, ok := parser.(turnReporter)
		if !ok {
			return
		}
		report, err := reporter.ParseTurn(source, input)
		if err != nil || report == nil {
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	// Directory and terminal delivery are independent, including filesystem stalls.
	spawnDone := make(chan struct{})
	go func() {
		defer close(spawnDone)
		defer func() { _ = recover() }()
		c.recordSpawnHook(parser, source, input, p)
	}()
	select {
	case <-spawnDone:
	case <-time.After(50 * time.Millisecond):
	case <-ctx.Done():
		return
	}
	// A slow directory does not hold up the terminal's report, but the process
	// must not exit before the write either, within the hook's budget.
	defer func() {
		select {
		case <-spawnDone:
		case <-ctx.Done():
		}
	}()
	if p == nil {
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
		b, err := io.ReadAll(io.LimitReader(r, maxHookStdin))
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
	parser, ok := lookupAdapter(kind).(hookParser)
	if !ok {
		return nil, nil
	}
	return parseAgentHook(parser, parser.HookSource(nil), input)
}

// hookReply is the text of an event's reply field, the opening of which a
// turn's end carries for the notification (protocol §5.5). The field's shape is
// the agent's: another one costs the notification its words, not the turn's end.
func hookReply(raw json.RawMessage) string {
	var reply string
	if json.Unmarshal(raw, &reply) != nil {
		return ""
	}
	return reply
}

// parseAgentHook applies core-owned fields and limits to an adapter's result.
func parseAgentHook(parser hookParser, source hookSource, input []byte) (*proto.SessionStatusParams, error) {
	p, err := parser.ParseHook(source, input)
	if err != nil || p == nil {
		return p, err
	}
	if p.Agent == nil {
		p.Agent = &proto.StatusAgent{}
	}
	p.Agent.Kind = parser.Kind()
	p.Message = statusMessage(p.Message)
	return p, nil
}

// statusMessage cuts a status's message to what session.status takes (§5.5).
func statusMessage(s string) string {
	message := []rune(s)
	if len(message) > proto.MaxStatusMessageLen {
		message = message[:proto.MaxStatusMessageLen]
	}
	return string(message)
}
