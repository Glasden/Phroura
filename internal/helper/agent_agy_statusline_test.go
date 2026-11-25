package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const agyStatuslineID = "aaaaaaa0-0000-4000-8000-000000000000"

func agyStatuslineInput(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/agy/statusline.json")
	if err != nil {
		t.Fatal(err)
	}
	return bytes.ReplaceAll(b, []byte("<conv>"), []byte(agyStatuslineID))
}

func TestAgyStatuslineMapping(t *testing.T) {
	for _, tc := range []struct{ state, pending, want string }{
		{"idle", "false", proto.StateIdle}, {"idle", "true", proto.StateIdle},
		{"working", "false", proto.StateRunning}, {"working", "true", ""},
		{"tool_use", "false", proto.StateRunning}, {"tool_use", "true", proto.StateWaiting},
		{"unknown", "false", ""}, {"idle", "42", ""},
	} {
		input := []byte(`{"conversation_id":"` + agyStatuslineID + `","agent_state":"` + tc.state + `","tool_confirmation_pending":` + tc.pending + `}`)
		got, ok := parseAgyStatusline(input)
		if !ok || got.State != tc.want || got.ID != agyStatuslineID {
			t.Fatalf("mapping %s/%s: %+v", tc.state, tc.pending, got)
		}
	}
	for _, id := range []string{"", "../escape", "bad", strings.ToUpper(agyStatuslineID)} {
		input := []byte(`{"conversation_id":"` + id + `","agent_state":"idle"}`)
		if _, ok := parseAgyStatusline(input); ok {
			t.Fatal("invalid identity accepted")
		}
	}
}

func TestAgyStatuslineWindowParsing(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"0", 0}, {"-1", 0}, {"1", 1}, {"100000000", 100000000}, {"100000001", 0},
		{"1.0", 0}, {"1e6", 0}, {`"10"`, 0}, {"null", 0}, {"18446744073709551616", 0},
	} {
		input := []byte(`{"conversation_id":"` + agyStatuslineID + `","agent_state":42,"context_window":{"context_window_size":` + tc.raw + `}}`)
		got, ok := parseAgyStatusline(input)
		if !ok || got.State != "" || got.Window != tc.want {
			t.Errorf("window %s: %+v", tc.raw, got)
		}
	}
}

func TestAgyStatuslineBar(t *testing.T) {
	input := agyStatuslineInput(t)
	for _, tc := range []struct {
		input []byte
		want  string
	}{
		{input, "Gemini 4 Argon · medium\n"},
		{bytes.Replace(input, []byte(`"agent_state"`), []byte(`"cycle_mode":"Planning", "agent_state"`), 1), "Planning · Gemini 4 Argon · medium\n"},
		{[]byte(`{"model":{"display_name":"Model (Special) (High)","effort":"high"}}`), "Model (Special) · high\n"},
		{[]byte(`{"model":{"display_name":"Model (Special)","effort":"high"}}`), "Model (Special) · high\n"},
		{[]byte(`{"cycle_mode":"auto","model":{"display_name":"GPT-OSS 120B (Medium)"}}`), "auto · GPT-OSS 120B (Medium)\n"},
		{[]byte(`{"model":{"display_name":"Orchestrator"}}`), "Orchestrator · Gemini 4 Neon · xhigh\n"},
		{[]byte(`{"cycle_mode":"a\nb","model":{"display_name":"Model","effort":"high"}}`), "\n"},
		{[]byte(`bad`), "\n"}, {[]byte(`{}`), "\n"},
	} {
		env := Env{Getenv: func(string) string { return "" }, HomeDir: func() (string, error) { return t.TempDir(), nil }, Stdin: bytes.NewReader(tc.input)}
		code, out, errOut := runCLI(t, env, "statusline", proto.AgentAgy, "--bar")
		if code != 0 || out != tc.want || errOut != "" {
			t.Fatalf("bar: code=%d out=%q stderr bytes=%d", code, out, len(errOut))
		}
	}
}

