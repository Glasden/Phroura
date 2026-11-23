package app

import (
	"context"
	"errors"
	"fmt"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode"

	"golang.org/x/crypto/ssh"

	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// This fixture describes independently writable and removable content in all
// three items. Only requested agents, roots and kinds are emitted.
func setupPreviewFixture(o deploy.SetupOptions) proto.SetupReport {
	mode := proto.SetupApply
	if o.Check {
		mode = proto.SetupCheck
	} else if o.Remove {
		mode = proto.SetupRemove
	}
	r := proto.SetupReport{Mode: mode, Targets: []proto.SetupTarget{}}
	file := func(t proto.SetupTarget) {
		t.Status, t.Action, t.Message = proto.SetupOutdated, proto.SetupUpdate, proto.SetupMessageUpdateRequired
		t.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 12, Text: "# owned\n"}}
		t.Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 8, Lines: 2, Text: "# owned\n"}}
		spec := proto.LookupSetupFile(t.Agent, t.Kind)
		switch {
		case spec.JSONKey != "":
			t.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 12, Pointer: "/" + spec.JSONKey, Text: spec.JSONValue}}
			t.Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 12, Lines: 1, Pointer: "/" + spec.JSONKey}}
		case t.Kind == proto.SetupHooks && (t.Agent == proto.AgentClaude || t.Agent == proto.AgentCodex):
			t.Add[0].Text = `{"hooks": []}`
			t.Add[0].Pointer = "/hooks/Stop/0"
			t.Remove[0].Text = `{"hooks": []}`
			t.Remove[0].Pointer = "/hooks/Stop/0"
		case t.Kind == proto.SetupKeys && t.Agent == proto.AgentClaude:
			binding := fmt.Sprintf(`{"context": %q, "bindings": {%q: %q}}`, proto.ClaudeKeysContext, proto.ClaudeSteerKey, proto.ClaudeSteerAction)
			t.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 3, Pointer: "/bindings/0", Text: binding}}
			t.Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 3, Lines: 1, Pointer: "/bindings/0"}}
		case t.Kind == proto.SetupKeys:
			table := fmt.Sprintf("[tui.keymap.composer]\nsubmit = [%q, %q]\nqueue = [%q, %q]\n", proto.CodexSubmitDefault, proto.CodexSubmitKey, proto.CodexQueueDefault, proto.CodexQueueKey)
			t.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 40, Text: table}}
			t.Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 40, Lines: 1, Text: "[tui.keymap.composer]\n"}}
		case t.Kind == proto.SetupPlugin:
			t.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 31, Pointer: "/" + proto.ClaudeEnabledPlugins + "/" + proto.ClaudeEnabledPluginKey, Text: "true"}}
			t.Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 31, Lines: 1, Pointer: "/" + proto.ClaudeEnabledPlugins + "/" + proto.ClaudeEnabledPluginKey}}
		case t.Kind == proto.SetupOTel && spec.JSONPointers:
			for _, entry := range proto.ClaudeOTelEnv() {
				if strings.Contains(entry.Value, proto.SetupOTelTokenPlaceholder) {
					pointer, value := "/env/"+entry.Key, fmt.Sprintf("%q", entry.Value)
					t.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 32, Pointer: pointer, Text: value}}
					t.Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 32, Lines: 1, Pointer: pointer, Text: value}}
				}
			}
		case t.Kind == proto.SetupOTel:
			t.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 12, Text: proto.CodexOTelBlock}}
			t.Remove = []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 12, Lines: 5, Text: proto.CodexOTelBlock}}
		case t.Kind == proto.SetupStatusline:
			agent, _ := proto.LookupAgent(t.Agent)
			wrap := proto.SetupChange{Op: proto.SetupOpWrap, Line: 30, Pointer: "/statusLine/command", Text: agent.Statusline.Prefix, Suffix: agent.Statusline.Suffix}
			t.Add = []proto.SetupChange{wrap}
			wrap.Op = proto.SetupOpUnwrap
			t.Remove = []proto.SetupChange{wrap}
		case strings.HasSuffix(t.Path, "/SKILL.md") || t.Agent == proto.AgentPi && t.Kind == proto.SetupHooks:
			t.Add[0].Op = proto.SetupOpReplace
			t.Add[0].Line = 0
			t.Remove[0].Op = proto.SetupOpRemove
			t.Remove[0].Line = 0
		}
		if !o.Check {
			t.Status, t.Message = proto.SetupOK, proto.SetupMessageConfigured
			t.Changed = true
			if o.Remove {
				t.Add = nil
				if t.Remove[0].Op == proto.SetupOpRemove {
					t.Action = proto.SetupDelete
				}
			} else {
				t.Remove = nil
			}
		}
		r.Targets = append(r.Targets, t)
	}
	if !o.NoAgents {
		for _, spec := range proto.SetupAgents() {
			if len(o.Agents) > 0 && !slices.Contains(o.Agents, spec.Kind) {
				continue
			}
			for _, dir := range o.Dirs[spec.Kind] {
				for _, f := range deploy.SetupFilesOf(spec, o) {
					file(proto.SetupTarget{Agent: spec.Kind, Kind: f.Kind, Path: path.Join(dir, f.Name)})
				}
			}
		}
	}
	if o.Path {
		file(proto.SetupTarget{Kind: proto.SetupPath, Path: path.Join(o.Home, ".bashrc")})
		skipped := proto.SetupTarget{Kind: proto.SetupPath, Path: path.Join(o.Home, ".zshrc"), Status: proto.SetupSkipped, Action: proto.SetupNone, Message: proto.SetupMessageFileMissing}
		if o.Check {
			skipped.Add, skipped.Remove = []proto.SetupChange{}, []proto.SetupChange{}
		} else if o.Remove {
			skipped.Remove = []proto.SetupChange{}
		} else {
			skipped.Add = []proto.SetupChange{}
		}
		r.Targets = append(r.Targets, skipped)
	}
	if o.Tmux {
		running := true
		file(proto.SetupTarget{Kind: proto.SetupTmux, Path: "/home/u/.tmux.conf", Running: &running, Options: []string{"focus-events"}})
		extra := proto.SetupTarget{Kind: proto.SetupTmux, Path: "/home/u/.config/tmux/tmux.conf", Status: proto.SetupOK, Action: proto.SetupNone, Message: proto.SetupMessageAnotherConfig, Running: &running, Options: []string{}, Add: []proto.SetupChange{}, Remove: []proto.SetupChange{{Op: proto.SetupOpDelete, Line: 2, Lines: 8}}}
		if !o.Check {
			if o.Remove {
				extra.Add = nil
				extra.Changed = true
				extra.Action = proto.SetupUpdate
			} else {
				extra.Remove = nil
			}
		}
		r.Targets = append(r.Targets, extra)
	}
	return r
}

