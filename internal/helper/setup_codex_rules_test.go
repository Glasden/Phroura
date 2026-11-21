package helper

import (
	"encoding/json"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func codexRulesTarget(t *testing.T, r proto.SetupReport) proto.SetupTarget {
	t.Helper()
	want := []string{proto.SetupHooks, proto.SetupNotify, proto.SetupRules, proto.SetupDocs}
	if len(r.Targets) != len(want) {
		t.Fatalf("Codex targets: %+v", r.Targets)
	}
	for i, target := range r.Targets {
		if target.Agent != proto.AgentCodex || target.Kind != want[i] {
			t.Fatalf("Codex target order: %+v", r.Targets)
		}
	}
	return r.Targets[2]
}

func TestSetupCodexRulesTemplateAndCommands(t *testing.T) {
	setupTestHome(t)
	const want = "# phroura:managed: written by `phroura setup`; `phroura setup --remove` deletes it.\n" +
		`# Lets phroura's agent commands reach the terminal's socket, which the Codex sandbox blocks.
prefix_rule(
    pattern = ["phroura", ["ping", "preview", "open", "diff", "download", "screenshot", "tunnel", "pick", "copy", "notify", "wait", "cancel", "status", "presets", "handoff"]],
    decision = "allow",
    justification = "phroura talks to the Phroura terminal over a Unix socket",
)
`
	if string(codexRules()) != want {
		t.Fatalf("rules template: %s", codexRules())
	}
	seen := map[string]bool{}
	for _, command := range codexAllowedCommands {
		if seen[command] {
			t.Fatalf("duplicate allowed command %q", command)
		}
		seen[command] = true
		code, out, stderr := runCLI(t, Env{}, command, "--help")
		if code != 0 || out == "" || stderr != "" {
			t.Fatalf("allowed command %s is not implemented: %d %q %q", command, code, out, stderr)
		}
	}
	// delegate, send and await run the brief's checks where they run (§7.8).
	for _, command := range []string{"secret", "serve", "setup", "hook", "spawn", "close", "__spawn", "delegate", "send", "await", "worktree"} {
		if slices.Contains(codexAllowedCommands, command) {
			t.Errorf("unsafe allowed command %q", command)
		}
	}
}

func TestSetupCodexRulesCreateAndIdempotence(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".codex")
	name := path.Join(dir, "rules/phroura.rules")
	setupTestMkdir(t, dir)
	add := []proto.SetupChange{{Op: proto.SetupOpMkdir, Path: path.Dir(name)}, {Op: proto.SetupOpCreate, Text: string(codexRules())}}
	for _, mode := range []string{"--check", "--dry-run"} {
		check := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", mode))
		if check.Path != name || check.Status != proto.SetupMissing || check.Action != proto.SetupCreate || check.Changed || !reflect.DeepEqual(check.Add, add) || check.Remove == nil || len(check.Remove) != 0 {
			t.Fatalf("missing rules: %+v", check)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal("read-only setup wrote files", err)
		}
	}
	created := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--expect", name+"="+proto.SetupDigest(add)))
	if created.Status != proto.SetupOK || created.Action != proto.SetupCreate || !created.Changed || !reflect.DeepEqual(created.Add, add) || setupTestRead(t, name) != string(codexRules()) {
		t.Fatalf("created rules: %+v", created)
	}
	before, err := os.Stat(name)
	if err != nil || before.Mode().Perm() != 0o600 {
		t.Fatal("rules must be private", err)
	}
	if info, err := os.Stat(path.Dir(name)); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal("rules directory must be private", err)
	}
	for _, flags := range [][]string{{"--check"}, nil} {
		ready := codexRulesTarget(t, setupTestOK(t, append([]string{"--agent", "codex"}, flags...)...))
		if ready.Status != proto.SetupOK || ready.Action != proto.SetupNone || ready.Changed || len(ready.Add) != 0 {
			t.Fatalf("ready rules: %+v", ready)
		}
	}
	after, err := os.Stat(name)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("unchanged rules were rewritten", err)
	}
	check := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--check"))
	remove := []proto.SetupChange{{Op: proto.SetupOpRemove, Lines: 7, Text: string(codexRules())}, {Op: proto.SetupOpRmdir, Path: path.Dir(name)}}
	if !reflect.DeepEqual(check.Remove, remove) {
		t.Fatalf("removal preview: %+v", check)
	}
	removed := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--remove", "--expect", name+"="+proto.SetupDigest(check.Remove)))
	if removed.Status != proto.SetupOK || removed.Action != proto.SetupDelete || !removed.Changed || !reflect.DeepEqual(removed.Remove, remove) {
		t.Fatalf("removed rules: %+v", removed)
	}
	if _, err := os.Lstat(path.Dir(name)); !os.IsNotExist(err) {
		t.Fatal("empty rules directory was not removed", err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatal("configuration directory was removed", err)
	}
}

