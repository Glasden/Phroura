package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

func chatQueueTestPeer(t *testing.T, state *serveState) *servePeer {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	notifications := make(chan methodNotification, 16)
	server, client := net.Pipe()
	serverConn := proto.NewConn(server, proto.ConnOptions{Handler: state.handle})
	clientConn := proto.NewConn(client, proto.ConnOptions{OnNotify: func(method string, raw json.RawMessage) {
		select {
		case notifications <- methodNotification{method, raw}:
		case <-ctx.Done():
		}
	}})
	serverDone, clientDone := make(chan struct{}), make(chan struct{})
	go func() { serverConn.Run(); close(serverDone) }()
	go func() { clientConn.Run(); close(clientDone) }()
	t.Cleanup(func() {
		cancel()
		clientConn.Close()
		serverConn.Close()
		<-clientDone
		<-serverDone
		state.workers.Wait()
	})
	return &servePeer{conn: clientConn, ctx: ctx, notifications: notifications}
}

func chatQueueOperation(t *testing.T, op, content string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"type": "queue-operation", "operation": op, "content": content})
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func assertChatQueue(t *testing.T, event proto.ChatRowsParams, sendNow bool, texts ...string) {
	t.Helper()
	q := event.Queue
	if err := event.Validate(); err != nil || q == nil || q.SendNow != sendNow || len(q.Items) != len(texts) {
		t.Fatalf("queue = %+v, event validation = %v, want sendNow=%v items=%q", q, err, sendNow, texts)
	}
	for i, text := range texts {
		if q.Items[i].Text != text {
			t.Fatalf("item %d = %+v, want text %q", i, q.Items[i], text)
		}
	}
}

func TestChatQueueClaudeSubscription(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	record := path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")
	op := func(operation, text string) string { return chatQueueOperation(t, operation, text) }
	suffix := strings.Join(claudeQueueLines[2:], "\n") + "\n" +
		op("enqueue", "first") + op("enqueue", "second") + chatUserLine("history")
	// The first bytes of the tail look exactly like an enqueue line if the
	// prefix outside the replay window is ignored without skipping the line.
	partial := op("enqueue", "cut line")
	tail := partial + strings.Repeat("x", claudeQueueTail-len(partial)-len(suffix)-1) + "\n" + suffix
	writeTestFile(t, record, op("enqueue", "outside window")+"partial prefix "+tail)
	var sendNow atomic.Bool
	state := &serveState{cli: &cli{env: env}, steerFor: func(kind string, pid int) agentSteerState {
		if kind != proto.AgentClaude || pid != 200 {
			return agentSteerState{}
		}
		return agentSteerState{SendNow: sendNow.Load(), Withdraw: true}
	}}
	peer := chatQueueTestPeer(t, state)
	peer.hello(t)
	first := chatSubscribeTest(t, peer, record, 1)
	assertChatQueue(t, first, false, "first", "second")
	if !first.Reset || len(first.Rows) != 1 || first.Rows[0].Text != "history" {
		t.Fatalf("initial rows = %+v", first.Rows)
	}
	for _, item := range first.Queue.Items {
		if item.When != proto.ChatRunningStep || !item.Withdrawable || item.Truncated {
			t.Fatalf("Claude entry = %+v", item)
		}
	}

	if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
		t.Fatal(err)
	}
	// Rebuild the same queue independently of the replay cursor. A later
	// dequeue tests that the replayed operations did not duplicate entries.
	after := int64(0)
	resume := proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: proto.AgentClaude, Path: record, After: &after, File: first.File}
	if err := peer.call(proto.MethodChatSubscribe, resume, nil); err != nil {
		t.Fatal(err)
	}
	replayed := chatEvent(t, peer)
	assertChatQueue(t, replayed, false, "first", "second")
	if replayed.Reset || replayed.Start != after || replayed.End != first.End {
		t.Fatalf("resume = %+v", replayed)
	}

	chatAppend(t, record, op("enqueue", "third")+op("enqueue", "fourth"))
	added := chatEvent(t, peer)
	assertChatQueue(t, added, false, "first", "second", "third", "fourth")
	if len(added.Rows) != 0 || added.Start != first.End || added.End <= added.Start {
		t.Fatalf("queue record update = %+v", added)
	}
	chatAppend(t, record, op("remove", "second"))
	assertChatQueue(t, chatEvent(t, peer), false, "first", "third", "fourth")
	// Harness entries still take part in dequeue; removing them leaves the
	// visible snapshot untouched. The next ordinary row must omit the queue.
	chatAppend(t, record, op("dequeue", "")+op("dequeue", "")+op("remove", "unmatched")+chatUserLine("visible"))
	unchanged := chatEvent(t, peer)
	if unchanged.Queue != nil || len(unchanged.Rows) != 1 || unchanged.Rows[0].Text != "visible" {
		t.Fatalf("ordinary rows = %+v", unchanged)
	}
	chatAppend(t, record, op("dequeue", ""))
	assertChatQueue(t, chatEvent(t, peer), false, "third", "fourth")
	chatAppend(t, record, op("popAll", "third"))
	assertChatQueue(t, chatEvent(t, peer), false, "fourth")

	sendNow.Store(true)
	keyChanged := chatEvent(t, peer)
	assertChatQueue(t, keyChanged, true, "fourth")
	if len(keyChanged.Rows) != 0 || keyChanged.Start != keyChanged.End {
		t.Fatalf("key-only update = %+v", keyChanged)
	}
	writeClaudeSelfState(t, config, "shell", selfStateSessionID, "/workspace/app")
	assertChatQueue(t, chatEvent(t, peer), false)
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	chatNoEvent(t, peer)
	chatAppend(t, record, op("enqueue", "new turn"))
	assertChatQueue(t, chatEvent(t, peer), true, "new turn")
	mustRemoveSelfState(t, path.Join(env.ProcRoot, "200/stat"))
	assertChatQueue(t, chatEvent(t, peer), false)

	var history map[string]json.RawMessage
	if err := peer.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: first.End}, &history); err != nil {
		t.Fatal(err)
	}
	if _, ok := history["queue"]; ok {
		t.Fatal("history exposed a queue")
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	ended := chatEvent(t, peer)
	if !ended.Ended || ended.Queue != nil {
		t.Fatalf("ended = %+v", ended)
	}
}

