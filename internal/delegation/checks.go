package delegation

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

// CheckOptions controls per-command deadlines and the shared checks lock.
type CheckOptions struct {
	Timeout  time.Duration
	LockPath string
	Env      []string
}

// RunChecks runs all commands in order, retaining only bounded output tails.
func RunChecks(ctx context.Context, cwd string, cmds []string, opts CheckOptions) []proto.CheckResult {
	results := make([]proto.CheckResult, 0, len(cmds))
	// Nothing to serialize: a round without checks must not wait behind
	// another delegation's long checks for the shared lock.
	if len(cmds) == 0 {
		return results
	}
	var lock *os.File
	var lockErr error
	if opts.LockPath != "" {
		lock, lockErr = os.Open(opts.LockPath)
		if lockErr == nil {
			defer lock.Close()
			for {
				if lockErr = ctx.Err(); lockErr != nil {
					break
				}
				lockErr = lockFile(lock, true)
				if lockErr == nil || !lockBusy(lockErr) {
					break
				}
				timer := time.NewTimer(200 * time.Millisecond)
				select {
				case <-ctx.Done():
					if !timer.Stop() {
						<-timer.C
					}
					lockErr = ctx.Err()
				case <-timer.C:
				}
			}
		}
	}
	for _, command := range cmds {
		if lockErr != nil {
			results = append(results, proto.CheckResult{Cmd: command, Exit: -1, Tail: lockErr.Error()})
			continue
		}
		results = append(results, runCheck(ctx, cwd, command, opts))
	}
	return results
}

func runCheck(ctx context.Context, cwd, command string, opts CheckOptions) proto.CheckResult {
	start := time.Now()
	result := proto.CheckResult{Cmd: command, Exit: -1}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = cwd
	cmd.Env = opts.Env
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	if err := configureProcess(cmd); err != nil {
		result.Tail = err.Error()
		return result
	}
	if err := runCtx.Err(); err != nil {
		result.TimedOut = err == context.DeadlineExceeded
		result.Tail = err.Error()
		return result
	}
	input, err := os.Open(os.DevNull)
	if err != nil {
		result.Tail = err.Error()
		return result
	}
	defer input.Close()
	cmd.Stdin = input
	reader, writer, err := os.Pipe()
	if err != nil {
		result.Tail = err.Error()
		return result
	}
	cmd.Stdout = writer
	cmd.Stderr = writer
	if err = cmd.Start(); err != nil {
		reader.Close()
		writer.Close()
		result.Tail = err.Error()
		return result
	}
	writer.Close()
	tail := &tailBuffer{}
	copied := make(chan struct{})
	go func() { _, _ = io.Copy(tail, reader); close(copied) }()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err = <-exited:
		if err == nil {
			result.Exit = 0
		} else if cmd.ProcessState != nil {
			result.Exit = cmd.ProcessState.ExitCode()
		}
	case <-runCtx.Done():
		result.TimedOut = runCtx.Err() == context.DeadlineExceeded
		killProcessGroup(cmd)
		<-exited
	}
	// A background descendant may retain stdout after the shell has exited.
	drain := time.NewTimer(time.Second)
	select {
	case <-copied:
		if !drain.Stop() {
			<-drain.C
		}
	case <-drain.C:
		killProcessGroup(cmd)
		reader.Close()
		<-copied
	}
	reader.Close()
	result.Seconds = math.Round(time.Since(start).Seconds()*10) / 10
	result.Tail = tail.String()
	return result
}

// tailBuffer bounds storage to 40 complete lines plus one 400-byte partial line.
// It drops excess bytes within each line before doing Unicode sanitization.
type tailBuffer struct {
	lines   []string
	current []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == '\n' {
			t.lines = append(t.lines, string(t.current))
			t.current = t.current[:0]
			if len(t.lines) > 40 {
				copy(t.lines, t.lines[len(t.lines)-40:])
				t.lines = t.lines[:40]
			}
		} else if len(t.current) < 400 {
			t.current = append(t.current, b)
		}
	}
	return len(p), nil
}
func (t *tailBuffer) String() string {
	lines := append([]string{}, t.lines...)
	if len(t.current) > 0 {
		lines = append(lines, string(t.current))
	}
	if len(lines) > 40 {
		lines = lines[len(lines)-40:]
	}
	for i, line := range lines {
		lines[i] = sanitizeTail(line)
	}
	return strings.Join(lines, "\n")
}
func sanitizeTail(s string) string { return sanitizeOutputLine(s, 400) }

// sanitizeOutputLine preserves spacing while stripping terminal controls and bidi.
// A nonpositive limit leaves the already bounded reply line uncut.
func sanitizeOutputLine(s string, limit int) string {
	if limit <= 0 {
		limit = int(^uint(0) >> 1)
	}
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		s = s[n:]
		if r == utf8.RuneError && n == 1 {
			continue
		}
		if r < 32 && r != '\t' && r != '\n' || r >= 0x7f && r <= 0x9f || r == 0x061c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0x2028 || r == 0x2029 {
			continue
		}
		if r == '\t' {
			b.WriteString(strings.Repeat(" ", min(4, limit-b.Len())))
			if b.Len() == limit {
				break
			}
			continue
		}
		if b.Len()+utf8.RuneLen(r) > limit {
			break
		}
		fmt.Fprint(&b, string(r))
	}
	return b.String()
}
