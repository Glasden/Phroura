package app

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// Wait until every earlier call has posted its reply, including any duplicates.
func (h *chatHarness) drainChatCompletion(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	h.c.chatQueue.add(h.a.worker, func() { close(done) })
	until(t, h.p.drain, func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	h.p.drain()
}

func TestChatCommands(t *testing.T) {
	const private = "private-command-sentinel"
	command := proto.ChatCommand{Name: private, Kind: proto.ChatCommandRun, Source: proto.ChatSourceBuiltin, Running: proto.ChatCommandNow}
	valid := proto.ChatCommandsResult{Commands: []proto.ChatCommand{command}, Complete: true}
	for _, tc := range []struct {
		name   string
		result proto.ChatCommandsResult
		err    error
		reason string
	}{
		{name: "success", result: valid},
		{name: "rpc error", err: proto.Errorf(proto.CodeInternalError, "%s", private), reason: "internal_error"},
		{name: "invalid response", result: proto.ChatCommandsResult{Commands: []proto.ChatCommand{{Name: private}}, Complete: true}, reason: "invalid_params"},
		{name: "no agent", result: proto.ChatCommandsResult{Reason: proto.ChatReadyNoAgent}, reason: proto.ChatReadyNoAgent},
		{name: "pending refresh", result: proto.ChatCommandsResult{Commands: []proto.ChatCommand{command}, Missing: proto.ChatCommandsMissingPending, Refreshing: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := make(chan proto.ChatCommandsParams, 4)
			reply := make(chan struct{})
			release := sync.OnceFunc(func() { close(reply) })
			defer release()
			h := chatAppWithServe(t, &chatServe{sessions: chatSessions(proto.AgentClaude), commands: func(p proto.ChatCommandsParams) (proto.ChatCommandsResult, error) {
				calls <- p
				<-reply
				return tc.result, tc.err
			}})
			pane := h.shown(t)
			now := h.a.now()
			h.a.now = func() time.Time { return now }
			var logs []string
			var logMu sync.Mutex
			h.a.o.Logf = func(format string, args ...any) {
				logMu.Lock()
				defer logMu.Unlock()
				logs = append(logs, fmt.Sprintf(format, args...))
			}
			prior := view.ChatCommandList{Read: true, Result: valid, At: now.Add(-time.Minute)}
			pane.Commands = prior
			action := view.Action{Kind: view.DoChatCommands, Session: "one"}
			h.a.do(action)
			prior.Loading = true
			if !reflect.DeepEqual(pane.Commands, prior) {
				t.Fatalf("list while loading %+v", pane.Commands)
			}
			h.a.do(action)
			release()
			h.drainChatCompletion(t)
			if len(calls) != 1 {
				t.Fatalf("got %d command calls", len(calls))
			}
			if got := <-calls; got != (proto.ChatCommandsParams{Session: "one", Agent: proto.AgentClaude}) {
				t.Fatalf("params %+v", got)
			}
			want := view.ChatCommandList{Read: true, At: now, Failed: tc.reason != ""}
			if !want.Failed {
				want.Result = tc.result
			}
			if !reflect.DeepEqual(pane.Commands, want) {
				t.Fatalf("commands %+v, want %+v", pane.Commands, want)
			}
			logMu.Lock()
			defer logMu.Unlock()
			messages := 0
			for _, line := range logs {
				if strings.Contains(line, private) {
					t.Fatalf("logged private command data: %s", line)
				}
				if strings.HasPrefix(line, "chat.commands failed") {
					messages++
					if line != "chat.commands failed ("+tc.reason+")" {
						t.Errorf("log line %q", line)
					}
				}
			}
			if want.Failed != (messages == 1) || messages > 1 {
				t.Fatalf("got %d failure messages", messages)
			}
		})
	}
}

func TestChatCompletionDropsLateReplies(t *testing.T) {
	for _, change := range []string{"record", "process"} {
		t.Run(change, func(t *testing.T) {
			called := make(chan struct{}, 1)
			reply := make(chan struct{})
			release := sync.OnceFunc(func() { close(reply) })
			defer release()
			h := chatAppWithServe(t, &chatServe{sessions: chatSessions(proto.AgentClaude), commands: func(proto.ChatCommandsParams) (proto.ChatCommandsResult, error) {
				called <- struct{}{}
				<-reply
				return proto.ChatCommandsResult{Complete: true}, nil
			}, files: func(proto.ChatFilesParams) (proto.ChatFilesResult, error) {
				return proto.ChatFilesResult{Root: "/project", Complete: true}, nil
			}})
			pane := h.shown(t)
			h.a.do(view.Action{Kind: view.DoChatCommands, Session: "one"})
			until(t, h.p.drain, func() bool { return len(called) == 1 })
			h.a.do(view.Action{Kind: view.DoChatFiles, Session: "one", Name: "draft"})
			switch change {
			case "record":
				h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
				if h.a.chats["one"].path != chatOther {
					t.Fatal("fixture did not switch records")
				}
			case "process":
				h.a.paneMoved("one", &proto.PaneAgent{Kind: proto.AgentClaude, PID: 5555}, h.a.now())
			}
			if !reflect.DeepEqual(pane.Commands, view.ChatCommandList{}) || !reflect.DeepEqual(pane.Files, view.ChatFileList{}) {
				t.Fatalf("lists survived lifecycle change: %+v %+v", pane.Commands, pane.Files)
			}
			release()
			h.drainChatCompletion(t)
			if !reflect.DeepEqual(pane.Commands, view.ChatCommandList{}) || !reflect.DeepEqual(pane.Files, view.ChatFileList{}) {
				t.Fatalf("late replies landed: %+v %+v", pane.Commands, pane.Files)
			}
		})
	}
}

func TestChatFilesLatestQuery(t *testing.T) {
	calls := make(chan proto.ChatFilesParams, 5)
	oldReply, newReply := make(chan struct{}), make(chan struct{})
	releaseOld := sync.OnceFunc(func() { close(oldReply) })
	releaseNew := sync.OnceFunc(func() { close(newReply) })
	defer releaseOld()
	defer releaseNew()
	h := chatAppWithServe(t, &chatServe{sessions: chatSessions(proto.AgentClaude), files: func(p proto.ChatFilesParams) (proto.ChatFilesResult, error) {
		calls <- p
		switch p.Query {
		case "old":
			<-oldReply
		case "new":
			<-newReply
		default:
			return proto.ChatFilesResult{Reason: proto.ChatReadyNoAgent}, nil
		}
		return proto.ChatFilesResult{Root: "/project", Files: []proto.ChatFile{{Path: p.Query + ".go", Match: []int{0, 1, 2}}}, Complete: true}, nil
	}})
	pane := h.shown(t)
	ask := func(q string) { h.a.do(view.Action{Kind: view.DoChatFiles, Session: "one", Name: q}) }
	for _, invalid := range []string{"line\nbreak", "\xff", strings.Repeat("x", proto.MaxChatFilesQueryBytes+1)} {
		ask(invalid)
	}
	h.drainChatCompletion(t)
	if len(calls) != 0 || !reflect.DeepEqual(pane.Files, view.ChatFileList{}) {
		t.Fatalf("invalid query reached serve or pane: %d requests, %+v", len(calls), pane.Files)
	}
	ask("old")
	until(t, h.p.drain, func() bool { return len(calls) == 1 })
	ask("new")
	ask("new")
	releaseOld()
	until(t, h.p.drain, func() bool { return len(calls) == 2 })
	h.p.drain()
	if !reflect.DeepEqual(pane.Files, view.ChatFileList{Want: "new", Loading: true}) {
		t.Fatalf("old reply replaced pending query: %+v", pane.Files)
	}
	releaseNew()
	h.drainChatCompletion(t)
	want := view.ChatFileList{Read: true, Query: "new", Root: "/project", Complete: true, Files: []proto.ChatFile{{Path: "new.go", Match: []int{0, 1, 2}}}}
	if !reflect.DeepEqual(pane.Files, want) {
		t.Fatalf("files %+v, want %+v", pane.Files, want)
	}
	if len(calls) != 2 {
		t.Fatalf("got %d file calls", len(calls))
	}
	for _, query := range []string{"old", "new"} {
		if got := <-calls; got != (proto.ChatFilesParams{Session: "one", Agent: proto.AgentClaude, Query: query}) {
			t.Fatalf("params %+v for query %q", got, query)
		}
	}
	ask("missing")
	h.drainChatCompletion(t)
	if !reflect.DeepEqual(pane.Files, view.ChatFileList{Read: true, Failed: true, Query: "missing"}) {
		t.Fatalf("failure retained candidates: %+v", pane.Files)
	}
}
