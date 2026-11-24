package helper

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

type agyChatFixture struct {
	s                                             *serveState
	calls, pasted, ready, action, screen, entered string
	now                                           time.Time
	waits                                         []time.Duration
}

func newAgyChatFixture(t *testing.T) *agyChatFixture {
	t.Helper()
	dir := t.TempDir()
	f := &agyChatFixture{now: time.Unix(1794370000, 0)}
	for _, field := range []struct {
		name  string
		value *string
	}{
		{"calls", &f.calls}, {"pasted", &f.pasted}, {"ready", &f.ready}, {"action", &f.action}, {"screen", &f.screen}, {"entered", &f.entered},
	} {
		*field.value = path.Join(dir, field.name)
	}
	script := `printf '%s\n' "$@" >> ` + shellQuote(f.calls) + `
case "$4" in
has-session) exit 0;;
display-message) case "$8" in
*cursor_x*) case "$8" in
 *pane_id*) /bin/cat ` + shellQuote(f.action) + `;;
 *) case " $* " in
  *' -e '*) /bin/cat ` + shellQuote(f.ready) + `;;
  *) /bin/cat ` + shellQuote(f.screen) + `;;
 esac;;
 esac;;
*) printf '%%1 100 1\n';;
esac;;
load-buffer) /bin/cat >> ` + shellQuote(f.pasted) + `;;
send-keys) : > ` + shellQuote(f.entered) + `;;
paste-buffer|delete-buffer) exit 0;;
*) exit 2;;
esac`
	runner := searchFakeRunner(t, script)
	env := testMethodEnv(t)
	env.LookPath = runner.env.LookPath
	env.ProcRoot = t.TempDir()
	runner.env = env
	writeChatReadyProcs(t, runner.env.ProcRoot, []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "agy", nil}})
	agyFakePresence(t, runner.env.ProcRoot, agyTestPresenceTarget(t))
	f.s = &serveState{cli: &cli{env: runner.env, stdout: io.Discard}, tmux: runner, chatNow: func() time.Time { return f.now }}
	f.s.chatDelay = func(ctx context.Context, delay time.Duration) error {
		f.waits = append(f.waits, delay)
		f.now = f.now.Add(delay)
		return ctx.Err()
	}
	return f
}

func agyTestPresenceTarget(t *testing.T) string {
	t.Helper()
	return path.Join(t.TempDir(), ".gemini/antigravity-cli/presence", agyTestID+".lock")
}

func (f *agyChatFixture) setScreen(t *testing.T, fixture agyScreenFixture) {
	t.Helper()
	f.setScreenRows(t, fixture, agyScreenRows(t, fixture))
}

