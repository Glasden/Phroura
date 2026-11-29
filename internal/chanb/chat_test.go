//go:build linux

package chanb

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"phroura/internal/helper"
	"phroura/internal/proto"
)

func TestChatWithServe(t *testing.T) {
	for _, callback := range []bool{true, false} {
		t.Run(fmt.Sprint(callback), func(t *testing.T) {
			home := t.TempDir()
			name := path.Join(home, "projects", "p", "chat.jsonl")
			if err := os.MkdirAll(path.Dir(name), 0700); err != nil {
				t.Fatal(err)
			}
			line := func(s string) string { return `{"type":"user","message":{"content":"` + s + `"}}` + "\n" }
			content := line("one") + line("two") + line("three")
			if err := os.WriteFile(name, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			var serves sync.WaitGroup
			dial := func(ctx context.Context) (io.ReadWriteCloser, error) {
				inR, inW := io.Pipe()
				outR, outW := io.Pipe()
				env := helper.Env{Stdin: inR, Getuid: os.Getuid, Getenv: func(key string) string {
					if key == "HOME" {
						return home
					}
					return ""
				}, LookPath: func(string) (string, error) { return "", exec.ErrNotFound }, ShmRoot: t.TempDir()}
				serves.Add(1)
				go func() {
					defer serves.Done()
					helper.Run(env, []string{"serve", "--stdio"}, outW, io.Discard)
					outW.Close()
				}()
				return pipeStream{outR, inW, func() { inW.Close(); outR.Close() }}, nil
			}
			ready := make(chan *ChatCalls, 1)
			events := make(chan proto.ChatRowsParams, 8)
			o := Options{Dial: dial, OnState: func(s State) {
				if s.Kind == Ready {
					ready <- s.Chat
				}
			}}
			if callback {
				o.OnChatRows = func(e proto.ChatRowsParams) { events <- e }
			}
			c := Start(testContext(t), nil, o)
			defer func() { c.Close(); serves.Wait() }()
			chat := receive(t, ready)
			ctx := testContext(t)
			if _, err := chat.Prompt(ctx, proto.ChatPromptParams{Session: "ph-missing-1", Agent: proto.AgentClaude}); err == nil {
				t.Fatal("prompt succeeded without tmux")
			} else if e, ok := proto.AsError(err); !ok || e.Code != proto.CodeUnsupported {
				t.Fatal(err)
			}
			if _, err := chat.Ready(ctx, proto.ChatReadyParams{Session: "ph-missing-1", Agent: proto.AgentClaude}); err == nil {
				t.Fatal("readiness succeeded without tmux")
			} else if e, ok := proto.AsError(err); !ok || e.Code != proto.CodeUnsupported {
				t.Fatal(err)
			}
			if err := chat.Subscribe(ctx, proto.ChatSubscribeParams{SubscriptionID: "cs_1", Agent: "claude", Path: name, MaxRows: 1}); err != nil {
				t.Fatal(err)
			}
			if callback {
				e := receive(t, events)
				if !e.Reset || len(e.Rows) != 1 || e.Rows[0].Text != "three" {
					t.Fatal(e)
				}
			}
			history, err := chat.History(ctx, proto.ChatHistoryParams{SubscriptionID: "cs_1", Before: int64(len(content)), MaxRows: 2})
			if err != nil || len(history.Rows) != 2 || history.Rows[0].Text != "two" {
				t.Fatal(history, err)
			}
			if err := chat.Unsubscribe(ctx, "cs_1"); err != nil {
				t.Fatal(err)
			}
			if _, err := chat.History(ctx, proto.ChatHistoryParams{SubscriptionID: "cs_1"}); err == nil {
				t.Fatal("unsubscribed history succeeded")
			}
		})
	}
}
func TestChatBadNotificationDoesNotLeak(t *testing.T) {
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		return struct{}{}, nil
	})
	ready := make(chan struct{}, 1)
	logs := make(chan string, 4)
	events := make(chan proto.ChatRowsParams, 1)
	c := Start(testContext(t), nil, Options{Dial: f.dial, OnState: func(s State) {
		if s.Kind == Ready {
			ready <- struct{}{}
		}
	}, OnChatRows: func(e proto.ChatRowsParams) { events <- e }, Logf: func(format string, args ...any) { logs <- fmt.Sprintf(format, args...) }})
	defer func() { c.Close(); f.stopped(t) }()
	server := receive(t, f.servers)
	receive(t, ready)
	sentinel := "CHAT_NOTIFICATION_SENTINEL_483718"
	if err := server.Notify(proto.NotifyChatRows, map[string]any{"subscriptionId": "cs_1", "rows": sentinel}); err != nil {
		t.Fatal(err)
	}
	log := receive(t, logs)
	if strings.Contains(log, sentinel) || log != "channel B: invalid chat.rows params" {
		t.Fatal(log)
	}
	if err := server.Notify(proto.NotifyChatRows, proto.ChatRowsParams{SubscriptionID: "cs_1", Rows: []proto.ChatRow{}}); err != nil {
		t.Fatal(err)
	}
	receive(t, events)
}
func TestChatNilCallback(t *testing.T) {
	c := &Client{}
	c.chatRows([]byte(`{"subscriptionId":"cs_1","start":0,"end":0,"rows":[]}`))
}

