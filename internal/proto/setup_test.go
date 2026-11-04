package proto

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Verbatim vector from protocol §7.6, including all mandatory fields.
const setupReportVector = `{"mode":"check","targets":[{"agent":"claude","kind":"docs","path":"/home/u/.claude/skills/phroura/SKILL.md","status":"missing","action":"create","changed":false,"message":"file missing","add":[{"op":"mkdir","path":"/home/u/.claude/skills"},{"op":"mkdir","path":"/home/u/.claude/skills/phroura"},{"op":"create","text":"…SKILL.md 的全文…"}],"remove":[]},{"agent":"codex","kind":"directory","path":"/home/u/.codex","status":"skipped","action":"none","changed":false,"message":"directory missing"}]}`

func TestSetupReportVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil || !strings.Contains(string(doc), setupReportVector) {
		t.Fatal("setup vector differs from protocol §7.6", err)
	}
	var report SetupReport
	if err := json.Unmarshal([]byte(setupReportVector), &report); err != nil {
		t.Fatal(err)
	}
	if report.Mode != SetupCheck || len(report.Targets) != 2 || report.Targets[0].Action != SetupCreate || report.Targets[1].Kind != SetupDirectory || report.Targets[1].Status != SetupSkipped {
		t.Fatalf("decoded %+v", report)
	}
	out, err := setupVectorEncode(report)
	if err != nil || string(out) != setupReportVector {
		t.Fatalf("roundtrip %s (%v)", out, err)
	}
}

// TestSetupReportRequiresFields checks that a report missing a field, or
// with it null, fails to decode instead of reading as zero values: a
// target without "changed" or "message" would read as done.
func TestSetupReportRequiresFields(t *testing.T) {
	for _, field := range []string{"agent", "kind", "path", "status", "action", "changed", "message", "mode", "targets"} {
		for _, null := range []bool{false, true} {
			var wire map[string]any
			if err := json.Unmarshal([]byte(setupReportVector), &wire); err != nil {
				t.Fatal(err)
			}
			objs := []map[string]any{wire}
			if field != "mode" && field != "targets" {
				objs = nil
				for _, item := range wire["targets"].([]any) {
					objs = append(objs, item.(map[string]any))
				}
			}
			for _, o := range objs {
				if null {
					o[field] = nil
				} else {
					delete(o, field)
				}
			}
			b, _ := json.Marshal(wire)
			var report SetupReport
			if err := json.Unmarshal(b, &report); err == nil {
				t.Errorf("%s (null %v): accepted", field, null)
			}
		}
	}
	// Unknown fields are allowed.
	extra := strings.Replace(setupReportVector, `"mode":"check"`, `"mode":"check","later":1`, 1)
	var report SetupReport
	if err := json.Unmarshal([]byte(extra), &report); err != nil {
		t.Errorf("an unknown field: %v", err)
	}
}

const setupTmuxReportVector = `{"mode":"check","targets":[{"agent":"","kind":"tmux","path":"/home/u/.tmux.conf","status":"missing","action":"create","changed":false,"message":"file missing","options":["extended-keys","terminal-features","allow-passthrough","set-clipboard","focus-events","mouse"],"running":false,"add":[{"op":"create","text":"# phroura:begin\n# Managed by phroura setup; this block is replaced on update.\nset -s extended-keys on\nset -as terminal-features 'xterm*:extkeys'\nset -g allow-passthrough on\nset -g set-clipboard on\nset -g focus-events on\nset -g mouse on\n# phroura:end\n"}],"remove":[]}]}`

func TestSetupTmuxReportVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil || !strings.Contains(string(doc), setupTmuxReportVector) {
		t.Fatal("tmux vector differs from protocol", err)
	}
	var r SetupReport
	if err := json.Unmarshal([]byte(setupTmuxReportVector), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Targets) != 1 || r.Targets[0].Kind != SetupTmux || !ValidTmuxOptions(r.Targets[0].Options) || len(r.Targets[0].Options) != 6 {
		t.Fatal(r)
	}
	b, err := setupVectorEncode(r)
	if err != nil || string(b) != setupTmuxReportVector {
		t.Fatal(string(b), err)
	}
	r.Targets[0].Options = []string{}
	b, err = setupVectorEncode(r)
	if err != nil || !strings.Contains(string(b), `"options":[]`) {
		t.Fatal(string(b), err)
	}
}

func TestSetupTargetOptionsRequireTmuxArray(t *testing.T) {
	for _, kind := range []string{SetupTmux, SetupHooks, SetupNotify, SetupRules, SetupDocs, SetupDirectory} {
		for _, value := range []string{"null", "[]", `["focus-events"]`, `"focus-events"`, `{}`, "true"} {
			t.Run(kind+"/"+value, func(t *testing.T) {
				target := SetupTarget{Kind: kind, Status: SetupOK, Action: SetupNone}
				if kind == SetupTmux {
					v := false
					target.Running = &v
				}
				b, err := json.Marshal(target)
				if err != nil {
					t.Fatal(err)
				}
				wire := string(b[:len(b)-1]) + `,"options":` + value + `}`
				err = json.Unmarshal([]byte(wire), &target)
				wantValid := kind == SetupTmux && (value == "[]" || value == `["focus-events"]`)
				if (err == nil) != wantValid {
					t.Fatalf("valid=%v error=%v: %s", wantValid, err, wire)
				}
			})
		}
	}
	// Reusing a target must not retain a previous report's optional field.
	var target SetupTarget
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(setupTmuxReportVector, `{"mode":"check","targets":[`), `]}`)), &target); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(SetupTarget{Kind: SetupHooks})
	if err := json.Unmarshal(b, &target); err != nil || target.Options != nil {
		t.Fatal(target, err)
	}
}