func TestAgyStatuslineBarOrchestratorSettings(t *testing.T) {
	requireHookLinux(t)
	const fallback = "accept-edits · Orchestrator · Gemini 4 Neon · xhigh\n"
	for _, tc := range []struct {
		name, settings string
		link           bool
		want           string
	}{
		{"planner and effort", `{"orchestrator":{"planner":"Gemini 4 Carbon (Medium)","executor":"Ignored Model (Low)"}}`, false,
			"accept-edits · Orchestrator · Gemini 4 Carbon · medium\n"},
		{"planner only", `{"orchestrator":{"planner":"Custom Planner"}}`, false, "accept-edits · Orchestrator · Custom Planner\n"},
		{"newline", `{"orchestrator":{"planner":"New\nLine (High)"}}`, false, "\n"},
		{"invalid planner", `{"orchestrator":{"planner":42}}`, false, fallback},
		{"oversized", strings.Repeat(" ", 256<<10) + `{"orchestrator":{"planner":"Custom Planner"}}`, false, fallback},
		{"symlink", `{"orchestrator":{"planner":"Custom Planner"}}`, true, fallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testMethodEnv(t)
			env.Stdin = strings.NewReader(`{"cycle_mode":"accept-edits","model":{"display_name":"Orchestrator (Neon)"}}`)
			home, _ := env.homeDir()
			settings := path.Join(home, ".gemini/antigravity-cli/settings.json")
			if tc.link {
				writeTestFile(t, settings+".actual", tc.settings)
				if err := os.Symlink(settings+".actual", settings); err != nil {
					t.Fatal(err)
				}
			} else {
				writeTestFile(t, settings, tc.settings)
			}
			code, out, errOut := runCLI(t, env, "statusline", proto.AgentAgy, "--bar")
			if code != 0 || out != tc.want || errOut != "" {
				t.Fatalf("bar: code=%d out=%q stderr bytes=%d", code, out, len(errOut))
			}
		})
	}
}

func runAgyStatusline(t *testing.T, f *fakeTerminal, input []byte) time.Duration {
	t.Helper()
	env := hookEnv(f)
	env.Stdin = bytes.NewReader(input)
	start := time.Now()
	code, out, errOut := runCLI(t, env, "statusline", proto.AgentAgy)
	if code != 0 || !bytes.Equal([]byte(out), input) || errOut != "" {
		t.Fatalf("passthrough: code=%d exact=%v stderr bytes=%d", code, bytes.Equal([]byte(out), input), len(errOut))
	}
	return time.Since(start)
}

func TestAgyStatuslineReportDedupAndSentinel(t *testing.T) {
	requireHookLinux(t)
	f := newHookTerminal(t, fakeOpts{hello: func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
		return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodSessionStatus, proto.MethodAgentModel}}, nil
	}})
	input := agyStatuslineInput(t)
	cache := path.Join(f.home, ".phroura/run/statusline/agy-"+agyStatuslineID)
	wantPath := agyTranscript(path.Join(f.home, ".gemini"), agyStatuslineID)
	var calls, connections int
	check := func(input []byte, state string, window int, cachedState string, cachedWindow int) {
		t.Helper()
		runAgyStatusline(t, f, input)
		f.mu.Lock()
		added := append([]fakeCall(nil), f.calls[calls:]...)
		f.mu.Unlock()
		if state != "" {
			var p proto.SessionStatusParams
			want := proto.StatusAgent{Kind: proto.AgentAgy, SessionID: agyStatuslineID, TranscriptPath: wantPath}
			if len(added) == 0 || added[0].method != proto.MethodSessionStatus || json.Unmarshal(added[0].params, &p) != nil ||
				p.Validate() != nil || p.State != state || p.TurnEnd || p.Agent == nil || *p.Agent != want {
				t.Fatal("incorrect status report")
			}
			added = added[1:]
			calls++
		}
		if window != 0 {
			var p proto.AgentModelParams
			want := proto.ModelAgent{Kind: proto.AgentAgy, SessionID: agyStatuslineID, TranscriptPath: wantPath}
			if len(added) == 0 || added[0].method != proto.MethodAgentModel || json.Unmarshal(added[0].params, &p) != nil ||
				p.Validate() != nil || p.Agent != want || p.Model != (proto.ChatModel{Window: window}) {
				t.Fatal("incorrect window report")
			}
			added = added[1:]
			calls++
		}
		if state != "" || window != 0 {
			connections++
		}
		if len(added) != 0 || statuslineConnections(f) != connections {
			t.Fatal("unexpected report or connection")
		}
		b, err := os.ReadFile(cache)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if json.Unmarshal(b, &fields) != nil || len(fields) != 4 || fields["state"] != cachedState ||
			fields["window"] != float64(cachedWindow) || fields["conn"] == "" || fields["pid"] == nil {
			t.Fatal("incorrect deduplication cache")
		}
	}
	check(input, proto.StateWaiting, 1048576, proto.StateWaiting, 1048576)
	check(input, "", 0, proto.StateWaiting, 1048576)
	input = bytes.ReplaceAll(input, []byte("user@example.com"), []byte("agy-sentinel@example.test"))
	check(input, "", 0, proto.StateWaiting, 1048576)
	input = bytes.Replace(input, []byte(`"context_window_size": 1048576`), []byte(`"context_window_size": 1000000`), 1)
	check(input, "", 1000000, proto.StateWaiting, 1000000)
	input = bytes.Replace(input, []byte(`"tool_confirmation_pending": true`), []byte(`"tool_confirmation_pending": false`), 1)
	check(input, proto.StateRunning, 0, proto.StateRunning, 1000000)
	withoutWindow := bytes.Replace(input, []byte(`"context_window_size": 1000000`), []byte(`"context_window_size": null`), 1)
	check(withoutWindow, "", 0, proto.StateRunning, 1000000)
	unknownState := bytes.Replace(input, []byte(`"agent_state": "tool_use"`), []byte(`"agent_state": "future"`), 1)
	unknownState = bytes.Replace(unknownState, []byte(`"context_window_size": 1000000`), []byte(`"context_window_size": 131072`), 1)
	check(unknownState, "", 131072, proto.StateRunning, 131072)
	check(unknownState, "", 0, proto.StateRunning, 131072)

	info, err := os.Stat(cache)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe file mode")
	}
	info, err = os.Stat(path.Dir(cache))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("unsafe directory mode")
	}
	tokenName := tokenPath(f.sock)
	info, err = os.Stat(tokenName)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(tokenName, info.ModTime(), info.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	check(input, proto.StateRunning, 1000000, proto.StateRunning, 1000000)
	// Inspect every file the helper wrote, including any logs, without echoing payloads.
	var scan func(string)
	scan = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := path.Join(dir, entry.Name())
			if entry.IsDir() {
				scan(name)
				continue
			}
			if !entry.Type().IsRegular() {
				continue
			}
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(data, []byte("user@example.com")) || bytes.Contains(data, []byte("agy-sentinel@example.test")) {
				t.Fatal("account sentinel persisted")
			}
		}
	}
	scan(path.Join(f.home, ".phroura"))
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.calls {
		for _, forbidden := range []string{"user@example.com", "agy-sentinel@example.test", "quota", "Gemini", "<ws>"} {
			if bytes.Contains(call.params, []byte(forbidden)) {
				t.Fatal("unrelated input reported")
			}
		}
	}
}

