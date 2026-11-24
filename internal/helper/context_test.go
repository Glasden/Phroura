package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

const contextInput = `{"agent":{"kind":"claude","sessionId":"context-session"},"context":{"window":1000000,"compactWindow":400000,"autoCompact":true,"threshold":367000}}`

func newContextTerminal(t *testing.T, opts fakeOpts) *fakeTerminal {
	t.Helper()
	if opts.hello == nil {
		opts.hello = func(_ context.Context, _ *proto.Request, _ proto.HelloParams) (any, error) {
			return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodAgentContext}}, nil
		}
	}
	if opts.handle == nil {
		opts.handle = func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) { return struct{}{}, nil }
	}
	return newFakeTerminal(t, opts)
}

func runContext(t *testing.T, env Env, input string, args ...string) time.Duration {
	t.Helper()
	env.Stdin = strings.NewReader(input)
	start := time.Now()
	code, out, stderr := runCLI(t, env, append([]string{"context"}, args...)...)
	if code != 0 || out != "" || stderr != "" {
		t.Fatalf("context code=%d output bytes=%d/%d", code, len(out), len(stderr))
	}
	elapsed := time.Since(start)
	if elapsed >= time.Second {
		t.Fatalf("context exceeded budget: %v", elapsed)
	}
	return elapsed
}

func TestContextReportDeduplicatesAndReconnects(t *testing.T) {
	f := newContextTerminal(t, fakeOpts{})
	cache := path.Join(f.home, ".phroura/run/context/context-session")
	runContext(t, hookEnv(f), contextInput)
	if hello := f.lastHello(t); hello.Origin.Via != proto.ViaHook {
		t.Fatal("context did not use hook origin")
	}
	if hookCallCount(f) != 1 {
		t.Fatal("missing report")
	}
	var p proto.AgentContextParams
	call := f.lastCall(t)
	if call.method != proto.MethodAgentContext || json.Unmarshal(call.params, &p) != nil || p.Validate() != nil {
		t.Fatal("bad report")
	}
	var record contextRecord
	b, err := os.ReadFile(cache)
	if err != nil || json.Unmarshal(b, &record) != nil || record.Conn == "" || record.Context.Threshold == nil || *record.Context.Threshold != 367000 {
		t.Fatal("bad cache", err)
	}
	if bytes.Contains(bytes.ToLower(b), []byte(strings.ToLower(f.token))) {
		t.Fatal("token in cache")
	}
	for name, mode := range map[string]os.FileMode{path.Dir(cache): 0700, cache: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatal("cache permissions", err)
		}
	}
	runContext(t, hookEnv(f), contextInput)
	if statuslineConnections(f) != 1 {
		t.Fatal("duplicate connected")
	}
	runContext(t, hookEnv(f), strings.Replace(contextInput, "367000", "368000", 1))
	if hookCallCount(f) != 2 {
		t.Fatal("changed value suppressed")
	}
	tokenFile := tokenPath(f.sock)
	info, err := os.Stat(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	changed := info.ModTime().Add(time.Second)
	if err := os.Chtimes(tokenFile, changed, changed); err != nil {
		t.Fatal(err)
	}
	runContext(t, hookEnv(f), strings.Replace(contextInput, "367000", "368000", 1))
	if hookCallCount(f) != 3 {
		t.Fatal("reconnect suppressed")
	}
}

func TestContextInvalidAndOffline(t *testing.T) {
	f := newContextTerminal(t, fakeOpts{})
	for _, input := range []string{"", `null`, `[]`, contextInput + ` {}`, contextInput + ` trailing`, strings.Replace(contextInput, `"threshold":367000`, `"threshold":null`, 1), strings.Replace(contextInput, "context-session", "../bad", 1), contextInput + strings.Repeat(" ", maxContextInput), `{"x":"` + strings.Repeat("a", maxContextInput) + `"}`} {
		runContext(t, hookEnv(f), input)
	}
	runContext(t, hookEnv(f), contextInput, "--bad")
	if statuslineConnections(f) != 0 {
		t.Fatal("invalid input connected")
	}
	offline := newContextTerminal(t, fakeOpts{noToken: true})
	runContext(t, hookEnv(offline), contextInput)
	if statuslineConnections(offline) != 0 {
		t.Fatal("offline connected")
	}
	if _, err := os.Stat(path.Join(offline.home, ".phroura/run/context")); !os.IsNotExist(err) {
		t.Fatal("offline cache created")
	}
}

