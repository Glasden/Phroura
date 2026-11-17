package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func setupReportFixture(o SetupOptions) proto.SetupReport {
	r := proto.SetupReport{Mode: setupMode(o), Targets: []proto.SetupTarget{}}
	add := func(t proto.SetupTarget) {
		if o.Check {
			t.Add, t.Remove = []proto.SetupChange{}, []proto.SetupChange{}
		} else if o.Remove {
			t.Remove = []proto.SetupChange{}
		} else {
			t.Add = []proto.SetupChange{}
		}
		r.Targets = append(r.Targets, t)
	}
	for _, spec := range proto.SetupAgents() {
		if setupSelected(o, spec.Kind) {
			for _, dir := range o.Dirs[spec.Kind] {
				for _, f := range SetupFilesOf(spec, o) {
					add(proto.SetupTarget{Agent: spec.Kind, Kind: f.Kind, Path: path.Join(dir, f.Name), Status: proto.SetupOK, Action: proto.SetupNone})
				}
			}
		}
	}
	if o.Path {
		for _, name := range []string{".bashrc", ".zshrc"} {
			add(proto.SetupTarget{Kind: proto.SetupPath, Path: path.Join(o.Home, name), Status: proto.SetupOK, Action: proto.SetupNone})
		}
	}
	if o.Tmux && !o.Remove {
		add(proto.SetupTarget{Kind: proto.SetupTmux, Path: "/u/.tmux.conf", Status: proto.SetupOK, Action: proto.SetupNone, Options: []string{}, Running: setupBool(true)})
	}
	return r
}

func TestSetupNewArgumentsAndInvalidCombinations(t *testing.T) {
	digest := proto.SetupDigest(nil)
	for _, tc := range []struct {
		name string
		opts SetupOptions
		want string
	}{
		{"PATH", SetupOptions{Path: true, NoAgents: true, Home: "/u"}, " --path --no-agents"},
		{"PATH removal", SetupOptions{Path: true, NoAgents: true, Remove: true, Home: "/u", Expect: map[string]string{"/u/.zshrc": digest, "/u/.bashrc": digest}}, " --remove --path --no-agents --expect '/u/.bashrc=" + digest + "' --expect '/u/.zshrc=" + digest + "'"},
		{"one agent", SetupOptions{Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {"/u/a=slot", "/u/b ' quote"}}}, " --agent 'claude' --agent-dir 'claude=/u/a=slot' --agent-dir 'claude=/u/b '\\'' quote'"},
		{"tmux removal", SetupOptions{Tmux: true, NoAgents: true, Remove: true}, " --remove --tmux --no-agents"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := setupReportFixture(tc.opts)
			called := false
			ex := setupExecFunc(func(_ context.Context, command string, limit int) ([]byte, error) {
				called = true
				if command != "'/helper' setup --json"+tc.want || limit != setupOutputLimit {
					t.Fatalf("command=%q limit=%d", command, limit)
				}
				return json.Marshal(response)
			})
			if _, err := runSetup(context.Background(), ex, "/helper", tc.opts); err != nil || !called {
				t.Fatal(err, called)
			}
		})
	}
	for _, o := range []SetupOptions{
		{Check: true, Remove: true, Tmux: true, NoAgents: true},
		{Check: true, Expect: map[string]string{"/u/x": digest}, Tmux: true, NoAgents: true},
		{NoAgents: true}, {NoAgents: true, Path: true},
		{Path: true, NoAgents: true, Home: "relative"},
		{Tmux: true, NoAgents: true, Agents: []string{proto.AgentClaude}},
		{Tmux: true, NoAgents: true, Dirs: map[string][]string{proto.AgentClaude: {"/u"}}},
		{Agents: []string{"unknown"}, Dirs: map[string][]string{"unknown": {"/u"}}},
		{Agents: []string{proto.AgentGemini}, Dirs: map[string][]string{proto.AgentGemini: {"/u"}}},
		{Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {"/u"}, proto.AgentCodex: {"/c"}}},
		{Agents: []string{proto.AgentClaude}},
		{Tmux: true, NoAgents: true, Expect: map[string]string{"/u/x": "private sentinel"}},
		{Tmux: true, NoAgents: true, Expect: map[string]string{"relative": digest}},
		{Tmux: true, NoAgents: true, Expect: map[string]string{"/u/x": strings.ToUpper(digest)}},
	} {
		called := false
		ex := setupExecFunc(func(context.Context, string, int) ([]byte, error) { called = true; return nil, nil })
		_, err := runSetup(context.Background(), ex, "/helper", o)
		if !errors.Is(err, ErrSetupDirectories) || called || strings.Contains(err.Error(), "sentinel") {
			t.Fatal(o, err, called)
		}
	}
}

