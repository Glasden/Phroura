package view

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func checkPresetLines(t *testing.T, p ResolvedPreset) {
	t.Helper()
	for _, line := range []string{p.Command, p.Resume} {
		if line == "" {
			continue
		}
		if !proto.ValidInputLine(line) {
			t.Fatalf("invalid command line: %q", line)
		}
		for _, shellLine := range []string{line, strings.ReplaceAll(line, "{id}", "session-123")} {
			if out, err := exec.Command("sh", "-n", "-c", shellLine).CombinedOutput(); err != nil {
				t.Fatalf("sh syntax: %q: %v: %s", shellLine, err, out)
			}
		}
	}
}

func presetHas(p ResolvedPreset, code PresetProblemCode) bool {
	return slices.ContainsFunc(p.Problems, func(p PresetProblem) bool { return p.Code == code })
}

func TestPresetDefaultsIdentity(t *testing.T) {
	for _, agents := range [][]Agent{
		nil, DefaultAgents(),
		{{Kind: proto.AgentClaude, Command: "wrapper claude", Resume: "wrapper continue --resume {id}"}, {Kind: proto.AgentCodex, Command: "wrapper codex --no-daemon", Resume: "wrapper continue resume {id}"}},
		{{Kind: proto.AgentClaude, Command: "custom claude", Resume: "custom resume {id} --last"}, {Kind: proto.AgentCodex, Command: "custom codex --no-daemon", Resume: "custom resume {id} --last"}},
	} {
		got := ResolvePresets(agents, Subagents{})
		if len(got) != 6 {
			t.Fatalf("default count = %d", len(got))
		}
		for i, p := range got {
			a := presetAgent(agents, p.Kind)
			command, resume := a.LaunchCommand(), a.ResumeCommand()
			if p.Mode == proto.SpawnModeExec {
				command, resume = expectedExec(p.Kind)
			}
			if p.Command != command || p.Resume != resume || !p.Usable() || len(p.Problems) != 0 || !p.Builtin || p.Overlaid || p.Raw || p.Entry != (Preset{Name: p.Name, Kind: p.Kind, Mode: p.Mode}) {
				t.Fatalf("default differs: %+v; want %q / %q", p, command, resume)
			}
			if i > 0 && got[i-1].Kind+"/"+got[i-1].Name >= p.Kind+"/"+p.Name {
				t.Fatal("presets unsorted")
			}
			checkPresetLines(t, p)
		}
	}
}