func TestSetupSingleCheckMapsFilesAndNotes(t *testing.T) {
	a, p, c := readySetup(t)
	calls := 0
	a.o.SetupExec = func(_ context.Context, _ *ssh.Client, _ string, o deploy.SetupOptions) (proto.SetupReport, error) {
		calls++
		if !o.Check || !o.Path || !o.Tmux || o.NoAgents || len(o.Agents) != 0 || len(o.Dirs) != len(proto.SetupAgents()) {
			t.Error("check did not request every item")
		}
		r := setupPreviewFixture(o)
		for i := range r.Targets {
			if r.Targets[i].Agent == proto.AgentCodex && r.Targets[i].Kind == proto.SetupHooks {
				r.Targets[i].Status = proto.SetupUntrusted
				r.Targets[i].Add = []proto.SetupChange{}
				r.Targets[i].Message = proto.SetupMessageCodexApprove
			}
		}
		return r, nil
	}
	a.m.Shown, a.m.Page = "kept", view.PageSettings
	beforePanes, beforeDrawer := a.m.Panes, a.m.Drawer
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if calls != 1 || a.setup.report == nil || a.m.Shown != "kept" || a.m.Page != view.PageSettings || a.m.Panes != beforePanes || !reflect.DeepEqual(a.m.Drawer, beforeDrawer) {
		t.Fatal("single check or window ownership changed")
	}
	if got := a.m.Setup.Path; len(got.Files) != 2 || got.Files[0].Path != "~/.bashrc" || got.Files[1].Note != view.SetupNoteFileMissing || got.State != view.SetupPending {
		t.Fatal(got)
	}
	if got := a.m.Setup.Tmux; len(got.Files) != 2 || got.Files[0].Path != "~/.tmux.conf" || got.Files[1].Path != "~/.config/tmux/tmux.conf" || !got.Running {
		t.Fatal(got)
	}
	if !a.m.Setup.Agent.NeedsAction {
		t.Fatal("lost writable agent targets")
	}
	for _, target := range a.m.Setup.Agent.Targets {
		if !strings.HasPrefix(target.Path, "~/") || !strings.HasPrefix(target.Directory, "~/") {
			t.Fatal(target)
		}
		if target.Agent == proto.AgentCodex && target.Kind == proto.SetupHooks && target.Note != view.SetupNoteApproveCodex {
			t.Fatal(target)
		}
	}
	for _, tc := range []struct {
		message string
		note    view.SetupNote
	}{
		{proto.SetupMessageAgentNotRun, view.SetupNoteAgentNotRun},
		{proto.SetupMessageNamedHooksConflict, view.SetupNoteNamedHooksConflict},
		{proto.SetupMessageFileMissing, view.SetupNoteFileMissing},
		{proto.SetupMessageDirectoryMissing, view.SetupNoteFileMissing},
		{proto.SetupMessageChangedSinceCheck, view.SetupNoteChanged},
		{proto.SetupMessageCodexApprove, view.SetupNoteApproveCodex},
		{proto.SetupMessageCodexOff, view.SetupNoteTurnedOffCodex},
		{proto.SetupMessageCodexUnknown, view.SetupNoteUnconfirmedCodex},
		{proto.SetupMessageCodexHooksOff, view.SetupNoteCodexHooksOff},
		{proto.SetupMessageCodexTopLevel, view.SetupNoteCodexHooksUnknown},
		{proto.SetupMessageCodexHookType, view.SetupNoteCodexHooksUnknown},
		{proto.SetupMessageCodexNotify, view.SetupNoteCodexNotify},
		{proto.SetupMessagePiConflict, view.SetupNotePiExtension},
		{proto.SetupMessageTmuxConflict, view.SetupNoteTmuxConflict},
		{proto.SetupMessageTmuxMissing, view.SetupNoteTmuxMissing},
		{proto.SetupMessageTmuxTooOld, view.SetupNoteTmuxOld},
		{proto.SetupMessageTooManyChanges, view.SetupNoteTooMany},
		{proto.SetupMessageClaudeOTelConflict, view.SetupNoteClaudeOTel},
		{proto.SetupMessageCodexOTelConflict, view.SetupNoteCodexOTel},
		{proto.SetupMessageAlreadyConfigured, view.SetupNoteNone},
	} {
		if got := setupFileModel(proto.SetupTarget{Message: tc.message}, ""); got.Note != tc.note {
			t.Fatal(tc.message, got.Note)
		}
	}
	if setupFileModel(proto.SetupTarget{Message: "private sentinel"}, "").Note != view.SetupNoteNone {
		t.Fatal("unknown message exposed")
	}
}

