package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSetupCodexHooksMerge(t *testing.T) {
	setupTestHome(t)
	for _, helper := range []string{"/home/u/.phroura/bin/phroura", "/home/u space/.phroura/bin/phroura", "/home/u's/.phroura/bin/phroura"} {
		t.Run(helper, func(t *testing.T) {
			old := []byte(`{"description":"user","hooks":{"Stop":[{"z":1,"hooks":[{"type":"command","command":"echo <user>& \u0061","z":{"b":1,"a":2}}],"a":2}],"FutureEvent":[{"hooks":[{"type":"prompt","prompt":"keep"}]}]}}`)
			next, err := setupCodexHooks(old, helper)
			if err != nil {
				t.Fatal(err)
			}
			root, _ := setupReadObject(next)
			if root[0].key != "description" || root[1].key != "hooks" {
				t.Fatal("root order changed")
			}
			hooks, _ := setupReadObject(root.get("hooks"))
			var keys []string
			for _, member := range hooks {
				keys = append(keys, member.key)
			}
			if !reflect.DeepEqual(keys, []string{"Stop", "FutureEvent", "SessionStart", "UserPromptSubmit", "PermissionRequest", "PostToolUse", "Interrupt", "SessionEnd", "SubagentStart", "SubagentStop", "PreToolUse"}) {
				t.Fatal(keys)
			}
			entries, group, handler, err := setupHookEntries(hooks.get("Stop"), setupCodexHookFile(helper), "")
			if err != nil || len(entries) != 2 || group != 1 || handler != 0 {
				t.Fatal(group, handler, err)
			}
			var compact bytes.Buffer
			json.Compact(&compact, entries[0])
			if compact.String() != `{"z":1,"hooks":[{"type":"command","command":"echo <user>& \u0061","z":{"b":1,"a":2}}],"a":2}` {
				t.Fatal("user entry changed")
			}
			var installed struct {
				Hooks []struct {
					Type, Command string
					Timeout       int
				}
			}
			if err := json.Unmarshal(entries[1], &installed); err != nil {
				t.Fatal(err)
			}
			if len(installed.Hooks) != 1 || installed.Hooks[0].Type != "command" || installed.Hooks[0].Command != setupCodexCommand(helper) || installed.Hooks[0].Timeout != 3 {
				t.Fatal(installed)
			}
			again, err := setupCodexHooks(next, helper)
			if err != nil || !bytes.Equal(again, next) {
				t.Fatal("merge is not byte-idempotent", err)
			}
		})
	}
	for _, tc := range []struct{ helper, command string }{
		{"/a/phroura", "/a/phroura hook codex"},
		{"/a space/phroura", "'/a space/phroura' hook codex"},
		{"/a'b/phroura", "'/a'\\''b/phroura' hook codex"},
		{"/a$()/phroura", "'/a$()/phroura' hook codex"},
	} {
		if got := setupCodexCommand(tc.helper); got != tc.command {
			t.Fatalf("command = %q, want %q", got, tc.command)
		}
	}
	old := []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"env custom/phroura hook codex --user"}]}]}}`)
	next, err := setupCodexHooks(old, "/bin/phroura")
	if err != nil {
		t.Fatal(err)
	}
	root, _ := setupReadObject(next)
	hooks, _ := setupReadObject(root.get("hooks"))
	var entries []json.RawMessage
	json.Unmarshal(hooks.get("Stop"), &entries)
	if len(entries) != 1 {
		t.Fatal("handwritten hook duplicated")
	}
}

func TestSetupCodexHooksInvalid(t *testing.T) {
	home := setupTestHome(t)
	name := path.Join(home, "hooks.json")
	for _, tc := range []struct{ input, status string }{
		{`{"private-sentinel":1}`, proto.SetupConflict},
		{`{"hooks":{"Stop":[{"hooks":[{"type":"http","command":"private-sentinel"}]}]}}`, proto.SetupConflict},
		{`{"hooks":{"FutureEvent":[{"hooks":[{"type":"http"}]}]}}`, proto.SetupConflict},
		{`{"hooks":{"Stop":[{"hooks":[{}]}]}}`, proto.SetupConflict},
		{`{"hooks":{"Stop":[{"hooks":[{"type":42}]}]}}`, proto.SetupConflict},
		{`{"description":{"x":1,"x":2}}`, proto.SetupError},
		{`{"hooks":{"Stop":[{"hooks":[{"type":"command","extra":{"x":1,"x":2}}]}]}}`, proto.SetupError},
		{"", proto.SetupError}, {`null`, proto.SetupError}, {`[]`, proto.SetupError}, {`{`, proto.SetupError}, {`{} {}`, proto.SetupError},
		{`{"hooks":{},"hooks":{}}`, proto.SetupError}, {`{"hooks":null}`, proto.SetupError},
		{`{"hooks":{"Stop":[],"Stop":[]}}`, proto.SetupError}, {`{"hooks":{"Stop":{}}}`, proto.SetupError}, {`{"hooks":{"Stop":null}}`, proto.SetupError},
		{`{"hooks":{"Stop":[null]}}`, proto.SetupError}, {`{"hooks":{"Stop":[[]]}}`, proto.SetupError},
		{`{"hooks":{"Stop":[{"hooks":[],"hooks":[]}]}}`, proto.SetupError},
		{`{"hooks":{"Stop":[{"hooks":null}]}}`, proto.SetupError}, {`{"hooks":{"Stop":[{}]}}`, proto.SetupError}, {`{"hooks":{"Stop":[{"hooks":{}}]}}`, proto.SetupError},
		{`{"hooks":{"Stop":[{"hooks":[null]}]}}`, proto.SetupError}, {`{"hooks":{"Stop":[{"hooks":[[]]}]}}`, proto.SetupError},
		{`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":42}]}]}}`, proto.SetupError},
		{`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":null}]}]}}`, proto.SetupError},
		{`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"a","command":"b"}]}]}}`, proto.SetupError},
		{`{"hooks":{"FutureEvent":null}}`, proto.SetupError},
	} {
		t.Run(tc.input, func(t *testing.T) {
			setupTestWrite(t, name, tc.input)
			target := setupTarget{Kind: proto.SetupHooks, Transform: func(old []byte) ([]byte, error) { return setupCodexHooks(old, "/bin/phroura") }}
			r := setupFile(proto.AgentCodex, name, proto.SetupApply, target)
			if r.Status != tc.status || r.Changed || r.Action != proto.SetupNone || strings.Contains(r.Message, "private-sentinel") || setupTestRead(t, name) != tc.input {
				t.Fatal(r)
			}
			_, err := setupCodexHooks([]byte(tc.input), "/bin/phroura")
			var conflict setupConflict
			if err == nil || errors.As(err, &conflict) != (tc.status == proto.SetupConflict) {
				t.Fatal(err)
			}
		})
	}
}

