package helper

import (
	"encoding/json"
	"path"
	"strings"
	"testing"

	"phroura/internal/deploy"
	"phroura/internal/proto"
)

func TestAgyStatuslineSetupRoundTrip(t *testing.T) {
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	for _, old := range []string{
		`{"user":"<>&"}`,
		"{\r\n\t\"user\":true\r\n}\r\n",
		`{"statusLine":{"enabled":true,"type":"","command":"","other":"SENTINEL"}}`,
		`{"statusLine":{"type":"command","enabled":true,"command":"echo \u0061 <>& # SENTINEL"}}`,
	} {
		home := setupTestHome(t)
		dir := path.Join(home, "gemini")
		setupTestMkdir(t, path.Join(dir, "config"))
		name := path.Join(dir, "antigravity-cli/settings.json")
		setupTestWrite(t, name, old)
		args := []string{"--agent", proto.AgentAgy, "--agent-dir", proto.AgentAgy + "=" + dir, "--statusline", "--no-hooks", "--no-docs"}
		check := setupTestOK(t, append(args, "--check")...)
		if len(check.Targets) != 1 || check.Targets[0].Status != proto.SetupMissing || len(check.Targets[0].Add) == 0 {
			t.Fatal("missing target", check)
		}
		applied := setupTestOK(t, args...)
		opts := deploy.SetupOptions{Statusline: true, Agents: []string{proto.AgentAgy}, Dirs: map[string][]string{proto.AgentAgy: {dir}}}
		if !deploy.ValidSetupReport(applied, opts) {
			t.Fatal("apply report rejected", applied)
		}
		enabled := setupTestRead(t, name)
		installed := setupTestOK(t, append(args, "--check")...).Targets[0]
		if installed.Status != proto.SetupOK || len(installed.Add) != 0 {
			t.Fatal("not installed", installed)
		}
		if strings.Contains(old, `"type":""`) {
			if len(applied.Targets[0].Add) != 2 || len(installed.Remove) != 2 {
				t.Fatal("empty pair not wrapped and unwrapped")
			}
		}
		if !strings.Contains(enabled, "statusline agy") {
			t.Fatal("wrong agent command")
		}
		removed := setupTestOK(t, append(args, "--remove")...)
		opts.Remove = true
		if !deploy.ValidSetupReport(removed, opts) {
			t.Fatal("remove report rejected", removed)
		}
		if got := setupTestRead(t, name); got != old {
			t.Fatalf("byte round trip failed: got %q want %q", got, old)
		}
		for _, report := range []proto.SetupReport{check, applied, removed} {
			b, _ := json.Marshal(report)
			if strings.Contains(string(b), "SENTINEL") {
				t.Fatal("user command reported")
			}
		}
		// A competing tool's replacement is missing, even when it contains the CLI name.
		setupTestWrite(t, name, setupStatuslineTestSettings("echo phroura statusline changed"))
		rewritten := setupTestOK(t, append(args, "--check")...).Targets[0]
		if rewritten.Status != proto.SetupMissing || len(rewritten.Add) != 1 {
			t.Fatal("replacement incorrectly recognized", rewritten)
		}
		if setupTestRead(t, name) != setupStatuslineTestSettings("echo phroura statusline changed") {
			t.Fatal("check rewrote competing command")
		}
	}
	// No-key insertion is exactly the two owned keys, including in a new file.
	for _, old := range []string{"", `{"statusLine":{"type":"","command":""}}`} {
		home := setupTestHome(t)
		dir := path.Join(home, "gemini")
		setupTestMkdir(t, path.Join(dir, "config"))
		name := path.Join(dir, "antigravity-cli/settings.json")
		if old != "" {
			setupTestWrite(t, name, old)
		}
		args := []string{"--agent", proto.AgentAgy, "--agent-dir", proto.AgentAgy + "=" + dir, "--statusline", "--no-hooks", "--no-docs"}
		applied := setupTestOK(t, args...)
		var obj map[string]map[string]any
		if json.Unmarshal([]byte(setupTestRead(t, name)), &obj) != nil || len(obj["statusLine"]) != 2 || obj["statusLine"]["command"] != spec.Statusline.Command {
			t.Fatal("standalone shape")
		}
		opts := deploy.SetupOptions{Statusline: true, Agents: []string{proto.AgentAgy}, Dirs: map[string][]string{proto.AgentAgy: {dir}}}
		if !deploy.ValidSetupReport(applied, opts) {
			t.Fatal("new-file report rejected", applied)
		}
		setupTestOK(t, append(args, "--remove")...)
		var after map[string]any
		if json.Unmarshal([]byte(setupTestRead(t, name)), &after) != nil || len(after) != 0 {
			t.Fatal("standalone not deleted")
		}
	}
}

func TestAgyStatuslineSetupConflicts(t *testing.T) {
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	for _, old := range []string{
		`{"statusLine":{"enabled":false,"type":"","command":""}}`,
		`{"statusLine":{"enabled":false,"type":"command","command":"` + spec.Statusline.Command + `"}}`,
		`{"statusLine":{"type":"prompt","command":"cat"}}`,
		`{"statusLine":{"type":"command","command":""}}`,
		`{"statusLine":null}`,
	} {
		_, _, err := setupAgentStatuslinePlan([]byte(old), false, spec.Statusline)
		if err == nil || err.Error() != proto.SetupMessageStatuslineConflict {
			t.Fatal("conflict not rejected", err)
		}
		next, _, err := setupAgentStatuslinePlan([]byte(old), true, spec.Statusline)
		if err != nil || string(next) != old {
			t.Fatal("conflict changed on removal")
		}
	}
	for _, old := range []string{`{"statusLine":{},"statusLine":{}}`, `{"statusLine":{"type":"","command":"","command":""}}`, `{"statusLine":{"enabled":true,"enabled":false,"type":"","command":""}}`} {
		if _, _, err := setupAgentStatuslinePlan([]byte(old), false, spec.Statusline); err == nil {
			t.Fatal("duplicate key accepted")
		}
	}
	modified := setupStatuslineTestSettings(spec.Statusline.Prefix + "cat" + spec.Statusline.Suffix + " changed")
	next, changes, err := setupAgentStatuslinePlan([]byte(modified), true, spec.Statusline)
	if err != nil || string(next) != modified || len(changes) != 1 || changes[0].Op != proto.SetupOpKeep || changes[0].Reason != proto.SetupKeepModified {
		t.Fatal("modified wrapper not preserved", changes, err)
	}
	// Nothing of Phroura's is here, so undo has nothing to report (§7.6).
	for _, own := range []string{`{"statusLine":{"type":"","command":"","enabled":true}}`, `{"statusLine":{"type":"command","command":"echo hi"}}`} {
		next, changes, err := setupAgentStatuslinePlan([]byte(own), true, spec.Statusline)
		if err != nil || string(next) != own || len(changes) != 0 {
			t.Fatal("the user's own status line reported on removal", own, changes, err)
		}
	}
}