func TestSetupDisplaySanitizesWithoutChangingSavedDigest(t *testing.T) {
	const dirty = "private\x00\x1b\u202e\u2067 sentinel"
	target := proto.SetupTarget{Agent: proto.AgentClaude, Kind: proto.SetupHooks, Path: "/home/u/" + dirty, Resolved: "/home/u/" + dirty, Status: proto.SetupMissing, Message: dirty,
		Add: []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 3, Pointer: "/hooks/" + dirty, Text: "{\n\t  \"owned\": \"" + dirty + "\"\n}\n"}}, Remove: []proto.SetupChange{{Op: proto.SetupOpRmdir, Path: "/home/u/" + dirty}}}
	before := proto.SetupDigest(target.Add)
	m := setupFileModel(target, "/home/u")
	for _, value := range []string{m.Path, m.Resolved, m.Add[0].Pointer, m.Add[0].Text, m.Remove[0].Path} {
		for _, r := range value {
			if unicode.IsControl(r) && r != '\n' && r != '\t' || r == '\u202e' || r == '\u2067' {
				t.Fatal("unsafe display character retained")
			}
		}
	}
	if m.Note != view.SetupNoteNone || strings.Contains(fmt.Sprintf("%+v", m), dirty) || !strings.Contains(m.Add[0].Text, "\n\t  ") || proto.SetupDigest(target.Add) != before {
		t.Fatal("message leaked, layout lost, or raw digest changed")
	}
	expanded := setupFileModel(proto.SetupTarget{Add: []proto.SetupChange{{Text: strings.Repeat("\x00", proto.SetupMaxText)}}}, "")
	if len(expanded.Add[0].Text) > proto.SetupMaxText || strings.ContainsRune(expanded.Add[0].Text, 0) {
		t.Fatal("code sanitization expansion escaped the bound")
	}
	long := strings.Repeat("x", setupDisplayLimit+100)
	f := setupFileModel(proto.SetupTarget{Path: long, Add: []proto.SetupChange{{Pointer: long, Text: strings.Repeat("x", proto.SetupMaxText+1)}}}, "")
	if len([]rune(f.Path)) > setupDisplayLimit || len([]rune(f.Add[0].Pointer)) > setupDisplayLimit || len(f.Add[0].Text) > proto.SetupMaxText {
		t.Fatal("display bounds not enforced")
	}
}

