package helper

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

type agyActionFixture struct {
	s                                                                                             *serveState
	calls, pasted, identity, interrupt, interruptCapture, ready, promptPlain, promptContent, fill string
	waits                                                                                         []time.Duration
	now                                                                                           time.Time
}

func newAgyActionFixture(t *testing.T) *agyActionFixture {
	t.Helper()
	env, _ := claudeSelfStateEnv(t)
	proc := t.TempDir()
	home := t.TempDir()
	writeChatReadyProcs(t, proc, []chatReadyProc{
		{100, 1, 100, 200, "bash", []string{"bash"}},
		{200, 100, 200, 200, "agy", []string{"agy"}},
	})
	writeTestFile(t, path.Join(proc, "200/environ"), "HOME="+home+"\x00")
	if err := os.MkdirAll(path.Join(proc, "200/cwd"), 0o755); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	f := &agyActionFixture{now: time.Unix(1795261500, 0)}
	for _, entry := range []struct {
		name string
		out  *string
	}{
		{"calls", &f.calls},
		{"pasted", &f.pasted},
		{"identity", &f.identity},
		{"interrupt", &f.interrupt},
		{"interrupt-capture", &f.interruptCapture},
		{"ready", &f.ready},
		{"prompt-plain", &f.promptPlain},
		{"prompt-content", &f.promptContent},
		{"fill", &f.fill},
	} {
		*entry.out = path.Join(dir, entry.name)
	}
	writeTestFile(t, f.identity, "%1 100 1\n")
	writeTestFile(t, f.interrupt, "100 0 0 %1 1\n")

	script := `printf '%s\n' "$@" >> ` + shellQuote(f.calls) + `
case "$4" in
-V) echo 'tmux 3.4';;
has-session) exit 0;;
display-message) case "$8" in
*pane_dead*pane_width*pane_id*) /bin/cat ` + shellQuote(f.interruptCapture) + `;;
*pane_width*pane_id*bracket_paste_flag*) /bin/cat ` + shellQuote(f.fill) + `;;
*pane_width*pane_id*) /bin/cat ` + shellQuote(f.promptContent) + `;;
*pane_dead*pane_width*) /bin/cat ` + shellQuote(f.ready) + `;;
*pane_width*cursor_x*) /bin/cat ` + shellQuote(f.promptPlain) + `;;
*pane_in_mode*) /bin/cat ` + shellQuote(f.interrupt) + `;;
*) /bin/cat ` + shellQuote(f.identity) + `;;
esac;;
load-buffer) /bin/cat >> ` + shellQuote(f.pasted) + `;;
send-keys|paste-buffer|delete-buffer) exit 0;;
*) exit 2;;
esac
`
	runner := searchFakeRunner(t, script)
	env.LookPath = runner.env.LookPath
	env.ProcRoot = proc
	runner.env = env
	f.s = &serveState{cli: &cli{env: env, stdout: io.Discard}, tmux: runner, chatNow: func() time.Time { return f.now }}
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		f.waits = append(f.waits, d)
		f.now = f.now.Add(d)
		return ctx.Err()
	}
	f.setScreen(t, "perm-open", nil)
	return f
}