func TestSetupCodexRulesOutdated(t *testing.T) {
	for _, marker := range []string{"# phroura:managed", "# phroura:managed: older writer"} {
		for _, nl := range []string{"\n", "\r\n"} {
			t.Run(marker+nl, func(t *testing.T) {
				home := setupTestHome(t)
				name := path.Join(home, ".codex/rules/phroura.rules")
				old := marker + nl + "# private sentinel" + nl
				setupTestWrite(t, name, old)
				check := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--check"))
				want := []proto.SetupChange{{Op: proto.SetupOpReplace, Lines: 2, Text: string(codexRules())}}
				if check.Status != proto.SetupOutdated || check.Action != proto.SetupUpdate || check.Changed || !reflect.DeepEqual(check.Add, want) || len(check.Remove) != 2 || check.Remove[0].Text != "" || setupTestRead(t, name) != old {
					t.Fatalf("outdated rules: %+v", check)
				}
				updated := codexRulesTarget(t, setupTestOK(t, "--agent", "codex"))
				if updated.Status != proto.SetupOK || updated.Action != proto.SetupUpdate || !updated.Changed || setupTestRead(t, name) != strings.ReplaceAll(string(codexRules()), "\n", nl) {
					t.Fatalf("updated rules: %+v", updated)
				}
				if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0o640 {
					t.Fatal("rules permissions changed", err)
				}
				ready := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--check"))
				if ready.Status != proto.SetupOK || len(ready.Add) != 0 || ready.Remove[0].Text != string(codexRules()) {
					t.Fatalf("updated rules check: %+v", ready)
				}
			})
		}
	}
}

func TestSetupCodexRulesConflict(t *testing.T) {
	home := setupTestHome(t)
	name := path.Join(home, ".codex/rules/phroura.rules")
	for _, old := range []string{"", "# private sentinel\n", "\n# phroura:managed\n", " # phroura:managed\n"} {
		setupTestWrite(t, name, old)
		for _, flags := range [][]string{nil, {"--check"}, {"--dry-run"}} {
			code, r, stderr := setupTestRun(t, append([]string{"--agent", "codex"}, flags...)...)
			target := codexRulesTarget(t, r)
			if code != 1 || target.Status != proto.SetupConflict || target.Action != proto.SetupNone || target.Changed || target.Message != proto.SetupMessageCodexRulesConflict || len(target.Add) != 0 || len(target.Remove) != 0 || !strings.Contains(stderr, proto.SetupMessageCodexRulesConflict) || setupTestRead(t, name) != old {
				t.Fatalf("unowned rules: %d %+v %q", code, target, stderr)
			}
			b, _ := json.Marshal(r)
			if strings.Contains(string(b)+stderr, "private sentinel") {
				t.Fatal("unowned rules leaked")
			}
		}
		removed := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--remove"))
		if removed.Status != proto.SetupOK || removed.Action != proto.SetupNone || removed.Changed || len(removed.Remove) != 0 || setupTestRead(t, name) != old {
			t.Fatalf("unowned rules removed: %+v", removed)
		}
	}
}

func TestSetupCodexRulesRemove(t *testing.T) {
	for _, extra := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty directory", true: "other rules"}[extra], func(t *testing.T) {
			home := setupTestHome(t)
			dir := path.Join(home, ".codex/rules")
			name := path.Join(dir, "phroura.rules")
			setupTestWrite(t, name, "# phroura:managed: old\r\n# private sentinel\r\n")
			if extra {
				setupTestWrite(t, path.Join(dir, "user.rules"), "user rules\n")
			}
			removed := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--remove"))
			want := []proto.SetupChange{{Op: proto.SetupOpRemove, Lines: 2}}
			if !extra {
				want = append(want, proto.SetupChange{Op: proto.SetupOpRmdir, Path: dir})
			}
			if removed.Status != proto.SetupOK || removed.Action != proto.SetupDelete || !removed.Changed || !reflect.DeepEqual(removed.Remove, want) {
				t.Fatalf("old rules removal: %+v", removed)
			}
			if _, err := os.Lstat(name); !os.IsNotExist(err) {
				t.Fatal("rules file still exists", err)
			}
			if extra {
				if setupTestRead(t, path.Join(dir, "user.rules")) != "user rules\n" {
					t.Fatal("other rules changed")
				}
			} else if _, err := os.Lstat(dir); !os.IsNotExist(err) {
				t.Fatal("empty rules directory remains", err)
			}
		})
	}
}

