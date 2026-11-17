package deploy

import (
	"encoding/json"
	"testing"

	"phroura/internal/proto"
)

func TestAgyStatuslineChangeValidation(t *testing.T) {
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	p := spec.Statusline
	target := proto.SetupTarget{Agent: proto.AgentAgy, Kind: proto.SetupStatusline}
	valid := []proto.SetupChange{
		{Op: proto.SetupOpWrap, Pointer: "/statusLine/command", Text: p.Prefix, Suffix: p.Suffix},
		{Op: proto.SetupOpUnwrap, Pointer: "/statusLine/command", Text: p.Prefix, Suffix: p.Suffix},
		{Op: proto.SetupOpInsert, Pointer: "/statusLine", Text: `{"command":"` + p.Command + `","type":"command"}`},
		{Op: proto.SetupOpCreate, Text: `{"statusLine":{"command":"` + p.Command + `","type":"command"}}`},
		{Op: proto.SetupOpDelete, Pointer: "/statusLine"},
		{Op: proto.SetupOpKeep, Pointer: "/statusLine", Reason: proto.SetupKeepModified},
	}
	for _, c := range valid {
		target.Add, target.Remove = nil, nil
		if c.Op == proto.SetupOpUnwrap || c.Op == proto.SetupOpDelete || c.Op == proto.SetupOpKeep {
			target.Remove = []proto.SetupChange{c}
		} else {
			target.Add = []proto.SetupChange{c}
		}
		if !validSetupChanges(target, "/u/.gemini", "/u") {
			t.Fatal("valid shape rejected", c)
		}
	}
	pair := []proto.SetupChange{{Op: proto.SetupOpWrap, Pointer: "/statusLine/type", Text: "command"}, {Op: proto.SetupOpWrap, Pointer: "/statusLine/command", Text: p.Command}}
	target.Add, target.Remove = pair, nil
	if !validSetupChanges(target, "/u/.gemini", "/u") {
		t.Fatal("empty pair rejected")
	}
	target.Add = pair[:1]
	if validSetupChanges(target, "/u/.gemini", "/u") {
		t.Fatal("half pair accepted")
	}
	for i := range pair {
		pair[i].Op = proto.SetupOpUnwrap
	}
	target.Add, target.Remove = nil, pair
	if !validSetupChanges(target, "/u/.gemini", "/u") {
		t.Fatal("empty pair undo rejected")
	}
	for _, c := range []proto.SetupChange{
		{Op: proto.SetupOpWrap, Pointer: "/statusLine/command", Text: proto.ClaudeStatuslinePrefix, Suffix: proto.ClaudeStatuslineSuffix},
		{Op: proto.SetupOpWrap, Pointer: "/statusLine/command", Text: p.Prefix, Suffix: p.Suffix + "SENTINEL"},
		{Op: proto.SetupOpWrap, Pointer: "/statusLine/enabled", Text: p.Prefix, Suffix: p.Suffix},
		{Op: proto.SetupOpInsert, Pointer: "/statusLine", Text: `{"type":"command","command":"` + p.Command + `","enabled":true}`},
		{Op: proto.SetupOpInsert, Pointer: "/statusLine", Text: `{"type":"command","command":"` + p.Command + `","command":"` + p.Command + `"}`},
		{Op: proto.SetupOpInsert, Pointer: "/statusLine", Text: `{"type":"command","command":"SENTINEL"}`},
	} {
		target.Add, target.Remove = []proto.SetupChange{c}, nil
		if validSetupChanges(target, "/u/.gemini", "/u") {
			b, _ := json.Marshal(c)
			t.Fatalf("invalid shape accepted: %s", b)
		}
	}
}

func TestAgyStatuslineOptionalSelection(t *testing.T) {
	for _, check := range []bool{false, true} {
		o := SetupOptions{Check: check, Statusline: true, Home: "/u", Agents: []string{proto.AgentAgy}, Dirs: map[string][]string{proto.AgentAgy: {"/u/.gemini"}}}
		if !validSetupDirectories(o) {
			t.Fatal("agy status line refused")
		}
		o.Plugin = true
		if validSetupDirectories(o) {
			t.Fatal("agy accepted a plugin target it does not have")
		}
		o.Statusline = false
		if validSetupDirectories(o) {
			t.Fatal("agy accepted plugin-only setup")
		}
	}
}
