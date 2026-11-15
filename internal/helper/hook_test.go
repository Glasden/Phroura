package helper

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func newHookTerminal(t *testing.T, opts fakeOpts) *fakeTerminal {
	t.Helper()
	if opts.hello == nil {
		opts.hello = func(_ context.Context, _ *proto.Request, _ proto.HelloParams) (any, error) {
			return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodSessionStatus}, Session: opts.session}, nil
		}
	}
	if opts.handle == nil {
		opts.handle = func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
			return map[string]any{}, nil
		}
	}
	return newFakeTerminal(t, opts)
}

func hookEnv(f *fakeTerminal) Env {
	e := f.env()
	getenv := e.Getenv
	e.Getenv = func(k string) string {
		if k == "HOME" {
			return f.home
		}
		return getenv(k)
	}
	e.Getuid = os.Getuid
	return e
}

func runHook(t *testing.T, env Env, args ...string) time.Duration {
	t.Helper()
	start := time.Now()
	code, out, errOut := runCLI(t, env, append([]string{"hook"}, args...)...)
	elapsed := time.Since(start)
	if code != 0 || out != "" || errOut != "" || elapsed >= time.Second {
		t.Fatalf("hook: code=%d stdout=%q stderr=%q elapsed=%v", code, out, errOut, elapsed)
	}
	return elapsed
}

func hookCallCount(f *fakeTerminal) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func TestHookClaudeEvents(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	for _, tc := range []struct {
		event, notification, message, state string
		typed, turnEnd                      bool
	}{
		{event: "SessionStart", state: proto.StateIdle},
		{event: "UserPromptSubmit", state: proto.StateRunning},
		{event: "PermissionRequest", state: proto.StateWaiting},
		{event: "PostToolUse", state: proto.StateRunning},
		{event: "Stop", state: proto.StateIdle, turnEnd: true},
		{event: "StopFailure", state: proto.StateIdle, turnEnd: true},
		{event: "SessionEnd", state: proto.StateEnded},
		{event: "Notification", typed: true, notification: "idle_prompt", message: "Idle now", state: proto.StateIdle},
		{event: "Notification", typed: true, notification: "permission_prompt", message: "Permission", state: proto.StateWaiting},
		{event: "Notification", typed: true, notification: "elicitation_dialog", state: proto.StateWaiting},
		{event: "Notification", typed: true, notification: "elicitation_url_dialog", state: proto.StateWaiting},
		{event: "Notification", typed: true, notification: "agent_needs_input", state: proto.StateWaiting},
		{event: "Notification", message: "legacy waiting", state: proto.StateWaiting},
		{event: "Notification", message: "Claude is waiting for your input", state: proto.StateIdle},
		{event: "Notification", message: "Claude is waiting for your input ", state: proto.StateWaiting},
		{event: "Notification", typed: true, notification: "permission_prompt", message: "Claude is waiting for your input", state: proto.StateWaiting},
		{event: "Notification", typed: true, notification: "auth_success"},
		{event: "Notification", typed: true, notification: "agent_completed"},
		{event: "Notification", typed: true, notification: "quota_warning"},
		{event: "Notification", typed: true, notification: "future_type"},
		{event: "Notification", typed: true, notification: ""},
		{event: "PreToolUse"},
		{event: "FutureEvent"},
	} {
		t.Run(tc.event+"/"+tc.notification+"/"+tc.message, func(t *testing.T) {
			event := map[string]any{
				"hook_event_name": tc.event, "session_id": "test-session", "transcript_path": "/home/u/transcript.jsonl", "cwd": "/home/u/proj",
				"source": "resume", "reason": "logout", "last_assistant_message": "the reply",
			}
			if tc.event == "PermissionRequest" {
				event["tool_name"] = "Bash"
				event["tool_input"] = map[string]string{"command": "echo synthetic-hook-test"}
				event["permission_suggestions"] = []any{map[string]string{"type": "addRules", "behavior": "allow"}}
			}
			if tc.event == "Notification" {
				event["message"] = tc.message
			} else {
				event["message"] = "must not send outside Notification"
			}
			if tc.typed {
				event["notification_type"] = tc.notification
			}
			b, _ := json.Marshal(event)
			e := hookEnv(f)
			e.Stdin = strings.NewReader(string(b))
			before := hookCallCount(f)
			runHook(t, e, "claude")
			if tc.state == "" {
				if hookCallCount(f) != before {
					t.Fatal("unmapped event sent status")
				}
				return
			}
			if hookCallCount(f) != before+1 {
				t.Fatal("expected exactly one status")
			}
			var got proto.SessionStatusParams
			call := f.lastCall(t)
			if call.method != proto.MethodSessionStatus || json.Unmarshal(call.params, &got) != nil {
				t.Fatalf("bad call: %+v", call)
			}
			want := proto.SessionStatusParams{State: tc.state, TurnEnd: tc.turnEnd, Agent: &proto.StatusAgent{
				Kind: proto.AgentClaude, SessionID: "test-session", TranscriptPath: "/home/u/transcript.jsonl", CWD: "/home/u/proj",
			}}
			if tc.event == "Notification" {
				want.Message = tc.message
			}
			if tc.turnEnd {
				want.Message = "the reply"
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v agent %+v, want %+v agent %+v", got, got.Agent, want, want.Agent)
			}
			hello := f.lastHello(t)
			if hello.Origin.Via != proto.ViaHook || hello.Token != f.token || hello.Origin.Tmux == nil || hello.Origin.CWD != e.getwd() {
				t.Error("hello did not preserve origin with via=hook and token")
			}
		})
	}
}

