package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// Every setup test uses this isolated HOME, including tests only inspecting
// embedded docs. No invocation can discover real agent configuration.
func setupTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, spec := range proto.Agents {
		if spec.SetupEnv != "" {
			t.Setenv(spec.SetupEnv, "")
		}
	}
	return home
}

func setupTestWrite(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(path.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
}

func setupTestRead(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func setupTestRun(t *testing.T, args ...string) (int, proto.SetupReport, string) {
	t.Helper()
	code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup", "--json"}, args...)...)
	var report proto.SetupReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid setup JSON: %v, %q, stderr %q", err, out, stderr)
	}
	// Fixed fields must be present even for unchanged/error/skipped targets.
	var wire struct {
		Mode    string                       `json:"mode"`
		Targets []map[string]json.RawMessage `json:"targets"`
	}
	if err := json.Unmarshal([]byte(out), &wire); err != nil {
		t.Fatal(err)
	}
	for _, item := range wire.Targets {
		for _, field := range []string{"agent", "kind", "path", "status", "action", "changed", "message"} {
			if _, ok := item[field]; !ok {
				t.Errorf("missing %s in %s", field, out)
			}
		}
	}
	return code, report, stderr
}

func setupTestOK(t *testing.T, args ...string) proto.SetupReport {
	t.Helper()
	code, r, stderr := setupTestRun(t, args...)
	if code != 0 || stderr != "" {
		t.Fatalf("code %d report %+v stderr %q", code, r, stderr)
	}
	return r
}

func setupTestMkdir(t *testing.T, name string) {
	t.Helper()
	if err := os.MkdirAll(name, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestSetupClaudeCreateAndIdempotence(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".claude")
	setupTestMkdir(t, dir)
	r := setupTestOK(t)
	if len(r.Targets) != 6 || !r.Targets[0].Changed || !r.Targets[1].Changed || r.Targets[2].Status != "skipped" || r.Targets[3].Agent != proto.AgentPi || r.Targets[3].Status != "skipped" {
		t.Fatalf("%+v", r)
	}
	settings := path.Join(dir, "settings.json")
	first := setupTestRead(t, settings)
	obj, err := setupReadObject([]byte(first))
	if err != nil || len(obj) != 1 || obj[0].key != "hooks" {
		t.Fatalf("%s: %v", first, err)
	}
	hooks, err := setupReadObject(obj[0].value)
	if err != nil || len(hooks) != 8 {
		t.Fatalf("%s: %v", first, err)
	}
	for i, event := range (claudeAgent{}).HookEvents(hookStdin) {
		if hooks[i].key != event.Name || !bytes.Contains(hooks[i].value, []byte("$HOME/.phroura/bin/phroura hook claude")) {
			t.Fatalf("%s", first)
		}
	}
	if !strings.HasSuffix(first, "\n") || !strings.Contains(first, "\n  \"hooks\":") {
		t.Fatal("not formatted")
	}
	skill := path.Join(dir, "skills/phroura/SKILL.md")
	if setupTestRead(t, skill) != string(setupSkill) {
		t.Fatal("wrong skill")
	}
	info, _ := os.Stat(settings)
	r = setupTestOK(t)
	for _, target := range r.Targets {
		if target.Changed {
			t.Fatalf("second write: %+v", target)
		}
	}
	after, _ := os.Stat(settings)
	if first != setupTestRead(t, settings) || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		t.Fatal("idempotent run rewrote settings")
	}
}

func TestSetupClaudeMergeOrderAndPartial(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".claude")
	name := path.Join(dir, "settings.json")
	setupTestWrite(t, name, `{"z":{"z":1,"a":2},"hooks":{"Stop":[{"matcher":"user","hooks":[{"type":"command","command":"echo user"}]}],"SessionStart":[{"hooks":[{"type":"command","command":"/other/phroura hook claude"}]}],"Custom":[{"untouched":true}]},"a":2}`)
	setupTestOK(t, "--no-docs")
	out := setupTestRead(t, name)
	root, _ := setupReadObject([]byte(out))
	if got := []string{root[0].key, root[1].key, root[2].key}; !reflect.DeepEqual(got, []string{"z", "hooks", "a"}) {
		t.Fatalf("top order %v", got)
	}
	hooks, _ := setupReadObject(root.get("hooks"))
	var keys []string
	for _, h := range hooks {
		keys = append(keys, h.key)
	}
	if !reflect.DeepEqual(keys, []string{"Stop", "SessionStart", "Custom", "UserPromptSubmit", "PermissionRequest", "PostToolUse", "Notification", "StopFailure", "SessionEnd"}) {
		t.Fatalf("hook order %v", keys)
	}
	var stop, start []json.RawMessage
	json.Unmarshal(hooks.get("Stop"), &stop)
	json.Unmarshal(hooks.get("SessionStart"), &start)
	if len(stop) != 2 || len(start) != 1 || !strings.Contains(out, "echo user") || !strings.Contains(out, `"untouched":true`) {
		t.Fatalf("bad merge: %s", out)
	}
	if strings.Index(out, `"z":1`) > strings.Index(out, `"a":2`) {
		t.Fatal("nested user order changed")
	}
	setupTestOK(t, "--no-docs")
	if out != setupTestRead(t, name) {
		t.Fatal("second merge changed bytes")
	}
}

