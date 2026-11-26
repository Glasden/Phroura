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
// serve answers it out of order (§6.8): a timeout or cancellation after the
// request was written only gives this answer up, without closing the
// connection or restarting serve; see callUnqueued.
func (c *Client) GitChanges(ctx context.Context, p proto.GitChangesParams) (proto.GitChangesResult, error) {
	var r proto.GitChangesResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = callUnqueued(ctx, conn, proto.MethodGitChanges, p, &r)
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

// ChatTurnChanges counts what a turn changed in its files since before it
// (§6.18, ADR-0040), a file for each asked about, in their order. Paths and
// counts are untrusted server data.
func (c *Client) ChatTurnChanges(ctx context.Context, p proto.ChatTurnChangesParams) (proto.ChatTurnChangesResult, error) {
	var r proto.ChatTurnChangesResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodChatTurnChanges, p, &r)
	}
	if err != nil {
		return proto.ChatTurnChangesResult{}, err
	}
	if len(r.Files) != len(p.Files) {
		return proto.ChatTurnChangesResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid chat turn result")
	}
	for i, f := range r.Files {
		if f.Path != p.Files[i].Path || (f.Additions == nil) != (f.Deletions == nil) || f.Additions != nil && (*f.Additions < 0 || *f.Deletions < 0) {
			return proto.ChatTurnChangesResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid chat turn result")
		}
	}
	return r, nil
}

// ChatTurnFile reads one of a turn's files before the turn and now (§6.18).
// Contents are untrusted server data.
func (c *Client) ChatTurnFile(ctx context.Context, p proto.ChatTurnFileParams) (proto.ChatTurnFileResult, error) {
	var r proto.ChatTurnFileResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodChatTurnFile, p, &r)
	}
	if err == nil && r.Unknown && r.Old != nil {
		r, err = proto.ChatTurnFileResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid chat turn result")
	}
	return r, err
}
