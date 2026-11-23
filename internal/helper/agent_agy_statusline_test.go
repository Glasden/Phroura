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
	env := Env{Getenv: func(k string) string {
		if k == "HOME" {
			return "/temporary-home"
		}
		return ""
	}}
	for _, tc := range []struct{ state, pending, want string }{
		{"idle", "false", proto.StateIdle}, {"idle", "true", proto.StateIdle},
		{"working", "false", proto.StateRunning}, {"working", "true", ""},
		{"tool_use", "false", proto.StateRunning}, {"tool_use", "true", proto.StateWaiting},
		{"unknown", "false", ""},
	} {
		input := []byte(`{"conversation_id":"` + agyStatuslineID + `","agent_state":"` + tc.state + `","tool_confirmation_pending":` + tc.pending + `}`)
		got := parseAgyStatusline(input, env)
		if tc.want == "" {
			if got != nil {
				t.Fatal("unmapped status reported")
			}
			continue
		}
		if got == nil || got.State != tc.want || got.TurnEnd || got.Agent.Kind != proto.AgentAgy || got.Agent.TranscriptPath != agyTranscript("/temporary-home/.gemini", agyStatuslineID) || got.Validate() != nil {
			t.Fatalf("mapping %s/%s: %+v", tc.state, tc.pending, got)
		}
	}
	for _, id := range []string{"", "../escape", "bad", strings.ToUpper(agyStatuslineID)} {
		input := []byte(`{"conversation_id":"` + id + `","agent_state":"idle"}`)
		if parseAgyStatusline(input, env) != nil {
			t.Fatal("invalid identity accepted")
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
	f := newHookTerminal(t, fakeOpts{})
	input := agyStatuslineInput(t)
	runAgyStatusline(t, f, input)
	if hookCallCount(f) != 1 {
		t.Fatal("no report")
	}
	call := f.lastCall(t)
	var got proto.SessionStatusParams
	if call.method != proto.MethodSessionStatus || json.Unmarshal(call.params, &got) != nil || got.State != proto.StateWaiting || got.TurnEnd || got.Agent.TranscriptPath != agyTranscript(path.Join(f.home, ".gemini"), agyStatuslineID) {
		t.Fatal("incorrect status report")
	}
	cache := path.Join(f.home, ".phroura/run/statusline/agy-"+agyStatuslineID)
	b, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if json.Unmarshal(b, &fields) != nil || len(fields) != 3 || fields["state"] != proto.StateWaiting || fields["conn"] == "" || fields["pid"] == nil {
		t.Fatal("cache holds more than connection, agent process and state")
	}
	info, err := os.Stat(cache)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe file mode")
	}
	info, err = os.Stat(path.Dir(cache))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("unsafe directory mode")
	}
	runAgyStatusline(t, f, input)
	if statuslineConnections(f) != 1 {
		t.Fatal("duplicate reconnected")
	}
	// Unrelated fields cannot change deduplication or produce a usage cache.
	runAgyStatusline(t, f, bytes.ReplaceAll(input, []byte("user@example.com"), []byte("another@example.com")))
	if statuslineConnections(f) != 1 {
		t.Fatal("account influenced deduplication")
	}
	input = bytes.Replace(input, []byte(`"tool_confirmation_pending": true`), []byte(`"tool_confirmation_pending": false`), 1)
	runAgyStatusline(t, f, input)
	if hookCallCount(f) != 2 {
		t.Fatal("state change omitted")
	}
	tokenName := tokenPath(f.sock)
	info, err = os.Stat(tokenName)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(tokenName, info.ModTime(), info.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	runAgyStatusline(t, f, input)
	if hookCallCount(f) != 3 {
		t.Fatal("new connection identity omitted")
	}
	if _, err = os.Stat(path.Join(f.home, ".phroura/run/usage")); !os.IsNotExist(err) {
		t.Fatal("agy touched usage cache")
	}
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
			if bytes.Contains(data, []byte("user@example.com")) || bytes.Contains(data, []byte("another@example.com")) {
				t.Fatal("account sentinel persisted")
			}
		}
	}
	scan(path.Join(f.home, ".phroura"))
	for _, forbidden := range []string{"user@example.com", "quota", "Gemini", "<ws>"} {
		if bytes.Contains(call.params, []byte(forbidden)) {
			t.Fatal("unrelated input reported")
		}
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
		if elapsed := runAgyStatusline(t, f, input); elapsed > time.Second {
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
			} else {
				b, err := os.ReadFile(cache)
				if err != nil || string(b) != "untouched" {
					t.Fatal("unsafe cache changed")
				}
			}
		})
	}
}
