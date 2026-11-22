package helper

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func (f *chatActionFixture) fillScreen(t *testing.T, name string, edit func(*claudeFillFixture, *string)) {
	t.Helper()
	for _, fixture := range claudeFillFixtures(t) {
		if fixture.Name != name {
			continue
		}
		raw := claudeFillANSI(t, name)
		if edit != nil {
			edit(&fixture, &raw)
		}
		header := fmt.Sprintf("%d %d 0 100 %%1 0", fixture.Cols, fixture.Rows)
		writeTestFile(t, f.prompt, header+"\n"+raw)
		writeTestFile(t, f.fill, fmt.Sprintf("%s %d %d 1\n%s", header, fixture.Cursor.X, fixture.Cursor.Y, raw))
		return
	}
	t.Fatalf("unknown fixture %s", name)
}

func (f *chatActionFixture) fillParams(t *testing.T, text string) proto.ChatFillParams {
	t.Helper()
	prompt, err := f.s.chatPrompt(context.Background(), proto.ChatPromptParams{Session: "ph-app-1", Agent: proto.AgentClaude, Content: true})
	if err != nil || prompt.Screen == nil {
		t.Fatalf("chat.prompt: screen present=%v; error=%v", prompt.Screen != nil, err)
	}
	return proto.ChatFillParams{Session: "ph-app-1", Agent: proto.AgentClaude, Token: prompt.Screen.Token, Text: text}
}

func chatFillInsertBlank(f *claudeFillFixture, raw *string, before string) {
	screen := strings.Replace(*raw, before, "\n"+before, 1)
	screen = strings.TrimSuffix(screen, "\n")
	// Keep the pane height while shifting the cursor down with the input.
	*raw = screen[:strings.LastIndexByte(screen, '\n')+1]
	f.Cursor.Y++
}

func chatFillScrollHeader(f *claudeFillFixture, raw *string, drop int) {
	lines := strings.Split(*raw, "\n")
	_, plain := parseChatScreen(lines)
	first := claudePromptFirst(plain, f.Cols, true)
	for drop > 0 {
		if strings.TrimSpace(plain[first]) != "" {
			drop--
		}
		first++
	}
	*raw = strings.Join(lines[first:], "\n")
	f.Cursor.Y -= first
}