func (f *agyActionFixture) setScreen(t *testing.T, name string, edit func(*agyPromptFixture, *string)) {
	t.Helper()
	for _, fixture := range agyPromptFixtures(t) {
		if fixture.Name != name {
			continue
		}
		raw := agyPromptRaw(t, name)
		if edit != nil {
			edit(&fixture, &raw)
		}
		vis := 0
		if fixture.CursorVisible {
			vis = 1
		}
		_, plainLines := parseChatScreen(strings.Split(strings.TrimSuffix(raw, "\n"), "\n"))
		plain := strings.Join(plainLines, "\n") + "\n"
		writeTestFile(t, f.promptPlain, fmt.Sprintf("%d %d 0 100 %d %d %d\n%s",
			fixture.Cols, fixture.Rows, fixture.CursorX, fixture.CursorY, vis, plain))
		writeTestFile(t, f.promptContent, fmt.Sprintf("%d %d 0 100 %%1 0 %d %d %d\n%s",
			fixture.Cols, fixture.Rows, fixture.CursorX, fixture.CursorY, vis, raw))
		writeTestFile(t, f.fill, fmt.Sprintf("%d %d 0 100 %%1 0 %d %d %d %d\n%s",
			fixture.Cols, fixture.Rows, fixture.CursorX, fixture.CursorY, fixture.BracketPaste, vis, raw))
		writeTestFile(t, f.ready, fmt.Sprintf("100 0 0 %d %d %d %d %d\n%s",
			fixture.Cols, fixture.Rows, fixture.CursorX, fixture.CursorY, vis, raw))
		writeTestFile(t, f.interruptCapture, fmt.Sprintf("100 0 0 %d %d %d %d %d %%1 %d\n%s",
			fixture.Cols, fixture.Rows, fixture.CursorX, fixture.CursorY, vis, fixture.BracketPaste, raw))
		return
	}
	t.Fatalf("unknown agy prompt fixture %s", name)
}

func (f *agyActionFixture) invoked(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(f.calls)
	return string(b)
}

func (f *agyActionFixture) promptToken(t *testing.T) string {
	t.Helper()
	res, err := f.s.chatPrompt(context.Background(), proto.ChatPromptParams{
		Session: "ph-app-1",
		Agent:   proto.AgentAgy,
		Content: true,
	})
	if err != nil || res.Screen == nil {
		t.Fatalf("chat.prompt: screen=%v err=%v", res.Screen != nil, err)
	}
	return res.Screen.Token
}

