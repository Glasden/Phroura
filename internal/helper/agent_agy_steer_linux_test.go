package helper

import (
	"context"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func agySteerFixtureRows(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata/agy-steer", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func agySteerPane(t *testing.T, rows []string) chatReadyPane {
	t.Helper()
	for i := len(rows) - 2; i > 0; i-- {
		plain := plainStyledRow(rows[i])
		if agyComposerFirst(plain) && agyRule(plainStyledRow(rows[i-1]), 120) {
			return chatReadyPane{rows: rows, cols: 120, cursorX: max(2, utf8.RuneCountInString(plain)), cursorY: i, cursorVisible: true}
		}
	}
	t.Fatal("no composer in fixture")
	return chatReadyPane{}
}

func (f *agyChatFixture) steerConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	writeTestFile(t, path.Join(f.s.cli.env.ProcRoot, "200/environ"), "HOME="+home+"\x00")
	return path.Join(home, ".gemini/antigravity-cli/keybindings.json")
}

func (f *agyChatFixture) setSteerPane(t *testing.T, p chatReadyPane) {
	t.Helper()
	f.setScreenRows(t, agyScreenFixture{Rows: len(p.rows), Cols: p.cols, CursorX: p.cursorX, CursorY: p.cursorY, CursorVisible: p.cursorVisible}, p.rows)
}

func (f *agyChatFixture) steerTicks(tick func(int)) {
	delay := f.s.chatDelay
	i := 0
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		i++
		tick(i)
		return delay(ctx, d)
	}
}

func (f *agyChatFixture) assertSteerKeys(t *testing.T, want ...string) {
	t.Helper()
	calls, err := os.ReadFile(f.calls)
	if err != nil {
		t.Fatal(err)
	}
	(&chatActionFixture{calls: f.calls}).assertSteerKeys(t, want...)
	// Paste content goes over stdin. Only buffer identifiers may be in the commands.
	if strings.Contains(string(calls), "PASTE_IN_") || strings.Contains(string(calls), "QUEUED_") || strings.Contains(string(calls), "IMMEDIATE_ONE") {
		t.Fatal("chat text leaked into tmux's command arguments")
	}
}

func agySteerDraft(t *testing.T, base []string, text string) chatReadyPane {
	t.Helper()
	pane := agySteerPane(t, base)
	_, bottom, _ := agyComposerBox(agyPlainRows(base), pane.cols, pane.cursorX, pane.cursorY)
	lines := strings.Split(text, "\n")
	rows := append(slices.Clone(base[:pane.cursorY]), "> "+lines[0])
	for _, line := range lines[1:] {
		rows = append(rows, "  "+line)
	}
	pane.rows = append(rows, base[bottom:]...)
	pane.cursorY = len(rows) - 1
	pane.cursorX = 2 + utf8.RuneCountInString(lines[len(lines)-1])
	return pane
}

