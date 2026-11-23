package helper

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func setupOTelTestDirs(t *testing.T) (home, claude, codex string, args []string) {
	t.Helper()
	home = setupTestHome(t)
	claudeDir, codexDir := path.Join(home, "claude-config"), path.Join(home, "codex-config")
	setupTestMkdir(t, claudeDir)
	setupTestMkdir(t, codexDir)
	return home, path.Join(claudeDir, "settings.json"), path.Join(codexDir, "config.toml"),
		[]string{"--agent", "claude", "--claude-dir", claudeDir, "--agent", "codex", "--codex-dir", codexDir, "--no-hooks", "--no-docs", "--otel"}
}

func setupOTelTestConfig(t *testing.T, home string, port int, fill byte) proto.StatsOTelConfig {
	t.Helper()
	config := proto.StatsOTelConfig{Port: port, Token: base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat(string(fill), 32)))}
	name := path.Join(home, proto.StatsOTelFile)
	setupTestMkdir(t, path.Dir(name))
	if err := os.WriteFile(name, setupJSONEncode(config), 0600); err != nil {
		t.Fatal(err)
	}
	return config
}

func setupOTelTestExpectation(target proto.SetupTarget, changes []proto.SetupChange) string {
	return "--expect=" + target.Path + "=" + proto.SetupDigest(changes)
}

func setupOTelTestAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatal("unexpected file or directory", name, err)
	}
}

func TestSetupOTelCreateAndRemove(t *testing.T) {
	home, claude, codex, args := setupOTelTestDirs(t)
	name := path.Join(home, proto.StatsOTelFile)
	preview := setupTestOK(t, append(args, "--check")...)
	dry := setupTestOK(t, append(args, "--dry-run")...)
	if len(preview.Targets) != 2 || !reflect.DeepEqual(preview.Targets, dry.Targets) {
		t.Fatal("check and dry run disagree")
	}
	for i, f := range []string{claude, codex} {
		got := preview.Targets[i]
		if got.Path != f || got.Kind != proto.SetupOTel || got.Status != proto.SetupMissing || got.Action != proto.SetupCreate ||
			len(got.Add) != 1 || got.Add[0].Op != proto.SetupOpCreate || got.Changed ||
			!strings.Contains(got.Add[0].Text, proto.SetupOTelTokenPlaceholder) || !strings.Contains(got.Add[0].Text, proto.SetupOTelPortPlaceholder) {
			t.Fatal("incorrect create preview")
		}
		setupOTelTestAbsent(t, f)
	}
	if preview.Targets[1].Add[0].Text != proto.CodexOTelBlock {
		t.Fatal("incorrect Codex create text")
	}
	setupOTelTestAbsent(t, path.Join(home, ".phroura"))
	c, r, _ := setupTestRun(t, "--agent", "claude", "--claude-dir", path.Dir(claude), "--no-hooks", "--no-docs", "--otel",
		"--expect="+claude+"="+strings.Repeat("0", 64))
	if c != 1 || len(r.Targets) != 1 || r.Targets[0].Message != proto.SetupMessageChangedSinceCheck {
		t.Fatal("wrong expectation did not block the Claude write")
	}
	setupOTelTestAbsent(t, claude)
	setupOTelTestAbsent(t, path.Join(home, ".phroura"))
	writeArgs := slices.Clone(args)
	for _, target := range preview.Targets {
		writeArgs = append(writeArgs, setupOTelTestExpectation(target, target.Add))
	}
	code, stdout, stderr := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup", "--json"}, writeArgs...)...)
	rawConfig := setupTestRead(t, name)
	var config proto.StatsOTelConfig
	if json.Unmarshal([]byte(rawConfig), &config) != nil || config.Validate() != nil ||
		config.Port < proto.MinSetupOTelPort || config.Port > proto.MaxSetupOTelPort {
		t.Fatal("invalid receiver config")
	}
	token, err := base64.RawURLEncoding.Strict().DecodeString(config.Token)
	if err != nil || len(token) != 32 {
		t.Fatal("invalid receiver token encoding")
	}
	for file, mode := range map[string]os.FileMode{name: 0600, path.Dir(name): os.ModeDir | 0700, path.Join(home, ".phroura"): os.ModeDir | 0700} {
		info, err := os.Lstat(file)
		if err != nil || info.Mode() != mode {
			t.Fatal("incorrect mode", file, err)
		}
	}
	applied := setupOTelTestPrivateReport(t, code, stdout, stderr, config)
	if len(applied.Targets) != 2 {
		t.Fatal("missing applied targets")
	}
	for i, target := range applied.Targets {
		if !target.Changed || target.Status != proto.SetupOK || !reflect.DeepEqual(target.Add, preview.Targets[i].Add) ||
			setupTestRead(t, target.Path) != proto.RenderSetupOTel(target.Add[0].Text, config) {
			t.Fatal("execution diverged from the create preview")
		}
		if info, err := os.Stat(target.Path); err != nil || info.Mode() != 0600 {
			t.Fatalf("incorrect new target mode: %v", err)
		}
	}
	again := setupTestOK(t, args...)
	for _, target := range again.Targets {
		if target.Changed || target.Status != proto.SetupOK || len(target.Add) != 0 {
			t.Fatal("repeated setup changed the config")
		}
	}
	reverse := setupTestOK(t, append(args, "--check")...)
	undoArgs := append(slices.Clone(args), "--remove")
	for i, target := range reverse.Targets {
		want := []int{6, 1}[i]
		if len(target.Remove) != want || target.Status != proto.SetupOK || len(target.Add) != 0 {
			t.Fatal("incorrect removal preview")
		}
		for _, change := range target.Remove {
			if change.Op != proto.SetupOpDelete || change.Text == "" {
				t.Fatal("expected a delete with placeholder text")
			}
		}
		undoArgs = append(undoArgs, setupOTelTestExpectation(target, target.Remove))
	}
	code, stdout, stderr = runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup", "--json"}, undoArgs...)...)
	removed := setupOTelTestPrivateReport(t, code, stdout, stderr, config)
	if len(removed.Targets) != 2 {
		t.Fatal("missing removed targets")
	}
	for i, target := range removed.Targets {
		if !target.Changed || target.Status != proto.SetupOK || target.Action != proto.SetupUpdate ||
			!reflect.DeepEqual(target.Remove, reverse.Targets[i].Remove) {
			t.Fatal("execution diverged from the removal preview")
		}
	}
	if !setupJSONEqual([]byte(setupTestRead(t, claude)), []byte(`{"env":{}}`)) ||
		setupTestRead(t, codex) != "" || setupTestRead(t, name) != rawConfig {
		t.Fatal("undo did not preserve the agent files and receiver config")
	}
}

