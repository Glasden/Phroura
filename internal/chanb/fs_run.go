package chanb

import (
	"context"
	"encoding/json"

	"phroura/internal/proto"
)

// FSRun starts a write as a job (§6.24 fs.run, ADR-0059): only ever on
// the user's click. Its progress and end arrive at Options.OnFSJob; a serve that
// restarts first ends it without one.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) FSRun(ctx context.Context, p proto.FSRunParams) (proto.FSRunResult, error) {
	var r proto.FSRunResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodFSRun, p, &r)
	}
	if err == nil && !proto.ValidFSJobID(r.Job) {
		err = proto.Errorf(proto.CodeInternalError, "invalid filesystem job id")
	}
	return r, err
}

// FSCancel stops a job, which then ends as canceled.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) FSCancel(ctx context.Context, job string) error {
	p := proto.FSCancelParams{Job: job}
	if err := p.Validate(); err != nil {
		return err
	}
	conn, err := c.current()
	if err == nil {
		var r proto.FSCancelResult
		err = call(ctx, conn, proto.MethodFSCancel, p, &r)
	}
	return err
}

// fsJob hands fs.job on under callbacks. Failure paths are never logged.
func (c *Client) fsJob(params json.RawMessage) {
	var job proto.FSJob
	if json.Unmarshal(params, &job) != nil || !proto.ValidFSJobID(job.Job) {
		if c.opts.Logf != nil {
			c.opts.Logf("channel B: invalid fs.job params")
		}
		return
	}
	if c.opts.OnFSJob != nil {
		c.opts.OnFSJob(job)
	}
}
