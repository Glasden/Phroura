//go:build linux

package helper

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func loginEnvFixture(t *testing.T, rc string) (Env, string, string) {
	t.Helper()
	home := t.TempDir()
	shell := path.Join(t.TempDir(), "bash")
	writeTestFile(t, shell, "#!/bin/sh\nexec /bin/bash \"$@\"\n")
	if err := os.Chmod(shell, 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(home, ".bash_profile"), ". \"$HOME/.bashrc\"\n")
	writeTestFile(t, path.Join(home, ".bashrc"), rc+"\n")
	vars := []string{"HOME=" + home, "SHELL=" + shell, "PATH=/usr/bin:/bin", spawnTestHelperEnv + "=1", "PWD=/wrong", "GIT_DIR=/wrong", "GIT_AUTHOR_NAME=Author"}
	e := Env{Environ: func() []string { return append([]string{}, vars...) }, Getenv: func(key string) string {
		for _, kv := range vars {
			k, v, _ := strings.Cut(kv, "=")
			if k == key {
				return v
			}
		}
		return ""
	}, LookPath: exec.LookPath}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return e, exe, home
}
func loginTestValue(env []string, key string) string {
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if k == key {
			return v
		}
	}
	return ""
}
func TestLoginEnvExportsNoiseAndCleaning(t *testing.T) {
	e, exe, _ := loginEnvFixture(t, "printf 'noise\\nBEGIN:forged\\000NOT_ENV=wrong\\000END:forged\\n'; export PHROURA_TEST_EXPORT=from_rc")
	env, source, reason := resolveLoginEnv(context.Background(), e, exe)
	if source != proto.GitEnvLogin || reason != "" || loginTestValue(env, "PHROURA_TEST_EXPORT") != "from_rc" {
		t.Fatalf("source=%s reason=%s rc export absent", source, reason)
	}
	for _, key := range []string{"PWD", "OLDPWD", "SHLVL", "_", gitEnvExe, gitEnvMark, gitEnvResolving, "NOT_ENV"} {
		if loginTestValue(env, key) != "" {
			t.Fatalf("leaked shell variable %s", key)
		}
	}
	if loginTestValue(env, "GIT_AUTHOR_NAME") != "Author" {
		t.Fatal("lost user variable")
	}
}
func TestLoginEnvFallbacksAndBackgroundCleanup(t *testing.T) {
	oldTimeout := loginEnvTimeout
	loginEnvTimeout = 120 * time.Millisecond
	defer func() { loginEnvTimeout = oldTimeout }()
	for _, tc := range []struct{ name, rc, want string }{
		{"timeout", "sleep 30", "timeout"}, {"exit", "exit 0", "no output"},
		{"background", "sleep 30 &\necho $! > \"$HOME/background-pid\"\nexport PHROURA_TEST_EXPORT=background", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, exe, home := loginEnvFixture(t, tc.rc)
			env, source, reason := resolveLoginEnv(context.Background(), e, exe)
			if reason != tc.want {
				t.Fatalf("reason=%s want=%s source=%s", reason, tc.want, source)
			}
			if tc.want != "" && (source != "serve" || loginTestValue(env, "GIT_AUTHOR_NAME") != "Author") {
				t.Fatal("fallback lost serve environment")
			}
			if tc.name == "background" {
				if source != "login" {
					t.Fatal("background held stdout")
				}
				pid := strings.TrimSpace(gitReadFile(t, home, "background-pid"))
				assertGitPIDGone(t, pid)
			}
		})
	}
	t.Run("unknown shell", func(t *testing.T) {
		e, exe, _ := loginEnvFixture(t, "")
		original := e.Getenv
		e.Getenv = func(k string) string {
			if k == "SHELL" {
				return "/usr/bin/nu"
			}
			return original(k)
		}
		_, source, reason := resolveLoginEnv(context.Background(), e, exe)
		if source != "serve" || reason != "unknown shell" {
			t.Fatalf("%s %s", source, reason)
		}
	})
}
func assertGitPIDGone(t *testing.T, pid string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile("/proc/" + pid + "/stat")
		if len(b) == 0 || strings.Contains(string(b), ") Z ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	killTestPID(t, pid)
	t.Fatal("child survived cleanup")
}
func TestLoginEnvOtherShells(t *testing.T) {
	for _, shell := range []string{"zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			executable, err := exec.LookPath(shell)
			if err != nil {
				t.Skip(shell + " unavailable")
			}
			e, exe, home := loginEnvFixture(t, "")
			if shell == "zsh" {
				writeTestFile(t, path.Join(home, ".zshrc"), "export PHROURA_TEST_EXPORT=zsh\n")
			} else {
				writeTestFile(t, path.Join(home, ".config/fish/config.fish"), "set -gx PHROURA_TEST_EXPORT fish\n")
			}
			base := e.Environ()
			base = append(base, "SHELL="+executable)
			e.Environ = func() []string { return base }
			original := e.Getenv
			e.Getenv = func(k string) string {
				if k == "SHELL" {
					return executable
				}
				return original(k)
			}
			env, source, reason := resolveLoginEnv(context.Background(), e, exe)
			if source != "login" || reason != "" || loginTestValue(env, "PHROURA_TEST_EXPORT") != shell {
				t.Fatalf("source=%s reason=%s export missing", source, reason)
			}
		})
	}
}
func TestLoginEnvWriteEnvironment(t *testing.T) {
	removed := []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM", "GIT_PREFIX", "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS", "GIT_QUARANTINE_PATH", "GIT_CONFIG_PARAMETERS"}
	input := []string{"PATH=/bin", "GIT_AUTHOR_NAME=kept", "GIT_SSH_COMMAND=kept", "GIT_EDITOR=wrong", "GIT_SEQUENCE_EDITOR=wrong", "GIT_TERMINAL_PROMPT=1"}
	for _, key := range removed {
		input = append(input, key+"=removed")
	}
	got := gitWriteEnv(input)
	for _, key := range removed {
		if loginTestValue(got, key) != "" {
			t.Fatalf("retained %s", key)
		}
	}
	for key, want := range map[string]string{"GIT_AUTHOR_NAME": "kept", "GIT_SSH_COMMAND": "kept", "GIT_TERMINAL_PROMPT": "0", "GIT_EDITOR": ":", "GIT_SEQUENCE_EDITOR": ":"} {
		if loginTestValue(got, key) != want {
			t.Fatalf("wrong %s", key)
		}
	}
}
func TestLoginEnvCachingAndCancellation(t *testing.T) {
	e, _, home := loginEnvFixture(t, "echo probe >> \"$HOME/count\"\nexport PHROURA_TEST_EXPORT=cached")
	s := &serveState{cli: &cli{env: e, stderr: &syncWriter{w: io.Discard}}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			env, source, ok := s.gitEnvironment(ctx, ctx)
			if !ok || source != "login" || loginTestValue(env, "PHROURA_TEST_EXPORT") != "cached" {
				t.Error("cached environment unavailable")
			}
		}()
	}
	wg.Wait()
	s.workers.Wait()
	if got := gitReadFile(t, home, "count"); got != "probe\n" {
		t.Fatal("resolved more than once")
	}
	e, exe, _ := loginEnvFixture(t, "sleep 30")
	short, cancelShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelShort()
	start := time.Now()
	_, _, reason := resolveLoginEnv(short, e, exe)
	if reason != "canceled" || time.Since(start) > time.Second {
		t.Fatalf("cancel reason=%s", reason)
	}
}
func TestLoginEnvHiddenCommandAndBoundedParser(t *testing.T) {
	var output bytes.Buffer
	e := Env{Getenv: func(key string) string {
		if key == gitEnvMark {
			return "test"
		}
		return ""
	}, Environ: func() []string { return []string{"A=b", "MULTI=line1\nline2"} }}
	if code := Run(e, []string{gitEnvCommand}, &output, io.Discard); code != 0 {
		t.Fatal(code)
	}
	got := readLoginEnv(bytes.NewReader(output.Bytes()), "test")
	if loginTestValue(got, "A") != "b" || loginTestValue(got, "MULTI") != "line1\nline2" {
		t.Fatal("hidden command framing")
	}
	if readLoginEnv(strings.NewReader(strings.Repeat("x", (1<<20)+1)), "test") != nil {
		t.Fatal("accepted oversized output")
	}
	// The parser must find delimiters split at any byte, without waiting for EOF.
	data := output.Bytes()
	for chunk := 1; chunk < 32; chunk++ {
		got = readLoginEnv(&loginChunkReader{data: data, chunk: chunk}, "test")
		if loginTestValue(got, "A") != "b" {
			t.Fatalf("chunk=%d", chunk)
		}
	}
}