func TestAgySteerConfig(t *testing.T) {
	f := newAgyChatFixture(t)
	if got := f.s.agentSteer(proto.AgentAgy, 200); got != (agentSteerState{Steer: proto.SteerSetup}) {
		t.Fatalf("missing process HOME = %+v", got)
	}
	name := f.steerConfig(t)
	ready := agentSteerState{Steer: proto.SteerReady, SendNow: true, Withdraw: true}
	if got := f.s.agentSteer(proto.AgentAgy, 200); got != ready {
		t.Fatalf("missing config = %+v", got)
	}
	for _, tc := range []struct {
		name, text string
		want       agentSteerState
	}{
		{"empty", "{}", ready},
		{"normalized", `{"prompt.submit_alternate":[" ALT + M "], "navigation.up":["Up"],"cli.escape":["esc","ctrl+c"]}`, ready},
		{"remapped submit", `{"prompt.submit_alternate":["alt+n"]}`, agentSteerState{Steer: proto.SteerSetup, Withdraw: true}},
		{"stolen submit", `{"other":[" ALT+M "]}`, agentSteerState{Steer: proto.SteerSetup, Withdraw: true}},
		{"remapped up", `{"navigation.up":[]}`, agentSteerState{Steer: proto.SteerReady, SendNow: true}},
		{"stolen up", `{"other":["up"]}`, agentSteerState{Steer: proto.SteerReady, SendNow: true}},
		{"stolen clear", `{"other":["Ctrl+U","Backspace"]}`, agentSteerState{Steer: proto.SteerReady, SendNow: true, PromptClearRebound: true}},
		{"ctrl+u submits", `{"cli.enter":["enter","ctrl+u"]}`, agentSteerState{Steer: proto.SteerReady, SendNow: true, PromptClearRebound: true}},
		{"stolen backspace", `{"other":["backspace"]}`, agentSteerState{Steer: proto.SteerReady, SendNow: true}},
		{"up clears", `{"navigation.up":["up","ctrl+u"]}`, agentSteerState{Steer: proto.SteerReady, SendNow: true, PromptClearRebound: true}},
		{"invalid json", "{", agentSteerState{Steer: proto.SteerSetup}},
		{"not object", "null", agentSteerState{Steer: proto.SteerSetup}},
		{"not list", `{"unknown":null}`, agentSteerState{Steer: proto.SteerSetup}},
		{"not key", `{"unknown":[null]}`, agentSteerState{Steer: proto.SteerSetup}},
		{"oversized", strings.Repeat(" ", 1<<20) + "{}", agentSteerState{Steer: proto.SteerSetup}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupTestWrite(t, name, tc.text)
			if got := f.s.agentSteer(proto.AgentAgy, 200); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAgySteerBackgroundPanel(t *testing.T) {
	a := agyAgent{}
	for _, tc := range []struct {
		name, state string
	}{
		{"fx_running_bgpanel.ansi", proto.StateRunning},
		{"fx_idle_after.ansi", proto.StateIdle},
		{"s35_sending_one.plain.txt", proto.StateRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pane := agySteerPane(t, agySteerFixtureRows(t, tc.name))
			state, waiting := a.ReadScreenState(agyPlainRows(pane.rows), pane.cols, pane.cursorX, pane.cursorY, pane.cursorVisible)
			screen := a.ChatSteerScreen(pane, state)
			if state != tc.state || waiting != "" || !screen.composer || !screen.empty ||
				screen.running != (state == proto.StateRunning) {
				t.Fatalf("state %q, waiting %q, composer %v, empty %v, running %v", state, waiting, screen.composer, screen.empty, screen.running)
			}
			if strings.HasPrefix(tc.name, "fx_") && a.EmptyChatComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY) != (state == proto.StateIdle) {
				t.Fatal("background task changed empty-composer readiness")
			}
		})
	}
}

func TestAgySteerSend(t *testing.T) {
	running := agySteerFixtureRows(t, "fx_running_bgpanel.ansi")
	idle := agySteerFixtureRows(t, "fx_idle_after.ansi")
	sending := agySteerFixtureRows(t, "s35_sending_one.plain.txt")
	for _, tc := range []struct {
		name, text, draft string
		initial, after    []string
		running, queued   bool
	}{
		{"running step", "Reply with only IMMEDIATE_ONE.", "Reply with only IMMEDIATE_ONE.", running, sending, true, true},
		{"running turn preview", "Reply with only IMMEDIATE_ONE.", "Reply with only IMMEDIATE_ONE.", running, slices.Delete(slices.Clone(sending), 9, 10), true, true},
		{"running no preview", "message", "message", running, running, true, false},
		{"idle folded paste", "first line\nsecond line", "[Pasted text #1 +2 lines]", idle, running, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyChatFixture(t)
			f.steerConfig(t)
			f.setSteerPane(t, agySteerPane(t, tc.initial))
			f.steerTicks(func(tick int) {
				if tick == 1 {
					f.setSteerPane(t, agySteerDraft(t, tc.initial, tc.draft))
				} else {
					f.setSteerPane(t, agySteerPane(t, tc.after))
				}
			})
			p := proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: tc.text}
			if tc.running {
				p.Running = proto.ChatRunningStep
			}
			got, err := f.s.chatSend(t.Context(), p)
			want := proto.ChatSendResult{Sent: true, Queued: tc.queued}
			if err != nil || got != want {
				t.Fatalf("send = %+v err=%v, want %+v", got, err, want)
			}
			f.assertSteerKeys(t, "%1 M-m")
			calls, err := os.ReadFile(f.calls)
			if err != nil || !strings.Contains(string(calls), "\n-t\n%1\n") {
				t.Fatal("missing stable pane target")
			}
			if !slices.Equal(f.s.chatSentTexts(100), []string{tc.text}) {
				t.Fatal("accepted text missing from .sent")
			}
		})
	}
}

