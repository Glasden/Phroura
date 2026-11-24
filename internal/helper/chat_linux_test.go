package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func chatTestFile(t *testing.T, content string) string {
	t.Helper()
	name := path.Join(t.TempDir(), "projects", "project", "chat.jsonl")
	writeTestFile(t, name, content)
	return name
}
func chatUserLine(text string) string {
	b, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": text}})
	return string(b) + "\n"
}
func chatEvent(t *testing.T, p *servePeer) proto.ChatRowsParams {
	t.Helper()
	var event proto.ChatRowsParams
	waitMethodNotification(t, p, proto.NotifyChatRows, &event)
	return event
}
func chatSubscribeTest(t *testing.T, p *servePeer, name string, n int) proto.ChatRowsParams {
	t.Helper()
	if err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: "claude", Path: name, MaxRows: n}, nil); err != nil {
		t.Fatal(err)
	}
	return chatEvent(t, p)
}
func chatAppend(t *testing.T, name, content string) {
	t.Helper()
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}
func chatNoEvent(t *testing.T, p *servePeer) {
	t.Helper()
	select {
	case e := <-p.notifications:
		if e.method == proto.NotifyChatRows {
			t.Fatalf("unexpected chat event: %s", e.raw)
		}
	case <-time.After(350 * time.Millisecond):
	}
}
func TestChatSubscribeAppendAndResume(t *testing.T) {
	name := chatTestFile(t, chatUserLine("one")+chatUserLine("two")+chatUserLine("three"))
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	first := chatSubscribeTest(t, p, name, 2)
	if !first.Reset || first.File == "" || len(first.Rows) != 2 || first.Rows[0].Text != "two" || first.Rows[1].Text != "three" {
		t.Fatalf("reset=%+v", first)
	}
	chatAppend(t, name, chatUserLine("four"))
	next := chatEvent(t, p)
	if next.Reset || next.Start != first.End || len(next.Rows) != 1 || next.Rows[0].Text != "four" {
		t.Fatalf("append=%+v", next)
	}
	half := chatUserLine("half complete")
	chatAppend(t, name, half[:len(half)-1])
	chatNoEvent(t, p)
	chatAppend(t, name, "\n")
	full := chatEvent(t, p)
	if full.Start != next.End || full.Rows[0].Text != "half complete" {
		t.Fatal(full)
	}
	chatAppend(t, name, "{bad}\n"+`{"type":"mode"}`+"\n")
	chatNoEvent(t, p)
	chatAppend(t, name, chatUserLine("after invisible"))
	visible := chatEvent(t, p)
	if visible.Start != full.End || visible.Rows[0].Text != "after invisible" {
		t.Fatal(visible)
	}
	if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
		t.Fatal(err)
	}
	resume := proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: "claude", Path: name, After: &visible.End, File: visible.File}
	resume.File = first.File
	if err := p.call(proto.MethodChatSubscribe, resume, nil); err != nil {
		t.Fatal(err)
	}
	chatNoEvent(t, p)
	chatAppend(t, name, chatUserLine("resumed"))
	resumed := chatEvent(t, p)
	if resumed.Reset || resumed.Start != visible.End || resumed.Rows[0].Text != "resumed" {
		t.Fatal(resumed)
	}
	if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file  string
		after int64
	}{{"wrong", resumed.End}, {first.File, resumed.End + 1}, {first.File, 1}} {
		resume.File = tc.file
		resume.After = &tc.after
		if err := p.call(proto.MethodChatSubscribe, resume, nil); err != nil {
			t.Fatal(err)
		}
		if event := chatEvent(t, p); !event.Reset {
			t.Fatal("expected reset")
		}
		if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
			t.Fatal(err)
		}
	}
}
func TestChatEmptyAndReplyOrder(t *testing.T) {
	name := chatTestFile(t, "")
	env := testMethodEnv(t)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	env.Stdin = inR
	exited := make(chan int, 1)
	go func() { exited <- Run(env, []string{"serve", "--stdio"}, outW, io.Discard); outW.Close() }()
	defer func() {
		inW.Close()
		outR.Close()
		select {
		case <-exited:
		case <-time.After(time.Second):
			t.Error("serve did not stop")
		}
	}()
	scanner := bufio.NewScanner(outR)
	write := func(v any) { b, _ := json.Marshal(v); go func() { inW.Write(append(b, '\n')) }() }
	write(map[string]any{"jsonrpc": "2.0", "id": 0, "method": "hello", "params": proto.ServeHelloParams{Protocol: proto.Version}})
	if !scanner.Scan() {
		t.Fatal("hello missing")
	}
	write(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "chat.subscribe", "params": proto.ChatSubscribeParams{SubscriptionID: "cs_1", Agent: "claude", Path: name}})
	if !scanner.Scan() || !strings.Contains(scanner.Text(), `"result":{}`) || !strings.Contains(scanner.Text(), `"id":1`) {
		t.Fatalf("result must be first: %s", scanner.Text())
	}
	if !scanner.Scan() {
		t.Fatal("event missing")
	}
	var event struct {
		Params proto.ChatRowsParams `json:"params"`
	}
	if json.Unmarshal(scanner.Bytes(), &event) != nil || !event.Params.Reset || event.Params.File == "" || event.Params.Rows == nil || len(event.Params.Rows) != 0 || event.Params.Start != 0 || event.Params.End != 0 {
		t.Fatalf("empty: %s", scanner.Text())
	}
}
func TestChatHistoryPagination(t *testing.T) {
	var content strings.Builder
	for i := 0; i < 15; i++ {
		content.WriteString(chatUserLine(fmt.Sprint(i)))
		content.WriteString(`{"type":"mode"}` + "\n")
	}
	name := chatTestFile(t, content.String())
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	tail := chatSubscribeTest(t, p, name, 1000)
	var joined []proto.ChatRow
	before := tail.End
	for before > 0 {
		var page proto.ChatHistoryResult
		if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: before, MaxRows: 2}, &page); err != nil {
			t.Fatal(err)
		}
		if page.Start >= before {
			t.Fatal("did not progress")
		}
		joined = append(page.Rows, joined...)
		before = page.Start
	}
	if !reflect.DeepEqual(joined, tail.Rows) {
		t.Fatalf("pagination: %+v != %+v", joined, tail.Rows)
	}
	for _, offset := range []int64{1, tail.End + 1} {
		requireCode(t, p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: offset}, nil), proto.CodeInvalidParams)
	}
	var empty proto.ChatHistoryResult
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: 0}, &empty); err != nil || empty.Start != 0 || empty.Rows == nil || len(empty.Rows) > 0 {
		t.Fatal(empty, err)
	}
}
func TestChatInvisibleHistoryBudget(t *testing.T) {
	invisible := `{"type":"mode","padding":"` + strings.Repeat("x", 1<<20) + `"}` + "\n"
	name := chatTestFile(t, chatUserLine("start")+strings.Repeat(invisible, 10))
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	first := chatSubscribeTest(t, p, name, 1000)
	if len(first.Rows) != 0 || first.Start == 0 {
		t.Fatal("reset did not enforce scan budget")
	}
	var page proto.ChatHistoryResult
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: first.End}, &page); err != nil || len(page.Rows) != 0 || page.Start <= 0 || page.Start >= first.End {
		t.Fatal(page, err)
	}
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: page.Start}, &page); err != nil || page.Start != 0 || len(page.Rows) != 1 || page.Rows[0].Text != "start" {
		t.Fatal(page, err)
	}
}
func TestChatEnded(t *testing.T) {
	for _, kind := range []string{"deleted", "replaced", "shortened"} {
		t.Run(kind, func(t *testing.T) {
			name := chatTestFile(t, chatUserLine("hi"))
			p := newServePeer(t, testMethodEnv(t))
			p.hello(t)
			first := chatSubscribeTest(t, p, name, 0)
			switch kind {
			case "deleted":
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				writeTestFile(t, name+".new", chatUserLine("replacement"))
				if err := os.Rename(name+".new", name); err != nil {
					t.Fatal(err)
				}
			case "shortened":
				if err := os.Truncate(name, 0); err != nil {
					t.Fatal(err)
				}
			}
			ended := chatEvent(t, p)
			if !ended.Ended || ended.Start != first.End || ended.End != first.End || ended.Rows == nil {
				t.Fatal(ended)
			}
			requireCode(t, p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: 0}, nil), proto.CodeNotFound)
			requireCode(t, p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil), proto.CodeNotFound)
		})
	}
}
func TestChatLimits(t *testing.T) {
	name := chatTestFile(t, chatUserLine(strings.Repeat("<", 2<<20)))
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	first := chatSubscribeTest(t, p, name, 1000)
	checkChatEventSize(t, first)
	if len(first.Rows) != 1 || !first.Rows[0].Truncated {
		t.Fatal("large text was not truncated")
	}
	// More than 16 MiB is never parsed, but the next record still arrives.
	chatAppend(t, name, chatUserLine(strings.Repeat("x", proto.MaxChatLineBytes+1))+chatUserLine("after giant"))
	var got []proto.ChatRow
	for len(got) < 2 {
		e := chatEvent(t, p)
		checkChatEventSize(t, e)
		got = append(got, e.Rows...)
	}
	if len(got) != 2 || got[0].Notice != proto.ChatNoticeSkipped || got[1].Text != "after giant" {
		t.Fatalf("giant row results: %d", len(got))
	}
	// One transcript record owns all of its rows and is capped as a unit.
	block := `{"type":"text","text":"` + strings.Repeat("界", 50000) + `"}`
	line := `{"type":"assistant","message":{"content":[` + strings.TrimSuffix(strings.Repeat(block+",", 12), ",") + `]}}` + "\n"
	chatAppend(t, name, line)
	e := chatEvent(t, p)
	checkChatEventSize(t, e)
	if len(e.Rows) < 2 || !e.Rows[len(e.Rows)-1].Truncated {
		t.Fatal("record was not capped")
	}
	for _, r := range e.Rows {
		if r.Offset != e.Rows[0].Offset {
			t.Fatal("record was split")
		}
	}
	chatNoEvent(t, p)
	// Backlog is drained into several bounded events without waiting per batch.
	big := chatUserLine(strings.Repeat("x", 50<<10))
	started := time.Now()
	chatAppend(t, name, strings.Repeat(big, 40))
	count, events := 0, 0
	previous := e.End
	var backlog []proto.ChatRowsParams
	for count < 40 {
		e := chatEvent(t, p)
		backlog = append(backlog, e)
		if e.Start != previous {
			t.Fatal("discontinuous backlog")
		}
		previous = e.End
		count += len(e.Rows)
		events++
	}
	elapsed := time.Since(started)
	if elapsed >= 2500*time.Millisecond {
		t.Fatalf("backlog drained in %s", elapsed)
	}
	for _, e := range backlog {
		checkChatEventSize(t, e)
	}
	t.Logf("drained %d events in %s", events, elapsed)
	if events < 20 {
		t.Fatal("backlog not split")
	}
}
func checkChatEventSize(t *testing.T, e proto.ChatRowsParams) {
	t.Helper()
	b, _ := json.Marshal(e.Rows)
	if len(b) > proto.MaxChatRowsBytes {
		t.Fatalf("rows size %d", len(b))
	}
	envelope, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "chat.rows", "params": e})
	if len(envelope) > proto.MaxMessageSize {
		t.Fatal("message too large")
	}
	for _, r := range e.Rows {
		b, _ := json.Marshal(r)
		if len(b) > proto.MaxChatRowBytes || len(r.Text) > proto.MaxChatTextBytes {
			t.Fatal("row too large")
		}
	}
}
func TestChatPathLimitsAndSentinel(t *testing.T) {
	env := testMethodEnv(t)
	logs := path.Join(env.Getenv("HOME"), ".phroura", "logs")
	writeTestFile(t, path.Join(logs, "serve.log"), "chat sentinel test\n")
	p := newServePeer(t, env)
	p.hello(t)
	sentinel := "CHAT_CONTENT_SENTINEL_817926"
	name := chatTestFile(t, chatUserLine(sentinel)+"{\""+sentinel+"\":bad}\n")
	subscribe := func(id, agent, file string) error {
		return p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: id, Agent: agent, Path: file}, nil)
	}
	link := name + "-link.jsonl"
	if err := os.Symlink(name, link); err != nil {
		t.Fatal(err)
	}
	fifo := name + "-fifo.jsonl"
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	dir := name + "-dir.jsonl"
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path.Join(t.TempDir(), "wrong.jsonl"), link, fifo, dir} {
		start := time.Now()
		e := requireCode(t, subscribe("cs_bad", "claude", file), proto.CodeNotFound)
		if strings.Contains(e.Message, file) || time.Since(start) > time.Second {
			t.Fatal("unsafe path error or blocking open")
		}
	}
	requireCode(t, subscribe("cs_bad", "gemini", name), proto.CodeUnsupported)
	requireCode(t, subscribe("cs_bad", "pi", name), proto.CodeNotFound)
	requireCode(t, subscribe("cs_bad", "codex", name), proto.CodeNotFound)
	for i := 0; i < proto.MaxChatSubscriptions; i++ {
		id := fmt.Sprintf("cs_%d", i)
		if err := subscribe(id, "claude", name); err != nil {
			t.Fatal(err)
		}
		event := chatEvent(t, p)
		if event.Rows[0].Text != sentinel {
			t.Fatal("missing content")
		}
	}
	requireCode(t, subscribe("cs_0", "claude", name), proto.CodeInvalidParams)
	requireCode(t, subscribe("cs_17", "claude", name), proto.CodeTooLarge)
	// After workers have finished parsing, inspect stderr and every serve log.
	if strings.Contains(p.logs.String(), sentinel) {
		t.Fatal("content leaked to stderr")
	}
	entries, err := os.ReadDir(logs)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		b, err := os.ReadFile(path.Join(logs, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), sentinel) {
			t.Fatal("content leaked to log")
		}
	}
}

