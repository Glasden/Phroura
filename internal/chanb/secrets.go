package chanb

import (
	"context"

	"phroura/internal/proto"
)

// SecretList returns metadata only. Server-provided text is untrusted.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) SecretList(ctx context.Context) ([]proto.SecretMetadata, error) {
	p := proto.SecretListParams{}
	var r proto.SecretListResult
	if err := p.Validate(); err != nil {
		return nil, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodSecretList, p, &r)
	}
	return r.Secrets, err
}

// SecretDelete deletes a named secret, or its entire scope when name is empty.
// Allow at least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) SecretDelete(ctx context.Context, scope, name string) (int, error) {
	p := proto.SecretDeleteParams{Scope: scope, Name: name}
	var r proto.SecretDeleteResult
	if err := p.Validate(); err != nil {
		return 0, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodSecretDelete, p, &r)
	}
	return r.Deleted, err
}

// SecretStore transfers private input without exposing server error text.
func (c *Client) SecretStore(ctx context.Context, p proto.SecretStoreParams) (proto.SecretStoreResult, error) {
	var r proto.SecretStoreResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodSecretStore, p, &r)
	}
	if err != nil {
		return proto.SecretStoreResult{}, proto.Errorf(proto.CodeNotReady, "secret storage is unavailable")
	}
	return r, nil
}