func (f *agyChatFixture) setScreenRows(t *testing.T, fixture agyScreenFixture, rows []string) {
	t.Helper()
	header := fmt.Sprintf("100 0 0 %d %d %d %d %d", fixture.Cols, fixture.Rows, fixture.CursorX, fixture.CursorY, boolInt(fixture.CursorVisible))
	styled := strings.Join(rows, "\n") + "\n"
	writeTestFile(t, f.ready, header+"\n"+styled)
	writeTestFile(t, f.action, header+" %1 1\n"+styled)
	writeTestFile(t, f.screen, header+"\n"+strings.Join(agyPlainRows(rows), "\n")+"\n")
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func TestAgyChatScreenChecks(t *testing.T) {
	fixtures := agyScreenFixtures(t)
	for _, name := range []string{"01-idle-auto", "06-draft-home", "09-slash-home", "20-running-early", "29-approval", "32-question", "35-panel-help", "43-idle-with-background-task", "49-attach-one", "51-attach-expanded"} {
		t.Run(name, func(t *testing.T) {
			f := newAgyChatFixture(t)
			index := slices.IndexFunc(fixtures, func(v agyScreenFixture) bool { return v.Name == name })
			fixture := fixtures[index]
			f.setScreen(t, fixture)
			wantReason := ""
			switch fixture.State {
			case proto.StateRunning:
				wantReason = proto.ChatReadyRunning
			case proto.StateWaiting:
				wantReason = proto.ChatReadyWaiting
			default:
				if !fixture.EmptyComposer {
					wantReason = proto.ChatReadyComposer
				} else if fixture.Draft != nil && *fixture.Draft {
					// Attachments left above the composer would go with the send (ADR-0063).
					wantReason = proto.ChatReadyDraft
				}
			}
			ready, err := f.s.chatReady(context.Background(), proto.ChatReadyParams{Session: "ph-app-1", Agent: proto.AgentAgy})
			if err != nil || ready.Reason != wantReason || ready.Ready != (wantReason == "") {
				t.Fatalf("ready = %+v, err=%v, want reason %q", ready, err, wantReason)
			}
			params := proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: "message"}
			initial := chatReadyPane{pid: 100, paneID: "%1"}
			_, reason, err := f.s.checkChatSend(context.Background(), params, initial, true, params.Text)
			if err != nil || reason != wantReason {
				t.Fatalf("send check = %q, err=%v, want %q", reason, err, wantReason)
			}
			// The check immediately before Enter must also use its own screen state,
			// without interpreting this call's pasted draft as a preexisting draft.
			_, reason, err = f.s.checkChatSend(context.Background(), params, initial, false, params.Text)
			switch fixture.State {
			case proto.StateWaiting, proto.StateRunning:
			case "":
				// Not recognized after the paste either (a panel opened meanwhile): no Enter.
				wantReason = proto.ChatReadyComposer
			default:
				wantReason = ""
			}
			if err != nil || reason != wantReason {
				t.Fatalf("post-paste check = %q, err=%v, want %q", reason, err, wantReason)
			}
			calls, _ := os.ReadFile(f.calls)
			if strings.Count(string(calls), "\ncapture-pane\n") != 3 {
				t.Fatal("Chat checks did not reuse exactly one capture each")
			}
			if strings.Contains(string(calls), "\ncapture-pane\n-p\n") {
				t.Fatal("Chat captured a second plain screen")
			}
		})
	}
}

func TestAgyWaitChatTurnScreen(t *testing.T) {
	fixtures := agyScreenFixtures(t)
	for _, mode := range []string{"starts", "timeout", "unreadable", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f := newAgyChatFixture(t)
			f.setScreen(t, fixtures[0])
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "unreadable" {
				writeTestFile(t, f.screen, "unreadable\n")
			}
			if mode == "cancelled" {
				cancel()
			}
			delay := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if d != chatTurnPoll {
					t.Fatalf("poll delay %v", d)
				}
				if mode == "starts" {
					f.setScreen(t, fixtures[19])
				}
				return delay(ctx, d)
			}
			f.s.waitChatTurn(ctx, proto.AgentAgy, 200, "%1")
			switch mode {
			case "starts":
				if len(f.waits) != 1 {
					t.Fatalf("waits = %v", f.waits)
				}
			case "timeout":
				if len(f.waits) != 40 {
					t.Fatalf("poll count = %d, want 40", len(f.waits))
				}
			default:
				if len(f.waits) != 0 {
					t.Fatal("waited on an unreadable/cancelled screen")
				}
			}
			calls, _ := os.ReadFile(f.calls)
			if mode != "cancelled" && (!strings.Contains(string(calls), "\n-t\n%1\n") || !strings.Contains(string(calls), "\ncapture-pane\n-p\n")) {
				t.Fatal("turn wait did not capture the pane id in plain text")
			}
		})
	}
}

func TestAgyChatSendScreen(t *testing.T) {
	f := newAgyChatFixture(t)
	fixtures := agyScreenFixtures(t)
	f.setScreen(t, fixtures[0])
	delay := f.s.chatDelay
	f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
		if _, err := os.Stat(f.entered); err == nil {
			f.setScreen(t, fixtures[19])
		}
		return delay(ctx, d)
	}
	got, err := f.s.chatSend(context.Background(), proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: "message\\ \n"})
	if err != nil || !got.Sent {
		t.Fatalf("send = %+v, err=%v", got, err)
	}
	pasted, _ := os.ReadFile(f.pasted)
	if string(pasted) != "message\\ " {
		t.Fatal("final backslash was not protected")
	}
	if !slices.Equal(f.waits, []time.Duration{chatPasteWait, chatTurnPoll}) {
		t.Fatalf("waits = %v", f.waits)
	}
}

