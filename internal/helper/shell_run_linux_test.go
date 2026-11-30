package helper

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const shellTestSession = "ph-shell-1"

func newShellTestPeer(t *testing.T, env Env, cwd string) (*servePeer, string) {
	t.Helper()
	return newShellTestPeerWithStderr(t, env, cwd, nil)
}

func newShellTestPeerWithStderr(t *testing.T, env Env, cwd string, wrap func(io.Writer) io.Writer) (*servePeer, string) {
	t.Helper()
	env.Getuid = os.Getuid
	env.ProcRoot = t.TempDir()
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{
		{100, 1, 100, 200, "bash", nil},
		{200, 100, 200, 200, "claude", nil},
	})
	link := path.Join(env.ProcRoot, "200", "cwd")
	if cwd != "" {
		if err := os.Symlink(cwd, link); err != nil {
			t.Fatal(err)
		}
	}
	runner := searchFakeRunner(t, "case \"$4\" in\n-V) echo 'tmux 3.4';;\nhas-session|list-sessions) exit 0;;\ndisplay-message) echo '100 0';;\n*) exit 2;;\nesac\n")
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return runner.env.LookPath(name)
		}
		return "", exec.ErrNotFound
	}
	peer := newServePeerWithStderr(t, env, wrap, "--tmux-socket", runner.socket)
	peer.hello(t)
	return peer, link
}

func shellTestEnv(t *testing.T) Env {
	t.Helper()
	env := testMethodEnv(t)
	t.Setenv("SHELL", "/unavailable/shell")
	return env
}

func shellTestRun(t *testing.T, peer *servePeer, command string) proto.ShellRunResult {
	t.Helper()
	var result proto.ShellRunResult
	if err := peer.call(proto.MethodShellRun, proto.ShellRunParams{
		Session: shellTestSession, Agent: proto.AgentClaude, Command: command,
	}, &result); err != nil || result.Job == "" || result.CWD == "" {
		t.Fatalf("shell.run = %+v, error = %v", result, err)
	}
	return result
}

func shellTestEvent(t *testing.T, peer *servePeer) proto.ShellJob {
	t.Helper()
	for {
		select {
		case message := <-peer.notifications:
			if message.method != proto.NotifyShellJob {
				continue
			}
			var event proto.ShellJob
			if err := json.Unmarshal(message.raw, &event); err != nil {
				t.Fatal(err)
			}
			return event
		case <-peer.ctx.Done():
			t.Fatal("missing shell.job event")
		}
	}
}

func shellTestEnd(t *testing.T, peer *servePeer, job string) (proto.ShellJob, string) {
	t.Helper()
	var head strings.Builder
	for {
		event := shellTestEvent(t, peer)
		if event.Job != job {
			t.Fatalf("shell.job for %s, want %s", event.Job, job)
		}
		if len(event.Output) > proto.ShellEventBytes || len(event.Tail) > proto.ShellTailBytes ||
			!utf8.ValidString(event.Output) || !utf8.ValidString(event.Tail) {
			t.Fatal("invalid event output bounds or encoding")
		}
		head.WriteString(event.Output)
		if event.State != proto.ShellJobRunning {
			if event.ElapsedMs == nil || event.Bytes == nil || event.Env == "" {
				t.Fatalf("missing terminal metadata: %+v", event)
			}
			return event, head.String()
		}
	}
}