const setupCodexReportVector = `{"mode":"check","targets":[{"agent":"codex","kind":"hooks","path":"/home/u/.codex/hooks.json","status":"untrusted","action":"none","changed":false,"message":"approve in Codex /hooks","add":[],"remove":[{"op":"delete","line":3,"lines":11,"pointer":"/hooks/SessionStart","text":"[\n  {\n    \"hooks\": [\n      {\n        \"type\": \"command\",\n        \"command\": \"/home/u/.phroura/bin/phroura hook codex\",\n        \"timeout\": 3\n      }\n    ]\n  }\n]"},{"op":"keep","line":40,"lines":9,"pointer":"/hooks/Stop/0","reason":"position"}]},{"agent":"codex","kind":"notify","path":"/home/u/.codex/config.toml","status":"ok","action":"none","changed":false,"message":"already configured","add":[],"remove":[{"op":"delete","line":1,"lines":1,"text":"notify = [\"/home/u/.phroura/bin/phroura\", \"hook\", \"codex\"]\n"}]},{"agent":"codex","kind":"docs","path":"/home/u/.codex/AGENTS.md","status":"ok","action":"none","changed":false,"message":"already configured","add":[],"remove":[{"op":"delete","line":58,"lines":30,"text":"<!-- phroura:begin -->\n…\n<!-- phroura:end -->\n"}]}]}`

func TestSetupCodexReportVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil || !strings.Contains(string(doc), setupCodexReportVector) {
		t.Fatal("Codex vector differs from protocol", err)
	}
	var r SetupReport
	if err := json.Unmarshal([]byte(setupCodexReportVector), &r); err != nil {
		t.Fatal(err)
	}
	if r.Mode != SetupCheck || len(r.Targets) != 3 || r.Targets[0].Kind != SetupHooks || r.Targets[0].Status != SetupUntrusted || r.Targets[1].Kind != SetupNotify || r.Targets[2].Kind != SetupDocs {
		t.Fatal(r)
	}
	b, err := setupVectorEncode(r)
	if err != nil || string(b) != setupCodexReportVector {
		t.Fatal(string(b), err)
	}
}

func TestSetupPreviewVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, vector := range []string{
		`{"mode":"check","targets":[{"agent":"","kind":"path","path":"/home/u/.bashrc","status":"missing","action":"update","changed":false,"message":"configuration missing","add":[{"op":"insert","line":213,"text":"# >>> phroura >>>\nexport PATH=\"$HOME/.phroura/bin:$PATH\"\n# <<< phroura <<<\n"}],"remove":[]},{"agent":"","kind":"path","path":"/home/u/.zshrc","status":"skipped","action":"none","changed":false,"message":"file missing","add":[],"remove":[]}]}`,
		`{"mode":"check","targets":[{"agent":"claude","kind":"hooks","path":"/home/u/.claude/settings.json","status":"ok","action":"none","changed":false,"message":"already configured","add":[],"remove":[{"op":"delete","line":14,"lines":10,"pointer":"/hooks/SessionStart","text":"[\n  {\n    \"hooks\": [\n      {\n        \"type\": \"command\",\n        \"command\": \"$HOME/.phroura/bin/phroura hook claude\"\n      }\n    ]\n  }\n]"},{"op":"delete","line":31,"lines":8,"pointer":"/hooks/Stop/1","text":"{\n  \"hooks\": [\n    {\n      \"type\": \"command\",\n      \"command\": \"$HOME/.phroura/bin/phroura hook claude\"\n    }\n  ]\n}"}]},{"agent":"claude","kind":"docs","path":"/home/u/.claude/skills/phroura/SKILL.md","status":"ok","action":"none","changed":false,"message":"already configured","add":[],"remove":[{"op":"remove","lines":21,"text":"…SKILL.md 的全文…"},{"op":"rmdir","path":"/home/u/.claude/skills/phroura"},{"op":"rmdir","path":"/home/u/.claude/skills"}]}]}`,
		`{"mode":"check","targets":[{"agent":"","kind":"tmux","path":"/home/u/.tmux.conf","status":"missing","action":"update","changed":false,"message":"configuration missing","options":["extended-keys","terminal-features","focus-events"],"running":true,"add":[{"op":"insert","line":69,"text":"# phroura:begin\n# Managed by phroura setup; this block is replaced on update.\nset -s extended-keys on\nset -as terminal-features 'xterm*:extkeys'\nset -g allow-passthrough on\nset -g set-clipboard on\nset -g focus-events on\nset -g mouse on\n# phroura:end\n"},{"op":"run","text":"tmux set-option -s extended-keys on"},{"op":"run","text":"tmux set-option -as terminal-features 'xterm*:extkeys'"},{"op":"run","text":"tmux set-option -g focus-events on"}],"remove":[]}]}`,
	} {
		if !strings.Contains(string(doc), vector) {
			t.Fatal("vector absent from protocol")
		}
		var report SetupReport
		if err := json.Unmarshal([]byte(vector), &report); err != nil {
			t.Fatal(err)
		}
		out, err := setupVectorEncode(report)
		if err != nil || string(out) != vector {
			t.Fatalf("roundtrip %s: %v", out, err)
		}
	}
}

