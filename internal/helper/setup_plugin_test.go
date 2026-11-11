package helper

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/deploy"
	"phroura/internal/proto"
)

func pluginSettings(home string, enabled string) string {
	return `{"extraKnownMarketplaces":{"phroura":` + string(setupJSONEncode(proto.ClaudePluginMarketplace(home))) + `},"enabledPlugins":{"phroura@phroura":` + enabled + `}}`
}

func TestSetupPluginStatesAndRemoval(t *testing.T) {
	for _, tc := range []struct {
		name, old, status, message string
		add, remove                int
	}{
		{"missing file", "", proto.SetupMissing, "", 1, 0},
		{"empty", "{}", proto.SetupMissing, "", 2, 0},
		{"both absent", `{"keep":9007199254740993}`, proto.SetupMissing, "", 2, 0},
		{"objects empty", `{"extraKnownMarketplaces":{},"enabledPlugins":{}}`, proto.SetupMissing, "", 2, 0},
		{"only marketplace", `{"extraKnownMarketplaces":{"phroura":M}}`, proto.SetupMissing, "", 1, 1},
		{"only enabled", `{"enabledPlugins":{"phroura@phroura":true}}`, proto.SetupMissing, "", 1, 1},
		{"installed", `{"extraKnownMarketplaces":{"phroura":M},"enabledPlugins":{"phroura@phroura":true}}`, proto.SetupOK, "", 0, 2},
		{"off", `{"extraKnownMarketplaces":{"phroura":M},"enabledPlugins":{"phroura@phroura":false}}`, proto.SetupConflict, proto.SetupMessagePluginOff, 0, 2},
		{"off without marketplace", `{"enabledPlugins":{"phroura@phroura":false}}`, proto.SetupConflict, proto.SetupMessagePluginOff, 0, 1},
		{"taken", `{"extraKnownMarketplaces":{"phroura":{"source":"other"}},"enabledPlugins":{"phroura@phroura":true}}`, proto.SetupConflict, proto.SetupMessagePluginTaken, 0, 0},
		{"marketplace not object", `{"extraKnownMarketplaces":false}`, proto.SetupError, "", 0, 0},
		{"enabled not object", `{"enabledPlugins":null}`, proto.SetupError, "", 0, 0},
		{"enabled wrong type", `{"enabledPlugins":{"phroura@phroura":"true"}}`, proto.SetupError, "", 0, 0},
		{"duplicate root", `{"enabledPlugins":{},"enabledPlugins":{}}`, proto.SetupError, "", 0, 0},
		{"duplicate member", `{"enabledPlugins":{"phroura@phroura":true,"phroura@phroura":true}}`, proto.SetupError, "", 0, 0},
		{"duplicate source", `{"extraKnownMarketplaces":{"phroura":{"source":{},"source":{}}}}`, proto.SetupError, "", 0, 0},
		{"invalid JSON", `{"enabledPlugins":/*comment*/{}}`, proto.SetupError, "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupTestHome(t)
			dir := path.Join(home, "claude")
			setupTestMkdir(t, dir)
			name := path.Join(dir, "settings.json")
			old := strings.ReplaceAll(tc.old, ":M", ":"+string(setupJSONEncode(proto.ClaudePluginMarketplace(home))))
			if old != "" {
				setupTestWrite(t, name, old)
			}
			args := []string{"--agent", "claude", "--agent-dir", "claude=" + dir, "--plugin", "--no-hooks", "--no-docs"}
			code, r, _ := setupTestRun(t, append(args, "--check")...)
			got := r.Targets[0]
			if got.Status != tc.status || len(got.Add) != tc.add || len(got.Remove) != tc.remove || code != setupStatuslineTestCode(tc.status) || tc.message != "" && got.Message != tc.message {
				t.Fatalf("check=%+v code=%d", got, code)
			}
			_, full, _ := setupTestRun(t, "--agent", "claude", "--agent-dir", "claude="+dir, "--plugin", "--statusline", "--check")
			opts := deploy.SetupOptions{Check: true, Plugin: true, Statusline: true, Home: home, Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {dir}}}
			if !deploy.ValidSetupReport(full, opts) {
				t.Fatalf("terminal rejected report %+v", full)
			}
			if _, err := os.Stat(path.Join(home, proto.ClaudePluginDir)); !os.IsNotExist(err) {
				t.Fatal("check created plugin")
			}
			applyCode, applied, _ := setupTestRun(t, append(args, "--expect", name+"="+proto.SetupDigest(got.Add))...)
			if applyCode != code {
				t.Fatal("apply status differs", applied)
			}
			if tc.status == proto.SetupError || tc.status == proto.SetupConflict {
				if setupTestRead(t, name) != old {
					t.Fatal("conflict/error changed settings")
				}
			} else {
				if !setupJSONEqual([]byte(setupTestRead(t, name)), []byte(pluginSettings(home, "true"))) && tc.name != "both absent" {
					t.Fatal("wrong settings")
				}
				check := setupTestOK(t, append(args, "--check")...).Targets[0]
				if check.Status != proto.SetupOK || len(check.Remove) != 2 {
					t.Fatal(check)
				}
				assertPluginFiles(t, home)
			}
			// Removal handles false as well, but never takes another marketplace's E.
			_, removed, _ := setupTestRun(t, append(args, "--remove")...)
			if tc.status != proto.SetupError && tc.remove > 0 || tc.status == proto.SetupMissing && tc.add > 0 {
				if removed.Targets[0].Status != proto.SetupOK {
					t.Fatal(removed)
				}
				var result map[string]json.RawMessage
				if json.Unmarshal([]byte(setupTestRead(t, name)), &result) != nil {
					t.Fatal("invalid removal")
				}
				if market := result[proto.ClaudeMarketplaces]; market != nil && strings.Contains(string(market), `"phroura"`) {
					t.Fatal("marketplace kept")
				}
				if enabled := result[proto.ClaudeEnabledPlugins]; enabled != nil && strings.Contains(string(enabled), proto.ClaudeEnabledPluginKey) {
					t.Fatal("enabled kept")
				}
			}
		})
	}
}

