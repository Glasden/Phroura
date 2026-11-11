package deploy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSetupPluginChangeValidation(t *testing.T) {
	m, _ := json.Marshal(proto.ClaudePluginMarketplace("/u"))
	marketplace := string(m)
	for _, c := range []proto.SetupChange{
		{Op: proto.SetupOpInsert, Pointer: "/extraKnownMarketplaces/phroura", Text: marketplace},
		{Op: proto.SetupOpInsert, Pointer: "/enabledPlugins/phroura@phroura", Text: "true"},
		{Op: proto.SetupOpInsert, Pointer: "/extraKnownMarketplaces", Text: `{"phroura":` + marketplace + `}`},
		{Op: proto.SetupOpInsert, Pointer: "/enabledPlugins", Text: `{"phroura@phroura":true}`},
		{Op: proto.SetupOpCreate, Text: `{"extraKnownMarketplaces":{"phroura":` + marketplace + `},"enabledPlugins":{"phroura@phroura":true}}`},
		{Op: proto.SetupOpDelete, Pointer: "/extraKnownMarketplaces/phroura", Text: marketplace},
		{Op: proto.SetupOpDelete, Pointer: "/extraKnownMarketplaces/phroura"},
		{Op: proto.SetupOpDelete, Pointer: "/enabledPlugins/phroura@phroura", Text: "true"},
		{Op: proto.SetupOpDelete, Pointer: "/enabledPlugins/phroura@phroura"},
	} {
		if !validPluginChange(c, "/u") {
			t.Fatal("rejected valid change", c)
		}
	}
	for _, c := range []proto.SetupChange{
		{Op: proto.SetupOpKeep, Pointer: "/enabledPlugins/phroura@phroura"},
		{Op: proto.SetupOpReplace, Pointer: "/enabledPlugins/phroura@phroura", Text: "true"},
		{Op: proto.SetupOpDelete, Pointer: "/enabledPlugins/phroura@phroura", Text: "false"},
		{Op: proto.SetupOpDelete, Pointer: "/enabledPlugins"},
		{Op: proto.SetupOpInsert, Pointer: "/enabledPlugins/other", Text: "true"},
		{Op: proto.SetupOpInsert, Pointer: "/extraKnownMarketplaces/phroura", Text: strings.Replace(marketplace, "/u/", "/other/", 1)},
		{Op: proto.SetupOpInsert, Pointer: "/enabledPlugins", Text: `{"phroura@phroura":true,"phroura@phroura":true}`},
		{Op: proto.SetupOpInsert, Pointer: "/enabledPlugins", Text: `{"phroura@phroura":true,"other":true}`},
		{Op: proto.SetupOpInsert, Pointer: "/extraKnownMarketplaces/phroura", Text: `{"source":{"source":"directory","path":"/u/.phroura/claude-plugin","extra":true}}`},
		{Op: proto.SetupOpInsert, Pointer: "/extraKnownMarketplaces/phroura", Text: `{"source":{"source":"directory","path":"/u/.phroura/claude-plugin","path":"/u/.phroura/claude-plugin"}}`},
		{Op: proto.SetupOpCreate, Text: `{"extraKnownMarketplaces":{"phroura":` + marketplace + `},"enabledPlugins":{"phroura@phroura":true},"other":true}`},
		{Op: proto.SetupOpInsert, Pointer: "/enabledPlugins/phroura@phroura", Text: "true {}"},
	} {
		if validPluginChange(c, "/u") {
			t.Fatal("accepted invalid change", c)
		}
		o := SetupOptions{Check: true, Plugin: true, Home: "/u", Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {"/u/.claude"}}}
		r := setupReportFixture(o)
		for i := range r.Targets {
			if r.Targets[i].Kind == proto.SetupPlugin {
				if c.Op == proto.SetupOpDelete || c.Op == proto.SetupOpKeep {
					r.Targets[i].Remove = []proto.SetupChange{c}
				} else {
					r.Targets[i].Add = []proto.SetupChange{c}
				}
			}
		}
		if ValidSetupReport(r, o) {
			t.Fatal("accepted whole malformed report", c)
		}
	}
}

func TestSetupPluginArguments(t *testing.T) {
	for _, check := range []bool{true, false} {
		o := SetupOptions{Check: check, Plugin: true, Home: "/u", Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {"/u/.claude"}}}
		ex := setupExecFunc(func(_ context.Context, command string, _ int) ([]byte, error) {
			if !strings.Contains(command, " --plugin") || !check && !strings.Contains(command, " --no-hooks --no-docs") {
				t.Fatal(command)
			}
			return json.Marshal(setupReportFixture(o))
		})
		if _, err := runSetup(context.Background(), ex, "/u/helper", o); err != nil {
			t.Fatal(err)
		}
	}
	o := SetupOptions{Plugin: true, Statusline: true, Home: "/u", Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {"/u/.claude"}}}
	if validSetupDirectories(o) {
		t.Fatal("two optional mutations accepted")
	}
	o.Check = true
	if !validSetupDirectories(o) {
		t.Fatal("check with both optional targets refused")
	}
}
