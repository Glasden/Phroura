package fsx

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/sshx"
)

// TestIntegrationEntries runs the browser's writes (ADR-0059) against the
// local sshd's sftp-server, whose answers differ from pkg/sftp's server:
// what exists already comes back as a plain failure, and a new entry's mode
// is the one asked for less the umask.
func TestIntegrationEntries(t *testing.T) {
	if os.Getenv("PHROURA_IT_SSH") != "1" {
		t.Skip("set PHROURA_IT_SSH=1")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := os.Getenv("PHROURA_IT_KEY")
	if keyPath == "" {
		keyPath = path.Join(home, ".ssh", "phroura_test_ed25519")
	}
	cfg, err := sshx.ParseConfig(strings.NewReader(fmt.Sprintf("Host it\n HostName 127.0.0.1\n User %s\n IdentityFile %s\n", u.Username, keyPath)), home)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := sshx.Dial(ctx, cfg, cfg.Lookup("it"), sshx.DialOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := New(conn, Options{})
	defer c.Close()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return path.Join(dir, name) }
	mode := func(name string) fs.FileMode {
		t.Helper()
		fi, err := os.Lstat(at(name))
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode()
	}

	// New entries get what the umask leaves, not the private modes of
	// uploads; nothing is made over what is there.
	if err := c.CreateFile(ctx, at("new.txt")); err != nil {
		t.Fatal(err)
	}
	if m := mode("new.txt"); !m.IsRegular() || m.Perm()&0o600 != 0o600 || m.Perm()&0o111 != 0 || m.Perm() == 0o600 {
		t.Errorf("new file's mode %v: want 0666 less the umask", m)
	}
	if err := os.WriteFile(at("new.txt"), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateFile(ctx, at("new.txt")); !errors.Is(err, ErrExists) {
		t.Errorf("file over a file: %v", err)
	}
	if data, _ := os.ReadFile(at("new.txt")); string(data) != "kept" {
		t.Errorf("the file was replaced: %q", data)
	}
	if err := c.Mkdir(ctx, at("docs")); err != nil {
		t.Fatal(err)
	}
	if m := mode("docs"); !m.IsDir() || m.Perm()&0o700 != 0o700 || m.Perm() == 0o700 {
		t.Errorf("new folder's mode %v: want 0777 less the umask", m)
	}
	for _, name := range []string{"docs", "new.txt"} {
		if err := c.Mkdir(ctx, at(name)); !errors.Is(err, ErrExists) {
			t.Errorf("folder over %s: %v", name, err)
		}
		if err := c.CreateFile(ctx, at(name)); !errors.Is(err, ErrExists) {
			t.Errorf("file over %s: %v", name, err)
		}
	}
	if err := os.Symlink("nowhere", at("dangling")); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateFile(ctx, at("dangling")); !errors.Is(err, ErrExists) {
		t.Errorf("file over a dangling link: %v", err)
	}
	if err := c.CreateFile(ctx, at("missing/x")); !errors.Is(err, ErrNotFound) {
		t.Errorf("file in a folder that is not there: %v", err)
	}
	// The private writes keep their modes.
	if err := c.WriteFile(ctx, at("private"), []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := c.MkdirAll(ctx, at("a/b")); err != nil {
		t.Fatal(err)
	}
	if mode("private").Perm() != 0o600 || mode("a").Perm() != 0o700 || mode("a/b").Perm() != 0o700 {
		t.Errorf("private modes: %v %v %v", mode("private"), mode("a"), mode("a/b"))
	}

	// Renaming moves, and never replaces.
	if err := c.Rename(ctx, at("new.txt"), at("docs/moved.txt")); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(at("docs/moved.txt")); string(data) != "kept" {
		t.Errorf("moved file: %q", data)
	}
	if err := os.WriteFile(at("other.txt"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"docs/moved.txt", "a", "dangling"} {
		if err := c.Rename(ctx, at("other.txt"), at(target)); !errors.Is(err, ErrExists) {
			t.Errorf("file onto %s: %v", target, err)
		}
	}
	if err := c.Rename(ctx, at("docs"), at("a")); !errors.Is(err, ErrExists) {
		t.Errorf("folder onto a folder: %v", err)
	}
	if data, _ := os.ReadFile(at("other.txt")); string(data) != "other" {
		t.Errorf("the source went: %q", data)
	}
	if data, _ := os.ReadFile(at("docs/moved.txt")); string(data) != "kept" {
		t.Errorf("the target was replaced: %q", data)
	}
	if err := c.Rename(ctx, at("docs"), at("papers")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(at("papers/moved.txt")); err != nil {
		t.Error(err)
	}
	if err := c.Rename(ctx, at("gone"), at("anything")); !errors.Is(err, ErrNotFound) {
		t.Errorf("renaming what is not there: %v", err)
	}
	// A link is renamed itself.
	if err := c.Rename(ctx, at("dangling"), at("still-dangling")); err != nil {
		t.Fatal(err)
	}
	if m := mode("still-dangling"); m&fs.ModeSymlink == 0 {
		t.Errorf("renamed link: %v", m)
	}

	// The nine bits, with the others kept; never through a link.
	if err := os.Chmod(at("papers"), 0o755|fs.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := c.Chmod(ctx, at("papers"), 0o750); err != nil {
		t.Fatal(err)
	}
	if m := mode("papers"); m.Perm() != 0o750 || m&fs.ModeSetgid == 0 {
		t.Errorf("folder after chmod: %v", m)
	}
	if err := c.Chmod(ctx, at("other.txt"), 0o600); err != nil || mode("other.txt").Perm() != 0o600 {
		t.Errorf("file after chmod: %v %v", mode("other.txt"), err)
	}
	if err := os.Symlink("other.txt", at("link")); err != nil {
		t.Fatal(err)
	}
	if err := c.Chmod(ctx, at("link"), 0o644); !errors.Is(err, ErrLink) || mode("other.txt").Perm() != 0o600 {
		t.Errorf("chmod through a link: %v, target %v", err, mode("other.txt"))
	}
	if err := c.Chmod(ctx, at("gone"), 0o644); !errors.Is(err, ErrNotFound) {
		t.Errorf("chmod of what is not there: %v", err)
	}

	// Saving preserves the inode and permission bits, compares content before
	// truncating, and creates absent files with ordinary project permissions.
	if err := os.Chmod(at("other.txt"), 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(at("other.txt"))
	if err != nil {
		t.Fatal(err)
	}
	expect := sha256.Sum256([]byte("other"))
	info, err := c.SaveFile(ctx, at("other.txt"), []byte("saved"), SaveOptions{Expect: &expect, Max: 1024})
	if err != nil || info.Size != 5 || info.Mode.Perm() != 0o640 {
		t.Fatalf("save: %+v, %v", info, err)
	}
	after, err := os.Stat(at("other.txt"))
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("saved inode changed: %v, %v", after, err)
	}
	if _, err := c.SaveFile(ctx, at("other.txt"), []byte("lost"), SaveOptions{Expect: &expect, Max: 1024}); !errors.Is(err, ErrChanged) || errors.Is(err, ErrPartial) {
		t.Errorf("changed content: %v", err)
	}
	assertUploadContents(t, at("other.txt"), "saved")
	info, err = c.SaveFile(ctx, at("saved-new.txt"), []byte("created"), SaveOptions{})
	if err != nil || info.Size != 7 || info.Mode.Perm() != mode("papers/moved.txt").Perm() {
		t.Fatalf("save new: %+v, %v", info, err)
	}
	assertUploadContents(t, at("saved-new.txt"), "created")
}