func TestSetupOTelExistingTargetPermissions(t *testing.T) {
	_, claude, codex, args := setupOTelTestDirs(t)
	for name, fixture := range map[string]struct {
		content string
		mode    os.FileMode
	}{claude: {"{}\n", 0644}, codex: {"# fixture\n", 0444}} {
		if err := os.WriteFile(name, []byte(fixture.content), fixture.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(name, fixture.mode); err != nil {
			t.Fatal(err)
		}
	}
	wants := map[string]os.FileMode{claude: 0600, codex: 0400}
	setupBeforeRename = func(name string) {
		files, err := os.ReadDir(path.Dir(name))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasPrefix(file.Name(), ".phroura-setup-") {
				info, err := file.Info()
				if err != nil || info.Mode() != wants[name] {
					t.Fatalf("incorrect temporary mode for %s: %v", path.Base(name), err)
				}
				return
			}
		}
		t.Fatal("missing temporary setup file")
	}
	t.Cleanup(func() { setupBeforeRename = nil })
	for _, command := range [][]string{args, append(slices.Clone(args), "--remove")} {
		report := setupTestOK(t, command...)
		for _, target := range report.Targets {
			info, err := os.Stat(target.Path)
			if !target.Changed || err != nil || info.Mode() != wants[target.Path] {
				t.Fatalf("incorrect target mode or no change for %s: %v", path.Base(target.Path), err)
			}
		}
	}
}

func setupOTelTestPrivateReport(t *testing.T, code int, stdout, stderr string, config proto.StatsOTelConfig) proto.SetupReport {
	t.Helper()
	var report proto.SetupReport
	if strings.Contains(stdout, config.Token) || strings.Contains(stderr, config.Token) {
		t.Fatal("receiver token leaked in setup output")
	}
	if code != 0 || stderr != "" || json.Unmarshal([]byte(stdout), &report) != nil {
		t.Fatalf("invalid setup output, exit code %d", code)
	}
	return report
}