func TestChatReadyCall(t *testing.T) {
	params := proto.ChatReadyParams{Session: "external session;", Agent: proto.AgentClaude}
	for _, result := range []proto.ChatReadyResult{
		{Ready: true},
		{Reason: proto.ChatReadyInMode},
		{Reason: proto.ChatReadyNoAgent},
		{Reason: proto.ChatReadyBackground},
		{Reason: "future"},
	} {
		t.Run(fmt.Sprintf("%v-%s", result.Ready, result.Reason), func(t *testing.T) {
			called := make(chan proto.ChatReadyParams, 1)
			f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
				if req.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				if req.Method != proto.MethodChatReady {
					return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected method")
				}
				var got proto.ChatReadyParams
				if err := req.Decode(&got); err != nil {
					return nil, err
				}
				called <- got
				return result, nil
			})
			ready := make(chan *ChatCalls, 1)
			c := Start(testContext(t), nil, Options{Dial: f.dial, OnState: func(s State) {
				if s.Kind == Ready {
					ready <- s.Chat
				}
			}})
			defer func() { c.Close(); f.stopped(t) }()
			chat := receive(t, ready)
			got, err := chat.Ready(testContext(t), params)
			if err != nil || got != result {
				t.Fatalf("got %+v error=%v, want %+v", got, err, result)
			}
			if got := receive(t, called); got != params {
				t.Fatalf("got params %+v, want %+v", got, params)
			}
		})
	}
}

func TestChatCompletionCalls(t *testing.T) {
	commands := proto.ChatCommandsParams{Session: "external session;", Agent: proto.AgentCodex}
	files := proto.ChatFilesParams{Session: commands.Session, Agent: commands.Agent, Query: "src", Limit: 10}
	commandList := proto.ChatCommandsResult{Complete: true, Commands: []proto.ChatCommand{
		{Name: "compact", Kind: proto.ChatCommandRun, Source: proto.ChatSourceBuiltin, Running: proto.ChatCommandNo},
	}}
	fileList := proto.ChatFilesResult{Root: "/home/u/proj", Complete: true, Files: []proto.ChatFile{
		{Path: "src/app.go", Match: []int{0, 1, 2}},
	}}
	const private = "private-completion-sentinel"
	remoteErr := proto.Errorf(proto.CodeInvalidParams, "%s", private).With("reason", private)
	commandsSeen := make(chan proto.ChatCommandsParams, 2)
	filesSeen := make(chan proto.ChatFilesParams, 2)
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodChatCommands:
			var p proto.ChatCommandsParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			commandsSeen <- p
			if p.Session == private {
				return nil, remoteErr
			}
			return commandList, nil
		case proto.MethodChatFiles:
			var p proto.ChatFilesParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			filesSeen <- p
			if p.Query == private {
				return nil, remoteErr
			}
			return fileList, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected method")
	})
	ready := make(chan *ChatCalls, 1)
	c := Start(testContext(t), nil, Options{Dial: f.dial, OnState: func(s State) {
		if s.Kind == Ready {
			ready <- s.Chat
		}
	}})
	defer func() { c.Close(); f.stopped(t) }()
	chat := receive(t, ready)
	ctx := testContext(t)
	if got, err := chat.Commands(ctx, commands); err != nil || !reflect.DeepEqual(got, commandList) {
		t.Fatalf("commands %+v, error %v", got, err)
	}
	if got := receive(t, commandsSeen); got != commands {
		t.Fatalf("command params %+v, want %+v", got, commands)
	}
	if got, err := chat.Files(ctx, files); err != nil || !reflect.DeepEqual(got, fileList) {
		t.Fatalf("files %+v, error %v", got, err)
	}
	if got := receive(t, filesSeen); got != files {
		t.Fatalf("file params %+v, want %+v", got, files)
	}
	commands.Session, files.Query = private, private
	_, commandsErr := chat.Commands(ctx, commands)
	_, filesErr := chat.Files(ctx, files)
	for _, err := range []error{commandsErr, filesErr} {
		if e, ok := proto.AsError(err); !ok || e.Code != proto.CodeInvalidParams || strings.Contains(e.Error(), private) {
			t.Fatalf("completion error %v", err)
		}
	}
}