func TestChatQueueClaudeMissingRecord(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	record := path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")
	peer := newServePeer(t, env)
	peer.hello(t)
	waiting := chatSubscribeTest(t, peer, record, 1)
	assertChatQueue(t, waiting, false)
	if !waiting.Reset || waiting.File != "" {
		t.Fatalf("waiting = %+v", waiting)
	}
	writeTestFile(t, record, chatUserLine("hello"))
	created := chatEvent(t, peer)
	if !created.Reset || created.File == "" || created.Queue != nil {
		t.Fatalf("created = %+v", created)
	}
}

func TestClaudeQueueRebuildIncludesTailBoundary(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	record := path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")
	first := chatQueueOperation(t, "enqueue", "first line of the tail")
	padding := strings.Repeat("x", claudeQueueTail-len(first)-1) + "\n"
	writeTestFile(t, record, chatUserLine("history")+first+padding)
	peer := newServePeer(t, env)
	peer.hello(t)
	assertChatQueue(t, chatSubscribeTest(t, peer, record, 1), true, "first line of the tail")

	file, _, queue := openClaudeChatQueue(env, proto.PaneAgent{PID: 200, TranscriptPath: record})
	if file == nil {
		t.Fatal("record did not open")
	}
	defer file.Close()
	if got := queue.user(); !reflect.DeepEqual(got, []string{"first line of the tail"}) {
		t.Fatalf("action queue = %q", got)
	}
}

