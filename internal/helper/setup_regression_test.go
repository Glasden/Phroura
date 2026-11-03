package helper

import (
	"bytes"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSetupRmdirsDoNotCrossParentSymlinks(t *testing.T) {
	for _, tc := range []struct {
		agent, relative string
		extension       bool
	}{
		{proto.AgentClaude, "skills/phroura/SKILL.md", false},
		{proto.AgentPi, "skills/phroura/SKILL.md", false},
		{proto.AgentPi, "extensions/phroura.ts", true},
	} {
		t.Run(tc.agent+tc.relative, func(t *testing.T) {
			home := setupTestHome(t)
			config := path.Join(home, "config")
			external := path.Join(home, "external")
			setupTestMkdir(t, config)
			setupTestMkdir(t, external)
			first, rest, _ := strings.Cut(tc.relative, "/")
			outside := path.Join(external, rest)
			text := string(setupSkill)
			if tc.extension {
				text = string(piExtension())
			}
			setupTestWrite(t, outside, text)
			if err := os.Symlink(external, path.Join(config, first)); err != nil {
				t.Fatal(err)
			}
			args := []string{"--agent", tc.agent, "--agent-dir", tc.agent + "=" + config}
			if tc.extension {
				args = append(args, "--no-docs")
			} else {
				args = append(args, "--no-hooks")
			}
			check := setupTestOK(t, append(slices.Clone(args), "--check")...)
			if len(check.Targets) != 1 {
				t.Fatal(check)
			}
			for _, ch := range check.Targets[0].Remove {
				if ch.Op == proto.SetupOpRmdir {
					t.Errorf("preview crossed a parent symlink: %s", ch.Path)
				}
			}
			r := setupTestOK(t, append(slices.Clone(args), "--remove")...)
			if !r.Targets[0].Changed {
				t.Fatal("owned file itself was not removed")
			}
			if _, err := os.Stat(outside); !os.IsNotExist(err) {
				t.Fatal("owned file through the link remained", err)
			}
			if info, err := os.Stat(path.Dir(outside)); err != nil || !info.IsDir() {
				t.Error("removed a directory beyond a parent symlink", err)
			}
			if info, err := os.Lstat(path.Join(config, first)); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Error("removed parent link", err)
			}
		})
	}
}

func TestSetupRmdirsRejectParentSwapDuringExecution(t *testing.T) {
	home := setupTestHome(t)
	config := path.Join(home, "config")
	name := path.Join(config, "skills/phroura/SKILL.md")
	moved := path.Join(home, "moved-skills")
	setupTestWrite(t, name, string(setupSkill))
	args := []string{"--agent", "claude", "--claude-dir", config, "--no-hooks"}
	check := setupTestOK(t, append(slices.Clone(args), "--check")...)
	if len(check.Targets[0].Remove) != 3 {
		t.Fatal("fixture has no cleanup plan", check)
	}
	setupBeforeRename = func(target string) {
		if target != name {
			t.Fatal("unexpected target")
		}
		if err := os.Rename(path.Join(config, "skills"), moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, path.Join(config, "skills")); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { setupBeforeRename = nil })
	code, r, _ := setupTestRun(t, append(slices.Clone(args), "--remove")...)
	if code != 1 || r.Targets[0].Status != proto.SetupError || r.Targets[0].Message != proto.SetupMessageTargetChanged {
		t.Fatal("directory swap was not rejected", code, r)
	}
	if info, err := os.Stat(path.Join(moved, "phroura")); err != nil || !info.IsDir() {
		t.Error("rmdir escaped before detecting the swapped parent", err)
	}
	for _, ch := range r.Targets[0].Remove {
		if ch.Op == proto.SetupOpRmdir {
			t.Error("reported an unsafe rmdir as executed")
		}
	}
}

func TestSetupRmdirsAllowSymlinkedConfigurationRoot(t *testing.T) {
	home := setupTestHome(t)
	root := path.Join(home, "real-config")
	alias := path.Join(home, "alias")
	setupTestWrite(t, path.Join(root, "skills/phroura/SKILL.md"), string(setupSkill))
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	args := []string{"--agent", "claude", "--claude-dir", alias, "--no-hooks"}
	check := setupTestOK(t, append(slices.Clone(args), "--check")...)
	if len(check.Targets[0].Remove) != 3 {
		t.Fatal("configuration root link blocked safe cleanup", check)
	}
	setupTestOK(t, append(slices.Clone(args), "--remove")...)
	if _, err := os.Stat(path.Join(root, "skills")); !os.IsNotExist(err) {
		t.Fatal("empty child directories remained", err)
	}
	if info, err := os.Lstat(alias); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("configuration root was removed", err)
	}
}

func TestSetupNotifyPreviewUsesActualInsertionOffset(t *testing.T) {
	setupTestHome(t)
	for _, newline := range []string{"\n", "\r\n"} {
		helper := "/home/u/.phroura/bin/phroura"
		line := setupNotifyLine(helper)
		old := []byte("prompt = '''\n" + line + "'''\n[model]\nx=1\n")
		if newline == "\r\n" {
			old = bytes.ReplaceAll(old, []byte("\n"), []byte(newline))
		}
		next, changes, err := setupNotifyPlan(old, helper, false)
		if err != nil || len(changes) != 1 {
			t.Fatal(changes, err)
		}
		if changes[0].Line != 4 {
			t.Errorf("reported line %d, actual insertion is before line 4", changes[0].Line)
		}
		replay := setupApplyPreview(t, old, changes, false)
		if !bytes.Equal(bytes.ReplaceAll(replay, []byte("\r\n"), []byte("\n")), bytes.ReplaceAll(next, []byte("\r\n"), []byte("\n"))) {
			t.Errorf("preview replay differs from actual insertion\nreplay=%q\nnext=%q", replay, next)
		}
	}
}
