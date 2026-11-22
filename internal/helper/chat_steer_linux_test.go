package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func (f *chatActionFixture) steer(t *testing.T, kind, state string, sendNow bool) {
	t.Helper()
	if kind == proto.AgentCodex {
		writeChatReadyProcs(t, f.s.cli.env.ProcRoot, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
	}
	f.s.steerFor = func(got string, pid int) agentSteerState {
		if got != kind || pid != 200 {
			t.Fatalf("steer for kind=%q pid=%d", got, pid)
		}
		return agentSteerState{Steer: state, SendNow: sendNow, Withdraw: true}
	}
}

func (f *chatActionFixture) steerTicks(run func(int)) {
	i := 0
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		f.waits = append(f.waits, d)
		f.now = f.now.Add(d)
		i++
		run(i)
		return ctx.Err()
	}
}

const (
	steerRunningRow = "• Inspecting (1h 2m 3s • esc to interrupt) · 1 background terminal"
	steerEmptyBox   = "\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m"
)

func (f *chatActionFixture) steerScreen(t *testing.T, cols, x, y, visible int, screen string) {
	t.Helper()
	writeTestFile(t, f.capture, fmt.Sprintf("100 0 0 %d %d %d %d %d %%1 1\n",
		cols, strings.Count(screen, "\n"), x, y, visible)+screen)
}

func (f *chatActionFixture) codexSteerScreen(t *testing.T, running bool, items []string, draft string) {
	t.Helper()
	rows := []string{""}
	if running {
		rows = append(rows, steerRunningRow, "")
	}
	rows = append(rows, items...)
	cursorX, cursorY := 2, len(rows)
	if draft == "" {
		rows = append(rows, steerEmptyBox)
	} else {
		lines := strings.Split(draft, "\n")
		rows = append(rows, "\x1b[1m›\x1b[0m "+lines[0])
		for _, line := range lines[1:] {
			rows = append(rows, "  "+line)
			cursorY++
		}
		cursorX += len([]rune(lines[len(lines)-1]))
	}
	rows = append(rows, "", "", "")
	f.steerScreen(t, 120, cursorX, cursorY, 1, strings.Join(rows, "\n")+"\n")
}

func (f *chatActionFixture) claudeSteerText(t *testing.T, body string) {
	t.Helper()
	rows := strings.Split(strings.TrimSuffix(claudeReadyScreen(t, "empty"), "\n"), "\n")
	rows[27] = claudeComposerMarker + body
	f.steerScreen(t, 100, 2+len([]rune(body)), 27, 0, strings.Join(rows, "\n")+"\n")
}

func (f *chatActionFixture) claudeSteerRecord() string {
	return path.Join(f.config, "projects/-workspace-app", selfStateSessionID+".jsonl")
}

func steerQueueLine(op, text string) string {
	data, _ := json.Marshal(map[string]string{"type": "queue-operation", "operation": op, "content": text})
	return string(data) + "\n"
}

func (f *chatActionFixture) assertSteerKeys(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for _, command := range strings.Split(f.invoked(t), "\n-u\n") {
		_, args, ok := strings.Cut(command, "\nsend-keys\n-t\n")
		if ok {
			got = append(got, strings.Join(strings.Fields(args), " "))
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("send-keys calls %q, want %q", got, want)
	}
}

func TestChatSteerSend(t *testing.T) {
	for _, tc := range []struct {
		name, agent, timing, key string
		running, queued          bool
	}{
		{"Claude step", proto.AgentClaude, "step", "C-y", true, true},
		{"Claude accepted without new enqueue", proto.AgentClaude, "step", "C-y", true, false},
		{"Claude enqueue written after the box clears", proto.AgentClaude, "step", "C-y", true, true},
		{"Claude idle", proto.AgentClaude, "", "C-y", false, false},
		{"Codex step", proto.AgentCodex, "step", "C-y", true, true},
		{"Codex turn", proto.AgentCodex, "turn", "C-t", true, true},
		{"Codex completed without queue", proto.AgentCodex, "step", "C-y", true, false},
		{"Codex prompt after the box clears", proto.AgentCodex, "step", "C-y", true, false},
		{"Codex old queue item", proto.AgentCodex, "step", "C-y", true, false},
		{"Codex idle with turn timing", proto.AgentCodex, "turn", "C-y", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, tc.agent, proto.SteerReady, false)
			p := proto.ChatSendParams{Session: "ph-app-1", Agent: tc.agent, Running: tc.timing, Text: "please finish these edits"}
			record := f.claudeSteerRecord()
			if tc.agent == proto.AgentClaude {
				// An identical old enqueue must never confirm the new submission.
				writeTestFile(t, record, steerQueueLine("enqueue", p.Text))
				if tc.running {
					f.state(t, "busy")
				}
			} else {
				f.codexSteerScreen(t, tc.running, nil, "")
			}
			var oldItems []string
			if tc.name == "Codex old queue item" {
				oldItems = []string{codexQueueStepHeader, "  ↳ " + p.Text}
				f.codexSteerScreen(t, true, oldItems, "")
			}
			// Claude's batched record write lands a few polls after the box clears.
			late := tc.name == "Claude enqueue written after the box clears"
			f.steerTicks(func(poll int) {
				if late && poll == 6 {
					writeTestFile(t, record, steerQueueLine("enqueue", p.Text)+steerQueueLine("enqueue", p.Text))
				}
				// A prompt after the TUI took the text does not undo the send.
				if tc.name == "Codex prompt after the box clears" && poll >= 4 {
					f.codexSteerScreen(t, true, []string{"an unrecognized row"}, "")
					return
				}
				switch poll {
				case 1:
					if tc.agent == proto.AgentClaude {
						f.claudeSteerText(t, p.Text)
					} else {
						f.codexSteerScreen(t, tc.running, oldItems, p.Text)
					}
				case 2:
					if tc.agent == proto.AgentClaude {
						if tc.queued && !late {
							writeTestFile(t, record, steerQueueLine("enqueue", p.Text)+steerQueueLine("enqueue", p.Text))
						}
						f.screen(t, "empty")
					} else {
						items := oldItems
						if tc.queued {
							header := codexQueueStepHeader
							if tc.timing == "turn" {
								header = codexQueueTurnHeader
							}
							items = []string{header, "  ↳ please finish…"}
						}
						f.codexSteerScreen(t, tc.running && len(items) != 0, items, "")
					}
				case 3:
					if tc.agent == proto.AgentClaude {
						f.state(t, "busy")
					} else {
						f.codexSteerScreen(t, true, nil, "")
					}
				}
			})
			got, err := f.s.chatSend(t.Context(), p)
			if want := (proto.ChatSendResult{Sent: true, Queued: tc.queued}); err != nil || got != want {
				t.Fatalf("got %+v err=%v, want %+v", got, err, want)
			}
			f.assertSteerKeys(t, "%1 C-x "+tc.key)
			calls := f.invoked(t)
			if !strings.Contains(calls, "\npaste-buffer\n-p\n-d\n-b\n") || !strings.Contains(calls, "\n-t\n%1\n") ||
				strings.Contains(calls, p.Text) || strings.Contains(calls, "\nEnter\n") {
				t.Fatal("wrong paste target, payload placement, or submit key")
			}
			if !tc.running && len(f.waits) != 3 {
				t.Fatalf("idle submission returned before the new turn (%d waits)", len(f.waits))
			}
			sent := f.s.chatSentTexts(100)
			if tc.agent == proto.AgentCodex && !slices.Equal(sent, []string{p.Text}) || tc.agent == proto.AgentClaude && len(sent) != 0 {
				t.Fatal("sent text lookup differs")
			}
		})
	}
}

