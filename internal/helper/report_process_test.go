package helper

import (
	"bytes"
	"testing"

	"phroura/internal/proto"
)

// The terminal keeps the last reports by tmux session and drops them when
// that session goes or its agent ends, so a conversation resumed in another
// agent process is told again even though the conversation, the connection
// and the value are all unchanged (§7.5).
func TestReportsRepeatForAnotherAgentProcess(t *testing.T) {
	requireHookLinux(t)
	for _, tc := range []struct {
		name, comm  string
		terminal    func(*testing.T, fakeOpts) *fakeTerminal
		args        []string
		input       []byte
		passthrough bool
	}{
		{"context", "claude", newContextTerminal, []string{"context"}, []byte(contextInput), false},
		{"statusline", "claude", newStatuslineTerminal, []string{"statusline"}, []byte(statuslineInput), true},
		{"agy", "agy", newHookTerminal, []string{"statusline", proto.AgentAgy}, agyStatuslineInput(t), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			procRoot := writeProcTree(t,
				fakeProc{pid: 100, ppid: 1, comm: tc.comm},
				fakeProc{pid: 101, ppid: 100, comm: "sh"},
				fakeProc{pid: 200, ppid: 1, comm: tc.comm},
			)
			f := tc.terminal(t, fakeOpts{procRoot: procRoot})
			run := func(parent int) {
				t.Helper()
				env := hookEnv(f)
				env.Getppid = func() int { return parent }
				env.Stdin = bytes.NewReader(tc.input)
				code, out, errOut := runCLI(t, env, tc.args...)
				want := ""
				if tc.passthrough {
					want = string(tc.input)
				}
				if code != 0 || out != want || errOut != "" {
					t.Fatalf("code=%d, expected output=%v, stderr bytes=%d", code, out == want, len(errOut))
				}
			}
			run(101)
			// The same agent, through a shell or directly, is the same reporter.
			run(100)
			if statuslineConnections(f) != 1 || hookCallCount(f) != 1 {
				t.Fatalf("the same process reported twice: %d connections, %d calls", statuslineConnections(f), hookCallCount(f))
			}
			if hello := f.lastHello(t); hello.Origin.Agent == nil || hello.Origin.Agent.PID != 100 {
				t.Fatal("report did not come from the agent process")
			}
			run(200)
			if statuslineConnections(f) != 2 || hookCallCount(f) != 2 {
				t.Fatal("a conversation resumed in another process was not told again")
			}
			run(200)
			if statuslineConnections(f) != 2 {
				t.Fatal("the new process reported twice")
			}
		})
	}
}
