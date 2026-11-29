package helper

import (
	"context"
	"encoding/json"
	"errors"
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

func TestSecretRequestFileCLI(t *testing.T) {
	const wantFile = "/work/project/config/settings.env"
	const usage = "values are in " + wantFile + " (mode 600); do not cat, echo, or print the file"
	terminal := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		var p proto.SecretRequestParams
		if req.Method != proto.MethodSecretRequest || req.Decode(&p) != nil || p.Validate() != nil || p.File != wantFile {
			t.Errorf("wrong file request: %+v", p)
		}
		return proto.SecretRequestResult{
			RequestID: "rq_file",
			File:      p.File,
			Secrets:   []proto.RequestedSecret{{Name: "KEPT", Path: p.File, Kept: true}, {Name: "NEW", Path: p.File}},
			Usage:     usage,
		}, nil
	}})
	env := terminal.env()
	env.Getwd = func() (string, error) { return "/work/project", nil }
	code, out, stderr := terminal.runIn(t, env, "secret", "request", "KEPT", "NEW", "--why", "test", "--file", "./unused/../config/settings.env")
	want := "kept KEPT (file " + wantFile + ")\nprovided NEW (file " + wantFile + ")\nuse: " + usage + "\n"
	if code != proto.ExitOK || out != want || stderr != "" {
		t.Fatalf("code = %d, stdout = %q, stderr = %q", code, out, stderr)
	}
	env.Getwd = func() (string, error) {
		return "", errors.New("unavailable")
	}
	code, out, _ = terminal.runIn(t, env, "secret", "request", "KEPT", "NEW", "--why", "test", "--file=/work/project//config/./settings.env", "--json")
	var result proto.SecretRequestResult
	if code != proto.ExitOK || json.Unmarshal([]byte(out), &result) != nil || result.File != wantFile || result.Usage != usage || len(result.Secrets) != 2 || !result.Secrets[0].Kept || result.Secrets[1].Kept {
		t.Fatalf("invalid JSON completion: %q", out)
	}
}

func TestSecretRequestFileUsage(t *testing.T) {
	env := Env{Getwd: func() (string, error) { return "", errors.New("unavailable") }}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--file", "/tmp/settings.env", "--global"}, "--file cannot be combined"},
		{[]string{"--file", "/tmp/settings.env", "--ttl", "60"}, "--file cannot be combined"},
		{[]string{"--file", "/tmp/settings.env", "--multiline"}, "--file cannot be combined"},
		{[]string{"--file", "relative.env"}, "relative --file needs a working directory"},
		{[]string{"--file="}, "--file needs a path"},
		{[]string{"--file=/tmp/.."}, "invalid secret request parameters"},
	} {
		code, out, stderr := runCLI(t, env, append([]string{"secret", "request", "KEY", "--why", "test"}, tc.args...)...)
		if code != proto.ExitUsage || out != "" || !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, "[--file PATH]") {
			t.Errorf("%v: code = %d, stdout = %q, stderr = %q", tc.args, code, out, stderr)
		}
	}
}