func TestClaudeQueueRebuildIgnoresPreviousProcess(t *testing.T) {
	f := newChatActionFixture(t)
	f.state(t, "busy")
	start := time.Unix(1794370000, 0).UTC()
	writeTestFile(t, path.Join(f.s.cli.env.ProcRoot, "stat"), fmt.Sprintf("btime %d\n", start.Unix()-1784758))
	record := f.claudeSteerRecord()
	line := func(text, timestamp string) string {
		data, _ := json.Marshal(map[string]string{"type": "queue-operation", "operation": "enqueue", "content": text, "timestamp": timestamp})
		return string(data) + "\n"
	}
	old := line("previous process", start.Add(-time.Millisecond).Format(time.RFC3339Nano))
	writeTestFile(t, record, old)
	p := proto.ChatQueueParams{Session: "ph-app-1", Agent: proto.AgentClaude, TranscriptPath: record}
	now, err := f.s.chatSendNow(t.Context(), p)
	withdraw, withdrawErr := f.s.chatWithdraw(t.Context(), p)
	if err != nil || now.Reason != proto.ChatReasonEmpty || withdrawErr != nil || withdraw.Reason != proto.ChatReasonEmpty {
		t.Fatalf("send now %+v %v; withdraw %+v %v", now, err, withdraw, withdrawErr)
	}
	f.assertSteerKeys(t)
	writeTestFile(t, record, old+line("same second", start.Add(100*time.Millisecond).Format(time.RFC3339Nano))+
		line("unparseable timestamp", "unknown")+steerQueueLine("enqueue", "missing timestamp")+
		`{"type":"queue-operation","operation":"enqueue","content":"non-string timestamp","timestamp":123}`+"\n")
	peer := newServePeer(t, f.s.cli.env)
	peer.hello(t)
	assertChatQueue(t, chatSubscribeTest(t, peer, record, 1), true, "same second", "unparseable timestamp", "missing timestamp", "non-string timestamp")
	// Incremental updates still apply appended lines even if their clocks differ.
	chatAppend(t, record, line("appended", start.Add(-time.Second).Format(time.RFC3339)))
	assertChatQueue(t, chatEvent(t, peer), true, "same second", "unparseable timestamp", "missing timestamp", "non-string timestamp", "appended")
}

func TestChatQueueFirstEventAtFrameLimit(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	record := path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")
	row := strings.Repeat("x", 150<<10)
	queued := strings.Repeat("<", proto.MaxChatQueueTextBytes)
	line := chatQueueOperation(t, "enqueue", queued)
	writeTestFile(t, record, strings.Repeat(chatUserLine(row), 2)+strings.Repeat(line, proto.MaxChatQueueItems))
	peer := newServePeer(t, env)
	peer.hello(t)
	first := chatSubscribeTest(t, peer, record, 2)
	if !first.Reset || first.End != first.Start || first.Queue == nil || !first.Queue.Valid() || len(first.Queue.Items) != proto.MaxChatQueueItems {
		t.Fatalf("first reset = %v %d:%d, queue present = %v", first.Reset, first.Start, first.End, first.Queue != nil)
	}
	for _, item := range first.Queue.Items {
		if item.Text != queued || item.Truncated {
			t.Fatal("the reset lost queue text")
		}
	}
	rows := chatEvent(t, peer)
	if rows.Reset || rows.Start != first.End || rows.Queue != nil || len(rows.Rows) != 2 || rows.Rows[0].Text != row || rows.Rows[1].Text != row {
		t.Fatalf("rows after reset = reset %v, start %d, queue present %v, %d rows", rows.Reset, rows.Start, rows.Queue != nil, len(rows.Rows))
	}
}

// Fake tmux serves a mutable styled capture with pane metadata.
// Markers let the tests check which commands ran without saving screen output.
func chatQueueCodexEnv(t *testing.T) (Env, string, string) {
	t.Helper()
	env := testMethodEnv(t)
	env.ProcRoot = t.TempDir()
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{
		{100, 1, 100, 200, "bash", nil},
		{200, 100, 200, 200, "codex-wrapper", nil},
		{300, 200, 200, 200, "codex", nil},
	})
	writeTestFile(t, path.Join(env.ProcRoot, "300/stat"), "300 (codex) S 200 200 100 34817 200"+strings.Repeat(" 0", 13)+" 12345\n")
	env, screen, calls := chatQueueScreenEnv(t, env)
	for _, pid := range []string{"200", "300"} {
		writeTestFile(t, path.Join(env.ProcRoot, pid, "environ"), "CODEX_HOME="+path.Join(path.Dir(screen), "codex")+"\x00")
	}
	return env, screen, calls
}