// TestChatWaitsForTheRecord: a new session's record isn't there before its first message,
// nor maybe its directory: the subscription says so with a reset without a file, and reads
// it as it comes, from its start, resumed or not; what comes there that is no record ends
// it, and it can end as it waits.
func TestChatWaitsForTheRecord(t *testing.T) {
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	dir := path.Join(t.TempDir(), "projects", "new")
	name := path.Join(dir, "chat.jsonl")
	empty := func(t *testing.T) {
		t.Helper()
		e := chatEvent(t, p)
		if !e.Reset || e.File != "" || e.Start != 0 || e.End != 0 || len(e.Rows) != 0 || e.Ended {
			t.Fatalf("waiting: %+v", e)
		}
		if e.Validate() != nil {
			t.Fatal("an invalid event")
		}
	}
	// The record came: a reset with its file, the text in it or, opened as it was being
	// written, in the event after.
	came := func(t *testing.T, text string) (reset proto.ChatRowsParams, end int64) {
		t.Helper()
		reset = chatEvent(t, p)
		if !reset.Reset || reset.File == "" || reset.Start != 0 {
			t.Fatalf("came: %+v", reset)
		}
		rows, end := reset.Rows, reset.End
		if len(rows) == 0 {
			next := chatEvent(t, p)
			if next.Reset || next.Start != reset.End {
				t.Fatalf("after: %+v", next)
			}
			rows, end = next.Rows, next.End
		}
		if len(rows) != 1 || rows[0].Text != text {
			t.Fatalf("rows %+v", rows)
		}
		return reset, end
	}
	unsubscribe := func(t *testing.T, id string) {
		t.Helper()
		if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: id}, nil); err != nil {
			t.Fatal(err)
		}
	}

	first := chatSubscribeTest(t, p, name, 0)
	if !first.Reset || first.File != "" || len(first.Rows) != 0 {
		t.Fatalf("waiting: %+v", first)
	}
	var history proto.ChatHistoryResult
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: 0}, &history); err != nil || history.Start != 0 || len(history.Rows) != 0 {
		t.Fatalf("history %+v, %v", history, err)
	}
	requireCode(t, p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: 5}, nil), proto.CodeInvalidParams)
	chatNoEvent(t, p)
	writeTestFile(t, name, chatUserLine("first message"))
	reset, end := came(t, "first message")
	chatAppend(t, name, chatUserLine("second"))
	next := chatEvent(t, p)
	if next.Reset || next.Start != end || next.Rows[0].Text != "second" {
		t.Fatalf("next: %+v", next)
	}
	unsubscribe(t, "cs_test")

	// Resumed at a record gone: it waits as for a new one, and reads the next from its
	// start.
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	after := next.End
	if err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: "claude", Path: name, After: &after, File: reset.File}, nil); err != nil {
		t.Fatal(err)
	}
	empty(t)
	writeTestFile(t, name, chatUserLine("again"))
	came(t, "again")
	unsubscribe(t, "cs_test")

	// What comes there is no record: it ends.
	other := path.Join(dir, "other.jsonl")
	if err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_other", Agent: "claude", Path: other}, nil); err != nil {
		t.Fatal(err)
	}
	empty(t)
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if ended := chatEvent(t, p); !ended.Ended || ended.Reset || len(ended.Rows) != 0 {
		t.Fatalf("ended: %+v", ended)
	}
	requireCode(t, p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_other"}, nil), proto.CodeNotFound)

	// Ended as it waits: nothing more comes.
	late := path.Join(dir, "late.jsonl")
	if err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_late", Agent: "claude", Path: late}, nil); err != nil {
		t.Fatal(err)
	}
	empty(t)
	unsubscribe(t, "cs_late")
	writeTestFile(t, late, chatUserLine("too late"))
	chatNoEvent(t, p)
}

