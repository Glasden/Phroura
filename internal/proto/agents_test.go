package proto

import (
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestHookStateCapabilities(t *testing.T) {
	for _, spec := range Agents {
		want := spec.Kind == AgentCodex || spec.Kind == AgentPi
		if spec.HookState != want || spec.HookState && !spec.Hooks {
			t.Errorf("%s: HookState=%v, Hooks=%v", spec.Kind, spec.HookState, spec.Hooks)
		}
	}
}

func TestAgentSpecs(t *testing.T) {
	seen := make(map[string]bool)
	var kinds, sessionKinds, setupKinds []string
	for _, s := range Agents {
		if s.HookState && !s.Hooks {
			t.Errorf("%s: HookState requires Hooks", s.Kind)
		}
		kinds = append(kinds, s.Kind)
		if !ValidAgentKind(s.Kind) || seen[s.Kind] || s.Kind == AgentOther {
			t.Errorf("invalid or duplicate registered kind %q", s.Kind)
		}
		seen[s.Kind] = true
		if got, ok := LookupAgent(s.Kind); !ok || !reflect.DeepEqual(got, s) {
			t.Errorf("LookupAgent(%q) = %+v, %v", s.Kind, got, ok)
		}
		if !KnownAgent(s.Kind) || ShownAgentKind(s.Kind) != s.Kind || SessionAgent(s.Kind) != s.Sessions {
			t.Errorf("inconsistent queries for %q", s.Kind)
		}
		if s.Sessions {
			sessionKinds = append(sessionKinds, s.Kind)
			if len(s.DefaultRoots) == 0 {
				t.Errorf("%s has no default session roots", s.Kind)
			}
			for _, root := range s.DefaultRoots {
				if !ValidSessionRoot(root) {
					t.Errorf("%s has invalid default root %q", s.Kind, root)
				}
			}
		}
		files := make(map[string]bool)
		for i, f := range s.SetupFiles {
			if got := LookupSetupFile(s.Kind, f.Kind); got != f {
				t.Errorf("LookupSetupFile(%q, %q) = %+v, want %+v", s.Kind, f.Kind, got, f)
			}
			otel := f.Kind == SetupOTel && (s.Kind == AgentClaude || s.Kind == AgentCodex)
			allowed := f.Kind == SetupHooks || f.Kind == SetupDocs ||
				s.Kind == AgentCodex && (f.Kind == SetupNotify || f.Kind == SetupRules) ||
				f.Kind == SetupStatusline && s.Statusline.Command != "" ||
				f.Kind == SetupPlugin && s.Kind == AgentClaude ||
				f.Kind == SetupKeys && s.ChatSteer || otel
			optional := f.Kind == SetupStatusline || f.Kind == SetupPlugin || f.Kind == SetupKeys || otel
			if files[f.Kind] || !allowed || f.Optional != optional {
				t.Errorf("%s has invalid or duplicate setup target kind %q", s.Kind, f.Kind)
			}
			if otel && (i == 0 || s.SetupFiles[i-1].Kind != SetupKeys || i != len(s.SetupFiles)-1) {
				t.Errorf("%s must report OTel last, after keys", s.Kind)
			}
			files[f.Kind] = true
			if f.Name == "" || path.IsAbs(f.Name) || strings.Contains(f.Name, "\\") || slices.Contains(strings.Split(f.Name, "/"), "..") {
				t.Errorf("%s has invalid relative setup path %q", s.Kind, f.Name)
			}
			if name, ok := s.SetupFileOf(f.Kind); !ok || name != f.Name {
				t.Errorf("%s.SetupFileOf(%q) = %q, %v", s.Kind, f.Kind, name, ok)
			}
		}
		if files[SetupOTel] != (s.Kind == AgentClaude || s.Kind == AgentCodex) {
			t.Errorf("%s: unexpected OTel setup support %t", s.Kind, files[SetupOTel])
		}
		if len(s.SetupFiles) > 0 {
			setupKinds = append(setupKinds, s.Kind)
			if s.SetupMaxDirs < 1 || s.SetupDefault == "" {
				t.Errorf("%s has no setup directory limit or default", s.Kind)
			}
		}
		if (s.ChatSteer && !s.ChatSteerDefaultKey) != slices.ContainsFunc(s.SetupFiles, func(f SetupFile) bool { return f.Kind == SetupKeys }) || s.ChatSteer && !s.ChatSend ||
			(s.ChatSteerTurn || s.ChatSendNow || s.ChatWithdraw || s.ChatQueueScreen || s.ChatSteerDefaultKey) && !s.ChatSteer {
			t.Errorf("%s declares sending while running without its chords or a send", s.Kind)
		}
		if s.ChatModelRoles && (!s.ChatModelLive || len(s.ChatEfforts) == 0 || s.ChatAPI) {
			t.Errorf("%s declares model roles without a live picker or levels", s.Kind)
		}
		if s.ChatBeforeRecord && (!s.Chat || !s.ChatSend) {
			t.Errorf("%s offers a Chat before its record with no Chat to send from", s.Kind)
		}
		if (s.ChatImageWait || s.ChatAttachmentsNeedText) && !s.ChatAttachments {
			t.Errorf("%s says how it takes attachments with no attachments", s.Kind)
		}
		if name, ok := s.SetupFileOf("unknown"); ok || name != "" {
			t.Errorf("%s.SetupFileOf(unknown) = %q, %v", s.Kind, name, ok)
		}
	}
	if !slices.Equal(kinds, []string{AgentClaude, AgentCodex, AgentGemini, AgentPi, AgentAgy, AgentOpenCode}) {
		t.Errorf("registered kinds = %v", kinds)
	}
	if !slices.Equal(SessionAgents, sessionKinds) || !slices.Equal(SessionAgents, []string{AgentClaude, AgentCodex, AgentPi, AgentAgy}) {
		t.Errorf("session kinds = %v, specifications = %v", SessionAgents, sessionKinds)
	}
	if want := map[string][]string{AgentClaude: {"~/.claude"}, AgentCodex: {"~/.codex"}, AgentPi: {"~/.pi/agent"}, AgentAgy: {"~/.gemini"}}; !reflect.DeepEqual(DefaultSessionRoots, want) {
		t.Errorf("default session roots = %v, want %v", DefaultSessionRoots, want)
	}
	var gotSetupKinds []string
	for _, s := range SetupAgents() {
		gotSetupKinds = append(gotSetupKinds, s.Kind)
		if want, ok := LookupAgent(s.Kind); !ok || !reflect.DeepEqual(s, want) {
			t.Errorf("setup specification differs for %q", s.Kind)
		}
	}
	if !slices.Equal(gotSetupKinds, setupKinds) || !slices.Equal(gotSetupKinds, []string{AgentClaude, AgentCodex, AgentPi, AgentAgy, AgentOpenCode}) {
		t.Errorf("setup kinds = %v, specifications = %v", gotSetupKinds, setupKinds)
	}
	for _, kind := range []string{"", AgentOther, "cursor", "Claude", "bad kind"} {
		if s, ok := LookupAgent(kind); ok || !reflect.DeepEqual(s, AgentSpec{}) {
			t.Errorf("LookupAgent(%q) = %+v, %v", kind, s, ok)
		}
		if KnownAgent(kind) || SessionAgent(kind) || ShownAgentKind(kind) != AgentOther {
			t.Errorf("unregistered kind %q accepted", kind)
		}
	}
	for _, kind := range []string{"a", "a0-", "cursor", AgentOther, strings.Repeat("a", MaxAgentKindLen)} {
		if !ValidAgentKind(kind) {
			t.Errorf("valid kind %q rejected", kind)
		}
	}
	for _, kind := range []string{"", "0a", "-a", "A", "aB", "a_b", "a.b", "a/b", "a\n", "a\x00", "a中", strings.Repeat("a", MaxAgentKindLen+1)} {
		if ValidAgentKind(kind) {
			t.Errorf("invalid kind %q accepted", kind)
		}
	}
}

func TestAgentTranscriptRoot(t *testing.T) {
	for _, tc := range []struct {
		agent, record, root string
	}{
		{AgentClaude, "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "/home/u/.claude"},
		{AgentClaude, "/home/u/.claude/projects/-home-u-proj/subagents/8f3c2a.jsonl", ""},
		{AgentCodex, "/home/u/.codex/sessions/2026/11/09/rollout-id.jsonl", "/home/u/.codex"},
		{AgentCodex, "/custom root/sessions/profile/sessions/2026/11/09/rollout-id.jsonl", "/custom root/sessions/profile"},
		{AgentCodex, "/custom/sessions/2026/11/9/rollout-id.jsonl", ""},
		{AgentCodex, "/custom/archived_sessions/rollout-id.jsonl", ""},
		{AgentCodex, "/custom/../elsewhere/sessions/2026/11/09/rollout-id.jsonl", ""},
		{AgentCodex, "/sessions/2026/11/09/rollout-id.jsonl", ""},
		{AgentPi, "/home/u/.pi/agent/sessions/project/8f3c2a.jsonl", "/home/u/.pi/agent"},
		{AgentPi, "/home/u/.pi/agent/sessions/project/.jsonl", ""},
		{AgentGemini, "/home/u/.codex/sessions/2026/11/09/rollout-id.jsonl", ""},
	} {
		spec, _ := LookupAgent(tc.agent)
		if got := spec.TranscriptRoot(tc.record); got != tc.root {
			t.Errorf("%s TranscriptRoot(%q) = %q, want %q", tc.agent, tc.record, got, tc.root)
		}
	}
}

func TestAgentRecordID(t *testing.T) {
	for _, tc := range []struct {
		kind, record, id string
	}{
		{AgentClaude, "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "8f3c2a.jsonl"},
		{AgentClaude, "/linked/config/projects/another-project/8f3c2a.jsonl", "8f3c2a.jsonl"},
		{AgentCodex, "/home/u/.codex/sessions/2026/11/09/rollout-id.jsonl", "rollout-id.jsonl"},
		{AgentPi, "/home/u/.pi/agent/sessions/project/8f3c2a.jsonl", "8f3c2a.jsonl"},
		{AgentClaude, "/home/u/.claude/projects/project/subagents/8f3c2a.jsonl", ""},
		{AgentCodex, "/custom/archived_sessions/rollout-id.jsonl", ""},
		{AgentPi, "/custom/sessions/project/.jsonl", ""},
		{AgentClaude, "/custom/../elsewhere/projects/project/8f3c2a.jsonl", ""},
		{AgentClaude, "relative/projects/project/8f3c2a.jsonl", ""},
		{AgentClaude, "", ""},
		{AgentGemini, "/home/u/.claude/projects/project/8f3c2a.jsonl", ""},
		{"unknown", "/home/u/.claude/projects/project/8f3c2a.jsonl", ""},
	} {
		spec, _ := LookupAgent(tc.kind)
		if got := spec.RecordID(tc.record); got != tc.id {
			t.Errorf("%s RecordID(%q) = %q, want %q", tc.kind, tc.record, got, tc.id)
		}
	}
}

func TestSetupFileShapes(t *testing.T) {
	for _, agent := range []string{AgentClaude, AgentCodex, AgentGemini, AgentPi, AgentOther, "unknown", ""} {
		for _, kind := range []string{SetupHooks, SetupDocs, SetupNotify, SetupRules, SetupDirectory, SetupPath, SetupTmux, "unknown", ""} {
			file := LookupSetupFile(agent, kind)
			jsonFile := kind == SetupHooks && (agent == AgentClaude || agent == AgentCodex)
			ownFile := kind == SetupDocs || kind == SetupHooks && agent == AgentPi || kind == SetupRules && agent == AgentCodex
			folds := kind == SetupDocs || kind == SetupRules || agent == AgentPi && kind == SetupHooks
			if file.JSONPointers != jsonFile || (kind == SetupDocs || file.Owned) != ownFile || (kind == SetupDocs || kind == SetupRules || file.Owned) != folds {
				t.Errorf("%s/%s shape changes validation or folding: %+v", agent, kind, file)
			}
			if file.Name == "" && file != (SetupFile{}) {
				t.Errorf("%s/%s missing file did not return zero value: %+v", agent, kind, file)
			}
		}
	}
}

// Every kind states its delegation capabilities (ADR-0027), "none" included,
// and only with values core knows: a forgotten one must not pass as a choice.
func TestAgentDelegationCapabilities(t *testing.T) {
	for _, spec := range Agents {
		if spec.CoordinatorWait != WaitBackground && spec.CoordinatorWait != WaitPoll {
			t.Errorf("%s: CoordinatorWait %q, want %q or %q", spec.Kind, spec.CoordinatorWait, WaitBackground, WaitPoll)
		}
		i := spec.Interrupt
		for name, value := range map[string]string{"TUIKey": i.TUIKey, "TUIConfirm": i.TUIConfirm, "ExecSignal": i.ExecSignal, "ExecResult": i.ExecResult} {
			if value == "" {
				t.Errorf("%s: Interrupt.%s is not stated; write InterruptNone", spec.Kind, name)
			}
		}
		if i.TUIConfirm != InterruptNone && i.TUIConfirm != InterruptByHook && i.TUIConfirm != InterruptByTranscript {
			t.Errorf("%s: TUIConfirm %q", spec.Kind, i.TUIConfirm)
		}
		if i.ExecResult != InterruptNone && i.ExecResult != InterruptReadsAborted && i.ExecResult != InterruptReadsFailure {
			t.Errorf("%s: ExecResult %q", spec.Kind, i.ExecResult)
		}
		if i.TUIKey != InterruptNone && (!spec.Spawn || i.TUIConfirm == InterruptNone) {
			t.Errorf("%s: a TUI key needs tui mode and a way to confirm it", spec.Kind)
		}
		// S-stop has not passed for any harness: Esc exits Claude on its trust
		// dialog and cancels Codex's approval with the whole turn.
		if i.TUIKey != InterruptNone {
			t.Errorf("%s: TUIKey %q before spike S-stop passed (ADR-0027)", spec.Kind, i.TUIKey)
		}
	}
	if CoordinatorWaitOf("no-such-kind") != WaitPoll || CoordinatorWaitOf("") != WaitPoll {
		t.Error("an unknown kind must poll")
	}
}

// TestAgentChatEfforts: an agent's effort levels are protocol levels, and
// Codex's are those its chat.models know (§6.13).
func TestAgentChatEfforts(t *testing.T) {
	for _, spec := range Agents {
		for _, e := range spec.ChatEfforts {
			if !ValidChatEffort(e) || !ValidAgentChatEffort(spec.Kind, e) {
				t.Errorf("%s: %q", spec.Kind, e)
			}
		}
	}
	codex, _ := LookupAgent(AgentCodex)
	for _, e := range []string{ChatEffortNone, ChatEffortMinimal, ChatEffortLow, ChatEffortMedium, ChatEffortHigh, ChatEffortXHigh, ChatEffortMax, ChatEffortUltra, ChatEffortPersistent, ChatEffortAuto} {
		if slices.Contains(codex.ChatEfforts, e) != ValidCodexChatEffort(e) {
			t.Errorf("codex: %q", e)
		}
	}
}

// TestAgentChatSpeeds: an agent's speeds are those its chat.model can send
// (ADR-0103): Codex's are the tiers ValidCodexChatSpeed knows, flex never;
// one taking fast says fast and standard.
func TestAgentChatSpeeds(t *testing.T) {
	codex, _ := LookupAgent(AgentCodex)
	for _, s := range []string{ChatSpeedStandard, ChatSpeedPriority, ChatSpeedUltrafast, ChatSpeedFast, "flex", ""} {
		if slices.Contains(codex.ChatSpeeds, s) != ValidCodexChatSpeed(s) || ValidAgentChatSpeed(AgentCodex, s) != ValidCodexChatSpeed(s) {
			t.Errorf("codex: %q", s)
		}
	}
	for _, spec := range Agents {
		if spec.ChatModelSpeed && len(spec.ChatSpeeds) == 0 {
			t.Errorf("%s: takes speed without speeds", spec.Kind)
		}
		if spec.ChatModelFast && !(slices.Contains(spec.ChatSpeeds, ChatSpeedFast) && slices.Contains(spec.ChatSpeeds, ChatSpeedStandard)) {
			t.Errorf("%s: takes fast without fast and standard", spec.Kind)
		}
		if (spec.ChatModelFast || spec.ChatModelSpeed) && (!spec.ChatModel || spec.ChatModelLive) {
			t.Errorf("%s: speed fields need a record's model picker", spec.Kind)
		}
	}
}

// TestChatImagePath: the files a TUI attaches as images from a pasted path, by extension
// in any case: Claude's five (ADR-0042), and agy's eight (ADR-0063).
func TestChatImagePath(t *testing.T) {
	claude, _ := LookupAgent(AgentClaude)
	agy, _ := LookupAgent(AgentAgy)
	for p, want := range map[string][2]bool{
		"/u/a.png": {true, true}, "/u/a.PNG": {true, true}, "/u/a.jpg": {true, true}, "/u/a.jpeg": {true, true},
		"/u/a.gif": {true, true}, "/u/a.webp": {true, true}, "/u/a.bmp": {false, true}, "/u/a.TIFF": {false, true},
		"/u/a.svg": {false, true}, "/u/a.tif": {false, true}, "/u/a.heic": {false, false}, "/u/a.ico": {false, false}, "/u/a.txt": {false, false},
		"/u/png": {false, false}, "/u/a.png.txt": {false, false}, "/u/a": {false, false},
	} {
		if got := [2]bool{claude.ChatImagePath(p), agy.ChatImagePath(p)}; got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
	for _, s := range Agents {
		for _, name := range s.ChatImageNames {
			if name != strings.ToLower(name) || path.Ext("a"+name) != name {
				t.Errorf("%s image name %q", s.Kind, name)
			}
		}
	}
}

func TestAgyCoreSpec(t *testing.T) {
	spec, ok := LookupAgent(AgentAgy)
	if !ok || !spec.Hooks || !spec.Chat || !spec.Sessions || !spec.ChatSend || !spec.ChatComposer || !spec.Spawn || !spec.SpawnSystemInPrompt || spec.SetupEnv != "" || spec.SetupRequiredDir != "config" || spec.SetupMaxDirs != 1 || spec.SetupDefault != ".gemini" || spec.CoordinatorWait != WaitBackground || spec.Interrupt != NoInterrupt {
		t.Fatalf("core capabilities: %+v", spec)
	}
	if spec.ChatTerminalPrefixes != "/" || spec.ChatCompletionPrefixes != "@" || !spec.ChatTrailingBackslashSpace || !spec.ChatBeforeRecord || spec.ChatClear != "" ||
		!spec.ChatPrompt || !spec.ChatKeys || !spec.ChatFill || !spec.ChatInterrupt || !spec.SelfWaitingNotify || !spec.ChatInferInterrupt ||
		!spec.ChatAttachments || !spec.ChatImageWait || !spec.ChatAttachmentsNeedText {
		t.Fatal("unexpected chat sending capabilities")
	}
	const id = "aaaaaaa0-0000-4000-8000-000000000000"
	const suffix = "/antigravity-cli/brain/" + id + "/.system_generated/logs/transcript_full.jsonl"
	for _, root := range []string{"/home/u/.gemini", "/custom root"} {
		if spec.TranscriptRoot(root+suffix) != root || spec.RecordID(root+suffix) != "brain/"+id {
			t.Fatal("record identity", root)
		}
	}
	for _, record := range []string{"/home/u/.gemini/antigravity/brain/" + id + "/.system_generated/logs/transcript_full.jsonl", "/home/u/.gemini/antigravity-ide/brain/" + id + "/.system_generated/logs/transcript_full.jsonl", strings.ToUpper("/root" + suffix), "/root/../else" + suffix} {
		if spec.TranscriptRoot(record) != "" || spec.RecordID(record) != "" {
			t.Fatal("bad path accepted", record)
		}
	}
}

// TestChatSendHasAWay: the terminal sends from Chat by the agent's own service, by serve's
// keys (ADR-0098, ADR-0100), or by its extension, and interrupts by the first two; an agent
// that offers either with no way to do it would take the user's send and do nothing.
func TestChatSendHasAWay(t *testing.T) {
	for _, spec := range Agents {
		ways := 0
		for _, way := range []bool{spec.ChatAPI, spec.ChatSteer, spec.ChatDirectSend} {
			if way {
				ways++
			}
		}
		if spec.ChatSend && ways != 1 || !spec.ChatSend && ways != 0 {
			t.Errorf("%s: ChatSend %v with %d ways to send", spec.Kind, spec.ChatSend, ways)
		}
		if spec.ChatInterrupt && !spec.ChatAPI && !spec.ChatSteer {
			t.Errorf("%s: ChatInterrupt with no way to interrupt", spec.Kind)
		}
	}
}