// TestHookClaudeConversationChange: /clear and /resume end a conversation, not the
// agent, and only a start says the model (protocol appendix B, 2.1.322).

// A subagent's events carry the parent's session ID and record (spike S21): only
// the ones that say the user is asked may change the parent's state.
func TestHookClaudeSubagentEvents(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	for _, tc := range []struct {
		event, notification string
		waiting             bool
	}{
		{event: "PermissionRequest", waiting: true},
		{event: "Notification", notification: "permission_prompt", waiting: true},
		{event: "Notification", notification: "agent_needs_input", waiting: true},
		{event: "Notification", notification: "idle_prompt"},
		{event: "UserPromptSubmit"},
		{event: "PostToolUse"},
		{event: "Stop"},
		{event: "StopFailure"},
		{event: "SessionEnd"},
		{event: "SubagentStart"},
		{event: "SubagentStop"},
	} {
		t.Run(tc.event+"/"+tc.notification, func(t *testing.T) {
			event := map[string]any{
				"hook_event_name": tc.event, "session_id": "parent-session", "transcript_path": "/home/u/parent.jsonl", "cwd": "/home/u/proj",
				"agent_id": "a88e9e908d2e49469", "agent_type": "general-purpose", "last_assistant_message": "API Error: 400",
			}
			if tc.notification != "" {
				event["notification_type"], event["message"] = tc.notification, "Claude needs your permission"
			}
			b, _ := json.Marshal(event)
			e := hookEnv(f)
			e.Stdin = strings.NewReader(string(b))
			before := hookCallCount(f)
			runHook(t, e, "claude")
			if !tc.waiting {
				if hookCallCount(f) != before {
					t.Fatal("a subagent's event changed the parent's state")
				}
				return
			}
			if hookCallCount(f) != before+1 {
				t.Fatal("expected exactly one status")
			}
			var got proto.SessionStatusParams
			call := f.lastCall(t)
			if call.method != proto.MethodSessionStatus || json.Unmarshal(call.params, &got) != nil {
				t.Fatalf("bad call: %+v", call)
			}
			if got.State != proto.StateWaiting || got.TurnEnd || got.Agent == nil || got.Agent.TranscriptPath != "/home/u/parent.jsonl" {
				t.Fatalf("status = %+v, agent = %+v", got, got.Agent)
			}
		})
	}
}