func TestChatSteerSendFallback(t *testing.T) {
	for _, tc := range []struct {
		name, agent, steer, timing, reason, key string
		running, draft, attachment              bool
	}{
		{name: "Claude old caller", agent: proto.AgentClaude, steer: proto.SteerReady, running: true, reason: "running"},
		{name: "Codex old caller", agent: proto.AgentCodex, steer: proto.SteerReady, running: true, reason: "running"},
		{name: "Claude setup idle", agent: proto.AgentClaude, steer: proto.SteerSetup, timing: "step", key: "=ph-app-1: Enter"},
		{name: "Codex restart idle", agent: proto.AgentCodex, steer: proto.SteerRestart, timing: "turn", key: "=ph-app-1: Enter"},
		{name: "Claude setup running", agent: proto.AgentClaude, steer: proto.SteerSetup, timing: "step", running: true, reason: "keys"},
		{name: "Codex restart running", agent: proto.AgentCodex, steer: proto.SteerRestart, timing: "turn", running: true, reason: "restart"},
		{name: "Claude running draft", agent: proto.AgentClaude, steer: proto.SteerReady, timing: "step", running: true, draft: true, reason: "draft"},
		{name: "Claude running attachments", agent: proto.AgentClaude, steer: proto.SteerReady, timing: "step", running: true, attachment: true, reason: "running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, tc.agent, tc.steer, false)
			p := proto.ChatSendParams{Session: "ph-app-1", Agent: tc.agent, Running: tc.timing, Text: "note"}
			if tc.agent == proto.AgentCodex {
				f.codexSteerScreen(t, tc.running, nil, "")
			} else {
				if tc.running {
					f.state(t, "busy")
				}
				if tc.draft {
					f.screen(t, "draft")
				}
			}
			if tc.attachment {
				file := path.Join(t.TempDir(), "attachment.png")
				writeTestFile(t, file, "fake image")
				p.Attachments = []string{file}
			}
			got, err := f.s.chatSend(t.Context(), p)
			if err != nil || got != (proto.ChatSendResult{Reason: tc.reason, Sent: tc.key != ""}) {
				t.Fatalf("got %+v err=%v", got, err)
			}
			if tc.key == "" {
				f.assertSteerKeys(t)
				if strings.Contains(f.invoked(t), "load-buffer") {
					t.Fatal("refused action pasted")
				}
			} else {
				f.assertSteerKeys(t, tc.key)
			}
		})
	}
}