func TestSetupReportPreviewValidation(t *testing.T) {
	o := SetupOptions{Check: true, Path: true, Tmux: true, Home: "/u", Dirs: map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}, proto.AgentAgy: {"/u/.gemini"}}}
	// Keep this fixture focused on the original agents and its fixed change positions.
	o.Agents = []string{proto.AgentClaude, proto.AgentCodex, proto.AgentPi}
	delete(o.Dirs, proto.AgentAgy)
	base := setupReportFixture(o)
	base.Targets[0].Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 1, Pointer: "/hooks/Stop/0", Text: `{"hooks":[]}`}}
	base.Targets[1].Add = []proto.SetupChange{{Op: proto.SetupOpMkdir, Path: "/u/.claude/skills"}, {Op: proto.SetupOpCreate, Text: "owned"}}
	base.Targets[6].Remove = []proto.SetupChange{{Op: proto.SetupOpRemove, Lines: 2}, {Op: proto.SetupOpRmdir, Path: "/u/.pi/agent/extensions"}}
	base.Targets[10].Add = []proto.SetupChange{{Op: proto.SetupOpRun, Text: "tmux set-option -g focus-events on"}}
	extra := proto.SetupTarget{Kind: proto.SetupTmux, Path: "/u/.config/tmux/tmux.conf", Status: proto.SetupOK, Action: proto.SetupNone, Message: proto.SetupMessageAnotherConfig, Options: []string{}, Running: setupBool(true), Add: []proto.SetupChange{}, Remove: []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 2, Lines: 8}}}
	base.Targets = append(base.Targets, extra)
	if !validSetupReport(base, o) {
		t.Fatal("valid new fixture rejected")
	}
	for _, tc := range []struct {
		name   string
		change func(*proto.SetupReport)
	}{
		{"wrong mode", func(r *proto.SetupReport) { r.Mode = proto.SetupRemove }},
		{"PATH outside home", func(r *proto.SetupReport) { r.Targets[8].Path = "/other/.bashrc" }},
		{"wrong rc", func(r *proto.SetupReport) { r.Targets[8].Path = "/u/.profile" }},
		{"PATH with agent", func(r *proto.SetupReport) { r.Targets[8].Agent = proto.AgentClaude }},
		{"missing rc", func(r *proto.SetupReport) { r.Targets = append(r.Targets[:8], r.Targets[9:]...) }},
		{"wrong extra message", func(r *proto.SetupReport) { r.Targets[11].Message = "private sentinel" }},
		{"extra writes", func(r *proto.SetupReport) {
			r.Targets[11].Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 1, Text: "owned"}}
		}},
		{"extra no options", func(r *proto.SetupReport) { r.Targets[11].Options = nil }},
		{"extra pending", func(r *proto.SetupReport) { r.Targets[11].Status = proto.SetupMissing }},
		{"duplicate tmux", func(r *proto.SetupReport) { r.Targets[11].Path = r.Targets[10].Path }},
		{"four tmux", func(r *proto.SetupReport) {
			third := extra
			third.Path = "/third"
			fourth := extra
			fourth.Path = "/fourth"
			r.Targets = append(r.Targets, third, fourth)
		}},
		{"no running", func(r *proto.SetupReport) { r.Targets[10].Running = nil }},
		{"running on PATH", func(r *proto.SetupReport) { r.Targets[8].Running = setupBool(false) }},
		{"relative resolved", func(r *proto.SetupReport) { r.Targets[0].Resolved = "relative" }},
		{"delete action in check", func(r *proto.SetupReport) { r.Targets[1].Action = proto.SetupDelete }},
		{"missing add", func(r *proto.SetupReport) { r.Targets[0].Add = nil }},
		{"missing remove", func(r *proto.SetupReport) { r.Targets[0].Remove = nil }},
		{"unknown op", func(r *proto.SetupReport) { r.Targets[0].Add[0].Op = "shell" }},
		{"negative line", func(r *proto.SetupReport) { r.Targets[0].Add[0].Line = -1 }},
		{"negative lines", func(r *proto.SetupReport) { r.Targets[0].Add[0].Lines = -1 }},
		{"pointer on PATH", func(r *proto.SetupReport) {
			r.Targets[8].Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Pointer: "/user"}}
		}},
		{"pointer on pi", func(r *proto.SetupReport) { r.Targets[6].Remove[0].Pointer = "/hooks" }},
		{"reason without keep", func(r *proto.SetupReport) { r.Targets[0].Add[0].Reason = proto.SetupKeepPosition }},
		{"run on agent", func(r *proto.SetupReport) {
			r.Targets[0].Add = []proto.SetupChange{{Op: proto.SetupOpRun, Text: "tmux x"}}
		}},
		{"run in remove", func(r *proto.SetupReport) {
			r.Targets[10].Remove = r.Targets[10].Add
			r.Targets[10].Add = []proto.SetupChange{}
		}},
		{"keep in add", func(r *proto.SetupReport) {
			r.Targets[0].Add = []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: proto.SetupKeepPosition}}
		}},
		{"unknown keep reason", func(r *proto.SetupReport) {
			r.Targets[0].Remove = []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: "unknown"}}
		}},
		{"keep carries text", func(r *proto.SetupReport) {
			r.Targets[0].Remove = []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: proto.SetupKeepPosition, Text: "user"}}
		}},
		{"mkdir on hooks", func(r *proto.SetupReport) {
			r.Targets[0].Add = []proto.SetupChange{{Op: proto.SetupOpMkdir, Path: "/u/.claude/child"}}
		}},
		{"mkdir escapes config", func(r *proto.SetupReport) { r.Targets[1].Add[0].Path = "/u/.claude-other/skills" }},
		{"mkdir cleans escape", func(r *proto.SetupReport) { r.Targets[1].Add[0].Path = "/u/.claude/../other" }},
		{"rmdir config itself", func(r *proto.SetupReport) { r.Targets[6].Remove[1].Path = "/u/.pi/agent" }},
		{"rmdir in add", func(r *proto.SetupReport) { r.Targets[1].Add[0].Op = proto.SetupOpRmdir }},
		{"too many changes", func(r *proto.SetupReport) {
			r.Targets[0].Add = slices.Repeat(r.Targets[0].Add, proto.SetupMaxChanges+1)
		}},
		{"oversized text", func(r *proto.SetupReport) { r.Targets[0].Add[0].Text = strings.Repeat("x", proto.SetupMaxText+1) }},
		{"unrequested agent", func(r *proto.SetupReport) { r.Targets[0].Agent = proto.AgentGemini }},
		{"unrequested directory", func(r *proto.SetupReport) { r.Targets[0].Path = "/u/other/settings.json" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Round-tripping gives each case independent pointers and change slices.
			encoded, _ := json.Marshal(base)
			var r proto.SetupReport
			if err := json.Unmarshal(encoded, &r); err != nil {
				t.Fatal(err)
			}
			tc.change(&r)
			if validSetupReport(r, o) {
				t.Fatal("accepted invalid report")
			}
		})
	}
	for _, reason := range []string{proto.SetupKeepPosition, proto.SetupKeepShared, proto.SetupKeepModified, proto.SetupKeepSymlink} {
		r := setupReportFixture(o)
		r.Targets[0].Remove = []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: reason}}
		if !validSetupReport(r, o) {
			t.Fatal("rejected keep", reason)
		}
	}
	// An extra candidate the helper could not read is reported as an error.
	unreadable := extra
	unreadable.Status, unreadable.Message, unreadable.Remove = proto.SetupError, proto.SetupMessageNotRegular, []proto.SetupChange{}
	r := setupReportFixture(o)
	r.Targets = append(r.Targets, unreadable)
	if !validSetupReport(r, o) {
		t.Fatal("rejected unreadable extra tmux file")
	}
	unreadable.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 1, Text: "owned"}}
	r.Targets[len(r.Targets)-1] = unreadable
	if validSetupReport(r, o) {
		t.Fatal("accepted a write to an extra tmux file")
	}
	selected := SetupOptions{Check: true, Agents: []string{proto.AgentPi}, Dirs: map[string][]string{proto.AgentPi: {"/u/pi"}}}
	r = setupReportFixture(selected)
	if !validSetupReport(r, selected) {
		t.Fatal("rejected selected agent")
	}
	r.Targets[0].Agent = proto.AgentClaude
	if validSetupReport(r, selected) {
		t.Fatal("accepted unselected agent")
	}
	removal := SetupOptions{Remove: true, Path: true, NoAgents: true, Home: "/u"}
	r = setupReportFixture(removal)
	r.Targets[0].Action = proto.SetupDelete
	if !validSetupReport(r, removal) {
		t.Fatal("rejected remove action")
	}
	removal = SetupOptions{Remove: true, Tmux: true, NoAgents: true}
	if !validSetupReport(proto.SetupReport{Mode: proto.SetupRemove, Targets: []proto.SetupTarget{}}, removal) {
		t.Fatal("empty tmux removal is valid")
	}
}