func TestContextTokenAndUnsafeCache(t *testing.T) {
	f := newContextTerminal(t, fakeOpts{})
	input := strings.Replace(contextInput, "context-session", "id-"+strings.ToUpper(f.token), 1)
	runContext(t, hookEnv(f), input)
	runContext(t, hookEnv(f), input)
	if hookCallCount(f) != 2 {
		t.Fatal("token identity suppressed")
	}
	if _, err := os.Stat(path.Join(f.home, ".phroura/run/context")); !os.IsNotExist(err) {
		t.Fatal("token identity cached")
	}
	cache := path.Join(f.home, ".phroura/run/context")
	outside := t.TempDir()
	if err := os.Symlink(outside, cache); err != nil {
		t.Fatal(err)
	}
	runContext(t, hookEnv(f), contextInput)
	runContext(t, hookEnv(f), contextInput)
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 || hookCallCount(f) != 4 {
		t.Fatal("unsafe cache used", err)
	}
}

func TestContextInputTimeoutAndPanic(t *testing.T) {
	f := newContextTerminal(t, fakeOpts{})
	e := hookEnv(f)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	e.Stdin = reader
	start := time.Now()
	var out, stderr bytes.Buffer
	if code := Run(e, []string{"context"}, &out, &stderr); code != 0 || out.Len() != 0 || stderr.Len() != 0 || time.Since(start) > time.Second {
		t.Fatal("blocked stdin did not return quietly")
	}
	e.Stdin = contextPanicReader{}
	if code := Run(e, []string{"context"}, &out, &stderr); code != 0 || out.Len() != 0 || stderr.Len() != 0 {
		t.Fatal("panic escaped")
	}
}

type contextPanicReader struct{}

func (contextPanicReader) Read([]byte) (int, error) { panic("input panic") }

func TestContextFailureNotCached(t *testing.T) {
	for _, opts := range []fakeOpts{
		{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
			return nil, proto.Errorf(proto.CodeInternalError, "failure")
		}},
		{hello: func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
			return proto.HelloResult{Protocol: proto.Version}, nil
		}},
		{handle: func(ctx context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}},
	} {
		f := newContextTerminal(t, opts)
		runContext(t, hookEnv(f), contextInput)
		if _, err := os.Stat(path.Join(f.home, ".phroura/run/context/context-session")); !os.IsNotExist(err) {
			t.Fatal("failed report cached")
		}
	}
}

func TestContextExactInputLimit(t *testing.T) {
	f := newContextTerminal(t, fakeOpts{})
	runContext(t, hookEnv(f), contextInput+strings.Repeat(" ", maxContextInput-len(contextInput)))
	if hookCallCount(f) != 1 {
		t.Fatal("exact input limit rejected")
	}
}

func TestContextProcess(t *testing.T) {
	if os.Getenv("PHROURA_CONTEXT_TEST_CHILD") == "1" {
		os.Exit(Run(Env{Stdin: os.Stdin, Getenv: os.Getenv, Getuid: os.Getuid}, []string{"context"}, os.Stdout, os.Stderr))
	}
	for _, input := range []string{contextInput, "broken", contextInput + strings.Repeat(" ", maxContextInput)} {
		home := t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestContextProcess$")
		cmd.Env = []string{"PHROURA_CONTEXT_TEST_CHILD=1", "HOME=" + home, "CLAUDE_CONFIG_DIR=" + path.Join(home, "claude")}
		cmd.Stdin = strings.NewReader(input)
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err := cmd.Run()
		cancel()
		if err != nil || out.Len() != 0 || stderr.Len() != 0 {
			t.Fatalf("context process err=%v stdout bytes=%d stderr bytes=%d", err, out.Len(), stderr.Len())
		}
	}
}

func TestContextPreservesParamsAndRejectsMalformedCache(t *testing.T) {
	f := newContextTerminal(t, fakeOpts{})
	input := strings.Replace(contextInput, `"window":1000000`, `"future":true,"window":1000000`, 1)
	runContext(t, hookEnv(f), input)
	if !bytes.Contains(f.lastCall(t).params, []byte(`"future":true`)) {
		t.Fatal("context params rewritten")
	}
	file := path.Join(f.home, ".phroura/run/context/context-session")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(b, []byte(` {}`)...), 0600); err != nil {
		t.Fatal(err)
	}
	runContext(t, hookEnv(f), input)
	if hookCallCount(f) != 2 {
		t.Fatal("malformed cache suppressed report")
	}
}