func TestChatQueueCalls(t *testing.T) {
	params := proto.ChatQueueParams{Session: "external session;", Agent: proto.AgentCodex, TranscriptPath: "/home/u/.codex/sessions/a.jsonl"}
	sent := proto.ChatActionResult{Sent: true}
	withdrawn := proto.ChatWithdrawResult{Withdrawn: []string{"first", "second"}, Left: true, Reason: proto.ChatReadyWaiting}
	type request struct {
		method string
		params proto.ChatQueueParams
	}
	called := make(chan request, 2)
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		var p proto.ChatQueueParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		called <- request{req.Method, p}
		switch req.Method {
		case proto.MethodChatSendNow:
			return sent, nil
		case proto.MethodChatWithdraw:
			return withdrawn, nil
		default:
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected method")
		}
	})
	ready := make(chan *ChatCalls, 1)
	c := Start(testContext(t), nil, Options{Dial: f.dial, OnState: func(s State) {
		if s.Kind == Ready {
			ready <- s.Chat
		}
	}})
	defer func() { c.Close(); f.stopped(t) }()
	chat := receive(t, ready)
	gotSent, err := chat.SendNow(testContext(t), params)
	if err != nil || gotSent != sent {
		t.Fatalf("sendNow result %+v, error %v, want %+v", gotSent, err, sent)
	}
	gotWithdrawn, err := chat.Withdraw(testContext(t), params)
	if err != nil || !slices.Equal(gotWithdrawn.Withdrawn, withdrawn.Withdrawn) || gotWithdrawn.Left != withdrawn.Left || gotWithdrawn.Reason != withdrawn.Reason {
		t.Fatalf("withdraw result %+v, error %v, want %+v", gotWithdrawn, err, withdrawn)
	}
	for _, method := range []string{proto.MethodChatSendNow, proto.MethodChatWithdraw} {
		if got := receive(t, called); got != (request{method, params}) {
			t.Fatalf("got request %+v, want %s %+v", got, method, params)
		}
	}
}