func TestAgyChatPromptServePlainAndContent(t *testing.T) {
	f := newAgyActionFixture(t)
	plainRes, err := f.s.chatPrompt(context.Background(), proto.ChatPromptParams{
		Session: "ph-app-1",
		Agent:   proto.AgentAgy,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !plainRes.Open || plainRes.First == nil || *plainRes.First != 12 || plainRes.Last != 24 {
		t.Fatalf("plain prompt = %+v", plainRes)
	}
	if plainRes.Agent == nil || plainRes.Agent.State != proto.StateWaiting || plainRes.Agent.Waiting != proto.AgentWaitingPermission {
		t.Fatalf("plain agent = %+v", plainRes.Agent)
	}

	contentRes, err := f.s.chatPrompt(context.Background(), proto.ChatPromptParams{
		Session: "ph-app-1",
		Agent:   proto.AgentAgy,
		Content: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !contentRes.Open || contentRes.Screen == nil || contentRes.Screen.Form == nil || len(contentRes.Screen.Form.Options) != 3 {
		t.Fatalf("content prompt = %+v", contentRes)
	}
	if contentRes.Agent == nil || contentRes.Agent.State != proto.StateWaiting || contentRes.Agent.Waiting != proto.AgentWaitingPermission {
		t.Fatalf("content agent = %+v", contentRes.Agent)
	}
}

func TestAgyPromptSubagentApproval(t *testing.T) {
	f := newAgyActionFixture(t)
	pane := agySubagentScreen(t, "subagent-needs-approval")
	raw := strings.Join(pane.rows, "\n") + "\n"
	writeTestFile(t, f.promptPlain, fmt.Sprintf("%d %d 0 100 2 %d 1\n%s", pane.cols, len(pane.rows), pane.cursorY, raw))
	writeTestFile(t, f.promptContent, fmt.Sprintf("%d %d 0 100 %%1 0 2 %d 1\n%s", pane.cols, len(pane.rows), pane.cursorY, raw))
	for _, content := range []bool{false, true} {
		got, err := f.s.chatPrompt(t.Context(), proto.ChatPromptParams{Session: "ph-app-1", Agent: proto.AgentAgy, Content: content})
		if err != nil || got.Open || got.First != nil || got.Screen != nil || got.ID != "" {
			t.Fatalf("chat.prompt content=%v err=%v open=%v, expected a closed prompt without a token", content, err, got.Open)
		}
		if got.Agent == nil || got.Agent.State != proto.StateWaiting || got.Agent.Waiting != proto.AgentWaitingSubagent || len(got.Agent.Blocked) != 1 {
			t.Fatal("chat.prompt omitted the waiting agent state")
		}
	}
	adapter := agyAgent{}
	if _, open := adapter.LocatePrompt(pane.rows, pane.cols); open {
		t.Fatal("subagent notice located as a prompt")
	}
	if _, open := adapter.LocateStatePrompt(pane.rows, pane.cols, proto.StateWaiting); open {
		t.Fatal("subagent notice located as a state prompt")
	}

	rule := strings.Repeat("─", pane.cols)
	prompt := []string{"┃ quoted text", rule, "Requesting permission for: command", "  enter Submit · esc Back", "  ┃ enter Submit · esc Back", "model footer"}
	first, open := adapter.LocatePrompt(prompt, pane.cols)
	if end := adapter.LocatePromptEnd(prompt, pane.cols, first); !open || first != 1 || end != 3 {
		t.Fatalf("prompt beside quoted rows: open=%v, bounds=%d..%d", open, first, end)
	}
}

func TestAgyChatKeysServe(t *testing.T) {
	f := newAgyActionFixture(t)
	f.setScreen(t, "q-multi-open", nil)
	token := f.promptToken(t)

	got, err := f.s.chatKeys(context.Background(), proto.ChatKeysParams{
		Session: "ph-app-1",
		Agent:   proto.AgentAgy,
		Token:   token,
		Keys:    []string{"1"},
	})
	if err != nil || got != (proto.ChatActionResult{Sent: true}) {
		t.Fatalf("chat.keys: %+v, %v", got, err)
	}
	if !slices.Equal(chatFillSentKeys(f.invoked(t)), []string{"1"}) {
		t.Fatalf("sent keys = %v", chatFillSentKeys(f.invoked(t)))
	}
	if !strings.Contains(f.invoked(t), "\nsend-keys\n-t\n%1\n1\n") || strings.Contains(f.invoked(t), "\nsend-keys\n-t\n=ph-app-1:\n") {
		t.Fatalf("chat.keys did not target verified pane %%1:\n%s", f.invoked(t))
	}

	// Execution-side guard: permission option 3 (Persist to settings.json) and
	// arbitrary arrow+Enter sequences must be rejected by chat.keys even with a valid token.
	for _, disallowed := range [][]string{
		{"3"},
		{"Down", "Down", "Enter"},
		{"Down", "Down", "Tab"},
		{"Tab"},
	} {
		f = newAgyActionFixture(t)
		f.setScreen(t, "perm-open", nil)
		permToken := f.promptToken(t)
		_, err := f.s.chatKeys(context.Background(), proto.ChatKeysParams{
			Session: "ph-app-1",
			Agent:   proto.AgentAgy,
			Token:   permToken,
			Keys:    disallowed,
		})
		requireCode(t, err, proto.CodeInvalidParams)
		if strings.Contains(f.invoked(t), "\nsend-keys\n") {
			t.Fatalf("disallowed keys %v sent to tmux", disallowed)
		}
	}

	// Also reject option 3 when the permission box is in inline editing mode (form == nil).
	f = newAgyActionFixture(t)
	f.setScreen(t, "perm-tab-yes", nil)
	editToken := f.promptToken(t)
	_, err = f.s.chatKeys(context.Background(), proto.ChatKeysParams{
		Session: "ph-app-1",
		Agent:   proto.AgentAgy,
		Token:   editToken,
		Keys:    []string{"3"},
	})
	requireCode(t, err, proto.CodeInvalidParams)
	if strings.Contains(f.invoked(t), "\nsend-keys\n") {
		t.Fatal("disallowed key 3 sent on editing permission screen")
	}

	// Untrusted dialog has unknown agent state: chat.keys must refuse without sending keys.
	f = newAgyActionFixture(t)
	f.setScreen(t, "untrusted-dialog", nil)
	got, err = f.s.chatKeys(context.Background(), proto.ChatKeysParams{
		Session: "ph-app-1",
		Agent:   proto.AgentAgy,
		Token:   strings.Repeat("a", proto.ChatTokenHexChars),
		Keys:    []string{"Enter"},
	})
	if err != nil || got != (proto.ChatActionResult{Reason: proto.ChatReasonUnknown}) {
		t.Fatalf("untrusted chat.keys: %+v, %v", got, err)
	}
	if strings.Contains(f.invoked(t), "\nsend-keys\n") {
		t.Fatal("untrusted dialog received keys")
	}
}

func TestAgyChatFileApprovalKeys(t *testing.T) {
	for _, tc := range []struct {
		fixture          string
		allowed, refused []string
	}{
		{"file-edit-24", []string{"1", "2"}, []string{"3", "Escape", "Enter", "Tab"}},
		{"file-create-open", []string{"1", "2"}, []string{"3", "Escape", "Enter", "Tab"}},
		{"file-edit-fulldiff", []string{"Escape", "Up", "Down"}, []string{"1", "2", "Enter", "Tab", "c", "d", "n"}},
		{"perm-review-hint", []string{"1", "2", "4", "Escape"}, []string{"3", "Tab"}},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			f := newAgyActionFixture(t)
			f.setScreen(t, tc.fixture, nil)
			params := proto.ChatKeysParams{Session: "ph-app-1", Agent: proto.AgentAgy, Token: f.promptToken(t)}
			for _, key := range tc.refused {
				params.Keys = []string{key}
				_, err := f.s.chatKeys(context.Background(), params)
				requireCode(t, err, proto.CodeInvalidParams)
			}
			for _, key := range tc.allowed {
				params.Keys = []string{key}
				got, err := f.s.chatKeys(context.Background(), params)
				if err != nil || !got.Sent {
					t.Fatalf("chat.keys %q = %+v, %v", key, got, err)
				}
			}
			if sent := chatFillSentKeys(f.invoked(t)); !slices.Equal(sent, tc.allowed) {
				t.Errorf("sent keys = %v, want %v", sent, tc.allowed)
			}
		})
	}
}

func TestAgyChatFillSequence(t *testing.T) {
	for _, tc := range []struct {
		name, start, focused, filled, text string
		keys                               []string
	}{
		{
			name:    "single select write-in",
			start:   "q-single-open",
			focused: "q-single-focus",
			filled:  "q-single-filled",
			text:    "西柚\r\n少糖",
			keys:    []string{"3", "Enter"},
		},
		{
			name:    "single select write-in at the terminal's cursor (agy 1.5.18)",
			start:   "q-cursor-open",
			focused: "q-cursor-focus",
			filled:  "q-cursor-filled",
			text:    "MariaDB 11 自己选的",
			keys:    []string{"4", "Enter"},
		},
		{
			name:    "multi select write-in preserves checked box",
			start:   "q-multi-ticked",
			focused: "q-multi-focus",
			filled:  "q-multi-filled",
			text:    "CustomFeat",
			keys:    []string{"Down", "Down", "Enter", "Enter"},
		},
		{
			name:    "multi select already on write-in",
			start:   "q-multi-on-writein",
			focused: "q-multi-focus",
			filled:  "q-multi-filled",
			text:    "CustomFeat",
			keys:    []string{"Enter", "Enter"},
		},
		{
			name:    "permission deny from first option",
			start:   "perm-open",
			focused: "perm-tab-no",
			filled:  "perm-tab-filled",
			text:    "Do not run echo; reply ONLY with AMENDED_FEEDBACK_RECEIVED",
			keys:    []string{"Down", "Down", "Down", "Tab", "Enter"},
		},
		{
			name:    "permission deny of a command denied before, its always-deny choices below",
			start:   "perm-denied-open",
			focused: "perm-denied-tab",
			filled:  "perm-denied-filled",
			text:    "Not now. Reply with exactly: DENIED-L3",
			keys:    []string{"Down", "Down", "Down", "Tab", "Enter"},
		},
		{
			name:    "permission deny already on No",
			start:   "perm-no",
			focused: "perm-tab-no",
			filled:  "perm-tab-filled",
			text:    "Do not run echo; reply ONLY with AMENDED_FEEDBACK_RECEIVED",
			keys:    []string{"Tab", "Enter"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyActionFixture(t)
			f.setScreen(t, tc.start, nil)
			token := f.promptToken(t)
			if tc.start == "q-multi-on-writein" {
				// Match option 1 ticked in q-multi-focus / q-multi-filled.
				f.setScreen(t, tc.start, func(_ *agyPromptFixture, raw *string) {
					*raw = strings.Replace(*raw, "1. [ ] Auth", "1. [x] Auth", 1)
				})
				token = f.promptToken(t)
			} else if tc.start == "perm-open" {
				f.setScreen(t, tc.start, func(_ *agyPromptFixture, raw *string) {
					*raw = strings.ReplaceAll(*raw, "fx-alpha.txt", "fx-beta.txt")
				})
				token = f.promptToken(t)
			}
			wait := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if d == chatFillPoll {
					if strings.Contains(f.invoked(t), "\npaste-buffer\n") {
						f.setScreen(t, tc.filled, nil)
					} else {
						f.setScreen(t, tc.focused, nil)
					}
				}
				return wait(ctx, d)
			}
			got, err := f.s.chatFill(context.Background(), proto.ChatFillParams{
				Session: "ph-app-1",
				Agent:   proto.AgentAgy,
				Token:   token,
				Text:    tc.text,
			})
			if err != nil || got != (proto.ChatSendResult{Sent: true}) {
				t.Fatalf("chat.fill: %+v, %v", got, err)
			}
			if sent := chatFillSentKeys(f.invoked(t)); !slices.Equal(sent, tc.keys) {
				t.Fatalf("keys = %v, want %v", sent, tc.keys)
			}
			pasted, err := os.ReadFile(f.pasted)
			if err != nil || string(pasted) != proto.NormalizeChatText(tc.text) {
				t.Fatalf("pasted = %q (%v), want %q", pasted, err, proto.NormalizeChatText(tc.text))
			}
		})
	}
}

func TestAgyChatFillRefusalsAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name, screen, want string
	}{
		{"editing permission yes", "perm-tab-yes", proto.ChatReasonNoInput},
		{"editing permission no", "perm-tab-no", proto.ChatReasonNoInput},
		{"editing single write-in", "q-single-focus", proto.ChatReasonNoInput},
		{"file edit", "file-edit-24", proto.ChatReasonNoInput},
		{"file creation", "file-create-open", proto.ChatReasonNoInput},
		{"full diff", "file-edit-fulldiff", proto.ChatReasonNoInput},
		{"idle composer", "idle-after-perm", proto.ChatReadyIdle},
		{"running spinner", "running-empty", proto.ChatReadyRunning},
		{"untrusted dialog", "untrusted-dialog", proto.ChatReasonUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyActionFixture(t)
			token := f.promptToken(t)
			f.setScreen(t, tc.screen, nil)
			if tc.want == proto.ChatReasonNoInput {
				token = f.promptToken(t)
			}
			got, err := f.s.chatFill(context.Background(), proto.ChatFillParams{
				Session: "ph-app-1", Agent: proto.AgentAgy, Token: token, Text: "test",
			})
			if err != nil || got != (proto.ChatSendResult{Reason: tc.want}) {
				t.Fatalf("chat.fill: %+v, %v, want %s", got, err, tc.want)
			}
			if strings.Contains(f.invoked(t), "\nsend-keys\n") || strings.Contains(f.invoked(t), "\nload-buffer\n") {
				t.Fatal("refused chat.fill sent keys or pasted")
			}
		})
	}

	t.Run("focus timeout does not paste", func(t *testing.T) {
		f := newAgyActionFixture(t)
		f.setScreen(t, "q-single-open", nil)
		token := f.promptToken(t)
		got, err := f.s.chatFill(context.Background(), proto.ChatFillParams{
			Session: "ph-app-1", Agent: proto.AgentAgy, Token: token, Text: "西柚",
		})
		if err != nil || got != (proto.ChatSendResult{Reason: proto.ChatReasonFocus}) {
			t.Fatalf("chat.fill: %+v, %v", got, err)
		}
		if strings.Contains(f.invoked(t), "\nload-buffer\n") {
			t.Fatal("pasted without focus")
		}
	})

	t.Run("unconfirmed paste reports pasted without Enter", func(t *testing.T) {
		f := newAgyActionFixture(t)
		f.setScreen(t, "q-single-open", nil)
		token := f.promptToken(t)
		wait := f.s.chatDelay
		f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
			if d == chatFillPoll {
				f.setScreen(t, "q-single-focus", nil)
			}
			return wait(ctx, d)
		}
		got, err := f.s.chatFill(context.Background(), proto.ChatFillParams{
			Session: "ph-app-1", Agent: proto.AgentAgy, Token: token, Text: "西柚",
		})
		if err != nil || got != (proto.ChatSendResult{Reason: proto.ChatReasonUnconfirmed, Pasted: true}) {
			t.Fatalf("chat.fill: %+v, %v", got, err)
		}
		if sent := chatFillSentKeys(f.invoked(t)); !slices.Equal(sent, []string{"3"}) {
			t.Fatalf("keys = %v, want [3] without final Enter", sent)
		}
	})

	t.Run("numbered free-text answer 1. Feature is confirmed and submitted", func(t *testing.T) {
		f := newAgyActionFixture(t)
		f.setScreen(t, "q-single-open", nil)
		token := f.promptToken(t)
		wait := f.s.chatDelay
		f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
			if d == chatFillPoll {
				if strings.Contains(f.invoked(t), "\npaste-buffer\n") {
					f.setScreen(t, "q-single-focus", func(_ *agyPromptFixture, raw *string) {
						*raw = strings.Replace(*raw, "  \x1b[7m\x1b[37m \x1b[0m", "  1. Feature\x1b[7m\x1b[37m \x1b[0m", 1)
					})
				} else {
					f.setScreen(t, "q-single-focus", nil)
				}
			}
			return wait(ctx, d)
		}
		got, err := f.s.chatFill(context.Background(), proto.ChatFillParams{
			Session: "ph-app-1", Agent: proto.AgentAgy, Token: token, Text: "1. Feature",
		})
		if err != nil || got != (proto.ChatSendResult{Sent: true}) {
			t.Fatalf("numbered text chat.fill: %+v, %v", got, err)
		}
	})

	t.Run("narrow 44-col wrapped permission deny label confirms focus and text", func(t *testing.T) {
		const cols = 44
		rule := strings.Repeat("─", cols)
		padRows := func(lines []string) string {
			for len(lines) < 20 {
				lines = append(lines, "")
			}
			return strings.Join(lines, "\n") + "\n"
		}
		openScreen := padRows([]string{
			"Command",
			rule,
			"",
			"Requesting permission for:",
			"   touch fx-beta.txt",
			"",
			"Run this command?",
			"  1. Yes, run command",
			"  2. Yes, allow in this conversation",
			"  3. Yes, allow (Persist to settings.json)",
			"> 4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Amend",
			"accept-edits · Flash · low",
		})
		focusedScreen := padRows([]string{
			"Command",
			rule,
			"",
			"Requesting permission for:",
			"   touch fx-beta.txt",
			"",
			"Run this command?",
			"  1. Yes, run command",
			"  2. Yes, allow in this conversation",
			"  3. Yes, allow (Persist to settings.json)",
			"> 4. No, and tell Antigravity CLI what to",
			"  do differently",
			"    > \x1b[7m \x1b[0m",
			"",
			"  enter Submit",
			"accept-edits · Flash · low",
		})
		filledScreen := strings.Replace(focusedScreen, "    > \x1b[7m \x1b[0m", "    > Use printf\x1b[7m \x1b[0m", 1)

		f := newAgyActionFixture(t)
		writeNarrow := func(raw string) {
			_, plainLines := parseChatScreen(strings.Split(strings.TrimSuffix(raw, "\n"), "\n"))
			plain := strings.Join(plainLines, "\n") + "\n"
			writeTestFile(t, f.promptPlain, fmt.Sprintf("%d 20 0 100 0 14 0\n%s", cols, plain))
			writeTestFile(t, f.promptContent, fmt.Sprintf("%d 20 0 100 %%1 0 0 14 0\n%s", cols, raw))
			writeTestFile(t, f.fill, fmt.Sprintf("%d 20 0 100 %%1 0 0 14 1 0\n%s", cols, raw))
		}
		writeNarrow(openScreen)
		token := f.promptToken(t)
		wait := f.s.chatDelay
		f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
			if d == chatFillPoll {
				if strings.Contains(f.invoked(t), "\npaste-buffer\n") {
					writeNarrow(filledScreen)
				} else {
					writeNarrow(focusedScreen)
				}
			}
			return wait(ctx, d)
		}
		got, err := f.s.chatFill(context.Background(), proto.ChatFillParams{
			Session: "ph-app-1", Agent: proto.AgentAgy, Token: token, Text: "Use printf",
		})
		if err != nil || got != (proto.ChatSendResult{Sent: true}) {
			t.Fatalf("narrow deny chat.fill: %+v, %v", got, err)
		}
	})
}