func TestSetupOTelClaudeInsert(t *testing.T) {
	for _, tc := range []struct {
		name, old string
		pointers  []string
	}{
		{"top-level env", `{"unrelated":"<otel token>"}`, []string{"/env"}},
		{"env members", `{"env":{"KEEP":"<otel token>","OTEL_LOGS_EXPORTER":"otlp"}}`,
			[]string{"/env/CLAUDE_CODE_ENABLE_TELEMETRY", "/env/OTEL_METRICS_EXPORTER", "/env/OTEL_EXPORTER_OTLP_PROTOCOL",
				"/env/OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "/env/OTEL_EXPORTER_OTLP_HEADERS"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupTestHome(t)
			dir := path.Join(home, "claude")
			name := path.Join(dir, "settings.json")
			setupTestWrite(t, name, tc.old)
			args := []string{"--agent", "claude", "--claude-dir", dir, "--no-hooks", "--no-docs", "--otel"}
			target := setupTestOK(t, append(args, "--check")...).Targets[0]
			if target.Status != proto.SetupMissing || target.Action != proto.SetupUpdate || len(target.Add) != len(tc.pointers) {
				t.Fatal("incorrect Claude insert status")
			}
			for i, ch := range target.Add {
				if ch.Op != proto.SetupOpInsert || ch.Pointer != tc.pointers[i] || ch.Line != 1 {
					t.Fatal("incorrect Claude insert location")
				}
			}
			applied := setupTestOK(t, append(args, setupOTelTestExpectation(target, target.Add))...).Targets[0]
			if !applied.Changed || !reflect.DeepEqual(applied.Add, target.Add) ||
				strings.Count(setupTestRead(t, name), proto.SetupOTelTokenPlaceholder) != 1 {
				t.Fatal("insert changed user bytes or did not use the preview")
			}
			if target := setupTestOK(t, append(args, "--check")...).Targets[0]; target.Status != proto.SetupOK || len(target.Remove) != 6 {
				t.Fatal("insert did not install all six settings")
			}
			setupTestOK(t, append(args, "--remove")...)
			got := setupTestRead(t, name)
			if !strings.Contains(got, `"<otel token>"`) {
				t.Fatal("undo dropped an unrelated value")
			}
		})
	}
}

func setupOTelClaudeFixture(config proto.StatsOTelConfig) string {
	env := make(map[string]string)
	for _, e := range proto.ClaudeOTelEnv() {
		env[e.Key] = proto.RenderSetupOTel(e.Value, config)
	}
	return string(setupJSONEncode(map[string]any{"env": env}))
}

func TestSetupOTelExpectSurvivesReceiverRotation(t *testing.T) {
	home, claude, codex, args := setupOTelTestDirs(t)
	old := setupOTelTestConfig(t, home, 21001, 'a')
	setupTestWrite(t, claude, setupOTelClaudeFixture(old))
	codexPrefix := "model = 'demo'\r\n\r\n"
	codexSuffix := "\r\n[other]\r\nvalue = '<otel token>'\r\n"
	setupTestWrite(t, codex, codexPrefix+strings.ReplaceAll(proto.RenderSetupOTel(proto.CodexOTelBlock, old), "\n", "\r\n")+codexSuffix)
	setupOTelTestConfig(t, home, 21002, 'b')
	first := setupTestOK(t, append(args, "--check")...)
	latest := setupOTelTestConfig(t, home, 21003, 'c')
	second := setupTestOK(t, append(args, "--check")...)
	if len(first.Targets) != 2 || !reflect.DeepEqual(first, second) {
		t.Fatal("rotation changed the preview or its digest")
	}
	writeArgs := slices.Clone(args)
	for i, target := range first.Targets {
		if target.Status != proto.SetupOutdated || target.Action != proto.SetupUpdate || len(target.Add) != []int{2, 1}[i] {
			t.Fatal("incorrect replace preview")
		}
		for _, change := range target.Add {
			if change.Op != proto.SetupOpReplace {
				t.Fatal("expected replacement")
			}
		}
		writeArgs = append(writeArgs, setupOTelTestExpectation(target, target.Add))
	}
	setupTestOK(t, writeArgs...)
	if !setupJSONEqual([]byte(setupTestRead(t, claude)), []byte(setupOTelClaudeFixture(latest))) ||
		setupTestRead(t, codex) != codexPrefix+strings.ReplaceAll(proto.RenderSetupOTel(proto.CodexOTelBlock, latest), "\n", "\r\n")+codexSuffix {
		t.Fatal("update used an old receiver config or changed surrounding bytes")
	}
	if err := os.Remove(path.Join(home, proto.StatsOTelFile)); err != nil {
		t.Fatal(err)
	}
	missing := setupTestOK(t, append(args, "--check")...)
	if missing.Targets[0].Status != proto.SetupOutdated || missing.Targets[1].Status != proto.SetupOutdated ||
		!reflect.DeepEqual(missing.Targets[0].Add, first.Targets[0].Add) {
		t.Fatal("a missing receiver did not make the existing config outdated")
	}
	setupOTelTestAbsent(t, path.Join(home, proto.StatsOTelFile))
}