func TestAgySteerSendRefusals(t *testing.T) {
	running := agySteerFixtureRows(t, "fx_running_bgpanel.ansi")
	for _, tc := range []struct {
		name, reason string
	}{
		{"approval", proto.ChatReadyWaiting},
		{"question", proto.ChatReadyWaiting},
		{"unknown", proto.ChatReadyComposer},
		{"draft", proto.ChatReadyDraft},
		{"no running param", proto.ChatReadyRunning},
		{"no bracketed paste", proto.ChatReasonPaste},
		{"remapped", proto.ChatReasonKeys},
		{"not accepted", proto.ChatReasonKeys},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyChatFixture(t)
			config := f.steerConfig(t)
			f.setSteerPane(t, agySteerPane(t, running))
			p := proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: "message", Running: proto.ChatRunningStep}
			switch tc.name {
			case "approval":
				f.setScreen(t, agyFixture(t, "29-approval"))
			case "question":
				f.setScreen(t, agyFixture(t, "32-question"))
			case "unknown":
				f.setScreen(t, agyFixture(t, "35-panel-help"))
			case "draft":
				f.setSteerPane(t, agySteerDraft(t, running, "existing draft"))
			case "no running param":
				p.Running = ""
			case "no bracketed paste":
				capture, err := os.ReadFile(f.action)
				if err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, f.action, strings.Replace(string(capture), " %1 1\n", " %1 0\n", 1))
			case "remapped":
				setupTestWrite(t, config, `{"prompt.submit_alternate":["alt+n"]}`)
			case "not accepted":
				f.steerTicks(func(tick int) {
					if tick == 1 {
						f.setSteerPane(t, agySteerDraft(t, running, p.Text))
					}
				})
			}
			got, err := f.s.chatSend(t.Context(), p)
			want := proto.ChatSendResult{Reason: tc.reason, Pasted: tc.name == "not accepted"}
			if err != nil || got != want {
				t.Fatalf("send = %+v err=%v, want %+v", got, err, want)
			}
			if want.Pasted {
				f.assertSteerKeys(t, "%1 M-m")
			} else {
				f.assertSteerKeys(t)
				if _, err := os.Stat(f.pasted); !os.IsNotExist(err) {
					t.Fatal("refused send pasted text")
				}
			}
		})
	}
}

