//go:build unix

package delegation

import (
	"context"
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunChecksPassFail(t *testing.T) {
	checks := RunChecks(context.Background(), t.TempDir(), []string{"printf 'pass\\n'", "printf 'failure\\n' >&2; exit 3", "printf '%s' \"$DELEGATION_TEST\""}, CheckOptions{Env: append(os.Environ(), "DELEGATION_TEST=after-failure")})
	if len(checks) != 3 || checks[0].Exit != 0 || checks[0].Tail != "pass" || checks[1].Exit != 3 || checks[1].Tail != "failure" || checks[2].Tail != "after-failure" || checks[2].Exit != 0 {
		t.Fatalf("checks=%+v", checks)
	}
	if got := RunChecks(context.Background(), t.TempDir(), nil, CheckOptions{}); got == nil || len(got) != 0 {
		t.Fatalf("empty=%v", got)
	}
}

func TestRunChecksTimeoutKillsGroup(t *testing.T) {
	dir := t.TempDir()
	result := RunChecks(context.Background(), dir, []string{"sleep 30 & echo $! > child; wait"}, CheckOptions{Timeout: 200 * time.Millisecond})
	if len(result) != 1 || !result[0].TimedOut || result[0].Exit != -1 || result[0].Seconds < 0.1 || result[0].Seconds > 2 {
		t.Fatalf("timeout=%+v", result)
	}
	assertChildGone(t, path.Join(dir, "child"))
}

func assertChildGone(t *testing.T, filename string) {
	t.Helper()
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		err := syscall.Kill(pid, 0)
		// A killed child can remain a zombie until the host's init reaps it.
		stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		end := strings.LastIndexByte(string(stat), ')')
		zombie := end >= 0 && strings.HasPrefix(string(stat)[end+1:], " Z ")
		if err == syscall.ESRCH || zombie {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child %d still alive: %v %s", pid, err, stat)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRunChecksBackgroundPipe(t *testing.T) {
	dir := t.TempDir()
	start := time.Now()
	result := RunChecks(context.Background(), dir, []string{"sleep 30 & echo $! > child; echo parent-exited"}, CheckOptions{Timeout: 10 * time.Second})
	if len(result) != 1 || result[0].Exit != 0 || result[0].TimedOut || result[0].Tail != "parent-exited" || time.Since(start) > 3*time.Second {
		t.Fatalf("background=%+v duration=%v", result, time.Since(start))
	}
	assertChildGone(t, path.Join(dir, "child"))
}

func TestRunChecksTailLimits(t *testing.T) {
	command := `i=0; while [ "$i" -lt 80 ]; do printf 'line %s\n' "$i"; i=$((i+1)); done; printf '\001\t  preserved  \342\200\256text\302\205\n'; i=0; while [ "$i" -lt 2000 ]; do printf x; i=$((i+1)); done`
	result := RunChecks(context.Background(), t.TempDir(), []string{command}, CheckOptions{})
	if result[0].Exit != 0 {
		t.Fatalf("tail check=%+v", result)
	}
	lines := strings.Split(result[0].Tail, "\n")
	if len(lines) != 40 || lines[0] != "line 42" || lines[38] != "      preserved  text" || len(lines[39]) != 400 {
		t.Fatalf("tail lines=%d first=%q penultimate=%q lastBytes=%d", len(lines), lines[0], lines[len(lines)-2], len(lines[len(lines)-1]))
	}
	for _, line := range lines {
		if len(line) > 400 {
			t.Fatal("unbounded line")
		}
	}
	b := &tailBuffer{}
	for i := 0; i < 1000; i++ {
		b.Write([]byte(strings.Repeat("z", 10000) + "\n"))
	}
	if len(b.lines) != 40 || len(b.current) > 400 || len(b.String()) > 40*401 {
		t.Fatal("unbounded tail storage")
	}
}

func TestRunChecksLockSerialization(t *testing.T) {
	dir := t.TempDir()
	cmd := `if ! mkdir active; then echo overlap; exit 9; fi; echo started >> starts; sleep 0.3; rmdir active`
	done := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		go func() {
			r := RunChecks(context.Background(), dir, []string{cmd}, CheckOptions{LockPath: dir})
			if len(r) != 1 || r[0].Exit != 0 {
				t.Errorf("serialized=%+v", r)
			}
			done <- true
		}()
	}
	<-done
	<-done
	data, err := os.ReadFile(path.Join(dir, "starts"))
	if err != nil || string(data) != "started\nstarted\n" {
		t.Fatalf("runs=%q err=%v", data, err)
	}
}

func TestRunChecksLockCancellation(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := lockFile(f, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	result := RunChecks(ctx, dir, []string{"touch should-not-exist"}, CheckOptions{LockPath: dir})
	if len(result) != 1 || result[0].Exit != -1 || time.Since(start) > time.Second {
		t.Fatalf("cancel=%+v", result)
	}
	if _, err := os.Stat(path.Join(dir, "should-not-exist")); !os.IsNotExist(err) {
		t.Fatalf("command ran while locked: %v", err)
	}
}

func TestRunChecksWithoutCommandsSkipsLock(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := lockFile(f, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	result := RunChecks(ctx, dir, nil, CheckOptions{LockPath: dir})
	if result == nil || len(result) != 0 || time.Since(start) > time.Second {
		t.Fatalf("no checks waited for the lock: %+v after %v", result, time.Since(start))
	}
}

func TestSanitizeTailExpandsTabs(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"a\tb", "a    b"}, {strings.Repeat("x", 399) + "\tend", strings.Repeat("x", 399) + " "},
		{strings.Repeat("\t", 101), strings.Repeat(" ", 400)},
		{"a\x00\x1b\u202e\tb", "a    b"},
	} {
		if got := sanitizeTail(tt.in); got != tt.want {
			t.Errorf("sanitized=%q want=%q", got, tt.want)
		}
	}
}
