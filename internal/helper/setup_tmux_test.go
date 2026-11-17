package helper

import (
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// All commands go to this fixture; its state and HOME are temporary. Logging
// records even reads, so a check/dry-run accidentally setting anything is visible.
func setupFakeTmux(t *testing.T) (string, Env) {
	t.Helper()
	home := setupTestHome(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	root := t.TempDir()
	setupTestWrite(t, path.Join(root, "version"), "tmux 3.4\n")
	for _, o := range proto.TmuxRecommended {
		value := o.Value
		if o.Name == "terminal-features" {
			value = "screen*:title\nxterm*:RGB:extkeys:focus"
		}
		setupTestWrite(t, path.Join(root, o.Name), value+"\n")
	}
	script := path.Join(root, "tmux")
	setupTestWrite(t, script, `#!/bin/sh
root=`+shellQuote(root)+`
printf '%s\n' "$*" >> "$root/calls"
if [ "$1" = '-L' ] && [ "$2" = 'default' ]; then
 shift 2
elif [ "$1" != '-V' ]; then
 exit 92
fi
case "$1" in
-V) cat "$root/version" ;;
show-options)
 if [ -f "$root/server-error" ]; then cat "$root/server-error"; exit 1; fi
 if [ -f "$root/no-server" ]; then echo 'no server running'; exit 1; fi
 if [ -f "$root/fallback" ] && [ "$2" = '-gv' ]; then echo 'unknown option'; exit 1; fi
 if [ -f "$root/read-fail" ]; then echo 'private sentinel'; exit 1; fi
 cat "$root/$3" ;;
set-option)
 if [ -f "$root/set-fail" ]; then echo 'private sentinel'; exit 1; fi
 printf '%s\n' "$4" > "$root/$3" ;;
*) exit 1 ;;
esac
`)
	if err := os.Chmod(script, 0o700); err != nil {
		t.Fatal(err)
	}
	return home, Env{Getenv: os.Getenv, LookPath: func(string) (string, error) { return script, nil }}
}

func runTmuxSetup(t *testing.T, env Env, args ...string) (int, proto.SetupTarget) {
	t.Helper()
	args = append([]string{"setup", "--json", "--tmux", "--no-agents"}, args...)
	code, out, stderr := runCLI(t, env, args...)
	var r proto.SetupReport
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(r.Targets) != 1 {
		t.Fatalf("%d %s %s (%v)", code, out, stderr, err)
	}
	if strings.Contains(out+stderr, "private sentinel") {
		t.Fatal("leaked command output")
	}
	if !strings.Contains(out, `"options":[`) {
		t.Fatal("missing options array", out)
	}
	return code, r.Targets[0]
}

func fakeTmuxRoot(t *testing.T, env Env) string {
	t.Helper()
	name, _ := env.LookPath("tmux")
	return path.Dir(name)
}
func tmuxSetCalls(t *testing.T, env Env) []string {
	t.Helper()
	b, err := os.ReadFile(path.Join(fakeTmuxRoot(t, env), "calls"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var calls []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "-L default set-option ") {
			calls = append(calls, line)
		}
	}
	return calls
}

func TestSetupTmuxUnavailable(t *testing.T) {
	for _, version := range []string{"absent", "tmux 3.2\n", "tmux 3.3a\n", "tmux 4.0\n", "invalid\n"} {
		t.Run(strings.TrimSpace(version), func(t *testing.T) {
			home, env := setupFakeTmux(t)
			if version == "absent" {
				env.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
			} else {
				setupTestWrite(t, path.Join(fakeTmuxRoot(t, env), "version"), version)
			}
			args := []string{}
			if version == "tmux 3.3a\n" || version == "tmux 4.0\n" {
				args = []string{"--check"}
			}
			code, item := runTmuxSetup(t, env, args...)
			switch version {
			case "absent":
				if code != 0 || item.Status != proto.SetupSkipped || item.Path != "" || item.Message != "tmux not installed" {
					t.Fatal(item)
				}
			case "tmux 3.2\n":
				if code != 0 || item.Status != proto.SetupSkipped || item.Message != "tmux 3.3 or later required" {
					t.Fatal(item)
				}
			case "invalid\n":
				if code != 1 || item.Status != proto.SetupError {
					t.Fatal(item)
				}
			default:
				if code != 0 || item.Status != proto.SetupMissing {
					t.Fatal(item)
				}
			}
			if _, err := os.Stat(path.Join(home, ".tmux.conf")); !os.IsNotExist(err) {
				t.Fatal("wrote configuration")
			}
		})
	}
}

func TestSetupTmuxFiles(t *testing.T) {
	for _, kind := range []string{"create", "append", "replace", "ready", "symlink", "xdg", "home-xdg", "relative-xdg", "no-server", "user", "check", "dry-run"} {
		t.Run(kind, func(t *testing.T) {
			home, env := setupFakeTmux(t)
			name := path.Join(home, ".tmux.conf")
			before, want := "", tmuxSetupBlock()+"\n"
			args := []string{}
			switch kind {
			case "append", "symlink", "xdg", "home-xdg", "relative-xdg":
				before = "# preserve tabs\tand no final newline"
				want = before + "\n\n" + tmuxSetupBlock() + "\n"
			case "replace":
				before = "# prefix\n\n" + tmuxSetupBegin + "\nold\n" + tmuxSetupEnd + "\n# suffix\t\n"
				want = "# prefix\n\n" + tmuxSetupBlock() + "\n# suffix\t\n"
			case "ready":
				before = tmuxSetupBlock() + "\n"
				want = before
			case "no-server":
				setupTestWrite(t, path.Join(fakeTmuxRoot(t, env), "no-server"), "")
			case "user":
				before = "set -s extended-keys always\nset -as terminal-features 'xterm*:RGB:extkeys'\nset-option -gq allow-passthrough all\nset -g set-clipboard on\nset -g focus-events on\nset -g mouse on\n"
				want = before
			case "check", "dry-run":
				args = []string{"--" + kind}
			}
			if kind == "xdg" {
				t.Setenv("XDG_CONFIG_HOME", path.Join(home, "xdg"))
				name = path.Join(home, "xdg/tmux/tmux.conf")
			}
			if kind == "home-xdg" {
				name = path.Join(home, ".config/tmux/tmux.conf")
			}
			if kind == "relative-xdg" {
				t.Setenv("XDG_CONFIG_HOME", "relative")
				name = path.Join(home, ".config/tmux/tmux.conf")
			}
			target := name
			if kind == "symlink" {
				target = path.Join(home, "actual")
				if err := os.Symlink("actual", name); err != nil {
					t.Fatal(err)
				}
			}
			if before != "" {
				setupTestWrite(t, target, before)
			}
			info, _ := os.Stat(target)
			code, item := runTmuxSetup(t, env, args...)
			if code != 0 || item.Path != name {
				t.Fatalf("%d %+v", code, item)
			}
			if kind == "check" || kind == "dry-run" {
				if item.Status != proto.SetupMissing || item.Action != proto.SetupCreate || item.Changed || len(item.Options) != 6 {
					t.Fatal(item)
				}
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatal("read-only mode wrote")
				}
			} else {
				if item.Status != proto.SetupOK || len(item.Options) != 0 || item.Changed != (kind != "ready" && kind != "user") {
					t.Fatal(item)
				}
				if got := setupTestRead(t, target); got != want {
					t.Fatalf("got %q want %q", got, want)
				}
				after, _ := os.Stat(target)
				if info != nil && (after.Mode() != info.Mode() || (kind == "ready" || kind == "user") && !os.SameFile(info, after)) {
					t.Fatal("permissions or unchanged inode modified")
				}
				if info == nil && after.Mode().Perm() != 0o600 {
					t.Fatal("wrong new permissions")
				}
			}
			if kind == "symlink" {
				link, err := os.Readlink(name)
				if err != nil || link != "actual" {
					t.Fatal("lost link", err)
				}
			}
			if calls := tmuxSetCalls(t, env); len(calls) != 0 {
				t.Fatal("unnecessary set", calls)
			}
		})
	}
}

func TestSetupTmuxConflictAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name, text, status string
		options            []string
	}{
		{"off", "set -g set-clipboard off\n", proto.SetupConflict, []string{"set-clipboard"}},
		{"unset", "set-option -gqu focus-events\n", proto.SetupConflict, []string{"focus-events"}},
		{"mouse off", "set -g mouse off\n", proto.SetupConflict, []string{"mouse"}},
		{"mixed", "set -s extended-keys off\nset -g allow-passthrough off\n", proto.SetupConflict, []string{"extended-keys", "allow-passthrough"}},
		{"unpaired", tmuxSetupBegin + "\n", proto.SetupError, []string{}},
		{"inline-marker", "prefix " + tmuxSetupBegin + "\n" + tmuxSetupEnd + "\n", proto.SetupError, []string{}},
		{"reverse", tmuxSetupEnd + "\n" + tmuxSetupBegin + "\n", proto.SetupError, []string{}},
		{"duplicate", tmuxSetupBlock() + "\n" + tmuxSetupBlock() + "\n", proto.SetupError, []string{}},
		{"large", strings.Repeat("x", tmuxSetupLimit+1), proto.SetupError, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, env := setupFakeTmux(t)
			name := path.Join(home, ".tmux.conf")
			setupTestWrite(t, name, tc.text)
			code, item := runTmuxSetup(t, env)
			if code != 1 || item.Status != tc.status || item.Changed || !reflect.DeepEqual(item.Options, tc.options) {
				t.Fatal(code, item)
			}
			if setupTestRead(t, name) != tc.text || len(tmuxSetCalls(t, env)) != 0 {
				t.Fatal("modified conflicting/invalid configuration")
			}
		})
	}
}