func chatQueueScreenEnv(t *testing.T, env Env) (Env, string, string) {
	t.Helper()
	dir := t.TempDir()
	screen, calls, tmux := path.Join(dir, "screen"), path.Join(dir, "calls"), path.Join(dir, "tmux")
	beforeScreen := path.Join(dir, "before-screen")
	pane := path.Join(dir, "pane")
	writeTestFile(t, pane, "100 0 0\n")
	writeTestFile(t, calls, "")
	writeTestFile(t, tmux, fmt.Sprintf(`#!/bin/sh
case "$*" in
  *" -V") printf 'tmux 3.8\n' ;;
  *" list-sessions "*) exit 1 ;;
  *"display-message -p -t =ph-code-1:"*"capture-pane -e -p -t =ph-code-1:"*)
    printf 'screen\n' >> %s
    if [ -x %s ]; then %s; fi
    /bin/cat %s
    ;;
  *"display-message -p -t =ph-code-1:"*)
    printf 'pane\n' >> %s
    /bin/cat %s
    ;;
  *)
    printf 'unexpected\n' >> %s
    exit 1
    ;;
esac
`, shellQuote(calls), shellQuote(beforeScreen), shellQuote(beforeScreen),
		shellQuote(screen), shellQuote(calls), shellQuote(pane), shellQuote(calls)))
	if err := os.Chmod(tmux, 0700); err != nil {
		t.Fatal(err)
	}
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return tmux, nil
		}
		return "", exec.ErrNotFound
	}
	return env, screen, calls
}

func writeChatQueueCodexScreen(t *testing.T, file string, running bool, steer string) {
	t.Helper()
	rows := append([]string(nil), codexQueueScreen...)
	if !running {
		rows[4] = "• Finished"
	}
	rows[7] = codexQueueItemMarker + steer
	rows[14] = "\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m"
	writeTestFile(t, file+".new", fmt.Sprintf("100 0 0 120 %d 2 14 1\n%s\n", len(rows), strings.Join(rows, "\n")))
	if err := os.Rename(file+".new", file); err != nil {
		t.Fatal(err)
	}
}

