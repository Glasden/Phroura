package helper

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestPaneCoordinatorFlagOnlyOnMatchedChain(t *testing.T) {
	const flag = "--append-system-prompt"
	tree := scanProcesses(t.Context(), writeProcTree(t,
		fakeProc{pid: 10, ppid: 1, comm: "wrapper", cmdline: []string{"outside", flag}},
		fakeProc{pid: 100, ppid: 10, comm: "sh", cmdline: []string{"sh", "-c", "claude " + flag}},
		fakeProc{pid: 200, ppid: 100, comm: "wrapper", cmdline: []string{"wrapper", flag}},
		fakeProc{pid: 300, ppid: 200, comm: "claude"},
		fakeProc{pid: 400, ppid: 100, comm: "claude", cmdline: []string{"claude", flag + "=value"}},
		fakeProc{pid: 500, ppid: 100, comm: "claude", cmdline: []string{strings.Repeat("x", maxCmdlineSize-len(flag)-1), flag + "-different"}},
	))
	for _, tc := range []struct {
		pane, agent int
		want        bool
	}{
		{100, 300, true}, {200, 300, true}, {100, 400, false}, {100, 500, false}, {200, 400, false},
	} {
		if got := tree.paneHasArg(tc.pane, tc.agent, flag); got != tc.want {
			t.Errorf("pane %d agent %d has flag = %t, want %t", tc.pane, tc.agent, got, tc.want)
		}
	}
}

func TestPaneAgentBreadthFirst(t *testing.T) {
	tests := []struct {
		name  string
		procs []fakeProc
		want  *proto.PaneAgent
	}{
		{"pane itself", []fakeProc{{pid: 100, ppid: 1, comm: "codex-linux"}, {pid: 101, ppid: 100, comm: "claude"}}, &proto.PaneAgent{Kind: proto.AgentCodex, PID: 100}},
		{"depth before pid", []fakeProc{{pid: 100, ppid: 1, comm: "sh"}, {pid: 200, ppid: 100, comm: "bash"}, {pid: 300, ppid: 100, comm: "gemini"}, {pid: 10, ppid: 200, comm: "claude"}}, &proto.PaneAgent{Kind: proto.AgentGemini, PID: 300}},
		{"lowest pid across parents", []fakeProc{{pid: 100, ppid: 1, comm: "sh"}, {pid: 200, ppid: 100, comm: "bash"}, {pid: 300, ppid: 100, comm: "sh"}, {pid: 400, ppid: 200, comm: "claude"}, {pid: 10, ppid: 300, comm: "codex"}}, &proto.PaneAgent{Kind: proto.AgentCodex, PID: 10}},
		{"cmdline adapter", []fakeProc{{pid: 100, ppid: 1, comm: "sh"}, {pid: 200, ppid: 100, comm: "node", cmdline: []string{"node", "/modules/@anthropic-ai/claude-code/cli.js"}}}, &proto.PaneAgent{Kind: proto.AgentClaude, PID: 200}},
		{"no match", []fakeProc{{pid: 100, ppid: 1, comm: "sh"}}, nil},
		{"cycle", []fakeProc{{pid: 100, ppid: 200, comm: "sh"}, {pid: 200, ppid: 100, comm: "sh"}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := scanProcesses(t.Context(), writeProcTree(t, tt.procs...))
			if got := tree.agent(100); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
	for _, depth := range []int{31, 32} {
		var procs []fakeProc
		for i := 0; i <= depth; i++ {
			comm := "sh"
			if i == depth {
				comm = "claude"
			}
			procs = append(procs, fakeProc{pid: 100 + i, ppid: 99 + i, comm: comm})
		}
		got := scanProcesses(t.Context(), writeProcTree(t, procs...)).agent(100)
		if (got != nil) != (depth == 31) {
			t.Fatalf("depth %d: got %+v", depth, got)
		}
	}
	if got := scanProcesses(t.Context(), "").agent(100); got != nil {
		t.Fatalf("empty ProcRoot = %+v", got)
	}
	if got := scanProcesses(t.Context(), t.TempDir()).agent(100); got != nil {
		t.Fatalf("missing pane = %+v", got)
	}
}

type cancelProcessScanContext struct {
	context.Context
	cancel context.CancelFunc
	calls  int
}

func (c *cancelProcessScanContext) Err() error {
	c.calls++
	if c.calls == 3 {
		c.cancel() // initial check, first batch, then cancellation
	}
	return c.Context.Err()
}

func TestProcsCancelDuringScanReturnsPartialTree(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	checks := &cancelProcessScanContext{Context: ctx, cancel: cancel}
	var procs []fakeProc
	for i := range 100 {
		procs = append(procs, fakeProc{pid: i + 100, ppid: 1, comm: "agy"})
	}
	root := writeProcTree(t, procs...)
	if got := scanProcesses(checks, root); len(got.processes) != 64 || ctx.Err() == nil {
		t.Fatalf("partial process scan returned %d PIDs, cancellation=%v", len(got.processes), ctx.Err())
	}
	if got := scanProcesses(ctx, root); len(got.processes) != 0 {
		t.Fatal("already cancelled scan still read PIDs")
	}
}
