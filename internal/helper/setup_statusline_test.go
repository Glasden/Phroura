package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/deploy"
	"phroura/internal/proto"
)

func setupStatuslineTestSettings(command string) string {
	return `{"statusLine":{"type":"command","command":` + string(setupJSONEncode(command)) + `}}`
}

func TestSetupStatuslineCommandsPreserveBytes(t *testing.T) {
	for _, raw := range []string{
		`"claudeswitch statusline"`,
		`"cat # trailing comment"`,
		`"printf '%s' \"quotes\""`,
		`"echo 中文 café <>&"`,
		`"echo caf\u00e9 \/ \\ \u003c\u003e\u0026"`,
		`"cat;\ntrue && cat"`,
	} {
		t.Run(raw, func(t *testing.T) {
			home := setupTestHome(t)
			dir := path.Join(home, "claude")
			name := path.Join(dir, "settings.json")
			before := "{\r\n\t\"user\": 9007199254740993,\r\n\t\"statusLine\": {\"padding\": 2, \"type\": \"command\",\r\n\t\t\"command\": " + raw + "},\r\n\t\"tail\":\"<>&\"\r\n}\r\n"
			setupTestWrite(t, name, before)
			args := []string{"--agent", "claude", "--agent-dir", "claude=" + dir, "--statusline", "--no-hooks", "--no-docs"}
			check := setupTestOK(t, append(args, "--check")...).Targets[0]
			wantWrap := proto.SetupChange{Op: proto.SetupOpWrap, Line: 4, Pointer: "/statusLine/command", Text: proto.ClaudeStatuslinePrefix, Suffix: proto.ClaudeStatuslineSuffix}
			if check.Status != proto.SetupMissing || check.Action != proto.SetupUpdate || !reflect.DeepEqual(check.Add, []proto.SetupChange{wantWrap}) || len(check.Remove) != 0 || setupTestRead(t, name) != before {
				t.Fatal(check)
			}
			applied := setupTestOK(t, append(args, "--expect", name+"="+proto.SetupDigest(check.Add))...).Targets[0]
			prefix, suffix := setupJSONEncode(proto.ClaudeStatuslinePrefix), setupJSONEncode(proto.ClaudeStatuslineSuffix)
			want := strings.Replace(before, raw, `"`+string(prefix[1:len(prefix)-1])+raw[1:len(raw)-1]+string(suffix[1:len(suffix)-1])+`"`, 1)
			if !applied.Changed || !reflect.DeepEqual(applied.Add, check.Add) || setupTestRead(t, name) != want {
				t.Fatal("wrap changed bytes beyond the string ends", applied)
			}
			ready := setupTestOK(t, append(args, "--check")...).Targets[0]
			wantWrap.Op = proto.SetupOpUnwrap
			if ready.Status != proto.SetupOK || ready.Action != proto.SetupNone || len(ready.Add) != 0 || !reflect.DeepEqual(ready.Remove, []proto.SetupChange{wantWrap}) {
				t.Fatal(ready)
			}
			info, _ := os.Stat(name)
			if second := setupTestOK(t, args...).Targets[0]; second.Changed {
				t.Fatal(second)
			}
			after, _ := os.Stat(name)
			if !os.SameFile(info, after) {
				t.Fatal("idempotent apply rewrote file")
			}
			removed := setupTestOK(t, append(args, "--remove", "--expect", name+"="+proto.SetupDigest(ready.Remove))...).Targets[0]
			if !removed.Changed || !reflect.DeepEqual(removed.Remove, ready.Remove) || setupTestRead(t, name) != before {
				t.Fatal("remove(apply(x)) changed original bytes", removed)
			}
		})
	}
}