func chatQueueTmuxCalls(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestChatQueueCodexSubscription(t *testing.T) {
	env, screen, calls := chatQueueCodexEnv(t)
	record := path.Join(t.TempDir(), "sessions/2026/11/22/rollout-queue.jsonl")
	writeTestFile(t, record, "")
	const initialSteer = "SCRIPT ack steer-enter"
	writeChatQueueCodexScreen(t, screen, true, initialSteer)
	const full = "SCRIPT ack queued-tab\nsecond line restored from the latest send"
	state := &serveState{cli: &cli{env: env}}
	state.recordChatSent(100, "unrelated older paste")
	state.recordChatSent(100, full)
	peer := newServePeer(t, env)
	peer.hello(t)
	params := proto.ChatSubscribeParams{SubscriptionID: "cs_queue", Agent: proto.AgentCodex, Path: record, Session: "ph-code-1"}
	if err := peer.call(proto.MethodChatSubscribe, params, nil); err != nil {
		t.Fatal(err)
	}
	first := chatEvent(t, peer)
	assertChatQueue(t, first, false, initialSteer, full)
	if !first.Reset || !reflect.DeepEqual(first.Queue.Items, []proto.ChatQueueItem{
		{Text: initialSteer, When: proto.ChatRunningStep},
		{Text: full, When: proto.ChatRunningTurn, Withdrawable: true},
	}) {
		t.Fatalf("Codex queue = %+v", first.Queue)
	}
	if got := chatQueueTmuxCalls(t, calls); got != "screen\n" {
		t.Fatalf("initial sample used unexpected tmux calls: %q", got)
	}
	for i, steer := range []string{"second steer", "third steer"} {
		writeChatQueueCodexScreen(t, screen, true, steer)
		assertChatQueue(t, chatEvent(t, peer), false, steer, full)
		if got := chatQueueTmuxCalls(t, calls); got != strings.Repeat("screen\n", i+2) {
			t.Fatalf("running sample %d used unexpected tmux calls: %q", i+2, got)
		}
	}

	chatAppend(t, record, "{\"type\":\"invisible\"}\n")
	writeChatQueueCodexScreen(t, screen, false, initialSteer)
	runningChangeAt := time.Now()
	idle := chatEvent(t, peer)
	if elapsed := time.Since(runningChangeAt); elapsed < 300*time.Millisecond || elapsed > 1500*time.Millisecond {
		t.Fatalf("running poll after %s", elapsed)
	}
	assertChatQueue(t, idle, false)
	if len(idle.Rows) != 0 || idle.Start != idle.End || idle.End != first.End {
		t.Fatalf("idle event = %+v", idle)
	}

	// A hook from the real binary underneath the wrapper names this
	// transcript. The next idle poll runs on the slow interval.
	hook := hookStateRecord{
		Kind: proto.AgentCodex, PID: 300, ProcStart: "12345", State: proto.StateRunning,
		SessionID: "queue", TranscriptPath: record, At: "2026-11-22T13:00:00Z",
	}
	putHookState(t, env, hook)
	writeChatQueueCodexScreen(t, screen, true, initialSteer)
	idleChangeAt := time.Now()
	assertChatQueue(t, chatEvent(t, peer), false, initialSteer, full)
	if elapsed := time.Since(idleChangeAt); elapsed < 1500*time.Millisecond || elapsed > 3500*time.Millisecond {
		t.Fatalf("idle poll after %s", elapsed)
	}

	// The next identity check must clear the live queue when the same pane's
	// hook names a different transcript.
	before := strings.Count(chatQueueTmuxCalls(t, calls), "screen\n")
	hook.TranscriptPath = path.Join(path.Dir(record), "rollout-other.jsonl")
	putHookState(t, env, hook)
	assertChatQueue(t, chatEvent(t, peer), false)
	got := chatQueueTmuxCalls(t, calls)
	if after := strings.Count(got, "screen\n"); after <= before || got != strings.Repeat("screen\n", after) {
		t.Fatalf("transcript revalidation used unexpected tmux calls: %q", got)
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if ended := chatEvent(t, peer); !ended.Ended || ended.Queue != nil {
		t.Fatalf("ended = %+v", ended)
	}
	if strings.Contains(chatQueueTmuxCalls(t, calls), "unexpected\n") {
		t.Fatal("subscription ran an unexpected tmux command")
	}
}

func TestChatQueueCodexOmittedTurnAndSentPrefix(t *testing.T) {
	items := make([]chatScreenQueueItem, 0, proto.MaxChatQueueItems+1)
	for range proto.MaxChatQueueItems {
		items = append(items, chatScreenQueueItem{text: "shown", when: proto.ChatRunningStep, truncated: true})
	}
	items = append(items, chatScreenQueueItem{text: "later", when: proto.ChatRunningTurn})
	queue := chatQueueFromCodex(items, []string{"shown oldest", "shown full"}, true)
	if !queue.Valid() || queue.SendNow || len(queue.Items) != proto.MaxChatQueueItems || queue.Items[0].Text != "shown" || !queue.Items[0].Truncated {
		t.Fatalf("queue = %+v", queue)
	}
}

func TestChatQueueCodexUntruncatedSentText(t *testing.T) {
	items := []chatScreenQueueItem{{text: "ok", when: proto.ChatRunningStep}}
	queue := chatQueueFromCodex(items, []string{"ok to proceed"}, false)
	if queue.Items[0].Text != "ok" || queue.Items[0].Truncated {
		t.Fatalf("untruncated queue item = %+v", queue.Items[0])
	}
	items[0].text = "the same"
	queue = chatQueueFromCodex(items, []string{"the\nsame", "the same with extra text"}, false)
	if queue.Items[0].Text != "the\nsame" {
		t.Fatalf("exact match ignoring whitespace = %+v", queue.Items[0])
	}
}

func TestChatQueueCodexScreenRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, footer string
		items        []string
		count        int
	}{
		{"visible turn header without items", "", []string{codexQueueTurnHeader}, 1},
		{"unrecognized queue shape", "", []string{"unrecognized row"}, 0},
		{"approval footer", "Press enter to confirm or esc to cancel", nil, 0},
		{"question footer", "enter to submit answer", nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := append([]string{steerRunningRow, codexQueueStepHeader, "  ↳ steer"}, tc.items...)
			cursorY := len(rows)
			rows = append(rows, steerEmptyBox, tc.footer)
			pane := chatReadyPane{rows: rows, cols: 120, cursorX: 2, cursorY: cursorY, cursorVisible: true}
			queue, _ := (codexAgent{}).ReadChatScreenQueue(pane, func() []string { return nil })
			if queue.SendNow || len(queue.Items) != tc.count {
				t.Fatalf("queue = %+v", queue)
			}
		})
	}
}

