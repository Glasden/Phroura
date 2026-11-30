package helper

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"phroura/internal/proto"
)

func TestNestedAgent(t *testing.T) {
	nodeClaude := []string{"node", "/usr/lib/node_modules/@anthropic-ai/claude-code/cli.js"}
	tests := []struct {
		name  string
		procs []fakeProc
		want  bool
	}{
		{
			name: "agy run by pi's shell tool",
			procs: []fakeProc{
				{pid: 4242, ppid: 4200, comm: "sh"},
				{pid: 4200, ppid: 4100, comm: "agy"},
				{pid: 4100, ppid: 4000, comm: "bash", cmdline: []string{"/bin/bash", "-c", "agy -p hi"}},
				{pid: 4000, ppid: 3500, comm: "pi"},
				{pid: 3500, ppid: 3000, comm: "bash"},
				{pid: 3000, ppid: 1, comm: "tmux: server"},
			},
			want: true,
		},
		{
			name: "codex run by claude through node",
			procs: []fakeProc{
				{pid: 4242, ppid: 4200, comm: "codex"},
				{pid: 4200, ppid: 4100, comm: "bash"},
				{pid: 4100, ppid: 1, comm: "node", cmdline: nodeClaude},
			},
			want: true,
		},
		{
			name: "the pane's own agent",
			procs: []fakeProc{
				{pid: 4242, ppid: 4000, comm: "sh"},
				{pid: 4000, ppid: 3500, comm: "claude"},
				{pid: 3500, ppid: 3000, comm: "bash"},
				{pid: 3000, ppid: 1, comm: "tmux: server"},
			},
		},
		{
			// agy runs commands in agy processes; its presence lock tells them apart.
			name: "the same kind",
			procs: []fakeProc{
				{pid: 4242, ppid: 4200, comm: "sh"},
				{pid: 4200, ppid: 4000, comm: "agy"},
				{pid: 4000, ppid: 3500, comm: "agy"},
				{pid: 3500, ppid: 1, comm: "bash"},
			},
		},
		{
			name: "stops at the tmux server",
			procs: []fakeProc{
				{pid: 4242, ppid: 4200, comm: "agy"},
				{pid: 4200, ppid: 3000, comm: "bash"},
				{pid: 3000, ppid: 2000, comm: "tmux: server"},
				{pid: 2000, ppid: 1, comm: "pi"},
			},
		},
		{
			name: "outer agent beyond the depth limit",
			procs: append(append([]fakeProc{{pid: 4242, ppid: 5000, comm: "agy"}}, chain(5000, 31, "bash", 6000)...),
				fakeProc{pid: 6000, ppid: 1, comm: "pi"}),
		},
		{
			name:  "no agent",
			procs: []fakeProc{{pid: 4242, ppid: 4000, comm: "sh"}, {pid: 4000, ppid: 1, comm: "bash"}},
		},
		{
			name:  "unreadable parent",
			procs: []fakeProc{{pid: 4242, ppid: 4000, comm: "agy"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := nestedAgent(writeProcTree(t, tt.procs...), 4242); got != tt.want {
				t.Fatalf("nestedAgent = %v, want %v", got, tt.want)
			}
		})
	}
	if nestedAgent("", 4242) {
		t.Fatal("no /proc reads as nested")
	}
}

// A Claude that pi ran as a command must not report for pi's session (§7.5); the
// same Claude in the pane does.
func TestHookNestedAgentSendsNothing(t *testing.T) {
	for _, nested := range []bool{true, false} {
		t.Run(map[bool]string{true: "nested", false: "pane"}[nested], func(t *testing.T) {
			outer := fakeProc{pid: 4000, ppid: 3500, comm: "bash"}
			if nested {
				outer.comm = "pi"
			}
			root := writeProcTree(t,
				fakeProc{pid: 4242, ppid: 4200, comm: "sh"},
				fakeProc{pid: 4200, ppid: 4100, comm: "claude"},
				fakeProc{pid: 4100, ppid: 4000, comm: "bash"},
				outer,
				fakeProc{pid: 3500, ppid: 1, comm: "bash"},
			)
			f := newHookTerminal(t, fakeOpts{})
			env := hookEnv(f)
			env.ProcRoot, env.Getppid = root, func() int { return 4242 }
			env.Stdin = strings.NewReader(`{"hook_event_name":"Stop","session_id":"s","transcript_path":"/home/u/t.jsonl","cwd":"/w"}`)
			ctx, cancel := context.WithTimeout(context.Background(), hookBudget)
			defer cancel()
			(&cli{env: env}).reportHook(ctx, claudeAgent{}, nil)
			if nested {
				if f.cliConns(t) != 0 {
					t.Fatal("a nested agent's hook opened a terminal connection")
				}
				return
			}
			var p proto.SessionStatusParams
			if hookCallCount(f) != 1 || json.Unmarshal(f.lastCall(t).params, &p) != nil || p.State != proto.StateIdle || !p.TurnEnd {
				t.Fatal("the pane agent's hook was not sent")
			}
		})
	}
}

// A walk that stalls on /proc lets the hook report, within its budget.
func TestHookNestedCheckStallStillDelivers(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	env := hookEnv(f)
	env.ProcRoot = writeProcTree(t, fakeProc{pid: 4242, ppid: 4000, comm: "sh"}, fakeProc{pid: 4000, ppid: 1, comm: "claude"})
	release := make(chan struct{})
	defer close(release)
	var calls atomic.Int32
	env.Getppid = func() int {
		if calls.Add(1) == 1 {
			<-release
		}
		return 4242
	}
	env.Stdin = strings.NewReader(`{"hook_event_name":"UserPromptSubmit","session_id":"s","transcript_path":"/home/u/t.jsonl"}`)
	if elapsed := runHook(t, env, proto.AgentClaude); elapsed < nestedHookBudget {
		t.Fatalf("the stalled check returned in %v", elapsed)
	}
	if hookCallCount(f) != 1 {
		t.Fatal("a stalled nested-agent check cost the terminal its report")
	}
}
