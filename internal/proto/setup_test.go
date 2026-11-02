package proto

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Verbatim vector from protocol §7.6, including all mandatory fields.
const setupReportVector = `{"mode":"check","targets":[{"agent":"claude","kind":"hooks","path":"/home/u/.claude/settings.json","status":"outdated","action":"update","changed":false,"message":"update required"},{"agent":"claude","kind":"docs","path":"/home/u/.claude/skills/glaterm/SKILL.md","status":"missing","action":"create","changed":false,"message":"file missing"},{"agent":"codex","kind":"directory","path":"/home/u/.codex","status":"skipped","action":"none","changed":false,"message":"directory missing"}]}`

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