func TestPresetFieldsAndPositions(t *testing.T) {
	type expected struct{ kind, launch, execArgs, tail, resume string }
	for _, harness := range []expected{
		{proto.AgentClaude, "claude", "-p --output-format json", `< "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`, "--resume {id}"},
		{proto.AgentCodex, "codex --no-daemon", "exec --skip-git-repo-check", `-o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`, "resume {id}"},
	} {
		for _, mode := range []string{proto.SpawnModeTUI, proto.SpawnModeExec} {
			for _, tc := range []struct {
				name          string
				change        func(*Preset, *Subagents)
				claude, codex string
			}{
				{"model", func(p *Preset, _ *Subagents) { p.Model = "model[1m]" }, "--model 'model[1m]'", "-m 'model[1m]'"},
				{"modelBare", func(p *Preset, _ *Subagents) { p.Model = "org/model@v1:latest" }, "--model org/model@v1:latest", "-m org/model@v1:latest"},
				{"effort", func(p *Preset, _ *Subagents) { p.Effort = "high" }, "--effort high", `-c 'model_reasoning_effort="high"'`},
				{"permission", func(p *Preset, _ *Subagents) {
					if p.Kind == proto.AgentClaude {
						p.Permission = "acceptEdits"
					} else {
						p.Permission = "workspace-write"
					}
				}, "--permission-mode acceptEdits", "--sandbox workspace-write"},
				{"tierFast", func(p *Preset, _ *Subagents) { p.Tier = "fast" }, `--settings '{"fastMode":true}'`, `-c 'service_tier="priority"'`},
				{"tierStandard", func(p *Preset, _ *Subagents) { p.Tier = "standard" }, `--settings '{"fastMode":false}'`, `-c 'service_tier="default"'`},
				{"footer", func(p *Preset, s *Subagents) { s.HideFooter = map[string]bool{p.Kind: true} }, `--settings '{"statusLine":{"type":"command","command":"true"}}'`, `-c 'tui.status_line=[]'`},
				{"system", func(p *Preset, _ *Subagents) { p.System = "instructions" }, `--append-system-prompt "$(cat "$PHROURA_SYSTEM_FILE")"`, `-c developer_instructions="$(cat "$PHROURA_SYSTEM_FILE")"`},
				{"args", func(p *Preset, _ *Subagents) { p.Args = "--extra value" }, "--extra value", "--extra value"},
				{"base", func(p *Preset, _ *Subagents) { p.Base = "wrapper harness --no-daemon" }, "", ""},
			} {
				t.Run(harness.kind+"/"+mode+"/"+tc.name, func(t *testing.T) {
					entry := Preset{Name: "worker", Kind: harness.kind, Mode: mode}
					var s Subagents
					tc.change(&entry, &s)
					p := CheckPreset(nil, s, entry, "")
					middle := tc.claude
					if harness.kind == proto.AgentCodex {
						middle = tc.codex
					}
					if tc.name == "footer" && mode == proto.SpawnModeExec {
						middle = ""
					}
					launch := harness.launch
					if entry.Base != "" {
						launch = entry.Base
					}
					wantCommand := strings.TrimSpace(launch + " " + middle)
					wantResume := strings.TrimSpace(wantCommand + " " + harness.resume)
					if mode == proto.SpawnModeExec {
						program := harness.kind
						if entry.Base != "" {
							program = entry.Base
						}
						head := strings.TrimSpace(program + " " + harness.execArgs + " " + middle)
						wantCommand = head + " " + harness.tail
						wantResume = head + " " + harness.resume + " " + harness.tail
					}
					if !p.Usable() || p.Command != wantCommand || p.Resume != wantResume {
						t.Fatalf("got %+v; want %q / %q", p, wantCommand, wantResume)
					}
					checkPresetLines(t, p)
				})
			}
		}
	}
}

func TestPresetAllFieldsAndSettingsJSON(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex} {
		for _, mode := range []string{proto.SpawnModeTUI, proto.SpawnModeExec} {
			entry := Preset{Name: "all", Kind: kind, Mode: mode, Model: "opus", Effort: "max", Tier: "fast", System: "system", Args: "--last"}
			permission, model, effort, tierFooter, system := "acceptEdits", "--model opus", "--effort max", `--settings '{"fastMode":true,"statusLine":{"type":"command","command":"true"}}'`, `--append-system-prompt "$(cat "$PHROURA_SYSTEM_FILE")"`
			if mode == proto.SpawnModeExec {
				tierFooter = `--settings '{"fastMode":true}'`
			}
			if kind == proto.AgentCodex {
				permission, model, effort, tierFooter, system = "read-only", "-m opus", `-c 'model_reasoning_effort="max"'`, `-c 'service_tier="priority"'`, `-c developer_instructions="$(cat "$PHROURA_SYSTEM_FILE")"`
				if mode == proto.SpawnModeTUI {
					tierFooter += ` -c 'tui.status_line=[]'`
				}
			}
			entry.Permission = permission
			p := CheckPreset(nil, Subagents{HideFooter: map[string]bool{kind: true}}, entry, "")
			flag := "--permission-mode "
			if kind == proto.AgentCodex {
				flag = "--sandbox "
			}
			flags := strings.Join([]string{model, effort, flag + permission, tierFooter, system, "--last"}, " ")
			if !p.Usable() || !strings.Contains(p.Command, flags) || !strings.Contains(p.Resume, flags) {
				t.Fatalf("flags misplaced: %+v; want %s", p, flags)
			}
			if kind == proto.AgentClaude {
				for _, line := range []string{p.Command, p.Resume} {
					if strings.Count(line, "--settings") != 1 || strings.Contains(line, "null") {
						t.Fatalf("bad settings: %s", line)
					}
					_, after, _ := strings.Cut(line, "--settings '")
					settings, _, _ := strings.Cut(after, "'")
					var value map[string]any
					if err := json.Unmarshal([]byte(settings), &value); err != nil {
						t.Fatal(err)
					}
					if value["fastMode"] != true || (value["statusLine"] != nil) != (mode == proto.SpawnModeTUI) {
						t.Fatalf("bad settings JSON: %s", settings)
					}
				}
			}
			checkPresetLines(t, p)
		}
	}
}

