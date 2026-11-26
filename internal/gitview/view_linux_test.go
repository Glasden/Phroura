package gitview

import (
	"errors"
	"os"
	"os/exec"
	"path"
	"testing"
)

func TestViewMirrorReservedNames(t *testing.T) {
	src, dst := t.TempDir(), path.Join(t.TempDir(), "mirror")
	if err := os.WriteFile(path.Join(src, "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	names := []string{"CONFIG", "Config.Worktree", "CommonDir"}
	for _, name := range names {
		if err := os.WriteFile(path.Join(src, name), []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := mirror(t.Context(), src, dst); err != nil {
		t.Fatal(err)
	}
	if err := writeNewFile(path.Join(dst, "config"), []byte("generated")); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if info, err := os.Lstat(path.Join(dst, name)); err == nil && info.Mode()&os.ModeSymlink != 0 {
			t.Errorf("reserved file %s was mirrored as a link", name)
		}
		if actual, err := os.ReadFile(path.Join(src, name)); err != nil || string(actual) != "original" {
			t.Errorf("source %s changed: %q, %v", name, actual, err)
		}
	}
}

func TestViewExclusiveFiles(t *testing.T) {
	dir := t.TempDir()
	target, link := path.Join(dir, "original"), path.Join(dir, "config")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{target, link} {
		if err := writeNewFile(name, []byte("replacement")); !errors.Is(err, os.ErrExist) {
			t.Errorf("exclusive write to %s: %v", name, err)
		}
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "original" {
		t.Fatalf("source changed: %q, %v", got, err)
	}
}

func TestViewCommandOutputLimit(t *testing.T) {
	if _, err := exec.LookPath("head"); err != nil {
		t.Skip("head is unavailable")
	}
	dir := t.TempDir()
	cmd := path.Join(dir, "git")
	if err := os.WriteFile(cmd, []byte("#!/bin/sh\nexec head -c 16777217 /dev/zero\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t.Context(), cmd, dir, os.Environ()); !errors.Is(err, errOutputLimit) || out != nil {
		t.Fatalf("got %d bytes, %v, want output limit error", len(out), err)
	}
}