func TestSetupOTelClaudeConflictsAndKeep(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "claude")
	name := path.Join(dir, "settings.json")
	args := []string{"--agent", "claude", "--claude-dir", dir, "--no-hooks", "--no-docs", "--otel"}
	for _, tc := range []struct{ old, status string }{
		{`{"env":{"OTEL_SERVICE_NAME":"CUSTOM_VALUE"}}`, proto.SetupConflict},
		{`{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":"0"}}`, proto.SetupConflict},
		{`{"env":{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":"https://CUSTOM_VALUE"}}`, proto.SetupConflict},
		{`{"env":false}`, proto.SetupError},
		{`{"env":{"OTEL_LOGS_EXPORTER":null}}`, proto.SetupError},
		{`{"env":{"OTEL_LOGS_EXPORTER":"otlp","OTEL_LOGS_EXPORTER":"otlp"}}`, proto.SetupError},
		{`{"env":{},"env":{}}`, proto.SetupError},
	} {
		setupTestWrite(t, name, tc.old)
		code, report, stderr := setupTestRun(t, args...)
		target := report.Targets[0]
		message := proto.SetupMessageInvalidTarget
		if tc.status == proto.SetupConflict {
			message = proto.SetupMessageClaudeOTelConflict
		}
		if code != 1 || target.Status != tc.status || target.Message != message || target.Changed ||
			strings.Contains(stderr, "CUSTOM_VALUE") || setupTestRead(t, name) != tc.old {
			t.Fatal("incorrect Claude conflict or parse diagnostic")
		}
		setupOTelTestAbsent(t, path.Join(home, ".phroura"))
	}
	config := setupOTelTestConfig(t, home, 21111, 'a')
	modified := strings.Replace(setupOTelClaudeFixture(config), `"1"`, `"0"`, 1)
	setupTestWrite(t, name, modified)
	code, report, _ := setupTestRun(t, append(args, "--check")...)
	if code != 1 || report.Targets[0].Status != proto.SetupConflict || len(report.Targets[0].Remove) != 5 {
		t.Fatal("a write conflict suppressed the independent keep preview")
	}
	for _, ch := range report.Targets[0].Remove {
		if ch.Op != proto.SetupOpKeep || ch.Reason != proto.SetupKeepModified || ch.Text != "" || ch.Pointer == "/env/CLAUDE_CODE_ENABLE_TELEMETRY" {
			t.Fatal("incorrect keep entry")
		}
	}
	removed := setupTestOK(t, append(args, "--remove", setupOTelTestExpectation(report.Targets[0], report.Targets[0].Remove))...).Targets[0]
	if removed.Changed || removed.Action != proto.SetupNone || !reflect.DeepEqual(removed.Remove, report.Targets[0].Remove) ||
		setupTestRead(t, name) != modified {
		t.Fatal("partial undo modified Claude settings")
	}
	if err := os.Remove(path.Join(home, proto.StatsOTelFile)); err != nil {
		t.Fatal(err)
	}
	removed = setupTestOK(t, append(args, "--remove")...).Targets[0]
	if removed.Changed || len(removed.Remove) != 3 || setupTestRead(t, name) != modified {
		t.Fatal("undo counted dynamic keys with no receiver config")
	}
	setupOTelTestAbsent(t, path.Join(home, proto.StatsOTelFile))
}