type loginChunkReader struct {
	data  []byte
	chunk int
}

func (r *loginChunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.chunk, len(r.data))
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func TestGitWriteExecutableUsesJobPath(t *testing.T) {
	dir := t.TempDir()
	exe := path.Join(dir, "git")
	writeTestFile(t, exe, "#!/bin/sh\nexit 0\n")
	os.Chmod(exe, 0700)
	if gitWriteExecutable([]string{"PATH=" + dir}, "/fallback") != exe {
		t.Fatal("ignored login PATH")
	}
	if gitWriteExecutable([]string{"PATH=/missing"}, "/fallback") != "/fallback" {
		t.Fatal("lost fallback")
	}
	// The job runs in the repository; "." or "" there means a file the
	// repository provides.
	if gitWriteExecutable([]string{"PATH=.::bin"}, "/fallback") != "/fallback" {
		t.Fatal("resolved a relative login PATH entry")
	}
	// A selected executable must not accidentally be resolved against serve PATH.
	output := &gitTail{}
	code, ran, err := gitWriteProcess(context.Background(), exe, dir, []string{}, []string{"--version"}, "", output)
	if err != nil || !ran || code != 0 {
		t.Fatal("custom git did not run")
	}
}
func TestGitTailUTF8(t *testing.T) {
	for _, input := range []string{strings.Repeat("中", 30000), strings.Repeat("\xff", 70000), strings.Repeat("x", 70000) + "\xffend", strings.Repeat("\x80", 70000)} {
		out := &gitTail{}
		fmt.Fprint(out, input)
		got, truncated := out.result()
		if len(got) > proto.MaxGitJobOutput || !truncated || !utf8.ValidString(got) {
			t.Fatal("invalid bounded output")
		}
	}
}
