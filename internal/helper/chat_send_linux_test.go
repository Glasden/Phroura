package helper

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

type chatActionFixture struct {
	s                                                                           *serveState
	config, calls, pasted, capture, identity, prompt, plain, interrupt, failure string
	fill                                                                        string
	// busy holds a "busy" self-state that Enter copies over the idle one, as Claude
	// starts a turn; while noTurn exists, Enter leaves the state alone.
	busy, noTurn string
	waits        []time.Duration
	now          time.Time
}

func newChatActionFixture(t *testing.T) *chatActionFixture {
	t.Helper()
	env, config := claudeSelfStateEnv(t)
	writeClaudeSelfState(t, config, "idle", selfStateSessionID, "/workspace/app")
	dir := t.TempDir()
	f := &chatActionFixture{config: config, now: time.Unix(1794370000, 0)}
	for _, entry := range []struct {
		name string
		out  *string
	}{
		{"calls", &f.calls}, {"pasted", &f.pasted}, {"capture", &f.capture}, {"identity", &f.identity}, {"prompt", &f.prompt}, {"plain", &f.plain}, {"interrupt", &f.interrupt}, {"failure", &f.failure}, {"fill", &f.fill},
		{"busy", &f.busy}, {"noturn", &f.noTurn},
	} {
		*entry.out = path.Join(dir, entry.name)
	}
	state := path.Join(config, "sessions/200.json")
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	busy, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, f.busy, string(busy))
	writeClaudeSelfState(t, config, "idle", selfStateSessionID, "/workspace/app")
	writeTestFile(t, f.identity, "%1 100 1\n")
	writeTestFile(t, f.capture, "100 0 0 100 30 2 27 1 %1 1\n"+claudeReadyScreen(t, "empty"))
	writeTestFile(t, f.interrupt, "100 0 0 %1 1\n")
	raw, err := os.ReadFile("testdata/chat/prompt/self-state/bash-100x30-waiting-open-11-23.txt")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, f.prompt, "100 30 0 100 %1 0\n"+string(raw))
	writeTestFile(t, f.plain, "100 30 0 100\n"+string(raw))
	script := `printf '%s\n' "$@" >> ` + shellQuote(f.calls) + `
if [ -e ` + shellQuote(f.failure) + ` ]; then
 fail=$(/bin/cat ` + shellQuote(f.failure) + `)
 if [ "$4" = "$fail" ]; then echo 'PRIVATE_ERROR_SENTINEL'; exit 1; fi
fi
case "$4" in
-V) echo 'tmux 3.4';;
has-session) exit 0;;
display-message) case "$8" in
*pane_width*pane_id*cursor_x*) /bin/cat ` + shellQuote(f.fill) + `;;
*cursor_x*) /bin/cat ` + shellQuote(f.capture) + `;;
*pane_width*pane_id*) /bin/cat ` + shellQuote(f.prompt) + `;;
*pane_width*) /bin/cat ` + shellQuote(f.plain) + `;;
*pane_in_mode*) /bin/cat ` + shellQuote(f.interrupt) + `;;
*) /bin/cat ` + shellQuote(f.identity) + `;;
esac;;
load-buffer) /bin/cat >> ` + shellQuote(f.pasted) + `;;
send-keys) eval last=\${$#}
 if [ "$last" = Enter ] && [ ! -e ` + shellQuote(f.noTurn) + ` ]; then /bin/cp ` + shellQuote(f.busy) + ` ` + shellQuote(state) + `; fi;;
paste-buffer|delete-buffer) exit 0;;
*) exit 2;;
esac
`
	runner := searchFakeRunner(t, script)
	env.LookPath = runner.env.LookPath
	runner.env = env
	f.s = &serveState{cli: &cli{env: env, stdout: io.Discard}, tmux: runner, chatNow: func() time.Time { return f.now }}
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		f.waits = append(f.waits, d)
		f.now = f.now.Add(d)
		return ctx.Err()
	}
	return f
}