func TestSetupClaudeInvalidDoesNotWriteOrLeak(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".claude")
	name := path.Join(dir, "settings.json")
	for _, text := range []string{
		"", "// sentinel-secret\n{}", `{"sentinel-secret":`, `null`, `[]`,
		`{"hooks":null}`, `{"hooks":{"Stop":null}}`, `{"hooks":{"Stop":{}}}`,
		`{"hooks":{"Stop":[null]}}`, `{"hooks":{"Stop":[{"hooks":[{"command":123}]}]}}`,
		`{"hooks":{},"hooks":{}}`, `{"hooks":{"Stop":[],"Stop":[]}}`, `{} {}`,
	} {
		setupTestWrite(t, name, text)
		code, r, stderr := setupTestRun(t, "--no-docs")
		if code != 1 || r.Targets[0].Status != "error" || !strings.HasPrefix(stderr, "phroura: error: ") {
			t.Fatalf("input %q: %d %+v %q", text, code, r, stderr)
		}
		if setupTestRead(t, name) != text {
			t.Fatalf("rewrote %q", text)
		}
		b, _ := json.Marshal(r)
		if strings.Contains(stderr+string(b), "sentinel-secret") {
			t.Fatal("configuration leaked")
		}
	}
}

func TestSetupSymlinksAndPermissions(t *testing.T) {
	home := setupTestHome(t)
	claude, codex := path.Join(home, ".claude"), path.Join(home, ".codex")
	setupTestMkdir(t, claude)
	setupTestMkdir(t, codex)
	files := []struct{ link, content string }{
		{path.Join(claude, "settings.json"), `{}`},
		{path.Join(claude, "skills/phroura/SKILL.md"), "old skill"},
		{path.Join(codex, "hooks.json"), `{}`},
		{path.Join(codex, "config.toml"), "model = 'user'\n"},
		{path.Join(codex, "rules/phroura.rules"), "# phroura:managed\n# old rules\n"},
		{path.Join(codex, "AGENTS.md"), "user docs\n"},
	}
	for i, file := range files {
		target := path.Join(home, "referents", string(rune('a'+i)))
		setupTestWrite(t, target, file.content)
		if err := os.Chmod(target, 0o604); err != nil {
			t.Fatal(err)
		}
		setupTestMkdir(t, path.Dir(file.link))
		if err := os.Symlink(target, file.link); err != nil {
			t.Fatal(err)
		}
	}
	r := setupTestOK(t)
	for i, file := range files {
		if !r.Targets[i].Changed {
			t.Fatalf("%+v", r)
		}
		info, err := os.Lstat(file.link)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("link replaced: %s, %v", file.link, err)
		}
		info, err = os.Stat(file.link)
		if err != nil || info.Mode().Perm() != 0o604 || setupTestRead(t, file.link) == file.content {
			t.Fatalf("referent not updated with permissions: %s", file.link)
		}
	}
	// Relative final links also retain their identity.
	name := path.Join(claude, "settings.json")
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	setupTestWrite(t, path.Join(claude, "actual.json"), `{}`)
	if err := os.Symlink("actual.json", name); err != nil {
		t.Fatal(err)
	}
	setupTestOK(t, "--no-docs")
	if target, err := os.Readlink(name); err != nil || target != "actual.json" {
		t.Fatalf("relative link %q %v", target, err)
	}
	// Resolve '..' from the physical parent, even when the config directory
	// itself is a symlink. The referent may be on another filesystem.
	realDir := path.Join(home, "real", "config")
	alias := path.Join(home, "alias")
	setupTestMkdir(t, realDir)
	setupTestWrite(t, path.Join(home, "real", "actual.json"), `{}`)
	if err := os.Symlink(realDir, alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../actual.json", path.Join(realDir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	setupTestOK(t, "--claude-dir", alias, "--no-docs")
	if setupTestRead(t, path.Join(home, "real", "actual.json")) == "{}" {
		t.Fatal("relative referent of symlinked directory was not updated")
	}
}

