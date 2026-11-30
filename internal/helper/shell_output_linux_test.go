package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func TestShellOutputFramesAndOmission(t *testing.T) {
	env := shellTestEnv(t)
	cwd := t.TempDir()
	peer, _ := newShellTestPeer(t, env, cwd)
	start := time.Now()
	job := shellTestRun(t, peer, "printf 'HEAD\\n'; /usr/bin/head -c 400000 /dev/zero; "+
		"while [ ! -f finish ]; do /bin/sleep 0.05; done; printf 'TAIL\\n'")
	var head strings.Builder
	for {
		event := shellTestEvent(t, peer)
		if event.Job != job.Job || event.State != proto.ShellJobRunning {
			t.Fatalf("unexpected event for %s: %s", event.Job, event.State)
		}
		wire, err := json.Marshal(proto.Message{JSONRPC: "2.0", Method: proto.NotifyShellJob, Params: mustShellJSON(t, event)})
		if err != nil || len(wire) >= proto.MaxMessageSize {
			t.Fatalf("event wire size = %d, error = %v", len(wire), err)
		}
		if event.Tail != "" {
			if head.Len() != proto.ShellHeadBytes || event.Output != "" || event.OmittedBytes == nil ||
				*event.OmittedBytes != 400005-proto.ShellHeadBytes-proto.ShellTailBytes ||
				len(event.Tail) != proto.ShellTailBytes || time.Since(start) < 550*time.Millisecond {
				t.Fatal("wrong streaming tail or output gap")
			}
			break
		}
		if event.Output == "" || len(event.Output) > proto.ShellEventBytes || event.OmittedBytes != nil {
			t.Fatal("invalid head increment")
		}
		head.WriteString(event.Output)
	}
	if head.String() != "HEAD\n"+strings.Repeat("\x00", proto.ShellHeadBytes-5) {
		t.Fatal("head is incomplete")
	}
	writeTestFile(t, path.Join(cwd, "finish"), "")
	event, output := shellTestEnd(t, peer, job.Job)
	if output != "" || event.State != proto.ShellJobDone || !strings.HasSuffix(event.Tail, "TAIL\n") ||
		len(event.Tail) != proto.ShellTailBytes || *event.Bytes != 400010 ||
		event.OmittedBytes == nil || *event.OmittedBytes != 400010-proto.ShellHeadBytes-proto.ShellTailBytes {
		t.Fatal("terminal event lost the final tail or byte counts")
	}
	forward := shellTestForward(t, peer, job.Job)
	if file, err := os.ReadFile(forward.File); err != nil || string(file) != "HEAD\n[… 72330 bytes omitted …]\nTAIL" {
		t.Fatalf("unexpected omitted output file, error = %v", err)
	}
	if !strings.Contains(forward.Text, "Output (last 1 lines; the output was too long, its first 256 KiB and last 64 KiB are in "+forward.File+")") ||
		!strings.Contains(forward.Text, "\nTAIL\n") {
		t.Fatal("forward lost omission summary")
	}
}

func mustShellJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestShellOutputUTF8AndHeadTailBoundary(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	command := "/usr/bin/head -c 65535 /dev/zero | /usr/bin/tr '\\000' a; " +
		"printf '\\347'; /bin/sleep 0.25; printf '\\225\\214\\377\\342\\202'"
	job := shellTestRun(t, peer, command)
	event, output := shellTestEnd(t, peer, job.Job)
	if event.State != proto.ShellJobDone || output != strings.Repeat("a", 65535)+"界���" || *event.Bytes != 65541 ||
		event.Tail != "" || event.OmittedBytes != nil {
		t.Fatal("output changed at a read/UTF-8 boundary or raw byte count is wrong")
	}
	// The head budget lands inside a rune. A short overflow tail starts
	// at the rune and therefore contains no duplicate head bytes.
	command = "/usr/bin/head -c 262143 /dev/zero | /usr/bin/tr '\\000' a; printf '\\347\\225\\214X'"
	job = shellTestRun(t, peer, command)
	event, output = shellTestEnd(t, peer, job.Job)
	if output != strings.Repeat("a", 262143) || event.Tail != "界X" ||
		event.OmittedBytes == nil || *event.OmittedBytes != 0 || *event.Bytes != 262147 {
		t.Fatal("tail transition duplicated or split a rune")
	}
	// The tail uses its replaced byte size but counts omissions in raw bytes.
	var capture shellOutput
	raw := strings.Repeat("a", proto.ShellHeadBytes) + "界" + strings.Repeat("\xff", proto.ShellTailBytes)
	capture.read(strings.NewReader(raw))
	snapshot := capture.snapshot()
	if snapshot.tail != strings.Repeat("�", proto.ShellTailBytes/3) ||
		snapshot.omitted != 3+proto.ShellTailBytes-proto.ShellTailBytes/3 || snapshot.bytes != int64(len(raw)) {
		t.Fatal("tail trimming split a rune or counted replacement bytes as original")
	}
}

