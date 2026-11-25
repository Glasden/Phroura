package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const statuslineInput = `{"session_id":"statusline-session","transcript_path":"/home/u/session.jsonl","model":{"id":"claude-opus-5-5","display_name":"Opus 5.5"},"effort":{"level":"high"}}`

func newStatuslineTerminal(t *testing.T, opts fakeOpts) *fakeTerminal {
	t.Helper()
	if opts.hello == nil {
		opts.hello = func(context.Context, *proto.Request, proto.HelloParams) (any, error) {
			return proto.HelloResult{Protocol: proto.Version, Methods: []string{proto.MethodAgentModel}}, nil
		}
	}
	return newHookTerminal(t, opts)
}

func runStatusline(t *testing.T, env Env, input []byte) time.Duration {
	t.Helper()
	env.Stdin = bytes.NewReader(input)
	start := time.Now()
	code, out, errOut := runCLI(t, env, "statusline")
	elapsed := time.Since(start)
	if code != 0 || !bytes.Equal([]byte(out), input) || errOut != "" {
		t.Fatalf("statusline: code=%d, exact passthrough=%v, stderr bytes=%d", code, bytes.Equal([]byte(out), input), len(errOut))
	}
	return elapsed
}

func statuslineConnections(f *fakeTerminal) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.conns)
}

func statuslineCachePath(f *fakeTerminal) string {
	return path.Join(f.home, ".phroura/run/statusline/statusline-session")
}

func TestStatuslinePassthrough(t *testing.T) {
	f := newStatuslineTerminal(t, fakeOpts{})
	for _, input := range [][]byte{
		nil, []byte("not JSON\n"), {0, 0xff, 0xfe, '\n', 0, 'x'},
		bytes.Repeat([]byte{0, 0xff, 'x'}, maxStatuslineInput),
		[]byte(`{"padding":"` + strings.Repeat("x", maxStatuslineInput) + `"}`),
		[]byte(`{"model":`), []byte(`{} {}`), []byte("null"), []byte("[]"),
	} {
		runStatusline(t, hookEnv(f), input)
	}
	if statuslineConnections(f) != 0 {
		t.Fatal("invalid inputs connected to terminal")
	}
	// At exactly the capture limit a complete object is still accepted.
	input := []byte(statuslineInput + strings.Repeat(" ", maxStatuslineInput-len(statuslineInput)))
	runStatusline(t, hookEnv(f), input)
	if hookCallCount(f) != 1 {
		t.Fatal("complete object at capture limit was discarded")
	}
}

func TestStatuslineStreamingAndEOFBeforeReport(t *testing.T) {
	release, hello := make(chan struct{}), make(chan struct{})
	f := newStatuslineTerminal(t, fakeOpts{hello: func(ctx context.Context, _ *proto.Request, _ proto.HelloParams) (any, error) {
		close(hello)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return proto.HelloResult{Methods: []string{proto.MethodAgentModel}}, nil
	}})
	defer close(release)
	in, input, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer input.Close()
	out, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	defer output.Close()
	e := hookEnv(f)
	e.Stdin = in
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- Run(e, []string{"statusline"}, output, &stderr) }()
	if err := out.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := input.Write([]byte(statuslineInput)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(statuslineInput))
	if _, err := io.ReadFull(out, got); err != nil || string(got) != statuslineInput {
		t.Fatalf("stdin was not streamed before EOF: %v", err)
	}
	input.Close()
	if rest, err := io.ReadAll(out); err != nil || len(rest) != 0 {
		t.Fatalf("stdout was not closed: %v", err)
	}
	select {
	case <-hello:
	case <-time.After(time.Second):
		t.Fatal("did not start reporting after EOF")
	}
	select {
	case <-done:
		t.Fatal("report finished while hello was blocked")
	default:
	}
	// Unblock the server without waiting for the reporting timeout.
	release <- struct{}{}
	select {
	case code := <-done:
		if code != 0 || stderr.Len() != 0 {
			t.Fatalf("code=%d stderr bytes=%d", code, stderr.Len())
		}
	case <-time.After(time.Second):
		t.Fatal("report did not finish")
	}
}

type statuslineCountingReader struct {
	io.Reader
	n int
}

func (r *statuslineCountingReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	r.n += n
	return n, err
}

