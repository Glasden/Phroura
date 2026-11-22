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
		return agentSteerState{SendNow: sendNow.Load()}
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
	dir := t.TempDir()
	screen, calls, tmux := path.Join(dir, "screen"), path.Join(dir, "calls"), path.Join(dir, "tmux")
	writeTestFile(t, calls, "")
	writeTestFile(t, tmux, fmt.Sprintf(`#!/bin/sh
case "$*" in
  *" -V") printf 'tmux 3.8\n' ;;
  *" list-sessions "*) exit 1 ;;
  *"display-message -p -t =ph-code-1:"*"capture-pane -e -p -t =ph-code-1:"*)
    printf 'screen\n' >> %s
    /bin/cat %s
    ;;
  *"display-message -p -t =ph-code-1:"*)
    printf 'pane\n' >> %s
    printf '100 0 0\n'
    ;;
  *)
    printf 'unexpected\n' >> %s
    exit 1
    ;;
esac
`, shellQuote(calls), shellQuote(screen), shellQuote(calls), shellQuote(calls)))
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
	state.recordChatSent(100, "SCRIPT ack queued-tab\nsecond line older")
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
	queue := chatQueueFromCodex(items, []string{"shown oldest", "shown full"})
	if !queue.Valid() || queue.SendNow || len(queue.Items) != proto.MaxChatQueueItems || queue.Items[0].Text != "shown full" {
		t.Fatalf("queue = %+v", queue)
	}
}

func TestChatQueueCodexUntruncatedSentText(t *testing.T) {
	items := []chatScreenQueueItem{{text: "ok", when: proto.ChatRunningStep}}
	queue := chatQueueFromCodex(items, []string{"ok to proceed"})
	if queue.Items[0].Text != "ok" || queue.Items[0].Truncated {
		t.Fatalf("untruncated queue item = %+v", queue.Items[0])
	}
	items[0].text = "the same"
	queue = chatQueueFromCodex(items, []string{"the\nsame", "the same with extra text"})
	if queue.Items[0].Text != "the\nsame" {
		t.Fatalf("exact match ignoring whitespace = %+v", queue.Items[0])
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
	if !cache.accepts(t.Context(), env, 100, proto.AgentCodex, record, start.Add(1500*time.Millisecond)) {
		t.Fatal("rechecked the same PID before expiry")
	}
	expired := start.Add(2 * time.Second)
	if cache.accepts(t.Context(), env, 100, proto.AgentCodex, record, expired) {
		t.Fatal("reused a stale match")
	}
	hook.TranscriptPath = record
	putHookState(t, env, hook)
	if cache.accepts(t.Context(), env, 100, proto.AgentCodex, record, expired) {
		t.Fatal("rechecked a cached mismatch")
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
	if first := chatEvent(t, peer); !first.Reset || first.Queue != nil {
		t.Fatalf("Codex without session = %+v", first)
	}
	assertChatQueue(t, chatSubscribeTest(t, peer, chatTestFile(t, ""), 1), false)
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