func TestChatSteerPasteMismatch(t *testing.T) {
	for _, tc := range []struct {
		name, agent, text, reason, key string
		pasted                         bool
	}{
		{"Claude prompt before hook catches up", proto.AgentClaude, "note", "waiting", "", true},
		{"Claude Type something", proto.AgentClaude, "用 Redis 吧 hello", "waiting", "%1 C-u", false},
		{"Claude other composer text", proto.AgentClaude, "note", "composer", "", true},
		{"Codex approval", proto.AgentCodex, "note", "waiting", "", true},
		{"Codex exact notes", proto.AgentCodex, "the note", "waiting", "%1 Tab", false},
		{"Codex different notes", proto.AgentCodex, "the note", "waiting", "", true},
		{"Codex notes fail to clear", proto.AgentCodex, "the note", "waiting", "%1 Tab", true},
		{"Codex other composer text", proto.AgentCodex, "note", "composer", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, tc.agent, proto.SteerReady, false)
			if tc.agent == proto.AgentClaude {
				f.state(t, "busy")
			} else {
				f.codexSteerScreen(t, true, nil, "")
			}
			claudeForm := func(name string) {
				for _, fixture := range claudeFillFixtures(t) {
					if fixture.Name == name {
						f.steerScreen(t, fixture.Cols, fixture.Cursor.X, fixture.Cursor.Y, 0, claudeFillANSI(t, name))
						return
					}
				}
				t.Fatal("missing form fixture")
			}
			f.steerTicks(func(poll int) {
				if poll == 1 {
					switch tc.name {
					case "Claude prompt before hook catches up":
						raw, err := os.ReadFile("testdata/chat/prompt/self-state/bash-100x30-waiting-open-11-23.txt")
						if err != nil {
							t.Fatal(err)
						}
						f.steerScreen(t, 100, 2, 19, 0, string(raw))
					case "Claude Type something":
						f.state(t, "waiting")
						claudeForm("q-typed")
					case "Claude other composer text":
						f.claudeSteerText(t, "racing draft")
					case "Codex other composer text":
						f.codexSteerScreen(t, true, nil, "racing draft")
					case "Codex approval":
						f.steerScreen(t, 120, 2, 1, 0, "\nApprove?\n  Press enter to confirm or esc to cancel\n\n")
					default:
						notes := "the   note"
						if tc.name == "Codex different notes" {
							notes = "other notes"
						}
						f.steerScreen(t, 120, 13, 1, 1, "\n  › "+notes+"\n  tab or esc to clear notes · enter to submit answer\n\n")
					}
				}
				if poll == 2 && !tc.pasted {
					if tc.agent == proto.AgentClaude {
						claudeForm("q-focus")
					} else {
						f.steerScreen(t, 120, 2, 1, 1, "\nQuestion 1/1\n  tab to add notes · enter to submit answer\n\n")
					}
				}
			})
			got, err := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: "ph-app-1", Agent: tc.agent, Text: tc.text, Running: "step"})
			if want := (proto.ChatSendResult{Reason: tc.reason, Pasted: tc.pasted}); err != nil || got != want {
				t.Fatalf("got %+v err=%v, want %+v", got, err, want)
			}
			if tc.key == "" {
				f.assertSteerKeys(t)
			} else {
				f.assertSteerKeys(t, tc.key)
			}
			f.verifyInputTime(t, false)
		})
	}
}

func TestChatSteerIdlePasteWaitsForComposer(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex} {
		t.Run(kind, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, kind, proto.SteerReady, true)
			if kind == proto.AgentCodex {
				f.codexSteerScreen(t, false, nil, "")
			}
			f.steerTicks(func(tick int) {
				switch tick {
				case 3:
					if kind == proto.AgentCodex {
						f.codexSteerScreen(t, false, nil, "delayed paste")
					} else {
						f.claudeSteerText(t, "delayed paste")
					}
				case 4:
					if kind == proto.AgentCodex {
						f.codexSteerScreen(t, true, nil, "")
					} else {
						f.screen(t, "empty")
						f.state(t, "busy")
					}
				}
			})
			got, err := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: "ph-app-1", Agent: kind, Text: "delayed paste"})
			if err != nil || !got.Sent || len(f.waits) != 4 {
				t.Fatalf("got %+v after %d waits, error=%v", got, len(f.waits), err)
			}
			f.assertSteerKeys(t, "%1 C-x C-y")
		})
	}
}

func TestChatSteerRunningRequiresBracketedPaste(t *testing.T) {
	for _, flag := range []string{"0", ""} {
		t.Run(fmt.Sprintf("flag=%q", flag), func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "busy")
			f.steer(t, proto.AgentClaude, proto.SteerReady, true)
			writeTestFile(t, f.capture, "100 0 0 100 30 2 27 1 %1 "+flag+"\n"+claudeReadyScreen(t, "empty"))
			got, err := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentClaude, Running: proto.ChatRunningStep, Text: "1"})
			if err != nil || got != (proto.ChatSendResult{Reason: proto.ChatReasonPaste}) {
				t.Fatalf("got %+v error=%v", got, err)
			}
			if strings.Contains(f.invoked(t), "\nload-buffer\n") {
				t.Fatal("pasted without bracketed paste")
			}
			f.assertSteerKeys(t)
		})
	}
}