func TestHookClaudeConversationChange(t *testing.T) {
	for _, tc := range []struct {
		input string
		send  bool
		model string
	}{
		{`{"hook_event_name":"SessionEnd","reason":"clear"}`, false, ""},
		{`{"hook_event_name":"SessionEnd","reason":"resume"}`, false, ""},
		{`{"hook_event_name":"SessionEnd","reason":"prompt_input_exit"}`, true, ""},
		{`{"hook_event_name":"SessionEnd","reason":"logout"}`, true, ""},
		{`{"hook_event_name":"SessionEnd","reason":7}`, true, ""},
		{`{"hook_event_name":"SessionEnd"}`, true, ""},
		{`{"hook_event_name":"SessionStart","source":"startup","model":"claude-opus-5-5"}`, true, "claude-opus-5-5"},
		{`{"hook_event_name":"SessionStart","source":"clear"}`, true, ""},
		{`{"hook_event_name":"SessionStart","model":{"id":"claude-opus-5-5"}}`, true, ""},
		{`{"hook_event_name":"SessionStart","model":"opus\u202e"}`, true, ""},
		{`{"hook_event_name":"SessionStart","model":"` + strings.Repeat("m", proto.MaxChatModelIDBytes+1) + `"}`, true, ""},
		{`{"hook_event_name":"UserPromptSubmit","model":"claude-opus-5-5"}`, true, ""},
	} {
		p, err := parseHook(proto.AgentClaude, []byte(tc.input))
		if err != nil || (p != nil) != tc.send {
			t.Errorf("%s: got %+v, %v", tc.input, p, err)
			continue
		}
		if p == nil {
			continue
		}
		if p.Agent == nil || p.Agent.Model != tc.model || p.Validate() != nil {
			t.Errorf("%s: agent %+v, %v", tc.input, p.Agent, p.Validate())
		}
	}
}

func TestHookClaudeMessage(t *testing.T) {
	for _, message := range []string{strings.Repeat("x", 201), strings.Repeat("中🙂é", 100)} {
		b, _ := json.Marshal(map[string]string{"hook_event_name": "Notification", "message": message})
		p, err := parseHook(proto.AgentClaude, b)
		if err != nil || p == nil || !utf8.ValidString(p.Message) || p.Message != string([]rune(message)[:200]) {
			t.Fatalf("message truncation: %+v %v", p, err)
		}
		b, _ = json.Marshal(p)
		for _, omitted := range []string{"sessionId", "transcriptPath", "cwd"} {
			if strings.Contains(string(b), omitted) {
				t.Errorf("empty field %s was not omitted", omitted)
			}
		}
	}
}

func TestHookCodex(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	for _, tc := range []struct {
		args []string
		send bool
	}{
		{[]string{"codex", "ignored-prefix", `{"type":"agent-turn-complete","thread-id":"0199-test","turn-id":"turn","cwd":"/home/u/proj","input-messages":["ignore"],"last-assistant-message":"ignore"}`}, true},
		{[]string{"codex", `{"type":"other"}`}, false},
		{[]string{"codex"}, false},
		{[]string{"codex", `{"type":`}, false},
		{[]string{"codex", "null"}, false},
		{[]string{"codex", `{"type":"agent-turn-complete","padding":"` + strings.Repeat("x", maxHookArg) + `"}`}, false},
	} {
		before := hookCallCount(f)
		runHook(t, hookEnv(f), tc.args...)
		if !tc.send {
			if hookCallCount(f) != before {
				t.Error("unmapped Codex input sent status")
			}
			continue
		}
		var p proto.SessionStatusParams
		if hookCallCount(f) != before+1 || json.Unmarshal(f.lastCall(t).params, &p) != nil {
			t.Fatal("missing Codex status")
		}
		want := proto.SessionStatusParams{State: proto.StateIdle, TurnEnd: true, Message: "ignore", Agent: &proto.StatusAgent{Kind: proto.AgentCodex, SessionID: "0199-test", CWD: "/home/u/proj"}}
		if !reflect.DeepEqual(p, want) || f.lastHello(t).Origin.Via != proto.ViaHook {
			t.Errorf("Codex params = %+v agent %+v", p, p.Agent)
		}
	}
}

func TestHookInvalidInputAndParams(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	for _, input := range []string{
		`{"hook_event_name":`, `{"hook_event_name":"Stop"} trailing`, `[]`, "", "null",
		`{"hook_event_name":"Notification","notification_type":null}`,
		`{"hook_event_name":"Notification","notification_type":42}`,
		`{"hook_event_name":"Stop","cwd":"relative"}`,
		`{"hook_event_name":"Stop","session_id":"bad\nvalue"}`,
		`{"hook_event_name":"Stop","session_id":"` + strings.Repeat("x", 4097) + `"}`,
		`{"hook_event_name":"Stop","padding":"` + strings.Repeat("x", maxHookStdin) + `"}`,
	} {
		e := hookEnv(f)
		e.Stdin = strings.NewReader(input)
		runHook(t, e, "claude")
	}
	if n := f.cliConns(t); n != 0 {
		t.Errorf("invalid inputs opened %d connections", n)
	}
}