func TestChatQueueSubscriptionHidesRemappedActions(t *testing.T) {
	t.Run("Claude", func(t *testing.T) {
		env, config := claudeSelfStateEnv(t)
		writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
		writeTestFile(t, path.Join(config, "keybindings.json"), `{"bindings":[{"context":"Global","bindings":{"up":null,"ctrl+x ctrl+s":null}}]}`)
		record := path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")
		writeTestFile(t, record, steerQueueLine("enqueue", "first"))
		peer := newServePeer(t, env)
		peer.hello(t)
		event := chatSubscribeTest(t, peer, record, 1)
		assertChatQueue(t, event, false, "first")
		if event.Queue.Items[0].Withdrawable {
			t.Fatal("queue offered remapped withdrawal")
		}
	})
	t.Run("Codex", func(t *testing.T) {
		env, screen, _ := chatQueueCodexEnv(t)
		writeTestFile(t, path.Join(path.Dir(screen), "codex", "config.toml"), "[tui.keymap.global]\ncustom = ['Escape', 'shift-left']\n")
		record := path.Join(t.TempDir(), "sessions/2026/11/22/rollout-queue.jsonl")
		p := proto.ChatSubscribeParams{SubscriptionID: "cs_queue", Agent: proto.AgentCodex, Path: record, Session: "ph-code-1"}
		spec, _ := proto.LookupAgent(proto.AgentCodex)
		q := newChatSubscriptionQueue(p, spec)
		s := &serveState{cli: &cli{env: env}, tmux: tmuxRunner{env: env}}
		writeChatQueueCodexScreen(t, screen, true, "next step")
		value, _ := q.readScreen(t.Context(), s, p)
		if len(value.Items) != 2 || value.Items[1].Withdrawable {
			t.Fatalf("queue after remapping shift-left = %+v", value)
		}
		data, err := os.ReadFile(screen)
		if err != nil {
			t.Fatal(err)
		}
		data = []byte(strings.NewReplacer(codexQueueTurnHeader, "", "  ↳ SCRIPT ack queued-tab", "", "    second line…", "", "    shift+← edit last queued message", "").Replace(string(data)))
		writeTestFile(t, screen, string(data))
		value, _ = q.readScreen(t.Context(), s, p)
		if len(value.Items) != 1 || value.SendNow {
			t.Fatalf("queue after remapping Escape = %+v", value)
		}
	})
}

func TestChatQueueCodexBeforeRecord(t *testing.T) {
	env, screen, _ := chatQueueCodexEnv(t)
	record := path.Join(t.TempDir(), "sessions/2026/11/22/rollout-queue.jsonl")
	writeChatQueueCodexScreen(t, screen, true, "first")
	peer := newServePeer(t, env)
	peer.hello(t)
	p := proto.ChatSubscribeParams{SubscriptionID: "cs_queue", Agent: proto.AgentCodex, Path: record, Session: "ph-code-1"}
	if err := peer.call(proto.MethodChatSubscribe, p, nil); err != nil {
		t.Fatal(err)
	}
	first := chatEvent(t, peer)
	if !first.Reset || first.File != "" || first.Start != 0 || first.End != 0 || len(first.Rows) != 0 {
		t.Fatalf("missing record reset = %+v", first)
	}
	writeChatQueueCodexScreen(t, screen, true, "second")
	for {
		change := chatEvent(t, peer)
		if change.Reset || change.File != "" || change.Start != 0 || change.End != 0 || len(change.Rows) != 0 || change.Queue == nil {
			t.Fatalf("missing record update = %+v", change)
		}
		// A capture can run into the screen deadline under contention.
		if len(change.Queue.Items) > 0 {
			assertChatQueue(t, change, false, "second", "SCRIPT ack queued-tab\nsecond line")
			return
		}
	}
}