func TestStatuslineProcessClosedPipe(t *testing.T) {
	const child = "PHROURA_STATUSLINE_PIPE_TEST"
	const size = 256 << 10
	if os.Getenv(child) == "1" {
		reader := &statuslineCountingReader{Reader: os.Stdin}
		code := Run(Env{Stdin: reader, Getenv: os.Getenv, Getuid: os.Getuid}, []string{"statusline"}, os.Stdout, os.Stderr)
		if reader.n != size {
			os.Exit(91)
		}
		os.Exit(code)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStatuslineProcessClosedPipe$")
	cmd.Env = []string{child + "=1", "HOME=" + t.TempDir(), "GORACE=atexit_sleep_ms=0"}
	cmd.Stdin = bytes.NewReader(bytes.Repeat([]byte{'x'}, size))
	cmd.Stdout = writer
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil || stderr.Len() != 0 {
		t.Fatalf("closed downstream: error=%v, stderr bytes=%d", err, stderr.Len())
	}
}

func TestStatuslineReportsAndDeduplicates(t *testing.T) {
	requireHookLinux(t)
	f := newStatuslineTerminal(t, fakeOpts{})
	run := func(input string) { runStatusline(t, hookEnv(f), []byte(input)) }
	run(statuslineInput)
	if hookCallCount(f) != 1 || statuslineConnections(f) != 1 {
		t.Fatal("expected one report and connection")
	}
	var got proto.AgentModelParams
	call := f.lastCall(t)
	if call.method != proto.MethodAgentModel || json.Unmarshal(call.params, &got) != nil {
		t.Fatal("missing agent.model call")
	}
	want := proto.AgentModelParams{Agent: proto.ModelAgent{Kind: proto.AgentClaude, SessionID: "statusline-session", TranscriptPath: "/home/u/session.jsonl"}, Model: proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: "high"}}
	if !reflect.DeepEqual(got, want) || f.lastHello(t).Origin.Via != proto.ViaHook {
		t.Fatalf("unexpected report: %+v", got)
	}
	cache := statuslineCachePath(f)
	b, err := os.ReadFile(cache)
	if err != nil || bytes.Contains(b, []byte(f.token)) || bytes.Count(b, []byte{'\n'}) != 1 {
		t.Fatal("cache must be one JSON line without token contents")
	}
	var record statuslineRecord
	if json.Unmarshal(b, &record) != nil || record.Model != want.Model || record.TranscriptPath != want.Agent.TranscriptPath || record.Conn == "" {
		t.Fatal("cache did not store the successful report")
	}
	info, err := os.Stat(cache)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("cache file mode must be 0600")
	}
	info, err = os.Stat(path.Dir(cache))
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("cache directory mode must be 0700")
	}
	run(statuslineInput)
	if statuslineConnections(f) != 1 {
		t.Fatal("identical report reconnected")
	}
	// A new inode with identical bytes and mtime must identify a new connection.
	token := tokenPath(f.sock)
	info, err = os.Stat(token)
	if err != nil {
		t.Fatal(err)
	}
	replacement := token + ".new"
	if err := os.WriteFile(replacement, []byte(f.token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, token); err != nil {
		t.Fatal(err)
	}
	run(statuslineInput)
	if statuslineConnections(f) != 2 {
		t.Fatal("new token inode did not report")
	}
	modified := info.ModTime().Add(time.Second)
	if err := os.Chtimes(token, modified, modified); err != nil {
		t.Fatal(err)
	}
	run(statuslineInput)
	if statuslineConnections(f) != 3 {
		t.Fatal("new token mtime did not report")
	}
	changed := strings.Replace(statuslineInput, `"high"`, `"max"`, 1)
	run(changed)
	if statuslineConnections(f) != 4 {
		t.Fatal("changed model did not report")
	}
	run(strings.Replace(changed, "/home/u/session.jsonl", "/home/u/other.jsonl", 1))
	if statuslineConnections(f) != 5 || hookCallCount(f) != 5 {
		t.Fatal("changed transcript path did not report")
	}
	fast := strings.TrimSuffix(statuslineInput, "}") + `,"fast_mode":true}`
	run(fast)
	if hookCallCount(f) != 6 || json.Unmarshal(f.lastCall(t).params, &got) != nil || got.Model.Speed != proto.ChatSpeedFast {
		t.Fatal("fast mode did not report")
	}
	run(fast)
	if statuslineConnections(f) != 6 {
		t.Fatal("identical fast mode reconnected")
	}
	run(strings.Replace(fast, `"fast_mode":true`, `"fast_mode":false`, 1))
	if hookCallCount(f) != 7 || json.Unmarshal(f.lastCall(t).params, &got) != nil || got.Model.Speed != proto.ChatSpeedStandard {
		t.Fatal("turning off fast mode did not report")
	}
}