func TestSetupStatuslineStates(t *testing.T) {
	standalone := setupStatuslineTestSettings(proto.ClaudeStatuslineCommand)
	wrapped := setupStatuslineTestSettings(proto.ClaudeStatuslinePrefix + "cat" + proto.ClaudeStatuslineSuffix)
	for _, tc := range []struct {
		name, old, status, action, add, remove, afterRemove string
	}{
		{"missing file", "", proto.SetupMissing, proto.SetupCreate, proto.SetupOpCreate, "", "{}\n"},
		{"missing key", `{"user":"<>&"}`, proto.SetupMissing, proto.SetupUpdate, proto.SetupOpInsert, "", `{"user":"<>&"}`},
		{"empty object", `{}`, proto.SetupMissing, proto.SetupUpdate, proto.SetupOpInsert, "", `{}`},
		{"multiline", "{\r\n\t\"user\": true\r\n}\r\n", proto.SetupMissing, proto.SetupUpdate, proto.SetupOpInsert, "", "{\r\n\t\"user\": true\r\n}\r\n"},
		{"wrapped", wrapped, proto.SetupOK, proto.SetupNone, "", proto.SetupOpUnwrap, setupStatuslineTestSettings("cat")},
		{"standalone", standalone, proto.SetupOK, proto.SetupNone, "", proto.SetupOpDelete, `{}`},
		{"standalone modified", strings.Replace(standalone, `"type":`, `"padding":2,"type":`, 1), proto.SetupOK, proto.SetupNone, "", proto.SetupOpKeep, ""},
		{"user merged", setupStatuslineTestSettings("echo custom | phroura statusline"), proto.SetupOK, proto.SetupNone, "", "", ""},
		{"modified prefix", setupStatuslineTestSettings("changed " + proto.ClaudeStatuslinePrefix + "cat" + proto.ClaudeStatuslineSuffix), proto.SetupOK, proto.SetupNone, "", "", ""},
		{"modified suffix", setupStatuslineTestSettings(proto.ClaudeStatuslinePrefix + "cat" + proto.ClaudeStatuslineSuffix + " changed"), proto.SetupOK, proto.SetupNone, "", "", ""},
		{"empty wrapper", setupStatuslineTestSettings(proto.ClaudeStatuslinePrefix + proto.ClaudeStatuslineSuffix), proto.SetupOK, proto.SetupNone, "", "", ""},
		{"wrong type", `{"statusLine":{"type":"prompt","command":"cat"}}`, proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"missing type", `{"statusLine":{"command":"cat"}}`, proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"number command", `{"statusLine":{"type":"command","command":12}}`, proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"null command", `{"statusLine":{"type":"command","command":null}}`, proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"missing command", `{"statusLine":{"type":"command"}}`, proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"empty command", setupStatuslineTestSettings(""), proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"null", `{"statusLine":null}`, proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"string", `{"statusLine":"cat"}`, proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"array", `{"statusLine":[]}`, proto.SetupConflict, proto.SetupNone, "", "", ""},
		{"duplicate key", `{"statusLine":{},"statusLine":{}}`, proto.SetupError, proto.SetupNone, "", "", ""},
		{"duplicate command", `{"statusLine":{"type":"command","command":"a","command":"b"}}`, proto.SetupError, proto.SetupNone, "", "", ""},
		{"duplicate type", `{"statusLine":{"type":"command","type":"command","command":"cat"}}`, proto.SetupError, proto.SetupNone, "", "", ""},
		{"invalid JSON", `{"statusLine": /* comment */}`, proto.SetupError, proto.SetupNone, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupTestHome(t)
			dir := path.Join(home, "claude")
			name := path.Join(dir, "settings.json")
			setupTestMkdir(t, dir)
			if tc.old != "" {
				setupTestWrite(t, name, tc.old)
			}
			args := []string{"--agent", "claude", "--agent-dir", "claude=" + dir, "--statusline", "--no-hooks", "--no-docs"}
			code, report, _ := setupTestRun(t, append(args, "--check")...)
			check := report.Targets[0]
			// The terminal takes every shape the helper reports (ADR-0037).
			_, full, _ := setupTestRun(t, "--agent", "claude", "--agent-dir", "claude="+dir, "--statusline", "--check")
			if !deploy.ValidSetupReport(full, deploy.SetupOptions{Check: true, Statusline: true, Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {dir}}}) {
				t.Fatal("deploy rejected the check", full)
			}
			if check.Status != tc.status || check.Action != tc.action || code != setupStatuslineTestCode(tc.status) {
				t.Fatal(code, check)
			}
			if tc.status == proto.SetupConflict && check.Message != proto.SetupMessageStatuslineConflict {
				t.Fatal(check)
			}
			assertOp := func(changes []proto.SetupChange, op string) {
				t.Helper()
				if op == "" && len(changes) != 0 || op != "" && (len(changes) != 1 || changes[0].Op != op) {
					t.Fatal(changes, op)
				}
			}
			assertOp(check.Add, tc.add)
			assertOp(check.Remove, tc.remove)
			if tc.remove == proto.SetupOpKeep && (check.Remove[0].Reason != proto.SetupKeepModified || check.Remove[0].Text != "") {
				t.Fatal(check.Remove)
			}
			if tc.remove == proto.SetupOpDelete && (check.Remove[0].Pointer != "/statusLine" || !setupJSONEqual([]byte(check.Remove[0].Text), setupStatuslineValue())) {
				t.Fatal(check.Remove)
			}
			if tc.old != "" && setupTestRead(t, name) != tc.old {
				t.Fatal("check mutated file")
			}
			code, applied, _ := setupTestRun(t, args...)
			if code != setupStatuslineTestCode(tc.status) || !reflect.DeepEqual(applied.Targets[0].Add, check.Add) || applied.Targets[0].Changed != (tc.add != "") {
				t.Fatal(code, applied)
			}
			if tc.status == proto.SetupError {
				code, r, _ := setupTestRun(t, append(args, "--remove")...)
				if code != 1 || r.Targets[0].Changed || setupTestRead(t, name) != tc.old {
					t.Fatal(code, r)
				}
				return
			}
			enabled := setupTestRead(t, name)
			if tc.add == "" && enabled != tc.old {
				t.Fatal("no-op apply changed bytes")
			}
			if tc.name == "missing file" && enabled != "{\n  \"statusLine\": {\n    \"type\": \"command\",\n    \"command\": "+string(setupJSONEncode(proto.ClaudeStatuslineCommand))+"\n  }\n}\n" {
				t.Fatal("incorrect new file format", enabled)
			}
			if tc.add == proto.SetupOpInsert {
				command := string(setupJSONEncode(proto.ClaudeStatuslineCommand))
				var want string
				switch tc.name {
				case "missing key":
					want = `{"user":"<>&", "statusLine": {"type": "command", "command": ` + command + `}}`
				case "empty object":
					want = "{\n  \"statusLine\": {\n    \"type\": \"command\",\n    \"command\": " + command + "\n  }\n}"
				case "multiline":
					want = "{\r\n\t\"user\": true,\r\n\t\"statusLine\": {\r\n\t\t\"type\": \"command\",\r\n\t\t\"command\": " + command + "\r\n\t}\r\n}\r\n"
				}
				if enabled != want {
					t.Fatal("insertion changed surrounding bytes")
				}
			}
			removed := setupTestOK(t, append(args, "--remove")...).Targets[0]
			want := tc.afterRemove
			if want == "" {
				want = tc.old
			}
			got := setupTestRead(t, name)
			if tc.name == "empty object" {
				if !setupJSONEqual([]byte(got), []byte(want)) {
					t.Fatal("empty container did not restore value")
				}
			} else if got != want {
				t.Fatal("unexpected removed bytes", got, want, removed)
			}
		})
	}
}