func TestChatQueueCodexPaneCache(t *testing.T) {
	env, _, _ := chatQueueCodexEnv(t)
	record := path.Join(t.TempDir(), "sessions/2026/11/22/rollout-queue.jsonl")
	hook := hookStateRecord{
		Kind: proto.AgentCodex, PID: 300, ProcStart: "12345", State: proto.StateRunning,
		SessionID: "queue", TranscriptPath: record, At: "2026-11-22T13:00:00Z",
	}
	putHookState(t, env, hook)
	var cache chatScreenQueuePane
	start := time.Now()
	if !cache.accepts(t.Context(), env, 100, proto.AgentCodex, record, start) {
		t.Fatal("matching hook rejected")
	}
	hook.TranscriptPath = path.Join(path.Dir(record), "rollout-other.jsonl")
	putHookState(t, env, hook)
	cached := cache.agent
	if cache.accepts(t.Context(), env, 100, proto.AgentCodex, record, start.Add(1500*time.Millisecond)) || cache.agent != cached {
		t.Fatal("did not recheck the hook using the cached process")
	}
	if !cache.accepts(t.Context(), env, 100, proto.AgentCodex, hook.TranscriptPath, start.Add(1500*time.Millisecond)) {
		t.Fatal("did not accept the new record from the same process")
	}
	expired := start.Add(2 * time.Second)
	if cache.accepts(t.Context(), env, 100, proto.AgentCodex, record, expired) {
		t.Fatal("reused a stale match")
	}
	hook.TranscriptPath = record
	putHookState(t, env, hook)
	if !cache.accepts(t.Context(), env, 100, proto.AgentCodex, record, expired) {
		t.Fatal("reused the previous record's mismatch")
	}
	if !cache.accepts(t.Context(), env, 300, proto.AgentCodex, record, expired) {
		t.Fatal("reused the previous pane's mismatch for a new PID")
	}
}

func TestChatQueueSubscriptionWithoutScreen(t *testing.T) {
	env, screen, calls := chatQueueCodexEnv(t)
	record := path.Join(t.TempDir(), "sessions/2026/11/22/rollout-queue.jsonl")
	writeTestFile(t, record, "")
	peer := newServePeer(t, env)
	peer.hello(t)
	p := proto.ChatSubscribeParams{SubscriptionID: "cs_queue", Agent: proto.AgentCodex, Path: record}
	if err := peer.call(proto.MethodChatSubscribe, p, nil); err != nil {
		t.Fatal(err)
	}
	if first := chatEvent(t, peer); !first.Reset || first.Queue != nil || first.Recap != nil {
		t.Fatalf("Codex without session = %+v", first)
	}
	claude := chatSubscribeTest(t, peer, chatTestFile(t, ""), 1)
	assertChatQueue(t, claude, false)
	if claude.Suggestion != nil {
		t.Fatalf("Claude without session = %+v", claude)
	}
	// A Claude child's transcript is also excluded from the queue feature.
	child := path.Join(t.TempDir(), "projects", "project", "chat", "subagents", "agent-a.jsonl")
	writeTestFile(t, child, "")
	if err := peer.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_child", Agent: proto.AgentClaude, Path: child}, nil); err != nil {
		t.Fatal(err)
	}
	if first := chatEvent(t, peer); !first.Reset || first.Queue != nil {
		t.Fatalf("Claude child = %+v", first)
	}
	chatNoEvent(t, peer)
	if got := chatQueueTmuxCalls(t, calls); got != "" {
		t.Fatalf("unexpected tmux calls: %q", got)
	}

	// With a session the combined capture runs once. The process check must
	// reject even a Codex-shaped screen when the pane has another agent.
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{
		{200, 100, 200, 200, "claude", nil}, {300, 200, 200, 200, "claude", nil},
	})
	writeChatQueueCodexScreen(t, screen, true, "different agent")
	p.SubscriptionID, p.Session = "cs_mismatch", "ph-code-1"
	if err := peer.call(proto.MethodChatSubscribe, p, nil); err != nil {
		t.Fatal(err)
	}
	assertChatQueue(t, chatEvent(t, peer), false)
	if got := chatQueueTmuxCalls(t, calls); got != "screen\n" {
		t.Fatalf("unexpected tmux calls: %q", got)
	}
}