func TestSetupDirectoryOperationsExcludeConfigRoot(t *testing.T) {
	o := SetupOptions{Check: true, Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {"/"}}}
	r := setupReportFixture(o)
	r.Targets[1].Add = []proto.SetupChange{{Op: proto.SetupOpMkdir, Path: "/"}}
	if validSetupReport(r, o) {
		t.Fatal("accepted mkdir on config root")
	}
	r.Targets[1].Add[0].Path = "/skills"
	if !validSetupReport(r, o) {
		t.Fatal("rejected child of a root config directory")
	}
	r.Targets[1].Add = []proto.SetupChange{}
	r.Targets[1].Remove = []proto.SetupChange{{Op: proto.SetupOpRmdir, Path: "/"}}
	if validSetupReport(r, o) {
		t.Fatal("accepted rmdir on config root")
	}
}

func TestSetupCodexRulesReportValidation(t *testing.T) {
	for _, mode := range []string{proto.SetupCheck, proto.SetupApply, proto.SetupRemove} {
		t.Run(mode, func(t *testing.T) {
			o := SetupOptions{Check: mode == proto.SetupCheck, Remove: mode == proto.SetupRemove, Agents: []string{proto.AgentCodex}, Dirs: map[string][]string{proto.AgentCodex: {"/u/.codex"}}}
			r := setupReportFixture(o)
			i := slices.IndexFunc(r.Targets, func(t proto.SetupTarget) bool { return t.Kind == proto.SetupRules })
			if i < 0 || r.Targets[i].Path != "/u/.codex/rules/phroura.rules" {
				t.Fatal("missing Codex rules target", r)
			}
			if o.Check || !o.Remove {
				r.Targets[i].Add = []proto.SetupChange{{Op: proto.SetupOpMkdir, Path: "/u/.codex/rules"}, {Op: proto.SetupOpCreate, Text: "# phroura:managed\n"}}
			}
			if o.Check || o.Remove {
				r.Targets[i].Remove = []proto.SetupChange{{Op: proto.SetupOpRemove, Lines: 1, Text: "# phroura:managed\n"}, {Op: proto.SetupOpRmdir, Path: "/u/.codex/rules"}}
			}
			b, _ := json.Marshal(r)
			var decoded proto.SetupReport
			if err := json.Unmarshal(b, &decoded); err != nil || !validSetupReport(decoded, o) {
				t.Fatal("valid Codex rules report rejected", err)
			}
			if o.Check {
				for _, change := range []func(*proto.SetupTarget){
					func(t *proto.SetupTarget) { t.Path = "/u/.codex/other.rules" },
					func(t *proto.SetupTarget) { t.Add[1].Pointer = "/rules" },
					func(t *proto.SetupTarget) { t.Add[0].Path = "/u/.codex-other/rules" },
					func(t *proto.SetupTarget) { t.Remove[1].Path = "/u/.codex" },
				} {
					if err := json.Unmarshal(b, &decoded); err != nil {
						t.Fatal(err)
					}
					change(&decoded.Targets[i])
					if validSetupReport(decoded, o) {
						t.Fatal("accepted invalid rules report", decoded)
					}
				}
			}
		})
	}
	o := SetupOptions{Check: true, Agents: []string{proto.AgentClaude}, Dirs: map[string][]string{proto.AgentClaude: {"/u/.claude"}}}
	r := setupReportFixture(o)
	r.Targets[0].Kind, r.Targets[0].Path = proto.SetupRules, "/u/.claude/rules/phroura.rules"
	if validSetupReport(r, o) {
		t.Fatal("accepted Claude rules target")
	}
}

