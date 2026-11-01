package helper

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"glaterm/internal/proto"
)

func TestStatus(t *testing.T) {
	for _, session := range []*proto.SessionInfo{nil, {Name: "gt-web-1"}} {
		f := newHookTerminal(t, fakeOpts{session: session})
		for _, state := range []string{proto.StateRunning, proto.StateWaiting, proto.StateIdle, proto.StateEnded, proto.StateError} {
			message := strings.Repeat("中🙂", 100)
			code, out, errOut := f.runIn(t, hookEnv(f), "status", state, "--message", message)
			want := "status " + state + " reported (no session)\n"
			if session != nil {
				want = "status " + state + " reported (session gt-web-1)\n"
			}
			if code != 0 || out != want || errOut != "" {
				t.Errorf("status %s: %d %q %q, want %q", state, code, out, errOut, want)
			}
			var got proto.SessionStatusParams
			call := f.lastCall(t)
			if call.method != proto.MethodSessionStatus || json.Unmarshal(call.params, &got) != nil || got.State != state || got.Message != message || got.Agent != nil {
				t.Errorf("unexpected status: %+v", got)
			}
			if f.lastHello(t).Origin.Via != proto.ViaCLI {
				t.Error("status origin must be cli")
			}
		}
	}
}

func TestStatusJSON(t *testing.T) {
	const result = `{"future":[1,2]}`
	f := newHookTerminal(t, fakeOpts{handle: func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
		return json.RawMessage(result), nil
	}})
	code, out, errOut := f.runIn(t, hookEnv(f), "status", "waiting", "--json")
	if code != 0 || out != result+"\n" || errOut != "" {
		t.Errorf("status --json: %d %q %q", code, out, errOut)
	}
	var p proto.SessionStatusParams
	if json.Unmarshal(f.lastCall(t).params, &p) != nil || p.Message != "" || p.Agent != nil {
		t.Errorf("unexpected optional fields: %+v", p)
	}
}

func TestStatusUsage(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	for _, args := range [][]string{
		{"status"}, {"status", "future"}, {"status", "RUNNING"}, {"status", "idle", "extra"},
		{"status", "idle", "--message"}, {"status", "idle", "--bogus"},
		{"status", "waiting", "--message", strings.Repeat("x", 201)},
		{"status", "waiting", "--message", strings.Repeat("中", 201)},
		{"status", "waiting", "--message", string([]byte{0xff})},
	} {
		code, out, errOut := f.runIn(t, hookEnv(f), args...)
		if code != proto.ExitUsage || out != "" || !strings.HasPrefix(errOut, "glaterm: usage: ") || !strings.HasSuffix(errOut, usageStatus+"\n") {
			t.Errorf("%v: %d %q %q", args, code, out, errOut)
		}
	}
	code, out, errOut := f.runIn(t, hookEnv(f), "status", "--help")
	if code != 0 || out != usageStatus+"\n" || errOut != "" {
		t.Errorf("status --help: %d %q %q", code, out, errOut)
	}
	if f.cliConns(t) != 0 {
		t.Error("usage validation must not connect")
	}
}

func TestStatusOffline(t *testing.T) {
	e := testEnv(map[string]string{"HOME": t.TempDir()})
	for _, args := range [][]string{{"status", "waiting"}, {"status", "idle", "--json"}} {
		code, out, errOut := runCLI(t, e, args...)
		if code != proto.ExitNotConnected || out != "" || errOut != "glaterm: not connected\n" {
			t.Errorf("offline status: %d %q %q", code, out, errOut)
		}
	}
}

func TestStatusBadAnswer(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{handle: func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
		return []int{1}, nil
	}})
	code, out, errOut := f.runIn(t, hookEnv(f), "status", "idle")
	if code != proto.ExitError || out != "" || errOut != "glaterm: invalid answer from glaterm\n" {
		t.Errorf("bad status answer: %d %q %q", code, out, errOut)
	}
}
