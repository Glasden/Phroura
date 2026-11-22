package helper

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestAgentAdaptersMatchSpecs(t *testing.T) {
	seen := make(map[string]bool)
	for _, a := range agentAdapters {
		kind := a.Kind()
		spec, ok := proto.LookupAgent(kind)
		if !ok || seen[kind] {
			t.Fatalf("unregistered or duplicate adapter %q", kind)
		}
		seen[kind] = true
		if got := lookupAdapter(kind); got != a {
			t.Errorf("lookupAdapter(%q) = %v, want %v", kind, got, a)
		}
		if _, hooks := a.(hookParser); hooks != spec.Hooks {
			t.Errorf("%s hook capability = %v, specification = %v", kind, hooks, spec.Hooks)
		}
		if _, sessions := a.(sessionReader); sessions != spec.Sessions {
			t.Errorf("%s session capability = %v, specification = %v", kind, sessions, spec.Sessions)
		}
		if _, chat := a.(chatReader); chat != (spec.Chat && !spec.ChatAPI) {
			t.Errorf("%s chat capability = %v, specification = %v", kind, chat, spec.Chat)
		}
		if _, tree := a.(chatBranchReader); tree != spec.ChatTree {
			t.Errorf("%s chat tree capability = %v, specification = %v", kind, tree, spec.ChatTree)
		}
		if _, direct := a.(chatDirectSender); direct != spec.ChatDirectSend {
			t.Errorf("%s direct send capability = %v, specification = %v", kind, direct, spec.ChatDirectSend)
		}
		if _, usage := a.(usageReader); usage != spec.Usage || spec.UsageRecords && !spec.Usage || spec.UsageRecords && !spec.Sessions {
			t.Errorf("%s usage capability = %v, specification = %v, records %v", kind, usage, spec.Usage, spec.UsageRecords)
		}
		if _, probe := a.(usageProber); probe != spec.UsageProbe {
			t.Errorf("%s usage probe capability = %v, specification = %v", kind, probe, spec.UsageProbe)
		}
		if (spec.ChatSend || spec.ChatPrompt || spec.ChatInterrupt) && !spec.Chat ||
			spec.ChatAttachments && !spec.ChatSend || spec.ChatModel && !(spec.ChatSend && (spec.ChatPrompt || spec.ChatModelCatalog)) ||
			spec.ChatModelCatalog && !spec.ChatModel || spec.ChatTree && !spec.Chat || spec.ChatDirectSend && !spec.ChatSend ||
			spec.ChatSearch && (!spec.Chat || !spec.Sessions || spec.ChatTree) {
			t.Errorf("%s has inconsistent chat capabilities", kind)
		}
		if _, catalog := a.(chatModelCatalog); catalog != (spec.ChatModelCatalog && !spec.ChatModelLive) {
			t.Errorf("%s chat model catalog capability = %v, specification = %v", kind, catalog, spec.ChatModelCatalog)
		}
		if _, live := a.(liveChatPicker); live != spec.ChatModelLive {
			t.Errorf("%s live model picker capability = %v, specification = %v", kind, live, spec.ChatModelLive)
		}
		if _, prompts := a.(promptLocator); prompts != spec.ChatPrompt {
			t.Errorf("%s prompt capability = %v, specification = %v", kind, prompts, spec.ChatPrompt)
		}
		if _, fill := a.(promptFillReader); fill != spec.ChatFill {
			t.Errorf("%s prompt fill capability = %v, specification = %v", kind, fill, spec.ChatFill)
		}
		if _, chips := a.(chatImageChips); chips != spec.ChatImageWait {
			t.Errorf("%s image placeholder capability = %v, specification = %v", kind, chips, spec.ChatImageWait)
		}
		if _, composer := a.(chatComposer); composer && !spec.ChatSend {
			t.Errorf("%s checks its composer without chat sending", kind)
		} else if composer != spec.ChatComposer {
			t.Errorf("%s composer capability = %v, specification = %v", kind, composer, spec.ChatComposer)
		}
		_, launches := a.(spawnLauncher)
		_, reports := a.(turnReporter)
		if launches != spec.Spawn || reports != spec.Spawn {
			t.Errorf("%s spawn capabilities = %v/%v, specification = %v", kind, launches, reports, spec.Spawn)
		}
		installer, setup := a.(setupInstaller)
		if setup != (len(spec.SetupFiles) > 0) {
			t.Errorf("%s setup capability = %v, specification has %d files", kind, setup, len(spec.SetupFiles))
		}
		if setup {
			targets := installer.SetupTargets("/home/u/config", setupEnv{Home: "/home/u", Helper: "/home/u/.phroura/bin/phroura"})
			var files []proto.SetupFile
			for _, target := range targets {
				files = append(files, proto.SetupFile{Kind: target.Kind, Name: target.Name, Optional: target.Optional})
				if target.Transform == nil && target.Plan == nil {
					t.Errorf("%s setup target %s has no transform or plan", kind, target.Kind)
				}
			}
			if !slices.EqualFunc(files, spec.SetupFiles, func(a, b proto.SetupFile) bool {
				return a.Kind == b.Kind && a.Name == b.Name && a.Optional == b.Optional
			}) {
				t.Errorf("%s setup files = %v, want %v", kind, files, spec.SetupFiles)
			}
		}
	}
	for _, spec := range proto.Agents {
		if !seen[spec.Kind] {
			t.Errorf("no adapter for %q", spec.Kind)
		}
	}
	if lookupAdapter("unknown") != nil || lookupAdapter(proto.AgentOther) != nil {
		t.Error("unregistered kind has an adapter")
	}
	var recognitionOrder []string
	for _, a := range capable[processRecognizer]() {
		recognitionOrder = append(recognitionOrder, a.Kind())
	}
	if want := []string{proto.AgentClaude, proto.AgentCodex, proto.AgentGemini, proto.AgentPi, proto.AgentAgy, proto.AgentOpenCode}; !slices.Equal(recognitionOrder, want) {
		t.Errorf("recognition order = %v, want %v", recognitionOrder, want)
	}
	var hookKinds []string
	for _, a := range capable[hookParser]() {
		hookKinds = append(hookKinds, a.Kind())
	}
	if !slices.Equal(hookKinds, []string{proto.AgentClaude, proto.AgentCodex, proto.AgentPi, proto.AgentAgy}) {
		t.Errorf("hook adapters = %v", hookKinds)
	}
	var finisherKinds []string
	for _, a := range capable[hookFinisher]() {
		finisherKinds = append(finisherKinds, a.Kind())
	}
	if !slices.Equal(finisherKinds, []string{proto.AgentClaude, proto.AgentAgy}) {
		t.Errorf("hook finishers = %v", finisherKinds)
	}

	claude := claudeAgent{}
	codex := codexAgent{}
	pi := piAgent{}
	for _, args := range [][]string{nil, {"ignored"}, {"ignored", "payload"}} {
		wantCodex := hookLastArg
		if len(args) == 0 {
			wantCodex = hookStdin
		}
		if claude.HookSource(args) != hookStdin || codex.HookSource(args) != wantCodex || pi.HookSource(args) != hookLastArg {
			t.Errorf("unexpected hook sources for args %v", args)
		}
	}
	wantEvents := []hookEvent{
		{Name: "SessionStart", State: proto.StateIdle},
		{Name: "UserPromptSubmit", State: proto.StateRunning},
		{Name: "PermissionRequest", State: proto.StateWaiting},
		{Name: "PostToolUse", State: proto.StateRunning},
		{Name: "Notification"},
		{Name: "Stop", State: proto.StateIdle, TurnEnd: true},
		{Name: "StopFailure", State: proto.StateIdle, TurnEnd: true},
		{Name: "SessionEnd", State: proto.StateEnded},
	}
	if !slices.Equal(claudeHookEvents, wantEvents) || !slices.Equal(claude.HookEvents(hookStdin), wantEvents) {
		t.Errorf("Claude events = %v, want %v", claudeHookEvents, wantEvents)
	}
	if want := []hookEvent{{Name: "agent-turn-complete", State: proto.StateIdle, TurnEnd: true}}; !slices.Equal(codex.HookEvents(hookLastArg), want) {
		t.Errorf("Codex events = %v, want %v", codex.HookEvents(hookLastArg), want)
	}
	wantCodexEvents := []hookEvent{
		{Name: "SessionStart", State: proto.StateIdle},
		{Name: "UserPromptSubmit", State: proto.StateRunning},
		{Name: "PermissionRequest", State: proto.StateWaiting},
		{Name: "PostToolUse", State: proto.StateRunning},
		{Name: "Stop", State: proto.StateIdle, TurnEnd: true},
		{Name: "Interrupt", State: proto.StateIdle},
		{Name: "SessionEnd", State: proto.StateEnded},
		{Name: "SubagentStart"},
		{Name: "SubagentStop"},
		{Name: "PreToolUse", State: proto.StateWaiting, Matcher: "^request_user_input$"},
	}
	if !slices.Equal(codex.HookEvents(hookStdin), wantCodexEvents) {
		t.Errorf("Codex stdin events = %v, want %v", codex.HookEvents(hookStdin), wantCodexEvents)
	}
	if len(claude.HookEvents(hookLastArg)) != 0 || len(codex.HookEvents(hookSource(0))) != 0 {
		t.Error("unsupported hook source has events")
	}
	wantPiEvents := []hookEvent{
		{Name: "session_start", State: proto.StateIdle},
		{Name: "agent_start", State: proto.StateRunning},
		{Name: "agent_settled", State: proto.StateIdle, TurnEnd: true},
		{Name: "ui_prompt_start", State: proto.StateWaiting},
		{Name: "ui_prompt_end"},
		{Name: "session_shutdown", State: proto.StateEnded},
	}
	if !slices.Equal(piHookEvents, wantPiEvents) || !slices.Equal(pi.HookEvents(hookLastArg), wantPiEvents) || len(pi.HookEvents(hookStdin)) != 0 {
		t.Errorf("pi events = %v, want %v", piHookEvents, wantPiEvents)
	}
	if bytes.Count(piExtensionTemplate, []byte("/*EVENTS*/")) != 1 {
		t.Fatal("pi extension must have exactly one events placeholder")
	}
	extension := piExtension()
	marker, _, _ := bytes.Cut(piExtensionTemplate, []byte{'\n'})
	first, _, _ := bytes.Cut(extension, []byte{'\n'})
	if !bytes.HasPrefix(first, []byte("// phroura:managed")) || !bytes.Equal(first, marker) {
		t.Fatal("rendered pi extension lost its ownership marker")
	}
	var subscriptions []string
	lines := 0
	for _, line := range strings.Split(string(extension), "\n") {
		if raw, ok := strings.CutPrefix(line, "const events: string[] = "); ok {
			lines++
			if err := json.Unmarshal([]byte(strings.TrimSuffix(raw, ";")), &subscriptions); err != nil {
				t.Fatal(err)
			}
		}
	}
	var eventNames []string
	for _, event := range piHookEvents {
		eventNames = append(eventNames, event.Name)
	}
	if lines != 1 || !slices.Equal(subscriptions, eventNames) {
		t.Errorf("pi subscriptions = %v, want %v", subscriptions, eventNames)
	}

	settings, err := setupClaudeHooks([]byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := setupReadObject(settings)
	if err != nil {
		t.Fatal(err)
	}
	hooks, err := setupReadObject(root.get("hooks"))
	if err != nil {
		t.Fatal(err)
	}
	var installed, declared []string
	for _, h := range hooks {
		installed = append(installed, h.key)
	}
	for _, h := range claudeHookEvents {
		declared = append(declared, h.Name)
	}
	if !slices.Equal(installed, declared) {
		t.Errorf("installed events = %v, declared = %v", installed, declared)
	}
	// Like before the adapters: JSON null reads as "", an unknown type that sends nothing.
	if p, err := claude.ParseHook(hookStdin, []byte(`{"hook_event_name":"Notification","notification_type":null}`)); p != nil || err != nil {
		t.Errorf("null notification type = %+v, %v; want nothing", p, err)
	}
	for _, kind := range []string{proto.AgentGemini, "unknown", proto.AgentOther} {
		if p, err := parseHook(kind, []byte(`{"hook_event_name":"Stop"}`)); p != nil || err != nil {
			t.Errorf("unsupported hook %s = %+v, %v", kind, p, err)
		}
	}
	const claudeScript = "/usr/lib/node_modules/@anthropic-ai/claude-code/cli.js"
	const geminiScript = "/usr/lib/node_modules/@google/gemini-cli/dist/index.js"
	for _, tc := range []struct {
		comm string
		argv []string
		want string
	}{
		{"pi", nil, proto.AgentPi},
		{"pi-other", nil, ""},
		{"node", []string{"node", "pi"}, ""},
		// An interpreter is the agent its script is, flags or not.
		{"node", []string{"node", claudeScript}, proto.AgentClaude},
		{"node", []string{"node", "--no-warnings", geminiScript, "--yolo"}, proto.AgentGemini},
		// A prompt in the arguments is data (ADR-0016): the name decides,
		// and an interpreter's script is all that is read after it.
		{"codex", []string{"codex", "fix @anthropic-ai/claude-code"}, proto.AgentCodex},
		{"codex", []string{"codex", "@anthropic-ai/claude-code"}, proto.AgentCodex},
		{"codex", []string{"codex", "--no-daemon", "--", "@google/gemini-cli"}, proto.AgentCodex},
		{"claude", []string{"claude", "--", "@google/gemini-cli"}, proto.AgentClaude},
		{"node", []string{"node", geminiScript, "--", "@anthropic-ai/claude-code"}, proto.AgentGemini},
		{"node", []string{"node", "/opt/tool.js", "@anthropic-ai/claude-code"}, ""},
		{"node", []string{"node", "--", "@anthropic-ai/claude-code"}, ""},
		// So is the command of a shell, whose child is looked at on its own.
		{"bash", []string{"bash", "-c", "tool run @anthropic-ai/claude-code"}, ""},
		// A flag's value reads as the script, and a path with a space as data:
		// a miss, not another agent (protocol §5.2).
		{"node", []string{"node", "--require", "/opt/preload.js", claudeScript}, ""},
		{"node", []string{"node", "/srv/my app/node_modules/@anthropic-ai/claude-code/cli.js"}, ""},
	} {
		if got := agentKind(tc.comm, tc.argv); got != tc.want {
			t.Errorf("agentKind(%q, %q) = %q, want %q", tc.comm, tc.argv, got, tc.want)
		}
	}
	// Recognition only: the delegation capabilities it states are the ones a
	// kind without hooks has, polling and no interrupt (ADR-0027).
	if spec, _ := proto.LookupAgent(proto.AgentGemini); !reflect.DeepEqual(spec, proto.AgentSpec{Kind: proto.AgentGemini, CoordinatorWait: proto.WaitPoll, Interrupt: proto.NoInterrupt}) {
		t.Error("Gemini must remain recognition-only")
	}
}