func (f *chatActionFixture) invoked(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(f.calls)
	return string(b)
}
func (f *chatActionFixture) state(t *testing.T, status string) {
	t.Helper()
	writeClaudeSelfState(t, f.config, status, selfStateSessionID, "/workspace/app")
}
func (f *chatActionFixture) screen(t *testing.T, name string) {
	t.Helper()
	writeTestFile(t, f.capture, "100 0 0 100 30 2 27 1 %1 1\n"+claudeReadyScreen(t, name))
}
func (f *chatActionFixture) verifyInputTime(t *testing.T, recorded bool) {
	t.Helper()
	home, _ := f.s.cli.env.homeDir()
	file := path.Join(home, proto.RunDir, "chat", "100.input")
	if !recorded {
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			t.Fatal("input timestamp recorded for an action without submitted input")
		}
		return
	}
	info, err := os.Lstat(file)
	if err != nil || info.Mode() != 0600 {
		t.Fatalf("input file: %v, %v", info, err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != strconv.FormatInt(f.now.UnixNano(), 10)+"\n" {
		t.Fatalf("input timestamp got %q, want %d (%v)", data, f.now.UnixNano(), err)
	}
}

func defaultChatSend() proto.ChatSendParams {
	return proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentClaude, Text: "PRIVATE_TEXT_SENTINEL\n中文 👋"}
}

func TestChatSendSequence(t *testing.T) {
	f := newChatActionFixture(t)
	attachment := path.Join(t.TempDir(), "file's text.txt")
	writeTestFile(t, attachment, "data")
	p := defaultChatSend()
	p.Attachments = []string{attachment}
	got, err := f.s.chatSend(context.Background(), p)
	if err != nil || got != (proto.ChatSendResult{Sent: true}) {
		t.Fatalf("got %+v err=%v", got, err)
	}
	f.verifyInputTime(t, true)
	calls := f.invoked(t)
	if strings.Contains(calls, p.Text) || strings.Contains(calls, attachment) || strings.Contains(calls, "\n-r\n") {
		t.Fatal("payload in argv or raw paste")
	}
	if strings.Count(calls, "\nload-buffer\n") != 2 || strings.Count(calls, "\npaste-buffer\n-p\n-d\n-b\n") != 2 || strings.Count(calls, "\nEnter\n") != 1 {
		t.Fatal("wrong paste/enter count")
	}
	if strings.Count(calls, "#{pane_pid} #{pane_in_mode} #{pane_dead} ") != 3 {
		t.Fatal("missing initial/subsequent/final check")
	}
	pasted, _ := os.ReadFile(f.pasted)
	input, _ := proto.ChatAttachmentInput(attachment)
	if string(pasted) != input+p.Text {
		t.Fatal("stdin paste altered payload")
	}
	if !reflect.DeepEqual(f.waits, []time.Duration{chatPasteWait, chatPasteWait}) {
		t.Fatal("paste timing differs")
	}
}

func TestChatSendRefusalOrder(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		setup      func(*testing.T, *chatActionFixture, *proto.ChatSendParams)
	}{
		{"in mode", proto.ChatReadyInMode, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			writeTestFile(t, f.capture, "100 1 1 100 30 2 27 1 %1 0\n"+claudeReadyScreen(t, "draft"))
			f.state(t, "waiting")
		}},
		{"no agent", proto.ChatReadyNoAgent, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			writeChatReadyProcs(t, f.s.cli.env.ProcRoot, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
		}},
		{"background", proto.ChatReadyBackground, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			writeTestFile(t, path.Join(f.s.cli.env.ProcRoot, "100/stat"), "100 (bash) S 1 100 100 34817 100\n")
			f.state(t, "waiting")
		}},
		{"waiting before conversation", proto.ChatReadyWaiting, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			f.state(t, "waiting")
			p.TranscriptPath = "/other"
		}},
		{"running before conversation", proto.ChatReadyRunning, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			f.state(t, "busy")
			p.TranscriptPath = "/other"
		}},
		{"conversation before composer", proto.ChatReasonConversation, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			p.TranscriptPath = "/other"
			f.screen(t, "bash-mode")
		}},
		{"unknown before composer", proto.ChatReasonUnknown, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			mustRemoveSelfState(t, path.Join(f.config, "sessions/200.json"))
			f.screen(t, "bash-mode")
		}},
		{"shell composer", proto.ChatReadyComposer, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) { f.screen(t, "bash-mode") }},
		// A screen with fewer rows than the pane cannot rule shell mode out.
		{"screen shorter than pane", proto.ChatReadyComposer, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			writeTestFile(t, f.capture, "100 0 0 100 31 2 27 1 %1 1\n"+claudeReadyScreen(t, "bash-mode"))
		}},
		// A cursor outside the pane leaves the composer unlocated; shell mode is still seen.
		{"cursor outside, shell mode", proto.ChatReadyComposer, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			writeTestFile(t, f.capture, "100 0 0 100 30 2 30 1 %1 1\n"+claudeReadyScreen(t, "bash-mode"))
		}},
		{"draft before paste", proto.ChatReadyDraft, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) { f.screen(t, "draft") }},
		{"multiline paste", proto.ChatReasonPaste, func(t *testing.T, f *chatActionFixture, p *proto.ChatSendParams) {
			writeTestFile(t, f.capture, "100 0 0 100 30 2 27 1 %1 0\n"+claudeReadyScreen(t, "empty"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			p := defaultChatSend()
			tc.setup(t, f, &p)
			got, err := f.s.chatSend(context.Background(), p)
			if err != nil || got.Reason != tc.want || got.Sent || got.Pasted {
				t.Fatalf("got %+v err=%v", got, err)
			}
			if calls := f.invoked(t); strings.Contains(calls, "\nEnter\n") || strings.Contains(calls, "\nload-buffer\n") {
				t.Fatal("refused action sent input")
			}
		})
	}
}