// The module reports only at turn boundaries and the terminal keeps the
// report in memory, so after the terminal reconnects the statusline tells it
// again what this agent process last reported (§7.5).
func TestStatuslineRetellsContextAfterReconnect(t *testing.T) {
	requireHookLinux(t)
	procRoot := writeProcTree(t,
		fakeProc{pid: 100, ppid: 1, comm: "claude"},
		fakeProc{pid: 101, ppid: 100, comm: "sh"},
		fakeProc{pid: 200, ppid: 1, comm: "claude"},
	)
	var modelOnly atomic.Bool
	f := newContextTerminal(t, fakeOpts{procRoot: procRoot, hello: func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
		if modelOnly.Load() {
			return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodAgentModel}}, nil
		}
		return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodAgentModel, proto.MethodAgentContext}}, nil
	}})
	from := func(parent int) Env {
		e := hookEnv(f)
		e.Getppid = func() int { return parent }
		return e
	}
	ctxInput := strings.Replace(contextInput, "context-session", "statusline-session", 1)
	slInput := func(window int) []byte {
		return []byte(fmt.Sprintf(`{"session_id":"statusline-session","transcript_path":"/home/u/session.jsonl","model":{"id":"claude-opus-5-5","display_name":"Opus 5.5"},"context_window":{"context_window_size":%d}}`, window))
	}
	reconnect := func() {
		t.Helper()
		info, err := os.Stat(tokenPath(f.sock))
		if err != nil {
			t.Fatal(err)
		}
		changed := info.ModTime().Add(time.Second)
		if err := os.Chtimes(tokenPath(f.sock), changed, changed); err != nil {
			t.Fatal(err)
		}
	}
	methods := func() []string {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out []string
		for _, c := range f.calls {
			out = append(out, c.method)
		}
		return out
	}

	runContext(t, from(100), ctxInput)
	runStatusline(t, from(101), slInput(1000000))
	runStatusline(t, from(101), slInput(1000000))
	if got := methods(); !reflect.DeepEqual(got, []string{proto.MethodAgentContext, proto.MethodAgentModel}) || statuslineConnections(f) != 2 {
		t.Fatalf("context told again on the same connection: %v", got)
	}

	reconnect()
	runStatusline(t, from(101), slInput(1000000))
	if got := methods(); len(got) != 4 || got[2] != proto.MethodAgentModel || got[3] != proto.MethodAgentContext || statuslineConnections(f) != 3 {
		t.Fatalf("context not told after reconnect: %v", got)
	}
	var p proto.AgentContextParams
	if json.Unmarshal(f.lastCall(t).params, &p) != nil || p.Validate() != nil || p.Agent.SessionID != "statusline-session" || p.Context.Threshold == nil || *p.Context.Threshold != 367000 || p.Context.CompactWindow != 400000 {
		t.Fatal("retold context differs from the last report")
	}
	if hello := f.lastHello(t); hello.Origin.Agent == nil || hello.Origin.Agent.PID != 100 {
		t.Fatal("retold context did not come from the agent process")
	}
	// Both caches now name this connection: neither the statusline nor the
	// module's next identical report connects.
	runStatusline(t, from(101), slInput(1000000))
	runContext(t, from(100), ctxInput)
	if statuslineConnections(f) != 3 {
		t.Fatal("retold context was not cached for this connection")
	}

	// Another process resuming the conversation reports through its own
	// module; another window means the cached settings are stale.
	reconnect()
	runStatusline(t, from(200), slInput(1000000))
	runStatusline(t, from(101), slInput(200000))
	if got := methods(); len(got) != 6 || got[4] != proto.MethodAgentModel || got[5] != proto.MethodAgentModel {
		t.Fatalf("context told for another process or window: %v", got)
	}
	// A terminal without agent.context still gets the model.
	reconnect()
	modelOnly.Store(true)
	runStatusline(t, from(101), slInput(1000000))
	if got := methods(); len(got) != 7 || got[6] != proto.MethodAgentModel {
		t.Fatalf("model not reported without agent.context: %v", got)
	}
}

// Without Phroura's plugin there is no context cache, and the statusline does
// not create one.
func TestStatuslineCreatesNoContextCache(t *testing.T) {
	f := newStatuslineTerminal(t, fakeOpts{})
	runStatusline(t, hookEnv(f), []byte(statuslineInput))
	if hookCallCount(f) != 1 {
		t.Fatal("missing model report")
	}
	if _, err := os.Stat(path.Join(f.home, ".phroura/run/context")); !os.IsNotExist(err) {
		t.Fatal("statusline created the context cache", err)
	}
}