func TestStatuslineFastMode(t *testing.T) {
	const identity = `{"session_id":"s","transcript_path":"/x",`
	for raw, want := range map[string]string{"true": "fast", "false": "standard", `"false"`: "", "null": "", "0": ""} {
		input := identity + `"fast_mode":` + raw + "}"
		got := parseStatusline([]byte(input))
		if want == "" {
			if got != nil {
				t.Errorf("%s produced a speed-only report", raw)
			}
			got = parseStatusline([]byte(identity + `"model":{"id":"opus"},"fast_mode":` + raw + "}"))
			if got == nil || got.Model.ID != "opus" || got.Model.Speed != "" {
				t.Errorf("%s affected the model report: %+v", raw, got)
			}
		} else if got == nil || got.Model.Speed != want {
			t.Errorf("%s: report = %+v, want speed %s", raw, got, want)
		}
	}
}

func TestStatuslineFieldsIndependent(t *testing.T) {
	for _, tc := range []struct {
		name, model, effort string
		want                proto.ChatModel
	}{
		{"bad effort", `{"id":"opus","display_name":"Opus"}`, `{"level":"turbo"}`, proto.ChatModel{ID: "opus", Name: "Opus"}},
		{"bad name", `{"id":"opus","display_name":"Opus\u0001"}`, `{"level":"high"}`, proto.ChatModel{ID: "opus", Effort: "high"}},
		{"bad id type", `{"id":42,"display_name":"Opus"}`, `{"level":"low"}`, proto.ChatModel{Name: "Opus", Effort: "low"}},
		{"bad name type", `{"id":"opus","display_name":{}}`, `{"level":"max"}`, proto.ChatModel{ID: "opus", Effort: "max"}},
		{"bad model type", `"opus"`, `{"level":"auto"}`, proto.ChatModel{Effort: "auto"}},
		{"bad effort type", `{"id":"opus"}`, `42`, proto.ChatModel{ID: "opus"}},
		{"bad id utf8", "{\"id\":\"\xff\",\"display_name\":\"Opus\"}", `{}`, proto.ChatModel{Name: "Opus"}},
		{"long id", `{"id":"` + strings.Repeat("x", proto.MaxChatModelIDBytes+1) + `","display_name":"Opus"}`, `{}`, proto.ChatModel{Name: "Opus"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStatuslineTerminal(t, fakeOpts{})
			input := `{"session_id":"statusline-session","transcript_path":"/home/u/session.jsonl","model":` + tc.model + `,"effort":` + tc.effort + `}`
			runStatusline(t, hookEnv(f), []byte(input))
			var got proto.AgentModelParams
			if hookCallCount(f) != 1 || json.Unmarshal(f.lastCall(t).params, &got) != nil || !reflect.DeepEqual(got.Model, tc.want) {
				t.Fatalf("incorrect independent field cleaning: %+v", got.Model)
			}
		})
	}
}

func TestStatuslineInvalidIdentityOrNoModel(t *testing.T) {
	f := newStatuslineTerminal(t, fakeOpts{})
	for _, input := range []string{
		strings.Replace(statuslineInput, "statusline-session", "../outside", 1),
		strings.Replace(statuslineInput, "statusline-session", "", 1),
		strings.Replace(statuslineInput, "statusline-session", "bad\\nvalue", 1),
		strings.Replace(statuslineInput, "/home/u/session.jsonl", "relative.jsonl", 1),
		strings.Replace(statuslineInput, "/home/u/session.jsonl", "", 1),
		strings.Replace(statuslineInput, "/home/u/session.jsonl", "/home/u/\\u0000file", 1),
		`{"session_id":"s","transcript_path":"/x"}`,
		`{"session_id":"s","transcript_path":"/x","model":{"id":false},"effort":{"level":"turbo"}}`,
		statuslineInput + " trailing", statuslineInput + " {}",
	} {
		runStatusline(t, hookEnv(f), []byte(input))
	}
	if statuslineConnections(f) != 0 {
		t.Fatal("invalid identity or missing model connected")
	}
}