func TestSetupTmuxAppliesOnlyMissingEffectiveOptions(t *testing.T) {
	for _, mode := range []string{"apply", "check", "dry-run", "fallback", "set-fail", "read-fail", "terminal-features"} {
		t.Run(mode, func(t *testing.T) {
			home, env := setupFakeTmux(t)
			root := fakeTmuxRoot(t, env)
			name := path.Join(home, ".tmux.conf")
			setupTestWrite(t, name, tmuxSetupBlock()+"\n")
			before, _ := os.Stat(name)
			setupTestWrite(t, path.Join(root, "extended-keys"), "off\n")
			setupTestWrite(t, path.Join(root, "focus-events"), "off\n")
			if mode == "fallback" || mode == "set-fail" || mode == "read-fail" {
				setupTestWrite(t, path.Join(root, mode), "")
			}
			if mode == "terminal-features" {
				setupTestWrite(t, path.Join(root, "terminal-features"), "screen*:extkeys\nxterm*:RGB\n")
			}
			args := []string{}
			if mode == "check" || mode == "dry-run" {
				args = []string{"--" + mode}
			}
			code, item := runTmuxSetup(t, env, args...)
			calls := tmuxSetCalls(t, env)
			after, _ := os.Stat(name)
			if !os.SameFile(before, after) {
				t.Fatal("rewrote ready file")
			}
			switch mode {
			case "check", "dry-run":
				if item.Status != proto.SetupOutdated || item.Changed || !reflect.DeepEqual(item.Options, []string{"extended-keys", "focus-events"}) || len(calls) != 0 {
					t.Fatal(item, calls)
				}
			case "set-fail", "read-fail":
				if code != 1 || item.Status != proto.SetupError {
					t.Fatal(item)
				}
			default:
				want := []string{"-L default set-option -s extended-keys on", "-L default set-option -g focus-events on"}
				if mode == "terminal-features" {
					want = []string{"-L default set-option -s extended-keys on", "-L default set-option -as terminal-features xterm*:extkeys", "-L default set-option -g focus-events on"}
				}
				if code != 0 || item.Status != proto.SetupOK || !item.Changed || !reflect.DeepEqual(calls, want) {
					t.Fatal(code, item, calls)
				}
			}
		})
	}
}