func TestSetupDirectoriesAndEnvironment(t *testing.T) {
	home := setupTestHome(t)
	a, b, c := path.Join(home, "slot-a"), path.Join(home, "slot-b"), path.Join(home, "codex-slot")
	for _, dir := range []string{a, b, c} {
		setupTestMkdir(t, dir)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", a)
	t.Setenv("CODEX_HOME", c)
	r := setupTestOK(t, "--no-docs")
	if len(r.Targets) != 7 || r.Targets[0].Path != path.Join(a, "settings.json") || r.Targets[1].Path != path.Join(c, "hooks.json") || r.Targets[2].Path != path.Join(c, "config.toml") || r.Targets[3].Path != path.Join(c, "rules/phroura.rules") || r.Targets[4].Agent != proto.AgentPi || r.Targets[4].Status != "skipped" {
		t.Fatalf("env ignored: %+v", r)
	}
	r = setupTestOK(t, "--claude-dir", a, "--claude-dir="+b, "--claude-dir", b, "--claude-dir", path.Join(home, "absent"), "--codex-dir", c, "--no-docs")
	if len(r.Targets) != 9 || r.Targets[2].Status != "skipped" || r.Targets[2].Kind != "directory" || r.Targets[3].Path != path.Join(c, "hooks.json") || r.Targets[4].Path != path.Join(c, "config.toml") || r.Targets[5].Path != path.Join(c, "rules/phroura.rules") || r.Targets[6].Agent != proto.AgentPi || r.Targets[6].Status != "skipped" {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(path.Join(home, "absent")); !os.IsNotExist(err) {
		t.Fatal("missing directory was created")
	}
	for _, name := range []string{".claude", ".codex"} {
		if _, err := os.Stat(path.Join(home, name)); !os.IsNotExist(err) {
			t.Fatal("default dirs accessed")
		}
	}
	// A regular file used as a directory is an error, not skipped.
	setupTestWrite(t, path.Join(home, "not-dir"), "user")
	code, r, _ := setupTestRun(t, "--claude-dir", path.Join(home, "not-dir"))
	if code != 1 || r.Targets[0].Status != "error" {
		t.Fatalf("%d %+v", code, r)
	}
}

func TestSetupAgentDirFlag(t *testing.T) {
	home := setupTestHome(t)
	a, b, c := path.Join(home, "claude=slot"), path.Join(home, "second"), path.Join(home, "codex=slot")
	for _, dir := range []string{a, b, c} {
		setupTestMkdir(t, dir)
	}
	file := path.Join(home, "not-dir")
	setupTestWrite(t, file, "unchanged")
	for _, tc := range []struct {
		name        string
		legacy, new []string
		code        int
	}{
		{"claude", []string{"--claude-dir", a}, []string{"--agent-dir", "claude=" + a}, 0},
		{"codex", []string{"--codex-dir", c}, []string{"--agent-dir=codex=" + c}, 0},
		{"mixed order and deduplication", []string{"--claude-dir", b, "--claude-dir", a, "--codex-dir", c},
			[]string{"--agent-dir", "codex=" + c, "--agent-dir=claude=" + b, "--claude-dir", a, "--agent-dir", "claude=" + b + "/.", "--claude-dir=" + b}, 0},
		{"missing directory", []string{"--claude-dir", path.Join(home, "absent")}, []string{"--agent-dir", "claude=" + path.Join(home, "absent")}, 0},
		{"inaccessible directory", []string{"--codex-dir", file}, []string{"--agent-dir", "codex=" + file}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"--check", "--dry-run"} {
				for _, flags := range [][]string{nil, {"--no-hooks"}, {"--no-docs"}, {"--no-hooks", "--no-docs"}} {
					base := append([]string{"setup", "--json", mode}, flags...)
					oldCode, oldOut, oldErr := runCLI(t, Env{Getenv: os.Getenv}, append(append([]string{}, base...), tc.legacy...)...)
					newCode, newOut, newErr := runCLI(t, Env{Getenv: os.Getenv}, append(append([]string{}, base...), tc.new...)...)
					wantCode := tc.code
					if len(flags) == 2 {
						wantCode = 0
					}
					if oldCode != wantCode || newCode != oldCode || newOut != oldOut || newErr != oldErr || newOut == "" {
						t.Fatalf("%s %v: legacy = %d %q %q; new = %d %q %q", mode, flags, oldCode, oldOut, oldErr, newCode, newOut, newErr)
					}
				}
			}
		})
	}
	for _, tc := range []struct {
		name string
		args []string
		why  string
	}{
		{"missing value", []string{"--agent-dir"}, "directory flag needs a value"},
		{"missing assignment", []string{"--agent-dir=PRIVATE-DIRECTORY"}, "--agent-dir needs KIND=DIR"},
		{"unknown", []string{"--agent-dir", "cursor=PRIVATE-DIRECTORY"}, "unknown setup agent"},
		{"recognition only", []string{"--agent-dir", "gemini=PRIVATE-DIRECTORY"}, "unknown setup agent"},
		{"uppercase", []string{"--agent-dir", "Claude=PRIVATE-DIRECTORY"}, "invalid setup agent kind"},
		{"empty kind", []string{"--agent-dir", "=PRIVATE-DIRECTORY"}, "invalid setup agent kind"},
		{"invalid syntax", []string{"--agent-dir", "bad_kind=PRIVATE-DIRECTORY"}, "invalid setup agent kind"},
		{"empty directory", []string{"--agent-dir", "claude="}, "directory must not be empty"},
		{"no agents", []string{"--no-agents", "--tmux", "--agent-dir", "claude=" + a}, "--no-agents requires --tmux or --path and excludes agent flags"},
		{"legacy twice", []string{"--codex-dir", c, "--codex-dir", a}, "--codex-dir may only be given once"},
		{"new then legacy", []string{"--agent-dir", "codex=" + c, "--codex-dir", a}, "--codex-dir may only be given once"},
		{"legacy then new", []string{"--codex-dir", c, "--agent-dir", "codex=" + a}, "codex takes at most 1 directories"},
		{"new twice", []string{"--agent-dir", "codex=" + c, "--agent-dir=codex=" + a}, "codex takes at most 1 directories"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup"}, tc.args...)...)
			if code != 2 || out != "" || stderr != "phroura: usage: "+tc.why+"\n"+usageSetup+"\n" {
				t.Fatalf("got %d %q %q", code, out, stderr)
			}
		})
	}
	// Count new and legacy flags together before canonicalizing and deduplicating.
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	args := []string{"setup", "--json", "--check"}
	for i := 0; i < spec.SetupMaxDirs; i++ {
		if i%2 == 0 {
			args = append(args, "--agent-dir", "claude="+a)
		} else {
			args = append(args, "--claude-dir", a)
		}
	}
	code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, args...)
	wantCode, wantOut, wantErr := runCLI(t, Env{Getenv: os.Getenv}, "setup", "--json", "--check", "--claude-dir", a)
	if code != 0 || wantCode != 0 || out != wantOut || stderr != wantErr {
		t.Fatal("directory limit or deduplication changed the report")
	}
	for _, flag := range [][]string{{"--agent-dir", "claude=" + b}, {"--claude-dir", b}} {
		code, out, stderr = runCLI(t, Env{Getenv: os.Getenv}, append(append([]string{}, args...), flag...)...)
		want := fmt.Sprintf("phroura: usage: claude takes at most %d directories\n%s\n", spec.SetupMaxDirs, usageSetup)
		if code != 2 || out != "" || stderr != want {
			t.Fatalf("directory limit: %d %q %q", code, out, stderr)
		}
	}
}