func TestStatuslineOffline(t *testing.T) {
	f := newStatuslineTerminal(t, fakeOpts{noToken: true})
	runStatusline(t, hookEnv(f), []byte(statuslineInput))
	if statuslineConnections(f) != 0 {
		t.Fatal("missing token connected")
	}
	for _, name := range []string{path.Dir(statuslineCachePath(f)), path.Join(f.home, ".phroura/logs/hook.log")} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatalf("offline run created cache or log: %v", err)
		}
	}
}

func TestStatuslineSlowTerminal(t *testing.T) {
	for _, stage := range []string{"hello", "model"} {
		t.Run(stage, func(t *testing.T) {
			opts := fakeOpts{silent: stage == "hello"}
			if stage == "model" {
				opts.handle = func(ctx context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				}
			}
			f := newStatuslineTerminal(t, opts)
			elapsed := runStatusline(t, hookEnv(f), []byte(statuslineInput))
			if elapsed < statuslineBudget-50*time.Millisecond || elapsed > statuslineBudget+300*time.Millisecond {
				t.Fatalf("report budget elapsed=%v", elapsed)
			}
			if _, err := os.Lstat(statuslineCachePath(f)); !os.IsNotExist(err) {
				t.Fatal("unsuccessful report wrote cache")
			}
		})
	}
}

func TestStatuslineCacheOnlyAfterSuccess(t *testing.T) {
	for _, stage := range []string{"hello", "model", "unsupported"} {
		t.Run(stage, func(t *testing.T) {
			fail := func(context.Context, *proto.Request, *proto.Conn) (any, error) {
				return nil, proto.Errorf(proto.CodeInternalError, "PRIVATE-STATUSLINE-SENTINEL")
			}
			opts := fakeOpts{handle: fail}
			if stage == "hello" {
				opts.hello = func(ctx context.Context, req *proto.Request, _ proto.HelloParams) (any, error) {
					return fail(ctx, req, nil)
				}
			} else if stage == "unsupported" {
				opts.hello = func(context.Context, *proto.Request, proto.HelloParams) (any, error) { return proto.HelloResult{}, nil }
			}
			f := newStatuslineTerminal(t, opts)
			for range 2 {
				runStatusline(t, hookEnv(f), []byte(statuslineInput))
			}
			if statuslineConnections(f) != 2 {
				t.Fatal("failed or unsupported report was deduplicated")
			}
			if _, err := os.Lstat(statuslineCachePath(f)); !os.IsNotExist(err) {
				t.Fatal("failed or unsupported report wrote cache")
			}
			if stage != "unsupported" {
				log := readHookLog(t, f)
				if strings.Contains(log, "PRIVATE-STATUSLINE-SENTINEL") || strings.Contains(log, f.token) || strings.Contains(log, f.home) {
					t.Fatal("log contains private data")
				}
			}
		})
	}
}