func TestSetupChangeFileShapes(t *testing.T) {
	for _, agent := range []string{proto.AgentClaude, proto.AgentCodex, proto.AgentGemini, proto.AgentPi, proto.AgentOther, "unknown", ""} {
		for _, kind := range []string{proto.SetupHooks, proto.SetupDocs, proto.SetupNotify, proto.SetupRules, proto.SetupDirectory, proto.SetupPath, proto.SetupTmux, "unknown", ""} {
			jsonFile := kind == proto.SetupHooks && (agent == proto.AgentClaude || agent == proto.AgentCodex)
			ownFile := kind == proto.SetupDocs || kind == proto.SetupHooks && agent == proto.AgentPi || kind == proto.SetupRules && agent == proto.AgentCodex
			for _, tc := range []struct {
				name   string
				target proto.SetupTarget
				want   bool
			}{
				{"pointer", proto.SetupTarget{Add: []proto.SetupChange{{Op: proto.SetupOpInsert, Pointer: "/hooks", Text: "{}"}}}, jsonFile},
				{"remove", proto.SetupTarget{Remove: []proto.SetupChange{{Op: proto.SetupOpRemove, Lines: 1}}}, ownFile},
				{"mkdir", proto.SetupTarget{Add: []proto.SetupChange{{Op: proto.SetupOpMkdir, Path: "/config/child"}}}, ownFile},
				{"rmdir", proto.SetupTarget{Remove: []proto.SetupChange{{Op: proto.SetupOpRmdir, Path: "/config/child"}}}, ownFile},
			} {
				target := tc.target
				target.Agent, target.Kind = agent, kind
				if got := validSetupChanges(target, "/config", ""); got != tc.want {
					t.Errorf("%s/%s %s = %v, want %v", agent, kind, tc.name, got, tc.want)
				}
			}
		}
	}
}

