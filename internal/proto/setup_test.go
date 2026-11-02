package proto

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Verbatim vector from protocol §7.6, including all mandatory fields.
const setupReportVector = `{"mode":"check","targets":[{"agent":"claude","kind":"hooks","path":"/home/u/.claude/settings.json","status":"outdated","action":"update","changed":false,"message":"update required"},{"agent":"claude","kind":"docs","path":"/home/u/.claude/skills/phroura/SKILL.md","status":"missing","action":"create","changed":false,"message":"file missing"},{"agent":"codex","kind":"directory","path":"/home/u/.codex","status":"skipped","action":"none","changed":false,"message":"directory missing"}]}`

func TestSetupReportVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil || !strings.Contains(string(doc), setupReportVector) {
		t.Fatal("setup vector differs from protocol §7.6", err)
	}
	var report SetupReport
	if err := json.Unmarshal([]byte(setupReportVector), &report); err != nil {
		t.Fatal(err)
	}
	if report.Mode != SetupCheck || len(report.Targets) != 3 || report.Targets[0].Status != SetupOutdated || report.Targets[1].Action != SetupCreate || report.Targets[2].Kind != SetupDirectory || report.Targets[2].Status != SetupSkipped {
		t.Fatalf("decoded %+v", report)
	}
	out, err := json.Marshal(report)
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

const setupTmuxReportVector = `{"mode":"check","targets":[{"agent":"","kind":"tmux","path":"/home/u/.tmux.conf","status":"missing","action":"create","changed":false,"message":"file missing","options":["extended-keys","terminal-features","allow-passthrough","set-clipboard","focus-events"]}]}`

func TestSetupTmuxReportVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil || !strings.Contains(string(doc), setupTmuxReportVector) {
		t.Fatal("tmux vector differs from protocol", err)
	}
	var r SetupReport
	if err := json.Unmarshal([]byte(setupTmuxReportVector), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Targets) != 1 || r.Targets[0].Kind != SetupTmux || !ValidTmuxOptions(r.Targets[0].Options) || len(r.Targets[0].Options) != 5 {
		t.Fatal(r)
	}
	b, err := json.Marshal(r)
	if err != nil || string(b) != setupTmuxReportVector {
		t.Fatal(string(b), err)
	}
	r.Targets[0].Options = []string{}
	b, err = json.Marshal(r)
	if err != nil || !strings.Contains(string(b), `"options":[]`) {
		t.Fatal(string(b), err)
	}
}

func TestSetupTargetOptionsRequireTmuxArray(t *testing.T) {
	for _, kind := range []string{SetupTmux, SetupHooks, SetupDocs, SetupDirectory} {
		for _, value := range []string{"null", "[]", `["focus-events"]`, `"focus-events"`, `{}`, "true"} {
			t.Run(kind+"/"+value, func(t *testing.T) {
				target := SetupTarget{Kind: kind, Status: SetupOK, Action: SetupNone}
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

const setupCodexReportVector = `{"mode":"check","targets":[{"agent":"codex","kind":"hooks","path":"/home/u/.codex/hooks.json","status":"untrusted","action":"none","changed":false,"message":"approve in Codex /hooks"},{"agent":"codex","kind":"notify","path":"/home/u/.codex/config.toml","status":"ok","action":"none","changed":false,"message":"already configured"},{"agent":"codex","kind":"docs","path":"/home/u/.codex/AGENTS.md","status":"ok","action":"none","changed":false,"message":"already configured"}]}`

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
	b, err := json.Marshal(r)
	if err != nil || string(b) != setupCodexReportVector {
		t.Fatal(string(b), err)
	}
}