func TestSetupChangeArraysRequired(t *testing.T) {
	for _, mode := range []string{SetupCheck, SetupDryRun} {
		for _, field := range []string{"add", "remove"} {
			for _, null := range []bool{false, true} {
				var wire map[string]any
				_ = json.Unmarshal([]byte(setupReportVector), &wire)
				wire["mode"] = mode
				target := wire["targets"].([]any)[0].(map[string]any)
				if null {
					target[field] = nil
				} else {
					delete(target, field)
				}
				b, _ := json.Marshal(wire)
				var r SetupReport
				if json.Unmarshal(b, &r) == nil {
					t.Fatalf("accepted %s null=%v", field, null)
				}
			}
		}
	}
}

func TestSetupDigest(t *testing.T) {
	// Independently fixed canonical bytes (all fields, HTML left literal).
	const canonical = `[{"op":"insert","line":1,"lines":2,"pointer":"/hooks/Stop","path":"/a","text":"<>&","reason":"position"}]`
	encoded, err := setupVectorEncode([]SetupChange{{Op: SetupOpInsert, Line: 1, Lines: 2, Pointer: "/hooks/Stop", Path: "/a", Text: "<>&", Reason: SetupKeepPosition}})
	if err != nil || string(encoded) != canonical {
		t.Fatal(string(encoded), err)
	}
	changes := []SetupChange{{Op: SetupOpInsert, Line: 1, Lines: 2, Pointer: "/hooks/Stop", Path: "/a", Text: "<>&", Reason: SetupKeepPosition}}
	if got := SetupDigest(changes); got != "b1a1b34da1650c90c5fc13e5127420e8524af93013c586296e7945f9bd9732b8" {
		t.Fatal(got)
	}
	if SetupDigest(nil) != SetupDigest([]SetupChange{}) || SetupDigest(nil) != "4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945" {
		t.Fatal("nil and empty digest differ")
	}
}

func setupVectorEncode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

func TestSetupRunningAndOptionalFieldValidation(t *testing.T) {
	base := SetupTarget{Kind: SetupHooks, Status: SetupOK, Action: SetupNone}
	for _, kind := range []string{SetupHooks, SetupNotify, SetupRules, SetupDocs, SetupTmux, SetupDirectory} {
		for _, raw := range []string{"null", "false", "true", "0", `"false"`, "[]"} {
			base.Kind = kind
			b, _ := json.Marshal(base)
			wire := string(b[:len(b)-1]) + `,"running":` + raw + `}`
			var decoded SetupTarget
			err := json.Unmarshal([]byte(wire), &decoded)
			valid := kind == SetupTmux && (raw == "true" || raw == "false")
			if (err == nil) != valid {
				t.Fatalf("accepted=%v: %s: %v", err == nil, wire, err)
			}
		}
	}
	for _, field := range []string{"add", "remove", "resolved"} {
		base.Kind = SetupHooks
		b, _ := json.Marshal(base)
		wire := string(b[:len(b)-1]) + `,"` + field + `":null}`
		var target SetupTarget
		if json.Unmarshal([]byte(wire), &target) == nil {
			t.Fatal("accepted null", field)
		}
	}
	for _, field := range []string{"op", "line", "lines", "pointer", "path", "text", "reason"} {
		var c SetupChange
		wire := `{"op":"insert","` + field + `":null}`
		if json.Unmarshal([]byte(wire), &c) == nil {
			t.Fatal("accepted null change", field)
		}
	}
	for _, count := range []int{SetupMaxChanges, SetupMaxChanges + 1} {
		target := SetupTarget{Kind: SetupHooks, Add: make([]SetupChange, count)}
		for i := range target.Add {
			target.Add[i].Op = SetupOpInsert
		}
		b, _ := json.Marshal(target)
		var decoded SetupTarget
		err := json.Unmarshal(b, &decoded)
		if (err == nil) != (count == SetupMaxChanges) {
			t.Fatal(count, err)
		}
	}
	for _, size := range []int{SetupMaxText, SetupMaxText + 1} {
		b, _ := json.Marshal(SetupChange{Op: SetupOpInsert, Text: strings.Repeat("x", size)})
		var decoded SetupChange
		err := json.Unmarshal(b, &decoded)
		if (err == nil) != (size == SetupMaxText) {
			t.Fatal(size, err)
		}
	}
}