func TestAgyStatuslineProcessChange(t *testing.T) {
	requireHookLinux(t)
	const pid = 48211 // parent PID from testEnv
	root := writeProcTree(t, fakeProc{pid: pid, ppid: 1, comm: "agy"})
	f := newHookTerminal(t, fakeOpts{procRoot: root, hello: func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
		return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodSessionStatus, proto.MethodAgentModel}}, nil
	}})
	input := agyStatuslineInput(t)
	runAgyStatusline(t, f, input)
	runAgyStatusline(t, f, input)
	if hookCallCount(f) != 2 || statuslineConnections(f) != 1 {
		t.Fatal("same reporter was not deduplicated")
	}
	if err := os.Remove(path.Join(root, "48211/stat")); err != nil {
		t.Fatal(err)
	}
	runAgyStatusline(t, f, input)
	if hookCallCount(f) != 4 || statuslineConnections(f) != 2 {
		t.Fatal("changed reporter did not resend both reports")
	}
}

// A terminal that does not take one of the two reports is not asked again at
// every refresh: what it does not take counts as told to that connection.
func TestAgyStatuslineWindowCapabilityAndFailure(t *testing.T) {
	requireHookLinux(t)
	for _, tc := range []struct {
		name       string
		methods    []string
		failWindow bool
		wantCalls  int
	}{
		{"status only", []string{proto.MethodSessionStatus}, false, 1},
		{"window only", []string{proto.MethodAgentModel}, false, 1},
		{"window failure", []string{proto.MethodSessionStatus, proto.MethodAgentModel}, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookTerminal(t, fakeOpts{
				hello: func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
					return proto.HelloResult{Protocol: proto.Version, Methods: tc.methods}, nil
				},
				handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
					if tc.failWindow && req.Method == proto.MethodAgentModel {
						return nil, proto.Errorf(proto.CodeNotReady, "test model failure")
					}
					return map[string]any{}, nil
				},
			})
			runAgyStatusline(t, f, agyStatuslineInput(t))
			if hookCallCount(f) != tc.wantCalls {
				t.Fatal("unexpected reports")
			}
			name := path.Join(f.home, ".phroura/run/statusline/agy-"+agyStatuslineID)
			b, err := os.ReadFile(name)
			if tc.failWindow {
				// The state it took is kept; the window it failed is told again.
				var cached agyStatuslineRecord
				if err != nil || json.Unmarshal(b, &cached) != nil || cached.State != proto.StateWaiting || cached.Window != 0 {
					t.Fatal("cache did not keep what the terminal took")
				}
				runAgyStatusline(t, f, agyStatuslineInput(t))
				if statuslineConnections(f) != 2 || hookCallCount(f) != tc.wantCalls+1 {
					t.Fatal("the failed window was not the only report told again")
				}
				return
			}
			var cached agyStatuslineRecord
			if err != nil || json.Unmarshal(b, &cached) != nil || cached.State != proto.StateWaiting || cached.Window != 1048576 {
				t.Fatal("cache did not take what this connection was told or does not take")
			}
			runAgyStatusline(t, f, agyStatuslineInput(t))
			if statuslineConnections(f) != 1 || hookCallCount(f) != tc.wantCalls {
				t.Fatal("asked again for what the terminal does not take")
			}
		})
	}
}

