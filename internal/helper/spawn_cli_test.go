package helper

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSpawnCLIPendingAndJoinStdout(t *testing.T) {
	for _, scenario := range []string{"pending", "pending-json", "joined", "joined-json", "busy-again"} {
		t.Run(scenario, func(t *testing.T) {
			terminal := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				if req.Method == proto.MethodRequestWait {
					return map[string]bool{"done": true}, nil
				}
				if scenario == "busy-again" {
					return nil, proto.Errorf(proto.CodeBusy, "card busy").With("requestId", "rq_busy")
				}
				if strings.HasPrefix(scenario, "pending") {
					return proto.PendingResult{Pending: true, RequestID: "rq_spawn"}, nil
				}
				return proto.AgentSpawnResult{Children: []proto.SpawnedChild{{ID: testSpawnID, Session: "ph-child", Name: "auth", Mode: "exec"}}}, nil
			}})
			e := terminal.env()
			old := e.Getenv
			e.Getenv = func(k string) string {
				if k == "HOME" {
					return terminal.home
				}
				return old(k)
			}
			e.Getwd = func() (string, error) { return "/tmp", nil }
			if strings.HasPrefix(scenario, "joined") {
				base, err := spawnBase(e, true)
				if err != nil {
					t.Fatal(err)
				}
				if err := base.Mkdir(testSpawnID, 0700); err != nil {
					t.Fatal(err)
				}
				base.Close()
				d, err := spawnDirectory(e, testSpawnID)
				if err != nil {
					t.Fatal(err)
				}
				spawnWriteJSON(d, proto.SpawnMetaFile, proto.SpawnMeta{ID: testSpawnID, Mode: "exec", Kind: proto.AgentCodex})
				spawnAtomic(d, proto.SpawnResultFile, []byte("final reply\n"))
				spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0})
				d.Close()
			}
			args := []string{"spawn", "codex", "--preset", "exec", "--prompt", "task", "--join", "--timeout", "0"}
			if strings.HasSuffix(scenario, "json") {
				args = append(args, "--json")
			}
			code, out, stderr := runCLI(t, e, args...)
			switch scenario {
			case "pending":
				if code != 5 || out != "" || !strings.HasPrefix(stderr, "pending rq_spawn") {
					t.Fatal(code, out, stderr)
				}
			case "pending-json":
				if code != 5 || !strings.Contains(out, `"pending":true`) {
					t.Fatal(code, out, stderr)
				}
			case "joined":
				if code != 0 || out != "final reply\n" || !strings.HasPrefix(stderr, "phroura: spawned "+testSpawnID+" (session ph-child); if this command is killed, run: phroura join "+testSpawnID) {
					t.Fatal(code, out, stderr)
				}
			case "joined-json":
				var r proto.SpawnJoinResult
				if code != 0 || json.Unmarshal([]byte(out), &r) != nil || r.Reply != "final reply\n" {
					t.Fatal(code, out, stderr)
				}
			case "busy-again":
				if code != 1 || out != "" || !strings.Contains(stderr, "use --batch or retry; do not fall back to running the agent directly") {
					t.Fatal(code, out, stderr)
				}
			}
		})
	}
}
func TestSpawnBatchAndWaitResult(t *testing.T) {
	e, d, _, _ := spawnFixture(t)
	home, _ := e.homeDir()
	promptFile := path.Join(home, "prompt.md")
	os.WriteFile(promptFile, []byte("from file"), 0600)
	d.Close()
	result := proto.AgentSpawnResult{Children: []proto.SpawnedChild{{ID: testSpawnID, Name: "first", Session: "ph-first", Mode: "exec"}, {Name: "second", Error: &proto.SpawnChildError{Reason: "unsupported", Message: "unavailable"}}}}
	terminal := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		switch req.Method {
		case proto.MethodAgentSpawn:
			var p proto.AgentSpawnParams
			if err := req.Decode(&p); err != nil || len(p.Children) != 2 || p.Children[0].Prompt != "from file" || p.Children[0].CWD != home+"/work" {
				t.Errorf("batch %+v %v", p, err)
			}
		case proto.MethodRequestWait:
		default:
			t.Errorf("unexpected %s", req.Method)
		}
		return result, nil
	}})
	env := terminal.env()
	env.Getwd = func() (string, error) { return home, nil }
	env.Stdin = strings.NewReader(`[{"kind":"codex","preset":"exec","cwd":"work","promptFile":"prompt.md"},{"kind":"claude","cwd":".","prompt":"inline"}]`)
	code, out, stderr := runCLI(t, env, "spawn", "--batch", "-")
	want := testSpawnID + " first ph-first exec\nfailed second unsupported\n"
	if code != 1 || out != want || stderr != "" {
		t.Fatal(code, out, stderr)
	}
	code, out, stderr = runCLI(t, env, "wait", "rq_spawn")
	if code != 1 || out != want || stderr != "" {
		t.Fatal(code, out, stderr)
	}
	code, out, stderr = runCLI(t, env, "wait", "rq_spawn", "--json")
	if code != 1 || !strings.Contains(out, `"children"`) || stderr != "" {
		t.Fatal(code, out, stderr)
	}
}
func TestPresetsCLI(t *testing.T) {
	env := func(presets []proto.AgentPreset) Env {
		return newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			if req.Method != proto.MethodAgentPresets {
				t.Errorf("method %s", req.Method)
			}
			return proto.AgentPresetsResult{Presets: presets}, nil
		}}).env()
	}
	// Each level that occurs is explained once, after the presets (§7.7).
	const auto = "auto: starts at once, without a card: do not ask the user to approve it. A card still comes up for a cwd outside this session's repository that the user has not allowed, or a send to a session the user just typed in; the command then says it is waiting for the user.\n"
	const confirm = "confirm: the user approves a card in the terminal before it starts; the command waits for that.\n"
	one := []proto.AgentPreset{{Kind: "codex", Name: "exec", Mode: "exec", Level: "confirm", Description: "a task"}}
	for _, tt := range []struct {
		presets []proto.AgentPreset
		want    string
	}{
		{[]proto.AgentPreset{}, ""},
		{one, "codex exec exec confirm a task\n" + confirm},
		{[]proto.AgentPreset{{Kind: "codex", Name: "audit", Mode: "tui", Level: "auto", Description: "review"}, {Kind: "codex", Name: "impl", Mode: "tui", Level: "auto", Description: "build"}}, "codex audit tui auto review\ncodex impl tui auto build\n" + auto},
		{[]proto.AgentPreset{{Kind: "codex", Name: "exec", Mode: "exec", Level: "confirm"}, {Kind: "claude", Name: "tags", Mode: "tui", Level: "auto"}}, "codex exec exec confirm \nclaude tags tui auto \n" + auto + confirm},
	} {
		code, out, stderr := runCLI(t, env(tt.presets), "presets")
		if code != 0 || out != tt.want || stderr != "" {
			t.Fatal(code, out, stderr)
		}
	}
	code, out, stderr := runCLI(t, env(one), "presets", "--json")
	if code != 0 || !strings.Contains(out, `"presets"`) || strings.Contains(out, `"command"`) || stderr != "" {
		t.Fatal(code, out, stderr)
	}
}