func TestSetupActionsUseSavedDirectionalExpectations(t *testing.T) {
	for _, action := range []view.Action{
		{Kind: view.DoSetupPath}, {Kind: view.DoSetupPathRemove}, {Kind: view.DoSetupTmux}, {Kind: view.DoSetupTmuxRemove},
		{Kind: view.DoSetupAgent, Agent: proto.AgentClaude}, {Kind: view.DoSetupAgentRemove, Agent: proto.AgentClaude},
		{Kind: view.DoSetupStatusline, Agent: proto.AgentClaude}, {Kind: view.DoSetupStatuslineRemove, Agent: proto.AgentClaude},
		{Kind: view.DoSetupStatusline, Agent: proto.AgentAgy}, {Kind: view.DoSetupStatuslineRemove, Agent: proto.AgentAgy},
		{Kind: view.DoSetupPlugin, Agent: proto.AgentClaude}, {Kind: view.DoSetupPluginRemove, Agent: proto.AgentClaude},
		{Kind: view.DoSetupOTel, Agent: proto.AgentClaude}, {Kind: view.DoSetupOTelRemove, Agent: proto.AgentClaude},
		{Kind: view.DoSetupOTel, Agent: proto.AgentCodex}, {Kind: view.DoSetupOTelRemove, Agent: proto.AgentCodex},
	} {
		t.Run(fmt.Sprint(action.Kind), func(t *testing.T) {
			a, p, c := readySetup(t)
			a.history = []proto.AgentSession{{Agent: proto.AgentClaude, Root: "/home/u/claude=work"}}
			var calls []deploy.SetupOptions
			entered, release := make(chan struct{}), make(chan struct{})
			a.o.SetupExec = func(ctx context.Context, _ *ssh.Client, _ string, o deploy.SetupOptions) (proto.SetupReport, error) {
				calls = append(calls, o)
				if !o.Check {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return proto.SetupReport{}, ctx.Err()
					}
				}
				// The keys targets have nothing to do here, so that enabling
				// is one run (TestSetupAgentWritesKeysInASecondRun has both).
				r := setupPreviewFixture(o)
				for i := range r.Targets {
					if r.Targets[i].Kind == proto.SetupKeys && o.Check {
						r.Targets[i].Status, r.Targets[i].Action, r.Targets[i].Message = proto.SetupOK, proto.SetupNone, proto.SetupMessageConfigured
						r.Targets[i].Add, r.Targets[i].Remove = []proto.SetupChange{}, []proto.SetupChange{}
					}
				}
				return r, nil
			}
			a.setupHello(c, "/home/u", true)
			until(t, p.drain, func() bool { return !a.m.Setup.Busy })
			before := *a.setup.report
			if len(a.m.Setup.Plugin.Targets) == 0 || slices.ContainsFunc(a.m.Setup.Plugin.Targets, func(tg view.SetupTarget) bool { return tg.Kind != proto.SetupPlugin }) ||
				slices.ContainsFunc(a.m.Setup.Agent.Targets, func(tg view.SetupTarget) bool { return tg.Kind == proto.SetupPlugin }) {
				t.Fatal("plugin targets mixed with another setup item")
			}
			if len(a.m.Setup.OTel.Targets) == 0 || slices.ContainsFunc(a.m.Setup.OTel.Targets, func(tg view.SetupTarget) bool {
				return tg.Kind != proto.SetupOTel || len(tg.Add) == 0 || !strings.Contains(tg.Add[0].Text, proto.SetupOTelTokenPlaceholder)
			}) || slices.ContainsFunc(a.m.Setup.Agent.Targets, func(tg view.SetupTarget) bool { return tg.Kind == proto.SetupOTel }) {
				t.Fatal("OTel targets or placeholder missing from the OTel item")
			}
			if len(a.m.Setup.Statusline.Targets) == 0 || slices.ContainsFunc(a.m.Setup.Statusline.Targets, func(tg view.SetupTarget) bool { return tg.Kind != proto.SetupStatusline }) ||
				slices.ContainsFunc(a.m.Setup.Agent.Targets, func(tg view.SetupTarget) bool { return tg.Kind == proto.SetupStatusline }) ||
				a.m.Setup.Statusline.Targets[0].Add[0].Suffix != proto.ClaudeStatuslineSuffix {
				t.Fatal("status line targets not apart from the agent's", a.m.Setup.Statusline.Targets)
			}
			a.do(action)
			<-entered
			if !a.m.Setup.Busy || a.m.Setup.Run != (view.SetupRun{Kind: action.Kind, Agent: action.Agent}) {
				t.Fatal("missing busy/run state")
			}
			var state view.SetupState
			switch action.Kind {
			case view.DoSetupPath, view.DoSetupPathRemove:
				state = a.m.Setup.Path.State
			case view.DoSetupTmux, view.DoSetupTmuxRemove:
				state = a.m.Setup.Tmux.State
			case view.DoSetupStatusline, view.DoSetupStatuslineRemove:
				state = a.m.Setup.Statusline.State
			case view.DoSetupPlugin, view.DoSetupPluginRemove:
				state = a.m.Setup.Plugin.State
			case view.DoSetupOTel, view.DoSetupOTelRemove:
				state = a.m.Setup.OTel.State
			default:
				state = a.m.Setup.Agent.State
			}
			if state != view.SetupApplying {
				t.Fatal(state)
			}
			for _, other := range []view.Action{{Kind: view.DoSetupPath}, {Kind: view.DoSetupTmuxRemove}, {Kind: view.DoSetupAgent, Agent: proto.AgentCodex}, {Kind: view.DoSetupRecheck}} {
				a.do(other)
			}
			a.deployHelper(c)
			close(release)
			until(t, p.drain, func() bool { return !a.m.Setup.Busy })
			if len(calls) != 3 || !reflect.DeepEqual(calls[0], calls[2]) {
				t.Fatal("mutation was not followed by one full check", calls)
			}
			got := calls[1]
			remove := action.Kind == view.DoSetupPathRemove || action.Kind == view.DoSetupTmuxRemove || action.Kind == view.DoSetupAgentRemove || action.Kind == view.DoSetupStatuslineRemove || action.Kind == view.DoSetupPluginRemove || action.Kind == view.DoSetupOTelRemove
			statusline := action.Kind == view.DoSetupStatusline || action.Kind == view.DoSetupStatuslineRemove
			plugin := action.Kind == view.DoSetupPlugin || action.Kind == view.DoSetupPluginRemove
			otel := action.Kind == view.DoSetupOTel || action.Kind == view.DoSetupOTelRemove
			if got.Check || got.Remove != remove || got.Statusline != statusline || got.Plugin != plugin || got.OTel != otel || !calls[0].Statusline || !calls[0].Plugin || !calls[0].OTel {
				t.Fatal(got)
			}
			if otel && (!slices.Equal(got.Agents, []string{action.Agent}) || !slices.Equal(got.Dirs[action.Agent], calls[0].Dirs[action.Agent]) || got.Keys || got.Path || got.Tmux) {
				t.Fatal("OTel write was not restricted to the selected agent and optional target", got)
			}
			expected := map[string]string{}
			for _, target := range before.Targets {
				if target.Kind != proto.SetupDirectory && setupPhaseTarget(target, action, false) {
					changes := target.Add
					if remove {
						changes = target.Remove
					}
					expected[target.Path] = proto.SetupDigest(changes)
				}
			}
			if !reflect.DeepEqual(got.Expect, expected) {
				t.Fatal("expected raw paths and selected-direction digests", got.Expect, expected)
			}
			// The hooks and the status line share settings.json: each action
			// binds its own target's changes to the path, never the other's.
			if action.Agent == proto.AgentClaude {
				want := proto.SetupHooks
				if otel {
					want = proto.SetupOTel
				} else if plugin {
					want = proto.SetupPlugin
				} else if statusline {
					want = proto.SetupStatusline
				}
				n := 0
				for _, target := range before.Targets {
					if target.Agent != proto.AgentClaude || target.Kind != want {
						continue
					}
					changes := target.Add
					if remove {
						changes = target.Remove
					}
					if got.Expect[target.Path] != proto.SetupDigest(changes) {
						t.Fatal("settings.json bound to the other target's changes", target.Path)
					}
					n++
				}
				if n == 0 {
					t.Fatal("no", want, "target in the check")
				}
			}
			for name := range got.Expect {
				if !path.IsAbs(name) {
					t.Fatal("display path used for expectation")
				}
			}
			switch action.Kind {
			case view.DoSetupPath, view.DoSetupPathRemove:
				if !got.Path || !got.NoAgents || got.Tmux || len(got.Dirs) > 0 || len(got.Agents) > 0 {
					t.Fatal(got)
				}
			case view.DoSetupTmux, view.DoSetupTmuxRemove:
				if !got.Tmux || !got.NoAgents || got.Path || len(got.Dirs) > 0 || len(got.Agents) > 0 {
					t.Fatal(got)
				}
			default:
				if got.NoAgents || got.Path || got.Tmux || !slices.Equal(got.Agents, []string{action.Agent}) || len(got.Dirs) != 1 || !slices.Equal(got.Dirs[action.Agent], calls[0].Dirs[action.Agent]) {
					t.Fatal(got)
				}
			}
			if a.m.Setup.Run != (view.SetupRun{}) {
				t.Fatal("run state did not clear")
			}
		})
	}
}