func TestChatFillSequence(t *testing.T) {
	const planText = "第二步改成先写测试\n第三步再实现"
	const planTextThreeLines = "第二步改成先写测试\n再复核一次\n第三步再实现"
	for _, tc := range []struct {
		name, start, focused, filled, text string
		keys                               []string
		editFocused, editFilled            func(*claudeFillFixture, *string)
	}{
		{"single", "q-start", "q-focus", "q-lines", "第一行\r\nsecond\x1b line \t", []string{"4", "Enter"}, nil, nil},
		{"single already focused", "q-focus", "q-focus", "q-emoji", "粘贴进来的一句话 🎉", []string{"Enter"}, nil, nil},
		{"single with blank line", "q-start", "q-focus", "q-lines", "第一行\n\nsecond line", []string{"4", "Enter"}, nil, func(f *claudeFillFixture, raw *string) {
			chatFillInsertBlank(f, raw, "     second line")
		}},
		{"multi", "m-start", "m-focus", "m-typed", "自定义功能", []string{"Down", "Down", "Down", "Up"}, nil, nil},
		{"deny", "b-start", "b-tab", "b-filled", "不要用 echo\n改用 printf", []string{"Down", "Down", "Tab", "Enter"}, nil, nil},
		{"deny one header row scrolled", "b-start", "b-tab", "b-filled", "不要用 echo\n改用 printf", []string{"Down", "Down", "Tab", "Enter"}, nil, func(f *claudeFillFixture, raw *string) {
			chatFillScrollHeader(f, raw, 1)
		}},
		{"deny already on No", "b-no", "b-tab", "b-filled", "不要用 echo\n改用 printf", []string{"Tab", "Enter"}, nil, nil},
		{"revise", "plan-start", "plan-focus", "plan-filled", planText, []string{"3", "Enter"}, nil, nil},
		{"revise one header row scrolled before paste", "plan-start", "plan-focus", "plan-filled", planText, []string{"3", "Enter"}, func(f *claudeFillFixture, raw *string) {
			// A longer footer grows the lower portion while the field is still empty.
			*raw += "   Esc to cancel\n"
			chatFillScrollHeader(f, raw, 1)
		}, nil},
		{"revise one header row scrolled", "plan-start", "plan-focus", "plan-filled", planText, []string{"3", "Enter"}, nil, func(f *claudeFillFixture, raw *string) {
			// plan-filled already has one more input row than plan-start.
			chatFillScrollHeader(f, raw, 1)
		}},
		{"revise two header rows scrolled", "plan-start", "plan-focus", "plan-filled", planTextThreeLines, []string{"3", "Enter"}, nil, func(f *claudeFillFixture, raw *string) {
			*raw = strings.Replace(*raw, "        第三步再实现", "        再复核一次\n        第三步再实现", 1)
			f.Cursor.Y++
			chatFillScrollHeader(f, raw, 2)
		}},
		{"visible prefix", "q-start", "q-focus", "q-lines", "第一行\nsecond line plus more text", []string{"4", "Enter"}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "waiting")
			f.fillScreen(t, tc.start, nil)
			p := f.fillParams(t, tc.text)
			wait := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if d == chatFillPoll {
					if strings.Contains(f.invoked(t), "\npaste-buffer\n") {
						f.fillScreen(t, tc.filled, tc.editFilled)
					} else {
						f.fillScreen(t, tc.focused, tc.editFocused)
					}
				}
				return wait(ctx, d)
			}
			result, err := f.s.chatFill(context.Background(), p)
			if err != nil || result != (proto.ChatSendResult{Sent: true}) {
				t.Fatalf("chat.fill: %+v, %v", result, err)
			}
			f.verifyInputTime(t, true)
			calls := f.invoked(t)
			keys := chatFillSentKeys(calls)
			if !slices.Equal(keys, tc.keys) {
				t.Errorf("keys %v, want %v", keys, tc.keys)
			}
			if strings.Count(calls, "\nsend-keys\n-t\n%1\n") != len(tc.keys) ||
				!regexp.MustCompile("\npaste-buffer\n-p\n-r\n-d\n-b\n[^\n]+\n-t\n%1\n").MatchString(calls) {
				t.Fatal("fill keys or paste did not target the checked pane %1")
			}
			load := strings.Index(calls, "\nload-buffer\n")
			paste := strings.Index(calls, "\npaste-buffer\n-p\n-r\n-d\n-b\n")
			if load < 0 || paste <= load || !slices.Equal(chatFillSentKeys(calls[:load]), tc.keys[:len(tc.keys)-1]) ||
				!slices.Equal(chatFillSentKeys(calls[paste:]), tc.keys[len(tc.keys)-1:]) {
				t.Fatal("wrong arrival, bracketed paste or finish order")
			}
			got, err := os.ReadFile(f.pasted)
			if err != nil || string(got) != proto.NormalizeChatText(tc.text) || strings.Contains(calls, tc.text) {
				t.Fatal("paste did not use normalized text on stdin")
			}
			var wantWaits []time.Duration
			for i := 2; i < len(tc.keys); i++ {
				wantWaits = append(wantWaits, chatKeyInterval)
			}
			wantWaits = append(wantWaits, chatFillPoll, chatFillPoll)
			if !slices.Equal(f.waits, wantWaits) {
				t.Errorf("waits = %v, want %v", f.waits, wantWaits)
			}
		})
	}
}

var chatFillKeyCall = regexp.MustCompile(`send-keys\n-t\n[^\n]+\n([^\n]+)\n`)

func chatFillSentKeys(calls string) []string {
	var keys []string
	for _, match := range chatFillKeyCall.FindAllStringSubmatch(calls, -1) {
		keys = append(keys, match[1])
	}
	return keys
}

