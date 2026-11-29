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

// SecretEnvInspect looks at the dotenv file a private input card writes
// into (ADR-0132): which names have a value, never the values. Allow at
// least CallTimeout; cancellation restarts the entire serve connection.
func (c *Client) SecretEnvInspect(ctx context.Context, file string, names []string) (proto.SecretEnvInspectResult, error) {
	p := proto.SecretEnvInspectParams{Path: file, Names: names}
	var r proto.SecretEnvInspectResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodSecretEnvInspect, p, &r)
	}
	return r, err
}

// SecretEnvWrite merges private input into a dotenv file (ADR-0132). Its
// error keeps only a code the card explains, never the server's text,
// which could echo a value. Allow at least CallTimeout.
func (c *Client) SecretEnvWrite(ctx context.Context, p proto.SecretEnvWriteParams) (proto.SecretEnvWriteResult, error) {
	var r proto.SecretEnvWriteResult
	if err := p.Validate(); err != nil {
		return r, err
	}
	conn, err := c.current()
	if err == nil {
		err = call(ctx, conn, proto.MethodSecretEnvWrite, p, &r)
	}
	if err != nil {
		code := proto.CodeNotReady
		if pe, ok := proto.AsError(err); ok {
			switch pe.Code {
			case proto.CodeNotFound, proto.CodeUnsupported, proto.CodeTooLarge, proto.CodeBusy:
				code = pe.Code
			}
		}
		return proto.SecretEnvWriteResult{}, proto.Errorf(code, "secret env file was not written")
	}
	return r, nil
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
