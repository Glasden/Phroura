package helper

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestSecretLifecycleAndPrivacy(t *testing.T) {
	e := testMethodEnv(t)
	p := newServePeer(t, e)
	p.hello(t)
	sentinel := "sentinel-private-123456"
	params := proto.SecretStoreParams{Scope: "global", Name: "API_KEY", Value: sentinel, Why: "test", TTL: 60}
	var stored proto.SecretStoreResult
	if err := p.call(proto.MethodSecretStore, params, &stored); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(stored.Path)
	if err != nil || string(b) != sentinel {
		t.Fatal("secret not stored")
	}
	for _, name := range []string{e.shmDir(), path.Join(e.shmDir(), "secrets"), path.Dir(stored.Path)} {
		info, err := os.Lstat(name)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Fatalf("directory mode: %v", err)
		}
	}
	for _, name := range []string{stored.Path, stored.Path + ".meta.json"} {
		info, err := os.Lstat(name)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("file mode: %v", err)
		}
	}
	params.Value = "replacement"
	if err := p.call(proto.MethodSecretStore, params, nil); err != nil {
		t.Fatal(err)
	}
	var list proto.SecretListResult
	if err := p.call(proto.MethodSecretList, nil, &list); err != nil || len(list.Secrets) != 1 || list.Secrets[0].Why != "test" {
		t.Fatalf("list=%+v %v", list, err)
	}
	encoded, _ := json.Marshal(list)
	if strings.Contains(string(encoded), sentinel) || strings.Contains(string(encoded), "replacement") {
		t.Fatal("list leaked value")
	}
	// Invalid fields and invalid types must not quote sensitive request content.
	for _, invalid := range []any{map[string]any{"scope": "global", "name": "API_KEY", "value": map[string]any{sentinel: 1}}, map[string]any{sentinel: 1, "ttl": "bad"}, proto.SecretStoreParams{Scope: "global", Name: "API_KEY", Value: sentinel + "\x00"}} {
		err := p.call(proto.MethodSecretStore, invalid, nil)
		requireCode(t, err, proto.CodeInvalidParams)
		if strings.Contains(err.Error(), sentinel) {
			t.Fatal("error leaked value")
		}
	}
	var deleted proto.SecretDeleteResult
	if err := p.call(proto.MethodSecretDelete, proto.SecretDeleteParams{Scope: "global", Name: "API_KEY"}, &deleted); err != nil || deleted.Deleted != 1 {
		t.Fatalf("delete=%+v %v", deleted, err)
	}
	if _, err := os.Lstat(stored.Path); !os.IsNotExist(err) {
		t.Fatal("value remains")
	}
	// Produce a fixed diagnostic in serve.log, then scan both log sinks.
	if err := os.Chmod(path.Join(e.shmDir(), "secrets"), 0755); err != nil {
		t.Fatal(err)
	}
	err = p.call(proto.MethodSecretStore, params, nil)
	requireCode(t, err, proto.CodeInternalError)
	logs, readErr := os.ReadFile(path.Join(e.getenv("HOME"), ".phroura/logs/serve.log"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(logs), sentinel) || strings.Contains(p.logs.String(), sentinel) || strings.Contains(err.Error(), sentinel) {
		t.Fatal("diagnostic leaked value")
	}
	if !strings.Contains(string(logs), "secret storage validation or operation failed") {
		t.Fatal("warning absent")
	}
}
func TestSecretRejectsUnsafeDirectories(t *testing.T) {
	for _, level := range []string{"root", "secrets", "scope"} {
		for _, unsafe := range []string{"symlink", "mode", "owner", "file"} {
			t.Run(level+"/"+unsafe, func(t *testing.T) {
				e := testMethodEnv(t)
				target := e.shmDir()
				if level != "root" {
					os.Mkdir(target, 0700)
					target = path.Join(target, "secrets")
				}
				if level == "scope" {
					os.Mkdir(target, 0700)
					target = path.Join(target, "global")
				}
				switch unsafe {
				case "symlink":
					if err := os.Symlink(t.TempDir(), target); err != nil {
						t.Fatal(err)
					}
				case "mode":
					os.Mkdir(target, 0755)
				case "file":
					writeTestFile(t, target, "sentinel")
				case "owner":
					if os.Getuid() != 0 {
						t.Skip("different-owner fixture requires root")
					}
					os.Mkdir(target, 0700)
					os.Chown(target, 12345, -1)
				}
				s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}}
				_, err := s.storeSecret(proto.SecretStoreParams{Scope: "global", Name: "KEY", Value: "sentinel"})
				requireCode(t, err, proto.CodeInternalError)
			})
		}
	}
}
func TestSecretSymlinkTargetsAndScopeCollisions(t *testing.T) {
	e := testMethodEnv(t)
	s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}}
	result, err := s.storeSecret(proto.SecretStoreParams{Scope: "a/b", Name: "KEY", Value: "first"})
	if err != nil {
		t.Fatal(err)
	}
	file := result.(proto.SecretStoreResult).Path
	_, err = s.storeSecret(proto.SecretStoreParams{Scope: "a_b", Name: "KEY", Value: "second"})
	requireCode(t, err, proto.CodeInvalidParams)
	target := path.Join(t.TempDir(), "target")
	writeTestFile(t, target, "untouched")
	os.Remove(file)
	os.Symlink(target, file)
	if _, err = s.storeSecret(proto.SecretStoreParams{Scope: "a/b", Name: "KEY", Value: "third"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(target)
	if string(b) != "untouched" {
		t.Fatal("followed secret symlink")
	}
	// Metadata links are never read, and a FIFO must not block metadata scanning.
	os.Remove(file + ".meta.json")
	if err := syscall.Mkfifo(file+".meta.json", 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.listSecrets(); err != nil {
		t.Fatal(err)
	}
}
func TestSecretCleanup(t *testing.T) {
	e := testMethodEnv(t)
	now := time.Now().UTC()
	e.Now = func() time.Time { return now }
	s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}}
	files := map[string]string{}
	for _, scope := range []string{"global", "live", "gone", "expired"} {
		ttl := 3600
		if scope == "expired" {
			ttl = 1
		}
		r, err := s.storeSecret(proto.SecretStoreParams{Scope: scope, Name: "KEY", Value: "sentinel", TTL: ttl})
		if err != nil {
			t.Fatal(err)
		}
		files[scope] = r.(proto.SecretStoreResult).Path
	}
	now = now.Add(2 * time.Second)
	s.cleanupSecrets(nil)
	for _, scope := range []string{"global", "live", "gone"} {
		if _, err := os.Lstat(files[scope]); err != nil {
			t.Fatalf("unknown tmux removed %s", scope)
		}
	}
	if _, err := os.Lstat(files["expired"]); !os.IsNotExist(err) {
		t.Fatal("expired retained")
	}
	s.cleanupSecrets(map[string]bool{"live": true})
	for _, scope := range []string{"global", "live"} {
		if _, err := os.Lstat(files[scope]); err != nil {
			t.Fatalf("removed %s", scope)
		}
	}
	if _, err := os.Lstat(files["gone"]); !os.IsNotExist(err) {
		t.Fatal("dead scope retained")
	}
}
func TestMaintenanceFilesAndRotation(t *testing.T) {
	e := testMethodEnv(t)
	home := e.getenv("HOME")
	base := path.Join(home, ".phroura")
	old := time.Now().Add(-8 * 24 * time.Hour)
	for _, name := range []string{"uploads/20260101/old", "shots/old"} {
		file := path.Join(base, name)
		writeTestFile(t, file, "old")
		os.Chtimes(file, old, old)
	}
	os.Chtimes(path.Join(base, "uploads/20260101"), old, old)
	writeTestFile(t, path.Join(base, "shots/new"), "new")
	outside := t.TempDir()
	writeTestFile(t, path.Join(outside, "old"), "keep")
	os.Chtimes(path.Join(outside, "old"), old, old)
	os.Symlink(outside, path.Join(base, "shots/link"))
	logs := path.Join(base, "logs/serve.log")
	writeTestFile(t, logs, strings.Repeat("x", maxServeLogSize+1))
	s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}, tmux: tmuxRunner{env: e}}
	s.cleanup(context.Background())
	if _, err := os.Lstat(logs + ".1"); err != nil {
		t.Fatal("log not rotated")
	}
	for _, name := range []string{"uploads/20260101", "shots/old"} {
		if _, err := os.Lstat(path.Join(base, name)); !os.IsNotExist(err) {
			t.Fatalf("old remains: %s", name)
		}
	}
	if _, err := os.Lstat(path.Join(outside, "old")); err != nil {
		t.Fatal("followed symlink")
	}
	s.diagnostic("tmux snapshot failed")
	b, err := os.ReadFile(logs)
	if err != nil || !strings.Contains(string(b), "tmux snapshot failed") {
		t.Fatalf("log: %v", err)
	}
}