func TestAgySteerPromptCleanup(t *testing.T) {
	for _, tc := range []struct {
		name, screen, fixture, text, clear string
	}{
		{"write-in", "32-question", "s35_writein_tail.plain.txt", "PASTE_IN_WRITEIN", "  "},
		{"amend", "29-approval", "s35_amend_tail.plain.txt", "PASTE_IN_AMEND", "    >"},
		{"ctrl+u rebound", "32-question", "s35_writein_tail.plain.txt", "PASTE_IN_WRITEIN", "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyChatFixture(t)
			config := f.steerConfig(t)
			if tc.name == "ctrl+u rebound" {
				// Ctrl+U would do the user's own action here, an answer perhaps.
				setupTestWrite(t, config, `{"cli.enter":["enter","ctrl+u"]}`)
			}
			f.setScreen(t, agyFixture(t, "20-running-early"))
			prompt := agyFixture(t, tc.screen)
			rows := agyPlainRows(agyScreenRows(t, prompt))
			tail := agySteerFixtureRows(t, tc.fixture)
			// Keep the prompt's title and options before the edited choice.
			header := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "> 1.") })
			if header < 0 {
				t.Fatal("prompt has no selected first option")
			}
			rows[header] = strings.Replace(rows[header], ">", " ", 1)
			keep := header + 1
			if tc.name == "amend" {
				keep = header + 3
			}
			rows = append(rows[:keep:keep], tail...)
			input := slices.IndexFunc(rows, func(row string) bool { return strings.HasSuffix(row, tc.text) })
			if input < 0 {
				t.Fatal("fixture has no input")
			}
			prompt.Rows = len(rows)
			prompt.CursorY = input
			p := proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: tc.text, Running: proto.ChatRunningStep}
			f.steerTicks(func(tick int) {
				if tick == 1 {
					f.setScreenRows(t, prompt, rows)
				} else if tick == 2 {
					rows[input] = tc.clear
					f.setScreenRows(t, prompt, rows)
				}
			})
			got, err := f.s.chatSend(t.Context(), p)
			want := proto.ChatSendResult{Reason: proto.ChatReadyWaiting}
			keys := []string{"%1 C-u"}
			if tc.name == "ctrl+u rebound" {
				want.Pasted, keys = true, nil
			}
			if err != nil || got != want {
				t.Fatalf("send = %+v err=%v, want %+v", got, err, want)
			}
			f.assertSteerKeys(t, keys...)
		})
	}
}

func agySteerFullTexts() []string {
	return []string{
		"Reply with only QUEUED_A.",
		"Reply with only QUEUED_B.\nMore detail",
		"Reply with only QUEUED_C " + strings.Repeat("x", 90) + "!",
	}
}

func TestAgySteerSubscription(t *testing.T) {
	f := newAgyChatFixture(t)
	config := f.steerConfig(t)
	_, id, record, _ := (agyAgent{}).ReadSelfState(f.s.cli.env, 200, nil)
	if id == "" || record == "" {
		t.Fatal("fixture has no session")
	}
	p := proto.ChatSubscribeParams{Agent: proto.AgentAgy, Session: "ph-app-1", Path: record}
	spec, _ := proto.LookupAgent(p.Agent)
	q := newChatSubscriptionQueue(p, spec)
	if q == nil {
		t.Fatal("subscription has no screen queue")
	}
	rows := agySteerFixtureRows(t, "s35_queue_three.plain.txt")
	f.setSteerPane(t, agySteerPane(t, rows))
	queue, running := q.readScreen(t.Context(), f.s, p)
	if !running || !queue.SendNow || len(queue.Items) != 3 || queue.Items[0].Withdrawable ||
		queue.Items[0].Truncated || !queue.Items[1].Truncated || !queue.Items[2].Truncated {
		t.Fatal("screen previews do not describe the queue")
	}
	full := agySteerFullTexts()
	for _, text := range full {
		f.s.recordChatSent(100, text)
	}
	queue, running = q.readScreen(t.Context(), f.s, p)
	if !running || !queue.SendNow || len(queue.Items) != len(full) {
		t.Fatal("running queue or sendNow missing")
	}
	for i, item := range queue.Items {
		if item.Text != full[i] || item.When != proto.ChatRunningTurn || item.Truncated || !item.Withdrawable {
			t.Fatalf("wrong restored queue item %d", i)
		}
	}

	setupTestWrite(t, config, `{"other":["alt+m","up"]}`)
	queue, _ = q.readScreen(t.Context(), f.s, p)
	if len(queue.Items) != len(full) || queue.SendNow || slices.ContainsFunc(queue.Items, func(item proto.ChatQueueItem) bool { return item.Withdrawable }) {
		t.Fatal("subscription offered gestures for overridden keys")
	}
	setupTestWrite(t, config, "{}")

	original := f.s.cli.env.ProcRoot
	fd := path.Join(original, "200/fd")
	if err := os.RemoveAll(fd); err != nil {
		t.Fatal(err)
	}
	queue, running = q.readScreen(t.Context(), f.s, p)
	if running || len(queue.Items) != 0 {
		t.Fatal("subscription returned a queue with no presence lock")
	}
	// Change the record without changing the pane's PID or waiting for its cache.
	other := "2e520cb8-f1fc-47ae-a1ac-15221c84e719"
	target := strings.Replace(agyTestPresenceTarget(t), agyTestID, other, 1)
	agyFakePresence(t, original, target)
	queue, running = q.readScreen(t.Context(), f.s, p)
	if running || len(queue.Items) != 0 {
		t.Fatal("subscription returned another conversation's queue")
	}
	p.Path = strings.Replace(strings.Replace(target, "/presence/", "/brain/", 1), ".lock", "/.system_generated/logs/transcript_full.jsonl", 1)
	if queue, running = q.readScreen(t.Context(), f.s, p); !running || len(queue.Items) != 3 {
		t.Fatal("subscription did not use the new conversation")
	}
}

