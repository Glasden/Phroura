package deploy

import (
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestNamedHooksReportValidation(t *testing.T) {
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	file := proto.LookupSetupFile(spec.Kind, proto.SetupHooks)
	for _, tc := range []struct {
		op, pointer, text, reason string
		want                      bool
	}{
		{proto.SetupOpInsert, "/phroura", proto.AgyHooksValue, "", true},
		{proto.SetupOpReplace, "/phroura", proto.AgyHooksValue, "", true},
		{proto.SetupOpDelete, "/phroura", "", "", true},
		{proto.SetupOpDelete, "/phroura", proto.AgyHooksValue, "", true},
		{proto.SetupOpKeep, "/phroura", "", proto.SetupKeepModified, true},
		{proto.SetupOpCreate, "", `{"phroura":` + proto.AgyHooksValue + `}`, "", true},
		{proto.SetupOpInsert, "/someone-else", proto.AgyHooksValue, "", false},
		{proto.SetupOpReplace, "/phroura", `{"user":"private"}`, "", false},
		{proto.SetupOpReplace, "/phroura", strings.Replace(proto.AgyHooksValue, `"timeout":3`, `"timeout":"private","timeout":3`, 1), "", false},
		{proto.SetupOpCreate, "", `{"phroura":"private","phroura":` + proto.AgyHooksValue + `}`, "", false},
		{proto.SetupOpKeep, "/phroura", "", proto.SetupKeepShared, false},
		{proto.SetupOpCreate, "", `{"user":17,"phroura":` + proto.AgyHooksValue + `}`, "", false},
		{proto.SetupOpReplace, "/phroura", strings.ReplaceAll(proto.AgyHooksValue, `"timeout":3`, `"timeout":4`), "", false},
		// A float64 would round these to the fixed 3 and carry the digits past.
		{proto.SetupOpReplace, "/phroura", strings.Replace(proto.AgyHooksValue, `"timeout":3`, `"timeout":3.0000000000000001`, 1), "", false},
		{proto.SetupOpInsert, "/phroura", strings.Replace(proto.AgyHooksValue, `"timeout":3`, `"timeout":3e0`, 1), "", false},
	} {
		c := proto.SetupChange{Op: tc.op, Pointer: tc.pointer, Text: tc.text, Reason: tc.reason}
		if got := validNamedJSONChange(c, file); got != tc.want {
			t.Errorf("%s %s accepted=%v want %v", tc.op, tc.pointer, got, tc.want)
		}
	}
	opts := SetupOptions{Check: true, Agents: []string{spec.Kind}, Dirs: map[string][]string{spec.Kind: {"/u/.gemini"}}}
	r := proto.SetupReport{Mode: proto.SetupCheck, Targets: []proto.SetupTarget{{Agent: spec.Kind, Kind: proto.SetupDirectory, Path: "/u/.gemini", Status: proto.SetupSkipped, Action: proto.SetupNone, Message: proto.SetupMessageAgentNotRun}}}
	if !ValidSetupReport(r, opts) {
		t.Fatal("probe report rejected")
	}
	r.Targets[0].Agent = proto.AgentPi
	opts.Agents = []string{proto.AgentPi}
	opts.Dirs = map[string][]string{proto.AgentPi: {"/u/.gemini"}}
	if ValidSetupReport(r, opts) {
		t.Fatal("probe accepted for agent without probe")
	}
}