func TestSetupOTelCodexInsertAndRemoveModified(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "codex")
	name := path.Join(dir, "config.toml")
	args := []string{"--agent", "codex", "--codex-dir", dir, "--no-hooks", "--no-docs", "--otel"}
	old := string(utf8BOM) + "notes = '''\r\n" + proto.CodexOTelBegin + "\r\n[otel]\r\n" + proto.CodexOTelEnd +
		"\r\n'''\r\n[other]\r\notel = { custom = true }"
	setupTestWrite(t, name, old)
	target := setupTestOK(t, append(args, "--check")...).Targets[0]
	if target.Status != proto.SetupMissing || target.Action != proto.SetupUpdate || len(target.Add) != 1 ||
		target.Add[0].Op != proto.SetupOpInsert || target.Add[0].Text != proto.CodexOTelBlock || target.Add[0].Line != 8 {
		t.Fatal("incorrect Codex insert preview")
	}
	setupOTelTestAbsent(t, path.Join(home, ".phroura"))
	applied := setupTestOK(t, append(args, setupOTelTestExpectation(target, target.Add))...).Targets[0]
	config, err := setupOTelConfig(home, false)
	if err != nil || config.Port == 0 {
		t.Fatal("receiver config unavailable")
	}
	want := old + "\r\n\r\n" + strings.ReplaceAll(proto.RenderSetupOTel(proto.CodexOTelBlock, config), "\n", "\r\n")
	if !applied.Changed || setupTestRead(t, name) != want {
		t.Fatal("insert changed the BOM or surrounding bytes")
	}
	modified := strings.Replace(want, "log_user_prompt = false", "legacy setting text", 1)
	setupTestWrite(t, name, modified)
	reverse := setupTestOK(t, append(args, "--check")...).Targets[0]
	if reverse.Status != proto.SetupOutdated || len(reverse.Add) != 1 || reverse.Add[0].Op != proto.SetupOpReplace ||
		len(reverse.Remove) != 1 || reverse.Remove[0].Text != "" || reverse.Remove[0].Op != proto.SetupOpDelete {
		t.Fatal("incorrect changed-block preview")
	}
	removed := setupTestOK(t, append(args, "--remove", setupOTelTestExpectation(reverse, reverse.Remove))...).Targets[0]
	if !removed.Changed || setupTestRead(t, name) != old+"\r\n" {
		t.Fatal("undo did not delete only the managed block and preceding gap")
	}
}

func TestSetupOTelCodexConflictsAndMalformedFile(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "codex")
	name := path.Join(dir, "config.toml")
	args := []string{"--agent", "codex", "--codex-dir", dir, "--no-hooks", "--no-docs", "--otel"}
	for _, tc := range []struct{ old, status, message string }{
		{"[otel]\n", proto.SetupConflict, proto.SetupMessageCodexOTelConflict},
		{"[\"\\x6ftel\".extra]\n", proto.SetupConflict, proto.SetupMessageCodexOTelConflict},
		{"'otel' . exporter = 'CUSTOM_VALUE'\n", proto.SetupConflict, proto.SetupMessageCodexOTelConflict},
		{"otel = { exporter = 'CUSTOM_VALUE' }\n", proto.SetupConflict, proto.SetupMessageCodexOTelConflict},
		{"unreadable CUSTOM_VALUE\n", proto.SetupError, proto.SetupMessageInvalidTarget},
		{"other =\n", proto.SetupError, proto.SetupMessageInvalidTarget},
		{"other = '''\nunclosed", proto.SetupError, proto.SetupMessageInvalidTarget},
		{proto.CodexOTelBegin + "\n", proto.SetupError, proto.SetupMessageInvalidTarget},
		{proto.CodexOTelEnd + "\n" + proto.CodexOTelBlock, proto.SetupError, proto.SetupMessageInvalidTarget},
		{proto.CodexOTelBlock + proto.CodexOTelBlock, proto.SetupError, proto.SetupMessageInvalidTarget},
		{" " + proto.CodexOTelBlock, proto.SetupError, proto.SetupMessageInvalidTarget},
		{strings.Repeat(" ", tmuxSetupLimit+1), proto.SetupError, proto.SetupMessageSizeLimit},
	} {
		setupTestWrite(t, name, tc.old)
		code, report, stderr := setupTestRun(t, args...)
		target := report.Targets[0]
		if code != 1 || target.Status != tc.status || target.Message != tc.message || target.Changed ||
			strings.Contains(stderr, "CUSTOM_VALUE") || setupTestRead(t, name) != tc.old {
			t.Fatal("incorrect Codex conflict or parse diagnostic")
		}
		setupOTelTestAbsent(t, path.Join(home, ".phroura"))
	}
}