func TestChatSendDraftClearSharedInterval(t *testing.T) {
	f := newChatActionFixture(t)
	f.screen(t, "draft")
	p := defaultChatSend()
	first := true
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		f.now = f.now.Add(d)
		if d == chatClearWait && first {
			f.screen(t, "empty")
			first = false
		}
		return nil
	}
	got, err := f.s.chatSend(context.Background(), p)
	if err != nil || !got.Sent {
		t.Fatalf("first %+v %v", got, err)
	}
	f.state(t, "idle") // that turn is over
	f.screen(t, "draft")
	other := serveState{cli: f.s.cli, tmux: f.s.tmux, chatNow: f.s.chatNow, chatDelay: f.s.chatDelay}
	got, err = other.chatSend(context.Background(), p)
	if err != nil || got.Reason != proto.ChatReadyDraft {
		t.Fatalf("second %+v %v", got, err)
	}
	if strings.Count(f.invoked(t), "\nC-c\n") != 1 {
		t.Fatal("two clears inside shared cooldown")
	}
	f.now = f.now.Add(chatClearInterval + time.Nanosecond)
	got, err = other.chatSend(context.Background(), p)
	if err != nil || got.Reason != proto.ChatReadyDraft {
		t.Fatalf("third %+v %v", got, err)
	}
	if strings.Count(f.invoked(t), "\nC-c\n") != 2 {
		t.Fatal("clear not retried after cooldown")
	}
}

// The interval counts from the press, not from the record made before it: a
// press that came 4 s late must still hold off another serve for 3 s.
func TestChatSendClearRecordedAfterPress(t *testing.T) {
	f := newChatActionFixture(t)
	f.screen(t, "draft")
	p := defaultChatSend()
	late := 4 * time.Second
	f.s.chatNow = func() time.Time {
		if strings.Contains(f.invoked(t), "\nC-c\n") {
			return f.now.Add(late)
		}
		return f.now
	}
	got, err := f.s.chatSend(context.Background(), p)
	if err != nil || got.Reason != proto.ChatReadyDraft {
		t.Fatalf("first %+v %v", got, err)
	}
	other := serveState{cli: f.s.cli, tmux: f.s.tmux, chatDelay: f.s.chatDelay,
		chatNow: func() time.Time { return f.now.Add(late + 300*time.Millisecond) }}
	got, err = other.chatSend(context.Background(), p)
	if err != nil || got.Reason != proto.ChatReadyDraft {
		t.Fatalf("second %+v %v", got, err)
	}
	if n := strings.Count(f.invoked(t), "\nC-c\n"); n != 1 {
		t.Fatalf("%d clears within 3 s of the press", n)
	}
}

func TestChatSendImagesAndPartial(t *testing.T) {
	for _, mode := range []string{"ready", "timeout", "running", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f := newChatActionFixture(t)
			p := defaultChatSend()
			image := path.Join(t.TempDir(), "image.PNG")
			writeTestFile(t, image, "fake image")
			p.Attachments = []string{image}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			polls := 0
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				f.waits = append(f.waits, d)
				f.now = f.now.Add(d)
				if d == chatImagePoll {
					polls++
					switch mode {
					case "ready":
						if polls == 2 {
							f.screen(t, "image-one")
						}
					case "running":
						f.state(t, "busy")
					case "cancel":
						cancel()
					}
				}
				return ctx.Err()
			}
			got, err := f.s.chatSend(ctx, p)
			switch mode {
			case "ready":
				if err != nil || !got.Sent || polls != 2 {
					t.Fatalf("ready %+v %v polls=%d", got, err, polls)
				}
			case "timeout":
				if err != nil || got.Reason != proto.ChatReadyImages || !got.Pasted || f.now.Sub(time.Unix(1794370000, 0)) < chatImageTimeout {
					t.Fatalf("timeout %+v %v", got, err)
				}
			case "running":
				if err != nil || got.Reason != proto.ChatReadyRunning || !got.Pasted {
					t.Fatalf("partial %+v %v", got, err)
				}
			case "cancel":
				if err == nil {
					t.Fatal("cancellation ignored")
				}
			}
			if mode != "ready" && strings.Contains(f.invoked(t), "\nEnter\n") {
				t.Fatal("partial send pressed Enter")
			}
		})
	}
}