func TestShellInvalidUTF8DoesNotUseUpRawHeadBudget(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "/usr/bin/head -c 131072 /dev/zero | LC_ALL=C /usr/bin/tr '\\000' '\\377'")
	event, head := shellTestEnd(t, peer, job.Job)
	if head != strings.Repeat("�", 131072) || event.Tail != "" ||
		event.OmittedBytes != nil || *event.Bytes != 131072 {
		t.Fatal("invalid bytes caused premature head truncation")
	}
}

func TestShellTailFitsAfterUTF8Replacement(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "/usr/bin/head -c 262144 /dev/zero | /usr/bin/tr '\\000' a; "+
		"/usr/bin/head -c 137856 /dev/zero | LC_ALL=C /usr/bin/tr '\\000' '\\377'")
	event, head := shellTestEnd(t, peer, job.Job)
	if head != strings.Repeat("a", proto.ShellHeadBytes) || event.Tail != strings.Repeat("�", proto.ShellTailBytes/3) ||
		event.OmittedBytes == nil || *event.OmittedBytes != 137856-proto.ShellTailBytes/3 || *event.Bytes != 400000 {
		t.Fatal("tail exceeded its budget or counted omitted bytes after replacement")
	}
}

func TestShellForwardKeepsAllOutputWhenGapIsZero(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "/usr/bin/head -c 262144 /dev/zero | /usr/bin/tr '\\000' a; "+
		"/usr/bin/head -c 7852 /dev/zero | /usr/bin/tr '\\000' b; printf '\\377界'")
	event, head := shellTestEnd(t, peer, job.Job)
	wantHead := strings.Repeat("a", 262144)
	wantTail := strings.Repeat("b", 7852) + "�界"
	if *event.Bytes != 270000 || event.OmittedBytes == nil || *event.OmittedBytes != 0 ||
		head != wantHead || event.Tail != wantTail {
		t.Fatal("head and tail failed to reconstruct the stream")
	}
	forward := shellTestForward(t, peer, job.Job)
	data, err := os.ReadFile(forward.File)
	if err != nil || string(data) != wantHead+wantTail || !strings.Contains(forward.Text, "full output in "+forward.File) {
		t.Fatalf("gapless forward did not preserve full output, read error = %v", err)
	}
}

func TestShellForwardRemovesOSCAcrossOmittedOutput(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	for _, tc := range []struct{ name, ending string }{{"BEL", "\\007"}, {"ST", "\\033\\134"}} {
		t.Run(tc.name, func(t *testing.T) {
			job := shellTestRun(t, peer, "printf 'BEFORE\\n\\033]0;'; "+
				"/usr/bin/head -c 400000 /dev/zero | /usr/bin/tr '\\000' x; printf '"+tc.ending+"OK'")
			event, _ := shellTestEnd(t, peer, job.Job)
			if event.OmittedBytes == nil || *event.OmittedBytes <= 0 || !strings.HasSuffix(event.Tail, "OK") {
				t.Fatal("fixture did not produce a cross-gap OSC")
			}
			forward := shellTestForward(t, peer, job.Job)
			data, err := os.ReadFile(forward.File)
			want := fmt.Sprintf("BEFORE\n[… %d bytes omitted …]\nOK", *event.OmittedBytes)
			if err != nil || string(data) != want || !strings.HasSuffix(forward.Text, "\nOK\n```") ||
				!strings.Contains(forward.Text, "the output was too long") {
				t.Fatalf("OSC escaped into the forward result, read error = %v", err)
			}
		})
	}
}