func TestAgyStatuslineFailureBudgetAndRetry(t *testing.T) {
	requireHookLinux(t)
	for _, slow := range []bool{false, true} {
		f := newHookTerminal(t, fakeOpts{handle: func(ctx context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
			if slow {
				<-ctx.Done()
			}
			return nil, proto.Errorf(proto.CodeInternalError, "user@example.com")
		}})
		input := agyStatuslineInput(t)
		if elapsed := runAgyStatusline(t, f, input); elapsed > statuslineBudget+500*time.Millisecond {
			t.Fatal("report exceeded budget")
		}
		cache := path.Join(f.home, ".phroura/run/statusline/agy-"+agyStatuslineID)
		if _, err := os.Stat(cache); !os.IsNotExist(err) {
			t.Fatal("failed status cached")
		}
		runAgyStatusline(t, f, input)
		if statuslineConnections(f) != 2 {
			t.Fatal("failed status not retried on next invocation")
		}
	}
}

// TestAgyStatuslineSlowLinkKeepsReport: over a slow link every step of the report
// waits on a round trip to the terminal. Such a report still lands within the budget,
// the dedup cache takes it, and the next refresh does not connect again.
func TestAgyStatuslineSlowLinkKeepsReport(t *testing.T) {
	requireHookLinux(t)
	const trip = 250 * time.Millisecond
	f := newHookTerminal(t, fakeOpts{
		hello: func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
			time.Sleep(trip)
			return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodSessionStatus, proto.MethodAgentModel}}, nil
		},
		handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
			time.Sleep(trip)
			return nil, nil
		},
	})
	input := agyStatuslineInput(t)
	runAgyStatusline(t, f, input)
	b, err := os.ReadFile(path.Join(f.home, ".phroura/run/statusline/agy-"+agyStatuslineID))
	var cached agyStatuslineRecord
	if err != nil || json.Unmarshal(b, &cached) != nil || cached.State == "" || cached.Window == 0 {
		t.Fatalf("the slow report was not kept: %v", err)
	}
	runAgyStatusline(t, f, input)
	if statuslineConnections(f) != 1 {
		t.Fatal("connected again for what the terminal took")
	}
}

func TestAgyStatuslineCaptureLimit(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	for _, input := range [][]byte{nil, []byte("bad"), bytes.Repeat([]byte{0, 0xff, 'x'}, maxStatuslineInput), append(agyStatuslineInput(t), []byte(strings.Repeat("x", maxStatuslineInput))...)} {
		runAgyStatusline(t, f, input)
	}
	if hookCallCount(f) != 0 {
		t.Fatal("invalid or truncated input reported")
	}
}

func TestAgyStatuslineCacheSafety(t *testing.T) {
	requireHookLinux(t)
	for _, kind := range []string{"offline", "symlink", "permissions", "token"} {
		t.Run(kind, func(t *testing.T) {
			opts := fakeOpts{noToken: kind == "offline"}
			if kind == "token" {
				opts.fileToken = agyStatuslineID
				opts.hello = func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
					return proto.HelloResult{Methods: []string{proto.MethodSessionStatus}}, nil
				}
			}
			f := newHookTerminal(t, opts)
			cache := path.Join(f.home, ".phroura/run/statusline/agy-"+agyStatuslineID)
			outside := path.Join(t.TempDir(), "outside")
			if kind == "symlink" || kind == "permissions" {
				if err := os.Mkdir(path.Dir(cache), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(outside, []byte("untouched"), 0600); err != nil {
					t.Fatal(err)
				}
				if kind == "symlink" {
					if err := os.Symlink(outside, cache); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.WriteFile(cache, []byte("untouched"), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			for range 2 {
				runAgyStatusline(t, f, agyStatuslineInput(t))
			}
			if kind == "offline" {
				if statuslineConnections(f) != 0 {
					t.Fatal("offline connected")
				}
			} else if hookCallCount(f) != 2 {
				t.Fatal("unsafe or token-bearing cache deduplicated")
			}
			if kind == "offline" || kind == "token" {
				if _, err := os.Lstat(cache); !os.IsNotExist(err) {
					t.Fatal("cache unexpectedly written")
				}
				if kind == "token" {
					if _, err := os.Lstat(path.Join(f.home, ".phroura/run/usage")); !os.IsNotExist(err) {
						t.Fatal("token-bearing usage cache unexpectedly written")
					}
				}
			} else {
				b, err := os.ReadFile(cache)
				if err != nil || string(b) != "untouched" {
					t.Fatal("unsafe cache changed")
				}
			}
		})
	}
}
