package view

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// shellArgs says how a shell runs a line with nothing of the user's in the way,
// as the helper's syntax check does (internal/helper/spawn_launch.go).
func shellArgs(name, line string) []string {
	switch name {
	case "zsh":
		return []string{"-f", "-c", line}
	case "fish":
		return []string{"--no-config", "-c", line}
	}
	return []string{"-c", line}
}

// TestPresetLinesThroughShells runs what presets compile to in each shell there is
// here, a stand-in for the agent writing down the words it got: they are the same
// in every shell, and what a system prompt or the prompt says arrives to the byte.
// The real agents' reading of these words is in spikes/08-preset-flags.
func TestPresetLinesThroughShells(t *testing.T) {
	const system = "He said \"hi\" and 'bye'\n\n$HOME `id` \\n \\u0041 $(id) 100% *?~\n中文 #x\ntrue"
	const prompt = "the \"task\"\n$HOME `id`\n中文"
	quoted, err := json.Marshal(system)
	if err != nil {
		t.Fatal(err)
	}
	sub := Subagents{HideFooter: map[string]bool{proto.AgentClaude: true, proto.AgentCodex: true}}

	dir := t.TempDir()
	out := filepath.Join(dir, "argv")
	stub := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\0' \"$a\"; done > \"$ARGV_OUT\"\n"
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	systemFile, promptFile, resultFile := filepath.Join(dir, "system"), filepath.Join(dir, "prompt"), filepath.Join(dir, "result")
	if err := os.WriteFile(promptFile, []byte(prompt+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	claudeSettings := `{"fastMode":true,"statusLine":{"type":"command","command":"true"}}`
	claudeFlags := []string{"--model", "claude-opus-5-5", "--effort", "high", "--permission-mode", "plan"}
	codexFlags := []string{"-m", "gpt-x", "-c", `model_reasoning_effort="high"`, "--sandbox", "read-only", "-c", `service_tier="priority"`}
	join := func(parts ...[]string) []string {
		var all []string
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}
	entry := func(kind, mode string) Preset {
		e := Preset{Name: "p", Kind: kind, Mode: mode, Effort: "high", Tier: "fast", System: system, Args: `--extra 'a b'`}
		if kind == proto.AgentClaude {
			e.Model, e.Permission = "claude-opus-5-5", "plan"
		} else {
			e.Model, e.Permission = "gpt-x", "read-only"
		}
		return e
	}
	const tuiTail = ` -- "$(cat "$PHROURA_PROMPT_FILE")"`
	extra := []string{"--extra", "a b"}
	cases := []struct {
		name   string
		kind   string
		mode   string
		resume bool
		want   []string
	}{
		{"claude exec", proto.AgentClaude, proto.SpawnModeExec, false,
			join([]string{"-p", "--output-format", "json"}, claudeFlags, []string{"--settings", `{"fastMode":true}`, "--append-system-prompt", system}, extra)},
		{"claude exec resume", proto.AgentClaude, proto.SpawnModeExec, true,
			join([]string{"-p", "--output-format", "json"}, claudeFlags, []string{"--settings", `{"fastMode":true}`, "--append-system-prompt", system}, extra, []string{"--resume", "session-123"})},
		{"claude tui", proto.AgentClaude, proto.SpawnModeTUI, false,
			join(claudeFlags, []string{"--settings", claudeSettings, "--append-system-prompt", system}, extra, []string{"--", prompt})},
		{"claude tui resume", proto.AgentClaude, proto.SpawnModeTUI, true,
			join(claudeFlags, []string{"--settings", claudeSettings, "--append-system-prompt", system}, extra, []string{"--resume", "session-123", "--", prompt})},
		{"codex exec", proto.AgentCodex, proto.SpawnModeExec, false,
			join([]string{"exec", "--skip-git-repo-check"}, codexFlags, []string{"-c", "developer_instructions=" + string(quoted)}, extra, []string{"-o", resultFile, "-"})},
		{"codex exec resume", proto.AgentCodex, proto.SpawnModeExec, true,
			join([]string{"exec", "--skip-git-repo-check"}, codexFlags, []string{"-c", "developer_instructions=" + string(quoted)}, extra, []string{"resume", "session-123", "-o", resultFile, "-"})},
		{"codex tui", proto.AgentCodex, proto.SpawnModeTUI, false,
			join([]string{"--no-daemon"}, codexFlags, []string{"-c", "tui.status_line=[]", "-c", "developer_instructions=" + string(quoted)}, extra, []string{"--", prompt})},
		{"codex tui resume", proto.AgentCodex, proto.SpawnModeTUI, true,
			join([]string{"--no-daemon"}, codexFlags, []string{"-c", "tui.status_line=[]", "-c", "developer_instructions=" + string(quoted)}, extra, []string{"resume", "session-123", "--", prompt})},
	}
	found := 0
	for _, shell := range []string{"sh", "bash", "dash", "zsh", "fish"} {
		path, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		// fish before 3.4 has no $() in quotes; the helper refuses it for these lines.
		if probe, err := exec.Command(path, shellArgs(shell, `echo "$(echo ok)"`)...).Output(); err != nil || strings.TrimSpace(string(probe)) != "ok" {
			continue
		}
		found++
		for _, tc := range cases {
			t.Run(shell+"/"+tc.name, func(t *testing.T) {
				e := entry(tc.kind, tc.mode)
				sub := sub
				sub.Presets = []Preset{e}
				var p ResolvedPreset
				for _, r := range ResolvePresets(DefaultAgents(), sub) {
					if r.Kind == tc.kind && r.Name == "p" {
						p = r
					}
				}
				if p.Command == "" || !p.Usable() {
					t.Fatalf("not usable: %+v", p)
				}
				if err := os.WriteFile(systemFile, []byte(p.SystemPayload), 0o600); err != nil {
					t.Fatal(err)
				}
				line := p.Command
				if tc.resume {
					line = strings.ReplaceAll(p.Resume, "{id}", "session-123")
				}
				if tc.mode == proto.SpawnModeTUI {
					line += tuiTail
				}
				if err := os.Remove(out); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				cmd := exec.Command(path, shellArgs(shell, line)...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "ARGV_OUT="+out,
					proto.SpawnEnvSystemFile+"="+systemFile, proto.SpawnEnvPromptFile+"="+promptFile, proto.SpawnEnvResultFile+"="+resultFile)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s\nline: %s", err, output, line)
				}
				raw, err := os.ReadFile(out)
				if err != nil {
					t.Fatalf("the agent did not run: %v\nline: %s", err, line)
				}
				got := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
				if strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") {
					t.Errorf("words:\n got %q\nwant %q\nline: %s", got, tc.want, line)
				}
			})
		}
	}
	if found == 0 {
		t.Skip("no shell here")
	}
}