// TestSetupStatusline: the status line (ADR-0037) is checked with the rest,
// and written or undone alone for the one agent that has it; its changes
// carry only Phroura's fixed text around the value.
func TestSetupStatusline(t *testing.T) {
	digest := proto.SetupDigest(nil)
	claude := map[string][]string{proto.AgentClaude: {"/u/.claude"}}
	for _, tc := range []struct {
		name string
		opts SetupOptions
		want string
	}{
		{"check", SetupOptions{Check: true, Statusline: true, Agents: []string{proto.AgentClaude}, Dirs: claude}, " --check --statusline --agent 'claude' --agent-dir 'claude=/u/.claude'"},
		{"write", SetupOptions{Statusline: true, Agents: []string{proto.AgentClaude}, Dirs: claude, Expect: map[string]string{"/u/.claude/settings.json": digest}},
			" --statusline --no-hooks --no-docs --agent 'claude' --agent-dir 'claude=/u/.claude' --expect '/u/.claude/settings.json=" + digest + "'"},
		{"undo", SetupOptions{Statusline: true, Remove: true, Agents: []string{proto.AgentClaude}, Dirs: claude}, " --remove --statusline --no-hooks --no-docs --agent 'claude' --agent-dir 'claude=/u/.claude'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := setupReportFixture(tc.opts)
			kinds := []string{}
			for _, target := range response.Targets {
				kinds = append(kinds, target.Kind)
			}
			if tc.opts.Check && !slices.Equal(kinds, []string{proto.SetupHooks, proto.SetupDocs, proto.SetupStatusline}) ||
				!tc.opts.Check && !slices.Equal(kinds, []string{proto.SetupStatusline}) {
				t.Fatal("targets", kinds)
			}
			ex := setupExecFunc(func(_ context.Context, command string, _ int) ([]byte, error) {
				if command != "'/helper' setup --json"+tc.want {
					t.Fatalf("command=%q", command)
				}
				return json.Marshal(response)
			})
			if _, err := runSetup(context.Background(), ex, "/helper", tc.opts); err != nil {
				t.Fatal(err)
			}
		})
	}
	all := map[string][]string{proto.AgentClaude: {"/u/.claude"}, proto.AgentCodex: {"/u/.codex"}, proto.AgentPi: {"/u/.pi/agent"}}
	for _, o := range []SetupOptions{
		{Statusline: true, Dirs: all}, // writing for every agent
		{Statusline: true, Agents: []string{proto.AgentCodex}, Dirs: map[string][]string{proto.AgentCodex: {"/u/.codex"}}}, // an agent without one
		{Statusline: true, Path: true, Home: "/u", Agents: []string{proto.AgentClaude}, Dirs: claude},
		{Statusline: true, Tmux: true, Agents: []string{proto.AgentClaude}, Dirs: claude},
		{Check: true, Statusline: true, Tmux: true, NoAgents: true},
		{Check: true, Statusline: true, Agents: []string{proto.AgentCodex}, Dirs: map[string][]string{proto.AgentCodex: {"/u/.codex"}}},
	} {
		called := false
		ex := setupExecFunc(func(context.Context, string, int) ([]byte, error) { called = true; return nil, nil })
		if _, err := runSetup(context.Background(), ex, "/helper", o); !errors.Is(err, ErrSetupDirectories) || called {
			t.Fatal(o, err, called)
		}
	}

	wrap := proto.SetupChange{Op: proto.SetupOpWrap, Line: 9, Pointer: "/statusLine/command", Text: proto.ClaudeStatuslinePrefix, Suffix: proto.ClaudeStatuslineSuffix}
	unwrap := wrap
	unwrap.Op = proto.SetupOpUnwrap
	check := SetupOptions{Check: true, Statusline: true, Agents: []string{proto.AgentClaude}, Dirs: claude}
	base := setupReportFixture(check)
	base.Targets[2].Status, base.Targets[2].Action = proto.SetupMissing, proto.SetupUpdate
	base.Targets[2].Add = []proto.SetupChange{wrap}
	if !validSetupReport(base, check) {
		t.Fatal("wrap rejected")
	}
	done := setupReportFixture(check)
	done.Targets[2].Remove = []proto.SetupChange{unwrap}
	if !validSetupReport(done, check) {
		t.Fatal("unwrap rejected")
	}
	// Phroura's own command: inserted, in a new file, or deleted.
	for _, ch := range [][2][]proto.SetupChange{
		{{{Op: proto.SetupOpInsert, Line: 2, Pointer: "/statusLine", Text: "{\n  \"type\": \"command\",\n  \"command\": \"" + proto.ClaudeStatuslineCommand + "\"\n}"}}, nil},
		{{{Op: proto.SetupOpCreate, Text: `{"statusLine": ` + "{\n  \"type\": \"command\",\n  \"command\": \"" + proto.ClaudeStatuslineCommand + "\"\n}" + `}`}}, nil},
		{nil, {{Op: proto.SetupOpDelete, Line: 2, Lines: 4, Pointer: "/statusLine", Text: "{\n  \"type\": \"command\",\n  \"command\": \"" + proto.ClaudeStatuslineCommand + "\"\n}"}}},
		{nil, {{Op: proto.SetupOpDelete, Line: 2, Lines: 4, Pointer: "/statusLine"}}},
		{nil, {{Op: proto.SetupOpKeep, Line: 2, Lines: 5, Pointer: "/statusLine", Reason: proto.SetupKeepModified}}},
	} {
		r := setupReportFixture(check)
		r.Targets[2].Add, r.Targets[2].Remove = ch[0], ch[1]
		if r.Targets[2].Add == nil {
			r.Targets[2].Add = []proto.SetupChange{}
		}
		if r.Targets[2].Remove == nil {
			r.Targets[2].Remove = []proto.SetupChange{}
		}
		if len(ch[0]) > 0 {
			r.Targets[2].Status, r.Targets[2].Action = proto.SetupMissing, proto.SetupUpdate
		}
		if !validSetupReport(r, check) {
			t.Fatal("rejected", ch)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*proto.SetupReport)
	}{
		{"missing", func(r *proto.SetupReport) { r.Targets = r.Targets[:2] }},
		{"unwrap to write", func(r *proto.SetupReport) { r.Targets[2].Add = []proto.SetupChange{unwrap} }},
		{"wrap to undo", func(r *proto.SetupReport) { r.Targets[2].Remove = []proto.SetupChange{wrap} }},
		{"other text", func(r *proto.SetupReport) { r.Targets[2].Add[0].Text = "private sentinel" }},
		{"other suffix", func(r *proto.SetupReport) { r.Targets[2].Add[0].Suffix = "\n} # private sentinel" }},
		{"no pointer", func(r *proto.SetupReport) { r.Targets[2].Add[0].Pointer = "" }},
		{"wrap on hooks", func(r *proto.SetupReport) { r.Targets[0].Add = []proto.SetupChange{wrap} }},
		{"other pointer", func(r *proto.SetupReport) { r.Targets[2].Add[0].Pointer = "/echo private sentinel" }},
		{"insert of a command", func(r *proto.SetupReport) {
			r.Targets[2].Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 2, Pointer: "/statusLine", Text: `{"type": "command", "command": "private sentinel"}`}}
		}},
		{"insert with another key", func(r *proto.SetupReport) {
			r.Targets[2].Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 2, Pointer: "/statusLine", Text: `{"type": "command", "command": "` + proto.ClaudeStatuslineCommand + `", "padding": "private sentinel"}`}}
		}},
		{"insert with a repeated key", func(r *proto.SetupReport) {
			r.Targets[2].Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 2, Pointer: "/statusLine", Text: `{"type": "private sentinel", "type": "command", "command": "` + proto.ClaudeStatuslineCommand + `"}`}}
		}},
		{"insert elsewhere", func(r *proto.SetupReport) {
			r.Targets[2].Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 2, Pointer: "/hooks", Text: "{\n  \"type\": \"command\",\n  \"command\": \"" + proto.ClaudeStatuslineCommand + "\"\n}"}}
		}},
		{"create with another key", func(r *proto.SetupReport) {
			r.Targets[2].Add = []proto.SetupChange{{Op: proto.SetupOpCreate, Text: `{"statusLine": ` + "{\n  \"type\": \"command\",\n  \"command\": \"" + proto.ClaudeStatuslineCommand + "\"\n}" + `, "x": "private sentinel"}`}}
		}},
		{"delete of a command", func(r *proto.SetupReport) {
			r.Targets[2].Add = nil
			r.Targets[2].Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 2, Lines: 4, Pointer: "/statusLine", Text: `{"type": "command", "command": "private sentinel"}`}}
		}},
		{"replace", func(r *proto.SetupReport) {
			r.Targets[2].Add = []proto.SetupChange{{Op: proto.SetupOpReplace, Line: 1, Lines: 1, Text: "private sentinel"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			r.Targets = slices.Clone(base.Targets)
			for i := range r.Targets {
				r.Targets[i].Add = slices.Clone(r.Targets[i].Add)
				r.Targets[i].Remove = slices.Clone(r.Targets[i].Remove)
			}
			tc.change(&r)
			if validSetupReport(r, check) {
				t.Fatal("accepted")
			}
		})
	}
	// A check without --statusline reports no status line.
	plain := check
	plain.Statusline = false
	if validSetupReport(base, plain) {
		t.Fatal("status line accepted without --statusline")
	}
}