func setupStatuslineTestCode(status string) int {
	if status == proto.SetupConflict || status == proto.SetupError {
		return 1
	}
	return 0
}

func TestSetupStatuslineUnwrapEquivalentEscapes(t *testing.T) {
	setupTestHome(t)
	original := setupStatuslineTestSettings(proto.ClaudeStatuslinePrefix + "echo café <>&" + proto.ClaudeStatuslineSuffix)
	for _, old := range []string{
		strings.Replace(original, "{ $HOME", `\u007b $HOME`, 1),
		strings.ReplaceAll(original, `\n`, `\u000a`),
		strings.ReplaceAll(original, "/", `\/`),
	} {
		old = "{\n  \"before\": true,\n  " + old[1:len(old)-1] + ",\n  \"after\": 9007199254740993\n}\n"
		got, changes, err := setupStatuslinePlan([]byte(old), true)
		root, _ := scanSetupJSON([]byte(old))
		command := root.get("statusLine").get("command")
		want := old[:command.start] + string(setupJSONEncode("echo café <>&")) + old[command.end:]
		if err != nil || string(got) != want || len(changes) != 1 || changes[0].Op != proto.SetupOpUnwrap {
			t.Fatal("equivalent escapes failed", err, changes)
		}
	}
}

func TestSetupStatuslineUsageSelectionAndReports(t *testing.T) {
	home := setupTestHome(t)
	for _, args := range [][]string{
		{"--statusline"}, {"--statusline", "--remove"},
		{"--statusline", "--no-agents", "--path", "--check"},
		{"--statusline", "--agent", "codex", "--check"},
		{"--statusline", "--agent", "codex", "--no-hooks"},
	} {
		code, out, _ := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup", "--json"}, args...)...)
		if code != 2 || out != "" {
			t.Fatal(args, code, out)
		}
	}
	dirs := []string{path.Join(home, "claude-a"), path.Join(home, "claude-b")}
	args := []string{"--agent", "claude", "--statusline"}
	for _, dir := range dirs {
		setupTestWrite(t, path.Join(dir, "settings.json"), setupStatuslineTestSettings("cat"))
		args = append(args, "--agent-dir", "claude="+dir)
	}
	for _, mode := range []string{"--check", "--dry-run"} {
		r := setupTestOK(t, append(args, mode)...)
		for i, target := range r.Targets {
			if target.Kind != []string{proto.SetupHooks, proto.SetupDocs, proto.SetupStatusline}[i%3] || target.Path != path.Join(dirs[i/3], []string{"settings.json", "skills/phroura/SKILL.md", "settings.json"}[i%3]) {
				t.Fatal(r)
			}
		}
		if len(r.Targets) != 6 {
			t.Fatal(r)
		}
		if mode == "--check" && !deploy.ValidSetupReport(r, deploy.SetupOptions{Check: true, Statusline: true, Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: dirs}}) {
			t.Fatal("deploy rejected check report", r)
		}
	}
	for _, mode := range []string{"apply", "--remove"} {
		writeArgs := append(append([]string{}, args...), "--no-hooks", "--no-docs")
		if mode != "apply" {
			writeArgs = append(writeArgs, mode)
		}
		r := setupTestOK(t, writeArgs...)
		if len(r.Targets) != 2 || !deploy.ValidSetupReport(r, deploy.SetupOptions{Statusline: true, Remove: mode == "--remove", Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: dirs}}) {
			t.Fatal("deploy rejected write/remove report", r)
		}
	}
	// Default reports continue to omit the optional target.
	r := setupTestOK(t, "--check", "--agent", "claude", "--agent-dir", "claude="+dirs[0])
	if len(r.Targets) != 2 {
		t.Fatal(r)
	}
}

