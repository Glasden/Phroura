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

func piSetupTargets(r proto.SetupReport) []proto.SetupTarget {
	var targets []proto.SetupTarget
	for _, target := range r.Targets {
		if target.Agent == proto.AgentPi {
			targets = append(targets, target)
		}
	}
	return targets
}

func TestSetupPi(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", path.Join(t.TempDir(), "must-not-use"))
	home := setupTestHome(t)
	if os.Getenv("PI_CODING_AGENT_DIR") != "" {
		t.Fatal("setupTestHome did not clear pi's directory override")
	}
	dir := path.Join(home, ".pi/agent")
	r := setupTestOK(t, "--check")
	targets := piSetupTargets(r)
	if len(r.Targets) != 5 || r.Targets[0].Agent != proto.AgentClaude || r.Targets[1].Agent != proto.AgentCodex || r.Targets[2].Agent != proto.AgentPi ||
		len(targets) != 1 || targets[0].Kind != proto.SetupDirectory || targets[0].Path != dir || targets[0].Status != proto.SetupSkipped {
		t.Fatalf("missing pi directory: %+v", r)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("created the missing agent directory")
	}
	setupTestMkdir(t, dir)
	for _, mode := range []string{"--check", "--dry-run"} {
		targets = piSetupTargets(setupTestOK(t, mode))
		if len(targets) != 2 || targets[0].Kind != proto.SetupHooks || targets[1].Kind != proto.SetupDocs {
			t.Fatalf("pi targets: %+v", targets)
		}
		for _, target := range targets {
			if target.Status != proto.SetupMissing || target.Action != proto.SetupCreate || target.Changed {
				t.Fatalf("missing pi file: %+v", target)
			}
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Fatal("read-only setup created files")
		}
	}
	targets = piSetupTargets(setupTestOK(t))
	for _, target := range targets {
		if target.Status != proto.SetupOK || target.Action != proto.SetupCreate || !target.Changed {
			t.Fatalf("pi apply: %+v", target)
		}
		if info, err := os.Stat(target.Path); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatal("pi files must be private", err)
		}
		if info, err := os.Stat(path.Dir(target.Path)); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatal("pi parent directories must be private", err)
		}
	}
	extension := path.Join(dir, "extensions/phroura.ts")
	if setupTestRead(t, extension) != string(piExtension()) || setupTestRead(t, path.Join(dir, "skills/phroura/SKILL.md")) != string(setupSkill) {
		t.Fatal("pi setup wrote the wrong extension or skill")
	}
	before, _ := os.Stat(extension)
	for _, target := range piSetupTargets(setupTestOK(t, "--check")) {
		if target.Status != proto.SetupOK || target.Action != proto.SetupNone || target.Changed {
			t.Fatalf("pi verification: %+v", target)
		}
	}
	setupTestOK(t)
	after, _ := os.Stat(extension)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("unchanged extension was rewritten")
	}
	marker, _, _ := bytes.Cut(piExtensionTemplate, []byte{'\n'})
	old := string(marker) + "\n// old extension\n"
	setupTestWrite(t, extension, old)
	for _, mode := range []string{"--check", "--dry-run"} {
		target := piSetupTargets(setupTestOK(t, mode))[0]
		if target.Status != proto.SetupOutdated || target.Action != proto.SetupUpdate || target.Changed || setupTestRead(t, extension) != old {
			t.Fatalf("old owned extension: %+v", target)
		}
	}
	target := piSetupTargets(setupTestOK(t))[0]
	if target.Status != proto.SetupOK || target.Action != proto.SetupUpdate || !target.Changed || setupTestRead(t, extension) != string(piExtension()) {
		t.Fatalf("owned extension not updated: %+v", target)
	}
}

func TestSetupPiConflicts(t *testing.T) {
	home := setupTestHome(t)
	extension := path.Join(home, ".pi/agent/extensions/phroura.ts")
	marker, _, _ := bytes.Cut(piExtensionTemplate, []byte{'\n'})
	const message = "existing extensions/phroura.ts was not written by phroura; rename or remove it"
	for _, old := range []string{"", "// private sentinel user extension\n", "// phroura:managed: different marker\n", string(marker) + " changed\n"} {
		setupTestWrite(t, extension, old)
		for _, flags := range [][]string{nil, {"--check"}, {"--dry-run"}} {
			code, report, stderr := setupTestRun(t, flags...)
			targets := piSetupTargets(report)
			if code != 1 || len(targets) != 2 || targets[0].Status != proto.SetupConflict || targets[0].Action != proto.SetupNone || targets[0].Changed || targets[0].Message != message {
				t.Fatalf("unowned extension: code %d targets %+v", code, targets)
			}
			if setupTestRead(t, extension) != old || !strings.Contains(stderr, message) || strings.Contains(stderr, "private sentinel") {
				t.Fatal("conflict overwrote the file or exposed its content")
			}
		}
	}
	// The generic conflict type preserves Codex's fixed diagnostic and exit code.
	setupTestWrite(t, extension, string(piExtension()))
	setupTestWrite(t, path.Join(home, ".codex/config.toml"), "notify = ['private sentinel']\n")
	code, report, stderr := setupTestRun(t)
	i := slices.IndexFunc(report.Targets, func(t proto.SetupTarget) bool { return t.Agent == proto.AgentCodex && t.Kind == proto.SetupNotify })
	if code != 1 || i < 0 || report.Targets[i].Status != proto.SetupConflict || report.Targets[i].Message != "Codex notify has only one slot; merge the existing notify command manually" || strings.Contains(stderr, "private sentinel") {
		t.Fatalf("Codex conflict changed: code %d report %+v", code, report)
	}
}

func TestSetupPiDirectoryPriorityAndFlags(t *testing.T) {
	home := setupTestHome(t)
	envDir, explicit := path.Join(home, "environment"), path.Join(home, "explicit")
	setupTestMkdir(t, envDir)
	setupTestMkdir(t, explicit)
	t.Setenv("PI_CODING_AGENT_DIR", envDir)
	for _, tc := range []struct {
		dir  string
		args []string
	}{
		{envDir, nil},
		{explicit, []string{"--agent-dir", "pi=" + explicit}},
	} {
		targets := piSetupTargets(setupTestOK(t, append([]string{"--check"}, tc.args...)...))
		if len(targets) != 2 || targets[0].Path != path.Join(tc.dir, "extensions/phroura.ts") || targets[1].Path != path.Join(tc.dir, "skills/phroura/SKILL.md") {
			t.Fatalf("pi directory precedence: %+v", targets)
		}
	}
	for _, tc := range []struct{ flag, kind, name, absent string }{
		{"--no-hooks", proto.SetupDocs, "skills/phroura/SKILL.md", "extensions"},
		{"--no-docs", proto.SetupHooks, "extensions/phroura.ts", "skills"},
	} {
		dir := path.Join(home, tc.kind)
		setupTestMkdir(t, dir)
		targets := piSetupTargets(setupTestOK(t, "--agent-dir", "pi="+dir, tc.flag))
		if len(targets) != 1 || targets[0].Kind != tc.kind || targets[0].Path != path.Join(dir, tc.name) || !targets[0].Changed {
			t.Fatalf("pi flag %s: %+v", tc.flag, targets)
		}
		if _, err := os.Stat(path.Join(dir, tc.absent)); !os.IsNotExist(err) {
			t.Fatal("disabled pi target created a directory")
		}
	}
	if targets := piSetupTargets(setupTestOK(t, "--agent-dir", "pi="+explicit, "--no-hooks", "--no-docs")); len(targets) != 0 {
		t.Fatalf("disabled pi targets: %+v", targets)
	}
}