func codexTestApproved(dir string, group, handler int) string {
	var config strings.Builder
	for _, event := range []string{"session_start", "user_prompt_submit", "permission_request", "post_tool_use", "stop", "interrupt", "session_end", "subagent_start", "subagent_stop", "pre_tool_use"} {
		fmt.Fprintf(&config, "[hooks.state.\"%s/hooks.json:%s:%d:%d\"]\ntrusted_hash = \"some-hash\"\n", dir, event, group, handler)
	}
	return config.String()
}

func TestSetupCodexApproval(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "codex")
	setupTestMkdir(t, dir)
	helper := path.Join(home, ".phroura/bin/phroura")
	next, err := setupCodexHooks([]byte(`{}`), helper)
	if err != nil {
		t.Fatal(err)
	}
	approved := codexTestApproved(dir, 0, 0)
	key := dir + "/hooks.json:stop:0:0"
	for _, tc := range []struct{ name, config, status, message string }{
		{"approved", approved, "", ""},
		{"spaced and quoted headers", strings.ReplaceAll(approved, `[hooks.state."`, `[ hooks . "state" . "`), "", ""},
		{"literal hash", strings.ReplaceAll(approved, `"some-hash"`, `'some-hash'`), "", ""},
		{"inline hooks of config.toml", "[[hooks.Stop]]\nhooks = [{ type = \"command\", command = \"x\" }]\n" + approved, "", ""},
		{"quoted enabled", approved + "\"enabled\" = false\n", proto.SetupUntrusted, "turned off in Codex /hooks"},
		{"literal enabled", approved + "'enabled' = false\n", proto.SetupUntrusted, "turned off in Codex /hooks"},
		{"dotted enabled", approved + "[hooks]\nstate.\"" + key + "\".enabled = false\n", proto.SetupUntrusted, "turned off in Codex /hooks"},
		{"enabled not a boolean", approved + "enabled = \"false\"\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"hash not a string", strings.Replace(approved, `"some-hash"`, `["some-hash"]`, 1), proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"inline trust table", "[hooks.state]\n\"" + key + "\" = { trusted_hash = \"h\", enabled = false }\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"inline state", "hooks = { state = {} }\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"unreadable line", approved + "= false\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"quoted feature", approved + "[features]\n\"hooks\" = false\n", proto.SetupConflict, "hooks are turned off in Codex config.toml"},
		{"quoted features table", approved + "[\"features\"]\n'codex_hooks' = false\n", proto.SetupConflict, "hooks are turned off in Codex config.toml"},
		{"inline features", "features = { hooks = false }\n" + approved, proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"feature not a boolean", "[features]\nhooks = 0\n" + approved, proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"features array", "[[features]]\n" + approved, proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"feature on", "[features]\nhooks = true\n" + approved, "", ""},
		{"feature as a table", approved + "[features.hooks]\nvalue = false\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"feature under", "features.hooks.value = false\n" + approved, proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"features as an array", "features = [\n1,\n]\n" + approved, proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"enabled as a table", approved + "[hooks.state.\"" + key + "\".enabled]\nvalue = false\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"hash as a table", approved + "[hooks.state.\"" + key + "\".trusted_hash]\nvalue = 'h'\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"trust as an array", "[[hooks.state.\"" + key + "\"]]\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"escaped key", approved + "[hooks.state]\n\"" + strings.Replace(key, ".json", "\\x2Ejson", 1) + "\".enabled = false\n", proto.SetupUntrusted, "turned off in Codex /hooks"},
		{"escape TOML lacks", approved + "[hooks.state]\n\"" + strings.Replace(key, ".json", "\\a.json", 1) + "\".enabled = false\n", proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"missing one", strings.Replace(approved, "session_start:0:0", "other:0:0", 1), proto.SetupUntrusted, "approve in Codex /hooks"},
		{"empty hash", strings.Replace(approved, `"some-hash"`, `""`, 1), proto.SetupUntrusted, "approve in Codex /hooks"},
		{"disabled wins over missing", strings.Replace(approved, "session_start:0:0", "other:0:0", 1) + "enabled = false # keep\n", proto.SetupUntrusted, "turned off in Codex /hooks"},
		{"empty", "", proto.SetupUntrusted, "approve in Codex /hooks"},
		{"feature hooks", approved + "[ features ] # comment\n hooks = false # comment\n", proto.SetupConflict, "hooks are turned off in Codex config.toml"},
		{"feature codex_hooks", "[features]\ncodex_hooks = false\n", proto.SetupConflict, "hooks are turned off in Codex config.toml"},
		{"dotted hooks", " features . hooks = false # comment\n" + approved, proto.SetupConflict, "hooks are turned off in Codex config.toml"},
		{"dotted codex_hooks", "features.codex_hooks=false\n", proto.SetupConflict, "hooks are turned off in Codex config.toml"},
		{"multiline literal", "prompt = '''\n[features]\nhooks = false\n'''\n" + approved, "", ""},
		{"multiline basic", "prompt = \"\"\"\n[features]\nhooks = false\n\"\"\"\n" + approved, "", ""},
		{"array", "items = [\n'''\n[features]\nhooks = false\n''',\n]\n" + approved, "", ""},
		{"other table", approved + "[other]\nfeatures.hooks=false\nhooks=false\n", "", ""},
		{"oversized", strings.Repeat(" ", (1<<20)+1), proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"invalid TOML", "prompt = '''\n" + approved, proto.SetupUntrusted, "cannot confirm approval in Codex config.toml"},
		{"fake trust tables", "prompt = '''\n" + approved + "'''\n", proto.SetupUntrusted, "approve in Codex /hooks"},
		{"fake hash", strings.Replace(approved, "trusted_hash = \"some-hash\"", "prompt = '''\ntrusted_hash = \"some-hash\"\n'''", 1), proto.SetupUntrusted, "approve in Codex /hooks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupTestWrite(t, path.Join(dir, "config.toml"), tc.config)
			status, message := setupCodexApproval(dir, helper, next, next)
			if status != tc.status || message != tc.message {
				t.Fatalf("got %s %q, want %s %q", status, message, tc.status, tc.message)
			}
		})
	}
	// Trust kept at the place of a handler this write adds is a former
	// handler's: Codex finds the hash changed.
	setupTestWrite(t, path.Join(dir, "config.toml"), approved)
	for _, old := range []string{`{}`, `{"hooks":{}}`, strings.Replace(string(next), "phroura hook codex", "former", 1)} {
		if status, message := setupCodexApproval(dir, helper, []byte(old), next); status != proto.SetupUntrusted || message != "approve in Codex /hooks" {
			t.Fatal(old, status, message)
		}
	}
	if err := os.Remove(path.Join(dir, "config.toml")); err != nil {
		t.Fatal(err)
	}
	if status, message := setupCodexApproval(dir, helper, next, next); status != proto.SetupUntrusted || message != "approve in Codex /hooks" {
		t.Fatal(status, message)
	}
	setupTestMkdir(t, path.Join(dir, "config.toml"))
	if status, message := setupCodexApproval(dir, helper, next, next); status != proto.SetupError || message != proto.SetupMessageNotRegular {
		t.Fatal(status, message)
	}
}

// TestSetupTOMLBasicString decodes by TOML's escapes (TOML 1.1), not Go's.
func TestSetupTOMLBasicString(t *testing.T) {
	for _, tc := range []struct{ quoted, want string }{
		{`"a"`, "a"}, {`""`, ""}, {`"\xE9"`, "é"}, {`"\xe9"`, "é"}, {`"é"`, "é"}, {`"\U0001F600"`, "😀"},
		{`"\e"`, "\x1b"}, {`"\b\t\n\f\r\"\\"`, "\b\t\n\f\r\"\\"}, {"\"tab\there\"", "tab\there"},
	} {
		if got, ok := setupTOMLBasicString(tc.quoted); !ok || got != tc.want {
			t.Errorf("%s: %q %v, want %q", tc.quoted, got, ok, tc.want)
		}
	}
	for _, quoted := range []string{`"\a"`, `"\v"`, `"\'"`, `"\101"`, `"\x4"`, `"\x4g"`, `"\uD800"`, `"\U00110000"`, `"\"`, "\"\x01\"", "\"\x7f\""} {
		if got, ok := setupTOMLBasicString(quoted); ok {
			t.Errorf("%s decoded to %q", quoted, got)
		}
	}
}

// TestSetupCodexApprovalEscapedPath: a key with \xHH is the same key as
// the character it stands for, as Codex reads it.
func TestSetupCodexApprovalEscapedPath(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "é")
	setupTestMkdir(t, dir)
	helper := path.Join(home, ".phroura/bin/phroura")
	next, err := setupCodexHooks([]byte(`{}`), helper)
	if err != nil {
		t.Fatal(err)
	}
	approved := codexTestApproved(dir, 0, 0)
	setupTestWrite(t, path.Join(dir, "config.toml"), approved)
	if status, message := setupCodexApproval(dir, helper, next, next); status != "" || message != "" {
		t.Fatal(status, message)
	}
	escaped := strings.Replace(dir, "é", `\xE9`, 1) + "/hooks.json:stop:0:0"
	setupTestWrite(t, path.Join(dir, "config.toml"), approved+"[hooks.state]\n\""+escaped+"\".enabled = false\n")
	if status, message := setupCodexApproval(dir, helper, next, next); status != proto.SetupUntrusted || message != "turned off in Codex /hooks" {
		t.Fatal(status, message)
	}
}

func TestSetupCodexApprovalPathsAndIndices(t *testing.T) {
	home := setupTestHome(t)
	helper := path.Join(home, ".phroura/bin/phroura")
	for _, name := range []string{"real", "single'quote", "double\"quote", "back\\slash", "control\x01"} {
		dir := path.Join(home, name)
		setupTestMkdir(t, dir)
		// Earlier user groups and handlers must retain both indices.
		var hooks strings.Builder
		hooks.WriteString(`{"hooks":{`)
		for i, event := range codexHookEvents {
			if i > 0 {
				hooks.WriteByte(',')
			}
			// The group with ours has the event's matcher, or it would not be ours.
			matcher := ""
			if event.Matcher != "" {
				matcher = fmt.Sprintf(`"matcher":%q,`, event.Matcher)
			}
			fmt.Fprintf(&hooks, `%q:[{"hooks":[{"type":"command","command":"user"}]},{%s"hooks":[{"type":"prompt"},{"type":"command","command":"custom/phroura hook codex"},{"type":"command","command":"second/phroura hook codex"}]}]`, event.Name, matcher)
		}
		hooks.WriteString(`}}`)
		next, err := setupCodexHooks([]byte(hooks.String()), helper)
		if err != nil || string(next) != hooks.String() {
			t.Fatal("existing handlers changed", err)
		}
		setupTestWrite(t, path.Join(dir, "config.toml"), codexTestApproved(dir, 1, 1))
		status, message := setupCodexApproval(dir, helper, next, next)
		if name != "real" {
			if status != proto.SetupUntrusted || message != "cannot confirm approval in Codex config.toml" {
				t.Fatal(status, message)
			}
			setupTestWrite(t, path.Join(dir, "config.toml"), "[features]\nhooks=false\n")
			if status, _ := setupCodexApproval(dir, helper, next, next); status != proto.SetupConflict {
				t.Fatal("features must precede unsafe keys", status)
			}
			continue
		}
		if status != "" || message != "" {
			t.Fatal(status, message)
		}
		alias := path.Join(home, "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Fatal(err)
		}
		if status, message := setupCodexApproval(alias, helper, next, next); status != "" || message != "" {
			t.Fatal("symlink did not use real path", status, message)
		}
	}
}

func TestSetupCodexHooksLifecycle(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".codex")
	setupTestMkdir(t, dir)
	for _, mode := range []string{"--check", "--dry-run"} {
		r := setupTestOK(t, mode)
		if len(r.Targets) != 8 || r.Targets[1].Kind != proto.SetupHooks || r.Targets[1].Status != proto.SetupMissing || r.Targets[2].Kind != proto.SetupNotify || r.Targets[3].Kind != proto.SetupRules || r.Targets[4].Kind != proto.SetupDocs {
			t.Fatal(r)
		}
	}
	r := setupTestOK(t)
	if r.Targets[1].Status != proto.SetupUntrusted || !r.Targets[1].Changed || r.Targets[1].Action != proto.SetupCreate {
		t.Fatal(r)
	}
	info, _ := os.Stat(path.Join(dir, "hooks.json"))
	r = setupTestOK(t)
	after, _ := os.Stat(path.Join(dir, "hooks.json"))
	if r.Targets[1].Status != proto.SetupUntrusted || r.Targets[1].Changed || r.Targets[1].Action != proto.SetupNone || !os.SameFile(info, after) {
		t.Fatal(r)
	}
	config := path.Join(dir, "config.toml")
	setupTestWrite(t, config, setupTestRead(t, config)+codexTestApproved(dir, 0, 0))
	r = setupTestOK(t, "--check")
	if r.Targets[1].Status != proto.SetupOK {
		t.Fatal(r)
	}
	// hooks.json written again over trust that config.toml kept: approval
	// is asked for until a check finds the handlers in place.
	installed := setupTestRead(t, path.Join(dir, "hooks.json"))
	setupTestWrite(t, path.Join(dir, "hooks.json"), `{}`)
	if r = setupTestOK(t); r.Targets[1].Status != proto.SetupUntrusted || !r.Targets[1].Changed || !setupJSONEqual([]byte(setupTestRead(t, path.Join(dir, "hooks.json"))), []byte(installed)) {
		t.Fatal(r)
	}
	if r = setupTestOK(t, "--check"); r.Targets[1].Status != proto.SetupOK {
		t.Fatal(r)
	}
	setupTestWrite(t, config, setupTestRead(t, config)+"[features]\nhooks=false\n")
	for _, input := range []string{setupTestRead(t, path.Join(dir, "hooks.json")), `{}`} {
		setupTestWrite(t, path.Join(dir, "hooks.json"), input)
		for _, mode := range []string{"--check", "--dry-run", ""} {
			args := []string{}
			if mode != "" {
				args = append(args, mode)
			}
			code, r, stderr := setupTestRun(t, args...)
			if code != 1 || r.Targets[1].Status != proto.SetupConflict || r.Targets[1].Changed || r.Targets[1].Action != proto.SetupNone || !strings.Contains(stderr, "hooks are turned off in Codex config.toml") || setupTestRead(t, path.Join(dir, "hooks.json")) != input {
				t.Fatal(code, r, stderr)
			}
		}
	}
	r = setupTestOK(t, "--no-hooks")
	if len(r.Targets) != 5 || r.Targets[1].Kind != proto.SetupDocs {
		t.Fatal("no-hooks did not exclude notify", r)
	}
}