func TestSetupCodexNotify(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".codex")
	name := path.Join(dir, "config.toml")
	helper := path.Join(home, ".phroura/bin/phroura")
	quoted, _ := json.Marshal(helper)
	line := "notify = [" + string(quoted) + `, "hook", "codex"]` + "\n"
	for _, text := range []string{"", "model = 'test'", "# comment\nmodel = 'test'\n\n[projects.user]\ntrust_level = 'trusted'\n", "# comment\r\n[profile]\r\nx = 1\r\n"} {
		setupTestWrite(t, name, text)
		setupTestOK(t, "--no-docs")
		got := setupTestRead(t, name)
		expected := text
		if strings.Contains(text, "[") {
			index := strings.Index(text, "[")
			insert := line
			if strings.Contains(text, "\r\n") {
				insert = strings.ReplaceAll(line, "\n", "\r\n")
			}
			expected = text[:index] + insert + text[index:]
		} else {
			if len(expected) > 0 && !strings.HasSuffix(expected, "\n") {
				expected += "\n"
			}
			expected += line
		}
		if got != expected {
			t.Fatalf("got %q want %q", got, expected)
		}
		info, _ := os.Stat(name)
		setupTestOK(t, "--no-docs")
		after, _ := os.Stat(name)
		if setupTestRead(t, name) != got || !os.SameFile(info, after) {
			t.Fatal("our notify rewritten")
		}
	}
	for _, text := range []string{
		"notify = ['other', 'hook']\n[table]\nx=1\n",
		"notify = [\"/secret/sentinel-secret\"]\n", "'notify' = ['other']\n",
		line + line, "notify = [\n'other'\n]\n", "notify = 'broken\n",
		`"\u006eotify" = ['other']` + "\n", "notify.command = 'other'\n",
		"[notify]\ncommand = 'other'\n", "[projects]\nx = 1\n[notify.command]\nx = 2\n",
	} {
		setupTestWrite(t, name, text)
		code, r, stderr := setupTestRun(t, "--no-docs")
		if code != 1 || r.Targets[2].Status != "conflict" || !strings.Contains(stderr, "only one slot") {
			t.Fatalf("%d %+v %q", code, r, stderr)
		}
		if setupTestRead(t, name) != text || strings.Contains(stderr, "sentinel-secret") {
			t.Fatal("notify overwritten or leaked")
		}
	}
	// Quoted keys, literal strings, whitespace, comments and multiline arrays.
	for _, text := range []string{
		`"notify" = ['` + helper + `', 'hook', 'codex'] # keep` + "\n",
		`"\u006eotify" = ['` + helper + `', 'hook', 'codex']` + "\n",
		"notify = [\n" + string(quoted) + ", # path\n'hook', 'codex',\n]\n",
	} {
		setupTestWrite(t, name, text)
		setupTestOK(t, "--no-docs")
		if setupTestRead(t, name) != text {
			t.Fatal("equivalent notify changed")
		}
	}
	// Text inside multiline strings/arrays must never become a top-level key.
	text := "prompt = '''\nnotify = ['user']\n[fake]\n'''\nitems = [\n'[also fake]',\n]\n[real]\nnotify = ['table-local']\n"
	setupTestWrite(t, name, text)
	setupTestOK(t, "--no-docs")
	expected := strings.Replace(text, "[real]", line+"[real]", 1)
	if setupTestRead(t, name) != expected {
		t.Fatal("multiline text misidentified")
	}
	// A BOM is not part of the first line, and up to two quotes may end a
	// multiline string right before its closing three.
	bom := string([]byte{0xef, 0xbb, 0xbf})
	for _, tc := range []struct{ text, want string }{
		{bom + "[tui]\nx = 1\n", bom + line + "[tui]\nx = 1\n"},
		{`x = """a""""` + "\nmodel = 1\n", `x = """a""""` + "\nmodel = 1\n" + line},
		{`x = '''a'''''` + "\n[t]\n", `x = '''a'''''` + "\n" + line + "[t]\n"},
	} {
		setupTestWrite(t, name, tc.text)
		setupTestOK(t, "--no-docs")
		if got := setupTestRead(t, name); got != tc.want {
			t.Fatalf("got %q want %q", got, tc.want)
		}
	}
	text = bom + "notify = ['other']\nmodel = 'a'\n"
	setupTestWrite(t, name, text)
	if code, r, _ := setupTestRun(t, "--no-docs"); code != 1 || r.Targets[2].Status != "conflict" || setupTestRead(t, name) != text {
		t.Fatalf("notify after a BOM: %d %+v", code, r)
	}
}

