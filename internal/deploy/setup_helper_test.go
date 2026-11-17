package deploy_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"testing"

	"phroura/internal/deploy"
	"phroura/internal/helper"
	"phroura/internal/proto"
)

func TestSetupReportFromHelper(t *testing.T) {
	for _, tc := range []struct {
		name              string
		claude, codex, pi string
	}{
		{"both exist", "directory", "directory", "missing"},
		{"both missing", "missing", "missing", "missing"},
		{"only claude", "directory", "missing", "missing"},
		{"only codex", "missing", "directory", "missing"},
		{"unusable claude", "file", "directory", "missing"},
		{"unusable codex", "directory", "file", "missing"},
		{"all exist", "directory", "directory", "directory"},
		{"only pi", "missing", "missing", "directory"},
		{"unusable pi", "directory", "directory", "file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			for _, spec := range proto.Agents {
				if spec.SetupEnv != "" {
					t.Setenv(spec.SetupEnv, "")
				}
			}
			opts := deploy.SetupOptions{Check: true, Dirs: map[string][]string{}}
			args := []string{"setup", "--json", "--check"}
			states := map[string]string{proto.AgentClaude: tc.claude, proto.AgentCodex: tc.codex, proto.AgentPi: tc.pi}
			for _, spec := range proto.SetupAgents() {
				dir := path.Join(home, spec.SetupDefault)
				switch states[spec.Kind] {
				case "directory":
					if err := os.MkdirAll(path.Join(dir, spec.SetupRequiredDir), 0o700); err != nil {
						t.Fatal(err)
					}
				case "file":
					if err := os.MkdirAll(path.Dir(dir), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				opts.Dirs[spec.Kind] = []string{dir}
				args = append(args, "--agent-dir", spec.Kind+"="+dir)
			}
			var out, stderr bytes.Buffer
			code := helper.Run(helper.Env{Getenv: os.Getenv}, args, &out, &stderr)
			wantCode := 0
			if tc.claude == "file" || tc.codex == "file" || tc.pi == "file" {
				wantCode = 1
			}
			if code != wantCode {
				t.Fatalf("setup exit = %d, want %d; stderr %q", code, wantCode, stderr.String())
			}
			var report proto.SetupReport
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if !deploy.ValidSetupReport(report, opts) {
				t.Fatalf("helper report rejected: %s", out.String())
			}
			for _, dir := range opts.Dirs {
				if entries, err := os.ReadDir(dir[0]); err == nil && len(entries) != 0 {
					t.Fatal("check wrote agent files")
				}
			}
		})
	}
}

