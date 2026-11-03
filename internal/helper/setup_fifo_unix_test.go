//go:build unix

package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

// Run in a separate process so the pre-fix blocking open can be killed without
// leaving goroutines behind or letting one timed-out case affect the next HOME.
func TestSetupFIFOProcess(t *testing.T) {
	raw := os.Getenv("PHROURA_TEST_FIFO_ARGS")
	if raw == "" {
		return
	}
	var args []string
	if json.Unmarshal([]byte(raw), &args) != nil {
		os.Exit(2)
	}
	if len(args) == 2 && args[0] == "readfile" {
		name := path.Join(os.Getenv("HOME"), "fifo")
		valid := false
		switch args[1] {
		case "regular":
			f, err := openRegularFile(name)
			valid = errors.Is(err, errNotRegularFile)
			if f != nil {
				f.Close()
			}
		case "directory":
			f, err := openDirectory(name)
			valid = err != nil
			if f != nil {
				f.Close()
			}
		case "token":
			_, err := readToken(name)
			valid = err != nil
		case "proc":
			_, err := readFileLimit(name, 1024)
			valid = err != nil
		case "transcript":
			scan := sessionScan{ctx: context.Background(), cache: &sessionCache{}}
			_, _, ok := scan.readWindows(name, 0, 1024, true)
			valid = !ok
		case "sessions-directory":
			scan := sessionScan{ctx: context.Background()}
			visited := false
			scan.readDir(name, func(os.DirEntry) { visited = true })
			valid = !visited
		case "resolved":
			valid = setupRealFile(name) == name
		}
		if valid {
			os.Exit(0)
		}
		os.Exit(1)
	}
	code := Run(Env{Getenv: os.Getenv, LookPath: func(string) (string, error) { return "", exec.ErrNotFound }}, args, os.Stdout, os.Stderr)
	os.Exit(code)
}

func TestSetupFIFOReportsComplete(t *testing.T) {
	for _, tc := range []struct {
		name, file, kind, agent string
		link, extra             bool
	}{
		{name: "path-link", file: ".bashrc", kind: proto.SetupPath, link: true},
		{name: "path-direct", file: ".zshrc", kind: proto.SetupPath},
		{name: "tmux", file: ".tmux.conf", kind: proto.SetupTmux},
		{name: "tmux-link", file: ".tmux.conf", kind: proto.SetupTmux, link: true},
		{name: "tmux-extra", file: ".config/tmux/tmux.conf", kind: proto.SetupTmux, extra: true},
		{name: "codex-config", file: ".codex/config.toml", kind: proto.SetupNotify, agent: proto.AgentCodex},
		{name: "codex-hooks", file: ".codex/hooks.json", kind: proto.SetupHooks, agent: proto.AgentCodex},
		{name: "codex-rules", file: ".codex/rules/phroura.rules", kind: proto.SetupRules, agent: proto.AgentCodex},
		{name: "codex-docs", file: ".codex/AGENTS.md", kind: proto.SetupDocs, agent: proto.AgentCodex},
		{name: "claude-hooks", file: ".claude/settings.json", kind: proto.SetupHooks, agent: proto.AgentClaude},
		{name: "claude-docs", file: ".claude/skills/phroura/SKILL.md", kind: proto.SetupDocs, agent: proto.AgentClaude},
		{name: "pi-extension", file: ".pi/agent/extensions/phroura.ts", kind: proto.SetupHooks, agent: proto.AgentPi},
		{name: "pi-docs-link", file: ".pi/agent/skills/phroura/SKILL.md", kind: proto.SetupDocs, agent: proto.AgentPi, link: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupTestHome(t)
			for _, dir := range []string{".claude", ".codex", ".pi/agent"} {
				setupTestMkdir(t, path.Join(home, dir))
			}
			if tc.extra {
				setupTestWrite(t, path.Join(home, ".tmux.conf"), tmuxSetupBlock()+"\n")
			}
			name := path.Join(home, tc.file)
			setupTestMkdir(t, path.Dir(name))
			fifo := name
			if tc.link {
				fifo = path.Join(home, "fifo")
				if err := os.Symlink(fifo, name); err != nil {
					t.Fatal(err)
				}
			}
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"setup", "--json", "--check", "--path", "--tmux"}
			raw, _ := json.Marshal(args)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSetupFIFOProcess$")
			cmd.Env = []string{"HOME=" + home, "PHROURA_TEST_FIFO_ARGS=" + string(raw)}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err = cmd.Run()
			if ctx.Err() != nil {
				t.Fatal("setup hung while opening a FIFO (5s deadline)")
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("exit=%v stderr=%q", err, stderr.String())
			}
			var r proto.SetupReport
			if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
				t.Fatalf("incomplete report: %v", err)
			}
			want := 11
			if tc.extra {
				want++
			}
			if len(r.Targets) != want {
				t.Fatalf("got %d targets, want %d", len(r.Targets), want)
			}
			found, healthy := false, false
			for _, target := range r.Targets {
				if target.Path == name && target.Kind == tc.kind && target.Agent == tc.agent {
					found = true
					if target.Status != proto.SetupError || target.Message != proto.SetupMessageNotRegular || target.Changed {
						t.Fatalf("FIFO target: %+v", target)
					}
				}
				healthy = healthy || target.Agent != tc.agent && target.Agent != "" && target.Status == proto.SetupMissing
			}
			if !found || !healthy {
				t.Fatal("FIFO failure hid its target or stopped independent targets")
			}
			if info, err := os.Stat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				t.Fatal("FIFO was replaced", err)
			}
		})
	}
}

func TestHelperFileReadersRejectFIFO(t *testing.T) {
	for _, reader := range []string{"regular", "directory", "token", "proc", "transcript", "sessions-directory", "resolved"} {
		t.Run(reader, func(t *testing.T) {
			home := setupTestHome(t)
			if err := syscall.Mkfifo(path.Join(home, "fifo"), 0o600); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal([]string{"readfile", reader})
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSetupFIFOProcess$")
			cmd.Env = []string{"HOME=" + home, "PHROURA_TEST_FIFO_ARGS=" + string(raw)}
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatal("reader blocked on FIFO")
			}
			if err != nil {
				t.Fatalf("reader did not reject FIFO: %v %q", err, output)
			}
		})
	}
}
