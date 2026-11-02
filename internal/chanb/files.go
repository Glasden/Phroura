package chanb

import (
	"context"

	"phroura/internal/proto"
)

// PathResolve resolves terminal text. Returned paths are untrusted server data.
// Allow at least CallTimeout; a shorter UI deadline must only discard the result.
func (c *Client) PathResolve(ctx context.Context, p proto.PathResolveParams) (proto.PathResolveResult, error) {
	var r proto.PathResolveResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodPathResolve, p, &r)
	}
	return r, err
}

// GitChanges lists changes. Returned paths and names are untrusted server data.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) GitChanges(ctx context.Context, p proto.GitChangesParams) (proto.GitChangesResult, error) {
	var r proto.GitChangesResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodGitChanges, p, &r)
	}
	return r, err
}

// GitFileVersions reads file versions. Contents are untrusted server data.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) GitFileVersions(ctx context.Context, p proto.GitFileVersionsParams) (proto.GitFileVersionsResult, error) {
	var r proto.GitFileVersionsResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodGitFileVersions, p, &r)
	}
	return r, err
}