func TestPresetCustomResumeInsertion(t *testing.T) {
	for _, tc := range []struct{ resume, want string }{
		{"wrapper --resume {id}", "wrapper --model opus --extra --resume {id}"},
		{"wrapper {id} --last", "wrapper {id} --last --model opus --extra"},
	} {
		entry := Preset{Name: "worker", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI, Model: "opus", Args: "--extra"}
		p := CheckPreset([]Agent{{Kind: entry.Kind, Command: "custom launch", Resume: tc.resume}}, Subagents{}, entry, "")
		if p.Command != "custom launch --model opus --extra" || p.Resume != tc.want {
			t.Fatalf("custom resume: %+v", p)
		}
		checkPresetLines(t, p)
	}
}

// TestPresetDelegateDisablesAsk: a delegation runs the preset's lines with
// the question dialog turned off where the harness has a flag for it, placed
// after every other flag so that it swallows no value; spawn's lines and a
// raw command stay as they are (ADR-0027).
func TestPresetDelegateDisablesAsk(t *testing.T) {
	const ask = "--disallowedTools AskUserQuestion"
	for _, mode := range []string{proto.SpawnModeTUI, proto.SpawnModeExec} {
		entry := Preset{Name: "worker", Kind: proto.AgentClaude, Mode: mode, Model: "opus", System: "rules", Args: "--extra value"}
		p := CheckPreset(nil, Subagents{}, entry, "")
		if strings.Contains(p.Command, ask) || strings.Contains(p.Resume, ask) {
			t.Fatalf("%s: spawn's lines changed: %+v", mode, p)
		}
		system := `--append-system-prompt "$(cat "$PHROURA_SYSTEM_FILE")"`
		if p.DelegateCommand != strings.Replace(p.Command, system, system+" "+ask, 1) ||
			p.DelegateResume != strings.Replace(p.Resume, system, system+" "+ask, 1) ||
			!strings.Contains(p.DelegateResume, ask+" --extra value") {
			t.Fatalf("%s: delegate lines %q / %q", mode, p.DelegateCommand, p.DelegateResume)
		}
		checkPresetLines(t, ResolvedPreset{Command: p.DelegateCommand, Resume: p.DelegateResume})
	}
	def := CheckPreset(nil, Subagents{}, Preset{Name: "default", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI}, "")
	if def.Command != "claude" || def.DelegateCommand != "claude "+ask || def.DelegateResume != "claude "+ask+" --resume {id}" {
		t.Fatalf("default: %+v", def)
	}
	for _, mode := range []string{proto.SpawnModeTUI, proto.SpawnModeExec} {
		p := CheckPreset(nil, Subagents{}, Preset{Name: "worker", Kind: proto.AgentCodex, Mode: mode, Model: "gpt-x"}, "")
		if p.DelegateCommand != p.Command || p.DelegateResume != p.Resume {
			t.Fatalf("codex has no flag, yet its lines differ: %+v", p)
		}
	}
	raw := CheckPreset(nil, Subagents{}, Preset{Name: "raw", Kind: proto.AgentClaude, Mode: proto.SpawnModeExec, Command: "wrapper > out", Resume: "wrapper {id}"}, "")
	if raw.DelegateCommand != raw.Command || raw.DelegateResume != raw.Resume {
		t.Fatalf("raw command changed: %+v", raw)
	}
}

func TestPresetSystemPayload(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex} {
		for _, mode := range []string{proto.SpawnModeTUI, proto.SpawnModeExec} {
			for _, tc := range []struct{ common, entry, want string }{
				{"", "true", "true"}, {"", `"引号开头`, `"引号开头`}, {"", "多行\n中文 <>&\nnext\u2028line", "多行\n中文 <>&\nnext\u2028line"},
				{"common", "preset", "common\n\npreset"}, {" common ", "", "common"}, {"", " preset ", "preset"}, {"", "", ""},
			} {
				p := CheckPreset(nil, Subagents{SystemPrompt: tc.common}, Preset{Name: "worker", Kind: kind, Mode: mode, System: tc.entry}, "")
				payload := p.SystemPayload
				if kind == proto.AgentCodex && tc.want != "" {
					if err := json.Unmarshal([]byte(payload), &payload); err != nil {
						t.Fatal(err)
					}
					if strings.Contains(p.SystemPayload, `\u003c`) || strings.Contains(p.SystemPayload, `\u003e`) || strings.Contains(p.SystemPayload, `\u0026`) {
						t.Fatal("HTML escaped")
					}
				}
				if !p.Usable() || p.System != tc.want || payload != tc.want || strings.Contains(p.Command, "PHROURA_SYSTEM_FILE") != (tc.want != "") {
					t.Fatalf("system mismatch: %+v", p)
				}
				checkPresetLines(t, p)
			}
		}
	}
}