func TestSetupFileApproval(t *testing.T) {
	home := setupTestHome(t)
	for _, initial := range []string{"missing", "old", "next"} {
		for _, mode := range []string{proto.SetupCheck, proto.SetupDryRun, proto.SetupApply} {
			for _, approval := range []string{"", proto.SetupUntrusted, proto.SetupConflict} {
				t.Run(initial+"/"+mode+"/"+approval, func(t *testing.T) {
					name := path.Join(home, "target")
					if initial == "missing" {
						if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
							t.Fatal(err)
						}
					} else {
						setupTestWrite(t, name, initial)
					}
					calls := 0
					target := setupTarget{Kind: proto.SetupHooks,
						Transform: func([]byte) ([]byte, error) { return []byte("next"), nil },
						Approval: func(old, next []byte) (string, string) {
							calls++
							if string(next) != "next" {
								t.Fatal("approval did not receive transformed content")
							}
							want := initial
							if initial == "missing" {
								want = "" // target.Missing
							}
							if string(old) != want {
								t.Fatal("approval did not receive the content transformed")
							}
							return approval, proto.SetupMessageCodexApprove
						},
					}
					r := setupFile(proto.AgentCodex, name, mode, target)
					wantStatus, wantAction, changed := proto.SetupOK, proto.SetupNone, false
					if approval == proto.SetupConflict {
						wantStatus = approval
					} else if initial == "next" {
						if approval != "" {
							wantStatus = approval
						}
					} else {
						wantStatus, wantAction = proto.SetupOutdated, proto.SetupUpdate
						if initial == "missing" {
							wantStatus, wantAction = proto.SetupMissing, proto.SetupCreate
						}
						if mode == proto.SetupApply {
							wantStatus, changed = proto.SetupOK, true
							if approval != "" {
								wantStatus = approval
							}
						}
					}
					if calls != 1 || r.Status != wantStatus || r.Action != wantAction || r.Changed != changed {
						t.Fatal(calls, r)
					}
					if (wantStatus == proto.SetupConflict || wantStatus == proto.SetupUntrusted) && r.Message != proto.SetupMessageCodexApprove {
						t.Fatal(r)
					}
					data, err := os.ReadFile(name)
					if initial == "missing" && !changed {
						if !os.IsNotExist(err) {
							t.Fatal("created file without approval")
						}
					} else {
						want := initial
						if changed {
							want = "next"
						}
						if err != nil || string(data) != want {
							t.Fatal("unexpected content", err)
						}
					}
				})
			}
		}
	}
	name := path.Join(home, "failure")
	r := setupFile(proto.AgentCodex, name, proto.SetupApply, setupTarget{
		Transform: func([]byte) ([]byte, error) { return nil, errors.New("fixed transform failure") },
		Approval:  func(_, _ []byte) (string, string) { t.Fatal("approval ran after transform failure"); return "", "" },
	})
	if r.Status != proto.SetupError {
		t.Fatal(r)
	}
}