func TestAgyChatReadyAndInterruptByScreenState(t *testing.T) {
	for _, tc := range []struct {
		name, screen           string
		wantReady              proto.ChatReadyResult
		wantInterrupt          proto.ChatActionResult
		expectEscapeOnInterupt bool
	}{
		{
			name:                   "running empty composer",
			screen:                 "running-empty",
			wantReady:              proto.ChatReadyResult{Ready: true},
			wantInterrupt:          proto.ChatActionResult{Sent: true},
			expectEscapeOnInterupt: true,
		},
		{
			name:                   "running with draft",
			screen:                 "running-draft",
			wantReady:              proto.ChatReadyResult{Ready: true},
			wantInterrupt:          proto.ChatActionResult{Sent: true},
			expectEscapeOnInterupt: true,
		},
		{
			name:          "idle composer",
			screen:        "idle-after-perm",
			wantReady:     proto.ChatReadyResult{Reason: proto.ChatReadyIdle},
			wantInterrupt: proto.ChatActionResult{Reason: proto.ChatReadyIdle},
		},
		{
			name:          "waiting permission",
			screen:        "perm-open",
			wantReady:     proto.ChatReadyResult{Reason: proto.ChatReadyWaiting},
			wantInterrupt: proto.ChatActionResult{Reason: proto.ChatReadyWaiting},
		},
		{
			name:          "untrusted folder dialog never receives Escape",
			screen:        "untrusted-dialog",
			wantReady:     proto.ChatReadyResult{Reason: proto.ChatReadyIdle},
			wantInterrupt: proto.ChatActionResult{Reason: proto.ChatReasonUnknown},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyActionFixture(t)
			f.setScreen(t, tc.screen, nil)
			ready, err := f.s.chatReady(context.Background(), proto.ChatReadyParams{
				Session: "ph-app-1", Agent: proto.AgentAgy, Interrupt: true,
			})
			if err != nil || ready != tc.wantReady {
				t.Fatalf("chat.ready(interrupt): %+v, %v, want %+v", ready, err, tc.wantReady)
			}
			interrupted, err := f.s.chatInterrupt(context.Background(), proto.ChatInterruptParams{
				Session: "ph-app-1", Agent: proto.AgentAgy,
			})
			if err != nil || interrupted != tc.wantInterrupt {
				t.Fatalf("chat.interrupt: %+v, %v, want %+v", interrupted, err, tc.wantInterrupt)
			}
			sent := chatFillSentKeys(f.invoked(t))
			if tc.expectEscapeOnInterupt {
				if !slices.Equal(sent, []string{"Escape"}) {
					t.Fatalf("keys = %v, want [Escape]", sent)
				}
			} else if len(sent) != 0 {
				t.Fatalf("unexpected keys sent: %v", sent)
			}
		})
	}
}