func TestPresetRawAndSplit(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex, proto.AgentPi, proto.AgentGemini} {
		for _, split := range []string{"", "skip", "join"} {
			entry := Preset{Name: "raw", Kind: kind, Mode: proto.SpawnModeExec, Command: "wrapper --first > out", Resume: "wrapper resume {id}", Split: split}
			s := Subagents{SystemPrompt: "common", HideFooter: map[string]bool{kind: true}}
			p := CheckPreset(nil, s, entry, "")
			if !p.Usable() || !p.Raw || p.Command != entry.Command || p.Resume != entry.Resume || p.System != "" || p.SystemPayload != "" || p.NoSplit != (split == "skip") || len(p.Problems) != 0 {
				t.Fatalf("raw changed: %+v", p)
			}
			checkPresetLines(t, p)
			entry.Base, entry.Model, entry.System, entry.Args = "ignored", "bad model", "ignored", "{id}\nignored"
			p = CheckPreset(nil, s, entry, "")
			if !p.Usable() || p.Command != entry.Command || p.Resume != entry.Resume || !presetHas(p, WarnRawUnchecked) {
				t.Fatalf("raw fields used: %+v", p)
			}
		}
	}
	for _, tc := range []struct {
		kind, mode  string
		defaultSkip bool
	}{
		{proto.AgentClaude, proto.SpawnModeExec, true}, {proto.AgentCodex, proto.SpawnModeExec, false},
		{proto.AgentClaude, proto.SpawnModeTUI, false}, {proto.AgentCodex, proto.SpawnModeTUI, false},
	} {
		for _, split := range []string{"", "skip", "join"} {
			p := CheckPreset(nil, Subagents{}, Preset{Name: "worker", Kind: tc.kind, Mode: tc.mode, Split: split}, "")
			want := split == "skip" || split == "" && tc.defaultSkip
			if p.NoSplit != want {
				t.Fatalf("split = %+v", p)
			}
		}
	}
}