func TestChatFillInitialRefusals(t *testing.T) {
	for _, tc := range []struct{ name, start, reason string }{
		{"no input", "b-middle", proto.ChatReasonNoInput},
		{"editing permission", "b-tab", proto.ChatReasonNoInput},
		{"editing multi", "m-focus", proto.ChatReasonNoInput},
		{"draft", "q-typed", proto.ChatReadyDraft},
		{"unfocused draft", "q-away", proto.ChatReadyDraft},
		{"placeholder as draft", "q-start", proto.ChatReadyDraft},
		{"changed", "q-start", proto.ChatReasonChanged},
		{"busy", "q-start", proto.ChatReasonBusy},
		{"agent idle", "q-start", proto.ChatReadyIdle},
		{"agent running", "q-start", proto.ChatReadyRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "waiting")
			f.fillScreen(t, tc.start, nil)
			if tc.name == "placeholder as draft" {
				f.fillScreen(t, tc.start, func(_ *claudeFillFixture, raw *string) {
					*raw = strings.Replace(*raw, "4. Type something.", "4. \x1b[39mType something.", 1)
				})
			}
			p := f.fillParams(t, "example")
			switch tc.name {
			case "changed":
				f.fillScreen(t, "q-focus", nil)
			case "busy":
				lock, busy, err := f.s.lockChatPane(100)
				if err != nil || busy {
					t.Fatalf("taking fixture lock: busy=%t, error=%v", busy, err)
				}
				defer lock.Close()
			case "agent idle":
				f.state(t, "idle")
			case "agent running":
				f.state(t, "busy")
			}
			got, err := f.s.chatFill(context.Background(), p)
			if err != nil || got != (proto.ChatSendResult{Reason: tc.reason}) {
				t.Fatalf("chat.fill: %+v, %v, want %s", got, err, tc.reason)
			}
			calls := f.invoked(t)
			if strings.Contains(calls, "\nsend-keys\n") || strings.Contains(calls, "\nload-buffer\n") {
				t.Fatal("refused initial state received input")
			}
		})
	}
}

func TestChatFillConfirmationFailures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		paste    bool
		edit     func(*claudeFillFixture, *string)
		observed string
	}{
		{"never focused", false, nil, "q-start"},
		{"cursor on another row", false, func(f *claudeFillFixture, _ *string) { f.Cursor.Y-- }, "q-focus"},
		{"no reverse", false, func(_ *claudeFillFixture, raw *string) { *raw = strings.ReplaceAll(*raw, "\x1b[7m", "") }, "q-focus"},
		{"new draft", false, nil, "q-typed"},
		{"changed question", false, func(_ *claudeFillFixture, raw *string) {
			*raw = strings.Replace(*raw, "Which database", "What database", 1)
		}, "q-focus"},
		{"changed option", false, func(_ *claudeFillFixture, raw *string) { *raw = strings.Replace(*raw, "SQLite", "Redis", 1) }, "q-focus"},
		{"changed detail", false, func(_ *claudeFillFixture, raw *string) { *raw = strings.Replace(*raw, "embedded", "hosted", 1) }, "q-focus"},
		{"still placeholder", true, nil, "q-focus"},
		{"unrelated text", true, nil, "q-typed"},
		{"text lost focus", true, nil, "q-away"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "waiting")
			f.fillScreen(t, "q-start", nil)
			p := f.fillParams(t, "第一行\nsecond line")
			wait := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if d == chatFillPoll {
					if tc.paste && !strings.Contains(f.invoked(t), "\npaste-buffer\n") {
						f.fillScreen(t, "q-focus", nil)
					} else {
						f.fillScreen(t, tc.observed, tc.edit)
					}
				}
				return wait(ctx, d)
			}
			got, err := f.s.chatFill(context.Background(), p)
			reason, waits := proto.ChatReasonFocus, int(chatFillTimeout/chatFillPoll)
			if tc.paste {
				reason = proto.ChatReasonUnconfirmed
				waits++
			}
			if err != nil || got != (proto.ChatSendResult{Reason: reason, Pasted: tc.paste}) {
				t.Fatalf("chat.fill: %+v, %v, want %s, pasted=%v", got, err, reason, tc.paste)
			}
			calls := f.invoked(t)
			if !slices.Equal(chatFillSentKeys(calls), []string{"4"}) ||
				strings.Contains(calls, "\npaste-buffer\n") != tc.paste ||
				len(f.waits) != waits {
				t.Fatal("refused confirmation wrote unexpected input or waited incorrectly")
			}
		})
	}
}