func TestChatFileOwnership(t *testing.T) {
	env := testMethodEnv(t)
	env.Getuid = func() int { return os.Getuid() + 1 }
	p := newServePeer(t, env)
	p.hello(t)
	name := chatTestFile(t, chatUserLine("hi"))
	requireCode(t, p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_1", Agent: "claude", Path: name}, nil), proto.CodeNotFound)
	// Without an identity provider ownership cannot be established.
	env.Getuid = nil
	f, _, _, err := openChatFile(name, env)
	if f != nil {
		f.Close()
		t.Fatal("nil Getuid opened a transcript")
	}
	requireCode(t, err, proto.CodeNotFound)
}

func TestChatResetHistoryAppendResumeEquivalent(t *testing.T) {
	for _, limit := range []int{1, 3, 200} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			multi := `{"type":"assistant","message":{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}}` + "\n"
			hidden := `{"type":"mode","unused":true}` + "\n"
			initial := hidden + chatUserLine("first") + multi + chatUserLine(strings.Repeat("L", chatWindow+500)) + hidden + chatUserLine("last") + hidden
			name := chatTestFile(t, initial)
			env := testMethodEnv(t)
			p := newServePeer(t, env)
			p.hello(t)
			reset := chatSubscribeTest(t, p, name, limit)
			all := append([]proto.ChatRow{}, reset.Rows...)
			for before := reset.Start; before > 0; {
				var page proto.ChatHistoryResult
				if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: before, MaxRows: limit}, &page); err != nil {
					t.Fatal(err)
				}
				if page.Start >= before {
					t.Fatal("history made no progress")
				}
				all = append(page.Rows, all...)
				before = page.Start
			}
			end := reset.End
			collect := func(want int) {
				t.Helper()
				count := 0
				for count < want {
					e := chatEvent(t, p)
					if e.Reset || e.Ended || e.Start != end {
						t.Fatal(e)
					}
					all = append(all, e.Rows...)
					count += len(e.Rows)
					end = e.End
				}
				if count != want {
					t.Fatal("unexpected extra rows")
				}
			}
			chatAppend(t, name, multi+hidden+chatUserLine("appended"))
			collect(3)
			// Tear down channel B and start a fresh serve, rather than merely
			// replacing a subscription in the same state table.
			p.conn.Close()
			chatAppend(t, name, hidden+chatUserLine("disconnected")+multi)
			p = newServePeer(t, env)
			p.hello(t)
			if err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: "claude", Path: name, After: &end, File: reset.File, MaxRows: limit}, nil); err != nil {
				t.Fatal(err)
			}
			collect(3)
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			var sequential []proto.ChatRow
			forward := chatForward{f: f}
			for cursor := int64(0); cursor < info.Size(); {
				next, err := forward.next(p.ctx, cursor, info.Size())
				if err != nil || next <= cursor {
					t.Fatal("sequential cursor", err)
				}
				rows, err := chatRecord(f, claudeAgent{}, cursor, next)
				if err != nil {
					t.Fatal(err)
				}
				sequential = append(sequential, rows...)
				cursor = next
			}
			if !reflect.DeepEqual(all, sequential) {
				t.Fatalf("three-path stream differs from sequential read: %d vs %d", len(all), len(sequential))
			}
		})
	}
}
func TestChatEndedBeforeReusedIDReset(t *testing.T) {
	name := chatTestFile(t, chatUserLine("first"))
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	chatSubscribeTest(t, p, name, 1)
	for i := 0; i < 3; i++ {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, name, chatUserLine(fmt.Sprint(i)))
		deadline := time.Now().Add(3 * time.Second)
		for {
			err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: "claude", Path: name}, nil)
			if err == nil {
				break
			}
			requireCode(t, err, proto.CodeInvalidParams)
			if time.Now().After(deadline) {
				t.Fatal("ID was not released")
			}
			time.Sleep(10 * time.Millisecond)
		}
		ended := chatEvent(t, p)
		reset := chatEvent(t, p)
		if !ended.Ended || reset.Ended || !reset.Reset || len(reset.Rows) != 1 || reset.Rows[0].Text != fmt.Sprint(i) {
			t.Fatal("old ended must precede new reset", ended, reset)
		}
	}
	chatNoEvent(t, p)
}
func TestChatClosedIDWaitsForWorker(t *testing.T) {
	for _, action := range []string{"subscribe", "unsubscribe"} {
		t.Run(action, func(t *testing.T) {
			closed, done := make(chan struct{}), make(chan struct{})
			close(closed)
			s := &serveState{cli: &cli{env: testMethodEnv(t)}, chats: map[string]*chatSubscription{"cs_test": {closed: closed, done: done}}}
			_, err := s.chatHistory(context.Background(), proto.ChatHistoryParams{SubscriptionID: "cs_test"})
			requireCode(t, err, proto.CodeNotFound)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			name := chatTestFile(t, "")
			returned := make(chan error, 1)
			go func() {
				if action == "subscribe" {
					_, err := s.chatSubscribe(ctx, &proto.Request{}, proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: "claude", Path: name})
					returned <- err
				} else {
					_, err := s.chatUnsubscribe("cs_test")
					returned <- err
				}
			}()
			select {
			case err := <-returned:
				t.Fatalf("ID released before worker exited: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			close(done)
			select {
			case err := <-returned:
				if action == "subscribe" {
					if err != nil {
						t.Fatal(err)
					}
				} else {
					requireCode(t, err, proto.CodeNotFound)
				}
			case <-time.After(time.Second):
				t.Fatal("closed ID did not finish")
			}
			cancel()
			s.workers.Wait()
		})
	}
}

func chatMetaTestLine(kind, text, cwd, branch string) string {
	record := map[string]any{"type": kind, "cwd": cwd, "message": map[string]any{"content": text}}
	if branch != "" {
		record["gitBranch"] = branch
	}
	if kind == "attachment" {
		record["attachment"] = map[string]any{"type": "other"}
	}
	b, _ := json.Marshal(record)
	return string(b) + "\n"
}

func TestChatSubscriptionMeta(t *testing.T) {
	line := chatMetaTestLine
	sidechain := `{"type":"user","isSidechain":true,"cwd":"/other","gitBranch":"ignored","message":{"content":"hidden"}}` + "\n"
	name := chatTestFile(t, line("user", "old", "/old", "old")+line("user", "last", "/home/u/proj", "main")+line("attachment", "", "/home/u/proj", "latest")+sidechain)
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	first := chatSubscribeTest(t, p, name, 1)
	if !first.Reset || len(first.Rows) != 1 || first.Rows[0].Text != "last" || first.Meta == nil || *first.Meta != (proto.ChatMeta{CWD: "/home/u/proj", Branch: "latest"}) {
		t.Fatal("reset must use the latest scanned metadata", first)
	}
	previous := first.End
	check := func(rows int, want *proto.ChatMeta) proto.ChatRowsParams {
		t.Helper()
		event := chatEvent(t, p)
		if event.Reset || event.Ended || event.Start != previous || event.End <= event.Start || len(event.Rows) != rows || !reflect.DeepEqual(event.Meta, want) {
			t.Fatal("unexpected incremental metadata or cursor", event)
		}
		previous = event.End
		return event
	}
	chatAppend(t, name, line("user", "same metadata", "/home/u/proj", "latest"))
	check(1, nil)
	chatAppend(t, name, line("attachment", "", "/home/u/proj", "latest")+line("attachment", "", "relative", "bad")+sidechain)
	chatNoEvent(t, p)
	chatAppend(t, name, line("user", "changed branch", "/home/u/proj", "HEAD"))
	check(1, &proto.ChatMeta{CWD: "/home/u/proj", Branch: "HEAD"})
	chatAppend(t, name, line("attachment", "", "/home/u/outside", ""))
	check(0, &proto.ChatMeta{CWD: "/home/u/outside"})
	chatAppend(t, name, line("attachment", "", "/home/u/outside", ""))
	chatNoEvent(t, p)
	chatAppend(t, name, chatUserLine("no metadata"))
	check(1, nil)

	// History uses the same backward reader, but its wire result has no metadata.
	var history map[string]json.RawMessage
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: previous}, &history); err != nil {
		t.Fatal(err)
	}
	if history["meta"] != nil {
		t.Fatal("history leaked metadata")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	ended := chatEvent(t, p)
	if !ended.Ended || ended.Meta != nil || ended.Start != previous || ended.End != previous {
		t.Fatal("ended must not carry metadata", ended)
	}
}