func TestPresetProblemCodes(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Preset, *Subagents)
		code PresetProblemCode
	}{
		{"name", func(p *Preset, _ *Subagents) { p.Name = "bad name" }, ProblemName},
		{"taken", func(p *Preset, s *Subagents) { s.Presets = []Preset{*p} }, ProblemNameTaken},
		{"unsupported", func(p *Preset, _ *Subagents) { p.Kind = proto.AgentGemini }, ProblemKindUnsupported},
		{"mode", func(p *Preset, _ *Subagents) { p.Mode = "bad" }, ProblemMode},
		{"rawTUI", func(p *Preset, _ *Subagents) { p.Kind, p.Command = proto.AgentPi, "pi" }, ProblemMode},
		{"baseLine", func(p *Preset, _ *Subagents) { p.Base = "a\nb" }, ProblemLine},
		{"argsLine", func(p *Preset, _ *Subagents) { p.Args = "a\nb" }, ProblemLine},
		{"baseID", func(p *Preset, _ *Subagents) { p.Base = "a {id}" }, ProblemIDInArgs},
		{"argsID", func(p *Preset, _ *Subagents) { p.Args = "--resume {id}" }, ProblemIDInArgs},
		{"settingsBase", func(p *Preset, _ *Subagents) { p.Base, p.Tier = "claude --settings='{}'", "fast" }, ProblemSecondSettings},
		{"settingsArgs", func(p *Preset, s *Subagents) {
			p.Args = "--settings '{}'"
			s.HideFooter = map[string]bool{p.Kind: true}
		}, ProblemSecondSettings},
		{"model", func(p *Preset, _ *Subagents) { p.Model = "model bad" }, ProblemModel},
		{"modelLong", func(p *Preset, _ *Subagents) { p.Model = strings.Repeat("m", 129) }, ProblemModel},
		{"effort", func(p *Preset, _ *Subagents) { p.Effort = "ultra" }, ProblemEffort},
		{"effortSyntax", func(p *Preset, _ *Subagents) { p.Effort = "HIGH'" }, ProblemEffort},
		{"permission", func(p *Preset, _ *Subagents) { p.Permission = "bypassPermissions" }, ProblemPermission},
		{"permissionSyntax", func(p *Preset, _ *Subagents) { p.Permission = "bad'" }, ProblemPermission},
		{"tier", func(p *Preset, _ *Subagents) { p.Tier = "priority" }, ProblemTier},
		{"tierUltrafast", func(p *Preset, _ *Subagents) { p.Tier = "ultrafast" }, ProblemTier}, // Claude has none (ADR-0102)
		{"commandLength", func(p *Preset, _ *Subagents) { p.Command = strings.Repeat("a", MaxPresetCommandBytes+1) }, ProblemTooLong},
		{"resumeLength", func(p *Preset, _ *Subagents) {
			p.Command, p.Resume = "raw", strings.Repeat("a", MaxPresetCommandBytes+1)
		}, ProblemTooLong},
		{"compiledLength", func(p *Preset, _ *Subagents) { p.Args = strings.Repeat("a", MaxPresetCommandBytes) }, ProblemTooLong},
		{"systemLength", func(p *Preset, _ *Subagents) { p.System = strings.Repeat("a", proto.MaxSpawnSystemBytes+1) }, ProblemSystemTooLong},
		{"encodedSystemLength", func(p *Preset, _ *Subagents) {
			p.Kind, p.System = proto.AgentCodex, strings.Repeat("\"", proto.MaxSpawnSystemBytes/2)
		}, ProblemSystemTooLong},
		{"commonSystemLength", func(p *Preset, s *Subagents) {
			p.System, s.SystemPrompt = "x", strings.Repeat("a", proto.MaxSpawnSystemBytes)
		}, ProblemSystemTooLong},
		{"hook", func(p *Preset, _ *Subagents) { p.Args = "--bare" }, WarnHookBreaker},
		{"dangerous", func(p *Preset, _ *Subagents) { p.Args = "--permission-mode=bypassPermissions" }, WarnDangerous},
		{"required", func(p *Preset, _ *Subagents) { p.Kind, p.Base = proto.AgentCodex, "wrapper codex" }, WarnNoRequiredBase},
		{"upgrade", func(p *Preset, _ *Subagents) { p.Kind, p.Model = proto.AgentCodex, "gpt-5.6-sol" }, WarnUpgradeModel},
		{"fastIgnored", func(p *Preset, _ *Subagents) { p.Model, p.Tier = "sonnet", "fast" }, WarnFastIgnored},
		{"builtin", func(p *Preset, _ *Subagents) { p.Name = proto.DefaultSpawnPreset }, WarnOverridesBuiltin},
		{"raw", func(p *Preset, _ *Subagents) { p.Command, p.Model = "raw", "opus" }, WarnRawUnchecked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := Preset{Name: "worker", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI}
			var s Subagents
			tc.edit(&entry, &s)
			p := CheckPreset(nil, s, entry, "")
			if !presetHas(p, tc.code) || p.Usable() != tc.code.Warning() {
				t.Fatalf("want code %d, got %+v", tc.code, p)
			}
			if p.Usable() {
				checkPresetLines(t, p)
			}
		})
	}
	// The cap is inclusive, and user-supplied settings are legal without synthesis.
	for _, entry := range []Preset{
		{Name: "worker", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI, Args: "--settings '{}'"},
		{Name: "worker", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI, Base: "claude --settings='{}'"},
		{Name: "worker", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI, Command: strings.Repeat("a", MaxPresetCommandBytes)},
	} {
		p := CheckPreset(nil, Subagents{}, entry, "")
		if !p.Usable() || presetHas(p, ProblemSecondSettings) {
			t.Fatalf("valid entry rejected: %+v", p)
		}
		checkPresetLines(t, p)
	}
	if ProblemName.Warning() || PresetProblemCode(-1).Warning() || PresetProblemCode(999).Warning() {
		t.Fatal("invalid code counted as warning")
	}
}