func TestChatSendRecheckBeforeEnterAndEachPaste(t *testing.T) {
	for _, attachments := range []bool{false, true} {
		t.Run(fmt.Sprint(attachments), func(t *testing.T) {
			f := newChatActionFixture(t)
			p := defaultChatSend()
			if attachments {
				file := path.Join(t.TempDir(), "data")
				writeTestFile(t, file, "data")
				p.Attachments = []string{file}
			}
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error { f.state(t, "waiting"); return nil }
			got, err := f.s.chatSend(context.Background(), p)
			if err != nil || got.Reason != proto.ChatReadyWaiting || !got.Pasted {
				t.Fatalf("got %+v err=%v", got, err)
			}
			if calls := f.invoked(t); strings.Count(calls, "\nload-buffer\n") != 1 || strings.Contains(calls, "\nEnter\n") {
				t.Fatal("continued after waiting state")
			}
		})
	}
}

func TestChatActionInterruptAndKeys(t *testing.T) {
	for _, status := range []string{"idle", "shell", "waiting", "busy", "missing"} {
		t.Run("interrupt "+status, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, status)
			if status == "missing" {
				mustRemoveSelfState(t, path.Join(f.config, "sessions/200.json"))
			}
			got, err := f.s.chatInterrupt(context.Background(), proto.ChatInterruptParams{Session: "ph-app-1", Agent: "claude"})
			// Escape stops no background command: with one left, there is still nothing to interrupt.
			want := map[string]string{"idle": proto.ChatReadyIdle, "shell": proto.ChatReadyIdle, "waiting": proto.ChatReadyWaiting, "missing": proto.ChatReasonUnknown}[status]
			if err != nil || got.Sent != (status == "busy") || got.Reason != want {
				t.Fatalf("got %+v %v", got, err)
			}
			f.verifyInputTime(t, false)
			if strings.Contains(f.invoked(t), "\nEscape\n") != (status == "busy") {
				t.Fatal("wrong interrupt input")
			}
			if status == "busy" && (!strings.Contains(f.invoked(t), "\nsend-keys\n-t\n%1\nEscape\n") || strings.Contains(f.invoked(t), "\nsend-keys\n-t\n=ph-app-1:\n")) {
				t.Fatalf("interrupt did not target verified pane %%1: %s", f.invoked(t))
			}
		})
	}
	for _, mode := range []string{"same", "changed", "closed", "color", "resize", "pane", "idle", "running", "unknown", "inMode"} {
		t.Run("keys "+mode, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "waiting")
			prompt, err := f.s.chatPrompt(context.Background(), proto.ChatPromptParams{Session: "ph-app-1", Agent: "claude", Content: true})
			if err != nil || prompt.Screen == nil {
				t.Fatalf("prompt %+v %v", prompt, err)
			}
			if prompt.Agent.Waiting != proto.AgentWaitingDialog {
				t.Fatal("waiting omitted from prompt")
			}
			raw, _ := os.ReadFile(f.prompt)
			switch mode {
			case "changed":
				raw = []byte(strings.Replace(string(raw), "Yes", "Yes!", 1))
			case "closed":
				raw = []byte("100 30 0 100 %1 0\n" + claudeReadyScreen(t, "empty"))
			case "color":
				raw = []byte(strings.Replace(string(raw), "Yes", "\x1b[31mYes\x1b[39m", 1))
			case "resize":
				raw = []byte(strings.Replace(string(raw), "100 30", "101 30", 1))
			case "pane":
				raw = []byte(strings.Replace(string(raw), "%1", "%2", 1))
			case "idle":
				f.state(t, "idle")
			case "running":
				f.state(t, "busy")
			case "unknown":
				mustRemoveSelfState(t, path.Join(f.config, "sessions/200.json"))
			case "inMode":
				raw = []byte(strings.Replace(string(raw), "100 30 0", "100 30 1", 1))
			}
			writeTestFile(t, f.prompt, string(raw))
			got, err := f.s.chatKeys(context.Background(), proto.ChatKeysParams{Session: "ph-app-1", Agent: "claude", Token: prompt.Screen.Token, Keys: []string{"Down", "Enter"}})
			want := proto.ChatReasonChanged
			switch mode {
			case "same":
				want = ""
			case "idle":
				want = proto.ChatReadyIdle
			case "running":
				want = proto.ChatReadyRunning
			case "unknown":
				want = proto.ChatReasonUnknown
			case "inMode":
				want = proto.ChatReadyInMode
			}
			if err != nil || got.Reason != want || got.Sent != (mode == "same") {
				t.Fatalf("got %+v %v want %s", got, err, want)
			}
			f.verifyInputTime(t, mode == "same")
			calls := f.invoked(t)
			if (mode != "same") && strings.Contains(calls, "\nsend-keys\n") {
				t.Fatal("changed/refused screen received a key")
			}
			if mode == "same" && (!strings.Contains(calls, "\nDown\n") || !strings.Contains(calls, "\nEnter\n") || !reflect.DeepEqual(f.waits, []time.Duration{chatKeyInterval})) {
				t.Fatal("wrong prompt keys/timing")
			}
		})
	}
}