func TestChatSendMixedAttachmentsRequireFilePath(t *testing.T) {
	for _, chord := range []bool{false, true} {
		for _, mode := range []string{"missing file", "file after image", "image after file"} {
			t.Run(fmt.Sprintf("chord=%t/%s", chord, mode), func(t *testing.T) {
				f := newChatActionFixture(t)
				if chord {
					f.steer(t, proto.AgentClaude, proto.SteerReady, true)
				}
				dir := t.TempDir()
				image, file := path.Join(dir, "image.png"), path.Join(dir, "my report.txt")
				writeTestFile(t, image, "image")
				writeTestFile(t, file, "document")
				fileInput, _ := proto.ChatAttachmentInput(file)
				showDraft := func(draft string) {
					cols := max(100, len(draft)+3)
					rule := strings.Repeat("─", cols)
					f.steerScreen(t, cols, 2+len(draft), 2, 0, "\n"+rule+"\n"+claudeComposerMarker+draft+"\n"+rule+"\n")
				}
				imageFirst := mode != "image after file"
				p := proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentClaude, Attachments: []string{image, file}}
				if !imageFirst {
					p.Attachments = []string{file, image}
				}
				f.steerTicks(func(tick int) {
					switch tick {
					case 1:
						if imageFirst {
							showDraft("[Image #1]")
						} else {
							showDraft(fileInput)
						}
					case 2:
						switch mode {
						case "file after image":
							showDraft("[Image #1] " + fileInput)
						case "image after file":
							showDraft(fileInput + "[Image #1]")
						}
					case 3:
						if chord && mode != "missing file" {
							f.state(t, "busy")
							f.screen(t, "empty")
						}
					}
				})
				got, err := f.s.chatSend(t.Context(), p)
				if mode == "missing file" {
					if err != nil || got != (proto.ChatSendResult{Reason: proto.ChatReadyComposer, Pasted: true}) {
						t.Fatalf("got %+v error=%v", got, err)
					}
					f.assertSteerKeys(t)
				} else {
					if err != nil || !got.Sent {
						t.Fatalf("got %+v error=%v", got, err)
					}
					if chord {
						f.assertSteerKeys(t, "%1 C-x C-y")
					} else {
						f.assertSteerKeys(t, "=ph-app-1: Enter")
					}
				}
			})
		}
	}
}

func TestChatSteerConfirmationRefusal(t *testing.T) {
	for _, after := range []string{"unchanged", "prompt", "changed pane"} {
		t.Run(after, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, proto.AgentCodex, proto.SteerReady, false)
			f.codexSteerScreen(t, true, nil, "")
			f.steerTicks(func(poll int) {
				if poll == 1 {
					f.codexSteerScreen(t, true, nil, "note")
				}
				if poll == 2 {
					switch after {
					case "prompt":
						f.steerScreen(t, 120, 2, 1, 0, "\nApprove?\n  Press enter to confirm or esc to cancel\n\n")
					case "changed pane":
						data, err := os.ReadFile(f.capture)
						if err != nil {
							t.Fatal(err)
						}
						writeTestFile(t, f.capture, strings.Replace(string(data), "%1", "%2", 1))
					}
				}
			})
			start := f.now
			got, err := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentCodex, Text: "note", Running: "step"})
			want := map[string]string{"unchanged": "keys", "prompt": "waiting", "changed pane": "noAgent"}[after]
			if err != nil || got != (proto.ChatSendResult{Reason: want, Pasted: true}) {
				t.Fatalf("got %+v err=%v, want %q", got, err, want)
			}
			if after == "unchanged" && f.now.Sub(start) != chatPasteWait+chatTurnTimeout {
				t.Fatalf("wrong timeout: %v", f.now.Sub(start))
			}
			f.assertSteerKeys(t, "%1 C-x C-y")
			if len(f.s.chatSentTexts(100)) != 0 {
				t.Fatal("unconfirmed text recorded")
			}
		})
	}
}

func TestChatSteerCodexInterrupt(t *testing.T) {
	for _, tc := range []struct {
		name, draft, reason string
		running             bool
	}{
		{name: "running", running: true},
		{name: "idle", reason: "idle"},
		{name: "draft", running: true, draft: "a draft", reason: "composer"},
		{name: "approval", reason: "composer"},
		{name: "approval above visible composer", running: true, reason: "composer"},
		{name: "unrecognized queue shape", running: true, reason: "composer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, proto.AgentCodex, proto.SteerSetup, true)
			f.codexSteerScreen(t, tc.running, nil, tc.draft)
			switch tc.name {
			case "approval":
				f.steerScreen(t, 120, 2, 1, 0, "\nApprove?\n  Press enter to confirm or esc to cancel\n\n")
			case "approval above visible composer":
				f.codexSteerScreen(t, true, []string{"Press enter to confirm or esc to cancel"}, "")
			case "unrecognized queue shape":
				f.codexSteerScreen(t, true, []string{"  ↳ no section header"}, "")
			}
			got, err := f.s.chatInterrupt(t.Context(), proto.ChatInterruptParams{Session: "ph-app-1", Agent: proto.AgentCodex})
			if want := (proto.ChatActionResult{Sent: tc.reason == "", Reason: tc.reason}); err != nil || got != want {
				t.Fatalf("got %+v err=%v, want %+v", got, err, want)
			}
			if tc.reason == "" {
				f.assertSteerKeys(t, "%1 Escape")
			} else {
				f.assertSteerKeys(t)
			}
			f.verifyInputTime(t, false)
		})
	}
}

func TestChatSteerCodexUnrecognizedQueueDoesNotAct(t *testing.T) {
	f := newChatActionFixture(t)
	f.steer(t, proto.AgentCodex, proto.SteerReady, true)
	f.codexSteerScreen(t, true, []string{"  ↳ item without a section header"}, "")
	p := proto.ChatQueueParams{Session: "ph-app-1", Agent: proto.AgentCodex}
	sent, sendErr := f.s.chatSend(t.Context(), proto.ChatSendParams{
		Session: p.Session, Agent: p.Agent, Text: "message", Running: proto.ChatRunningStep,
	})
	now, nowErr := f.s.chatSendNow(t.Context(), p)
	withdrawn, withdrawErr := f.s.chatWithdraw(t.Context(), p)
	if sendErr != nil || sent != (proto.ChatSendResult{Reason: proto.ChatReadyComposer}) ||
		nowErr != nil || now != (proto.ChatActionResult{Reason: proto.ChatReadyComposer}) ||
		withdrawErr != nil || withdrawn.Reason != proto.ChatReadyComposer || withdrawn.Left || len(withdrawn.Withdrawn) != 0 {
		t.Fatalf("send %+v %v, send now %+v %v, withdraw %+v %v", sent, sendErr, now, nowErr, withdrawn, withdrawErr)
	}
	if strings.Contains(f.invoked(t), "\nload-buffer\n") {
		t.Fatal("pasted while the queue shape was unrecognized")
	}
	f.assertSteerKeys(t)
}