func TestTmuxSnapshotAgyScreenCapabilities(t *testing.T) {
	dir := t.TempDir()
	base, polling, calls, screen := path.Join(dir, "base"), path.Join(dir, "polling"), path.Join(dir, "calls"), path.Join(dir, "screen")
	var original, extended strings.Builder
	for i, kind := range []string{"agy", "codex", "agy", "agy", "bash", "agy"} {
		id := i + 1
		if id == 6 {
			id = 1
		} // A linked pane appears in another window: capture once.
		fields := []string{"ph-app-1", "$1", "/workspace/app", "1793448000", "1", "@" + strconv.Itoa(i), kind, "1", "%" + strconv.Itoa(id), strconv.Itoa(id * 100), "/workspace/app", kind, "1", "/tmp/socket", "", "", "", ""}
		original.WriteString(paneRecord(fields...))
		mode, dead := "0", "0"
		if id == 3 {
			mode = "1"
		}
		if id == 4 {
			dead = "1"
		}
		extended.WriteString(paneRecord(append(fields, mode, dead)...))
	}
	writeTestFile(t, base, original.String())
	writeTestFile(t, polling, extended.String())
	pane := agySubagentScreen(t, "subagent-needs-approval")
	writeTestFile(t, screen, fmt.Sprintf("100 0 0 %d %d 2 %d 1\n%s\n", pane.cols, len(pane.rows), pane.cursorY, strings.Join(pane.rows, "\n")))
	script := `printf '%s\n' "$@" >> ` + shellQuote(calls) + `
case "$4" in
list-panes) case "$*" in
 *pane_in_mode*) ` + snapshotCommand(polling) + `;;
 *) ` + snapshotCommand(base) + `;;
esac;;
display-message) /bin/cat ` + shellQuote(screen) + `;;
*) exit 2;;
esac`
	runner := searchFakeRunner(t, script)
	runner.env.ProcRoot = t.TempDir()
	for i, kind := range []string{"agy", "codex", "agy", "agy", "bash"} {
		writeChatReadyProcs(t, runner.env.ProcRoot, []chatReadyProc{{(i + 1) * 100, 1, (i + 1) * 100, (i + 1) * 100, kind, nil}})
	}
	for _, enabled := range []bool{false, true} {
		writeTestFile(t, calls, "")
		snap, err := runner.snapshotWithScreens(context.Background(), enabled)
		if err != nil || len(snap.Sessions) != 1 || len(snap.Sessions[0].Windows) != 6 {
			t.Fatalf("snapshot err=%v", err)
		}
		out, _ := os.ReadFile(calls)
		count := strings.Count(string(out), "\ncapture-pane\n")
		want := 0
		if enabled {
			want = 1
		}
		if count != want {
			t.Fatalf("captures = %d, want %d", count, want)
		}
		for _, window := range snap.Sessions[0].Windows {
			p := window.Panes[0]
			if p.Agent == nil {
				continue
			}
			var expected proto.PaneAgent
			if enabled && p.ID == "%1" {
				expected.State, expected.Waiting = proto.StateWaiting, proto.AgentWaitingSubagent
				expected.Blocked = []proto.PaneBlocked{{Type: "self", Role: "Writer2", Tool: "Bash", Detail: "mkdir -p notes && echo hello > notes/hello.txt"}}
			}
			if p.Agent.State != expected.State || p.Agent.Waiting != expected.Waiting || !slices.Equal(p.Agent.Blocked, expected.Blocked) {
				t.Fatalf("pane %s status=%q/%q, blocked count=%d, want %q/%q and %d items", p.ID, p.Agent.State, p.Agent.Waiting, len(p.Agent.Blocked), expected.State, expected.Waiting, len(expected.Blocked))
			}
		}
	}
	// A failed capture does not discard identity or the surrounding snapshot.
	writeTestFile(t, screen, "bad capture\n")
	snap, err := runner.snapshotWithScreens(context.Background(), true)
	if err != nil || snap.Sessions[0].Windows[0].Panes[0].Agent.State != "" {
		t.Fatal("unreadable screen failed snapshot")
	}
}

