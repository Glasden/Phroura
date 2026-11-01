package helper

import (
	"reflect"
	"testing"

	"glaterm/internal/proto"
)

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
			tree := scanProcesses(writeProcTree(t, tt.procs...))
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
		got := scanProcesses(writeProcTree(t, procs...)).agent(100)
		if (got != nil) != (depth == 31) {
			t.Fatalf("depth %d: got %+v", depth, got)
		}
	}
	if got := scanProcesses("").agent(100); got != nil {
		t.Fatalf("empty ProcRoot = %+v", got)
	}
	if got := scanProcesses(t.TempDir()).agent(100); got != nil {
		t.Fatalf("missing pane = %+v", got)
	}
}
