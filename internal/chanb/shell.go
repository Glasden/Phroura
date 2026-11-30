package chanb

import (
	"context"
	"encoding/json"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

// ShellRun starts a command on this serve. Output arrives at Options.OnShellJob.
func (s *ChatCalls) ShellRun(ctx context.Context, p proto.ShellRunParams) (proto.ShellRunResult, error) {
	var r proto.ShellRunResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	if err := s.shellCall(ctx, proto.MethodShellRun, p, &r); err != nil {
		return proto.ShellRunResult{}, err
	}
	if r.Reason == proto.ChatReadyNoAgent && r.Job == "" && r.CWD == "" ||
		r.Reason == "" && validShellJob(r.Job) && validShellCWD(r.CWD) {
		return r, nil
	}
	return proto.ShellRunResult{}, invalidShellResult()
}

// ShellCancel stops a job on the serve that accepted it.
func (s *ChatCalls) ShellCancel(ctx context.Context, job string) error {
	p := proto.ShellCancelParams{Job: job}
	if err := p.Validate(); err != nil {
		return err
	}
	var r proto.ShellCancelResult
	return s.shellCall(ctx, proto.MethodShellCancel, p, &r)
}

// ShellForward asks the serve that ran the job to prepare text for the draft.
func (s *ChatCalls) ShellForward(ctx context.Context, job string) (proto.ShellForwardResult, error) {
	p := proto.ShellForwardParams{Job: job}
	var r proto.ShellForwardResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	if err := s.shellCall(ctx, proto.MethodShellForward, p, &r); err != nil {
		return proto.ShellForwardResult{}, err
	}
	if r.Text == "" {
		return proto.ShellForwardResult{}, invalidShellResult()
	}
	return r, nil
}

// ShellComplete reads command history and PATH candidates from this serve.
func (s *ChatCalls) ShellComplete(ctx context.Context, p proto.ShellCompleteParams) (proto.ShellCompleteResult, error) {
	var r proto.ShellCompleteResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	if err := s.shellCall(ctx, proto.MethodShellComplete, p, &r); err != nil {
		return proto.ShellCompleteResult{}, err
	}
	if r.Reason == proto.ChatReadyNoAgent && r.CWD == "" && r.Env == "" && len(r.History) == 0 && len(r.Commands) == 0 ||
		r.Reason == "" && validShellCWD(r.CWD) && validShellEnv(r.Env) &&
			len(r.History) <= p.EffectiveLimit() && validShellCommands(r.Commands, p.EffectiveLimit()) {
		return r, nil
	}
	return proto.ShellCompleteResult{}, invalidShellResult()
}

func validShellCWD(dir string) bool { return path.IsAbs(dir) && path.Clean(dir) == dir }

func validShellJob(job string) bool { return (&proto.ShellCancelParams{Job: job}).Validate() == nil }

func validShellEnv(env string) bool { return env == proto.ShellEnvLogin || env == proto.ShellEnvServe }

func validShellCommands(commands []string, limit int) bool {
	if len(commands) > limit {
		return false
	}
	for _, name := range commands {
		if name == "" || strings.ContainsRune(name, '/') || strings.ContainsFunc(name, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r)
		}) {
			return false
		}
	}
	return true
}

func invalidShellResult() *proto.Error {
	return proto.Errorf(proto.CodeInternalError, "invalid quick shell result")
}

func (s *ChatCalls) shellCall(ctx context.Context, method string, params, result any) error {
	var raw json.RawMessage
	if err := call(ctx, s.conn, method, params, &raw); err != nil {
		if e, ok := proto.AsError(err); ok {
			return proto.Errorf(e.Code, "quick shell request failed")
		}
		return err
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, result) != nil {
		return invalidShellResult()
	}
	return nil
}

func (c *Client) shellJob(params json.RawMessage) {
	if c.opts.OnShellJob == nil {
		return
	}
	var j proto.ShellJob
	if json.Unmarshal(params, &j) != nil || !validShellJob(j.Job) ||
		len(j.Output) > proto.ShellEventBytes || len(j.Tail) > proto.ShellTailBytes || !validShellJobState(j) {
		return
	}
	c.opts.OnShellJob(j)
}

func validShellJobState(j proto.ShellJob) bool {
	if j.State != proto.ShellJobRunning && (!validShellEnv(j.Env) || j.ElapsedMs == nil || *j.ElapsedMs < 0 || j.Bytes == nil || *j.Bytes < 0) {
		return false
	}
	switch j.State {
	case proto.ShellJobRunning:
		return true
	case proto.ShellJobDone:
		return (j.Exit == nil) != (j.Signal == "")
	case proto.ShellJobFailed:
		return (j.Reason == proto.ShellJobStart || j.Reason == proto.ShellJobTimeout) && j.Exit == nil && j.Signal == ""
	case proto.ShellJobCanceled:
		return j.Exit == nil && j.Signal == ""
	}
	return false
}