func TestChatPromptContentMatchesPlain(t *testing.T) {
	f := newChatActionFixture(t)
	f.state(t, "waiting")
	plain, err := f.s.chatPrompt(context.Background(), proto.ChatPromptParams{Session: "ph-app-1", Agent: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(f.prompt)
	writeTestFile(t, f.prompt, strings.Replace(string(raw), "Do you want to proceed?", "\x1b[1;32mDo you want to proceed?\x1b[0m", 1))
	styled, err := f.s.chatPrompt(context.Background(), proto.ChatPromptParams{Session: "ph-app-1", Agent: "claude", Content: true})
	if err != nil {
		t.Fatal(err)
	}
	screen := styled.Screen
	styled.Screen = nil
	if !reflect.DeepEqual(plain, styled) || screen == nil || screen.Form == nil {
		t.Fatalf("plain/styled differ: %+v %+v", plain, styled)
	}
	if err := screen.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestChatActionBusyErrorsAndCleanup(t *testing.T) {
	f := newChatActionFixture(t)
	lock, _, err := f.s.lockChatPane(100)
	if err != nil {
		t.Fatal(err)
	}
	p := defaultChatSend()
	got, err := f.s.chatSend(context.Background(), p)
	if err != nil || got.Reason != proto.ChatReasonBusy {
		t.Fatalf("busy %+v %v", got, err)
	}
	interrupted, err := f.s.chatInterrupt(context.Background(), proto.ChatInterruptParams{Session: p.Session, Agent: p.Agent})
	if err != nil || interrupted.Reason != proto.ChatReasonBusy {
		t.Fatal("interrupt ignored lock")
	}
	queue := proto.ChatQueueParams{Session: p.Session, Agent: p.Agent}
	sentNow, err := f.s.chatSendNow(context.Background(), queue)
	if err != nil || sentNow.Reason != proto.ChatReasonBusy {
		t.Fatal("send now ignored lock")
	}
	withdrawn, err := f.s.chatWithdraw(context.Background(), queue)
	if err != nil || withdrawn.Reason != proto.ChatReasonBusy || withdrawn.Withdrawn == nil {
		t.Fatal("withdraw ignored lock or omitted the result array")
	}
	keyed, err := f.s.chatKeys(context.Background(), proto.ChatKeysParams{Session: p.Session, Agent: p.Agent})
	if err != nil || keyed.Reason != proto.ChatReasonBusy {
		t.Fatal("keys ignored lock")
	}
	lock.Close()
	for _, command := range []string{"load-buffer", "paste-buffer", "send-keys"} {
		writeTestFile(t, f.failure, command)
		_, err := f.s.chatSend(context.Background(), p)
		e := requireCode(t, err, proto.CodeInternalError)
		if e.Message != "chat action failed" {
			t.Fatal("error leaked command output")
		}
	}
	if strings.Count(f.invoked(t), "\ndelete-buffer\n") < 3 {
		t.Fatal("failed paste did not clean buffer")
	}
}

func TestChatActionServeDispatchAndValidation(t *testing.T) {
	env := testMethodEnv(t)
	peer := newServePeer(t, env)
	peer.hello(t)
	for _, method := range []string{proto.MethodChatSend, proto.MethodChatInterrupt, proto.MethodChatKeys, proto.MethodChatSendNow, proto.MethodChatWithdraw} {
		requireCode(t, peer.call(method, map[string]any{"session": 1}, nil), proto.CodeInvalidParams)
	}
	requireCode(t, peer.call(proto.MethodChatSend, defaultChatSend(), nil), proto.CodeUnsupported)
	for _, method := range []string{proto.MethodChatSendNow, proto.MethodChatWithdraw} {
		requireCode(t, peer.call(method, proto.ChatQueueParams{Session: "ph-app-1", Agent: proto.AgentClaude}, nil), proto.CodeUnsupported)
	}
	requireCode(t, peer.call(proto.MethodChatSend, proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: "test", Running: "step"}, nil), proto.CodeUnsupported)
	requireCode(t, peer.call(proto.MethodChatSend, proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentClaude, Text: "test", Running: "turn"}, nil), proto.CodeInvalidParams)

	blank := proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentOpenCode, AgentSessionID: "ses_demo", Text: " \n\t "}
	requireCode(t, peer.call(proto.MethodChatSend, blank, nil), proto.CodeInvalidParams)
	requireCode(t, peer.call(proto.MethodChatInterrupt, proto.ChatInterruptParams{Session: "ph-app-1", Agent: "claude"}, nil), proto.CodeUnsupported)
	requireCode(t, peer.call(proto.MethodChatKeys, proto.ChatKeysParams{Session: "ph-app-1", Agent: "claude", Token: strings.Repeat("a", 64), Keys: []string{"Enter"}}, nil), proto.CodeUnsupported)
}

