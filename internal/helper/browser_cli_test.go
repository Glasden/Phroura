package helper

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

const testCDPURL = "ws://127.0.0.1:41873/devtools/browser/Zk3x9cdpTOKENsentinel0123"

// execRecorder stands in for execve.
type execRecorder struct {
	called        bool
	program       string
	argv, environ []string
	err           error
}

func (r *execRecorder) exec(program string, argv, env []string) error {
	r.called, r.program, r.argv, r.environ = true, program, argv, env
	if r.err != nil {
		return r.err
	}
	return errors.New("execve returned")
}

func browserEnv(f *fakeTerminal, r *execRecorder, installed bool) Env {
	env := f.env()
	env.LookPath = func(name string) (string, error) {
		if installed && name == "agent-browser" {
			return "/usr/local/bin/agent-browser", nil
		}
		return "", errors.New("not found")
	}
	env.Environ = func() []string {
		return []string{"PATH=/usr/bin", "AGENT_BROWSER_CDP=ws://old", "AGENT_BROWSER_SESSION=default", "HOME=/home/u"}
	}
	env.Exec = r.exec
	return env
}

func TestBrowserExecsAgentBrowserWithTheEndpoint(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
		return proto.BrowserAttachResult{CDPURL: testCDPURL, Session: "phroura-5f0c2a91d4e7b836", Created: true}, nil
	}})
	var r execRecorder
	code, out, stderr := f.runIn(t, browserEnv(f, &r, true), "browser", "open", "http://localhost:5173", "--json")
	if !r.called || r.program != "/usr/local/bin/agent-browser" {
		t.Fatalf("exec %+v", r)
	}
	if !slices.Equal(r.argv, []string{"agent-browser", "open", "http://localhost:5173", "--json"}) {
		t.Fatalf("argv %q", r.argv)
	}
	want := []string{"PATH=/usr/bin", "HOME=/home/u", "AGENT_BROWSER_CDP=" + testCDPURL, "AGENT_BROWSER_SESSION=phroura-5f0c2a91d4e7b836"}
	if !slices.Equal(r.environ, want) {
		t.Fatalf("env %q", r.environ)
	}
	call := f.lastCall(t)
	var p proto.BrowserAttachParams
	if call.method != proto.MethodBrowserAttach || json.Unmarshal(call.params, &p) != nil || p.Wait != 60 {
		t.Fatalf("wire %s %s", call.method, call.params)
	}
	// Only a failed exec returns; even then the endpoint stays unprinted.
	if code != 1 || out != "" || strings.Contains(stderr, "Zk3x9") || !strings.Contains(stderr, "cannot run agent-browser") {
		t.Fatalf("%d %q %q", code, out, stderr)
	}
}

func TestBrowserLocalCasesNeverConnect(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
		t.Error("connected")
		return nil, nil
	}})
	for _, tc := range []struct {
		args      []string
		installed bool
		code      int
		exec      bool
		stderr    string
	}{
		{[]string{"browser", "open", "x"}, false, 1, false, "phroura: unsupported: agent-browser is not installed; install it with: npm install -g agent-browser\n"},
		{[]string{"browser"}, false, 1, false, "phroura: unsupported: agent-browser is not installed"},
		{[]string{"browser", "--help"}, false, 0, false, ""},
		{[]string{"browser", "--help"}, true, 1, true, "cannot run agent-browser"},
		{[]string{"browser", "--version"}, true, 1, true, "cannot run agent-browser"},
		{[]string{"browser"}, true, 1, true, "cannot run agent-browser"},
		{[]string{"browser", "--cdp", "9222", "open", "x"}, true, 2, false, "drop --cdp"},
		{[]string{"browser", "open", "x", "--session=other"}, true, 2, false, "drop --session"},
		{[]string{"browser", "-p", "browserbase", "open", "x"}, true, 2, false, "drop -p"},
		{[]string{"browser", "--auto-connect", "snapshot"}, true, 2, false, "drop --auto-connect"},
		{[]string{"browser", "--engine", "lightpanda", "open", "x"}, true, 2, false, "drop --engine"},
	} {
		var r execRecorder
		code, out, stderr := f.runIn(t, browserEnv(f, &r, tc.installed), tc.args...)
		if code != tc.code || r.called != tc.exec || !strings.Contains(stderr, tc.stderr) {
			t.Errorf("%q: %d exec=%v %q %q", tc.args, code, r.called, out, stderr)
		}
		if len(tc.args) > 1 && tc.args[1] == "--help" && !strings.Contains(out, "phroura handoff") {
			t.Errorf("%q: help %q", tc.args, out)
		}
		// Without an endpoint the environment passes through unchanged.
		if r.called && !slices.Contains(r.environ, "AGENT_BROWSER_CDP=ws://old") {
			t.Errorf("%q: environment %q", tc.args, r.environ)
		}
	}
	if n := len(f.calls); n != 0 {
		t.Fatalf("%d calls", n)
	}
}