func TestSetupCodexRulesSymlinks(t *testing.T) {
	for _, dangling := range []bool{false, true} {
		t.Run(map[bool]string{false: "file", true: "dangling"}[dangling], func(t *testing.T) {
			home := setupTestHome(t)
			name, referent := path.Join(home, ".codex/rules/phroura.rules"), path.Join(home, "referent")
			setupTestMkdir(t, path.Dir(name))
			if !dangling {
				setupTestWrite(t, referent, string(codexRules()))
			}
			if err := os.Symlink(referent, name); err != nil {
				t.Fatal(err)
			}
			if !dangling {
				check := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--check"))
				if !reflect.DeepEqual(check.Remove, []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: proto.SetupKeepSymlink}}) {
					t.Fatalf("symlink preview: %+v", check)
				}
			}
			removed := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--remove"))
			if removed.Status != proto.SetupOK || removed.Action != proto.SetupNone || removed.Changed || !reflect.DeepEqual(removed.Remove, []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: proto.SetupKeepSymlink}}) {
				t.Fatalf("symlink removal: %+v", removed)
			}
			if target, err := os.Readlink(name); err != nil || target != referent {
				t.Fatal("symlink changed", err)
			}
			if !dangling && setupTestRead(t, referent) != string(codexRules()) {
				t.Fatal("symlink referent changed")
			}
		})
	}
	t.Run("parent directory", func(t *testing.T) {
		home := setupTestHome(t)
		dir, real := path.Join(home, ".codex"), path.Join(home, "real-rules")
		setupTestMkdir(t, dir)
		setupTestWrite(t, path.Join(real, "phroura.rules"), string(codexRules()))
		if err := os.Symlink(real, path.Join(dir, "rules")); err != nil {
			t.Fatal(err)
		}
		removed := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--remove"))
		if !removed.Changed || len(removed.Remove) != 1 || removed.Remove[0].Op != proto.SetupOpRemove {
			t.Fatalf("parent link removal: %+v", removed)
		}
		if entries, err := os.ReadDir(real); err != nil || len(entries) != 0 {
			t.Fatal("real directory must remain empty", err)
		}
		if _, err := os.Readlink(path.Join(dir, "rules")); err != nil {
			t.Fatal("rules directory link removed", err)
		}
	})
}

func TestSetupCodexRulesNoHooks(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".codex")
	setupTestMkdir(t, dir)
	for _, mode := range []string{"--check", "--dry-run", "", "--remove"} {
		args := []string{"--agent", "codex", "--no-hooks"}
		if mode != "" {
			args = append(args, mode)
		}
		r := setupTestOK(t, args...)
		if len(r.Targets) != 1 || r.Targets[0].Kind != proto.SetupDocs {
			t.Fatalf("disabled rules: %+v", r)
		}
		if _, err := os.Lstat(path.Join(dir, "rules")); !os.IsNotExist(err) {
			t.Fatal("disabled rules created directory", err)
		}
	}
	name := path.Join(dir, "rules/phroura.rules")
	setupTestWrite(t, name, string(codexRules()))
	r := setupTestOK(t, "--agent", "codex", "--no-hooks", "--remove")
	if len(r.Targets) != 1 || r.Targets[0].Kind != proto.SetupDocs || setupTestRead(t, name) != string(codexRules()) {
		t.Fatalf("disabled rules removed: %+v", r)
	}
}

func TestSetupCodexRulesExpect(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".codex")
	name := path.Join(dir, "rules/phroura.rules")
	setupTestMkdir(t, dir)
	check := codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--check"))
	old := "# phroura:managed\n# older rules\n"
	setupTestWrite(t, name, old)
	code, r, _ := setupTestRun(t, "--agent", "codex", "--expect", name+"="+proto.SetupDigest(check.Add))
	target := codexRulesTarget(t, r)
	if code != 1 || target.Status != proto.SetupConflict || target.Message != proto.SetupMessageChangedSinceCheck || target.Changed || target.Action != proto.SetupNone || setupTestRead(t, name) != old {
		t.Fatalf("stale apply: %d %+v", code, target)
	}
	setupTestOK(t, "--agent", "codex")
	check = codexRulesTarget(t, setupTestOK(t, "--agent", "codex", "--check"))
	setupTestWrite(t, path.Join(dir, "rules/user.rules"), "user\n")
	code, r, _ = setupTestRun(t, "--agent", "codex", "--remove", "--expect", name+"="+proto.SetupDigest(check.Remove))
	target = codexRulesTarget(t, r)
	if code != 1 || target.Status != proto.SetupConflict || target.Message != proto.SetupMessageChangedSinceCheck || target.Changed || target.Action != proto.SetupNone || setupTestRead(t, name) != string(codexRules()) {
		t.Fatalf("stale remove: %d %+v", code, target)
	}
}