func TestShellForwardBusyUntilTerminalNotification(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "/usr/bin/head -c 262144 /dev/zero | LC_ALL=C /usr/bin/tr '\\000' '\\377'")
	event := shellTestEvent(t, peer)
	if event.Job != job.Job || event.State != proto.ShellJobRunning {
		t.Fatal("expected a pending output increment")
	}
	requireCode(t, peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: job.Job}, nil), proto.CodeBusy)
	published := false
	for range shellFinishedLimit {
		short := shellTestRun(t, peer, ":")
		for {
			event := shellTestEvent(t, peer)
			if event.Job == short.Job && event.State == proto.ShellJobDone {
				break
			}
			if event.Job != job.Job {
				t.Fatalf("unexpected job %s", event.Job)
			}
			if event.State == proto.ShellJobDone {
				published = true
				shellTestForward(t, peer, job.Job)
			}
		}
	}
	if !published {
		shellTestEnd(t, peer, job.Job)
		shellTestForward(t, peer, job.Job)
	}
}

func TestShellCancelWhileOutputIsStillBeingPublished(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	job := shellTestRun(t, peer, "(trap '' TERM; printf ready > child-ready; exec /bin/sleep 30) >/dev/null 2>&1 & "+
		"child=$!; while [ ! -f child-ready ]; do /bin/sleep 0.01; done; printf '%s %s\\n' \"$$\" \"$child\"; "+
		"/usr/bin/head -c 262144 /dev/zero | LC_ALL=C /usr/bin/tr '\\000' '\\377'; exit 7")
	event := shellTestEvent(t, peer)
	line, _, found := strings.Cut(event.Output, "\n")
	if !found || event.Job != job.Job || event.State != proto.ShellJobRunning {
		t.Fatal("expected the shell and child PIDs and a pending increment")
	}
	pids := strings.Fields(line)
	if len(pids) != 2 {
		t.Fatalf("expected two PIDs, got %q", line)
	}
	leader, leaderErr := strconv.Atoi(pids[0])
	child, childErr := strconv.Atoi(pids[1])
	if leaderErr != nil || childErr != nil || leader < 2 || child < 2 {
		t.Fatalf("invalid PIDs: %q", line)
	}
	defer func() {
		if session, _, live := gitProcessSession(child); live && session == leader {
			killTestPID(t, pids[1])
		}
	}()
	assertGitPIDGone(t, pids[0])
	if session, _, live := gitProcessSession(child); !live || session != leader {
		t.Fatal("expected a live child in the exited shell's session")
	}
	requireCode(t, peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: job.Job}, nil), proto.CodeBusy)
	if err := peer.call(proto.MethodShellCancel, proto.ShellCancelParams{Job: job.Job}, nil); err != nil {
		t.Fatal(err)
	}
	event, _ = shellTestEnd(t, peer, job.Job)
	if event.State != proto.ShellJobCanceled || event.Exit != nil || event.Reason != "" || event.Signal != "" {
		t.Fatalf("terminal event after pending-output cancel = %+v", event)
	}
	if session, _, live := gitProcessSession(child); live && session == leader {
		t.Fatal("background process was still live when canceled arrived")
	}
	if forward := shellTestForward(t, peer, job.Job); !strings.Contains(forward.Text, "Stopped after ") {
		t.Fatal("forward did not keep the final canceled state")
	}
	requireCode(t, peer.call(proto.MethodShellCancel, proto.ShellCancelParams{Job: job.Job}, nil), proto.CodeNotFound)
}

func TestShellForwardWithOmittedInvisibleOutput(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	for _, fixture := range []struct {
		name, command string
		omitted       int64
	}{
		{"entirely invisible", "/usr/bin/head -c 400000 /dev/zero", 72320},
		{"visible only in the gap", "/usr/bin/head -c 262144 /dev/zero; printf OK; /usr/bin/head -c 65536 /dev/zero", 2},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			job := shellTestRun(t, peer, fixture.command)
			event, _ := shellTestEnd(t, peer, job.Job)
			if event.OmittedBytes == nil || *event.OmittedBytes != fixture.omitted {
				t.Fatalf("omittedBytes = %v, want %d", event.OmittedBytes, fixture.omitted)
			}
			forward := shellTestForward(t, peer, job.Job)
			marker := fmt.Sprintf("[… %d bytes omitted …]", fixture.omitted)
			if forward.File == "" || !strings.Contains(forward.Text, "the output was too long") ||
				!strings.Contains(forward.Text, forward.File) || !strings.HasSuffix(forward.Text, "\n\n"+marker) ||
				strings.Contains(forward.Text, "No output.") {
				t.Fatalf("forward did not describe the gap: %+v", forward)
			}
			data, err := os.ReadFile(forward.File)
			if err != nil || string(data) != marker+"\n" {
				t.Fatalf("output file = %q, error = %v", data, err)
			}
		})
	}
}

