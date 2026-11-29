package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestSecretEnvFileWrite(t *testing.T) {
	root := t.TempDir()
	parent := path.Join(root, "outer", "inner")
	target := path.Join(parent, "settings.env")
	s := &serveState{}
	p := proto.SecretEnvWriteParams{Path: target, Set: []proto.SecretEnvEntry{{Name: "set", Value: "example"}}}
	result, err := s.writeSecretEnv(p)
	if err != nil || result != (proto.SecretEnvWriteResult{Path: target, Created: true}) {
		t.Fatalf("create = %+v, %v", result, err)
	}
	for _, dir := range []string{path.Dir(parent), parent} {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("directory %s = %v, %v", dir, info, err)
		}
	}
	assertSecretEnvFile(t, target, "set=example\n")
	if err := os.Chmod(target, 0644); err != nil {
		t.Fatal(err)
	}
	p.Set = nil
	p.Keep = []string{"set"}
	result, err = s.writeSecretEnv(p)
	if err != nil || result != (proto.SecretEnvWriteResult{Path: target}) {
		t.Fatalf("keep = %+v, %v", result, err)
	}
	assertSecretEnvFile(t, target, "set=example\n")
	assertSecretEnvEntries(t, parent, 1)

	alias := path.Join(root, "alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Fatal(err)
	}
	p.Path = path.Join(alias, "settings.env")
	p.Keep = nil
	p.Set = []proto.SecretEnvEntry{{Name: "set", Value: "updated"}}
	if _, err = s.writeSecretEnv(p); err != nil {
		t.Fatal(err)
	}
	assertSecretEnvFile(t, target, "set=updated\n")
	assertSecretEnvEntries(t, parent, 1)
}

func TestSecretEnvDirectoryUmask(t *testing.T) {
	for _, tc := range []struct {
		name string
		mask int
	}{{"owner read masked", 0400}, {"all masked", 0777}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			parent := path.Join(root, "outer", "inner")
			target := path.Join(parent, "settings.env")
			s := &serveState{}
			p := proto.SecretEnvWriteParams{Path: target, Set: []proto.SecretEnvEntry{{Name: "KEY", Value: "example"}}}
			result, err := func() (any, error) {
				oldMask := syscall.Umask(tc.mask)
				defer syscall.Umask(oldMask)
				return s.writeSecretEnv(p)
			}()
			if err != nil || result != (proto.SecretEnvWriteResult{Path: target, Created: true}) {
				t.Fatalf("create = %+v, %v", result, err)
			}
			for _, dir := range []string{path.Dir(parent), parent} {
				info, err := os.Stat(dir)
				if err != nil || info.Mode() != os.ModeDir|0700 {
					t.Fatalf("directory %s = %v, %v", dir, info, err)
				}
			}
			assertSecretEnvFile(t, target, "KEY=example\n")
		})
	}
}

func assertSecretEnvFile(t *testing.T, target, want string) {
	t.Helper()
	data, err := os.ReadFile(target)
	if err != nil || string(data) != want {
		t.Fatalf("unexpected env file contents or read error: %v", err)
	}
	info, err := os.Lstat(target)
	if err != nil || info.Mode() != 0600 {
		t.Fatalf("env file mode = %v, %v", info, err)
	}
}

func assertSecretEnvEntries(t *testing.T, dir string, want int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != want {
		t.Fatalf("directory entries = %v, %v; want %d entries", entries, err, want)
	}
}