func shellTestForward(t *testing.T, peer *servePeer, job string) proto.ShellForwardResult {
	t.Helper()
	var result proto.ShellForwardResult
	if err := peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: job}, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestShellServeParametersAndLogs(t *testing.T) {
	env := shellTestEnv(t)
	peer, link := newShellTestPeer(t, env, "")
	cwd := path.Join(t.TempDir(), "sentinel-shell-cwd")
	command := "  : sentinel-shell-command\r\nprintf '%s\\n' sentinel-shell-output\n" +
		"printf '%s/%s/%s/%s\\n' \"$TERM\" \"$PAGER\" \"$GIT_PAGER\" \"$GIT_TERMINAL_PROMPT\" >&2\n" +
		"pwd; if read -r line; then exit 9; fi; exit 3"
	run := proto.ShellRunParams{Session: shellTestSession, Agent: proto.AgentClaude, Command: command}
	complete := proto.ShellCompleteParams{Session: shellTestSession, Agent: proto.AgentClaude, Text: "sentinel-shell-completion"}
	requireCode(t, peer.call(proto.MethodShellRun, run, nil), proto.CodeNotFound)
	requireCode(t, peer.call(proto.MethodShellComplete, complete, nil), proto.CodeNotFound)
	run.Agent, complete.Agent = proto.AgentPi, proto.AgentPi
	for method, params := range map[string]any{proto.MethodShellRun: run, proto.MethodShellComplete: complete} {
		var raw json.RawMessage
		if err := peer.call(method, params, &raw); err != nil || string(raw) != `{"reason":"noAgent"}` {
			t.Fatalf("%s noAgent: %s, error = %v", method, raw, err)
		}
	}
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cwd, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, raw string }{
		{proto.MethodShellRun, `{"session":"ph-shell-1","agent":"sentinel-invalid-agent","command":"true"}`},
		{proto.MethodShellRun, "{\"session\":\"ph-shell-1\",\"agent\":\"claude\",\"command\":\"sentinel-invalid-byte\xff\"}"},
		{proto.MethodShellRun, `{"session":"ph-shell-1","agent":"claude","command":"sentinel-invalid-control\u0080"}`},
		{proto.MethodShellComplete, `{"session":"ph-shell-1","agent":"claude","text":"sentinel-shell-completion","limit":0}`},
		{proto.MethodShellComplete, `{"session":"ph-shell-1","agent":"claude","text":"sentinel-shell-completion","limit":null}`},
		{proto.MethodShellComplete, `{"session":"ph-shell-1","agent":"claude","text":null}`},
		{proto.MethodShellForward, `{"job":{"sentinel-shell-forward":3}}`},
	} {
		err := requireCode(t, peer.call(tc.method, json.RawMessage(tc.raw), nil), proto.CodeInvalidParams)
		data, _ := json.Marshal(err)
		if strings.Contains(string(data), "sentinel-") {
			t.Fatal("request content leaked to an error")
		}
	}
	result := shellTestRun(t, peer, command)
	event, output := shellTestEnd(t, peer, result.Job)
	want := "sentinel-shell-output\ndumb/cat/cat/0\n" + cwd + "\n"
	if result.CWD != cwd || event.Env != proto.ShellEnvServe || event.State != proto.ShellJobDone ||
		event.Exit == nil || *event.Exit != 3 || event.Signal != "" || output != want || *event.Bytes != int64(len(want)) {
		t.Fatalf("job = %+v, event = %+v, output = %q", result, event, output)
	}
	complete.Agent = proto.AgentClaude
	if err := peer.call(proto.MethodShellComplete, complete, new(proto.ShellCompleteResult)); err != nil {
		t.Fatal(err)
	}
	forward := shellTestForward(t, peer, result.Job)
	if !strings.Contains(forward.Text, "sentinel-shell-command\nprintf") || strings.Contains(forward.Text, "\r") {
		t.Fatal("forward lost the normalized command")
	}
	requireCode(t, peer.call(proto.MethodShellCancel, proto.ShellCancelParams{Job: result.Job}, nil), proto.CodeNotFound)
	requireCode(t, peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: "sj_00"}, nil), proto.CodeNotFound)
	home, _ := env.homeDir()
	log, err := os.ReadFile(path.Join(home, ".phroura", "logs", "serve.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{peer.logs.String(), string(log)} {
		if strings.Contains(text, "sentinel-") || !strings.Contains(text, "shell job state=done exit=3 elapsedMs=") ||
			!strings.Contains(text, " bytes="+strconv.Itoa(len(want))) {
			t.Fatal("shell job diagnostic leaked request material or lacks metadata")
		}
	}
}