func TestSecretDeleteScopeAndOrphans(t *testing.T) {
	e := testMethodEnv(t)
	s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}}
	var directory string
	for _, name := range []string{"ONE", "TWO"} {
		r, err := s.storeSecret(proto.SecretStoreParams{Scope: "global", Name: name, Value: "sentinel"})
		if err != nil {
			t.Fatal(err)
		}
		directory = path.Dir(r.(proto.SecretStoreResult).Path)
	}
	writeTestFile(t, path.Join(directory, "ORPHAN"), "sentinel")
	r, err := s.deleteSecret(proto.SecretDeleteParams{Scope: "global"})
	if err != nil || r.(proto.SecretDeleteResult).Deleted != 3 {
		t.Fatalf("scope delete=%+v %v", r, err)
	}
	if _, err := os.Lstat(directory); !os.IsNotExist(err) {
		t.Fatal("scope retained")
	}
}
func TestHelloStartsCleanup(t *testing.T) {
	e := testMethodEnv(t)
	old := path.Join(e.getenv("HOME"), ".phroura/uploads/20260101/old")
	writeTestFile(t, old, "old")
	before := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(old, before, before)
	p := newServePeer(t, e)
	p.hello(t)
	deadline := time.Now().Add(time.Second)
	for {
		_, err := os.Lstat(old)
		if os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hello did not run cleanup")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCleanupKeepsScopesWhenTmuxInaccessible(t *testing.T) {
	e := testMethodEnv(t)
	tool := path.Join(t.TempDir(), "tmux")
	writeTestFile(t, tool, "#!/bin/sh\necho 'error connecting to private (Permission denied)' >&2\nexit 1\n")
	os.Chmod(tool, 0700)
	e.LookPath = func(string) (string, error) { return tool, nil }
	s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}, tmux: tmuxRunner{env: e}}
	r, err := s.storeSecret(proto.SecretStoreParams{Scope: "live", Name: "KEY", Value: "sentinel"})
	if err != nil {
		t.Fatal(err)
	}
	s.cleanup(context.Background())
	if _, err := os.Lstat(r.(proto.SecretStoreResult).Path); err != nil {
		t.Fatal("inaccessible tmux deleted a live scope")
	}
}

// TestCleanupKeepsDollarSessionScope: the name a secret is scoped to comes from the
// snapshot, and cleanup reads the names on its own.
func TestCleanupKeepsDollarSessionScope(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-$n-1", "-c", home)
	snap, err := runner.snapshot(context.Background())
	if err != nil || len(snap.Sessions) != 1 {
		t.Fatalf("snapshot %+v, %v", snap, err)
	}
	s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}, tmux: runner}
	r, err := s.storeSecret(proto.SecretStoreParams{Scope: snap.Sessions[0].Name, Name: "KEY", Value: "sentinel"})
	if err != nil {
		t.Fatal(err)
	}
	s.cleanup(context.Background())
	if _, err := os.Lstat(r.(proto.SecretStoreResult).Path); err != nil {
		t.Fatalf("session %q is live, its secret is gone", snap.Sessions[0].Name)
	}
}