func TestSetupCodexReportFromHelperApply(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	opts := deploy.SetupOptions{Dirs: map[string][]string{}}
	args := []string{"setup", "--json"}
	for _, spec := range proto.SetupAgents() {
		if spec.SetupEnv != "" {
			t.Setenv(spec.SetupEnv, "")
		}
		dir := path.Join(home, spec.SetupDefault)
		if spec.Kind == proto.AgentCodex {
			if err := os.MkdirAll(path.Join(dir, spec.SetupRequiredDir), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		opts.Dirs[spec.Kind] = []string{dir}
		args = append(args, "--agent-dir", spec.Kind+"="+dir)
	}
	for i := 0; i < 3; i++ {
		var out, stderr bytes.Buffer
		code := helper.Run(helper.Env{Getenv: os.Getenv}, args, &out, &stderr)
		if code != 0 || stderr.Len() != 0 {
			t.Fatal(code, stderr.String())
		}
		var report proto.SetupReport
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
		if !deploy.ValidSetupReport(report, opts) {
			t.Fatal("helper report rejected", out.String())
		}
		if len(report.Targets) != 7 {
			t.Fatal(report)
		}
		for j, target := range report.Targets[1:5] {
			wantKinds := []string{proto.SetupHooks, proto.SetupNotify, proto.SetupRules, proto.SetupDocs}
			wantNames := []string{"hooks.json", "config.toml", "rules/phroura.rules", "AGENTS.md"}
			wantStatus := proto.SetupOK
			if j == 0 {
				wantStatus = proto.SetupUntrusted
			}
			if target.Agent != proto.AgentCodex || target.Kind != wantKinds[j] || target.Path != path.Join(opts.Dirs[proto.AgentCodex][0], wantNames[j]) || target.Status != wantStatus || target.Changed != (i == 0) {
				t.Fatal(target)
			}
			if i == 0 && target.Action != proto.SetupCreate || i > 0 && target.Action != proto.SetupNone {
				t.Fatal(target)
			}
		}
		// The third invocation validates check's unchanged untrusted report too.
		if i == 1 {
			opts.Check = true
			args = append(args, "--check")
		}
	}
}

// A real helper in an isolated HOME exercises the full report boundary without
// a real tmux process. Unavailable tmux must still offer block removal.
func TestSetupPreviewAndRemovalReportsFromHelper(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	opts := deploy.SetupOptions{Check: true, Home: home, Path: true, Tmux: true, Dirs: map[string][]string{}}
	args := []string{"setup", "--json", "--check", "--path", "--tmux"}
	for _, spec := range proto.SetupAgents() {
		if spec.SetupEnv != "" {
			t.Setenv(spec.SetupEnv, "")
		}
		dir := path.Join(home, spec.SetupDefault)
		if err := os.MkdirAll(path.Join(dir, spec.SetupRequiredDir), 0o700); err != nil {
			t.Fatal(err)
		}
		opts.Dirs[spec.Kind] = []string{dir}
		args = append(args, "--agent-dir", spec.Kind+"="+dir)
	}
	for name, text := range map[string]string{".bashrc": "# user\n", ".tmux.conf": "# phroura:begin\n# old managed block\n# phroura:end\n"} {
		if err := os.WriteFile(path.Join(home, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args []string, o deploy.SetupOptions) proto.SetupReport {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := helper.Run(helper.Env{Getenv: os.Getenv, LookPath: func(string) (string, error) { return "", exec.ErrNotFound }}, args, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("helper failed: %d", code)
		}
		var r proto.SetupReport
		if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if !deploy.ValidSetupReport(r, o) {
			t.Fatal("helper's new report rejected")
		}
		return r
	}
	check := run(args, opts)
	last := check.Targets[len(check.Targets)-1]
	if last.Status != proto.SetupSkipped || len(last.Remove) == 0 || last.Running == nil || *last.Running {
		t.Fatal(last)
	}
	// Write and remove one selected agent, including its owned directories.
	agent := proto.AgentClaude
	dir := opts.Dirs[agent][0]
	applyOpts := deploy.SetupOptions{Agents: []string{agent}, Dirs: map[string][]string{agent: {dir}}}
	applyArgs := []string{"setup", "--json", "--agent", agent, "--agent-dir", agent + "=" + dir}
	run(applyArgs, applyOpts)
	applyOpts.Remove = true
	run(append(applyArgs, "--remove"), applyOpts)
	// No executable is needed to remove the tmux block.
	undo := deploy.SetupOptions{Tmux: true, NoAgents: true, Remove: true, Expect: map[string]string{last.Path: proto.SetupDigest(last.Remove)}}
	run([]string{"setup", "--json", "--tmux", "--no-agents", "--remove", "--expect", last.Path + "=" + undo.Expect[last.Path]}, undo)
}

func TestSetupNamedHooksReportFromHelper(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := path.Join(home, "agent")
	if err := os.MkdirAll(path.Join(dir, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	opts := deploy.SetupOptions{Agents: []string{proto.AgentAgy}, Dirs: map[string][]string{proto.AgentAgy: {dir}}}
	run := func(mode string) proto.SetupTarget {
		t.Helper()
		o := opts
		args := []string{"setup", "--json", "--agent", proto.AgentAgy, "--agent-dir", proto.AgentAgy + "=" + dir}
		if mode == proto.SetupCheck {
			o.Check = true
			args = append(args, "--check")
		} else if mode == proto.SetupRemove {
			o.Remove = true
			args = append(args, "--remove")
		}
		var out, stderr bytes.Buffer
		code := helper.Run(helper.Env{Getenv: os.Getenv}, args, &out, &stderr)
		var r proto.SetupReport
		if code != 0 || stderr.Len() != 0 || json.Unmarshal(out.Bytes(), &r) != nil || !deploy.ValidSetupReport(r, o) || len(r.Targets) != 2 {
			t.Fatalf("mode %s code %d report %s error %s", mode, code, out.String(), stderr.String())
		}
		return r.Targets[0]
	}
	if got := run(proto.SetupCheck); got.Status != proto.SetupMissing || got.Action != proto.SetupCreate {
		t.Fatal(got)
	}
	run(proto.SetupApply)
	if got := run(proto.SetupCheck); got.Status != proto.SetupOK || len(got.Add) != 0 {
		t.Fatal(got)
	}
	name := path.Join(dir, "config/hooks.json")
	if err := os.WriteFile(name, []byte("\xef\xbb\xbf"+`{"user":17,"phroura":{"Stop":[{"command":"phroura hook agy old"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := run(proto.SetupCheck); got.Status != proto.SetupOutdated || len(got.Add) != 1 || got.Add[0].Op != proto.SetupOpReplace {
		t.Fatal(got)
	}
	run(proto.SetupApply)
	run(proto.SetupRemove)
	data, err := os.ReadFile(name)
	if err != nil || !bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || !bytes.Contains(data, []byte(`"user":17`)) {
		t.Fatal("user bytes or BOM changed", err)
	}
}