func TestShellLoginEnvironmentAndCWD(t *testing.T) {
	bin := t.TempDir()
	writeShellExecutable(t, path.Join(bin, "only-login"))
	env, _, home := loginEnvFixture(t, "echo probe >> \"$HOME/count\"\n"+
		"while [ ! -f \"$HOME/release\" ]; do /bin/sleep 0.02; done\n"+
		"export PATH="+shellQuote(bin)+":\"$PATH\" PHROURA_SHELL_FIXTURE=from_rc")
	parent := t.TempDir()
	cwd := path.Join(parent, "initial")
	writeTestFile(t, path.Join(cwd, "marker"), "original\n")
	peer, link := newShellTestPeer(t, env, cwd)
	params := proto.ShellCompleteParams{Session: shellTestSession, Agent: proto.AgentClaude, Text: "only-login"}
	var completion proto.ShellCompleteResult
	if err := peer.call(proto.MethodShellComplete, params, &completion); err != nil ||
		completion.Env != proto.ShellEnvServe || len(completion.Commands) != 0 {
		t.Fatalf("before probe = %+v, error = %v", completion, err)
	}
	if _, err := os.Stat(path.Join(home, "count")); !os.IsNotExist(err) {
		t.Fatalf("completion ran login shell: %v", err)
	}
	job := shellTestRun(t, peer, "arr=(bash); printf '%s\\n' \"${arr[0]}\" \"$PHROURA_SHELL_FIXTURE\" \"$GIT_DIR\"; pwd; IFS= read -r marker < marker; printf '%s\\n' \"$marker\"")
	if job.CWD != cwd {
		t.Fatalf("accepted cwd = %q, want %q", job.CWD, cwd)
	}
	moved := path.Join(parent, "moved")
	if err := os.Rename(cwd, moved); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(cwd, "marker"), "replacement\n")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	nextCWD := t.TempDir()
	if err := os.Symlink(nextCWD, link); err != nil {
		t.Fatal(err)
	}
	if err := peer.call(proto.MethodShellComplete, params, &completion); err != nil ||
		completion.Env != proto.ShellEnvServe || completion.CWD != nextCWD || len(completion.Commands) != 0 {
		t.Fatalf("during probe = %+v, error = %v", completion, err)
	}
	writeTestFile(t, path.Join(home, "release"), "")
	event, output := shellTestEnd(t, peer, job.Job)
	if event.Env != proto.ShellEnvLogin || output != "bash\nfrom_rc\n/wrong\n"+moved+"\noriginal\n" {
		t.Fatalf("environment = %s, output = %q", event.Env, output)
	}
	if err := peer.call(proto.MethodShellComplete, params, &completion); err != nil ||
		completion.Env != proto.ShellEnvLogin || completion.CWD != nextCWD ||
		len(completion.Commands) != 1 || completion.Commands[0] != "only-login" {
		t.Fatalf("after probe = %+v, error = %v", completion, err)
	}
	job = shellTestRun(t, peer, "pwd")
	event, output = shellTestEnd(t, peer, job.Job)
	if event.Env != proto.ShellEnvLogin || output != nextCWD+"\n" || gitReadFile(t, home, "count") != "probe\n" {
		t.Fatal("login environment was lost or resolved twice")
	}
}

