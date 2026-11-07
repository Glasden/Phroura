//go:build linux

package chanb

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"testing"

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
			ready := make(chan struct{}, 1)
			events := make(chan proto.ChatRowsParams, 8)
			o := Options{Dial: dial, OnState: func(s State) {
				if s.Kind == Ready {
					ready <- struct{}{}
				}
			}}
			if callback {
				o.OnChatRows = func(e proto.ChatRowsParams) { events <- e }
			}
			c := Start(testContext(t), nil, o)
			defer func() { c.Close(); serves.Wait() }()
			receive(t, ready)
			ctx := testContext(t)
			if err := c.ChatSubscribe(ctx, proto.ChatSubscribeParams{SubscriptionID: "cs_1", Agent: "claude", Path: name, MaxRows: 1}); err != nil {
				t.Fatal(err)
			}
			if callback {
				e := receive(t, events)
				if !e.Reset || len(e.Rows) != 1 || e.Rows[0].Text != "three" {
					t.Fatal(e)
				}
			}
			history, err := c.ChatHistory(ctx, proto.ChatHistoryParams{SubscriptionID: "cs_1", Before: int64(len(content)), MaxRows: 2})
			if err != nil || len(history.Rows) != 2 || history.Rows[0].Text != "two" {
				t.Fatal(history, err)
			}
			if err := c.ChatUnsubscribe(ctx, "cs_1"); err != nil {
				t.Fatal(err)
			}
			if _, err := c.ChatHistory(ctx, proto.ChatHistoryParams{SubscriptionID: "cs_1"}); err == nil {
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
func TestChatNilCallbackAndUnavailable(t *testing.T) {
	c := &Client{}
	c.chatRows([]byte(`{"subscriptionId":"cs_1","start":0,"end":0,"rows":[]}`))
	c.ctx = context.Background()
	if err := c.ChatSubscribe(context.Background(), proto.ChatSubscribeParams{}); err == nil {
		t.Fatal("unready subscribe succeeded")
	}
	if err := c.ChatUnsubscribe(context.Background(), "cs_1"); err == nil {
		t.Fatal("unready unsubscribe succeeded")
	}
	if _, err := c.ChatHistory(context.Background(), proto.ChatHistoryParams{}); err == nil {
		t.Fatal("unready history succeeded")
	}
}