func TestChatSteerSendNow(t *testing.T) {
	for _, tc := range []struct {
		name, agent, reason, key string
		bound, step, turn        bool
	}{
		{"Claude sends", proto.AgentClaude, "", "%1 C-x C-s", true, true, false},
		{"Claude remapped", proto.AgentClaude, "keys", "", false, true, false},
		{"Claude harness only", proto.AgentClaude, "empty", "", true, false, false},
		{"Codex step without submit chord", proto.AgentCodex, "", "%1 Escape", true, true, false},
		{"Codex turn only", proto.AgentCodex, "empty", "", true, false, true},
		{"Codex step and turn", proto.AgentCodex, "empty", "", true, true, true},
		{"Codex step and truncated turn section", proto.AgentCodex, "empty", "", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, tc.agent, proto.SteerSetup, tc.bound)
			if tc.agent == proto.AgentClaude {
				f.state(t, "busy")
				data := steerQueueLine("enqueue", "<task-notification>data</task-notification>")
				if tc.step {
					data += steerQueueLine("enqueue", "note")
				}
				writeTestFile(t, f.claudeSteerRecord(), data)
			} else {
				var queue []string
				if tc.step {
					queue = append(queue, codexQueueStepHeader, "  ↳ latest steer")
				}
				if tc.turn {
					queue = append(queue, codexQueueTurnHeader)
					if tc.name != "Codex step and truncated turn section" {
						queue = append(queue, "  ↳ follow-up")
					}
				}
				f.codexSteerScreen(t, true, queue, "")
			}
			got, err := f.s.chatSendNow(t.Context(), proto.ChatSendNowParams{Session: "ph-app-1", Agent: tc.agent})
			if want := (proto.ChatActionResult{Sent: tc.key != "", Reason: tc.reason}); err != nil || got != want {
				t.Fatalf("got %+v err=%v, want %+v", got, err, want)
			}
			if tc.key == "" {
				f.assertSteerKeys(t)
			} else {
				f.assertSteerKeys(t, tc.key)
			}
			f.verifyInputTime(t, tc.key != "")
		})
	}
}

func TestChatSteerRemappedQueueKeys(t *testing.T) {
	for _, key := range []string{"ShIfT-LeFt", "CTRL-U", "Backspace", "eSC", "Escape"} {
		t.Run("Codex/"+key, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, proto.AgentCodex, proto.SteerReady, true)
			f.s.steerFor = nil
			writeTestFile(t, path.Join(f.s.cli.env.ProcRoot, "200/environ"), "CODEX_HOME="+f.config+"\x00")
			writeTestFile(t, path.Join(f.config, "config.toml"), codexKeysFixture+"[tui.keymap.global]\ncustom = [\n '"+key+"', # ignored 'ctrl-x'\n]\n")
			params := proto.ChatQueueParams{Session: "ph-app-1", Agent: proto.AgentCodex}
			switch strings.ToLower(key) {
			case "esc", "escape":
				f.codexSteerScreen(t, true, []string{codexQueueStepHeader, "  ↳ note"}, "")
				got, err := f.s.chatSendNow(t.Context(), params)
				interrupted, interruptErr := f.s.chatInterrupt(t.Context(), proto.ChatInterruptParams{Session: params.Session, Agent: params.Agent})
				want := proto.ChatActionResult{Reason: proto.ChatReasonKeys}
				if err != nil || interruptErr != nil || got != want || interrupted != want {
					t.Fatalf("send now %+v %v; interrupt %+v %v", got, err, interrupted, interruptErr)
				}
			default:
				f.codexSteerScreen(t, true, []string{codexQueueTurnHeader, "  ↳ note"}, "")
				got, err := f.s.chatWithdraw(t.Context(), params)
				if err != nil || got.Reason != proto.ChatReasonKeys || got.Left || len(got.Withdrawn) != 0 {
					t.Fatalf("withdraw %+v %v", got, err)
				}
			}
			f.assertSteerKeys(t)
			f.verifyInputTime(t, false)
		})
	}
	for _, key := range []string{"Up", "Control+U", "Backspace"} {
		t.Run("Claude/"+key, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "busy")
			writeTestFile(t, f.claudeSteerRecord(), steerQueueLine("enqueue", "note"))
			writeTestFile(t, path.Join(f.config, "keybindings.json"), `{"bindings":[{"context":"Global","bindings":{"`+key+`":null}}]}`)
			got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentClaude})
			if err != nil || got.Reason != proto.ChatReasonKeys || got.Left || len(got.Withdrawn) != 0 {
				t.Fatalf("withdraw %+v %v", got, err)
			}
			f.assertSteerKeys(t)
		})
	}
}

