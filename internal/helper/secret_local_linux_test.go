package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func secretCLIEnv(t *testing.T) (Env, string) {
	t.Helper()
	e := testMethodEnv(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	e.LookPath = func(name string) (string, error) {
		if name == self {
			return self, nil
		}
		return "", exec.ErrNotFound
	}
	e.Environ = func() []string { return []string{"PHROURA_SECRET_CHILD=print"} }
	return e, self
}
func putCLISecret(t *testing.T, e Env, scope, name, value string, ttl int) string {
	t.Helper()
	r, err := testSecretState(e).storeSecret(proto.SecretStoreParams{Scope: scope, Name: name, Value: value, TTL: ttl})
	if err != nil {
		t.Fatal("store fixture failed")
	}
	return r.(proto.SecretStoreResult).Path
}
func secretChildArgs(self string) []string {
	return []string{self, "-test.run=^TestSecretChildProcess$"}
}
func TestSecretChildProcess(t *testing.T) {
	switch os.Getenv("PHROURA_SECRET_CHILD") {
	case "print":
		fmt.Fprint(os.Stdout, "out:"+os.Getenv("KEY"))
		fmt.Fprint(os.Stderr, "err:"+os.Getenv("KEY"))
		os.Exit(23)
	case "signal":
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGTERM)
		if os.WriteFile(os.Getenv("PHROURA_SECRET_READY"), nil, 0600) != nil {
			os.Exit(90)
		}
		<-signals
		os.Exit(42)
	}
}
func TestSecretLocalRunScopeAndNoTmux(t *testing.T) {
	e, self := secretCLIEnv(t)
	const sentinel = "FAKE_SECRET_RUN_VALUE"
	putCLISecret(t, e, "global", "KEY", sentinel, 60)
	run := func(flags ...string) (int, string, string) {
		args := append([]string{"secret", "run", "KEY"}, flags...)
		args = append(args, "--")
		args = append(args, secretChildArgs(self)...)
		return runCLI(t, e, args...)
	}
	code, out, stderr := run()
	if code != 23 || strings.Contains(out+stderr, sentinel) || !strings.Contains(out, "[REDACTED:KEY]") || !strings.Contains(stderr, "[REDACTED:KEY]") {
		t.Fatal("offline run, exit code or redaction failed")
	}
	code, out, stderr = run("--no-redact")
	if code != 23 || !strings.Contains(out+stderr, sentinel) {
		t.Fatal("explicit no-redact failed")
	}
	putCLISecret(t, e, "session", "KEY", "SECOND_PRIVATE_VALUE", 60)
	code, _, stderr = run()
	if code != 2 || !strings.Contains(stderr, "ambiguous") {
		t.Fatal("failed tmux must detect ambiguity")
	}
	code, _, _ = run("--scope", "global")
	if code != 23 {
		t.Fatal("explicit scope did not win")
	}
	code, _, _ = run("--scope", "missing")
	if code != 6 {
		t.Fatal("missing explicit scope fell back")
	}
	// A successful tmux query chooses the current session before global.
	tool := path.Join(t.TempDir(), "tmux")
	if os.WriteFile(tool, []byte("#!/bin/sh\nprintf session"), 0700) != nil {
		t.Fatal("fake tmux")
	}
	e.Getenv = func(name string) string {
		if name == "TMUX_PANE" {
			return "%1"
		}
		return ""
	}
	e.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return tool, nil
		}
		if name == self {
			return self, nil
		}
		return "", exec.ErrNotFound
	}
	code, out, stderr = run("--no-redact")
	if code != 23 || !strings.Contains(out+stderr, "SECOND_PRIVATE_VALUE") {
		t.Fatal("session scope not selected")
	}
	_, err := testSecretState(e).deleteSecret(proto.SecretDeleteParams{Scope: "session", Name: "KEY"})
	if err != nil {
		t.Fatal(err)
	}
	code, out, stderr = run("--no-redact")
	if code != 23 || !strings.Contains(out+stderr, sentinel) {
		t.Fatal("global fallback")
	}
}
func TestSecretLocalMetadataExpiryAndDirectoryValidation(t *testing.T) {
	e, _ := secretCLIEnv(t)
	now := time.Now().UTC()
	e.Now = func() time.Time { return now }
	const sentinel = "FAKE_PRIVATE_VALUE_METADATA"
	file := putCLISecret(t, e, "global", "KEY", sentinel, 60)
	for _, args := range [][]string{{"secret", "list"}, {"secret", "list", "--json"}, {"secret", "path", "KEY"}} {
		code, out, stderr := runCLI(t, e, args...)
		if code != 0 || strings.Contains(out+stderr, sentinel) {
			t.Fatal("unsafe metadata output")
		}
	}
	code, out, _ := runCLI(t, e, "secret", "path", "KEY")
	if code != 0 || strings.TrimSpace(out) != file {
		t.Fatal("wrong path")
	}
	now = now.Add(61 * time.Second)
	code, _, _ = runCLI(t, e, "secret", "path", "KEY")
	if code != 6 {
		t.Fatal("expired secret available")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("expired value not deleted")
	}
	now = now.Add(time.Minute)
	putCLISecret(t, e, "global", "KEY", sentinel, 60)
	code, _, _ = runCLI(t, e, "secret", "rm", "KEY")
	if code != 0 {
		t.Fatal("rm failed")
	}
	code, _, _ = runCLI(t, e, "secret", "path", "KEY")
	if code != 6 {
		t.Fatal("removed value available")
	}
	for _, mode := range []string{"mode", "symlink", "owner"} {
		t.Run(mode, func(t *testing.T) {
			env, _ := secretCLIEnv(t)
			dir := env.shmDir()
			if mode == "symlink" {
				if os.Symlink(t.TempDir(), dir) != nil {
					t.Fatal("symlink")
				}
			} else {
				if os.Mkdir(dir, 0700) != nil {
					t.Fatal("mkdir")
				}
				if mode == "mode" {
					os.Chmod(dir, 0755)
				} else {
					env.Getuid = func() int { return os.Getuid() + 1 }
					if os.Rename(dir, env.shmDir()) != nil {
						t.Fatal("rename fixture")
					}
				}
			}
			for _, args := range [][]string{{"secret", "list"}, {"secret", "path", "KEY"}, {"secret", "rm", "KEY"}} {
				code, _, stderr := runCLI(t, env, args...)
				if code != 1 || !strings.Contains(stderr, "secret storage validation") {
					t.Fatal("unsafe shm accepted")
				}
			}
		})
	}
}
func TestSecretRedactionAcrossReads(t *testing.T) {
	const value = "SENSITIVE_123456"
	for _, step := range []int{1, 2, 6, 14, 15, 16, 4096} {
		var output bytes.Buffer
		r := newSecretRedactor(&output, map[string]string{"KEY": value, "SHORT": "short", "LONG": value + "_suffix"})
		input := strings.Repeat("x", 4090) + value + " " + value + "_suffix short " + value
		for i := 0; i < len(input); i += step {
			if _, err := r.Write([]byte(input[i:min(i+step, len(input))])); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Flush(); err != nil {
			t.Fatal(err)
		}
		expected := strings.Repeat("x", 4090) + "[REDACTED:KEY] [REDACTED:LONG] short [REDACTED:KEY]"
		// A shorter complete value is emitted immediately even when it is a
		// prefix of another secret that may arrive in a later write.
		shortFirst := strings.Repeat("x", 4090) + "[REDACTED:KEY] [REDACTED:KEY]_suffix short [REDACTED:KEY]"
		if output.String() != expected && output.String() != shortFirst {
			t.Fatal("split or overlapping value escaped redaction")
		}
	}
}
func TestSecretSignalProcess(t *testing.T) {
	if os.Getenv("PHROURA_SECRET_SIGNAL") == "outer" {
		e := osEnv()
		e.ShmRoot = os.Getenv("PHROURA_SECRET_ROOT")
		os.Exit(Run(e, append([]string{"secret", "run", "KEY", "--"}, secretChildArgs(os.Args[0])...), os.Stdout, os.Stderr))
	}
	e, self := secretCLIEnv(t)
	putCLISecret(t, e, "global", "KEY", "signal-value", 60)
	ready := path.Join(t.TempDir(), "ready")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestSecretSignalProcess$")
	cmd.Env = []string{"PHROURA_SECRET_SIGNAL=outer", "PHROURA_SECRET_ROOT=" + e.ShmRoot, "PHROURA_SECRET_CHILD=signal", "PHROURA_SECRET_READY=" + ready}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("child never became ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 42 {
		t.Fatal("signal was not forwarded or child exit code was lost")
	}
}

func TestSecretRunExpiredMissingAndPathSymlink(t *testing.T) {
	e, self := secretCLIEnv(t)
	now := time.Now().UTC()
	e.Now = func() time.Time { return now }
	file := putCLISecret(t, e, "global", "KEY", "private-value", 60)
	now = now.Add(time.Minute)
	args := append([]string{"secret", "run", "KEY", "--"}, secretChildArgs(self)...)
	code, _, _ := runCLI(t, e, args...)
	if code != 6 {
		t.Fatal("expired run did not return not_found")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("expired run retained value")
	}
	putCLISecret(t, e, "global", "KEY", "private-value", 60)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	target := path.Join(t.TempDir(), "unrelated")
	if os.WriteFile(target, []byte("do-not-read"), 0600) != nil || os.Symlink(target, file) != nil {
		t.Fatal("symlink fixture")
	}
	code, out, stderr := runCLI(t, e, args...)
	if code == 0 || code == 23 || strings.Contains(out+stderr, "do-not-read") {
		t.Fatal("secret value symlink followed")
	}
}

func TestSecretValueReplacementAfterMetadataScan(t *testing.T) {
	e, _ := secretCLIEnv(t)
	file := putCLISecret(t, e, "global", "KEY", "private-value", 60)
	s := testSecretState(e)
	raw, err := s.listSecrets()
	if err != nil {
		t.Fatal(err)
	}
	metadata := raw.(proto.SecretListResult).Secrets[0]
	target := path.Join(t.TempDir(), "outside")
	const sentinel = "OUTSIDE_VALUE_MUST_NOT_BE_READ"
	if err := os.WriteFile(target, []byte(sentinel), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
	value, err := s.readSecret(metadata, true)
	requireCode(t, err, proto.CodeInternalError)
	if value != "" || strings.Contains(err.Error(), sentinel) {
		t.Fatal("replacement symlink exposed outside contents")
	}
}

func TestSecretMissingValueAndNonRegularValue(t *testing.T) {
	for _, mode := range []string{"missing", "symlink", "directory", "fifo"} {
		t.Run(mode, func(t *testing.T) {
			e, self := secretCLIEnv(t)
			file := putCLISecret(t, e, "global", "KEY", "private-value", 60)
			s := testSecretState(e)
			raw, err := s.listSecrets()
			if err != nil {
				t.Fatal(err)
			}
			metadata := raw.(proto.SecretListResult).Secrets[0]
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "symlink":
				if err := os.Symlink(path.Join(t.TempDir(), "absent"), file); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := syscall.Mkfifo(file, 0600); err != nil {
					t.Fatal(err)
				}
			}
			value, err := s.readSecret(metadata, true)
			code := proto.CodeInternalError
			exit := 1
			if mode == "missing" {
				code = proto.CodeNotFound
				exit = 6
			}
			requireCode(t, err, code)
			if value != "" {
				t.Fatal("invalid value read")
			}
			if mode == "missing" {
				if _, err := os.Lstat(file + ".meta.json"); !os.IsNotExist(err) {
					t.Fatal("orphan metadata retained")
				}
				// Recreate just metadata so the list path, independently, must clean it.
				metadataJSON, _ := json.Marshal(metadata)
				if err := os.WriteFile(file+".meta.json", metadataJSON, 0600); err != nil {
					t.Fatal(err)
				}
			}
			raw, err = s.listSecrets()
			if mode == "missing" {
				if err != nil || len(raw.(proto.SecretListResult).Secrets) != 0 {
					t.Fatal("list returned orphan value")
				}
				if _, err := os.Lstat(file + ".meta.json"); !os.IsNotExist(err) {
					t.Fatal("list retained orphan metadata")
				}
			} else {
				requireCode(t, err, proto.CodeInternalError)
			}
			commands := [][]string{{"secret", "path", "KEY"}, append([]string{"secret", "run", "KEY", "--"}, secretChildArgs(self)...)}
			for _, args := range commands {
				got, _, _ := runCLI(t, e, args...)
				if got != exit {
					t.Fatalf("%s: exit %d, want %d", args[1], got, exit)
				}
			}
		})
	}
}

func TestSecretRedactionEmitsPromptsImmediately(t *testing.T) {
	const prompt = "READY: enter response\n"
	value := strings.Repeat("S", 128)
	var output bytes.Buffer
	r := newSecretRedactor(&output, map[string]string{"KEY": value})
	if _, err := r.Write([]byte(prompt)); err != nil {
		t.Fatal(err)
	}
	if output.String() != prompt {
		t.Fatal("non-secret prompt buffered")
	}
	if _, err := r.Write([]byte("prefix " + value[:50])); err != nil {
		t.Fatal(err)
	}
	if output.String() != prompt+"prefix " {
		t.Fatal("possible secret prefix emitted")
	}
	if _, err := r.Write([]byte(value[50:] + " end")); err != nil {
		t.Fatal(err)
	}
	if output.String() != prompt+"prefix [REDACTED:KEY] end" {
		t.Fatal("split secret not replaced immediately")
	}
	if _, err := r.Write([]byte(" " + value[:10])); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	if output.String() != prompt+"prefix [REDACTED:KEY] end "+value[:10] {
		t.Fatal("incomplete prefix not flushed at close")
	}
}

func TestSecretRedactionEmitsCompleteValueBeforeLongerPrefix(t *testing.T) {
	var output bytes.Buffer
	r := newSecretRedactor(&output, map[string]string{"SHORT": "abcdef", "LONG": "abcdef012345"})
	if _, err := r.Write([]byte("abcdef")); err != nil {
		t.Fatal(err)
	}
	if output.String() != "[REDACTED:SHORT]" {
		t.Fatal("complete secret buffered as a longer prefix")
	}
	if _, err := r.Write([]byte(" plain abc")); err != nil {
		t.Fatal(err)
	}
	if output.String() != "[REDACTED:SHORT] plain " {
		t.Fatal("possible prefix not retained")
	}
	if _, err := r.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if output.String() != "[REDACTED:SHORT] plain abcx" {
		t.Fatal("nonmatching continuation remained buffered")
	}
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
}