func TestSetupCodexAddsSubagentEventsWithoutMovingApprovedHandlers(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "codex")
	setupTestMkdir(t, dir)
	helper := path.Join(home, ".phroura/bin/phroura")
	full, err := setupCodexHooks([]byte(`{}`), helper)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := setupReadObject(full)
	hooks, _ := setupReadObject(root.get("hooks"))
	// This fixture is the previously shipped seven-handler configuration.
	oldHooks := append(setupObject(nil), hooks[:7]...)
	old := []byte(`{"hooks":` + string(oldHooks.raw()) + `}`)
	next, err := setupCodexHooks(old, helper)
	if err != nil {
		t.Fatal(err)
	}
	nextRoot, _ := setupReadObject(next)
	nextHooks, _ := setupReadObject(nextRoot.get("hooks"))
	if len(nextHooks) != 10 || nextHooks[7].key != "SubagentStart" || nextHooks[8].key != "SubagentStop" || nextHooks[9].key != "PreToolUse" {
		t.Fatal(string(next))
	}
	for i := range 7 {
		if hooks[i].key != nextHooks[i].key || !bytes.Equal(hooks[i].value, nextHooks[i].value) {
			t.Fatal("released handler changed", i)
		}
	}
	approved := codexTestApproved(dir, 0, 0)
	if i := strings.Index(approved, "[hooks.state.\""+dir+"/hooks.json:subagent_start:"); i >= 0 {
		approved = approved[:i]
	} else {
		t.Fatal("missing fixture trust")
	}
	setupTestWrite(t, path.Join(dir, "config.toml"), approved)
	if status, _ := setupCodexApproval(dir, helper, next, next); status != proto.SetupUntrusted {
		t.Fatal("new handlers silently trusted", status)
	}
}

