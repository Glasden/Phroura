package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func testSecretState(e Env) *serveState {
	return &serveState{cli: &cli{env: e, stderr: &syncWriter{w: io.Discard}}}
}
func TestIndependentStatesSerializeSecrets(t *testing.T) {
	e := testMethodEnv(t)
	a, b := testSecretState(e), testSecretState(e)
	errors := make(chan error, 2)
	var wg sync.WaitGroup
	for _, s := range []*serveState{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				if _, err := s.storeSecret(proto.SecretStoreParams{Scope: "global", Name: "KEY", Value: "sentinel"}); err != nil {
					errors <- err
					return
				}
				if _, err := s.deleteSecret(proto.SecretDeleteParams{Scope: "global", Name: "KEY"}); err != nil {
					errors <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	root, err := a.secretRoot(false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	dir, err := a.secretScope(root, "global", false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	entries, err := os.ReadDir(fdPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") {
			t.Fatal("temporary file remains")
		}
		if !strings.HasSuffix(entry.Name(), ".meta.json") {
			if _, err := readMetadata(dir, entry.Name()+".meta.json"); err != nil {
				t.Fatal("value has no metadata")
			}
		}
	}
}
func TestSecretFlockProcess(t *testing.T) {
	if root := os.Getenv("PHROURA_TEST_FLOCK_ROOT"); root != "" {
		e := Env{Getuid: os.Getuid, ShmRoot: root, Getenv: mapEnv(map[string]string{"HOME": os.Getenv("HOME")})}
		if err := os.WriteFile(os.Getenv("PHROURA_TEST_FLOCK_READY"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := testSecretState(e).storeSecret(proto.SecretStoreParams{Scope: "global", Name: "CHILD", Value: "sentinel"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	e := testMethodEnv(t)
	s := testSecretState(e)
	if _, err := s.storeSecret(proto.SecretStoreParams{Scope: "global", Name: "PARENT", Value: "sentinel"}); err != nil {
		t.Fatal(err)
	}
	root, err := s.secretRoot(false)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ready := path.Join(t.TempDir(), "ready")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSecretFlockProcess$")
	cmd.Env = []string{"HOME=" + e.getenv("HOME"), "PHROURA_TEST_FLOCK_ROOT=" + e.ShmRoot, "PHROURA_TEST_FLOCK_READY=" + ready}
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Lstat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not reach lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("child bypassed flock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	root.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("child failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("flock did not release")
	}
	if _, err := os.Lstat(path.Join(e.shmDir(), "secrets/global/CHILD")); err != nil {
		t.Fatal("child did not store after lock release")
	}
}
func TestCleanupRemovesOrphansAndTemporaryFiles(t *testing.T) {
	e := testMethodEnv(t)
	s := testSecretState(e)
	r, err := s.storeSecret(proto.SecretStoreParams{Scope: "global", Name: "LIVE", Value: "sentinel"})
	if err != nil {
		t.Fatal(err)
	}
	dir := path.Dir(r.(proto.SecretStoreResult).Path)
	for _, name := range []string{"ORPHAN", "BROKEN", ".tmp-abandoned"} {
		writeTestFile(t, path.Join(dir, name), "sentinel")
	}
	writeTestFile(t, path.Join(dir, "BROKEN.meta.json"), "{")
	s.cleanupSecrets(nil)
	for _, name := range []string{"ORPHAN", "BROKEN", "BROKEN.meta.json", ".tmp-abandoned"} {
		if _, err := os.Lstat(path.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("orphan remains: %s", name)
		}
	}
	if _, err := os.Lstat(path.Join(dir, "LIVE")); err != nil {
		t.Fatal("live value removed")
	}
}
func TestScopeDeleteCorruptMetadata(t *testing.T) {
	e := testMethodEnv(t)
	s := testSecretState(e)
	r, err := s.storeSecret(proto.SecretStoreParams{Scope: "global", Name: "LIVE", Value: "sentinel"})
	if err != nil {
		t.Fatal(err)
	}
	dir := path.Dir(r.(proto.SecretStoreResult).Path)
	for _, name := range []string{"BROKEN", "FOREIGN"} {
		writeTestFile(t, path.Join(dir, name), "sentinel")
	}
	writeTestFile(t, path.Join(dir, "BROKEN.meta.json"), "{")
	b, _ := json.Marshal(proto.SecretMetadata{Scope: "another", Name: "FOREIGN"})
	writeTestFile(t, path.Join(dir, "FOREIGN.meta.json"), string(b))
	result, err := s.deleteSecret(proto.SecretDeleteParams{Scope: "global"})
	if err != nil || result.(proto.SecretDeleteResult).Deleted != 2 {
		t.Fatalf("delete=%+v %v", result, err)
	}
	for _, name := range []string{"LIVE", "BROKEN", "BROKEN.meta.json"} {
		if _, err := os.Lstat(path.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal("corrupt entry retained")
		}
	}
	if _, err := os.Lstat(path.Join(dir, "FOREIGN")); err != nil {
		t.Fatal("foreign scope entry removed")
	}
}
func TestLogRejectsSpecialFiles(t *testing.T) {
	for _, kind := range []string{"symlink", "fifo", "mode", "directory", "parent-link", "backup-link"} {
		t.Run(kind, func(t *testing.T) {
			e := testMethodEnv(t)
			s := testSecretState(e)
			logDir := path.Join(e.getenv("HOME"), ".phroura/logs")
			os.MkdirAll(logDir, 0700)
			name := path.Join(logDir, "serve.log")
			outside := path.Join(t.TempDir(), "outside")
			writeTestFile(t, outside, "untouched")
			switch kind {
			case "symlink":
				os.Symlink(outside, name)
			case "fifo":
				if err := syscall.Mkfifo(name, 0600); err != nil {
					t.Fatal(err)
				}
			case "mode":
				writeTestFile(t, name, "untouched")
				os.Chmod(name, 0644)
			case "directory":
				os.Mkdir(name, 0700)
			case "parent-link":
				os.Remove(logDir)
				os.Symlink(path.Dir(outside), logDir)
			case "backup-link":
				writeTestFile(t, name, strings.Repeat("x", maxServeLogSize+1))
				os.Symlink(outside, name+".1")
			}
			done := make(chan struct{})
			go func() { s.diagnostic("tmux snapshot failed"); close(done) }()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("log open blocked")
			}
			b, err := os.ReadFile(outside)
			if err != nil || string(b) != "untouched" {
				t.Fatal("log followed a symbolic link")
			}
			if kind == "mode" {
				b, _ := os.ReadFile(name)
				if string(b) != "untouched" {
					t.Fatal("wrote into an unsafe log")
				}
			}
		})
	}
}
func TestCleanupKeepsRecentEmptyDirectories(t *testing.T) {
	e := testMethodEnv(t)
	s := testSecretState(e)
	base := path.Join(e.getenv("HOME"), ".phroura/uploads")
	old := time.Now().Add(-8 * 24 * time.Hour)
	for _, name := range []string{"old", "recent", "recent-with-old-file"} {
		if err := os.MkdirAll(path.Join(base, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := path.Join(base, "recent-with-old-file/file")
	writeTestFile(t, file, "old")
	os.Chtimes(file, old, old)
	os.Chtimes(path.Join(base, "old"), old, old)
	s.cleanup(context.Background())
	if _, err := os.Lstat(path.Join(base, "old")); !os.IsNotExist(err) {
		t.Fatal("old empty directory remains")
	}
	for _, name := range []string{"recent", "recent-with-old-file"} {
		if _, err := os.Lstat(path.Join(base, name)); err != nil {
			t.Fatalf("recent directory removed: %s", name)
		}
	}
}

func TestCleanupPinsOpenedDirectories(t *testing.T) {
	base := t.TempDir()
	original := path.Join(base, "day")
	old := time.Now().Add(-8 * 24 * time.Hour)
	writeTestFile(t, path.Join(original, "old"), "old")
	os.Chtimes(path.Join(original, "old"), old, old)
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	child, err := openCleanupRoot(root, "day")
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	moved := path.Join(t.TempDir(), "moved")
	if err := os.Rename(original, moved); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeTestFile(t, path.Join(outside, "old"), "keep")
	os.Chtimes(path.Join(outside, "old"), old, old)
	if err := os.Symlink(outside, original); err != nil {
		t.Fatal(err)
	}
	cleanupOldRoot(context.Background(), child, time.Now().Add(-7*24*time.Hour))
	if _, err := os.Lstat(path.Join(outside, "old")); err != nil {
		t.Fatal("cleanup followed replacement symlink")
	}
	if _, err := os.Lstat(path.Join(moved, "old")); !os.IsNotExist(err) {
		t.Fatal("cleanup lost the pinned directory")
	}
	if _, err := openCleanupRoot(root, "day"); err == nil {
		t.Fatal("symlink opened as cleanup directory")
	}
}