func TestChatReadySubagentApproval(t *testing.T) {
	idle := agySubagentScreen(t, "subagent-needs-approval")
	// chat.ready uses styled capture to distinguish a bare composer from draft text.
	idle.rows[idle.cursorY] = "\x1b[32m>\x1b[39m"
	for _, tc := range []struct {
		name      string
		pane      chatReadyPane
		isRunning bool
	}{
		{"parent idle", idle, false},
		{"spinner within ten rows above the block", agyWithSubagentActivity(idle, append([]string{"⣟  Working..."}, slices.Repeat([]string{"▸ queued"}, 9)...)...), true},
		{"spinner outside ten rows above the block", agyWithSubagentActivity(idle, append([]string{"⣟  Working..."}, slices.Repeat([]string{"▸ queued"}, 10)...)...), false},
		{"blank above the block", agyWithSubagentActivity(idle, "⣟  Working...", ""), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyChatFixture(t)
			f.setSteerPane(t, tc.pane)
			p := proto.ChatReadyParams{Session: "ph-app-1", Agent: proto.AgentAgy}
			check, interrupt := proto.ChatReadyResult{Ready: true}, proto.ChatReadyResult{Reason: proto.ChatReadyIdle}
			if tc.isRunning {
				check, interrupt = proto.ChatReadyResult{Reason: proto.ChatReadyRunning}, proto.ChatReadyResult{Ready: true}
			}
			if got, err := f.s.chatReady(t.Context(), p); err != nil || got != check {
				t.Fatalf("ready = %+v, err=%v, want %+v", got, err, check)
			}
			p.Interrupt = true
			if got, err := f.s.chatReady(t.Context(), p); err != nil || got != interrupt {
				t.Fatalf("interrupt readiness = %+v, err=%v, want %+v", got, err, interrupt)
			}
			got, err := f.s.chatInterrupt(t.Context(), proto.ChatInterruptParams{Session: p.Session, Agent: p.Agent})
			if want := (proto.ChatActionResult{Sent: interrupt.Ready, Reason: interrupt.Reason}); err != nil || got != want {
				t.Fatalf("interrupt = %+v, err=%v, want %+v", got, err, want)
			}
			if tc.isRunning {
				f.assertSteerKeys(t, "%1 Escape")
			} else {
				f.assertSteerKeys(t)
			}
		})
	}
}

func TestChatSendSubagentApproval(t *testing.T) {
	idle := agySubagentScreen(t, "subagent-needs-approval")
	idle.rows[idle.cursorY] = "\x1b[32m>\x1b[39m"
	running := agyWithSubagentActivity(idle, "⣟  Working...")
	const message = "message to the parent"
	for _, tc := range []struct {
		name, when, key string
		before, after   chatReadyPane
		queued          bool
	}{
		{"ordinary send", "", "Enter", idle, running, false},
		{"idle alternate submit", "", agySubmitKey, idle, running, false},
		{"steer running parent", proto.ChatRunningStep, agySubmitKey, running, agyWithSubagentActivity(idle, "⣟  Working...", "▸ "+message), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgyChatFixture(t)
			if tc.key == agySubmitKey {
				f.steerConfig(t)
			}
			f.setSteerPane(t, tc.before)
			f.steerTicks(func(tick int) {
				if tick == 1 {
					draft := tc.before
					draft.rows = slices.Clone(draft.rows)
					draft.rows[draft.cursorY] = "> " + message
					draft.cursorX = 2 + len(message)
					f.setSteerPane(t, draft)
				} else {
					f.setSteerPane(t, tc.after)
				}
			})
			got, err := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: message, Running: tc.when})
			if want := (proto.ChatSendResult{Sent: true, Queued: tc.queued}); err != nil || got != want {
				t.Fatalf("send = %+v, err=%v, want %+v", got, err, want)
			}
			f.assertSteerKeys(t, "%1 "+tc.key)
			if tc.key == "Enter" && !slices.Equal(f.waits, []time.Duration{chatPasteWait, chatTurnPoll}) {
				t.Fatalf("send did not wait for the parent turn to start: waits=%v", f.waits)
			}
		})
	}
}

func TestAgyScreenCaptureTimeout(t *testing.T) {
	runner := searchFakeRunner(t, "exec /bin/sleep 10")
	start := time.Now()
	if runner.captureAgentScreen(context.Background(), "%1") != nil {
		t.Fatal("timed out screen was readable")
	}
	if time.Since(start) > time.Second {
		t.Fatal("screen capture was not bounded")
	}
}