// The tenth event's group has a matcher, the first of them (ADR-0017): what setup writes
// and takes back knows it, and the nine approved before do not move.
func TestSetupCodexPreToolUseMatcher(t *testing.T) {
	home := setupTestHome(t)
	helper := path.Join(home, ".phroura/bin/phroura")
	file := setupCodexHookFile(helper)
	full, err := setupCodexHooks([]byte(`{}`), helper)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(full, &decoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded.Hooks["PreToolUse"]; len(got) != 1 || got[0].Matcher != "^request_user_input$" || len(got[0].Hooks) != 1 {
		t.Fatalf("PreToolUse %+v", got)
	}
	for name, groups := range decoded.Hooks {
		if name != "PreToolUse" && groups[0].Matcher != "" {
			t.Errorf("%s has a matcher", name)
		}
	}

	t.Run("nine approved before stay as they are", func(t *testing.T) {
		root, _ := setupReadObject(full)
		hooks, _ := setupReadObject(root.get("hooks"))
		nine := append(setupObject(nil), hooks[:9]...)
		old := []byte(`{"hooks":` + string(nine.raw()) + `}`)
		next, err := setupCodexHooks(old, helper)
		if err != nil {
			t.Fatal(err)
		}
		nextRoot, _ := setupReadObject(next)
		after, _ := setupReadObject(nextRoot.get("hooks"))
		if len(after) != 10 {
			t.Fatal(string(next))
		}
		for i := range 9 {
			if hooks[i].key != after[i].key || !bytes.Equal(hooks[i].value, after[i].value) {
				t.Fatalf("%s moved", hooks[i].key)
			}
		}
	})
	t.Run("again changes nothing", func(t *testing.T) {
		next, err := setupCodexHooks(full, helper)
		if err != nil || !bytes.Equal(next, full) {
			t.Fatalf("%v\n%s", err, next)
		}
	})
	t.Run("another matcher is not ours", func(t *testing.T) {
		command, _ := json.Marshal(setupCodexCommand(helper))
		wide := []byte(`{"hooks":{"PreToolUse":[{"matcher":".*","hooks":[{"type":"command","command":` + string(command) + `,"timeout":3}]}]}}`)
		next, err := setupCodexHooks(wide, helper)
		if err != nil {
			t.Fatal(err)
		}
		root, _ := setupReadObject(next)
		hooks, _ := setupReadObject(root.get("hooks"))
		entries, group, _, err := setupHookEntries(hooks.get("PreToolUse"), file, "^request_user_input$")
		if err != nil || len(entries) != 2 || group != 1 {
			t.Fatalf("%d entries, ours at %d, %v: %s", len(entries), group, err, next)
		}
	})
	t.Run("removing takes it with the others", func(t *testing.T) {
		next, changes, err := setupPlanHooks(full, file, true)
		if err != nil {
			t.Fatal(err)
		}
		root, _ := setupReadObject(next)
		if h := root.get("hooks"); h != nil {
			hooks, _ := setupReadObject(h)
			if len(hooks) != 0 {
				t.Fatalf("left: %s", next)
			}
		}
		found := false
		for _, c := range changes {
			found = found || strings.Contains(c.Pointer, "PreToolUse") && strings.Contains(c.Text, "request_user_input")
		}
		if !found {
			t.Errorf("the preview does not show its matcher: %+v", changes)
		}
	})
	t.Run("removing leaves another matcher's", func(t *testing.T) {
		command, _ := json.Marshal(setupCodexCommand(helper))
		mine := `{"matcher":"^Bash$","hooks":[{"type":"command","command":` + string(command) + `,"timeout":3}]}`
		both := []byte(`{"hooks":{"PreToolUse":[` + mine + `]}}`)
		next, _, err := setupPlanHooks(both, file, true)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(next), "^Bash$") {
			t.Fatalf("taken: %s", next)
		}
	})
}

// A user's group of another matcher is no group of ours, whatever it runs.
func TestSetupRemoveLeavesOtherMatchers(t *testing.T) {
	old := []byte(`{"hooks":{"PreToolUse":[{"matcher":"^Bash$","hooks":[{"type":"command","command":"/bin/phroura hook codex","timeout":3}]}]}}`)
	next, changes, err := setupPlanHooks(old, setupCodexHookFile("/bin/phroura"), true)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(next, old) || len(changes) != 0 {
		t.Errorf("user-only group reported as ours: %+v", changes)
	}
}