func TestCloseBlockedTmuxUsesExitThree(t *testing.T) {
	e, _, _, _ := spawnFixture(t)
	tool := path.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho 'error connecting to private (Operation not permitted)' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	e.LookPath = func(string) (string, error) { return tool, nil }
	code, out, stderr := runCLI(t, e, "close", testSpawnID)
	if code != 3 || out != "" || !strings.Contains(stderr, "outside the sandbox") {
		t.Fatal(code, out, stderr)
	}
}

// The layout is the user's (ADR-0017): an agent has no flag for it any more.
func TestSpawnHasNoSplit(t *testing.T) {
	code, out, stderr := runCLI(t, testEnv(nil), "spawn", "codex", "--split", "right", "--prompt", "task")
	if code != 2 || out != "" || !strings.Contains(stderr, "invalid spawn arguments") || strings.Contains(stderr, "--split") {
		t.Fatalf("code %d, out %q, stderr %q", code, out, stderr)
	}
}

func TestSpawnHelpExplainsOff(t *testing.T) {
	code, out, stderr := runCLI(t, testEnv(nil), "spawn", "--help")
	if code != 0 || stderr != "" || !strings.Contains(out, "sub-agents are turned off") || !strings.Contains(out, "Tell the user once; do not retry") {
		t.Fatal(code, out, stderr)
	}
}
