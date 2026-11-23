package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSetupOTelArguments(t *testing.T) {
	const agent = " --agent 'codex' --agent-dir 'codex=/u/.codex'"
	digest := proto.SetupDigest(nil)
	for _, tc := range []struct {
		name string
		opts SetupOptions
		want string
	}{
		{"check", SetupOptions{Check: true, OTel: true, Keys: true}, " --check --keys --otel" + agent},
		{"enable", SetupOptions{OTel: true}, " --otel --no-hooks --no-docs" + agent + " --expect '/u/.codex/config.toml=" + digest + "'"},
		{"remove", SetupOptions{OTel: true, Remove: true}, " --remove --otel --no-hooks --no-docs" + agent + " --expect '/u/.codex/config.toml=" + digest + "'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.opts
			o.Agents, o.Dirs = []string{proto.AgentCodex}, map[string][]string{proto.AgentCodex: {"/u/.codex"}}
			if !o.Check {
				o.Expect = map[string]string{"/u/.codex/config.toml": digest}
			}
			ex := setupExecFunc(func(_ context.Context, command string, _ int) ([]byte, error) {
				if command != "'/helper' setup --json"+tc.want {
					t.Fatalf("command = %q, want args %q", command, tc.want)
				}
				return json.Marshal(setupReportFixture(o))
			})
			if _, err := runSetup(context.Background(), ex, "/helper", o); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, opts := range []SetupOptions{
		{OTel: true, Agents: []string{proto.AgentAgy}, Dirs: map[string][]string{proto.AgentAgy: {"/u/.gemini"}}},
		{OTel: true, Keys: true, Agents: []string{proto.AgentCodex}, Dirs: map[string][]string{proto.AgentCodex: {"/u/.codex"}}},
		{OTel: true, Check: true, NoAgents: true, Path: true, Home: "/u"},
	} {
		if validSetupDirectories(opts) {
			t.Fatal("accepted forbidden OTel options")
		}
	}
}

func TestSetupOTelReportAcceptsOnlyProtocolTemplates(t *testing.T) {
	var fields []string
	for _, entry := range proto.ClaudeOTelEnv() {
		fields = append(fields, fmt.Sprintf(`%q: %q`, entry.Key, entry.Value))
	}
	object := "{" + strings.Join(fields, ", ") + "}"
	const header = "/env/OTEL_EXPORTER_OTLP_HEADERS"
	const endpoint = "/env/OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"
	const enable = "/env/CLAUDE_CODE_ENABLE_TELEMETRY"
	for _, tc := range []struct {
		name, agent string
		change      proto.SetupChange
		valid       bool
	}{
		{"Claude create", proto.AgentClaude, proto.SetupChange{Op: proto.SetupOpCreate, Text: `{"env": ` + object + `}`}, true},
		{"Claude insert env", proto.AgentClaude, proto.SetupChange{Op: proto.SetupOpInsert, Pointer: "/env", Line: 2, Text: object}, true},
		{"Claude replace port", proto.AgentClaude, proto.SetupChange{Op: proto.SetupOpReplace, Pointer: endpoint, Line: 2, Lines: 1, Text: `"http://127.0.0.1:<otel port>/v1/logs"`}, true},
		{"Claude delete", proto.AgentClaude, proto.SetupChange{Op: proto.SetupOpDelete, Pointer: header, Line: 2, Lines: 1, Text: `"Authorization=Bearer <otel token>"`}, true},
		{"Claude keep", proto.AgentClaude, proto.SetupChange{Op: proto.SetupOpKeep, Pointer: header, Line: 2, Lines: 1, Reason: proto.SetupKeepModified}, true},
		{"Claude non-placeholder", proto.AgentClaude, proto.SetupChange{Op: proto.SetupOpDelete, Pointer: header, Line: 2, Lines: 1, Text: `"Authorization=Bearer sentinel"`}, false},
		{"Claude replace static key", proto.AgentClaude, proto.SetupChange{Op: proto.SetupOpReplace, Pointer: enable, Line: 2, Lines: 1, Text: `"1"`}, false},
		{"Claude extra value", proto.AgentClaude, proto.SetupChange{Op: proto.SetupOpInsert, Pointer: "/env", Line: 2, Text: strings.TrimSuffix(object, "}") + `,"extra":"sentinel"}`}, false},
		{"Codex create", proto.AgentCodex, proto.SetupChange{Op: proto.SetupOpCreate, Text: proto.CodexOTelBlock}, true},
		{"Codex insert", proto.AgentCodex, proto.SetupChange{Op: proto.SetupOpInsert, Line: 2, Text: proto.CodexOTelBlock}, true},
		{"Codex replace", proto.AgentCodex, proto.SetupChange{Op: proto.SetupOpReplace, Line: 2, Lines: 5, Text: proto.CodexOTelBlock}, true},
		{"Codex delete", proto.AgentCodex, proto.SetupChange{Op: proto.SetupOpDelete, Line: 2, Lines: 5}, true},
		{"Codex non-placeholder", proto.AgentCodex, proto.SetupChange{Op: proto.SetupOpReplace, Line: 2, Lines: 5, Text: strings.ReplaceAll(proto.CodexOTelBlock, proto.SetupOTelPortPlaceholder, "22000")}, false},
		{"Codex keep", proto.AgentCodex, proto.SetupChange{Op: proto.SetupOpKeep, Line: 2, Lines: 5, Reason: proto.SetupKeepModified}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := SetupOptions{Check: true, OTel: true, Agents: []string{tc.agent}, Dirs: map[string][]string{tc.agent: {"/u/config"}}}
			r := setupReportFixture(o)
			for i := range r.Targets {
				target := &r.Targets[i]
				if target.Kind != proto.SetupOTel {
					continue
				}
				if tc.change.Op == proto.SetupOpDelete || tc.change.Op == proto.SetupOpKeep {
					target.Remove = []proto.SetupChange{tc.change}
				} else {
					target.Add = []proto.SetupChange{tc.change}
				}
			}
			if got := ValidSetupReport(r, o); got != tc.valid {
				t.Fatalf("report validity = %v, want %v", got, tc.valid)
			}
		})
	}
}