func TestStatuslineUnsafeCache(t *testing.T) {
	requireHookLinux(t)
	for _, kind := range []string{"directory link", "directory permissions", "file link", "file permissions", "directory owner", "file owner"} {
		t.Run(kind, func(t *testing.T) {
			if strings.HasSuffix(kind, "owner") && os.Getuid() != 0 {
				// Changing a file's owner requires root; permission checks run everywhere.
				t.Skip("owner mutation requires root")
			}
			f := newStatuslineTerminal(t, fakeOpts{})
			cache := statuslineCachePath(f)
			outside := path.Join(t.TempDir(), "outside")
			writeTestFile(t, outside, "outside must remain unchanged")
			if kind == "directory link" {
				if err := os.Symlink(path.Dir(outside), path.Dir(cache)); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(path.Dir(cache), 0700); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "directory permissions":
					if err := os.Chmod(path.Dir(cache), 0755); err != nil {
						t.Fatal(err)
					}
				case "directory owner":
					if err := os.Chown(path.Dir(cache), 1, -1); err != nil {
						t.Fatal(err)
					}
				case "file link":
					if err := os.Symlink(outside, cache); err != nil {
						t.Fatal(err)
					}
				default:
					if err := os.WriteFile(cache, []byte("unsafe must remain unchanged"), 0600); err != nil {
						t.Fatal(err)
					}
					if kind == "file owner" {
						if err := os.Chown(cache, 1, -1); err != nil {
							t.Fatal(err)
						}
					} else if err := os.Chmod(cache, 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			for range 2 {
				runStatusline(t, hookEnv(f), []byte(statuslineInput))
			}
			if statuslineConnections(f) != 2 || hookCallCount(f) != 2 {
				t.Fatal("unsafe cache prevented delivery or was used for deduplication")
			}
			if strings.HasPrefix(kind, "directory") {
				if _, err := os.Lstat(cache); !os.IsNotExist(err) {
					t.Fatal("wrote into unsafe directory")
				}
			} else {
				b, err := os.ReadFile(cache)
				want := "unsafe must remain unchanged"
				if kind == "file link" {
					want = "outside must remain unchanged"
				}
				if err != nil || string(b) != want {
					t.Fatal("changed unsafe file")
				}
			}
			b, err := os.ReadFile(outside)
			if err != nil || string(b) != "outside must remain unchanged" {
				t.Fatal("changed outside target")
			}
		})
	}
}

func TestStatuslinePanic(t *testing.T) {
	f := newStatuslineTerminal(t, fakeOpts{})
	e := hookEnv(f)
	e.Stdin = panicHookReader{}
	var out, stderr bytes.Buffer
	if code := Run(e, []string{"statusline"}, &out, &stderr); code != 0 || out.Len() != 0 || stderr.Len() != 0 {
		t.Fatal("input panic escaped")
	}
	e = hookEnv(f)
	e.Getwd = func() (string, error) { panic("PRIVATE-STATUSLINE-PANIC") }
	runStatusline(t, e, []byte(statuslineInput))
	if log := readHookLog(t, f); strings.Contains(log, "PRIVATE-STATUSLINE-PANIC") {
		t.Fatal("panic value reached log")
	}
}

func TestStatuslineMaintenanceCleanup(t *testing.T) {
	for _, link := range []string{"none", "run", "statusline"} {
		t.Run(link, func(t *testing.T) {
			e := testMethodEnv(t)
			base := path.Join(e.getenv("HOME"), ".phroura")
			cache := path.Join(base, "run/statusline")
			outside := t.TempDir()
			old := e.now().Add(-8 * 24 * time.Hour)
			for _, root := range []string{cache, outside} {
				for _, name := range []string{"old", "new", "nested/old"} {
					file := path.Join(root, name)
					writeTestFile(t, file, "keep except old cache entry")
					if strings.HasSuffix(name, "old") {
						if err := os.Chtimes(file, old, old); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if err := os.Symlink(path.Join(outside, "old"), path.Join(cache, "file-link")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, path.Join(cache, "directory-link")); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(cache, old, old); err != nil {
				t.Fatal(err)
			}
			if link != "none" {
				name, target := cache, outside
				if link == "run" {
					name = path.Dir(cache)
					target = path.Join(outside, "run")
					writeTestFile(t, path.Join(target, "statusline/old"), "keep")
					if err := os.Chtimes(path.Join(target, "statusline/old"), old, old); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Rename(name, name+"-real"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, name); err != nil {
					t.Fatal(err)
				}
			}
			s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}, tmux: tmuxRunner{env: e}}
			s.cleanup(context.Background())
			if link == "none" {
				if _, err := os.Lstat(path.Join(cache, "old")); !os.IsNotExist(err) {
					t.Fatal("old cache retained")
				}
				for _, name := range []string{"new", "nested/old", "file-link", "directory-link"} {
					if _, err := os.Lstat(path.Join(cache, name)); err != nil {
						t.Fatalf("removed %s: %v", name, err)
					}
				}
			} else if _, err := os.Lstat(path.Join(cache, "old")); err != nil {
				t.Fatal("cleanup followed cache directory link")
			}
			if _, err := os.Lstat(path.Join(outside, "old")); err != nil {
				t.Fatal("removed symlink target")
			}
			if _, err := os.Lstat(cache); err != nil {
				t.Fatal("removed cache directory itself")
			}
		})
	}
}

// TestStatuslineTokenNeverCached: a model field holding the token is told
// (the terminal clears it) but never cached, so it is told again.
func TestStatuslineTokenNeverCached(t *testing.T) {
	requireHookLinux(t)
	f := newStatuslineTerminal(t, fakeOpts{})
	input := strings.Replace(statuslineInput, "claude-opus-5-5", "x-"+strings.ToUpper(f.token), 1)
	runStatusline(t, hookEnv(f), []byte(input))
	if hookCallCount(f) != 1 {
		t.Fatal("expected one report")
	}
	if _, err := os.Stat(statuslineCachePath(f)); !os.IsNotExist(err) {
		t.Fatal("cache written for a model holding the token")
	}
	runStatusline(t, hookEnv(f), []byte(input))
	if hookCallCount(f) != 2 {
		t.Fatal("not told again without a cache")
	}
}