func TestChatFillRejectsChangedHeaderOrUncheckedInput(t *testing.T) {
	changeCommand := func(_ *claudeFillFixture, raw *string) {
		*raw = strings.ReplaceAll(*raw, "echo s31 > bash.txt", "echo s32 > bash.txt")
	}
	for _, tc := range []struct {
		name, start, focused, filled, text string
		arrival                            []string
		editFocus, editFilled              func(*claudeFillFixture, *string)
	}{
		{"permission command before paste", "b-start", "b-tab", "b-filled", "不要用 echo\n改用 printf",
			[]string{"Down", "Down", "Tab"}, changeCommand, nil},
		{"permission command after paste with taller input", "b-start", "b-tab", "b-filled", "不要用 echo\n改用 printf",
			[]string{"Down", "Down", "Tab"}, nil, func(f *claudeFillFixture, raw *string) {
				chatFillScrollHeader(f, raw, 1)
				changeCommand(f, raw)
			}},
		{"unchecked input", "m-start", "m-focus", "m-typed", "自定义功能",
			[]string{"Down", "Down", "Down"}, nil, func(_ *claudeFillFixture, raw *string) {
				*raw = strings.Replace(*raw, "[✔]", "[ ]", 1)
			}},
		{"plan header scrolled without growth", "plan-start", "plan-focus", "plan-filled", "第二步改成先写测试\n第三步再实现",
			[]string{"3"}, func(f *claudeFillFixture, raw *string) { chatFillScrollHeader(f, raw, 1) }, nil},
		{"plan header scrolled more than input grew", "plan-start", "plan-focus", "plan-filled", "第二步改成先写测试\n第三步再实现",
			[]string{"3"}, nil, func(f *claudeFillFixture, raw *string) { chatFillScrollHeader(f, raw, 2) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "waiting")
			f.fillScreen(t, tc.start, nil)
			p := f.fillParams(t, tc.text)
			wait := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if d == chatFillPoll {
					if strings.Contains(f.invoked(t), "\npaste-buffer\n") {
						f.fillScreen(t, tc.filled, tc.editFilled)
					} else {
						f.fillScreen(t, tc.focused, tc.editFocus)
					}
				}
				return wait(ctx, d)
			}
			want := proto.ChatSendResult{Reason: proto.ChatReasonFocus}
			if tc.editFocus == nil {
				want = proto.ChatSendResult{Reason: proto.ChatReasonUnconfirmed, Pasted: true}
			}
			got, err := f.s.chatFill(context.Background(), p)
			calls := f.invoked(t)
			if err != nil || got != want {
				t.Fatalf("chat.fill: %+v, %v, want %+v", got, err, want)
			}
			if keys := chatFillSentKeys(calls); !slices.Equal(keys, tc.arrival) ||
				strings.Contains(calls, "\npaste-buffer\n") != want.Pasted {
				t.Fatalf("unexpected sequence: keys=%v", keys)
			}
		})
	}
}

func TestChatFillConfirmationErrors(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		afterPaste    bool
		want          proto.ChatSendResult
		wantError     bool
	}{
		{"capture before paste", "display-message", false, proto.ChatSendResult{}, true},
		{"capture after paste", "display-message", true, proto.ChatSendResult{Reason: proto.ChatReasonUnconfirmed, Pasted: true}, false},
		{"cancel after paste", "", true, proto.ChatSendResult{}, true},
		{"finish key", "send-keys", true, proto.ChatSendResult{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := newChatActionFixture(t)
			f.state(t, "waiting")
			f.fillScreen(t, "q-focus", nil)
			p := f.fillParams(t, "第一行\nsecond line")
			wait := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if d == chatFillPoll && strings.Contains(f.invoked(t), "\npaste-buffer\n") == tc.afterPaste {
					if tc.command == "" {
						cancel()
					} else {
						writeTestFile(t, f.failure, tc.command)
						f.fillScreen(t, "q-lines", nil)
					}
				}
				return wait(ctx, d)
			}
			got, err := f.s.chatFill(ctx, p)
			if tc.wantError {
				requireCode(t, err, proto.CodeInternalError)
			} else if err != nil {
				t.Fatal(err)
			}
			calls := f.invoked(t)
			if got != tc.want || strings.Contains(calls, "\npaste-buffer\n") != tc.afterPaste ||
				strings.Contains(calls, "\nsend-keys\n") != (tc.command == "send-keys") {
				t.Fatalf("chat.fill: %+v, want %+v, or unexpected action", got, tc.want)
			}
		})
	}
}