func TestChatSendCodexAndLegacyPaste(t *testing.T) {
	for _, mode := range []string{"codex", "command", "completion", "codex draft", "legacy paste"} {
		t.Run(mode, func(t *testing.T) {
			f := newChatActionFixture(t)
			p := defaultChatSend()
			if mode == "legacy paste" {
				writeTestFile(t, f.identity, "%1 100 \n")
				writeTestFile(t, f.capture, "100 0 0 100 30 2 27 1 %1 \n"+claudeReadyScreen(t, "empty"))
			} else {
				p.Agent = proto.AgentCodex
				writeChatReadyProcs(t, f.s.cli.env.ProcRoot, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
				composer := "\n\n\n\n\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\n\n\n\n"
				if mode == "codex draft" {
					composer = strings.Replace(composer, "\x1b[2mAsk Codex to do anything\x1b[0m", "draft", 1)
				}
				writeTestFile(t, f.capture, "100 0 0 80 8 2 4 1 %1 1\n"+composer)
				if mode == "command" {
					p.Text = " /PRIVATE_COMMAND"
				}
				if mode == "completion" {
					p.Text = "please use @file"
				}
			}
			got, err := f.s.chatSend(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "command":
				if got.Reason != proto.ChatReasonCommand || f.invoked(t) != "" {
					t.Fatal("command mutated pane")
				}
			case "codex draft":
				if got.Reason != proto.ChatReadyComposer {
					t.Fatalf("draft %+v", got)
				}
			default:
				if !got.Sent {
					t.Fatalf("not sent: %+v", got)
				}
			}
			if mode == "completion" {
				pasted, _ := os.ReadFile(f.pasted)
				if string(pasted) != "please use @file " {
					t.Fatal("completion space missing")
				}
			}
		})
	}
}

func TestChatSendAttachmentValidation(t *testing.T) {
	f := newChatActionFixture(t)
	regular := path.Join(t.TempDir(), "regular")
	writeTestFile(t, regular, "data")
	link := path.Join(t.TempDir(), "link")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	p := defaultChatSend()
	p.Attachments = []string{link}
	if got, err := f.s.chatSend(context.Background(), p); err != nil || !got.Sent {
		t.Fatalf("symlink %+v %v", got, err)
	}
	for _, name := range []string{t.TempDir(), path.Join(t.TempDir(), "missing")} {
		p.Attachments = []string{name}
		_, err := f.s.chatSend(context.Background(), p)
		e := requireCode(t, err, proto.CodeInvalidParams)
		if strings.Contains(e.Message, name) {
			t.Fatal("path in error")
		}
	}
}

func TestChatActionMissingSessionAndProcErrors(t *testing.T) {
	f := newChatActionFixture(t)
	writeTestFile(t, f.failure, "has-session")
	_, err := f.s.chatSend(context.Background(), defaultChatSend())
	requireCode(t, err, proto.CodeInternalError)
	mustRemoveSelfState(t, f.failure)
	writeTestFile(t, path.Join(f.s.cli.env.ProcRoot, "100/stat"), "invalid")
	_, err = f.s.chatSend(context.Background(), defaultChatSend())
	requireCode(t, err, proto.CodeInternalError)
}

// After Enter the lock is held until Claude's own state leaves idle (S24 C1: a few
// hundred ms), so a send right behind this one is told running; a turn that never shows
// costs at most chatTurnTimeout.
func TestChatSendWaitsForTheTurn(t *testing.T) {
	t.Run("starts", func(t *testing.T) {
		f := newChatActionFixture(t)
		writeTestFile(t, f.noTurn, "")
		polls := 0
		f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
			f.now = f.now.Add(d)
			if d == chatTurnPoll {
				if polls++; polls == 3 {
					f.state(t, "busy")
				}
			}
			return nil
		}
		got, err := f.s.chatSend(context.Background(), defaultChatSend())
		if err != nil || !got.Sent || polls != 3 {
			t.Fatalf("got %+v err=%v after %d polls", got, err, polls)
		}
		if got, _ := f.s.chatSend(context.Background(), defaultChatSend()); got.Reason != proto.ChatReadyRunning {
			t.Fatalf("send behind it: %+v", got)
		}
	})
	t.Run("beside a background shell", func(t *testing.T) {
		f := newChatActionFixture(t)
		f.state(t, "shell")
		writeTestFile(t, f.noTurn, "")
		polls := 0
		f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
			f.now = f.now.Add(d)
			if d == chatTurnPoll {
				if polls++; polls == 2 {
					f.state(t, "busy")
				}
			}
			return nil
		}
		got, err := f.s.chatSend(context.Background(), defaultChatSend())
		if err != nil || !got.Sent || polls != 2 {
			t.Fatalf("got %+v err=%v after %d polls", got, err, polls)
		}
	})
	t.Run("never shows", func(t *testing.T) {
		f := newChatActionFixture(t)
		writeTestFile(t, f.noTurn, "")
		start := f.now
		got, err := f.s.chatSend(context.Background(), defaultChatSend())
		if err != nil || !got.Sent {
			t.Fatalf("got %+v err=%v", got, err)
		}
		if waited := f.now.Sub(start); waited < chatTurnTimeout || waited > chatTurnTimeout+time.Second {
			t.Fatalf("waited %v", waited)
		}
	})
	t.Run("lock held meanwhile", func(t *testing.T) {
		f := newChatActionFixture(t)
		writeTestFile(t, f.noTurn, "")
		other := serveState{cli: f.s.cli, tmux: f.s.tmux, chatNow: f.s.chatNow}
		var behind proto.ChatSendResult
		f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
			f.now = f.now.Add(d)
			if d == chatTurnPoll && behind == (proto.ChatSendResult{}) {
				behind, _ = other.chatSend(context.Background(), defaultChatSend())
			}
			return nil
		}
		if got, err := f.s.chatSend(context.Background(), defaultChatSend()); err != nil || !got.Sent {
			t.Fatalf("got %+v err=%v", got, err)
		}
		if behind.Reason != proto.ChatReasonBusy {
			t.Fatalf("send while waiting for the turn: %+v", behind)
		}
	})
}