func assertPluginFiles(t *testing.T, home string) {
	t.Helper()
	for _, name := range []string{proto.ClaudeMarketplaceFile, proto.ClaudePluginManifestFile, proto.ClaudePluginHooksFile, proto.ClaudePluginModuleFile} {
		file := path.Join(home, proto.ClaudePluginDir, name)
		b, err := os.ReadFile(file)
		want, _ := claudePlugin.ReadFile("claude-plugin/" + name)
		if err != nil || string(b) != string(want) {
			t.Fatal("plugin file mismatch", name, err)
		}
		info, _ := os.Stat(file)
		if info.Mode().Perm() != 0600 {
			t.Fatal("wrong file mode")
		}
		for dir := path.Dir(file); dir != home; dir = path.Dir(dir) {
			info, err := os.Stat(dir)
			if err != nil || info.Mode().Perm() != 0700 {
				t.Fatal("wrong directory mode", dir, err)
			}
		}
	}
}

func TestSetupPluginBeforeSettingsAndSafeFiles(t *testing.T) {
	for _, unsafe := range []string{"none", "root link", "parent link", "file link", "directory mode", "file mode"} {
		t.Run(unsafe, func(t *testing.T) {
			home := setupTestHome(t)
			dir := path.Join(home, "claude")
			setupTestMkdir(t, dir)
			name := path.Join(dir, "settings.json")
			setupTestWrite(t, name, `{"user":"keep"}`)
			plugin := path.Join(home, proto.ClaudePluginDir)
			if unsafe != "none" {
				if err := updateClaudePlugin(home, true); err != nil {
					t.Fatal(err)
				}
				switch unsafe {
				case "root link":
					os.RemoveAll(plugin)
					if err := os.Symlink(t.TempDir(), plugin); err != nil {
						t.Fatal(err)
					}
				case "parent link":
					os.RemoveAll(path.Join(plugin, "phroura/hooks"))
					if err := os.Symlink(t.TempDir(), path.Join(plugin, "phroura/hooks")); err != nil {
						t.Fatal(err)
					}
				case "file link":
					file := path.Join(plugin, proto.ClaudePluginModuleFile)
					os.Remove(file)
					if err := os.Symlink(path.Join(dir, "settings.json"), file); err != nil {
						t.Fatal(err)
					}
				case "directory mode":
					os.Chmod(path.Join(plugin, "phroura"), 0755)
				case "file mode":
					os.Chmod(path.Join(plugin, proto.ClaudePluginModuleFile), 0644)
				}
			}
			setupBeforeRename = func(file string) {
				if file == name {
					assertPluginFiles(t, home)
				}
			}
			t.Cleanup(func() { setupBeforeRename = nil })
			args := []string{"--agent", "claude", "--agent-dir", "claude=" + dir, "--plugin", "--no-hooks", "--no-docs"}
			code, r, _ := setupTestRun(t, args...)
			if unsafe == "none" {
				if code != 0 || !r.Targets[0].Changed {
					t.Fatal(r)
				}
			} else if code != 1 || r.Targets[0].Status != proto.SetupError || setupTestRead(t, name) != `{"user":"keep"}` {
				t.Fatal("unsafe plugin changed settings", r)
			}
		})
	}
}

func TestClaudePluginUpdateExistingAndIdempotence(t *testing.T) {
	home := setupTestHome(t)
	if err := updateClaudePlugin(home, false); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path.Join(home, ".phroura")); !os.IsNotExist(err) {
		t.Fatal("maintenance created directory")
	}
	if err := updateClaudePlugin(home, true); err != nil {
		t.Fatal(err)
	}
	file := path.Join(home, proto.ClaudePluginDir, proto.ClaudePluginModuleFile)
	before, _ := os.Stat(file)
	if err := updateClaudePlugin(home, false); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(file)
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("unchanged file rewritten")
	}
	if err := os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := updateClaudePlugin(home, false); err != nil {
		t.Fatal(err)
	}
	assertPluginFiles(t, home)
	// Revocation preserves the plugin directory; maintenance can still update it.
}