func TestChatResetMetaScanRange(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		meta          *proto.ChatMeta
	}{
		{"empty", "", nil},
		{"no metadata in range", chatMetaTestLine("user", "outside range", "/old", "old") + chatUserLine("last"), nil},
		{"skip invalid metadata", chatMetaTestLine("user", "last", "/home/u/proj", "main") + chatMetaTestLine("attachment", "", "relative", "bad"), &proto.ChatMeta{CWD: "/home/u/proj", Branch: "main"}},
		{"metadata without rows", chatMetaTestLine("attachment", "", "/home/u/proj", "HEAD"), &proto.ChatMeta{CWD: "/home/u/proj", Branch: "HEAD"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := chatTestFile(t, tc.content)
			p := newServePeer(t, testMethodEnv(t))
			p.hello(t)
			event := chatSubscribeTest(t, p, name, 1)
			if !event.Reset || event.File == "" || !reflect.DeepEqual(event.Meta, tc.meta) {
				t.Fatal("reset metadata exceeded its scan range", event)
			}
		})
	}
}

func TestChatPendingRecordMeta(t *testing.T) {
	name := chatTestFile(t, "")
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	first := chatSubscribeTest(t, p, name, 1)
	previous := first.End
	large := strings.Repeat("x", chatBatchTargetBytes)
	chatAppend(t, name, chatMetaTestLine("user", large, "/home/u/proj", "main")+chatMetaTestLine("user", large, "/home/u/worktree", "feature")+chatMetaTestLine("user", large, "/home/u/worktree", "feature"))
	for _, want := range []*proto.ChatMeta{{CWD: "/home/u/proj", Branch: "main"}, {CWD: "/home/u/worktree", Branch: "feature"}, nil} {
		event := chatEvent(t, p)
		if event.Start != previous || event.End <= previous || len(event.Rows) != 1 || !reflect.DeepEqual(event.Meta, want) {
			t.Fatal("pending record metadata assigned to the wrong batch", event)
		}
		previous = event.End
	}
}

