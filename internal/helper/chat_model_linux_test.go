package helper

import (
	"context"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func defaultChatModel() proto.ChatModelParams {
	return proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentClaude, Model: "opus"}
}

func TestChatModelSequence(t *testing.T) {
	f := newChatActionFixture(t)
	writeTestFile(t, f.noTurn, "") // Claude remains idle after this slash command.
	// A single-line command also works with bracketed paste disabled.
	writeTestFile(t, f.identity, "%1 100 0\n")
	writeTestFile(t, f.capture, "100 0 0 100 30 2 27 1 %1 0\n"+claudeReadyScreen(t, "empty"))
	off := false
	p := proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentClaude, Fast: &off}
	got, err := f.s.chatModel(context.Background(), p)
	if err != nil || got != (proto.ChatModelResult{Sent: true, Command: "/fast off"}) {
		t.Fatalf("got %+v err=%v", got, err)
	}
	pasted, err := os.ReadFile(f.pasted)
	if err != nil || string(pasted) != got.Command {
		t.Fatalf("pasted %q: %v", pasted, err)
	}
	calls := f.invoked(t)
	if strings.Contains(calls, got.Command) || strings.Contains(calls, "\n-r\n") {
		t.Fatal("command in argv or raw paste")
	}
	if strings.Count(calls, "\nload-buffer\n") != 1 || strings.Count(calls, "\npaste-buffer\n-p\n-d\n-b\n") != 1 || strings.Count(calls, "\nEnter\n") != 1 {
		t.Fatal("wrong paste/enter count")
	}
	if strings.Count(calls, "#{pane_pid} #{pane_in_mode} #{pane_dead} ") != 2 {
		t.Fatal("missing initial/final check")
	}
	if len(f.waits) != 0 {
		t.Fatalf("model command waited: %v", f.waits)
	}
	// The successful call releases the same pane lock immediately.
	lock, busy, err := f.s.lockChatPane(100)
	if err != nil || busy {
		t.Fatalf("lock after command: busy=%v err=%v", busy, err)
	}
	defer lock.Close()
}

func TestChatModelRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		setup        func(*testing.T, *chatActionFixture, *proto.ChatModelParams)
	}{
		{"running", proto.ChatReadyRunning, func(t *testing.T, f *chatActionFixture, p *proto.ChatModelParams) { f.state(t, "busy") }},
		{"waiting", proto.ChatReadyWaiting, func(t *testing.T, f *chatActionFixture, p *proto.ChatModelParams) { f.state(t, "waiting") }},
		{"conversation", proto.ChatReasonConversation, func(t *testing.T, f *chatActionFixture, p *proto.ChatModelParams) { p.TranscriptPath = "/other" }},
		{"composer", proto.ChatReadyComposer, func(t *testing.T, f *chatActionFixture, p *proto.ChatModelParams) { f.screen(t, "bash-mode") }},
		{"unknown", proto.ChatReasonUnknown, func(t *testing.T, f *chatActionFixture, p *proto.ChatModelParams) {
			mustRemoveSelfState(t, path.Join(f.config, "sessions/200.json"))
		}},
		{"in mode", proto.ChatReadyInMode, func(t *testing.T, f *chatActionFixture, p *proto.ChatModelParams) {
			writeTestFile(t, f.capture, "100 1 0 100 30 2 27 1 %1 1\n"+claudeReadyScreen(t, "empty"))
		}},
		{"background", proto.ChatReadyBackground, func(t *testing.T, f *chatActionFixture, p *proto.ChatModelParams) {
			writeTestFile(t, path.Join(f.s.cli.env.ProcRoot, "100/stat"), "100 (bash) S 1 100 100 34817 100\n")
		}},
		{"no agent", proto.ChatReadyNoAgent, func(t *testing.T, f *chatActionFixture, p *proto.ChatModelParams) {
			writeChatReadyProcs(t, f.s.cli.env.ProcRoot, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			p := defaultChatModel()
			tc.setup(t, f, &p)
			got, err := f.s.chatModel(context.Background(), p)
			if err != nil || got != (proto.ChatModelResult{Reason: tc.reason}) {
				t.Fatalf("got %+v err=%v", got, err)
			}
			if calls := f.invoked(t); strings.Contains(calls, "\nload-buffer\n") || strings.Contains(calls, "\nsend-keys\n") {
				t.Fatal("refused command mutated pane")
			}
		})
	}
}