func TestSetupPluginUsage(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "claude")
	setupTestMkdir(t, dir)
	for _, args := range [][]string{{"--plugin"}, {"--plugin", "--remove"}, {"--plugin", "--no-agents", "--path", "--check"}, {"--plugin", "--agent", "codex", "--check"}, {"--plugin", "--statusline", "--no-hooks"}, {"--plugin", "--statusline", "--no-hooks", "--remove"}} {
		code, out, _ := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup", "--agent-dir", "claude=" + dir}, args...)...)
		if code != 2 || out != "" {
			t.Fatal("usage accepted", args, code)
		}
	}
	for _, mode := range []string{"--check", "--dry-run"} {
		code, r, _ := setupTestRun(t, "--agent", "claude", "--agent-dir", "claude="+dir, "--plugin", "--statusline", mode)
		if code != 0 || len(r.Targets) != 4 {
			t.Fatal(r)
		}
	}
}

func TestContextMaintenanceCleanup(t *testing.T) {
	home := setupTestHome(t)
	cache := path.Join(home, ".phroura/run/context")
	setupTestMkdir(t, cache)
	old := time.Now().Add(-8 * 24 * time.Hour)
	for _, name := range []string{"old", "new"} {
		setupTestWrite(t, path.Join(cache, name), "value")
	}
	os.Chtimes(path.Join(cache, "old"), old, old)
	target := path.Join(home, "target")
	setupTestWrite(t, target, "keep")
	os.Chtimes(target, old, old)
	if err := os.Symlink(target, path.Join(cache, "link")); err != nil {
		t.Fatal(err)
	}
	setupTestMkdir(t, path.Join(cache, "directory"))
	os.Chtimes(path.Join(cache, "directory"), old, old)
	base, err := os.OpenRoot(path.Join(home, ".phroura"))
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	s := serveState{cli: &cli{env: Env{}}}
	s.cleanupReportCache(context.Background(), base, "context")
	if _, err := os.Stat(path.Join(cache, "old")); !os.IsNotExist(err) {
		t.Fatal("old entry retained")
	}
	for _, name := range []string{path.Join(cache, "new"), path.Join(cache, "link"), path.Join(cache, "directory"), target, cache} {
		if _, err := os.Lstat(name); err != nil {
			t.Fatal("cleanup removed retained entry", name)
		}
	}
}

func TestSetupPluginExpectBeforeAssets(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "claude")
	setupTestMkdir(t, dir)
	name := path.Join(dir, "settings.json")
	setupTestWrite(t, name, `{}`)
	args := []string{"--agent", "claude", "--agent-dir", "claude=" + dir, "--plugin", "--no-hooks", "--no-docs"}
	check := setupTestOK(t, append(args, "--check")...).Targets[0]
	setupTestWrite(t, name, `{"enabledPlugins":{"phroura@phroura":true}}`)
	code, report, _ := setupTestRun(t, append(args, "--expect", name+"="+proto.SetupDigest(check.Add))...)
	if code != 1 || report.Targets[0].Status != proto.SetupConflict || report.Targets[0].Message != proto.SetupMessageChangedSinceCheck {
		t.Fatal(report)
	}
	if _, err := os.Stat(path.Join(home, proto.ClaudePluginDir)); !os.IsNotExist(err) {
		t.Fatal("stale plan created assets")
	}
}

func TestClaudePluginRejectsForeignOwner(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("requires chown privilege")
	}
	for _, relative := range []string{"phroura", proto.ClaudePluginModuleFile} {
		t.Run(relative, func(t *testing.T) {
			home := setupTestHome(t)
			if err := updateClaudePlugin(home, true); err != nil {
				t.Fatal(err)
			}
			name := path.Join(home, proto.ClaudePluginDir, relative)
			if err := os.Chown(name, 1, -1); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chown(name, 0, -1) })
			if err := updateClaudePlugin(home, true); err == nil {
				t.Fatal("foreign owner accepted")
			}
		})
	}
}

func TestSetupPluginPreservesOtherSettings(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "agent with space")
	name := path.Join(dir, "settings.json")
	old := "{\r\n\t\"extraKnownMarketplaces\": {\"other\": {\"source\": \"unchanged\"}},\r\n\t\"enabledPlugins\": {\"other@other\": false},\r\n\t\"custom\": 9007199254740993\r\n}\r\n"
	setupTestWrite(t, name, old)
	args := []string{"--agent", "claude", "--agent-dir", "claude=" + dir, "--plugin", "--no-hooks", "--no-docs"}
	setupTestOK(t, args...)
	ready := setupTestOK(t, append(args, "--check")...).Targets[0]
	setupTestOK(t, append(args, "--remove", "--expect", name+"="+proto.SetupDigest(ready.Remove))...)
	if setupTestRead(t, name) != old {
		t.Fatal("plugin round trip changed unrelated bytes")
	}
	assertPluginFiles(t, home)
}