func TestSetupDocsBlockAndSkill(t *testing.T) {
	home := setupTestHome(t)
	codex, claude := path.Join(home, ".codex"), path.Join(home, ".claude")
	name := path.Join(codex, "AGENTS.md")
	setupTestMkdir(t, claude)
	setupTestMkdir(t, codex)
	setupTestOK(t, "--no-hooks")
	block := setupTestRead(t, name)
	if !strings.HasPrefix(block, setupBegin+"\n") || !strings.HasSuffix(block, setupEnd+"\n") {
		t.Fatalf("%q", block)
	}
	for _, prefix := range []string{"user text", "user text\n", "user text\n\n"} {
		setupTestWrite(t, name, prefix)
		setupTestOK(t, "--no-hooks")
		got := setupTestRead(t, name)
		separator := "\n"
		if !strings.HasSuffix(prefix, "\n") {
			separator = "\n\n"
		}
		if got != prefix+separator+block {
			t.Fatalf("append changed prefix %q", got)
		}
	}
	prefix, suffix := "\xef\xbb\xbfkeep\r\n\n", "\r\nlast byte!"
	setupTestWrite(t, name, prefix+setupBegin+"\nold\n"+setupEnd+suffix)
	setupTestOK(t, "--no-hooks")
	expected := prefix + strings.ReplaceAll(strings.TrimSuffix(block, "\n"), "\n", "\r\n") + suffix
	if setupTestRead(t, name) != expected {
		t.Fatal("block-external bytes changed")
	}
	info, _ := os.Stat(name)
	setupTestOK(t, "--no-hooks")
	after, _ := os.Stat(name)
	if setupTestRead(t, name) != expected || !os.SameFile(info, after) {
		t.Fatal("block not idempotent")
	}
	skill := path.Join(claude, "skills/phroura/SKILL.md")
	setupTestWrite(t, skill, "old skill")
	setupTestOK(t, "--no-hooks")
	if setupTestRead(t, skill) != string(setupSkill) {
		t.Fatal("skill not updated")
	}
	for _, malformed := range []string{setupBegin, setupEnd, setupEnd + setupBegin, setupBegin + setupBegin + setupEnd, setupBegin + setupEnd + setupEnd} {
		setupTestWrite(t, name, malformed)
		code, r, _ := setupTestRun(t, "--no-hooks")
		if code != 1 || r.Targets[1].Status != "error" || setupTestRead(t, name) != malformed {
			t.Fatalf("bad markers changed: %d %+v", code, r)
		}
	}
}