func TestSetupNoChangesNoReportAndKeepOnlyDoNotExecute(t *testing.T) {
	a, p, c := readySetup(t)
	var calls int
	a.o.SetupExec = func(ctx context.Context, client *ssh.Client, helper string, o deploy.SetupOptions) (proto.SetupReport, error) {
		calls++
		r := setupPreviewFixture(o)
		for i := range r.Targets {
			target := &r.Targets[i]
			target.Status, target.Action = proto.SetupOK, proto.SetupNone
			target.Add = []proto.SetupChange{}
			target.Remove = []proto.SetupChange{{Op: proto.SetupOpKeep, Reason: proto.SetupKeepSymlink}}
		}
		return r, nil
	}
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	for _, action := range []view.Action{{Kind: view.DoSetupPath}, {Kind: view.DoSetupPathRemove}, {Kind: view.DoSetupTmux}, {Kind: view.DoSetupTmuxRemove}, {Kind: view.DoSetupAgent, Agent: proto.AgentClaude}, {Kind: view.DoSetupAgentRemove, Agent: proto.AgentClaude}} {
		a.do(action)
	}
	if calls != 1 || a.m.Setup.Busy {
		t.Fatal("no-op or keep-only target executed")
	}
	a.setup.report = nil
	a.m.Setup.Agent.NeedsAction = true
	a.do(view.Action{Kind: view.DoSetupAgent, Agent: proto.AgentClaude})
	if calls != 1 || a.m.Setup.Busy {
		t.Fatal("executed without a saved preview")
	}
}