func TestHookMethodUnavailable(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: pingTime}) // hello advertises ping/preview only
	runHook(t, hookEnv(f), "codex", `{"type":"agent-turn-complete"}`)
	if f.cliConns(t) != 1 || hookCallCount(f) != 0 {
		t.Fatal("expected hello only when session.status is unavailable")
	}
}

func TestHookStdinDeadline(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex} {
		t.Run(kind, func(t *testing.T) {
			f := newHookTerminal(t, fakeOpts{})
			reader, writer := io.Pipe()
			defer reader.Close()
			defer writer.Close()
			e := hookEnv(f)
			e.Stdin = reader
			elapsed := runHook(t, e, kind)
			if elapsed < 250*time.Millisecond || elapsed > 600*time.Millisecond {
				t.Errorf("stdin deadline took %v, want about 300ms", elapsed)
			}
			if f.cliConns(t) != 0 {
				t.Error("incomplete stdin opened a connection")
			}
		})
	}
}

func TestHookInputLimit(t *testing.T) {
	r := strings.NewReader(strings.Repeat("x", maxHookStdin+100))
	b, err := readHookInput(r)
	if err != nil || len(b) != maxHookStdin || r.Len() != 100 {
		t.Fatalf("stdin limit: got %d bytes, remaining %d, error %v", len(b), r.Len(), err)
	}
	// A complete document of exactly the limit is within the allowed size.
	prefix, suffix := `{"hook_event_name":"Stop","padding":"`, `"}`
	input := prefix + strings.Repeat("x", maxHookStdin-len(prefix)-len(suffix)) + suffix
	f := newHookTerminal(t, fakeOpts{})
	e := hookEnv(f)
	e.Stdin = strings.NewReader(input)
	runHook(t, e, "claude")
	if hookCallCount(f) != 1 {
		t.Fatal("complete document at the size limit was discarded")
	}
}

// A Stop event carries the agent's final reply, so a long reply must not
// lose the turn's end: the session would look like it is still running.
func TestHookStopWithLongReply(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex} {
		t.Run(kind, func(t *testing.T) {
			f := newHookTerminal(t, fakeOpts{})
			e := hookEnv(f)
			e.Stdin = strings.NewReader(`{"hook_event_name":"Stop","session_id":"s","last_assistant_message":"` + strings.Repeat("x", 256<<10) + `"}`)
			runHook(t, e, kind)
			var p proto.SessionStatusParams
			if hookCallCount(f) != 1 || json.Unmarshal(f.lastCall(t).params, &p) != nil {
				t.Fatal("a Stop with a long reply sent no status")
			}
			if p.State != proto.StateIdle || !p.TurnEnd {
				t.Errorf("status = %+v, want idle at the end of a turn", p)
			}
			if got := len([]rune(p.Message)); got != proto.MaxStatusMessageLen {
				t.Errorf("message of %d runes, want the reply cut at %d", got, proto.MaxStatusMessageLen)
			}
		})
	}
}

func TestHookSharedDeadline(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{silent: true})
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	written := make(chan struct{})
	go func() {
		defer close(written)
		time.Sleep(180 * time.Millisecond)
		io.WriteString(writer, `{"hook_event_name":"Stop"}`)
		writer.Close()
	}()
	e := hookEnv(f)
	e.Stdin = reader
	elapsed := runHook(t, e, "claude")
	<-written
	if elapsed < 700*time.Millisecond || elapsed > 950*time.Millisecond {
		t.Errorf("stdin and hello did not share the 800ms budget: %v", elapsed)
	}
	assertNoHookLog(t, f.home)
}