func TestChatSteerWithdrawClaude(t *testing.T) {
	for _, mode := range []string{"all", "waiting", "history", "partial popAll", "extra popAll", "missing popAll in composer"} {
		t.Run(mode, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "busy")
			first, second, harness := "first message", "second message", "<task-notification>data</task-notification>"
			base := steerQueueLine("enqueue", first) + steerQueueLine("enqueue", harness) + steerQueueLine("enqueue", second)
			record := f.claudeSteerRecord()
			writeTestFile(t, record, base)
			f.steerTicks(func(tick int) {
				switch tick {
				case 1:
					if mode == "history" {
						f.state(t, "idle")
						f.claudeSteerText(t, "previous turn")
						writeTestFile(t, record, base+steerQueueLine("dequeue", "")+steerQueueLine("dequeue", "")+steerQueueLine("dequeue", ""))
						return
					}
					f.claudeSteerText(t, second)
					writeTestFile(t, record, base+steerQueueLine("popAll", first))
				case 2:
					if mode == "history" || mode == "partial popAll" {
						return
					}
					// Claude may omit popAll for a harness entry.
					writeTestFile(t, record, base+steerQueueLine("popAll", first)+steerQueueLine("popAll", second))
					if mode == "waiting" {
						f.state(t, "waiting")
					}
				case 4:
					if mode == "extra popAll" {
						chatAppend(t, record, steerQueueLine("popAll", harness)+steerQueueLine("popAll", "outside the tail"))
					}
					if mode == "missing popAll in composer" {
						f.claudeSteerText(t, first+" "+second+" outside the tail")
					}
				case 9:
					if mode == "all" {
						f.screen(t, "empty")
					}
				case 11:
					if mode == "extra popAll" {
						f.screen(t, "empty")
					}
				}
			})
			got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentClaude, TranscriptPath: record})
			want := proto.ChatWithdrawResult{Withdrawn: []string{first, second}}
			switch mode {
			case "all":
				f.assertSteerKeys(t, "%1 Up", "%1 C-u BSpace")
			case "waiting":
				want.Reason, want.Left = proto.ChatReadyWaiting, true
				f.assertSteerKeys(t, "%1 Up")
			case "history":
				want.Withdrawn, want.Reason, want.Left = []string{}, proto.ChatReadyComposer, true
				f.assertSteerKeys(t, "%1 Up")
			case "partial popAll":
				want.Withdrawn, want.Reason, want.Left = want.Withdrawn[:1], proto.ChatReadyComposer, true
				f.assertSteerKeys(t, "%1 Up")
			case "extra popAll":
				want.Withdrawn = append(want.Withdrawn, "outside the tail")
				f.assertSteerKeys(t, "%1 Up", "%1 C-u BSpace")
			case "missing popAll in composer":
				want.Reason, want.Left = proto.ChatReadyComposer, true
				f.assertSteerKeys(t, "%1 Up")
			}
			if err != nil || got.Reason != want.Reason || got.Left != want.Left || !slices.Equal(got.Withdrawn, want.Withdrawn) {
				t.Fatalf("got %+v err=%v, want %+v", got, err, want)
			}
			if !strings.Contains(f.invoked(t), "\nsend-keys\n-t\n%1\nUp\n") {
				t.Fatal("did not address the locked pane")
			}
		})
	}
}

func TestChatSteerWithdrawCodex(t *testing.T) {
	for _, mode := range []string{"all", "only step", "waiting with visible pulled draft", "waiting during clear", "timeout", "clear fails"} {
		t.Run(mode, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, proto.AgentCodex, proto.SteerSetup, false)
			step := []string{codexQueueStepHeader, "  ↳ stays queued"}
			first := append(slices.Clone(step), codexQueueTurnHeader, "  ↳ first note")
			both := append(slices.Clone(first), "  ↳ second note")
			f.codexSteerScreen(t, true, both, "")
			if mode == "only step" {
				f.codexSteerScreen(t, true, step, "")
			}
			f.s.recordChatSent(100, "second\n   note")
			f.steerTicks(func(tick int) {
				switch tick {
				case 1:
					switch mode {
					case "timeout":
						f.codexSteerScreen(t, false, nil, "")
					case "waiting with visible pulled draft":
						withPrompt := append(slices.Clone(first), "Press enter to confirm or esc to cancel")
						f.codexSteerScreen(t, true, withPrompt, "second\nnote")
					default:
						f.codexSteerScreen(t, true, first, "second\nnote")
					}
				case 2:
					if mode == "waiting during clear" {
						f.steerScreen(t, 120, 2, 1, 0, "\nApprove?\n  Press enter to confirm or esc to cancel\n\n")
					}
				case 3:
					if mode == "all" {
						f.codexSteerScreen(t, true, first, "")
					}
				case 4:
					if mode == "all" {
						f.codexSteerScreen(t, true, step, "first note")
					}
				case 5:
					if mode == "all" {
						f.codexSteerScreen(t, true, step, "")
					}
				}
			})
			got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentCodex})
			want := proto.ChatWithdrawResult{Withdrawn: []string{"first note", "second\n   note"}}
			switch mode {
			case "all":
				f.assertSteerKeys(t, "%1 S-Left", "%1 C-u BSpace", "%1 C-u BSpace", "%1 S-Left", "%1 C-u BSpace")
			case "only step":
				want.Withdrawn, want.Reason = []string{}, proto.ChatReasonEmpty
				f.assertSteerKeys(t)
			case "timeout":
				want.Withdrawn, want.Reason = []string{}, proto.ChatReasonEmpty
				f.assertSteerKeys(t, "%1 S-Left")
				if len(f.waits) != 20 {
					t.Fatalf("waited %d polls", len(f.waits))
				}
			case "waiting with visible pulled draft":
				want.Withdrawn, want.Reason, want.Left = want.Withdrawn[1:], proto.ChatReadyWaiting, true
				f.assertSteerKeys(t, "%1 S-Left")
			case "waiting during clear":
				want.Withdrawn, want.Reason, want.Left = want.Withdrawn[1:], proto.ChatReadyWaiting, true
				f.assertSteerKeys(t, "%1 S-Left", "%1 C-u BSpace")
			case "clear fails":
				want.Withdrawn, want.Reason, want.Left = want.Withdrawn[1:], proto.ChatReadyComposer, true
				if got := strings.Count(f.invoked(t), "\nsend-keys\n-t\n%1\nC-u\nBSpace\n"); got != maxChatWithdrawClears {
					t.Fatalf("issued %d clear rounds, want %d", got, maxChatWithdrawClears)
				}
				if strings.Contains(f.invoked(t), "\nC-c\n") {
					t.Fatal("withdraw sent C-c")
				}
			}
			if err != nil || got.Reason != want.Reason || got.Left != want.Left || !slices.Equal(got.Withdrawn, want.Withdrawn) ||
				got.Withdrawn == nil {
				t.Fatalf("got %+v err=%v, want %+v", got, err, want)
			}
		})
	}
}