func TestSetupStaleRechecksAndClearsOnNextWork(t *testing.T) {
	a, p, c := readySetup(t)
	mutations := 0
	var calls []deploy.SetupOptions
	a.o.SetupExec = func(_ context.Context, _ *ssh.Client, _ string, o deploy.SetupOptions) (proto.SetupReport, error) {
		calls = append(calls, o)
		r := setupPreviewFixture(o)
		if !o.Check {
			mutations++
			for i := range r.Targets {
				target := &r.Targets[i]
				target.Changed = false
				target.Action = proto.SetupNone
				target.Add = []proto.SetupChange{}
				if mutations == 1 {
					target.Status = proto.SetupConflict
					target.Message = proto.SetupMessageChangedSinceCheck
				}
			}
		}
		return r, nil
	}
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	a.do(view.Action{Kind: view.DoSetupPath})
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if !a.m.Setup.Stale || len(calls) != 3 || !calls[2].Check || a.setup.report == nil {
		t.Fatal("stale result did not recheck and retain a new preview")
	}
	a.do(view.Action{Kind: view.DoSetupPath})
	if a.m.Setup.Stale {
		t.Fatal("next mutation did not clear stale immediately")
	}
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	a.m.Setup.Stale = true
	a.do(view.Action{Kind: view.DoSetupRecheck})
	if a.m.Setup.Stale {
		t.Fatal("next check did not clear stale immediately")
	}
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
}

