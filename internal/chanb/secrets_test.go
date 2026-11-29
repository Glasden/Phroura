package chanb

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSecretCalls(t *testing.T) {
	metadata := []proto.SecretMetadata{{Scope: "ph-web-1", Name: "API_KEY", Why: "untrusted reason", CreatedAt: "2026-11-01T20:30:00Z", ExpiresAt: "2026-11-02T20:30:00Z"}}
	remoteErr := proto.Errorf(proto.CodeInternalError, "remote-error").With("detail", "preserved")
	for _, tc := range []struct {
		name, method         string
		params, result, want any
		invoke               func(*Client, context.Context) (any, error)
	}{
		{"list", proto.MethodSecretList, proto.SecretListParams{}, proto.SecretListResult{Secrets: metadata}, metadata,
			func(c *Client, ctx context.Context) (any, error) { return c.SecretList(ctx) }},
		{"empty list", proto.MethodSecretList, proto.SecretListParams{}, proto.SecretListResult{Secrets: []proto.SecretMetadata{}}, []proto.SecretMetadata{},
			func(c *Client, ctx context.Context) (any, error) { return c.SecretList(ctx) }},
		{"delete name", proto.MethodSecretDelete, proto.SecretDeleteParams{Scope: "ph-web-1", Name: "API_KEY"}, proto.SecretDeleteResult{Deleted: 1}, 1,
			func(c *Client, ctx context.Context) (any, error) { return c.SecretDelete(ctx, "ph-web-1", "API_KEY") }},
		{"delete scope", proto.MethodSecretDelete, proto.SecretDeleteParams{Scope: "global"}, proto.SecretDeleteResult{Deleted: 3}, 3,
			func(c *Client, ctx context.Context) (any, error) { return c.SecretDelete(ctx, "global", "") }},
		{"delete missing", proto.MethodSecretDelete, proto.SecretDeleteParams{Scope: "global", Name: "MISSING"}, proto.SecretDeleteResult{}, 0,
			func(c *Client, ctx context.Context) (any, error) { return c.SecretDelete(ctx, "global", "MISSING") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan json.RawMessage, 4)
			fail := make(chan bool, 2)
			fail <- false
			fail <- true
			f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
				if req.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				if req.Method != tc.method {
					t.Errorf("unexpected method %s", req.Method)
				}
				requests <- req.Params
				if <-fail {
					return nil, remoteErr
				}
				return tc.result, nil
			})
			r := newRecorder()
			o := r.options()
			o.Dial = f.dial
			ctx := testContext(t)
			c := Start(ctx, nil, o)
			defer func() { c.Close(); f.stopped(t) }()
			r.state(t, Ready)
			got, err := tc.invoke(c, ctx)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("result=%+v err=%v", got, err)
			}
			var actual, expected any
			json.Unmarshal(receive(t, requests), &actual)
			encoded, _ := json.Marshal(tc.params)
			json.Unmarshal(encoded, &expected)
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("params=%v want=%v", actual, expected)
			}
			_, err = tc.invoke(c, ctx)
			if !reflect.DeepEqual(err, remoteErr) {
				t.Fatalf("remote error changed: %v", err)
			}
			receive(t, requests)
			for _, invalid := range []proto.SecretDeleteParams{
				{}, {Scope: "../scope"}, {Scope: "global", Name: "bad-name"}, {Scope: "global", Name: strings.Repeat("A", 257)},
			} {
				deleted, err := c.SecretDelete(ctx, invalid.Scope, invalid.Name)
				assertCode(t, err, proto.CodeInvalidParams)
				if deleted != 0 {
					t.Fatal("invalid deletion returned a count")
				}
			}
			select {
			case <-requests:
				t.Fatal("sent invalid parameters")
			default:
			}
			c.Close()
			_, err = tc.invoke(c, ctx)
			assertCode(t, err, proto.CodeNotReady)
		})
	}
}

