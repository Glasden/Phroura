package deploy_test

import (
	"bytes"
	"encoding/json"
	"os"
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
					if err := os.MkdirAll(dir, 0o700); err != nil {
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