func TestSetupWriteFailureSurvivesSuccessfulCheck(t *testing.T) {
	for _, action := range []view.Action{{Kind: view.DoSetupPath}, {Kind: view.DoSetupTmuxRemove}, {Kind: view.DoSetupAgent, Agent: proto.AgentClaude}} {
		for _, failure := range []string{"exec", "report", "target"} {
			t.Run(fmt.Sprint(action.Kind)+failure, func(t *testing.T) {
				a, p, c := readySetup(t)
				a.o.SetupExec = func(_ context.Context, _ *ssh.Client, _ string, o deploy.SetupOptions) (proto.SetupReport, error) {
					r := setupPreviewFixture(o)
					if !o.Check {
						switch failure {
						case "exec":
							return proto.SetupReport{}, errors.New("private sentinel")
						case "report":
							return proto.SetupReport{}, nil
						case "target":
							r.Targets[0].Status = proto.SetupError
							r.Targets[0].Message = "private sentinel"
						}
					}
					return r, nil
				}
				a.setupHello(c, "/home/u", true)
				until(t, p.drain, func() bool { return !a.m.Setup.Busy })
				a.do(action)
				until(t, p.drain, func() bool { return !a.m.Setup.Busy })
				want := view.SetupFailureConfiguration
				if failure == "exec" {
					want = view.SetupFailureIO
				} else if failure == "report" {
					want = view.SetupFailureReport
				}
				var item view.SetupItem
				switch action.Kind {
				case view.DoSetupPath:
					item = a.m.Setup.Path.SetupItem
					if a.m.Setup.Tmux.State != view.SetupPending {
						t.Fatal("failure crossed items")
					}
				case view.DoSetupTmuxRemove:
					item = a.m.Setup.Tmux.SetupItem
					if a.m.Setup.Path.State != view.SetupPending {
						t.Fatal("failure crossed items")
					}
				default:
					item = a.m.Setup.Agent.SetupItem
					for _, target := range a.m.Setup.Agent.Targets {
						if target.Agent == action.Agent && target.State != view.SetupFailed {
							t.Fatal("agent file did not show failure")
						}
						if target.Agent != action.Agent && target.State == view.SetupFailed {
							t.Fatal("failure crossed agents")
						}
					}
				}
				if item.State != view.SetupFailed || item.Failure != want || strings.Contains(fmt.Sprintf("%+v", a.m.Setup), "sentinel") {
					t.Fatal(item)
				}
			})
		}
	}
}