func TestHookOfflineDoesNotLog(t *testing.T) {
	for _, tc := range []string{"missing_token", "missing_socket", "refused", "hello_closes", "hello_timeout"} {
		t.Run(tc, func(t *testing.T) {
			f := newHookTerminal(t, fakeOpts{silent: tc == "hello_timeout", hangUp: tc == "hello_closes"})
			if tc == "missing_token" {
				if err := os.Remove(path.Join(path.Dir(f.sock), proto.TokenName)); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "missing_socket" {
				if err := os.Remove(f.sock); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "refused" {
				// Stop listening but retain the Unix socket file.
				f.ln.(*net.UnixListener).SetUnlinkOnClose(false)
				f.ln.Close()
			}
			start := time.Now()
			runHook(t, hookEnv(f), "codex", `{"type":"agent-turn-complete"}`)
			if tc == "hello_timeout" && time.Since(start) < 650*time.Millisecond {
				t.Error("hello did not wait for the shared deadline")
			}
			assertNoHookLog(t, f.home)
		})
	}
}

func assertNoHookLog(t *testing.T, home string) {
	t.Helper()
	if _, err := os.Stat(path.Join(home, ".phroura/logs/hook.log")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no hook log, got %v", err)
	}
}

func requireHookLinux(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("hook log deployment targets Linux")
	}
}

func readHookLog(t *testing.T, f *fakeTerminal) string {
	t.Helper()
	b, err := os.ReadFile(path.Join(f.home, ".phroura/logs/hook.log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHookFailureLogIsSanitized(t *testing.T) {
	requireHookLinux(t)
	const sentinel = "PRIVATE-HOOK-SENTINEL"
	for _, stage := range []string{"hello", "status"} {
		t.Run(stage, func(t *testing.T) {
			fail := func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: sentinel})
				return nil, proto.Errorf(proto.CodeInternalError, "%s", sentinel).With("reason", sentinel)
			}
			opts := fakeOpts{handle: fail}
			if stage == "hello" {
				opts.hello = func(ctx context.Context, req *proto.Request, _ proto.HelloParams) (any, error) {
					return fail(ctx, req, nil)
				}
			}
			f := newHookTerminal(t, opts)
			e := hookEnv(f)
			e.Stdin = strings.NewReader(`{"hook_event_name":"Notification","message":"` + sentinel + `","session_id":"` + sentinel + `","transcript_path":"/` + sentinel + `","cwd":"/` + sentinel + `"}`)
			runHook(t, e, "claude")
			log := readHookLog(t, f)
			want := "2026-10-31T12:00:00Z hook claude: status failed (-32603)\n"
			if stage == "hello" {
				want = "2026-10-31T12:00:00Z hook claude: connection failed (-32603)\n"
			}
			if log != want || strings.Contains(log, sentinel) || strings.Contains(log, f.token) || strings.Contains(log, f.home) {
				t.Fatal("log must contain exactly one fixed, sanitized line")
			}
		})
	}
}

type panicHookReader struct{}

func (panicHookReader) Read([]byte) (int, error) { panic("private panic value") }

func TestHookPanic(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	e := hookEnv(f)
	e.Stdin = panicHookReader{}
	runHook(t, e, "claude")
	e = hookEnv(f)
	e.Getwd = func() (string, error) { panic("private panic value") }
	runHook(t, e, "codex", `{"type":"agent-turn-complete"}`)
	if runtime.GOOS == "linux" && strings.Contains(readHookLog(t, f), "private panic value") {
		t.Fatal("panic payload reached log")
	}
}

func TestHookLogRotation(t *testing.T) {
	requireHookLinux(t)
	f := newHookTerminal(t, fakeOpts{})
	e := hookEnv(f)
	runHook(t, e, "codex", "bad JSON") // create checked private directories
	name := path.Join(f.home, ".phroura/logs/hook.log")
	previous := strings.Repeat("x", maxHookLogSize+1)
	if err := os.WriteFile(name, []byte(previous), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name+".1", []byte("old backup"), 0600); err != nil {
		t.Fatal(err)
	}
	runHook(t, e, "codex", "bad JSON")
	b, err := os.ReadFile(name + ".1")
	if err != nil || string(b) != previous {
		t.Fatal("rotation did not replace the backup with the oversized log")
	}
	if got := readHookLog(t, f); got != "2026-10-31T12:00:00Z hook codex: invalid input (json)\n" {
		t.Errorf("new log = %q", got)
	}
	info, err := os.Stat(name)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("log must be mode 0600")
	}
}