func TestChatModelDraftAndSharedInterval(t *testing.T) {
	f := newChatActionFixture(t)
	f.screen(t, "draft")
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		f.now = f.now.Add(d)
		if d == chatClearWait {
			f.screen(t, "empty")
		}
		return ctx.Err()
	}
	got, err := f.s.chatModel(context.Background(), defaultChatModel())
	if err != nil || !got.Sent {
		t.Fatalf("cleared command %+v %v", got, err)
	}
	if strings.Count(f.invoked(t), "\nC-c\n") != 1 {
		t.Fatal("draft not cleared once")
	}
	f.state(t, "idle")
	f.screen(t, "draft")
	other := serveState{cli: f.s.cli, tmux: f.s.tmux, chatNow: f.s.chatNow, chatDelay: f.s.chatDelay}
	ordinary, err := other.chatSend(context.Background(), defaultChatSend())
	if err != nil || ordinary != (proto.ChatSendResult{Reason: proto.ChatReadyDraft}) {
		t.Fatalf("send inside model cooldown %+v %v", ordinary, err)
	}
	got, err = other.chatModel(context.Background(), defaultChatModel())
	if err != nil || got != (proto.ChatModelResult{Reason: proto.ChatReadyDraft}) {
		t.Fatalf("model inside cooldown %+v %v", got, err)
	}
	if strings.Count(f.invoked(t), "\nC-c\n") != 1 {
		t.Fatal("cleared twice inside shared interval")
	}
	f.now = f.now.Add(chatClearInterval + time.Nanosecond)
	ordinary, err = other.chatSend(context.Background(), defaultChatSend())
	if err != nil || !ordinary.Sent {
		t.Fatalf("send after cooldown %+v %v", ordinary, err)
	}
	f.state(t, "idle")
	f.screen(t, "draft")
	got, err = f.s.chatModel(context.Background(), defaultChatModel())
	if err != nil || got.Reason != proto.ChatReadyDraft {
		t.Fatalf("model inside send cooldown %+v %v", got, err)
	}
	if strings.Count(f.invoked(t), "\nC-c\n") != 2 {
		t.Fatal("send/model cooldown not shared")
	}
}

func TestChatModelCodexCommand(t *testing.T) {
	f := newChatActionFixture(t)
	writeChatReadyProcs(t, f.s.cli.env.ProcRoot, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
	writeTestFile(t, f.capture, codexTestCapture("", true))
	p := proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentCodex, Model: "gpt-6.1-sol", Effort: "xhigh"}
	ordinary, err := f.s.chatSend(context.Background(), proto.ChatSendParams{Session: p.Session, Agent: p.Agent, Text: "/model gpt-6.1-sol --reasoning=xhigh"})
	if err != nil || ordinary.Reason != proto.ChatReasonCommand || f.invoked(t) != "" {
		t.Fatalf("ordinary command %+v %v", ordinary, err)
	}
	got, err := f.s.chatModel(context.Background(), p)
	if err != nil || got != (proto.ChatModelResult{Sent: true, Command: "/model gpt-6.1-sol --reasoning=xhigh"}) {
		t.Fatalf("model command %+v %v", got, err)
	}
	pasted, _ := os.ReadFile(f.pasted)
	if string(pasted) != got.Command {
		t.Fatalf("pasted %q", pasted)
	}
}