func TestChatConversationChangedAcrossSpellings(t *testing.T) {
	const brain = ".gemini/antigravity-cli/brain/4dc0ae3d-516c-47e5-93b7-3a3da4171e8e/.system_generated/logs/transcript_full.jsonl"
	dir := t.TempDir()
	real := path.Join(dir, "data/u")
	record := path.Join(real, brain)
	writeTestFile(t, record, "{}\n")
	// The home as the agent's hook names it, through a link.
	linked := path.Join(dir, "home-u")
	if err := os.Symlink(real, linked); err != nil {
		t.Fatal(err)
	}
	// The same conversation copied elsewhere: another file.
	copied := path.Join(dir, "other/u", brain)
	writeTestFile(t, copied, "{}\n")
	for _, tc := range []struct {
		name, want, has string
		changed         bool
	}{
		{"the same path", record, record, false},
		{"through a link", path.Join(linked, brain), record, false},
		{"a copy elsewhere", copied, record, true},
		{"a record not there", path.Join(dir, "gone", brain), record, true},
		{"nothing wanted", "", record, false},
		{"record unknown", record, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := proto.PaneAgent{Kind: proto.AgentAgy, PID: 200, TranscriptPath: tc.has}
			if got := chatConversationChanged(tc.want, agent); got != tc.changed {
				t.Fatalf("changed = %v, want %v", got, tc.changed)
			}
		})
	}
}

