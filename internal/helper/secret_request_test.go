package helper

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSecretRequestCLI(t *testing.T) {
	for _, pending := range []bool{false, true} {
		f := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method != proto.MethodSecretRequest {
				t.Error("wrong method")
			}
			var p proto.SecretRequestParams
			if req.Decode(&p) != nil || p.Validate() != nil || p.Wait != 60 || p.Lifetime() != 86400 {
				t.Error("invalid request defaults")
			}
			_ = req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: "rq_test", Kind: proto.RequestInput, Method: proto.MethodSecretRequest})
			if pending {
				return proto.PendingResult{Pending: true, RequestID: "rq_test"}, nil
			}
			return proto.SecretRequestResult{RequestID: "rq_test", Secrets: []proto.RequestedSecret{{Name: "KEY", Scope: "global", Path: "/dev/shm/phroura-1000/secrets/global/KEY", ExpiresAt: "2026-11-04T00:00:00Z"}}, Usage: "phroura secret run KEY -- <command>"}, nil
		}})
		code, out, stderr := f.run(t, "secret", "request", "KEY", "--why", "test")
		if !strings.Contains(stderr, "rq_test") {
			t.Fatal("pending ID missing")
		}
		if pending {
			if code != proto.ExitPending || !strings.Contains(out, "pending rq_test") {
				t.Fatal("pending output")
			}
		} else {
			if code != 0 || !strings.Contains(out, "provided KEY") || !strings.Contains(out, "use: phroura secret run KEY") {
				t.Fatal("completion output")
			}
		}
		code, out, _ = f.run(t, "secret", "request", "KEY", "--why", "test", "--json")
		if !json.Valid([]byte(out)) || pending && code != 5 || !pending && code != 0 {
			t.Fatal("JSON result")
		}
	}
}
func TestSecretRequestInvalidOffline(t *testing.T) {
	for _, args := range [][]string{{"KEY"}, {"key", "--why", "test"}, {"KEY", "KEY", "--why", "test"}, {"KEY", "--why", "test", "--ttl", "0"}, {"KEY", "--why", "test", "--wait", "601"}} {
		code, out, _ := runCLI(t, Env{}, append([]string{"secret", "request"}, args...)...)
		if code != 2 || out != "" {
			t.Fatal("invalid secret request connected or succeeded")
		}
	}
}