func TestChatSubscriptionModel(t *testing.T) {
	const old = `{"type":"api-request","querySource":"repl_main_thread","params":{"model":"old","output_config":{"effort":"low"},"speed":"fast"}}` + "\n"
	const request = `{"type":"api-request","querySource":"repl_main_thread","params":{"model":"claude-opus-5-5","output_config":{"effort":"xhigh"}}}` + "\n"
	const fastRequest = `{"type":"api-request","querySource":"repl_main_thread","params":{"speed":"fast"}}` + "\n"
	const identity = `{"type":"attachment","attachment":{"type":"model","identity":{"marketingName":"Opus 5.5"}}}` + "\n"
	const enter = `{"type":"attachment","attachment":{"type":"ultra_effort_enter"}}` + "\n"
	const exit = `{"type":"attachment","attachment":{"type":"ultra_effort_exit"}}` + "\n"
	name := chatTestFile(t, chatUserLine("last")+old+identity+enter+request)
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	first := chatSubscribeTest(t, p, name, 1)
	on, off := true, false
	want := &proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: proto.ChatEffortXHigh, Ultracode: &on, Speed: "standard"}
	if !first.Reset || first.Start != 0 || len(first.Rows) != 1 || first.Rows[0].Text != "last" || !reflect.DeepEqual(first.Model, want) {
		t.Fatal("reset must merge the newest value of each field", first)
	}
	previous := first.End
	check := func(rows int, model *proto.ChatModel) {
		t.Helper()
		event := chatEvent(t, p)
		if event.Reset || event.Ended || event.Start != previous || event.End <= event.Start || len(event.Rows) != rows || !reflect.DeepEqual(event.Model, model) {
			t.Fatal("unexpected incremental model or cursor", event)
		}
		previous = event.End
	}
	// A freshly decoded *bool holding the same value does not count as a change.
	chatAppend(t, name, request+identity+enter)
	chatNoEvent(t, p)
	chatAppend(t, name, chatUserLine("same settings"))
	check(1, nil)
	// A model-only record still produces an event and carries the full snapshot.
	chatAppend(t, name, exit)
	want = &proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: proto.ChatEffortXHigh, Ultracode: &off, Speed: "standard"}
	check(0, want)
	chatAppend(t, name, exit)
	chatNoEvent(t, p)
	// A speed-only record emits the full model snapshot, even with no rows.
	chatAppend(t, name, fastRequest)
	withFast := *want
	withFast.Speed = "fast"
	check(0, &withFast)
	// Partial command output preserves the known ID and name.
	chatAppend(t, name, chatUserLine("<local-command-stdout>Set effort level to high</local-command-stdout>"))
	want = &proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: proto.ChatEffortHigh, Ultracode: &off, Speed: "fast"}
	check(1, want)
	chatAppend(t, name, chatUserLine("<local-command-stdout>Set model to `Sonnet 5.5`</local-command-stdout>"))
	want = &proto.ChatModel{ID: "claude-opus-5-5", Name: "Sonnet 5.5", Effort: proto.ChatEffortHigh, Ultracode: &off, Speed: "fast"}
	check(1, want)
	// Records in one batch are applied in their original order.
	chatAppend(t, name, old+request+enter)
	want = &proto.ChatModel{ID: "claude-opus-5-5", Name: "Sonnet 5.5", Effort: proto.ChatEffortXHigh, Ultracode: &on, Speed: "standard"}
	check(0, want)
	var history map[string]json.RawMessage
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: previous}, &history); err != nil {
		t.Fatal(err)
	}
	if history["model"] != nil {
		t.Fatal("history leaked model")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	ended := chatEvent(t, p)
	if !ended.Ended || ended.Model != nil || ended.Start != previous || ended.End != previous {
		t.Fatal("ended carried model", ended)
	}
}