func TestSetupTmuxUsageAndAgentCompatibility(t *testing.T) {
	home, env := setupFakeTmux(t)
	for _, args := range [][]string{{"--no-agents"}, {"--tmux", "--no-agents", "--claude-dir", home}, {"--tmux", "--no-agents", "--codex-dir", home}, {"--tmux", "--no-agents", "--agent-dir", "pi=" + home}, {"--tmux", "--no-agents", "--no-hooks"}, {"--tmux", "--no-agents", "--no-docs"}} {
		code, out, _ := runCLI(t, env, append([]string{"setup", "--json"}, args...)...)
		if code != 2 || out != "" {
			t.Fatal(args, code, out)
		}
	}
	// No --tmux emits only the agent report, without options.
	code, out, _ := runCLI(t, env, "setup", "--json", "--check")
	want := proto.SetupReport{Mode: proto.SetupCheck, Targets: []proto.SetupTarget{
		{Agent: "claude", Kind: "directory", Path: path.Join(home, ".claude"), Status: "skipped", Action: "none", Message: "directory missing"},
		{Agent: "codex", Kind: "directory", Path: path.Join(home, ".codex"), Status: "skipped", Action: "none", Message: "directory missing"},
		{Agent: "pi", Kind: "directory", Path: path.Join(home, ".pi/agent"), Status: "skipped", Action: "none", Message: "directory missing"},
		{Agent: proto.AgentAgy, Kind: "directory", Path: path.Join(home, ".gemini"), Status: "skipped", Action: "none", Message: "directory missing"},
		{Agent: proto.AgentOpenCode, Kind: "directory", Path: path.Join(home, ".config/opencode"), Status: "skipped", Action: "none", Message: "directory missing"},
	}}
	encoded, _ := json.Marshal(want)
	if code != 0 || out != string(encoded)+"\n" || strings.Contains(out, "options") {
		t.Fatal(code, out)
	}
	code, out, _ = runCLI(t, env, "setup", "--json", "--check", "--tmux")
	var report proto.SetupReport
	if err := json.Unmarshal([]byte(out), &report); err != nil || code != 0 || len(report.Targets) != 6 || report.Targets[5].Kind != proto.SetupTmux {
		t.Fatal(out, err)
	}
}