func TestSetupStatuslineSentinelNeverEntersReports(t *testing.T) {
	const sentinel = "PRIVATE_STATUSLINE_SENTINEL_68021"
	for _, command := range []string{sentinel, proto.ClaudeStatuslinePrefix + sentinel + proto.ClaudeStatuslineSuffix, "phroura statusline " + sentinel} {
		for _, mode := range []string{"--check", "--dry-run", "apply", "--remove"} {
			home := setupTestHome(t)
			dir := path.Join(home, "claude")
			setupTestWrite(t, path.Join(dir, "settings.json"), setupStatuslineTestSettings(command))
			args := []string{"setup", "--json", "--agent", "claude", "--agent-dir", "claude=" + dir, "--statusline", "--no-hooks", "--no-docs"}
			if mode != "apply" {
				args = append(args, mode)
			}
			code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, args...)
			if code != 0 || strings.Contains(out+stderr, sentinel) {
				t.Fatal("sentinel in stdout/stderr", code)
			}
			var r proto.SetupReport
			if err := json.Unmarshal([]byte(out), &r); err != nil {
				t.Fatal(err)
			}
			for _, target := range r.Targets {
				if strings.Contains(target.Message, sentinel) {
					t.Fatal("sentinel in message")
				}
				for _, ch := range append(target.Add, target.Remove...) {
					if strings.Contains(ch.Text+ch.Suffix+ch.Pointer, sentinel) {
						t.Fatal("sentinel in change")
					}
				}
			}
		}
	}
}

func TestSetupStatuslineExpectRejectsStalePlan(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "claude")
	name := path.Join(dir, "settings.json")
	args := []string{"--agent", "claude", "--agent-dir", "claude=" + dir, "--statusline", "--no-hooks", "--no-docs"}
	for _, remove := range []bool{false, true} {
		setupTestWrite(t, name, setupStatuslineTestSettings("cat"))
		if remove {
			setupTestOK(t, args...)
		}
		check := setupTestOK(t, append(args, "--check")...).Targets[0]
		changes := check.Add
		if remove {
			changes = check.Remove
		}
		// Change the plan from wrap/unwrap to standalone insertion/deletion.
		old := []byte(`{}`)
		if remove {
			old = []byte(setupStatuslineTestSettings(proto.ClaudeStatuslineCommand))
		}
		setupTestWrite(t, name, string(old))
		writeArgs := append(append([]string{}, args...), "--expect", name+"="+proto.SetupDigest(changes))
		if remove {
			writeArgs = append(writeArgs, "--remove")
		}
		code, r, _ := setupTestRun(t, writeArgs...)
		if code != 1 || r.Targets[0].Status != proto.SetupConflict || r.Targets[0].Message != proto.SetupMessageChangedSinceCheck || !bytes.Equal([]byte(setupTestRead(t, name)), old) {
			t.Fatal(code, r)
		}
	}
}