// The command check of §6.20 (ADR-0131): Codex's bare command gets its
// space, and a run command does not wait for a turn it may not start.
func TestChatSendCommandCheck(t *testing.T) {
	codexPane := func(t *testing.T, f *chatActionFixture) {
		writeChatReadyProcs(t, f.s.cli.env.ProcRoot, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
		writeTestFile(t, f.capture, "100 0 0 80 8 2 4 1 %1 1\n\n\n\n\n\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\n\n\n\n")
	}
	for _, tc := range []struct {
		name, agent, text, pasted, reason string
		waits                             bool
	}{
		{name: "codex run", agent: proto.AgentCodex, text: "/compact", pasted: "/compact "},
		{name: "codex alias", agent: proto.AgentCodex, text: "/clean", pasted: "/clean "},
		{name: "codex prompt", agent: proto.AgentCodex, text: "/review look here", pasted: "/review look here"},
		{name: "codex text", agent: proto.AgentCodex, text: "echo $HOME", pasted: "echo $HOME "},
		// Without a list any $name counts as a skill; idle it is sent as is.
		{name: "codex unlisted skill", agent: proto.AgentCodex, text: "use $demo now", pasted: "use $demo now"},
		{name: "claude run", agent: proto.AgentClaude, text: "/compact", pasted: "/compact"},
		{name: "claude text", agent: proto.AgentClaude, text: "hello", pasted: "hello", waits: true},
		{name: "codex panel", agent: proto.AgentCodex, text: "/review", reason: proto.ChatReasonCommand},
		{name: "codex args to none", agent: proto.AgentCodex, text: "/compact now", reason: proto.ChatReasonCommand},
		{name: "codex unknown", agent: proto.AgentCodex, text: "/nosuch", reason: proto.ChatReasonCommand},
		// Claude only records Unknown command: no turn to wait for.
		{name: "claude unknown passes", agent: proto.AgentClaude, text: "/demo go", pasted: "/demo go"},
		{name: "claude picker", agent: proto.AgentClaude, text: "/model opus", reason: proto.ChatReasonCommand},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			p := defaultChatSend()
			p.Agent, p.Text = tc.agent, tc.text
			if tc.agent == proto.AgentCodex {
				codexPane(t, f)
			}
			// The turn never shows: what waits for it waits out the timeout.
			writeTestFile(t, f.noTurn, "")
			start := f.now
			got, err := f.s.chatSend(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			if tc.reason != "" {
				if got.Sent || got.Reason != tc.reason || strings.Contains(f.invoked(t), "paste-buffer") {
					t.Fatalf("got %+v, calls %q", got, f.invoked(t))
				}
				return
			}
			if !got.Sent {
				t.Fatalf("not sent: %+v", got)
			}
			if pasted, _ := os.ReadFile(f.pasted); string(pasted) != tc.pasted {
				t.Fatalf("pasted %q, want %q", pasted, tc.pasted)
			}
			// Claude's sends here wait by its state (§6.20 step 7).
			if waited := f.now.Sub(start); tc.agent == proto.AgentClaude && tc.waits != (waited >= chatTurnTimeout) {
				t.Fatalf("waited %v", waited)
			}
		})
	}
}

func TestChatCommandText(t *testing.T) {
	codex, _ := proto.LookupAgent(proto.AgentCodex)
	claude, _ := proto.LookupAgent(proto.AgentClaude)
	pi, _ := proto.LookupAgent(proto.AgentPi)
	for _, tc := range []struct {
		spec proto.AgentSpec
		text string
		want bool
	}{
		{codex, "  /compact", true},
		{codex, "$demo", true},
		{codex, "use $demo", true},
		{codex, "use\t$plugin:skill", true},
		{codex, "a$b", false},
		{codex, "costs $", false},
		{codex, "${HOME}", false},
		{codex, "a$b $_x", true},
		{codex, "plain", false},
		{claude, "$demo", false},
		{claude, "/x", true},
		{pi, "/x", false},
	} {
		if got := chatCommandText(tc.spec, tc.text); got != tc.want {
			t.Errorf("%s %q: %v", tc.spec.Kind, tc.text, got)
		}
	}
}