// TestChatCallsStayWithTheirServe: the Client goes on to another serve, and a call for
// the first must not follow it there, where no one would end what it started.
func TestChatCallsStayWithTheirServe(t *testing.T) {
	var mu sync.Mutex
	var reached []string
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		if req.Method == proto.MethodChatPrompt {
			mu.Lock()
			reached = append(reached, "prompt")
			mu.Unlock()
			return proto.ChatPromptResult{Last: -1, Cols: 80, Rows: 24}, nil
		}
		if req.Method == proto.MethodChatReady {
			mu.Lock()
			reached = append(reached, "ready")
			mu.Unlock()
			return proto.ChatReadyResult{Ready: true}, nil
		}
		if req.Method == proto.MethodChatSubscribe {
			var p proto.ChatSubscribeParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			mu.Lock()
			defer mu.Unlock()
			reached = append(reached, p.SubscriptionID)
		}
		return struct{}{}, nil
	})
	ready := make(chan *ChatCalls, 2)
	c := Start(testContext(t), nil, Options{Dial: f.dial, Backoff: func(int) time.Duration { return 0 }, OnState: func(s State) {
		if s.Kind == Ready {
			ready <- s.Chat
		}
	}})
	defer func() { c.Close(); f.stopped(t) }()
	server := receive(t, f.servers)
	first := receive(t, ready)
	ctx := testContext(t)
	subscribe := func(chat *ChatCalls, id string) error {
		return chat.Subscribe(ctx, proto.ChatSubscribeParams{SubscriptionID: id, Agent: "claude", Path: "/home/u/.claude/projects/p/a.jsonl"})
	}
	if err := subscribe(first, "cs_1"); err != nil {
		t.Fatal(err)
	}
	server.Close()
	second := receive(t, ready)
	receive(t, f.servers)
	if err := subscribe(first, "cs_2"); err == nil {
		t.Fatal("a serve that has gone took a call")
	}
	if err := first.Unsubscribe(ctx, "cs_1"); err == nil {
		t.Fatal("a serve that has gone took a call")
	}
	if _, err := first.History(ctx, proto.ChatHistoryParams{SubscriptionID: "cs_1"}); err == nil {
		t.Fatal("a serve that has gone took a call")
	}
	if _, err := first.Prompt(ctx, proto.ChatPromptParams{Session: "ph-test-1", Agent: proto.AgentClaude}); err == nil {
		t.Fatal("a serve that has gone took a prompt call")
	}
	if got, err := second.Prompt(ctx, proto.ChatPromptParams{Session: "ph-test-1", Agent: proto.AgentClaude}); err != nil || got.Last != -1 || got.Cols != 80 || got.Rows != 24 {
		t.Fatal(got, err)
	}
	if _, err := first.Ready(ctx, proto.ChatReadyParams{Session: "ph-test-1", Agent: proto.AgentClaude}); err == nil {
		t.Fatal("a serve that has gone took a readiness call")
	}
	if got, err := second.Ready(ctx, proto.ChatReadyParams{Session: "ph-test-1", Agent: proto.AgentClaude}); err != nil || !got.Ready {
		t.Fatal(got, err)
	}
	if err := subscribe(second, "cs_3"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(reached, []string{"cs_1", "prompt", "ready", "cs_3"}) {
		t.Fatalf("reached %q", reached)
	}
}

func TestChatPromptActionCalls(t *testing.T) {
	token := strings.Repeat("b", proto.ChatTokenHexChars)
	keys := proto.ChatKeysParams{Session: "one", Agent: proto.AgentClaude, Token: token, Keys: []string{"Up", "Enter"}}
	fill := proto.ChatFillParams{Session: "one", Agent: proto.AgentClaude, Token: token, Text: "a different\nanswer"}
	keysSeen, fillSeen := make(chan proto.ChatKeysParams, 1), make(chan proto.ChatFillParams, 1)
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodChatKeys:
			var p proto.ChatKeysParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			keysSeen <- p
			return proto.ChatActionResult{Sent: true}, nil
		case proto.MethodChatFill:
			var p proto.ChatFillParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			fillSeen <- p
			return proto.ChatSendResult{Reason: proto.ChatReasonUnconfirmed, Pasted: true}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected method")
	})
	ready := make(chan *ChatCalls, 1)
	c := Start(testContext(t), nil, Options{Dial: f.dial, OnState: func(s State) {
		if s.Kind == Ready {
			ready <- s.Chat
		}
	}})
	defer func() { c.Close(); f.stopped(t) }()
	chat := receive(t, ready)
	ctx := testContext(t)
	if res, err := chat.Keys(ctx, keys); err != nil || res != (proto.ChatActionResult{Sent: true}) {
		t.Fatalf("keys response %+v, err %v", res, err)
	}
	if got := receive(t, keysSeen); got.Session != keys.Session || got.Agent != keys.Agent || got.Token != keys.Token || !slices.Equal(got.Keys, keys.Keys) {
		t.Fatalf("keys params %+v", got)
	}
	if res, err := chat.Fill(ctx, fill); err != nil || res != (proto.ChatSendResult{Reason: proto.ChatReasonUnconfirmed, Pasted: true}) {
		t.Fatalf("fill response %+v, err %v", res, err)
	}
	if got := receive(t, fillSeen); got != fill {
		t.Fatalf("fill params %+v", got)
	}
}