func TestPresetTokenMatches(t *testing.T) {
	for _, tc := range []struct {
		line, token string
		want        bool
	}{
		{"claude --bare", "--bare", true}, {"--bare=true", "--bare", true}, {"--barely", "--bare", false},
		{"--permission-mode=bypassPermissions", "bypassPermissions", true}, {"-c notify=thing", "notify=", true},
		{`-c 'notify=["thing"]'`, "notify=", true}, {`--settings '{"disableAllHooks":true}'`, "disableAllHooks", true},
		{"CODEX_HOME=/tmp codex", "CODEX_HOME", true}, {"CLAUDE_CONFIG_DIR=x claude", "CLAUDE_CONFIG_DIR", true},
		{"codex --no-daemon", "--no-daemon", true}, {"codex --no-daemon=false", "--no-daemon", true},
		{"codex --no-daemonize", "--no-daemon", false}, {"--safe", "--bare", false}, {"", "", false},
		{"'--bare'", "--bare", true},
	} {
		if got := presetToken(tc.line, tc.token); got != tc.want {
			t.Errorf("presetToken(%q, %q) = %v", tc.line, tc.token, got)
		}
	}
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex} {
		tmpl := AgentInfoOf(kind).Spawn
		for _, group := range []struct {
			tokens []string
			code   PresetProblemCode
		}{{tmpl.HookBreakers, WarnHookBreaker}, {tmpl.Dangerous, WarnDangerous}} {
			for _, token := range group.tokens {
				for _, mode := range []string{proto.SpawnModeTUI, proto.SpawnModeExec} {
					p := CheckPreset(nil, Subagents{}, Preset{Name: "worker", Kind: kind, Mode: mode, Args: token}, "")
					want := group.code != WarnHookBreaker || mode == proto.SpawnModeTUI
					found := slices.Contains(p.Problems, PresetProblem{Code: group.code, Arg: token})
					if found != want {
						t.Fatalf("wrong warning for %q: %+v", token, p.Problems)
					}
				}
			}
		}
	}
}

func TestPresetResolutionAndChecks(t *testing.T) {
	entries := []Preset{
		{Name: "default", Kind: proto.AgentClaude, Mode: proto.SpawnModeExec, Model: "opus", Disabled: true, Description: "  a\n b\u202eevil  ", Level: "confirm"},
		{Name: "exec", Kind: proto.AgentCodex, Mode: proto.SpawnModeTUI, Command: "raw", Resume: "raw {id}"},
		{Name: "aaa", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec, Effort: "low"},
	}
	original := slices.Clone(entries)
	s := Subagents{Presets: entries}
	out := ResolvePresets(nil, s)
	if len(out) != 7 || !slices.Equal(entries, original) {
		t.Fatal("resolution changed input or lost entries")
	}
	p := out[slices.IndexFunc(out, func(p ResolvedPreset) bool { return p.Kind == proto.AgentClaude && p.Name == "default" })]
	if p.Kind != proto.AgentClaude || p.Name != "default" || p.Mode != proto.SpawnModeTUI || p.Entry.Mode != proto.SpawnModeExec || !p.Builtin || !p.Overlaid || !p.Disabled || p.Description != "a bevil" || p.Level != "confirm" || p.Command != "claude --model opus" || !p.Usable() {
		t.Fatalf("bad overlay: %+v", p)
	}
	p = out[len(out)-1]
	if !p.Raw || !p.Builtin || !p.Overlaid || p.Mode != proto.SpawnModeTUI || p.Command != "raw" {
		t.Fatalf("raw override changed: %+v", p)
	}
	for _, resolved := range out {
		checkPresetLines(t, resolved)
	}
	for _, tc := range []struct {
		entry           Preset
		original        string
		taken, override bool
	}{
		{entries[0], "claude/default", false, false},
		{entries[0], "claude/old", true, true},
		{entries[2], "codex/aaa", false, false},
		{entries[2], "", true, false},
		{Preset{Name: "default", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec}, "", false, true},
		{Preset{Name: "aaa", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI}, "", false, false},
	} {
		got := CheckPreset(nil, s, tc.entry, tc.original)
		if presetHas(got, ProblemNameTaken) != tc.taken || presetHas(got, WarnOverridesBuiltin) != tc.override {
			t.Fatalf("name check: %+v", got)
		}
	}
	p = CheckPreset(nil, Subagents{}, Preset{Name: "worker", Kind: proto.AgentClaude, Mode: proto.SpawnModeTUI, Description: strings.Repeat("界", 201)}, "")
	if utf8.RuneCountInString(p.Description) != MaxPresetDescriptionRunes {
		t.Fatal("description cap ignored")
	}
	for _, entry := range []Preset{
		{Name: "bad name", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec},
		{Name: "a", Kind: proto.AgentGemini, Mode: proto.SpawnModeExec},
	} {
		got := ResolvePresets(nil, Subagents{Presets: []Preset{entry}})
		index := slices.IndexFunc(got, func(p ResolvedPreset) bool { return p.Name == entry.Name && p.Kind == entry.Kind })
		if index < 0 || got[index].Usable() {
			t.Fatal("invalid resolved entry lost or accepted")
		}
	}
}