func TestChatSteerWithdrawResponseLimit(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex} {
		t.Run(kind, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, kind, proto.SteerSetup, false)
			if kind == proto.AgentClaude {
				f.state(t, "busy")
				// Claude's JSONL leaves '<' unchanged, while serve's result
				// escapes it. A record under the tail cap can exceed the wire cap.
				data := `{"type":"queue-operation","operation":"enqueue","content":"` +
					strings.Repeat("<", proto.MaxMessageSize/6+1) + "\"}\n"
				writeTestFile(t, f.claudeSteerRecord(), data)
			} else {
				full := strings.Repeat("note", 40000)
				f.s.recordChatSent(100, full)
				items := []string{codexQueueTurnHeader}
				for range 7 {
					items = append(items, "  ↳ note…")
				}
				f.codexSteerScreen(t, true, items, "")
			}
			_, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: kind})
			requireCode(t, err, proto.CodeTooLarge)
			f.assertSteerKeys(t)
		})
	}
}

func TestChatWithdrawReservesRequestIDSpace(t *testing.T) {
	const wantLimit = proto.MaxMessageSize - (64 << 10)
	if !chatWithdrawFits([]string{strings.Repeat("x", wantLimit-4)}) {
		t.Fatal("rejected a response exactly at the payload limit")
	}
	if chatWithdrawFits([]string{strings.Repeat("x", wantLimit-3)}) {
		t.Fatal("response would consume the reserved envelope space")
	}
}

func TestChatSteerWithdrawClaudeStopsAtDroppedEntries(t *testing.T) {
	f := newChatActionFixture(t)
	f.state(t, "busy")
	writeTestFile(t, f.claudeSteerRecord(), strings.Repeat(steerQueueLine("enqueue", "note"), maxClaudeQueueEntries+1))
	_, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentClaude})
	if rpc, ok := proto.AsError(err); !ok || rpc.Code != proto.CodeTooLarge {
		t.Fatalf("withdraw error = %v", err)
	}
	f.assertSteerKeys(t)
}

func TestChatSteerWithdrawClaudeOverflowAfterUp(t *testing.T) {
	for _, tc := range []struct {
		name, character string
		size            int
	}{
		// JSON from Claude fits in the append window, but the RPC encoder expands '<'.
		{"encoded result too large", "<", proto.MaxMessageSize / 6},
		{"append window too small", "x", claudeQueueTail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.state(t, "busy")
			record := f.claudeSteerRecord()
			writeTestFile(t, record, steerQueueLine("enqueue", "first"))
			f.steerTicks(func(tick int) {
				if tick == 1 {
					chatAppend(t, record, steerQueueLine("popAll", "first")+`{"type":"queue-operation","operation":"popAll","content":"`+
						strings.Repeat(tc.character, tc.size)+"\"}\n")
				}
			})
			got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentClaude})
			if err != nil || got.Reason != proto.ChatReadyDraft || !got.Left || !slices.Equal(got.Withdrawn, []string{"first"}) {
				t.Fatalf("withdraw: %d entries reason=%q left=%t error=%v", len(got.Withdrawn), got.Reason, got.Left, err)
			}
			f.assertSteerKeys(t, "%1 Up")
		})
	}
}

func TestChatSteerWithdrawClaudeRecordShrinksAfterUp(t *testing.T) {
	f := newChatActionFixture(t)
	f.state(t, "busy")
	record := f.claudeSteerRecord()
	writeTestFile(t, record, steerQueueLine("enqueue", "note"))
	f.steerTicks(func(tick int) {
		switch tick {
		case 1:
			chatAppend(t, record, steerQueueLine("popAll", "note"))
		case 2:
			writeTestFile(t, record, "")
		}
	})
	got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentClaude})
	if err != nil || got.Reason != proto.ChatReasonUnknown || !got.Left || !slices.Equal(got.Withdrawn, []string{"note"}) {
		t.Fatalf("withdraw %+v error=%v", got, err)
	}
	f.assertSteerKeys(t, "%1 Up")
}

