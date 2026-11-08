package helper

import (
	"context"
	"os/exec"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestNoTmuxServe(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("tmux"); err == nil {
		t.Fatal("test PATH unexpectedly contains tmux")
	}
	env := testMethodEnv(t)
	// Use the real PATH lookup, rather than testMethodEnv's tool stub.
	env.LookPath = exec.LookPath
	p := newServePeer(t, env)
	call := func(t *testing.T, method string, params, result any) error {
		t.Helper()
		ctx, cancel := context.WithTimeout(p.ctx, time.Second)
		defer cancel()
		return p.conn.Call(ctx, method, params, result)
	}
	var hello proto.ServeHelloResult
	if err := call(t, proto.MethodHello, proto.ServeHelloParams{Protocol: proto.Version, Terminal: "test"}, &hello); err != nil {
		t.Fatal(err)
	}
	if hello.Tmux.Available {
		t.Fatal("hello advertised unavailable tmux")
	}
	// Protocol §6.5 specifies unsupported for all four methods. Follow
	// each refusal with a useful request on the same stdio connection.
	for _, tc := range []struct {
		method string
		params any
	}{
		{proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{}},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ph-test-1", CWD: "/"}},
		{proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: "ph-test-1"}},
		{proto.MethodTmuxRename, proto.TmuxRenameParams{Name: "ph-test-1", NewName: "ph-test-2"}},
		{proto.MethodChatReady, proto.ChatReadyParams{Session: "ph-test-1", Agent: proto.AgentClaude}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			requireCode(t, call(t, tc.method, tc.params, nil), proto.CodeUnsupported)
			name := path.Join(t.TempDir(), "source.txt")
			writeTestFile(t, name, "source")
			cwd := path.Dir(name)
			var resolved proto.PathResolveResult
			if err := call(t, proto.MethodPathResolve, proto.PathResolveParams{Text: name + ":42:7", CWD: &cwd}, &resolved); err != nil {
				t.Fatal(err)
			}
			if resolved.Path == nil || *resolved.Path != name || resolved.Kind != "file" || resolved.Line != 42 || resolved.Column != 7 {
				t.Fatal("absolute path.resolve stopped working after tmux refusal")
			}
			var sessions proto.SessionsListResult
			if err := call(t, proto.MethodSessionsList, proto.SessionsListParams{Agents: []string{proto.AgentClaude}, Roots: map[string][]string{proto.AgentClaude: {}}}, &sessions); err != nil || len(sessions.Sessions) != 0 {
				t.Fatal("sessions.list did not return an empty isolated result")
			}
			select {
			case <-p.conn.Done():
				t.Fatal("serve closed after missing optional tool")
			default:
			}
		})
	}
}

func TestNoTmuxHookAndStatus(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	f := newHookTerminal(t, fakeOpts{})
	for _, command := range []string{"hook", "status"} {
		t.Run(command, func(t *testing.T) {
			env := hookEnv(f)
			env.LookPath = exec.LookPath
			env.Stdin = strings.NewReader(`{"hook_event_name":"Stop","session_id":"test-session"}`)
			args := []string{"status", "idle"}
			if command == "hook" {
				args = []string{"hook", "claude"}
			}
			type result struct {
				code     int
				out, err string
			}
			done := make(chan result, 1)
			before := hookCallCount(f)
			start := time.Now()
			go func() {
				code, out, errOut := runCLI(t, env, args...)
				done <- result{code, out, errOut}
			}()
			limit := 2 * time.Second
			if command == "hook" {
				limit = time.Second
			}
			select {
			case r := <-done:
				if r.code != proto.ExitOK || r.err != "" {
					t.Fatal("CLI failed without tmux")
				}
				if command == "hook" && (r.out != "" || time.Since(start) >= time.Second) {
					t.Fatal("hook violated silence or one-second budget")
				}
				if command == "status" && r.out != "status idle reported (no session)\n" {
					t.Fatal("status did not report without tmux")
				}
				f.checkNoToken(t, r.out, r.err)
			case <-time.After(limit):
				t.Fatal("CLI exceeded time budget without tmux")
			}
			if hookCallCount(f) != before+1 || f.lastCall(t).method != proto.MethodSessionStatus {
				t.Fatal("CLI returned without reporting session status")
			}
		})
	}
}