func TestSetupCheckDryRunAndDisabled(t *testing.T) {
	home := setupTestHome(t)
	claude, codex := path.Join(home, ".claude"), path.Join(home, ".codex")
	setupTestMkdir(t, claude)
	setupTestMkdir(t, codex)
	for _, flag := range []string{"--check", "--dry-run"} {
		r := setupTestOK(t, flag)
		if r.Mode != strings.TrimPrefix(flag, "--") || len(r.Targets) != 9 || r.Targets[6].Agent != proto.AgentPi || r.Targets[6].Status != "skipped" {
			t.Fatalf("%+v", r)
		}
		for _, target := range r.Targets[:6] {
			if target.Changed || target.Status != "missing" || target.Action != "create" {
				t.Fatalf("%+v", target)
			}
		}
		for _, dir := range []string{claude, codex} {
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatal("read-only mode created files")
			}
		}
	}
	setupTestWrite(t, path.Join(claude, "settings.json"), `{}`)
	setupTestWrite(t, path.Join(codex, "config.toml"), "# keep\n")
	for _, flag := range []string{"--check", "--dry-run"} {
		r := setupTestOK(t, flag)
		for _, i := range []int{0, 3} {
			if r.Targets[i].Status != "outdated" || r.Targets[i].Changed {
				t.Fatalf("%+v", r)
			}
		}
		if setupTestRead(t, path.Join(claude, "settings.json")) != "{}" || setupTestRead(t, path.Join(codex, "config.toml")) != "# keep\n" {
			t.Fatal("read-only mode changed files")
		}
	}
	r := setupTestOK(t, "--no-docs", "--no-hooks")
	if len(r.Targets) != 0 {
		t.Fatalf("disabled targets: %+v", r)
	}
	// Human output is one short English line per file.
	code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, "setup", "--dry-run")
	if code != 0 || stderr != "" || len(strings.Split(strings.TrimSpace(out), "\n")) != 9 || !strings.Contains(out, "outdated") {
		t.Fatalf("%d %q %q", code, out, stderr)
	}
}

