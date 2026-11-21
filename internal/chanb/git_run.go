package chanb

import (
	"context"
	"encoding/json"

	"phroura/internal/proto"
)

// GitRun starts a write as a job (§6.8 git.run, ADR-0031): only ever on
// the user's click. Its end arrives at Options.OnGitJob; a serve that
// restarts first ends it without one.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) GitRun(ctx context.Context, p proto.GitRunParams) (proto.GitRunResult, error) {
	r, _, err := c.GitRunConn(ctx, p)
	return r, err
}

// GitRunConn is like GitRun and also returns the exact serve connection that
// accepted the job so callers can bind follow-up cancellation to that serve.
func (c *Client) GitRunConn(ctx context.Context, p proto.GitRunParams) (proto.GitRunResult, *proto.Conn, error) {
	var r proto.GitRunResult
	if err := p.Validate(); err != nil {
		return r, nil, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodGitRun, p, &r)
	}
	if err == nil && !proto.ValidGitJobID(r.Job) {
		err = proto.Errorf(proto.CodeInternalError, "invalid git job id")
	}
	return r, conn, err
}

// GitCancel stops a job, which then ends as canceled.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) GitCancel(ctx context.Context, job string) error {
	return c.GitCancelConn(ctx, nil, job)
}

// GitCancelConn stops job only if the current serve connection is still target
// (when non-nil), preventing a reused gj_N from canceling a newer serve's job.
func (c *Client) GitCancelConn(ctx context.Context, target *proto.Conn, job string) error {
	p := proto.GitCancelParams{Job: job}
	if err := p.Validate(); err != nil {
		return err
	}
	conn, err := c.current()
	if err != nil {
		return err
	}
	if target != nil && conn != target {
		return nil
	}
	var r proto.GitCancelResult
	return call(ctx, conn, proto.MethodGitCancel, p, &r)
}

// gitJob hands a git.job on, under callbacks. Its output is untrusted and
// may hold credentials: never logged.
func (c *Client) gitJob(params json.RawMessage) {
	var job proto.GitJob
	if json.Unmarshal(params, &job) != nil || !proto.ValidGitJobID(job.Job) {
		if c.opts.Logf != nil {
			c.opts.Logf("channel B: invalid git.job params")
		}
		return
	}
	if c.opts.OnGitJob != nil {
		c.opts.OnGitJob(job)
	}
}