func TestShellConcurrencyAndCancelSession(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	jobs := make(map[string]string)
	for range proto.MaxShellJobs {
		job := shellTestRun(t, peer, "(trap '' TERM; exec /bin/sleep 30) & printf '%s\\n' \"$!\"; wait")
		jobs[job.Job] = ""
	}
	requireCode(t, peer.call(proto.MethodShellRun, proto.ShellRunParams{
		Session: shellTestSession, Agent: proto.AgentClaude, Command: "true",
	}, nil), proto.CodeBusy)
	for range proto.MaxShellJobs {
		event := shellTestEvent(t, peer)
		if pid, ok := jobs[event.Job]; !ok || pid != "" || event.State != proto.ShellJobRunning {
			t.Fatalf("unexpected running event for %s: %s", event.Job, event.State)
		}
		jobs[event.Job] = strings.TrimSpace(event.Output)
		if pid, err := strconv.Atoi(jobs[event.Job]); err != nil || pid <= 1 {
			t.Fatal("job did not report a child pid")
		}
	}
	for job := range jobs {
		requireCode(t, peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: job}, nil), proto.CodeBusy)
	}
	for job := range jobs {
		if err := peer.call(proto.MethodShellCancel, proto.ShellCancelParams{Job: job}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for range proto.MaxShellJobs {
		event := shellTestEvent(t, peer)
		pid, ok := jobs[event.Job]
		if !ok || event.State != proto.ShellJobCanceled || event.Exit != nil || event.Signal != "" ||
			event.ElapsedMs == nil || *event.ElapsedMs < 1800 {
			t.Fatalf("canceled event = %+v", event)
		}
		assertGitPIDGone(t, pid)
		if got := shellTestForward(t, peer, event.Job); !strings.Contains(got.Text, "Stopped after ") {
			t.Fatal("canceled forward lost state")
		}
		delete(jobs, event.Job)
	}
	job := shellTestRun(t, peer, "exit 0")
	event, _ := shellTestEnd(t, peer, job.Job)
	if event.State != proto.ShellJobDone {
		t.Fatalf("no slot after cancellation: %s", event.State)
	}
}

func TestShellStopsOnDisconnect(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "/bin/sleep 30 & printf '%s\\n' \"$!\"; wait")
	event := shellTestEvent(t, peer)
	pid := strings.TrimSpace(event.Output)
	if child, err := strconv.Atoi(pid); err != nil || child <= 1 || event.Job != job.Job || event.State != proto.ShellJobRunning {
		t.Fatal("did not get running child pid")
	}
	_ = peer.conn.Close()
	assertGitPIDGone(t, pid)
}

func TestShellBackgroundDoesNotBlockAndStaysAlive(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "/bin/sleep 30 & printf '%s\\n' \"$!\"; exit 7")
	event, output := shellTestEnd(t, peer, job.Job)
	pid := strings.TrimSpace(output)
	child, err := strconv.Atoi(pid)
	if err != nil || child <= 1 {
		t.Fatal("did not get background pid")
	}
	defer killTestPID(t, pid)
	if _, _, live := gitProcessSession(child); !live || event.State != proto.ShellJobDone ||
		event.Exit == nil || *event.Exit != 7 || *event.ElapsedMs > 4000 || *event.ElapsedMs < 800 {
		t.Fatalf("background or completion state: live=%t, event=%+v", live, event)
	}
}

func TestShellTimeoutAndSignal(t *testing.T) {
	old := shellJobTimeout
	shellJobTimeout = 250 * time.Millisecond
	t.Cleanup(func() { shellJobTimeout = old })
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "printf began; exec /bin/sleep 30")
	event, output := shellTestEnd(t, peer, job.Job)
	if event.State != proto.ShellJobFailed || event.Reason != proto.ShellJobTimeout ||
		event.Exit != nil || event.Signal != "" || output != "began" {
		t.Fatalf("timeout event = %+v, output = %q", event, output)
	}
	if got := shellTestForward(t, peer, job.Job); !strings.Contains(got.Text, "Timed out after 600 s. Output:") {
		t.Fatal("forward has wrong timeout text")
	}
	// The signal case tests a spontaneous signal with the production limit.
	shellJobTimeout = old
	job = shellTestRun(t, peer, "kill -TERM \"$$\"")
	event, _ = shellTestEnd(t, peer, job.Job)
	if event.State != proto.ShellJobDone || event.Signal != "TERM" || event.Exit != nil {
		t.Fatalf("signal event = %+v", event)
	}
	if got := shellTestForward(t, peer, job.Job); !strings.Contains(got.Text, "Killed by signal TERM after ") ||
		!strings.HasSuffix(got.Text, " No output.") {
		t.Fatal("forward has wrong signal/no-output text")
	}
}

