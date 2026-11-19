package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestHookCodexSamples(t *testing.T) {
	setupTestHome(t)
	f := newHookTerminal(t, fakeOpts{})
	used := map[string]bool{}
	for _, tc := range []struct {
		file, state string
		turnEnd     bool
		message     string
	}{
		{"session-start.startup.json", proto.StateIdle, false, ""},
		{"session-start.resume.json", proto.StateIdle, false, ""},
		{"session-start.clear.json", proto.StateIdle, false, ""},
		{"session-start.compact.json", proto.StateIdle, false, ""},
		{"session-start.exec.json", proto.StateIdle, false, ""},
		{"user-prompt-submit.json", proto.StateRunning, false, ""},
		{"user-prompt-submit.subagent.json", "", false, ""},
		{"permission-request.json", proto.StateWaiting, false, ""},
		{"pre-tool-use.request-user-input.json", proto.StateWaiting, false, ""},
		{"post-tool-use.bash.json", proto.StateRunning, false, ""},
		{"post-tool-use.spawn-agent.json", proto.StateRunning, false, ""},
		{"stop.json", proto.StateIdle, true, "tool finished"},
		{"interrupt.json", proto.StateIdle, false, ""},
		{"interrupt.after-deny.json", proto.StateIdle, false, ""},
		{"session-end.json", proto.StateEnded, false, ""},
		{"notify.agent-turn-complete.json", proto.StateIdle, true, "pong"},
		{"notify.title-thread.json", proto.StateIdle, true, "pong"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			used[tc.file] = true
			input, err := os.ReadFile(path.Join("testdata/codex", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			var payload struct {
				SessionID      string `json:"session_id"`
				ThreadID       string `json:"thread-id"`
				TranscriptPath string `json:"transcript_path"`
				CWD            string `json:"cwd"`
			}
			if err := json.Unmarshal(input, &payload); err != nil {
				t.Fatal(err)
			}
			env := hookEnv(f)
			args := []string{"codex"}
			if strings.HasPrefix(tc.file, "notify.") {
				args = append(args, "ignored-prefix", string(input))
				payload.SessionID = payload.ThreadID
			} else {
				env.Stdin = bytes.NewReader(input)
			}
			before := hookCallCount(f)
			runHook(t, env, args...)
			if tc.state == "" {
				if hookCallCount(f) != before {
					t.Fatal("subagent sent status")
				}
				return
			}
			if hookCallCount(f) != before+1 {
				t.Fatal("missing status")
			}
			var got proto.SessionStatusParams
			if err := json.Unmarshal(f.lastCall(t).params, &got); err != nil {
				t.Fatal(err)
			}
			want := proto.SessionStatusParams{State: tc.state, TurnEnd: tc.turnEnd, Message: tc.message, Agent: &proto.StatusAgent{Kind: proto.AgentCodex, SessionID: payload.SessionID, TranscriptPath: payload.TranscriptPath, CWD: payload.CWD}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v agent %+v; want %+v agent %+v", got, got.Agent, want, want.Agent)
			}
			if f.lastHello(t).Origin.Via != proto.ViaHook {
				t.Fatal("missing hook origin")
			}
		})
	}
	files, err := os.ReadDir("testdata/codex")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		// screens/ holds the TUI's screens, which the status line tests read.
		if !file.IsDir() && !used[file.Name()] {
			t.Errorf("unused sample %s", file.Name())
		}
	}
}

func TestHookCodexStdinParsing(t *testing.T) {
	setupTestHome(t)
	for _, event := range codexHookEvents {
		for _, subagent := range []string{"", "child"} {
			input, _ := json.Marshal(map[string]any{"tool_name": "request_user_input", "hook_event_name": event.Name, "session_id": "parent", "agent_id": subagent, "cwd": "/project", "transcript_path": "/transcript", "message": "private-sentinel", "tool_input": map[string]string{"command": "private-sentinel"}})
			p, err := parseAgentHook(codexAgent{}, hookStdin, input)
			if err != nil {
				t.Fatal(err)
			}
			if event.Name == "SubagentStart" || event.Name == "SubagentStop" || subagent != "" && event.Name != "PermissionRequest" && event.Name != "PreToolUse" {
				if p != nil {
					t.Fatal("subagent sent status", event.Name)
				}
				continue
			}
			if p == nil || p.State != event.State || p.TurnEnd != event.TurnEnd || p.Message != "" || p.Agent.SessionID != "parent" {
				t.Fatal(event.Name, p)
			}
			wantPath := "/transcript"
			if subagent != "" {
				wantPath = ""
			}
			if p.Agent.TranscriptPath != wantPath {
				t.Fatalf("%s (%q) transcript = %q, want %q", event.Name, subagent, p.Agent.TranscriptPath, wantPath)
			}
		}
	}
	// A matcher someone widened by hand fires for every tool: none of those is a dialog.
	other := []byte(`{"hook_event_name":"PreToolUse","session_id":"parent","tool_name":"Bash"}`)
	if p, err := parseAgentHook(codexAgent{}, hookStdin, other); err != nil || p != nil {
		t.Fatal("another tool sent status", p, err)
	}
	if r, err := (codexAgent{}).ParseTurn(hookStdin, other); err != nil || r != nil {
		t.Fatal("another tool made a turn report", r, err)
	}
	for _, input := range []string{`{`, `[]`, `{"hook_event_name":"Stop"} trailing`} {
		if _, err := (codexAgent{}).ParseHook(hookStdin, []byte(input)); err == nil {
			t.Fatal("invalid JSON accepted")
		}
	}
	if p, err := (codexAgent{}).ParseHook(hookStdin, []byte(`{"hook_event_name":"FutureEvent"}`)); p != nil || err != nil {
		t.Fatal(p, err)
	}
	f := newHookTerminal(t, fakeOpts{})
	env := hookEnv(f)
	env.Stdin = strings.NewReader(`{"hook_event_name":"private-sentinel"`)
	runHook(t, env, "codex")
	if got := readHookLog(t, f); got != "2026-10-31T12:00:00Z hook codex: invalid input (json)\n" {
		t.Fatal("unexpected hook log")
	}
}

// A real process must exit even while its inherited stdin pipe stays open.
func TestHookCodexProcess(t *testing.T) {
	const child = "PHROURA_CODEX_STDIN_TEST"
	if os.Getenv(child) == "1" {
		os.Exit(Run(Env{Stdin: os.Stdin, Getenv: os.Getenv, Getuid: os.Getuid}, []string{"hook", "codex"}, os.Stdout, os.Stderr))
	}
	home := setupTestHome(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHookCodexProcess$")
	cmd.Env = []string{child + "=1", "HOME=" + home, "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = reader
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	err = cmd.Run()
	if err != nil || time.Since(start) >= time.Second || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("hook process: error=%v stdout=%d stderr=%d elapsed=%v", err, stdout.Len(), stderr.Len(), time.Since(start))
	}
}