func TestAgySteerQueueLayout(t *testing.T) {
	rows := agySteerFixtureRows(t, "s35_sending_one.plain.txt")
	pane := agySteerPane(t, rows)
	a := agyAgent{}
	sent := func() []string { return nil }
	queue, running := a.ReadChatScreenQueue(pane, sent)
	if !running || queue.SendNow || len(queue.Items) != 1 || queue.Items[0].When != proto.ChatRunningStep || queue.Items[0].Withdrawable {
		t.Fatal("sending batch has incorrect queue state")
	}
	marker := slices.Index(rows, agyQueueSending)
	rows = slices.Insert(rows, marker, "▸ Second immediate item")
	rows = slices.Insert(rows, marker+2, "└ Tip: a tip", "▸ Later item"+agyQueueSendHint)
	queue, running = a.ReadChatScreenQueue(agySteerPane(t, rows), sent)
	if !running || !queue.SendNow || len(queue.Items) != 3 || queue.Items[0].When != proto.ChatRunningStep ||
		queue.Items[1].When != proto.ChatRunningStep || queue.Items[2].When != proto.ChatRunningTurn ||
		queue.Items[2].Text != "Later item" || queue.Items[2].Withdrawable {
		t.Fatal("mixed queue has incorrect order, text, or gestures")
	}
	rows[marker+2] = "unrecognized row"
	queue, running = a.ReadChatScreenQueue(agySteerPane(t, rows), sent)
	if !running || len(queue.Items) != 0 || queue.SendNow {
		t.Fatal("unrecognized row did not hide queue while running")
	}
}

func TestAgySteerSubagentApprovalQueue(t *testing.T) {
	pane := agySubagentScreen(t, "subagent-needs-approval")
	pane = agyWithSubagentActivity(pane, "⣟  Working...", "▸ Follow-up"+agyQueueSendHint)
	queue, running := (agyAgent{}).ReadChatScreenQueue(pane, func() []string { return nil })
	if !running || !queue.SendNow || len(queue.Items) != 1 || queue.Items[0].When != proto.ChatRunningTurn || queue.Items[0].Text != "Follow-up" || !queue.Items[0].Withdrawable {
		t.Fatal("approval notice hid the parent's queue")
	}
	f := newAgyChatFixture(t)
	f.steerConfig(t)
	f.setSteerPane(t, pane)
	got, err := f.s.chatSendNow(t.Context(), proto.ChatQueueParams{Session: "ph-app-1", Agent: proto.AgentAgy})
	if err != nil || got != (proto.ChatActionResult{Sent: true}) {
		t.Fatalf("send now = %+v, err=%v", got, err)
	}
	f.assertSteerKeys(t, "%1 "+agySubmitKey)
}