func TestSetupTmuxApplyFailureKeepsWrittenFile(t *testing.T) {
	home, env := setupFakeTmux(t)
	root := fakeTmuxRoot(t, env)
	setupTestWrite(t, path.Join(root, "extended-keys"), "off\n")
	setupTestWrite(t, path.Join(root, "set-fail"), "")
	code, item := runTmuxSetup(t, env)
	if code != 1 || item.Status != proto.SetupError || !item.Changed || item.Message != "could not apply to the running tmux server" || len(item.Options) != 0 {
		t.Fatal(code, item)
	}
	if setupTestRead(t, path.Join(home, ".tmux.conf")) != tmuxSetupBlock()+"\n" {
		t.Fatal("lost written block after set failure")
	}
}

func TestSetupTmuxStatementParsing(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		conflict   bool
	}{
		{"target", "set -g -t work set-clipboard off\n", true},
		{"inline-target", "set -gtwork set-clipboard off\n", true},
		{"target-not-flags", "set -gtau set-clipboard on\n", false},
		{"quoted-target", "set -gt '#work space' -g set-clipboard off\n", true},
		{"double-quoted-option", "set -g \"set-clipboard\" off\n", true},
		{"single-quoted-option", "set -g 'set-clipboard' off\n", true},
		{"option-continuation", "set -g \\\nset-clipboard off\n", true},
		{"option-continuation-on", "set -g \\\nset-clipboard on\n", false},
		{"value-continuation", "set -g set-clipboard \\\non\n", false},
		{"value-continuation-off", "set -g set-clipboard \\\noff\n", true},
		{"crlf-continuation", "set -g set-clipboard \\\r\non\r\n", false},
		{"setw", "setw -g allow-passthrough off\n", true},
		{"set-window-option", "set-window-option -g allow-passthrough off\n", true},
		{"indexed-option", "set -g 'set-clipboard[3]' off\n", true},
		{"end-flags", "set -g -- set-clipboard off\n", true},
		{"combined-unset", "set -gqu set-clipboard\n", true},
		{"comments", "# set -g set-clipboard off\nset -g set-clipboard on # set -g set-clipboard off\n", false},
		{"quoted-whitespace", "set -g set-clipboard 'on off'\n", true},
		{"quoted-comment", "set -g set-clipboard '# on'\n", true},
		{"statement-separator", "set -g set-clipboard on; set -g set-clipboard off\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, env := setupFakeTmux(t)
			name := path.Join(home, ".tmux.conf")
			original := tmuxSetupBlock() + "\n" + tc.text
			setupTestWrite(t, name, original)
			code, item := runTmuxSetup(t, env)
			if tc.conflict {
				option := "set-clipboard"
				if strings.Contains(tc.text, "allow-passthrough") {
					option = "allow-passthrough"
				}
				if code != 1 || item.Status != proto.SetupConflict || !reflect.DeepEqual(item.Options, []string{option}) {
					t.Fatal(code, item)
				}
			} else if code != 0 || item.Status != proto.SetupOK {
				t.Fatal(code, item)
			}
			if item.Changed || setupTestRead(t, name) != original || len(tmuxSetCalls(t, env)) != 0 {
				t.Fatal("configuration changed during statement check")
			}
		})
	}
}

