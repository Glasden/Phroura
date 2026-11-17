package helper

import (
	"bytes"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSetupOpenCodePlugin(t *testing.T) {
	home := setupTestHome(t)
	xdg := path.Join(home, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	config := path.Join(xdg, "opencode")
	name := path.Join(config, openCodePluginPath)
	settings := path.Join(config, "cli.json")
	other := path.Join(config, "plugins/local/tui.js")
	const settingsText = `{"plugins":["local"],"session":{"thinking":"show"}}`
	const otherText = "export default {id: 'local'}\n"
	setupTestWrite(t, settings, settingsText)
	setupTestWrite(t, other, otherText)
	flags := []string{"--agent", proto.AgentOpenCode}

	preview := setupTestOK(t, append(flags, "--dry-run")...)
	if len(preview.Targets) != 1 || preview.Targets[0].Path != name || preview.Targets[0].Action != proto.SetupCreate {
		t.Fatalf("unexpected OpenCode setup plan: %+v", preview)
	}
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatalf("dry run created the plugin: %v", err)
	}
	setupTestOK(t, flags...)
	if got := setupTestRead(t, name); got != string(openCodeTUIPlugin) {
		t.Fatal("setup wrote a different plugin")
	}
	check := setupTestOK(t, append(flags, "--check")...)
	if len(check.Targets) != 1 || check.Targets[0].Action != proto.SetupNone {
		t.Fatalf("installed plugin should be current: %+v", check)
	}
	marker, _, _ := bytes.Cut(openCodeTUIPlugin, []byte{'\n'})
	setupTestWrite(t, name, string(marker)+"\r\n// previous release\r\n")
	update := setupTestOK(t, flags...)
	if len(update.Targets) != 1 || update.Targets[0].Action != proto.SetupUpdate {
		t.Fatalf("owned plugin did not update: %+v", update)
	}
	setupTestOK(t, append(flags, "--remove")...)
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		t.Fatalf("owned plugin was not removed: %v", err)
	}
	if setupTestRead(t, settings) != settingsText || setupTestRead(t, other) != otherText {
		t.Fatal("OpenCode setup changed the user's configuration or another plugin")
	}

	const foreign = "// private user plugin\n"
	setupTestWrite(t, name, foreign)
	code, report, stderr := setupTestRun(t, flags...)
	if code != 1 || len(report.Targets) != 1 || report.Targets[0].Status != proto.SetupConflict ||
		report.Targets[0].Message != proto.SetupMessageOpenCodeConflict {
		t.Fatalf("unowned plugin did not conflict: code %d, %+v", code, report)
	}
	remove := setupTestOK(t, append(flags, "--remove")...)
	if len(remove.Targets) != 1 || remove.Targets[0].Changed || remove.Targets[0].Action != proto.SetupNone ||
		setupTestRead(t, name) != foreign || strings.Contains(stderr, strings.TrimSpace(foreign)) {
		t.Fatal("setup changed or reported the contents of the unowned plugin")
	}
}