func TestSetupOTelFlagSelection(t *testing.T) {
	home := setupTestHome(t)
	for _, args := range [][]string{
		{"--agent", "pi", "--check"},
		{"--agent", "agy", "--dry-run"},
		{"--no-agents", "--path", "--check"},
		{"--agent", "claude"},
		{"--agent", "codex", "--remove"},
		{"--no-hooks", "--statusline"},
		{"--no-hooks", "--plugin", "--remove"},
		{"--no-hooks", "--keys"},
	} {
		code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup", "--json", "--otel"}, args...)...)
		if code != 2 || out != "" || !strings.Contains(stderr, "--otel") {
			t.Fatal("invalid OTel argument combination did not report usage", args)
		}
	}
	for _, agent := range []string{proto.AgentClaude, proto.AgentCodex} {
		spec, _ := proto.LookupAgent(agent)
		setupTestMkdir(t, path.Join(home, spec.SetupDefault))
	}
	for _, mode := range []string{"--check", "--dry-run"} {
		args := []string{mode, "--agent", "claude", "--agent", "codex", "--statusline", "--plugin", "--keys"}
		base := setupTestOK(t, args...)
		with := setupTestOK(t, append(args, "--otel")...)
		order := []string{proto.SetupHooks, proto.SetupDocs, proto.SetupStatusline, proto.SetupPlugin, proto.SetupKeys, proto.SetupOTel,
			proto.SetupHooks, proto.SetupNotify, proto.SetupRules, proto.SetupDocs, proto.SetupKeys, proto.SetupOTel}
		if len(with.Targets) != len(order) || len(base.Targets) != len(order)-2 {
			t.Fatal("incorrect optional target count")
		}
		for i, target := range with.Targets {
			if target.Kind != order[i] {
				t.Fatal("incorrect target order")
			}
		}
		for _, target := range base.Targets {
			if target.Kind == proto.SetupOTel {
				t.Fatal("OTel appeared without its flag")
			}
		}
	}
	setupOTelTestAbsent(t, path.Join(home, ".phroura"))
}

func TestSetupOTelRejectsUnsafeReceiverConfig(t *testing.T) {
	for _, kind := range []string{"base link", "stats link", "file link", "wrong mode", "invalid data"} {
		t.Run(kind, func(t *testing.T) {
			home, claude, codex, args := setupOTelTestDirs(t)
			name := path.Join(home, proto.StatsOTelFile)
			switch kind {
			case "base link", "stats link", "file link":
				link := map[string]string{"base link": path.Join(home, ".phroura"), "stats link": path.Dir(name), "file link": name}[kind]
				setupTestMkdir(t, path.Dir(link))
				if err := os.Symlink(path.Join(home, "dangling-target"), link); err != nil {
					t.Fatal(err)
				}
			case "wrong mode":
				setupOTelTestConfig(t, home, 21111, 'a')
				if err := os.Chmod(name, 0644); err != nil {
					t.Fatal(err)
				}
			case "invalid data":
				setupTestMkdir(t, path.Dir(name))
				if err := os.WriteFile(name, []byte(`{"port":0,"token":"CUSTOM_VALUE"}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, extra := range [][]string{nil, {"--check"}, {"--dry-run"}} {
				code, report, stderr := setupTestRun(t, append(slices.Clone(args), extra...)...)
				if code != 1 || len(report.Targets) != 2 || strings.Contains(stderr, "CUSTOM_VALUE") {
					t.Fatal("invalid receiver config did not produce a safe error")
				}
				for _, target := range report.Targets {
					if target.Status != proto.SetupError || target.Changed || target.Message != proto.SetupMessageInvalidTarget {
						t.Fatal("invalid receiver config was used")
					}
				}
			}
			setupOTelTestAbsent(t, claude)
			setupOTelTestAbsent(t, codex)
			setupOTelTestAbsent(t, path.Join(home, "dangling-target"))
		})
	}
}

func TestSetupOTelConcurrentReceiverCreation(t *testing.T) {
	home := setupTestHome(t)
	type result struct {
		config proto.StatsOTelConfig
		err    error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			config, err := setupOTelConfig(home, true)
			results <- result{config: config, err: err}
		}()
	}
	first, second := <-results, <-results
	disk, err := setupOTelConfig(home, false)
	if first.err != nil || second.err != nil || err != nil || disk.Validate() != nil ||
		first.config != second.config || first.config != disk {
		t.Fatal("concurrent setup calls did not converge on the persisted receiver config")
	}
	entries, err := os.ReadDir(path.Join(home, proto.StatsDir))
	if err != nil || len(entries) != 1 || entries[0].Name() != path.Base(proto.StatsOTelFile) {
		t.Fatal("receiver creation left extra files")
	}
}