func TestChatSteerWithdrawAfterKeyFailures(t *testing.T) {
	for _, mode := range []string{"before keys", "first key fails", "second pull read fails", "composer taller than screen limit"} {
		t.Run(mode, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, proto.AgentCodex, proto.SteerReady, true)
			first := []string{codexQueueTurnHeader, "  ↳ first"}
			f.codexSteerScreen(t, true, append(slices.Clone(first), "  ↳ second"), "")
			switch mode {
			case "before keys":
				writeTestFile(t, f.failure, "display-message")
			case "first key fails":
				writeTestFile(t, f.failure, "send-keys")
			}
			f.steerTicks(func(tick int) {
				switch {
				case mode == "composer taller than screen limit" && tick == 1:
					f.codexSteerScreen(t, true, first, strings.Repeat("draft\n", maxCodexComposerRows)+"last")
				case tick == 1:
					f.codexSteerScreen(t, true, first, "second")
				case tick == 2:
					f.codexSteerScreen(t, true, first, "")
				case tick == 3:
					writeTestFile(t, f.failure, "display-message")
				}
			})
			got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentCodex})
			switch mode {
			case "before keys", "first key fails":
				if err == nil || got.Left || len(got.Withdrawn) != 0 {
					t.Fatalf("got %+v error=%v", got, err)
				}
			case "second pull read fails":
				if err != nil || !got.Left || got.Reason != proto.ChatReasonUnknown || !slices.Equal(got.Withdrawn, []string{"second"}) {
					t.Fatalf("got %+v error=%v", got, err)
				}
				f.assertSteerKeys(t, "%1 S-Left", "%1 C-u BSpace", "%1 S-Left")
			case "composer taller than screen limit":
				if err != nil || !got.Left || got.Reason != proto.ChatReadyWaiting || len(got.Withdrawn) != 0 {
					t.Fatalf("got %+v error=%v", got, err)
				}
				f.assertSteerKeys(t, "%1 S-Left")
			}
		})
	}
}

func TestChatSteerWithdrawCodexDraftExceedsResponse(t *testing.T) {
	for _, prior := range []bool{false, true} {
		t.Run(fmt.Sprintf("prior_clear=%t", prior), func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, proto.AgentCodex, proto.SteerSetup, false)
			items := []string{codexQueueTurnHeader, "  ↳ long message…"}
			want := []string{}
			keys := []string{"%1 S-Left"}
			draftTick := 1
			if prior {
				want = append(want, "earlier withdrawal")
				keys = append(keys, "%1 C-u BSpace", "%1 S-Left")
				draftTick = 3
				f.codexSteerScreen(t, true, append(slices.Clone(items), "  ↳ "+want[0]), "")
			} else {
				f.codexSteerScreen(t, true, items, "")
			}
			f.steerTicks(func(tick int) {
				if tick == draftTick {
					// The preview fits, but the full draft crosses the response
					// limit when JSON escapes each '<'. Use 20 composer rows.
					const width = 9000
					line := strings.Repeat("<", width) + "\n"
					screen := "\x1b[1m›\x1b[0m " + line + strings.Repeat("  "+line, 19)
					f.steerScreen(t, width+3, width+2, 19, 1, screen)
				} else if tick == 1 {
					f.codexSteerScreen(t, true, items, want[0])
				} else if tick == 2 {
					f.codexSteerScreen(t, true, items, "")
				}
			})
			got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentCodex})
			if err != nil || got.Reason != proto.ChatReadyDraft || !got.Left || got.Withdrawn == nil || !slices.Equal(got.Withdrawn, want) {
				t.Fatalf("withdrawn entries=%d, reason=%q, left=%t, error=%v", len(got.Withdrawn), got.Reason, got.Left, err)
			}
			f.assertSteerKeys(t, keys...)
		})
	}
}

func TestChatSteerWithdrawCodexKeepsUnmatchedComposerText(t *testing.T) {
	for _, tc := range []struct {
		name, shown, sent string
		left              bool
	}{
		{"prefix", "pulled text", "pulled text and more", false},
		{"folded paste", "[Pasted Content 500 chars]", strings.Repeat("x", 500), true},
		{"embedded folded paste", "a [Pasted Content 500 chars] b", strings.Repeat("x", 500), true},
		{"wrapped folded paste", "a [Pasted Con\ntent 500 chars] b", strings.Repeat("x", 500), true},
		{"exact sent text", "a [Pasted Content 500 chars] b", "a [Pasted Content 500 chars] b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatActionFixture(t)
			f.steer(t, proto.AgentCodex, proto.SteerSetup, false)
			f.s.recordChatSent(100, tc.sent)
			f.codexSteerScreen(t, true, []string{codexQueueTurnHeader, "  ↳ " + strings.ReplaceAll(tc.shown, "\n", "")}, "")
			f.steerTicks(func(tick int) {
				if tick == 1 {
					f.codexSteerScreen(t, true, nil, tc.shown)
				} else {
					f.codexSteerScreen(t, true, nil, "")
				}
			})
			got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentCodex})
			if tc.left {
				if err != nil || got.Reason != proto.ChatReadyDraft || !got.Left || len(got.Withdrawn) != 0 {
					t.Fatalf("got %+v err=%v, want draft left in terminal", got, err)
				}
				f.assertSteerKeys(t, "%1 S-Left")
				return
			}
			if err != nil || got.Reason != "" || got.Left || !slices.Equal(got.Withdrawn, []string{tc.shown}) {
				t.Fatalf("got %+v err=%v, want composer text %q", got, err, tc.shown)
			}
			f.assertSteerKeys(t, "%1 S-Left", "%1 C-u BSpace")
		})
	}
}