func TestAgySelfStateScreenIdentity(t *testing.T) {
	env := Env{ProcRoot: t.TempDir()}
	target := agyTestPresenceTarget(t)
	agyFakePresence(t, env.ProcRoot, target)
	fixtures := agyScreenFixtures(t)
	for _, index := range []int{0, 19, 28, 31, 34} {
		f := fixtures[index]
		screen := &agentScreen{rows: agyPlainRows(agyScreenRows(t, f)), cols: f.Cols, cursorX: f.CursorX, cursorY: f.CursorY, cursorVisible: f.CursorVisible}
		agent := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200}
		readAgentSelfState(env, nil, agent, screen)
		root := strings.TrimSuffix(target, "/antigravity-cli/presence/"+agyTestID+".lock")
		if agent.SessionID != agyTestID || agent.TranscriptPath != agyTranscript(root, agyTestID) || agent.State != f.State || agent.Waiting != f.Waiting {
			t.Fatalf("fixture %s did not merge identity and screen state", f.Name)
		}
	}
	agent := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200}
	readAgentSelfState(env, nil, agent, nil)
	if agent.State != "" || agent.Waiting != "" || agent.SessionID != agyTestID || agent.TranscriptPath == "" {
		t.Fatal("unreadable screen lost identity")
	}
}

func agyFixture(t *testing.T, name string) agyScreenFixture {
	t.Helper()
	fixtures := agyScreenFixtures(t)
	index := slices.IndexFunc(fixtures, func(v agyScreenFixture) bool { return v.Name == name })
	if index < 0 {
		t.Fatal("no fixture", name)
	}
	return fixtures[index]
}

// TestAgyChipsNotRecognized: an expanded list whose hint a narrow pane cuts short,
// and a composer whose top rule is the screen's first row, are not read as no
// attachments (ADR-0063).
func TestAgyChipsNotRecognized(t *testing.T) {
	f := agyFixture(t, "51-attach-expanded")
	rows := agyScreenRows(t, f)
	hint := slices.IndexFunc(rows, func(r string) bool { return strings.TrimRight(plainStyledRow(r), " ") == agyAttachedCollapse })
	if hint < 0 {
		t.Fatal("no hint under the files")
	}
	a := agyAgent{}
	for _, cut := range []string{"  (ctrl+o to collaps", "  (ctrl+o to co…", "  (ctrl"} {
		rows := slices.Clone(rows)
		rows[hint] = cut
		if n, ok := a.ChatImageChips(rows, f.Cols, f.CursorY); ok || !a.ChatDraft(rows, f.Cols, f.CursorY) {
			t.Errorf("%q: %d, %v", cut, n, ok)
		}
	}
	for _, name := range []string{"01-idle-auto", "51-attach-expanded"} {
		f := agyFixture(t, name)
		rows := agyScreenRows(t, f)
		top := f.CursorY - 1
		if n, ok := a.ChatImageChips(rows[top:], f.Cols, f.CursorY-top); ok || !a.ChatDraft(rows[top:], f.Cols, f.CursorY-top) {
			t.Errorf("%s from the rule down: %d, %v", name, n, ok)
		}
	}
}

func TestAgyChatReadyAttachments(t *testing.T) {
	for _, tc := range []struct {
		screen string
		images int
		ready  bool
	}{
		{"49-attach-one", 1, true},
		{"49-attach-one", 2, false},
		{"50-attach-two", 2, true},
		{"51-attach-expanded", 2, true},
		// Mid-send the box holds what the send pasted, or a notice and no cursor.
		{"53-attach-after-path", 1, true},
		{"52-attach-gif", 1, true},
		{"57-width44-attach-two", 2, true},
		{"01-idle-auto", 1, false},
		{"55-idle-after-image", 1, false},
	} {
		t.Run(fmt.Sprint(tc.screen, tc.images), func(t *testing.T) {
			f := newAgyChatFixture(t)
			f.setScreen(t, agyFixture(t, tc.screen))
			got, err := f.s.chatReady(context.Background(), proto.ChatReadyParams{Session: "ph-app-1", Agent: proto.AgentAgy, Images: tc.images})
			want := proto.ChatReadyResult{Ready: true}
			if !tc.ready {
				want = proto.ChatReadyResult{Reason: proto.ChatReadyImages}
			}
			if err != nil || got != want {
				t.Fatalf("ready = %+v, err=%v, want %+v", got, err, want)
			}
		})
	}
}