func TestSetupWrittenFlagsAndUnavailableTmuxRemoval(t *testing.T) {
	a, p, c := readySetup(t)
	var mu sync.Mutex
	var checks int
	a.o.SetupExec = func(_ context.Context, _ *ssh.Client, _ string, o deploy.SetupOptions) (proto.SetupReport, error) {
		if o.Check {
			mu.Lock()
			checks++
			mu.Unlock()
		}
		return setupPreviewFixture(o), nil
	}
	a.setupHello(c, "/home/u", false)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if got := a.m.Setup.Tmux; got.State != view.SetupUnavailable || len(got.Files) != 2 || !got.Files[0].Removable() {
		t.Fatal("hello without tmux lost removal previews", got)
	}
	for _, action := range []view.Action{{Kind: view.DoSetupPath}, {Kind: view.DoSetupPathRemove}, {Kind: view.DoSetupTmux}, {Kind: view.DoSetupTmuxRemove}} {
		a.do(action)
		until(t, p.drain, func() bool { return !a.m.Setup.Busy })
		switch action.Kind {
		case view.DoSetupPath:
			if !a.m.Setup.Path.Added {
				t.Fatal("PATH write not remembered")
			}
		case view.DoSetupPathRemove:
			if a.m.Setup.Path.Added {
				t.Fatal("PATH removal retained Added")
			}
		case view.DoSetupTmux:
			if !a.m.Setup.Tmux.Written {
				t.Fatal("tmux write not remembered")
			}
		case view.DoSetupTmuxRemove:
			if a.m.Setup.Tmux.Written {
				t.Fatal("tmux removal retained Written")
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if checks != 5 {
		t.Fatal("missing follow-up checks", checks)
	}
}

// With tmux unusable and no main file, the first tmux target has no path. The
// block found in another candidate can still be removed; the pathless target
// is not bound, since an empty path would make the request invalid.
func TestSetupTmuxRemovalSkipsPathlessTarget(t *testing.T) {
	a, p, c := readySetup(t)
	var mu sync.Mutex
	var removal *deploy.SetupOptions
	a.o.SetupExec = func(_ context.Context, _ *ssh.Client, _ string, o deploy.SetupOptions) (proto.SetupReport, error) {
		r := setupPreviewFixture(o)
		if o.Check {
			for i, t := range r.Targets {
				if t.Kind == proto.SetupTmux && t.Path == "/home/u/.tmux.conf" {
					stopped := false
					r.Targets[i] = proto.SetupTarget{Kind: proto.SetupTmux, Status: proto.SetupSkipped, Action: proto.SetupNone, Message: proto.SetupMessageTmuxMissing, Running: &stopped, Options: []string{}, Add: []proto.SetupChange{}, Remove: []proto.SetupChange{}}
				}
			}
		} else {
			mu.Lock()
			removal = &o
			mu.Unlock()
		}
		return r, nil
	}
	a.setupHello(c, "/home/u", false)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	a.do(view.Action{Kind: view.DoSetupTmuxRemove})
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	mu.Lock()
	defer mu.Unlock()
	if removal == nil || !removal.Remove {
		t.Fatal("removal not executed")
	}
	if _, ok := removal.Expect[""]; ok || len(removal.Expect) != 1 || removal.Expect["/home/u/.config/tmux/tmux.conf"] == "" {
		t.Fatal("unexpected expectations", removal.Expect)
	}
}

// TestSetupAgentWritesKeysInASecondRun: enabling an agent writes its keys
// targets in a run of their own, by a check taken after the rest is written
// (Codex's notify and chords share config.toml), and not after a failure.
func TestSetupAgentWritesKeysInASecondRun(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprint(kind, fail), func(t *testing.T) {
				a, p, c := readySetup(t)
				var mu sync.Mutex
				var calls []deploy.SetupOptions
				a.o.SetupExec = func(_ context.Context, _ *ssh.Client, _ string, o deploy.SetupOptions) (proto.SetupReport, error) {
					mu.Lock()
					calls = append(calls, o)
					mu.Unlock()
					if fail && !o.Check {
						return proto.SetupReport{}, errors.New("write failed")
					}
					return setupPreviewFixture(o), nil
				}
				a.setupHello(c, "/home/u", true)
				until(t, p.drain, func() bool { return !a.m.Setup.Busy })
				before := *a.setup.report
				if !calls[0].Keys || !slices.ContainsFunc(a.m.Setup.Agent.Targets, func(tg view.SetupTarget) bool { return tg.Agent == kind && tg.Kind == proto.SetupKeys }) {
					t.Fatal("the check did not ask for the keys targets or they are not the agent's", calls[0])
				}
				a.do(view.Action{Kind: view.DoSetupAgent, Agent: kind})
				until(t, p.drain, func() bool { return !a.m.Setup.Busy })
				mu.Lock()
				defer mu.Unlock()
				want := 5
				if fail {
					want = 3
				}
				if len(calls) != want || !reflect.DeepEqual(calls[0], calls[2]) || calls[1].Keys {
					t.Fatal("runs", calls)
				}
				expect := func(keys bool) map[string]string {
					m := map[string]string{}
					for _, target := range before.Targets {
						if target.Kind != proto.SetupDirectory && setupPhaseTarget(target, view.Action{Kind: view.DoSetupAgent, Agent: kind}, keys) {
							if target.Agent != kind || (target.Kind == proto.SetupKeys) != keys {
								t.Fatal("phase took another target", target.Agent, target.Kind)
							}
							m[target.Path] = proto.SetupDigest(target.Add)
						}
					}
					return m
				}
				if !reflect.DeepEqual(calls[1].Expect, expect(false)) {
					t.Fatal("first run", calls[1].Expect)
				}
				if fail {
					return
				}
				keys := calls[3]
				if keys.Check || !keys.Keys || keys.Remove || !slices.Equal(keys.Agents, []string{kind}) || !reflect.DeepEqual(keys.Expect, expect(true)) || len(keys.Expect) == 0 || !reflect.DeepEqual(calls[0], calls[4]) {
					t.Fatal("keys run", keys)
				}
			})
		}
	}
}