func TestChatResetModelScanRange(t *testing.T) {
	const model = `{"type":"api-request","querySource":"repl_main_thread","params":{"model":"valid","output_config":{"effort":"high"}}}` + "\n"
	for _, tc := range []struct {
		name, content string
		want          *proto.ChatModel
	}{
		{"empty", "", nil},
		{"outside scan range", model + chatUserLine("last"), nil},
		{"model without rows", model, &proto.ChatModel{ID: "valid", Effort: proto.ChatEffortHigh, Speed: "standard"}},
		{"skip invalid fields", model + `{"type":"attachment","attachment":{"type":"model","identity":{"modelId":false,"marketingName":"display"}}}` + "\n", &proto.ChatModel{ID: "valid", Name: "display", Effort: proto.ChatEffortHigh, Speed: "standard"}},
		{"skip sidechain", model + `{"type":"api-request","isSidechain":true,"querySource":"repl_main_thread","params":{"model":"ignored","output_config":{"effort":"low"},"speed":"fast"}}` + "\n", &proto.ChatModel{ID: "valid", Effort: proto.ChatEffortHigh, Speed: "standard"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := chatTestFile(t, tc.content)
			p := newServePeer(t, testMethodEnv(t))
			p.hello(t)
			first := chatSubscribeTest(t, p, name, 1)
			if !first.Reset || first.File == "" || !reflect.DeepEqual(first.Model, tc.want) {
				t.Fatal("reset model exceeded scan range", first)
			}
		})
	}
}

func TestChatPendingRecordModel(t *testing.T) {
	name := chatTestFile(t, "")
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	first := chatSubscribeTest(t, p, name, 1)
	previous := first.End
	large := strings.Repeat("x", chatBatchTargetBytes)
	command := func(display string) string {
		return chatUserLine("<local-command-stdout>Set model to `" + display + "` " + large + "</local-command-stdout>")
	}
	chatAppend(t, name, command("First")+command("Second")+command("Second"))
	for _, want := range []*proto.ChatModel{{Name: "First"}, {Name: "Second"}, nil} {
		event := chatEvent(t, p)
		if event.Start != previous || event.End <= event.Start || len(event.Rows) != 1 || !reflect.DeepEqual(event.Model, want) {
			t.Fatal("pending record model assigned to wrong batch", event)
		}
		previous = event.End
	}
}