func TestChatModelCodexStatus(t *testing.T) {
	const before = "GPT-6.1-Sol high · /project"
	const after = "GPT-6.2-Sol xhigh · /project"
	old := &proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high", Speed: "standard"}
	changed := &proto.ChatModelSelection{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Effort: "xhigh", Speed: "standard"}
	fast := &proto.ChatModelSelection{ID: old.ID, Name: old.Name, Effort: old.Effort, Speed: "priority"}
	const allPolls = 20
	for _, tc := range []struct {
		name, initial, status string
		changeAt, polls       int
		cancel                bool
		want                  *proto.ChatModelSelection
		speed                 string
	}{
		{"changed", before, after, 2, 2, false, changed, ""},
		{"speed only", before, "GPT-6.1-Sol high fast · /home/u/proj · hello there", 2, 2, false, fast, "priority"},
		{"rejected speed", before, before, 0, allPolls, false, old, "ultrafast"},
		{"first readable status", "", after, 1, 1, false, changed, ""},
		{"unchanged", before, before, 0, allPolls, false, old, ""},
		{"unreadable", "", "", 0, allPolls, false, nil, ""},
		{"status disappears", before, "", 2, allPolls, false, nil, ""},
		{"no capture at deadline", before, after, allPolls, allPolls, false, old, ""},
		{"canceled", before, after, 1, 1, true, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			proc := f.s.cli.env.ProcRoot
			writeChatReadyProcs(t, proc, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
			config := t.TempDir()
			writeTestFile(t, path.Join(proc, "200/environ"), "CODEX_HOME="+config+"\x00")
			writeTestFile(t, path.Join(config, "models_cache.json"), codexPaneCatalogFixture)
			writeTestFile(t, f.capture, codexTestCapture(tc.initial, true))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			advance := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if len(f.waits) == 0 && !strings.Contains(f.invoked(t), "\nEnter\n") {
					t.Fatal("started polling before Enter")
				}
				if len(f.waits)+1 == tc.changeAt {
					writeTestFile(t, f.capture, codexTestCapture(tc.status, true))
				}
				if tc.cancel {
					cancel()
				}
				return advance(ctx, d)
			}
			p := proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentCodex, Model: "gpt-6.2-sol", Effort: "xhigh"}
			command := "/model gpt-6.2-sol --reasoning=xhigh"
			if tc.speed != "" {
				p.Model, p.Effort, p.Speed = old.ID, old.Effort, tc.speed
				command = "/model gpt-6.1-sol --reasoning=high --speed=" + tc.speed
			}
			got, err := f.s.chatModel(ctx, p)
			want := proto.ChatModelResult{Sent: true, Command: command, Current: tc.want}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("result = %+v, current = %+v, want current %+v, err = %v", got, got.Current, want.Current, err)
			}
			if len(f.waits) != tc.polls {
				t.Fatalf("poll count = %d, want %d", len(f.waits), tc.polls)
			}
			for _, wait := range f.waits {
				if wait != 100*time.Millisecond {
					t.Fatalf("poll wait = %v, want 100ms", wait)
				}
			}
		})
	}
}