func TestAgySteerQueueActions(t *testing.T) {
	queued := agySteerFixtureRows(t, "s35_queue_three.plain.txt")
	for _, tc := range []struct {
		name, reason, key string
	}{
		{"send-now", "", "%1 M-m"},
		{"interrupt", "", "%1 Escape"},
		{"send-now remapped", proto.ChatReasonKeys, ""},
		{"send-now step only", proto.ChatReasonEmpty, ""},
		{"withdraw remapped", proto.ChatReasonKeys, ""},
		{"withdraw missing full text", proto.ChatReasonEmpty, ""},
		{"withdraw mixed batches", proto.ChatReasonEmpty, ""},
		{"question", proto.ChatReadyWaiting, ""},
		{"approval", proto.ChatReadyWaiting, ""},
		{"unknown", proto.ChatReasonUnknown, ""},
		{"draft", proto.ChatReadyDraft, ""},
		{"idle", proto.ChatReadyIdle, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyChatFixture(t)
			config := f.steerConfig(t)
			f.setSteerPane(t, agySteerPane(t, queued))
			switch tc.name {
			case "send-now remapped":
				setupTestWrite(t, config, `{"other":["alt+m"]}`)
			case "send-now step only":
				f.setSteerPane(t, agySteerPane(t, agySteerFixtureRows(t, "s35_sending_one.plain.txt")))
			case "withdraw remapped":
				setupTestWrite(t, config, `{"other":["backspace"]}`)
			case "withdraw mixed batches":
				rows := slices.Insert(slices.Clone(queued), 8, agyQueueSending)
				f.setSteerPane(t, agySteerPane(t, rows))
				for _, text := range agySteerFullTexts() {
					f.s.recordChatSent(100, text)
				}
			case "question":
				f.setScreen(t, agyFixture(t, "32-question"))
			case "approval":
				f.setScreen(t, agyFixture(t, "29-approval"))
			case "unknown":
				f.setScreen(t, agyFixture(t, "35-panel-help"))
			case "draft":
				f.setSteerPane(t, agySteerDraft(t, queued, "existing draft"))
			case "idle":
				f.setScreen(t, agyFixture(t, "01-idle-auto"))
			}
			p := proto.ChatQueueParams{Session: "ph-app-1", Agent: proto.AgentAgy}
			if strings.HasPrefix(tc.name, "withdraw") || tc.name == "question" {
				got, err := f.s.chatWithdraw(t.Context(), p)
				if err != nil || len(got.Withdrawn) != 0 || got.Left || got.Reason != tc.reason {
					t.Fatalf("withdraw = %+v err=%v, want %q", got, err, tc.reason)
				}
			} else {
				var got proto.ChatActionResult
				var err error
				if tc.name == "interrupt" {
					got, err = f.s.chatInterrupt(t.Context(), proto.ChatInterruptParams{Session: p.Session, Agent: p.Agent})
					f.setSteerPane(t, agySteerPane(t, agySteerFixtureRows(t, "s35_interrupted_draft.plain.txt")))
					resend, sendErr := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: p.Session, Agent: p.Agent, Text: "message"})
					if sendErr != nil || resend != (proto.ChatSendResult{Reason: proto.ChatReadyDraft}) {
						t.Fatalf("send after interrupt = %+v err=%v", resend, sendErr)
					}
				} else {
					got, err = f.s.chatSendNow(t.Context(), p)
				}
				if err != nil || got != (proto.ChatActionResult{Sent: tc.key != "", Reason: tc.reason}) {
					t.Fatalf("action = %+v err=%v, want %q", got, err, tc.reason)
				}
			}
			if tc.key == "" {
				f.assertSteerKeys(t)
			} else {
				f.assertSteerKeys(t, tc.key)
			}
		})
	}
}