type shellTestLogWriter func([]byte) (int, error)

func (w shellTestLogWriter) Write(p []byte) (int, error) { return w(p) }

func TestShellForwardRetentionWaitsForTerminalNotification(t *testing.T) {
	blocked, release := make(chan struct{}), make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	peer, _ := newShellTestPeerWithStderr(t, shellTestEnv(t), t.TempDir(), func(w io.Writer) io.Writer {
		ends := 0
		return shellTestLogWriter(func(p []byte) (int, error) {
			if strings.Contains(string(p), "shell job state=") {
				ends++
				if ends == shellFinishedLimit+1 {
					close(blocked)
					<-release
				}
			}
			return w.Write(p)
		})
	})
	var oldest string
	for i := range shellFinishedLimit {
		job := shellTestRun(t, peer, ":")
		shellTestEnd(t, peer, job.Job)
		if i == 0 {
			oldest = job.Job
		}
	}
	newest := shellTestRun(t, peer, ":")
	select {
	case <-blocked:
	case <-peer.ctx.Done():
		t.Fatal("terminal log did not block")
	}
	requireCode(t, peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: newest.Job}, nil), proto.CodeBusy)
	shellTestForward(t, peer, oldest)
	select {
	case event := <-peer.notifications:
		t.Fatalf("unexpected event with the terminal log blocked: %s", event.method)
	default:
	}
	close(release)
	released = true
	shellTestEnd(t, peer, newest.Job)
	shellTestForward(t, peer, newest.Job)
	requireCode(t, peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: oldest}, nil), proto.CodeNotFound)
	requireCode(t, peer.call(proto.MethodShellCancel, proto.ShellCancelParams{Job: newest.Job}, nil), proto.CodeNotFound)
}

func TestShellOutputFileModeUnderUmask(t *testing.T) {
	env := shellTestEnv(t)
	home, _ := env.homeDir()
	if err := os.MkdirAll(path.Join(home, ".phroura", "shell", "out"), 0700); err != nil {
		t.Fatal(err)
	}
	state := &serveState{cli: &cli{env: env}}
	old := syscall.Umask(0400)
	file, err := state.saveShellOutput("sj_1", "fixture output")
	syscall.Umask(old)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("output file mode = %o", info.Mode().Perm())
	}
	if contents, err := os.ReadFile(file); err != nil || string(contents) != "fixture output" {
		t.Fatalf("forwarded file could not be read: %v", err)
	}
}