// Arguments after -- are agent-browser's data, not flags.
func TestBrowserReservedFlagsStopAtDoubleDash(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
		return proto.BrowserAttachResult{CDPURL: testCDPURL, Session: "phroura-5f0c2a91d4e7b836"}, nil
	}})
	var r execRecorder
	f.runIn(t, browserEnv(f, &r, true), "browser", "eval", "--", "--session")
	if !r.called {
		t.Fatal("refused")
	}
}

func TestBrowserPendingAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		handle func(context.Context, *proto.Request, *proto.Conn) (any, error)
		code   int
		out    string
		stderr string
	}{
		{"pending", func(_ context.Context, r *proto.Request, _ *proto.Conn) (any, error) {
			r.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: "rq_b", Method: r.Method, Kind: proto.RequestConfirm})
			return proto.PendingResult{Pending: true, RequestID: "rq_b"}, nil
		}, 5, "pending rq_b — run: phroura wait rq_b\n", "phroura: waiting for user (rq_b)"},
		{"off", func(context.Context, *proto.Request, *proto.Conn) (any, error) {
			return nil, proto.Errorf(proto.CodePolicyDenied, proto.BrowserOffMessage)
		}, 4, "", "phroura: policy_denied: " + proto.BrowserOffMessage},
		{"restart", func(context.Context, *proto.Request, *proto.Conn) (any, error) {
			return nil, proto.Errorf(proto.CodeNotReady, proto.BrowserRestartMessage)
		}, 1, "", proto.BrowserRestartMessage},
		{"bad url", func(context.Context, *proto.Request, *proto.Conn) (any, error) {
			return proto.BrowserAttachResult{CDPURL: "ws://10.0.0.1:9222/devtools/browser/Zk3x9cdpTOKENsentinel0123", Session: "phroura-5f0c2a91d4e7b836"}, nil
		}, 1, "", "phroura: "},
		{"bad session", func(context.Context, *proto.Request, *proto.Conn) (any, error) {
			return proto.BrowserAttachResult{CDPURL: testCDPURL, Session: "default; rm -rf"}, nil
		}, 1, "", "phroura: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeTerminal(t, fakeOpts{handle: tc.handle})
			var r execRecorder
			code, out, stderr := f.runIn(t, browserEnv(f, &r, true), "browser", "snapshot")
			if code != tc.code || out != tc.out || !strings.Contains(stderr, tc.stderr) || r.called || strings.Contains(stderr, "Zk3x9") {
				t.Fatalf("%d exec=%v %q %q", code, r.called, out, stderr)
			}
		})
	}
}

func TestHandoff(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
		return proto.BrowserHandoffResult{HandedBack: true}, nil
	}})
	code, out, stderr := f.run(t, "handoff", "--why", "请登录")
	if code != 0 || out != "the user handed the tab back; continue with phroura browser\n" || stderr != "" {
		t.Fatalf("%d %q %q", code, out, stderr)
	}
	call := f.lastCall(t)
	var p proto.BrowserHandoffParams
	if call.method != proto.MethodBrowserHandoff || json.Unmarshal(call.params, &p) != nil || p != (proto.BrowserHandoffParams{Why: "请登录", Wait: 60}) {
		t.Fatalf("wire %s %s", call.method, call.params)
	}
	code, out, _ = f.run(t, "handoff", "--why=x", "--wait=0", "--json")
	if code != 0 || out != "{\"handedBack\":true}\n" {
		t.Fatalf("%d %q", code, out)
	}
	for _, args := range [][]string{{"handoff"}, {"handoff", "--why", " "}, {"handoff", "--why=x", "extra"}, {"handoff", "--why=x", "--wait=601"}} {
		if code, _, _ := f.run(t, args...); code != 2 {
			t.Errorf("%q: %d", args, code)
		}
	}
}

// request.wait hands back browser results; the endpoint's URL is never
// printed, not even with --json.
func TestWaitBrowserResults(t *testing.T) {
	for _, tc := range []struct {
		result   any
		out, raw string
	}{
		{proto.BrowserAttachResult{CDPURL: testCDPURL, Session: "phroura-5f0c2a91d4e7b836", Created: true},
			"browser control allowed for this session; run phroura browser again\n",
			"{\"created\":true,\"session\":\"phroura-5f0c2a91d4e7b836\"}\n"},
		{proto.BrowserHandoffResult{HandedBack: true}, "the user handed the tab back; continue with phroura browser\n", "{\"handedBack\":true}\n"},
		{proto.BrowserNavigateResult{Host: "192.168.1.20"}, "allowed 192.168.1.20 for this session's browser tabs; open it again\n", "{\"host\":\"192.168.1.20\"}\n"},
		{proto.BrowserNavigateResult{Host: "evil\x1b[2J"}, "{\"host\":\"evil\\u001b[2J\"}\n", "{\"host\":\"evil\\u001b[2J\"}\n"},
	} {
		f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) { return tc.result, nil }})
		code, out, stderr := f.run(t, "wait", "rq_1")
		if code != 0 || out != tc.out || stderr != "" {
			t.Errorf("%+v: %d %q %q", tc.result, code, out, stderr)
		}
		code, out, _ = f.run(t, "wait", "rq_1", "--json")
		if code != 0 || out != tc.raw {
			t.Errorf("%+v json: %d %q", tc.result, code, out)
		}
	}
}