func TestShellStartFailure(t *testing.T) {
	env := shellTestEnv(t)
	broken := path.Join(t.TempDir(), "bash")
	if err := os.WriteFile(broken, []byte("#!/no-such-interpreter-fixture\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", broken)
	peer, _ := newShellTestPeer(t, env, t.TempDir())
	job := shellTestRun(t, peer, "printf unexpected")
	event, output := shellTestEnd(t, peer, job.Job)
	if event.State != proto.ShellJobFailed || event.Reason != proto.ShellJobStart ||
		event.Env != proto.ShellEnvServe || event.Signal != "" || event.Exit != nil || *event.Bytes != 0 || output != "" {
		t.Fatalf("start event = %+v, output = %q", event, output)
	}
	requireCode(t, peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: job.Job}, nil), proto.CodeNotFound)
	if strings.Contains(peer.logs.String(), broken) || strings.Contains(peer.logs.String(), "interpreter-fixture") {
		t.Fatal("start error leaked to diagnostics")
	}
}

func TestShellHistoryFailureDoesNotFailJob(t *testing.T) {
	env := shellTestEnv(t)
	home, _ := env.homeDir()
	writeTestFile(t, path.Join(home, ".phroura", "shell"), "sentinel-history-obstruction")
	peer, _ := newShellTestPeer(t, env, t.TempDir())
	job := shellTestRun(t, peer, "printf ok")
	event, output := shellTestEnd(t, peer, job.Job)
	if event.State != proto.ShellJobDone || event.Exit == nil || *event.Exit != 0 || output != "ok" {
		t.Fatal("history failure blocked the command")
	}
	if err := peer.call(proto.MethodShellComplete, proto.ShellCompleteParams{Session: shellTestSession, Agent: proto.AgentClaude}, nil); err != nil {
		t.Fatal(err)
	}
	if logs := peer.logs.String(); !strings.Contains(logs, "shell history write failed") ||
		strings.Contains(logs, "sentinel-history-obstruction") {
		t.Fatal("history failure was not safely diagnosed")
	}
}

func TestShellRejectsLoneSurrogates(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	for _, payload := range []string{
		`{"session":"ph-shell-1","agent":"claude","command":"printf '\ud800'"}`,
		`{"session":"ph-shell-1","agent":"claude","command":"printf '\udc00'"}`,
		`{"session":"ph-shell-1","agent":"claude","command":"printf '\ud800\u0041'"}`,
	} {
		requireCode(t, peer.call(proto.MethodShellRun, json.RawMessage(payload), nil), proto.CodeInvalidParams)
	}
	requireCode(t, peer.call(proto.MethodShellComplete, json.RawMessage(
		`{"session":"ph-shell-1","agent":"claude","text":"\ud800"}`), nil), proto.CodeInvalidParams)
	var result proto.ShellRunResult
	err := peer.call(proto.MethodShellRun, json.RawMessage(
		`{"session":"ph-shell-1","agent":"claude","command":"printf '%s' '\ud83d\ude00\ufffd\\ud800'"}`), &result)
	if err != nil || result.Job != "sj_1" {
		t.Fatalf("valid Unicode request = %+v, error = %v", result, err)
	}
	event, output := shellTestEnd(t, peer, result.Job)
	if event.State != proto.ShellJobDone || output != "😀�\\ud800" {
		t.Fatalf("valid command changed: %q", output)
	}
}