func TestSecretEnvFileRejectsUnsafeTargets(t *testing.T) {
	for _, tc := range []struct {
		name   string
		create func(string) error
		code   int
	}{
		{name: "directory", create: func(name string) error { return os.Mkdir(name, 0700) }, code: proto.CodeUnsupported},
		{name: "fifo", create: func(name string) error { return syscall.Mkfifo(name, 0600) }, code: proto.CodeUnsupported},
		{name: "large", create: func(name string) error {
			return os.WriteFile(name, make([]byte, proto.MaxSecretEnvFile+1), 0600)
		}, code: proto.CodeTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			target := path.Join(parent, "settings.env")
			if err := tc.create(target); err != nil {
				t.Fatal(err)
			}
			s := &serveState{}
			_, err := s.writeSecretEnv(proto.SecretEnvWriteParams{Path: target, Set: []proto.SecretEnvEntry{{Name: "KEY", Value: "new"}}})
			requireCode(t, err, tc.code)
			_, err = s.inspectSecretEnv(t.Context(), proto.SecretEnvInspectParams{Path: target, Names: []string{"KEY"}})
			requireCode(t, err, tc.code)
			assertSecretEnvEntries(t, parent, 1)
		})
	}
	t.Run("symlink", func(t *testing.T) {
		parent := t.TempDir()
		original, target := path.Join(parent, "source"), path.Join(parent, "settings.env")
		writeTestFile(t, original, "KEY=existing\n")
		if err := os.Symlink(original, target); err != nil {
			t.Fatal(err)
		}
		s := &serveState{}
		_, err := s.writeSecretEnv(proto.SecretEnvWriteParams{Path: target, Set: []proto.SecretEnvEntry{{Name: "KEY", Value: "new"}}})
		requireCode(t, err, proto.CodeUnsupported)
		_, err = s.inspectSecretEnv(t.Context(), proto.SecretEnvInspectParams{Path: target, Names: []string{"KEY"}})
		requireCode(t, err, proto.CodeUnsupported)
		assertSecretEnvFile(t, original, "KEY=existing\n")
		if got, err := os.Readlink(target); err != nil || got != original {
			t.Fatalf("symlink = %q, %v", got, err)
		}
		assertSecretEnvEntries(t, parent, 2)
	})
}

func TestSecretEnvFileKeepsOriginalOnFailure(t *testing.T) {
	parent := t.TempDir()
	target := path.Join(parent, "settings.env")
	original := "KEEP= \t\r\n#" + strings.Repeat("x", proto.MaxSecretEnvFile-len("KEEP= \t\r\n#"))
	writeTestFile(t, target, original)
	s := &serveState{}
	p := proto.SecretEnvWriteParams{Path: target, Set: []proto.SecretEnvEntry{{Name: "NEW", Value: "new"}}, Keep: []string{"KEEP"}}
	_, err := s.writeSecretEnv(p)
	requireCode(t, err, proto.CodeNotFound)
	assertSecretEnvFile(t, target, original)
	p.Keep = nil
	_, err = s.writeSecretEnv(p)
	requireCode(t, err, proto.CodeTooLarge)
	assertSecretEnvFile(t, target, original)
	assertSecretEnvEntries(t, parent, 1)

	p.Path = path.Join(parent, "missing", "settings.env")
	p.Keep = []string{"KEEP"}
	_, err = s.writeSecretEnv(p)
	requireCode(t, err, proto.CodeNotFound)
	assertSecretEnvEntries(t, parent, 1)
}

func TestSecretEnvFileChangedBeforeRename(t *testing.T) {
	for _, change := range []string{"replacement", "size", "mtime", "appearance", "removal", "parent"} {
		t.Run(change, func(t *testing.T) {
			root := t.TempDir()
			parent := path.Join(root, "parent")
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
			target := path.Join(parent, "settings.env")
			if change != "appearance" {
				writeTestFile(t, target, "KEY=old\n")
			}
			dir, err := fsOpenDirectory(parent)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			_, original, err := readSecretEnvFile(dir, "settings.env")
			if err != nil {
				t.Fatal(err)
			}
			checkErr := func(err error) {
				if err != nil {
					t.Fatal(err)
				}
			}
			err = replaceSecretEnvFile(dir, target, []byte("KEY=new\n"), original, func() {
				switch change {
				case "replacement":
					replacement := path.Join(parent, "replacement")
					writeTestFile(t, replacement, "KEY=alt\n")
					checkErr(os.Chtimes(replacement, original.ModTime(), original.ModTime()))
					checkErr(os.Rename(replacement, target))
				case "size":
					writeTestFile(t, target, "KEY=larger\n")
					checkErr(os.Chtimes(target, original.ModTime(), original.ModTime()))
				case "mtime":
					later := original.ModTime().Add(time.Second)
					checkErr(os.Chtimes(target, later, later))
				case "appearance":
					writeTestFile(t, target, "KEY=alt\n")
				case "removal":
					checkErr(os.Remove(target))
				case "parent":
					checkErr(os.Rename(parent, path.Join(root, "previous")))
					checkErr(os.Mkdir(parent, 0700))
				}
			})
			requireCode(t, err, proto.CodeBusy)
			switch change {
			case "removal":
				assertSecretEnvEntries(t, parent, 0)
			case "parent":
				assertSecretEnvEntries(t, parent, 0)
				previous := path.Join(root, "previous")
				assertSecretEnvEntries(t, previous, 1)
				assertSecretEnvFile(t, path.Join(previous, "settings.env"), "KEY=old\n")
			default:
				want := map[string]string{"replacement": "KEY=alt\n", "size": "KEY=larger\n", "mtime": "KEY=old\n", "appearance": "KEY=alt\n"}
				assertSecretEnvEntries(t, parent, 1)
				assertSecretEnvFile(t, target, want[change])
			}
		})
	}
}