func TestHookLogUnsafeFiles(t *testing.T) {
	requireHookLinux(t)
	for _, unsafe := range []string{"symlink", "mode", "directory", "backup_symlink", "logs_symlink"} {
		t.Run(unsafe, func(t *testing.T) {
			f := newHookTerminal(t, fakeOpts{})
			e := hookEnv(f)
			runHook(t, e, "codex", "bad JSON")
			name := path.Join(f.home, ".phroura/logs/hook.log")
			target := path.Join(f.home, "target")
			if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
				t.Fatal(err)
			}
			switch unsafe {
			case "symlink":
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, name); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(name, 0644); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(name, 0700); err != nil {
					t.Fatal(err)
				}
			case "backup_symlink":
				if err := os.Symlink(target, name+".1"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(strings.Repeat("x", maxHookLogSize+1)), 0600); err != nil {
					t.Fatal(err)
				}
			case "logs_symlink":
				logs := path.Dir(name)
				if err := os.Rename(logs, logs+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(logs+"-old", logs); err != nil {
					t.Fatal(err)
				}
			}
			runHook(t, e, "codex", "bad JSON")
			b, err := os.ReadFile(target)
			if err != nil || string(b) != "untouched" {
				t.Fatal("unsafe logging changed the symlink target")
			}
		})
	}
}

// TestHookStopWithOddReply: the reply field's shape is the agent's. Another one
// costs the notification its words, not the turn's end.
func TestHookStopWithOddReply(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		in   string
	}{
		{"claude number", []string{proto.AgentClaude}, `{"hook_event_name":"Stop","session_id":"s","last_assistant_message":42}`},
		{"claude null", []string{proto.AgentClaude}, `{"hook_event_name":"Stop","session_id":"s","last_assistant_message":null}`},
		{"codex object", []string{proto.AgentCodex}, `{"hook_event_name":"Stop","session_id":"s","last_assistant_message":{"text":"x"}}`},
		{"codex notify null", []string{proto.AgentCodex, `{"type":"agent-turn-complete","thread-id":"s","last-assistant-message":null}`}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookTerminal(t, fakeOpts{})
			e := hookEnv(f)
			e.Stdin = strings.NewReader(tc.in)
			runHook(t, e, tc.args...)
			var p proto.SessionStatusParams
			if hookCallCount(f) != 1 || json.Unmarshal(f.lastCall(t).params, &p) != nil {
				t.Fatal("no status")
			}
			if p.State != proto.StateIdle || !p.TurnEnd || p.Message != "" {
				t.Errorf("status = %+v, want idle at the end of a turn, without words", p)
			}
		})
	}
}

// TestHookClaudeTranscriptElsewhere: a record the hook names that isn't there is the
// conversation's own under another project directory when there is just one such,
// as after --resume from a worktree's main checkout; otherwise it stays as named.
func TestHookClaudeTranscriptElsewhere(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	const id = "727b0a4f-a8a9-4bca-9893-b5e235014b24"
	root := path.Join(t.TempDir(), "projects")
	named := path.Join(root, "-workspace-app", id+".jsonl")
	worktree := path.Join(root, "-workspace-app--claude-worktrees-perf", id+".jsonl")
	report := func(transcript string) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "session_id": id, "transcript_path": transcript, "cwd": "/workspace/app"})
		e := hookEnv(f)
		e.Stdin = strings.NewReader(string(b))
		runHook(t, e, "claude")
		var got proto.SessionStatusParams
		if call := f.lastCall(t); call.method != proto.MethodSessionStatus || json.Unmarshal(call.params, &got) != nil || got.Agent == nil {
			t.Fatalf("bad call: %+v", call)
		}
		return got.Agent.TranscriptPath
	}
	// Not there yet, nor anywhere else: a new conversation's.
	if got := report(named); got != named {
		t.Fatalf("new conversation: %q", got)
	}
	writeTestFile(t, worktree, "{}\n")
	if got := report(named); got != worktree {
		t.Fatalf("recorded under the worktree: %q, want %q", got, worktree)
	}
	// Two of them: which one is meant isn't known.
	writeTestFile(t, path.Join(root, "-other", id+".jsonl"), "{}\n")
	if got := report(named); got != named {
		t.Fatalf("two records: %q", got)
	}
	// One that is there is taken as named.
	writeTestFile(t, named, "{}\n")
	if got := report(named); got != named {
		t.Fatalf("there: %q", got)
	}
	// Only a record's name is looked for elsewhere.
	other := path.Join(root, "-workspace-app", "notes.txt")
	if got := report(other); got != other {
		t.Fatalf("not a record: %q", got)
	}
}