func TestShellHistoryLockDoesNotDelayOrLoseJobs(t *testing.T) {
	env := shellTestEnv(t)
	state := &serveState{cli: &cli{env: env}}
	dir, lock, err := state.openShellHistory(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	defer lock.Close()
	held := time.Now()
	peer, _ := newShellTestPeer(t, env, t.TempDir())
	for _, word := range []string{"first", "second"} {
		job := shellTestRun(t, peer, "printf "+word)
		event, output := shellTestEnd(t, peer, job.Job)
		if event.State != proto.ShellJobDone || output != word || time.Since(held) >= 4*time.Second {
			t.Fatal("command waited for history flock")
		}
	}
	time.Sleep(time.Until(held.Add(5500 * time.Millisecond)))
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	var got proto.ShellCompleteResult
	if err := peer.call(proto.MethodShellComplete, proto.ShellCompleteParams{Session: shellTestSession, Agent: proto.AgentClaude}, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.History) != 2 || got.History[0].Command != "printf second" || got.History[1].Command != "printf first" {
		t.Fatalf("queued history = %+v", got.History)
	}
}

func TestShellHistoryKeyLookupDoesNotBlockRequests(t *testing.T) {
	env := shellTestEnv(t)
	initial := t.TempDir()
	repo := t.TempDir()
	slow := path.Join(repo, "child")
	writeTestFile(t, path.Join(repo, ".git"), "gitdir: elsewhere")
	if err := os.Mkdir(slow, 0700); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	env.shellHistoryKey = func(cwd string) string {
		if cwd == slow {
			close(entered)
			<-release
		}
		return shellHistoryKey(cwd)
	}
	peer, link := newShellTestPeer(t, env, initial)
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	first := shellTestRun(t, peer, "printf ready; exec /bin/sleep 30")
	if event := shellTestEvent(t, peer); event.Job != first.Job || event.State != proto.ShellJobRunning {
		t.Fatal("expected first job to be running")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(slow, link); err != nil {
		t.Fatal(err)
	}
	requestCtx, cancel := context.WithTimeout(peer.ctx, 2*time.Second)
	defer cancel()
	var second proto.ShellRunResult
	reply := make(chan error, 1)
	go func() {
		reply <- peer.conn.Call(requestCtx, proto.MethodShellRun, proto.ShellRunParams{
			Session: shellTestSession, Agent: proto.AgentClaude, Command: "printf second",
		}, &second)
	}()
	select {
	case <-entered:
	case <-requestCtx.Done():
		t.Fatal("history preparation did not reach the slow lookup")
	}
	select {
	case err := <-reply:
		if err != nil || second.Job == "" {
			t.Fatalf("shell.run waited for the lookup: %v", err)
		}
	case <-requestCtx.Done():
		t.Fatal("shell.run did not reply during the lookup")
	}
	if err := peer.conn.Call(requestCtx, proto.MethodShellCancel, proto.ShellCancelParams{Job: first.Job}, nil); err != nil {
		t.Fatalf("unrelated shell.cancel waited for the lookup: %v", err)
	}
	close(release)
	released = true
	var got proto.ShellCompleteResult
	if err := peer.call(proto.MethodShellComplete, proto.ShellCompleteParams{Session: shellTestSession, Agent: proto.AgentClaude}, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.History) != 1 || got.History[0].Command != "printf second" {
		t.Fatalf("history lookup did not use the workspace root: %+v", got.History)
	}
}

func TestShellTimeoutDuringOutputDrain(t *testing.T) {
	old := shellJobTimeout
	shellJobTimeout = 500 * time.Millisecond
	t.Cleanup(func() { shellJobTimeout = old })
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "(trap '' TERM; printf '%s\\n' ready > ready; exec /bin/sleep 30) & "+
		"while [ ! -f ready ]; do /bin/sleep 0.01; done; printf '%s\\n' \"$!\"; exit 0")
	running := shellTestEvent(t, peer)
	pid := strings.TrimSpace(running.Output)
	if child, err := strconv.Atoi(pid); err != nil || child <= 1 || running.Job != job.Job || running.State != proto.ShellJobRunning {
		t.Fatal("did not get running background pid")
	}
	time.Sleep(600 * time.Millisecond)
	requireCode(t, peer.call(proto.MethodShellCancel, proto.ShellCancelParams{Job: job.Job}, nil), proto.CodeNotFound)
	event, _ := shellTestEnd(t, peer, job.Job)
	if event.State != proto.ShellJobFailed || event.Reason != proto.ShellJobTimeout || event.Exit != nil || event.Signal != "" {
		t.Fatalf("drain timeout = %+v", event)
	}
	assertGitPIDGone(t, pid)
}