func TestSecretEnvPublishNewFileDoesNotReplace(t *testing.T) {
	parent := t.TempDir()
	dir, err := fsOpenDirectory(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	const temp = ".tmp-example"
	const name = "settings.env"
	target := path.Join(parent, name)
	writeTestFile(t, path.Join(parent, temp), "KEY=new\n")
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing target before publish, got %v", err)
	}
	writeTestFile(t, target, "KEY=concurrently-created\n")
	requireCode(t, publishNewSecretEnvFile(dir, temp, name), proto.CodeBusy)
	assertSecretEnvFile(t, target, "KEY=concurrently-created\n")
}

func TestSecretEnvInspectGit(t *testing.T) {
	e, repo := tempGit(t)
	s := &serveState{cli: &cli{env: e}}
	tracked := "nested/:(glob)settings[1].env"
	writeTestFile(t, path.Join(repo, tracked), "KEY=sample\n")
	writeTestFile(t, path.Join(repo, "README.md"), "tracked markdown\n")
	testGit(t, e, repo, "add", "--", tracked, "README.md")
	writeTestFile(t, path.Join(repo, ".gitignore"), "*.env\n*.md\n!visible.env\n!missing/nested/visible.env\n")
	if err := os.Remove(path.Join(repo, tracked)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file, git string
	}{
		{path.Join(repo, tracked), proto.SecretEnvTracked},
		{path.Join(repo, "missing/nested/settings.env"), proto.SecretEnvIgnored},
		{path.Join(repo, "missing/nested/visible.env"), proto.SecretEnvUntracked},
		{path.Join(repo, "visible.env"), proto.SecretEnvUntracked},
		{path.Join(repo, "nested/:(glob)settings1.env"), proto.SecretEnvIgnored},
		{path.Join(repo, "*.md"), proto.SecretEnvIgnored},
		{path.Join(t.TempDir(), "settings.env"), ""},
	} {
		result, err := s.inspectSecretEnv(t.Context(), proto.SecretEnvInspectParams{Path: tc.file, Names: []string{"KEY"}})
		if value, ok := result.(proto.SecretEnvInspectResult); err != nil || !ok || value.Git != tc.git || value.Exists || value.Present == nil || len(value.Present) != 0 {
			t.Fatalf("inspect %s = %+v, %v; want absent with git %q", tc.file, result, err, tc.git)
		}
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	result, err := s.inspectSecretEnv(ctx, proto.SecretEnvInspectParams{Path: path.Join(repo, "visible.env"), Names: []string{"KEY"}})
	if value, ok := result.(proto.SecretEnvInspectResult); err != nil || !ok || value.Git != "" {
		t.Fatalf("expired inspection = %+v, %v", result, err)
	}
}

func TestSecretEnvInspectGitDeadline(t *testing.T) {
	e := testMethodEnv(t)
	started, release := make(chan struct{}), make(chan struct{})
	e.LookPath = func(name string) (string, error) {
		if name == "git" {
			close(started)
			<-release
		}
		return "", exec.ErrNotFound
	}
	s := &serveState{cli: &cli{env: e}}
	target := path.Join(t.TempDir(), "settings.env")
	writeTestFile(t, target, "KEY=example\n")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	finished := make(chan struct{})
	defer func() {
		close(release)
		<-finished
		s.workers.Wait()
		if got := s.envGitReads.Load(); got != 0 {
			t.Errorf("git probes after lookup unblocked = %d, want 0", got)
		}
	}()
	var result any
	var err error
	go func() {
		defer close(finished)
		result, err = s.inspectSecretEnv(ctx, proto.SecretEnvInspectParams{Path: target, Names: []string{"KEY"}})
	}()
	select {
	case <-started:
	case <-finished:
		t.Fatal("inspect returned before lookup started")
	case <-time.After(2 * time.Second):
		t.Fatal("lookup did not start")
	}
	select {
	case <-finished:
		value, ok := result.(proto.SecretEnvInspectResult)
		if err != nil || !ok || !value.Exists || len(value.Present) != 1 || value.Present[0] != "KEY" || value.Git != "" {
			t.Fatalf("inspect = %+v, %v", result, err)
		}
		if got := s.envGitReads.Load(); got != 1 {
			t.Fatalf("blocked git probes = %d, want 1", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("inspect waited for blocked git lookup past the deadline")
	}
}

func TestSecretEnvServe(t *testing.T) {
	e := testMethodEnv(t)
	peer := newServePeer(t, e)
	peer.hello(t)
	target := path.Join(t.TempDir(), "settings.env")
	inspect := proto.SecretEnvInspectParams{Path: target, Names: []string{"EMPTY", "KEY"}}
	var raw json.RawMessage
	if err := peer.call(proto.MethodSecretEnvInspect, inspect, &raw); err != nil || string(raw) != `{"exists":false,"present":[]}` {
		t.Fatalf("missing inspection = %s, %v", raw, err)
	}
	const sentinel = "sentinel-private-env-value"
	write := proto.SecretEnvWriteParams{Path: target, Set: []proto.SecretEnvEntry{{Name: "KEY", Value: sentinel}, {Name: "EMPTY"}}}
	if err := peer.call(proto.MethodSecretEnvWrite, write, &raw); err != nil || strings.Contains(string(raw), sentinel) {
		t.Fatal("write failed or returned the value")
	}
	var written proto.SecretEnvWriteResult
	if err := json.Unmarshal(raw, &written); err != nil || written.Path != target || !written.Created {
		t.Fatal("invalid write result")
	}
	if err := peer.call(proto.MethodSecretEnvInspect, inspect, &raw); err != nil || string(raw) != `{"exists":true,"present":["KEY"]}` {
		t.Fatal("invalid inspection result")
	}
	malformed := map[string]any{"path": target, "set": []any{map[string]any{"name": "KEY", "value": sentinel}}, "keep": map[string]any{sentinel: 1}}
	err := peer.call(proto.MethodSecretEnvWrite, malformed, nil)
	requireCode(t, err, proto.CodeInvalidParams)
	if strings.Contains(err.Error(), sentinel) || strings.Contains(peer.logs.String(), sentinel) {
		t.Fatal("malformed request leaked a value")
	}
}

func TestSecretEnvInspectRepliesInBackground(t *testing.T) {
	e := testMethodEnv(t)
	started, finish := make(chan struct{}), make(chan struct{})
	var blockLookup atomic.Bool
	e.LookPath = func(name string) (string, error) {
		if name == "git" && blockLookup.Swap(false) {
			close(started)
			<-finish
		}
		return "", exec.ErrNotFound
	}
	peer := newServePeer(t, e)
	peer.hello(t)
	blockLookup.Store(true)
	release := sync.OnceFunc(func() { close(finish) })
	defer release()
	target := path.Join(t.TempDir(), "settings.env")
	inspected := make(chan error, 1)
	go func() {
		inspected <- peer.call(proto.MethodSecretEnvInspect, proto.SecretEnvInspectParams{Path: target, Names: []string{"KEY"}}, nil)
	}()
	select {
	case <-started:
	case err := <-inspected:
		t.Fatalf("inspection returned before git lookup: %v", err)
	case <-time.After(time.Second):
		t.Fatal("git lookup did not start")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	write := proto.SecretEnvWriteParams{Path: target, Set: []proto.SecretEnvEntry{{Name: "KEY", Value: "example"}}}
	if err := peer.conn.Call(ctx, proto.MethodSecretEnvWrite, write, nil); err != nil {
		t.Fatalf("write blocked behind inspect: %v", err)
	}
	release()
	select {
	case err := <-inspected:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("inspection did not finish")
	}
}