func TestSecretStoreSanitizesRemoteErrors(t *testing.T) {
	const sentinel = "FAKE_PRIVATE_VALUE_SENTINEL"
	requests := make(chan proto.SecretStoreParams, 2)
	fail := false
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		var p proto.SecretStoreParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		requests <- p
		if fail {
			return nil, proto.Errorf(proto.CodeInternalError, sentinel).With("detail", sentinel)
		}
		return proto.SecretStoreResult{Path: "/dev/shm/phroura-1000/secrets/global/KEY", ExpiresAt: "2026-11-04T00:00:00Z"}, nil
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	p := proto.SecretStoreParams{Scope: "global", Name: "KEY", Value: sentinel, TTL: 60}
	got, err := c.SecretStore(ctx, p)
	if err != nil || got.Path == "" {
		t.Fatal("store failed")
	}
	if received := <-requests; received.Value != sentinel {
		t.Fatal("value not transferred")
	}
	fail = true
	_, err = c.SecretStore(ctx, p)
	<-requests
	assertCode(t, err, proto.CodeNotReady)
	if strings.Contains(err.Error(), sentinel) {
		t.Fatal("value leaked into error")
	}
	c.Close()
	_, err = c.SecretStore(ctx, p)
	assertCode(t, err, proto.CodeNotReady)
}

// TestSecretEnvCalls: inspect passes the names and the server's answer;
// a failed write keeps only a code the card explains, never the server's
// text, which could echo a value (ADR-0132).
func TestSecretEnvCalls(t *testing.T) {
	const sentinel = "FAKE_PRIVATE_VALUE_SENTINEL"
	writes := make(chan proto.SecretEnvWriteParams, 8)
	var writeErr *proto.Error
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodSecretEnvInspect:
			var p proto.SecretEnvInspectParams
			if err := req.Decode(&p); err != nil || p.Path != "/home/u/.env" || len(p.Names) != 2 {
				return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected params")
			}
			return proto.SecretEnvInspectResult{Exists: true, Present: []string{"B"}, Git: proto.SecretEnvIgnored}, nil
		case proto.MethodSecretEnvWrite:
			var p proto.SecretEnvWriteParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			writes <- p
			if writeErr != nil {
				return nil, writeErr
			}
			return proto.SecretEnvWriteResult{Path: p.Path, Created: true}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown")
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	got, err := c.SecretEnvInspect(ctx, "/home/u/.env", []string{"A", "B"})
	if err != nil || !got.Exists || !reflect.DeepEqual(got.Present, []string{"B"}) || got.Git != proto.SecretEnvIgnored {
		t.Fatalf("inspect: %+v %v", got, err)
	}
	_, err = c.SecretEnvInspect(ctx, "relative/.env", []string{"A"})
	assertCode(t, err, proto.CodeInvalidParams)
	p := proto.SecretEnvWriteParams{Path: "/home/u/.env", Set: []proto.SecretEnvEntry{{Name: "A", Value: sentinel}}, Keep: []string{"B"}}
	w, err := c.SecretEnvWrite(ctx, p)
	if err != nil || w.Path != p.Path || !w.Created {
		t.Fatalf("write: %+v %v", w, err)
	}
	if received := <-writes; !reflect.DeepEqual(received, p) {
		t.Fatalf("write params: %+v", received)
	}
	for code, want := range map[int]int{
		proto.CodeNotFound: proto.CodeNotFound, proto.CodeBusy: proto.CodeBusy, proto.CodeUnsupported: proto.CodeUnsupported,
		proto.CodeTooLarge: proto.CodeTooLarge, proto.CodeInternalError: proto.CodeNotReady, proto.CodeInvalidParams: proto.CodeNotReady,
	} {
		writeErr = proto.Errorf(code, sentinel).With("detail", sentinel)
		_, err = c.SecretEnvWrite(ctx, p)
		<-writes
		assertCode(t, err, want)
		if strings.Contains(err.Error(), sentinel) {
			t.Fatal("value leaked into error")
		}
		if pe, ok := proto.AsError(err); !ok || pe.Data["detail"] != nil {
			t.Fatalf("error kept the server's data: %#v", err)
		}
	}
	bad := proto.SecretEnvWriteParams{Path: "/home/u/.env", Set: []proto.SecretEnvEntry{{Name: "A", Value: "x\ny"}}}
	_, err = c.SecretEnvWrite(ctx, bad)
	assertCode(t, err, proto.CodeInvalidParams)
	select {
	case <-writes:
		t.Fatal("sent invalid parameters")
	default:
	}
}
