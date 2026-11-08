package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// PermissionRequest stdout can decide approval. The real process must stay
// silent even with tool input and permission suggestions in its stdin.
func TestHookProcessClaudePermissionRequest(t *testing.T) {
	const child = "PHROURA_CLAUDE_PERMISSION_TEST"
	if os.Getenv(child) == "1" {
		os.Exit(Run(Env{Stdin: os.Stdin, Getenv: os.Getenv, Getuid: os.Getuid}, []string{"hook", "claude"}, os.Stdout, os.Stderr))
	}
	for _, scenario := range []string{"reported", "open stdin", "malformed", "terminal unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			terminal := newHookTerminal(t, fakeOpts{})
			home := terminal.home
			if scenario == "terminal unavailable" {
				home = t.TempDir()
			}
			input := `{"hook_event_name":"PermissionRequest","session_id":"permission-test","tool_name":"Bash","tool_input":{"command":"echo synthetic-permission"},"permission_suggestions":[{"type":"addRules","behavior":"allow"}],"message":"must not send"}`
			if scenario == "malformed" {
				input = `{"hook_event_name":"PermissionRequest",`
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHookProcessClaudePermissionRequest$")
			cmd.Env = []string{child + "=1", "HOME=" + home, "GORACE=atexit_sleep_ms=0"}
			cmd.Stdin = strings.NewReader(input)
			if scenario == "open stdin" {
				reader, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				defer writer.Close()
				if _, err := writer.Write([]byte(input)); err != nil {
					t.Fatal(err)
				}
				cmd.Stdin = reader
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			start := time.Now()
			err := cmd.Run()
			if err != nil || time.Since(start) >= time.Second || stdout.Len() != 0 || stderr.Len() != 0 {
				t.Fatalf("hook process: error=%v stdout=%d stderr=%d elapsed=%v", err, stdout.Len(), stderr.Len(), time.Since(start))
			}
			if scenario == "reported" {
				var status proto.SessionStatusParams
				if hookCallCount(terminal) != 1 || json.Unmarshal(terminal.lastCall(t).params, &status) != nil || status.State != proto.StateWaiting || status.Message != "" {
					t.Fatal("permission hook did not report waiting without a message")
				}
			} else if hookCallCount(terminal) != 0 {
				t.Fatal("invalid or disconnected hook sent status")
			}
		})
	}
}