func TestSubagentEqualClone(t *testing.T) {
	original := Subagents{Off: true, Presets: []Preset{{Name: "worker", Kind: proto.AgentCodex, Mode: proto.SpawnModeExec}}, Visibility: map[string][]string{"claude": {"codex/worker"}, "codex": {}}, VisibilityKept: map[string][]string{"pi": {"codex/worker"}}, HideFooter: map[string]bool{"codex": true}, SystemPrompt: "common", MaxRunning: 4, AutoClose: 5 * time.Minute}
	copy := original.Clone()
	if !original.Equal(copy) || !reflect.DeepEqual(original, copy) {
		t.Fatal("clone differs")
	}
	copy.Presets[0].Name = "changed"
	copy.Visibility["claude"][0] = "changed"
	copy.Visibility["codex"] = nil
	copy.HideFooter["codex"] = false
	copy.VisibilityKept["pi"][0] = "changed"
	if original.Presets[0].Name != "worker" || original.Visibility["claude"][0] != "codex/worker" || original.Visibility["codex"] == nil || !original.HideFooter["codex"] || original.VisibilityKept["pi"][0] != "codex/worker" {
		t.Fatal("clone aliases owned data")
	}
	for _, change := range []func(*Subagents){
		func(s *Subagents) { s.Off = false }, func(s *Subagents) { s.Presets[0].Name = "other" },
		func(s *Subagents) { s.Visibility["codex"] = nil }, func(s *Subagents) { delete(s.Visibility, "codex") },
		func(s *Subagents) { s.HideFooter["codex"] = false }, func(s *Subagents) { s.SystemPrompt = "other" },
		func(s *Subagents) { s.MaxRunning = 1 }, func(s *Subagents) { s.AutoClose = 0 },
		func(s *Subagents) { s.KeepEndedTabs = !s.KeepEndedTabs }, func(s *Subagents) { delete(s.VisibilityKept, "pi") },
		func(s *Subagents) { s.VisibilityKept["pi"] = append(s.VisibilityKept["pi"], "codex/other") },
	} {
		changed := original.Clone()
		change(&changed)
		if original.Equal(changed) || changed.Equal(original) {
			t.Fatal("Equal missed a field")
		}
	}
	empty := Subagents{}
	if !empty.Equal(empty.Clone()) || empty.Clone().Visibility != nil || empty.Clone().Presets != nil {
		t.Fatal("zero clone changed")
	}
}

// TestPresetUltrafastTier: Codex's Ultrafast compiles to its service tier in
// both modes and on resume; the catalog does not take part (ADR-0102).
func TestPresetUltrafastTier(t *testing.T) {
	for _, mode := range []string{proto.SpawnModeTUI, proto.SpawnModeExec} {
		entry := Preset{Name: "worker", Kind: proto.AgentCodex, Mode: mode, Model: "gpt-6.2-astra", Tier: "ultrafast"}
		p := CheckPreset(nil, Subagents{}, entry, "")
		if !p.Usable() || len(p.Problems) != 0 {
			t.Fatalf("%s: problems %+v", mode, p.Problems)
		}
		const want = `-c 'service_tier="ultrafast"'`
		for _, line := range []string{p.Command, p.Resume, p.DelegateCommand, p.DelegateResume} {
			if strings.Count(line, want) != 1 || strings.Contains(line, "priority") {
				t.Errorf("%s: %q", mode, line)
			}
		}
		checkPresetLines(t, p)
	}
}