func TestAgyChatSendAttachments(t *testing.T) {
	// SVG and the others agy attaches but Claude doesn't count too: one already
	// attached doesn't stand in for an image after it (ADR-0063).
	for _, mode := range []string{"image", "gif", "file then image", "svg then image", "svg then image not attached", "not attached", "no text", "left attached"} {
		t.Run(mode, func(t *testing.T) {
			f := newAgyChatFixture(t)
			f.setScreen(t, agyFixture(t, "01-idle-auto"))
			dir := t.TempDir()
			image, gif, notes, svg := path.Join(dir, "shot.png"), path.Join(dir, "anim.gif"), path.Join(dir, "notes.txt"), path.Join(dir, "logo.SVG")
			for _, name := range []string{image, gif, notes, svg} {
				writeTestFile(t, name, "data")
			}
			p := proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: "what is it?", Attachments: []string{image}}
			attached := "49-attach-one"
			switch mode {
			case "gif":
				p.Attachments, attached = []string{gif}, "52-attach-gif"
			case "file then image":
				p.Attachments, attached = []string{notes, image}, "53-attach-after-path"
			case "svg then image", "svg then image not attached":
				p.Attachments = []string{svg, image}
			case "no text":
				p.Text = " \n"
			case "left attached":
				f.setScreen(t, agyFixture(t, "49-attach-one"))
			}
			delay := f.s.chatDelay
			f.s.chatDelay = func(ctx context.Context, d time.Duration) error {
				if _, err := os.Stat(f.entered); err == nil {
					f.setScreen(t, agyFixture(t, "20-running-early"))
				} else if d == chatImagePoll && mode != "not attached" {
					name := attached
					if pasted, _ := os.ReadFile(f.pasted); mode == "svg then image" && strings.Contains(string(pasted), image) {
						name = "50-attach-two"
					}
					f.setScreen(t, agyFixture(t, name))
				}
				return delay(ctx, d)
			}
			got, err := f.s.chatSend(context.Background(), p)
			pasted, _ := os.ReadFile(f.pasted)
			_, entered := os.Stat(f.entered)
			switch mode {
			case "no text":
				requireCode(t, err, proto.CodeInvalidParams)
				if len(pasted) != 0 || entered == nil {
					t.Fatal("attachments without text touched the pane")
				}
				return
			case "left attached":
				if err != nil || got.Reason != proto.ChatReadyDraft || len(pasted) != 0 || entered == nil {
					t.Fatalf("send over waiting attachments = %+v, err=%v", got, err)
				}
				return
			case "not attached":
				if err != nil || got.Reason != proto.ChatReadyImages || !got.Pasted || entered == nil || string(pasted) != image+" " {
					t.Fatalf("send with no attachment row = %+v, err=%v", got, err)
				}
				return
			case "svg then image not attached":
				if err != nil || got.Reason != proto.ChatReadyImages || !got.Pasted || entered == nil || string(pasted) != svg+" "+image+" " {
					t.Fatalf("send with the image not attached = %+v, err=%v", got, err)
				}
				return
			}
			if err != nil || !got.Sent {
				t.Fatalf("send = %+v, err=%v", got, err)
			}
			want := ""
			for _, a := range p.Attachments {
				want += a + " "
			}
			if string(pasted) != want+p.Text {
				t.Fatal("pasted the wrong inputs")
			}
			if !slices.Contains(f.waits, chatImagePoll) {
				t.Fatalf("did not wait for the image: %v", f.waits)
			}
		})
	}
}

func TestChatSendApprovalWithUnrecognizedAttachments(t *testing.T) {
	idle := agySubagentScreen(t, "subagent-needs-approval")
	idle.rows[idle.cursorY] = "\x1b[32m>\x1b[39m"
	idle = agyWithSubagentActivity(idle, "  ▸ 📎 1 media att…")
	f := newAgyChatFixture(t)
	f.setSteerPane(t, idle)
	got, err := f.s.chatSend(t.Context(), proto.ChatSendParams{Session: "ph-app-1", Agent: proto.AgentAgy, Text: "message"})
	if err != nil || got.Sent || got.Reason != proto.ChatReadyDraft {
		t.Fatalf("send=%+v, err=%v", got, err)
	}
	f.assertSteerKeys(t)
}