func TestShellForwardFencesFileAndCleanup(t *testing.T) {
	env := shellTestEnv(t)
	cwd := path.Join(t.TempDir(), "shell"+strings.Repeat("`", 2)+"cwd")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	peer, _ := newShellTestPeer(t, env, cwd)
	command := "printf 'FAIL\\n'"
	job := shellTestRun(t, peer, command)
	event, _ := shellTestEnd(t, peer, job.Job)
	got := shellTestForward(t, peer, job.Job)
	if got.File != "" || !strings.HasPrefix(got.Text, "I ran this in "+proto.CodeSpan(cwd)+":\n\n```sh\n"+command+"\n```\n\nExit code 0 after ") ||
		!strings.HasSuffix(got.Text, " s. Output:\n\n```text\nFAIL\n```") || event.Exit == nil || *event.Exit != 0 {
		t.Fatalf("short forward = %q", got.Text)
	}
	longTicks := strings.Repeat("`", 5)
	command = "printf '\\033[31m%s\\033[0m\\n' '" + longTicks + "'"
	job = shellTestRun(t, peer, command)
	shellTestEnd(t, peer, job.Job)
	got = shellTestForward(t, peer, job.Job)
	fence := longTicks + "`"
	if !strings.Contains(got.Text, "\n"+fence+"sh\n"+command+"\n"+fence+"\n") ||
		!strings.HasSuffix(got.Text, fence+"text\n"+longTicks+"\n"+fence) {
		t.Fatalf("forward fences = %q", got.Text)
	}
	job = shellTestRun(t, peer, "i=1; while [ \"$i\" -le 230 ]; do printf '\\033[31mline-%03d \\033[0m\\n' \"$i\"; i=$((i + 1)); done")
	shellTestEnd(t, peer, job.Job)
	long := shellTestForward(t, peer, job.Job)
	again := shellTestForward(t, peer, job.Job)
	namePattern := regexp.MustCompile(`^sj_[0-9]+-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{4}\.txt$`)
	if long.File == again.File || !namePattern.MatchString(path.Base(long.File)) || !namePattern.MatchString(path.Base(again.File)) ||
		!strings.Contains(long.Text, "last 200 of 230 lines; full output in "+long.File) ||
		strings.Contains(long.Text, "\nline-030 ") || !strings.Contains(long.Text, "\nline-031 \n") {
		t.Fatal("long forward lost trimming or used an invalid file name")
	}
	file, err := os.ReadFile(long.File)
	if err != nil || !strings.HasPrefix(string(file), "line-001 \n") ||
		!strings.HasSuffix(string(file), "line-230") || strings.ContainsRune(string(file), '\x1b') {
		t.Fatalf("full output was not saved and sanitized: %v", err)
	}
	for _, item := range []struct {
		file string
		mode os.FileMode
	}{{long.File, 0600}, {path.Dir(long.File), 0700}, {path.Dir(path.Dir(long.File)), 0700}} {
		if info, err := os.Stat(item.file); err != nil || info.Mode().Perm() != item.mode {
			t.Fatalf("invalid file permissions: %v", err)
		}
	}
	// Both excerpt limits apply, even to one very long line.
	job = shellTestRun(t, peer, "printf 'x界'; /usr/bin/head -c 16380 /dev/zero | /usr/bin/tr '\\000' x; printf '界\\n'")
	shellTestEnd(t, peer, job.Job)
	got = shellTestForward(t, peer, job.Job)
	excerpt, ok := strings.CutPrefix(strings.Split(got.Text, "\n\n")[3], "```text\n")
	excerpt = strings.TrimSuffix(excerpt, "\n```")
	if !ok || len(excerpt) != shellForwardBytes-1 || !utf8.ValidString(excerpt) || !strings.HasSuffix(excerpt, "界") || got.File == "" {
		t.Fatal("one-line excerpt violated the byte budget")
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(long.File, old, old); err != nil {
		t.Fatal(err)
	}
	outDir := path.Dir(long.File)
	link := path.Join(outDir, "keep-symlink")
	target := path.Join(t.TempDir(), "old-outside-file")
	writeTestFile(t, target, "")
	if err := os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	nested := path.Join(outDir, "keep-directory", "keep-file")
	writeTestFile(t, nested, "")
	if err := os.Chtimes(nested, old, old); err != nil {
		t.Fatal(err)
	}
	home, _ := env.homeDir()
	base, err := os.OpenRoot(path.Join(home, ".phroura"))
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	state := &serveState{cli: &cli{env: env}}
	state.cleanupShellOutput(context.Background(), base)
	if _, err := os.Stat(long.File); !os.IsNotExist(err) {
		t.Fatalf("old output is still present: %v", err)
	}
	for _, keep := range []string{again.File, link, nested, outDir, target} {
		if _, err := os.Lstat(keep); err != nil {
			t.Fatalf("cleanup removed a fresh file, symlink, or directory: %v", err)
		}
	}
}

func TestShellForwardRetainsLastEight(t *testing.T) {
	peer, _ := newShellTestPeer(t, shellTestEnv(t), t.TempDir())
	var jobs []string
	for range shellFinishedLimit + 2 {
		job := shellTestRun(t, peer, ":")
		shellTestEnd(t, peer, job.Job)
		jobs = append(jobs, job.Job)
	}
	for _, job := range jobs[:2] {
		requireCode(t, peer.call(proto.MethodShellForward, proto.ShellForwardParams{Job: job}, nil), proto.CodeNotFound)
	}
	for _, job := range jobs[2:] {
		if got := shellTestForward(t, peer, job); got.File != "" || !strings.HasSuffix(got.Text, " No output.") {
			t.Fatal("retained empty job did not forward as no output")
		}
	}
}