func TestAgySteerWithdraw(t *testing.T) {
	full := agySteerFullTexts()
	queued := agySteerFixtureRows(t, "s35_queue_three.plain.txt")
	running := agySteerFixtureRows(t, "fx_running_bgpanel.ansi")
	pulled := strings.Join(full, "\n")
	// The box wraps the long item where the queue did not (S35 U1).
	wrapped := strings.Join(full[:2], "\n") + "\n" + full[2][:40] + "\n" + full[2][40:]
	// The same first line and length, but not the batch any more.
	edited := full[0] + "\n" + strings.Repeat("y", utf8.RuneCountInString(withoutSpace(strings.Join(full[1:], ""))))
	for _, tc := range []struct {
		name, draft, reason string
		wantTexts, left     bool
	}{
		{"restores complete batch", pulled, "", true, false},
		{"wrapped", wrapped, "", true, false},
		{"history", "last sent message", proto.ChatReadyComposer, false, true},
		{"edited", edited, proto.ChatReadyComposer, false, true},
		{"typed while clearing", pulled, proto.ChatReadyComposer, true, true},
		{"extra text", pulled + "\nextra", proto.ChatReadyComposer, true, true},
		{"queue still present", pulled, proto.ChatReasonUnknown, false, true},
		{"still empty", "", proto.ChatReasonUnknown, false, true},
		{"approval after up", "", proto.ChatReadyWaiting, false, true},
		{"approval while clearing", pulled, proto.ChatReadyWaiting, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyChatFixture(t)
			f.steerConfig(t)
			for _, text := range full {
				f.s.recordChatSent(100, text)
			}
			f.setSteerPane(t, agySteerPane(t, queued))
			f.steerTicks(func(tick int) {
				switch {
				case tc.name == "approval after up" || tick > 1 && tc.name == "approval while clearing":
					f.setScreen(t, agyFixture(t, "29-approval"))
				case tc.name == "queue still present":
					f.setSteerPane(t, agySteerDraft(t, queued, tc.draft))
				case tick == 1 && tc.draft != "":
					f.setSteerPane(t, agySteerDraft(t, running, tc.draft))
				case tick == 2 && (tc.name == "restores complete batch" || tc.name == "wrapped"):
					f.setSteerPane(t, agySteerDraft(t, running, full[0]))
				case tick == 2 && tc.name == "typed while clearing":
					f.setSteerPane(t, agySteerDraft(t, running, full[0]+"\nmy own words"))
				default:
					f.setSteerPane(t, agySteerPane(t, running))
				}
			})
			got, err := f.s.chatWithdraw(t.Context(), proto.ChatWithdrawParams{Session: "ph-app-1", Agent: proto.AgentAgy})
			var want []string
			if tc.wantTexts {
				want = full
			}
			if err != nil || got.Left != tc.left || got.Reason != tc.reason || !slices.Equal(got.Withdrawn, want) {
				t.Fatalf("withdraw = %+v err=%v, want reason %q, left %v, %d texts", got, err, tc.reason, tc.left, len(want))
			}
			keys := []string{"%1 Up"}
			switch tc.name {
			case "restores complete batch", "wrapped":
				keys = append(keys, "%1 C-u BSpace", "%1 C-u BSpace")
			case "approval while clearing", "typed while clearing":
				keys = append(keys, "%1 C-u BSpace")
			case "queue still present", "still empty":
				if len(f.waits) != int(time.Second/chatTurnPoll) {
					t.Fatalf("polled %d times, want one second", len(f.waits))
				}
			}
			f.assertSteerKeys(t, keys...)
		})
	}
}

func TestAgySteerScreenEmptyComposer(t *testing.T) {
	fixture := agyFixture(t, "01-idle-auto")
	rows := agyScreenRows(t, fixture)
	pane := chatReadyPane{rows: rows, cols: fixture.Cols, cursorX: fixture.CursorX, cursorY: fixture.CursorY, cursorVisible: fixture.CursorVisible}
	if screen := (agyAgent{}).ChatSteerScreen(pane, proto.StateIdle); !screen.composer || !screen.empty {
		t.Fatalf("idle screen = %+v", screen)
	}
	// The marks EmptyChatComposer reads, but for the spinner (§6.15).
	moved := pane
	moved.cursorX = 6
	if screen := (agyAgent{}).ChatSteerScreen(moved, proto.StateIdle); screen.empty {
		t.Fatal("the cursor away from the start counted as empty")
	}
	_, bottom, ok := agyComposerBox(agyPlainRows(rows), pane.cols, pane.cursorX, pane.cursorY)
	if !ok || bottom+1 >= len(rows) {
		t.Fatal("no composer box")
	}
	listed := pane
	listed.rows = slices.Clone(rows)
	listed.rows[bottom+1] = "  /help   Show help             ↑/↓ Navigate"
	if screen := (agyAgent{}).ChatSteerScreen(listed, proto.StateIdle); screen.empty {
		t.Fatal("a completion list under the placeholder counted as empty")
	}
}
