package chanb

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestShellMalformedRepliesReturnZeroResults(t *testing.T) {
	f := newFake(func(_ context.Context, r *proto.Request) (any, error) {
		switch r.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodShellRun:
			return map[string]any{"reason": "noAgent", "job": 1}, nil
		case proto.MethodShellComplete:
			return map[string]any{"reason": "noAgent", "cwd": "relative", "history": 1}, nil
		case proto.MethodShellForward:
			return map[string]any{"text": "partial", "file": 1}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected method")
	})
	r := newRecorder()
	opts := r.options()
	opts.Dial = f.dial
	c := Start(testContext(t), nil, opts)
	t.Cleanup(func() { c.Close(); f.stopped(t) })
	events := r.state(t, Ready)
	s := events[len(events)-1].state.Chat
	ctx := testContext(t)
	run, runErr := s.ShellRun(ctx, proto.ShellRunParams{Session: "one", Agent: proto.AgentClaude, Command: "echo test"})
	if run != (proto.ShellRunResult{}) || !isCode(runErr, proto.CodeInternalError) {
		t.Errorf("run %+v %v", run, runErr)
	}
	complete, completeErr := s.ShellComplete(ctx, proto.ShellCompleteParams{Session: "one", Agent: proto.AgentClaude})
	if !reflect.DeepEqual(complete, proto.ShellCompleteResult{}) || !isCode(completeErr, proto.CodeInternalError) {
		t.Errorf("complete %+v %v", complete, completeErr)
	}
	forward, forwardErr := s.ShellForward(ctx, "sj_1")
	if forward != (proto.ShellForwardResult{}) || !isCode(forwardErr, proto.CodeInternalError) {
		t.Errorf("forward %+v %v", forward, forwardErr)
	}
}

func TestShellCompleteRejectsInvalidPATHNames(t *testing.T) {
	f := newFake(func(_ context.Context, r *proto.Request) (any, error) {
		if r.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		var p proto.ShellCompleteParams
		if err := r.Decode(&p); err != nil {
			return nil, err
		}
		name := map[string]string{"a": "a b", "b": "b\x7f", "c": "", "d": "d/bin", "s": "sample(v2)"}[p.Text]
		return proto.ShellCompleteResult{CWD: "/project", Env: proto.ShellEnvServe, Commands: []string{name}}, nil
	})
	r := newRecorder()
	opts := r.options()
	opts.Dial = f.dial
	c := Start(testContext(t), nil, opts)
	t.Cleanup(func() { c.Close(); f.stopped(t) })
	events := r.state(t, Ready)
	s := events[len(events)-1].state.Chat
	ctx := testContext(t)
	p := proto.ShellCompleteParams{Session: "one", Agent: proto.AgentClaude}
	for _, text := range []string{"a", "b", "c", "d"} {
		p.Text = text
		if _, err := s.ShellComplete(ctx, p); !isCode(err, proto.CodeInternalError) {
			t.Errorf("invalid PATH candidate %q returned %v", text, err)
		}
	}
	p.Text = "s"
	if got, err := s.ShellComplete(ctx, p); err != nil || len(got.Commands) != 1 || got.Commands[0] != "sample(v2)" {
		t.Fatalf("valid PATH candidate returned %+v, %v", got, err)
	}
}

func TestShellRunDeadlineClosesServe(t *testing.T) {
	f := newFake(func(ctx context.Context, r *proto.Request) (any, error) {
		if r.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	r := newRecorder()
	opts := r.options()
	opts.Dial = f.dial
	c := Start(testContext(t), nil, opts)
	t.Cleanup(func() { c.Close(); f.stopped(t) })
	events := r.state(t, Ready)
	s := events[len(events)-1].state.Chat
	ctx, cancel := context.WithTimeout(testContext(t), 20*time.Millisecond)
	defer cancel()
	_, err := s.ShellRun(ctx, proto.ShellRunParams{Session: "one", Agent: proto.AgentClaude, Command: "echo hello"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("run error %v", err)
	}
	r.state(t, Restarting)
}

func TestShellErrorsAndInvalidNotificationsDoNotLeak(t *testing.T) {
	const private = "private-shell-data"
	for _, method := range []string{proto.MethodShellRun, proto.MethodShellCancel, proto.MethodShellComplete, proto.MethodShellForward} {
		t.Run(method, func(t *testing.T) {
			f := newFake(func(_ context.Context, r *proto.Request) (any, error) {
				if r.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				if r.Method != method {
					t.Errorf("received method %q, want %q", r.Method, method)
				}
				return nil, proto.Errorf(proto.CodeBusy, "%s", private).With("reason", private).With("private", private)
			})
			r := newRecorder()
			opts := r.options()
			opts.Dial = f.dial
			c := Start(testContext(t), nil, opts)
			t.Cleanup(func() { c.Close(); f.stopped(t) })
			events := r.state(t, Ready)
			s := events[len(events)-1].state.Chat
			ctx := testContext(t)
			var err error
			switch method {
			case proto.MethodShellRun:
				_, err = s.ShellRun(ctx, proto.ShellRunParams{Session: "one", Agent: proto.AgentClaude, Command: private})
			case proto.MethodShellCancel:
				err = s.ShellCancel(ctx, "sj_1")
			case proto.MethodShellComplete:
				_, err = s.ShellComplete(ctx, proto.ShellCompleteParams{Session: "one", Agent: proto.AgentClaude, Text: private})
			case proto.MethodShellForward:
				_, err = s.ShellForward(ctx, "sj_1")
			}
			if e, ok := proto.AsError(err); !ok || e.Code != proto.CodeBusy || strings.Contains(e.Message, private) ||
				len(e.Data) != 1 || e.Data["reason"] != "busy" {
				t.Fatalf("unexpected error %+v", err)
			}
		})
	}
	var notifications int
	c := &Client{opts: Options{
		OnShellJob: func(proto.ShellJob) { notifications++ },
		Logf:       func(format string, args ...any) { t.Errorf("unexpected notification log %q %v", format, args) },
	}}
	for _, raw := range []json.RawMessage{
		[]byte(`{"job":"sj_1","state":"done","output":"` + private + `"`),
		[]byte(`{"job":"invalid","state":"running","output":"` + private + `"}`),
		[]byte(`{"job":"sj_1","state":"invalid","output":"` + private + `"}`),
	} {
		c.shellJob(raw)
	}
	if notifications != 0 {
		t.Fatalf("accepted %d invalid notifications", notifications)
	}
}