func TestChatModelCodexWithTranscriptSkipsStatus(t *testing.T) {
	f := newChatActionFixture(t)
	proc := f.s.cli.env.ProcRoot
	writeChatReadyProcs(t, proc, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
	writeTestFile(t, path.Join(proc, "200/exe"), "")
	f.s.cli.env.LookPath = func(name string) (string, error) {
		if name == "codex" {
			t.Error("looked up a bundled catalog with a transcript")
		}
		return f.s.tmux.env.LookPath(name)
	}
	writeTestFile(t, f.capture, codexTestCapture("GPT-6.1-Sol high · /project", true))
	p := proto.ChatModelParams{
		Session: "ph-app-1", Agent: proto.AgentCodex, Model: "gpt-6.2-sol", Effort: "xhigh", Speed: "ultrafast",
		TranscriptPath: "/home/u/.codex/sessions/rollout.jsonl",
	}
	got, err := f.s.chatModel(context.Background(), p)
	if err != nil || got != (proto.ChatModelResult{Sent: true, Command: "/model gpt-6.2-sol --reasoning=xhigh --speed=ultrafast"}) {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	if len(f.waits) != 0 || strings.Count(f.invoked(t), "#{cursor_x}") != 2 {
		t.Fatalf("read status with a transcript: waits = %v", f.waits)
	}
}

func TestChatModelRecheckAndPartial(t *testing.T) {
	f := newChatActionFixture(t)
	// Change self-state exactly when paste-buffer runs, before the final capture.
	executable, err := f.s.tmux.env.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	f.state(t, "waiting")
	state := path.Join(f.config, "sessions/200.json")
	waiting, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	waitingPath := path.Join(t.TempDir(), "waiting")
	writeTestFile(t, waitingPath, string(waiting))
	f.state(t, "idle")
	prelude := "#!/bin/sh\nif [ \"$4\" = paste-buffer ]; then /bin/cp " + shellQuote(waitingPath) + " " + shellQuote(state) + "; fi\n"
	if err := os.WriteFile(executable, []byte(prelude+string(script)), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := f.s.chatModel(context.Background(), defaultChatModel())
	if err != nil || got != (proto.ChatModelResult{Reason: proto.ChatReadyWaiting, Pasted: true}) {
		t.Fatalf("partial %+v %v", got, err)
	}
	if calls := f.invoked(t); strings.Count(calls, "\nload-buffer\n") != 1 || strings.Contains(calls, "\nEnter\n") {
		t.Fatal("continued after state changed")
	}
}

func TestChatModelBusyAndErrors(t *testing.T) {
	f := newChatActionFixture(t)
	lock, _, err := f.s.lockChatPane(100)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.s.chatModel(context.Background(), defaultChatModel())
	lock.Close()
	if err != nil || got != (proto.ChatModelResult{Reason: proto.ChatReasonBusy}) {
		t.Fatalf("busy %+v %v", got, err)
	}
	for _, command := range []string{"load-buffer", "paste-buffer", "send-keys"} {
		writeTestFile(t, f.failure, command)
		_, err := f.s.chatModel(context.Background(), defaultChatModel())
		e := requireCode(t, err, proto.CodeInternalError)
		if e.Message != "chat action failed" {
			t.Fatal("error leaked command output")
		}
	}
	if strings.Count(f.invoked(t), "\ndelete-buffer\n") != 3 {
		t.Fatal("failed command buffers not cleaned")
	}
}

func TestChatModelServeDispatchAndValidation(t *testing.T) {
	peer := newServePeer(t, testMethodEnv(t))
	peer.hello(t)
	for _, params := range []any{
		map[string]any{"session": 1},
		proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentClaude},
		proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentClaude, Model: "unknown"},
		proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentClaude, Model: "opus", Effort: "high"},
		proto.ChatModelParams{Session: "ph-app-1", Agent: proto.AgentCodex, Model: "gpt-6.1-sol"},
		map[string]any{"session": "ph-app-1", "agent": "claude", "ultracode": "true"},
		map[string]any{"session": "ph-app-1", "agent": "claude", "fast": "false"},
	} {
		requireCode(t, peer.call(proto.MethodChatModel, params, nil), proto.CodeInvalidParams)
	}
	// Known unsupported agents and unknown future kinds are capability errors.
	for _, kind := range []string{proto.AgentGemini, "future", ""} {
		p := defaultChatModel()
		p.Agent = kind
		requireCode(t, peer.call(proto.MethodChatModel, p, nil), proto.CodeUnsupported)
	}
	// Valid params reached the registered handler; this environment has no tmux.
	requireCode(t, peer.call(proto.MethodChatModel, defaultChatModel(), nil), proto.CodeUnsupported)
}
