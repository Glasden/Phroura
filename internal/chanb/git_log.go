package chanb

import (
	"context"

	"phroura/internal/proto"
)

// GitLog reads a page of commits (ADR-0031). Their text and ref names are
// untrusted server data.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) GitLog(ctx context.Context, p proto.GitLogParams) (proto.GitLogResult, error) {
	var r proto.GitLogResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodGitLog, p, &r)
	}
	return r, err
}

// GitRefs lists the branches (ADR-0031). Their names and paths are
// untrusted server data.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) GitRefs(ctx context.Context, p proto.GitRefsParams) (proto.GitRefsResult, error) {
	var r proto.GitRefsResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodGitRefs, p, &r)
	}
	return r, err
}