func TestSetupUsageAndUnsafeTargets(t *testing.T) {
	home := setupTestHome(t)
	for _, args := range [][]string{
		{"--check", "--dry-run"}, {"extra"}, {"--bogus"}, {"--claude-dir"}, {"--claude-dir="},
		{"--codex-dir="}, {"--claude-dir", "--json"}, {"--codex-dir", home, "--codex-dir", home},
		{"--", "--claude-dir", home},
	} {
		code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup"}, args...)...)
		if code != 2 || out != "" || !strings.HasPrefix(stderr, "phroura: usage:") {
			t.Fatalf("%v: %d %q %q", args, code, out, stderr)
		}
	}
	code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, "setup", "--help")
	if code != 0 || out != usageSetup+"\n" || stderr != "" {
		t.Fatalf("%d %q %q", code, out, stderr)
	}
	dir := path.Join(home, ".claude")
	setupTestMkdir(t, dir)
	name := path.Join(dir, "settings.json")
	if err := os.Symlink("absent", name); err != nil {
		t.Fatal(err)
	}
	code, r, _ := setupTestRun(t, "--no-docs")
	if code != 1 || r.Targets[0].Status != "error" {
		t.Fatalf("%d %+v", code, r)
	}
	if _, err := os.Readlink(name); err != nil {
		t.Fatal("dangling link replaced")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("settings.json", name); err != nil {
		t.Fatal(err)
	}
	code, r, _ = setupTestRun(t, "--no-docs")
	if code != 1 || r.Targets[0].Status != "error" {
		t.Fatalf("%d %+v", code, r)
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	setupTestMkdir(t, name)
	code, r, _ = setupTestRun(t, "--no-docs")
	if code != 1 || r.Targets[0].Status != "error" {
		t.Fatalf("%d %+v", code, r)
	}
}

func TestSetupEmbeddedCommandsImplemented(t *testing.T) {
	setupTestHome(t)
	commands := regexp.MustCompile("`phroura ([a-z][a-z-]*)")
	for _, doc := range [][]byte{setupSkill, setupAgents} {
		matches := commands.FindAllSubmatch(doc, -1)
		if len(matches) < 2 {
			t.Fatal("command guard did not inspect docs")
		}
		for _, match := range matches {
			command := string(match[1])
			code, out, stderr := runCLI(t, Env{}, command, "--help")
			if code != 0 || out == "" || stderr != "" {
				t.Errorf("embedded docs advertise unimplemented command %s: %d %q %q", command, code, out, stderr)
			}
		}
	}
	if !bytes.HasPrefix(setupSkill, []byte("---\nname: phroura\ndescription:")) {
		t.Fatal("missing skill frontmatter")
	}
	// Delegating goes through delegate, as appendix C says; spawn is the low-level
	// command it is built on, without rounds, checks or cards (ADR-0027, ADR-0077).
	for _, doc := range [][]byte{setupSkill, setupAgents} {
		if !bytes.Contains(doc, []byte("use `phroura delegate`")) || bytes.Contains(doc, []byte("`phroura spawn")) {
			t.Error("embedded docs must teach phroura delegate, not phroura spawn")
		}
	}
}

func TestSetupClaudeSevenHooksNeedPermissionRequest(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".claude")
	name := path.Join(dir, "settings.json")
	group := `[{"hooks":[{"type":"command","command":"$HOME/.phroura/bin/phroura hook claude"}]}]`
	events := []string{"SessionStart", "UserPromptSubmit", "PostToolUse", "Notification", "Stop", "StopFailure", "SessionEnd"}
	var entries []string
	for _, event := range events {
		entries = append(entries, `"`+event+`":`+group)
	}
	old := `{"keep":true,"hooks":{` + strings.Join(entries, ",") + `}}`
	setupTestWrite(t, name, old)
	report := setupTestOK(t, "--check", "--no-docs")
	if report.Targets[0].Status != "outdated" || report.Targets[0].Changed {
		t.Fatal("seven hooks were considered current", report)
	}
	if setupTestRead(t, name) != old {
		t.Fatal("check rewrote settings")
	}
	setupTestOK(t, "--no-docs")
	next := setupTestRead(t, name)
	root, err := setupReadObject([]byte(next))
	if err != nil {
		t.Fatal(err)
	}
	hooks, err := setupReadObject(root.get("hooks"))
	if err != nil || len(hooks) != 8 {
		t.Fatal("missing eighth hook", err)
	}
	for i, event := range events {
		if hooks[i].key != event || string(hooks[i].value) != group {
			t.Fatal("existing hooks changed")
		}
	}
	if hooks[7].key != "PermissionRequest" {
		t.Fatal("missing event was not appended")
	}
	if !strings.HasPrefix(next, strings.TrimSuffix(old, "}}")) {
		t.Fatal("existing bytes were reordered")
	}
	setupTestOK(t, "--remove", "--no-docs")
	if setupTestRead(t, name) != `{"keep":true}` {
		t.Fatal("remove did not remove all eight owned hooks")
	}
}