func TestSetupTmuxTerminalFeaturesOrder(t *testing.T) {
	var scalars []string
	for _, o := range proto.TmuxRecommended {
		if o.Name != "terminal-features" {
			scalars = append(scalars, "set "+o.Flags+" "+o.Name+" "+o.Value)
		}
	}
	for _, tc := range []struct {
		name, before, after string
		block               bool
		status              string
	}{
		{"append-then-replace", "set -as terminal-features 'xterm*:extkeys'\nset -s terminal-features 'screen*:RGB'\n", "", false, proto.SetupMissing},
		{"replace-then-append", "set -s terminal-features 'screen*:RGB'\nset -as terminal-features 'xterm*:extkeys'\n", "", false, proto.SetupOK},
		{"replacement-provides", "set -s terminal-features 'screen*:RGB xterm*:RGB:extkeys'\n", "", false, proto.SetupOK},
		{"indexed-provides", "set -s 'terminal-features[3]' 'xterm*:extkeys'\n", "", false, proto.SetupOK},
		{"indexed-retains", "set -as terminal-features 'xterm*:extkeys'\nset -s terminal-features[3] 'screen*:RGB'\n", "", false, proto.SetupOK},
		{"unset-clears", "set -as terminal-features 'xterm*:extkeys'\nset -su terminal-features\n", "", false, proto.SetupMissing},
		{"quoted-comment-is-value", "set -s terminal-features '#ignored xterm*:extkeys' # comment\n", "", false, proto.SetupOK},
		{"before-block-overridden", "set -s terminal-features 'screen*:RGB'\n", "", true, proto.SetupOK},
		{"after-block-replaces", "", "set -s terminal-features 'screen*:RGB'\n", true, proto.SetupConflict},
		{"after-block-unsets", "", "set -su terminal-features\n", true, proto.SetupConflict},
		{"after-block-indexed-retains", "", "set -s terminal-features[3] 'screen*:RGB'\n", true, proto.SetupOK},
		{"after-block-append-retains", "", "set -as terminal-features 'screen*:RGB'\n", true, proto.SetupOK},
		{"after-block-restores", "", "set -s terminal-features 'screen*:RGB'\nset -as terminal-features 'xterm*:extkeys'\n", true, proto.SetupOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, env := setupFakeTmux(t)
			text := strings.Join(scalars, "\n") + "\n" + tc.before
			if tc.block {
				text += tmuxSetupBlock() + "\n"
			}
			text += tc.after
			name := path.Join(home, ".tmux.conf")
			setupTestWrite(t, name, text)
			args := []string{}
			if tc.status != proto.SetupConflict {
				args = []string{"--check"}
			}
			code, item := runTmuxSetup(t, env, args...)
			if item.Status != tc.status || (code == 1) != (tc.status == proto.SetupConflict) {
				t.Fatal(code, item)
			}
			var want []string
			if tc.status != proto.SetupOK {
				want = []string{"terminal-features"}
			}
			if !reflect.DeepEqual(item.Options, want) && !(len(item.Options) == 0 && len(want) == 0) {
				t.Fatal(item.Options, want)
			}
			if item.Changed || setupTestRead(t, name) != text || len(tmuxSetCalls(t, env)) != 0 {
				t.Fatal("modified configuration")
			}
		})
	}
}