func TestChatFillRequiresBracketedPaste(t *testing.T) {
	f := newChatActionFixture(t)
	f.state(t, "waiting")
	f.fillScreen(t, "q-focus", nil)
	raw, err := os.ReadFile(f.fill)
	if err != nil {
		t.Fatal(err)
	}
	header, screen, _ := strings.Cut(string(raw), "\n")
	writeTestFile(t, f.fill, strings.TrimSuffix(header, " 1")+" 0\n"+screen)
	p := f.fillParams(t, "multiple\nlines")
	got, err := f.s.chatFill(context.Background(), p)
	if err != nil || got != (proto.ChatSendResult{Reason: proto.ChatReasonFocus}) {
		t.Fatalf("chat.fill: %+v, %v", got, err)
	}
	if calls := f.invoked(t); strings.Contains(calls, "\nload-buffer\n") || len(chatFillSentKeys(calls)) != 0 {
		t.Fatal("input sent while bracketed paste was disabled")
	}
}

func TestSentinelChatFill(t *testing.T) {
	f := newChatActionFixture(t)
	f.state(t, "waiting")
	const payload = "PRIVATE_FILL_TEXT_SENTINEL"
	const screen = "PRIVATE_FILL_SCREEN_SENTINEL"
	f.fillScreen(t, "q-focus", func(_ *claudeFillFixture, raw *string) {
		*raw = strings.Replace(*raw, "Which database should I use?", screen, 1)
	})
	p := f.fillParams(t, payload)
	peer := newServePeer(t, f.s.cli.env, "--tmux-socket", f.s.tmux.socket)
	peer.hello(t)
	bad := p
	bad.Agent = "future"
	requireCode(t, peer.call(proto.MethodChatFill, bad, nil), proto.CodeUnsupported)
	bad = p
	bad.Text = "\t\x1b"
	requireCode(t, peer.call(proto.MethodChatFill, bad, nil), proto.CodeInvalidParams)
	invalidUTF8 := fmt.Sprintf(`{"session":"%s","agent":"claude","token":"%s","text":"%s"}`, p.Session, p.Token, payload+"\xff")
	_, invalidErr, _ := f.s.handleMethods(context.Background(), &proto.Request{Method: proto.MethodChatFill, Params: []byte(invalidUTF8)})
	requireCode(t, invalidErr, proto.CodeInvalidParams)
	requireCode(t, peer.call(proto.MethodChatFill, map[string]any{"session": map[string]string{payload: screen}}, nil), proto.CodeInvalidParams)
	writeTestFile(t, f.failure, "paste-buffer")
	err := peer.call(proto.MethodChatFill, p, nil)
	e := requireCode(t, err, proto.CodeInternalError)
	if e.Message != "chat action failed" {
		t.Fatalf("unexpected error message: %v", e)
	}
	for _, sentinel := range []string{payload, screen, "PRIVATE_ERROR_SENTINEL"} {
		if strings.Contains(err.Error(), sentinel) || strings.Contains(peer.logs.String(), sentinel) || strings.Contains(f.invoked(t), sentinel) {
			t.Fatal("chat.fill exposed private content")
		}
	}
	if calls := f.invoked(t); !strings.Contains(calls, "\npaste-buffer\n") || !strings.Contains(calls, "\ndelete-buffer\n") ||
		strings.Contains(calls, "\nsend-keys\n") {
		t.Fatal("failed paste did not clean up or attempted submit")
	}
}