func TestSetupTmuxServerDetection(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		absent       bool
	}{
		{"no-server", "no server running on /fixture", true},
		{"missing-socket", "error connecting to /fixture (No such file or directory)", true},
		{"refused", "error connecting to /fixture (Connection refused)", true},
		{"permission", "error connecting to /fixture (Permission denied)", false},
		{"unrelated-missing-file", "No such file or directory", false},
		{"unrelated-refused", "Connection refused", false},
		{"other-connect-error", "error connecting to /fixture (private sentinel)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, env := setupFakeTmux(t)
			setupTestWrite(t, path.Join(fakeTmuxRoot(t, env), "server-error"), tc.output)
			code, item := runTmuxSetup(t, env)
			if tc.absent {
				if code != 0 || item.Status != proto.SetupOK || !item.Changed {
					t.Fatal(code, item)
				}
			} else {
				if code != 1 || item.Status != proto.SetupError || item.Message != "could not read running tmux options" || item.Changed {
					t.Fatal(code, item)
				}
				if _, err := os.Stat(path.Join(home, ".tmux.conf")); !os.IsNotExist(err) {
					t.Fatal("wrote after server read error")
				}
			}
			if len(tmuxSetCalls(t, env)) != 0 {
				t.Fatal("set after server read error/absence")
			}
		})
	}
}

func TestSetupTmuxDefaultSocket(t *testing.T) {
	_, env := setupFakeTmux(t)
	root := fakeTmuxRoot(t, env)
	t.Setenv("TMUX", path.Join(root, "other.sock")+",123,0")
	t.Setenv("TMUX_TMPDIR", root)
	setupTestWrite(t, path.Join(root, "focus-events"), "off\n")
	code, item := runTmuxSetup(t, env)
	if code != 0 || item.Status != proto.SetupOK {
		t.Fatal(code, item)
	}
	calls := strings.Split(strings.TrimSpace(setupTestRead(t, path.Join(root, "calls"))), "\n")
	for _, call := range calls {
		if call != "-V" && !strings.HasPrefix(call, "-L default show-options ") && !strings.HasPrefix(call, "-L default set-option ") {
			t.Fatal("wrong socket arguments", call)
		}
	}
	if got := tmuxSetCalls(t, env); !reflect.DeepEqual(got, []string{"-L default set-option -g focus-events on"}) {
		t.Fatal(got)
	}
}

func TestSetupTmuxDevelopmentVersions(t *testing.T) {
	for _, version := range []string{"tmux next-3.5", "tmux master"} {
		t.Run(version, func(t *testing.T) {
			_, env := setupFakeTmux(t)
			setupTestWrite(t, path.Join(fakeTmuxRoot(t, env), "version"), version+"\n")
			code, item := runTmuxSetup(t, env, "--check")
			if code != 0 || item.Status != proto.SetupMissing || len(item.Options) != 6 {
				t.Fatal(code, item)
			}
		})
	}
}

func TestSetupTmuxGeneratedSizeLimit(t *testing.T) {
	home, env := setupFakeTmux(t)
	name := path.Join(home, ".tmux.conf")
	text := "#" + strings.Repeat("x", tmuxSetupLimit-1)
	setupTestWrite(t, name, text)
	before, _ := os.Stat(name)
	code, item := runTmuxSetup(t, env)
	after, _ := os.Stat(name)
	if code != 1 || item.Status != proto.SetupError || item.Message != "target file exceeds size limit" || item.Changed || len(item.Options) != 0 {
		t.Fatal(code, item)
	}
	if setupTestRead(t, name) != text || !os.SameFile(before, after) || len(tmuxSetCalls(t, env)) != 0 {
		t.Fatal("modified file over generated size limit")
	}
}

func TestSetupTmuxCRLFReplacementPreservesOutsideBytes(t *testing.T) {
	home, env := setupFakeTmux(t)
	name := path.Join(home, ".tmux.conf")
	prefix, suffix := "# prefix\r\n\t ", " \t\r\n# suffix\t \r\n"
	original := prefix + tmuxSetupBegin + " \t\r\nold block\r\n  " + tmuxSetupEnd + suffix
	setupTestWrite(t, name, original)
	code, item := runTmuxSetup(t, env)
	want := prefix + strings.ReplaceAll(tmuxSetupBlock(), "\n", "\r\n") + suffix
	if code != 0 || item.Status != proto.SetupOK || !item.Changed || setupTestRead(t, name) != want {
		t.Fatal(code, item, setupTestRead(t, name))
	}
	// The preserved indentation/trailing CRLF are outside the block and must
	// not make the newly replaced block look outdated on the next invocation.
	before, _ := os.Stat(name)
	code, item = runTmuxSetup(t, env)
	after, _ := os.Stat(name)
	if code != 0 || item.Status != proto.SetupOK || item.Changed || !os.SameFile(before, after) {
		t.Fatal(code, item)
	}
}
