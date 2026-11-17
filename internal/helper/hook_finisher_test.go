package helper

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

type testHookFinisher struct {
	claudeAgent
	finish func(context.Context, Env, *proto.SessionStatusParams) bool
}

func (a testHookFinisher) FinishHook(ctx context.Context, env Env, p *proto.SessionStatusParams) bool {
	return a.finish(ctx, env, p)
}

func TestHookFinisher(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run(map[bool]string{false: "discard", true: "amend"}[keep], func(t *testing.T) {
			f := newHookTerminal(t, fakeOpts{})
			env := hookEnv(f)
			env.ProcRoot, env.Getppid = "/fixture/proc", func() int { return 42 }
			env.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"s"}`)
			ctx, cancel := context.WithTimeout(context.Background(), hookBudget)
			defer cancel()
			called := false
			parser := testHookFinisher{finish: func(got context.Context, e Env, p *proto.SessionStatusParams) bool {
				called = true
				if got != ctx || e.ProcRoot != env.ProcRoot || e.getppid() != 42 || p.Agent.Kind != proto.AgentClaude {
					t.Fatal("finisher did not receive the parsed status, environment and shared context")
				}
				p.State = proto.StateRunning
				// An invalid status must be discarded before validation or delivery.
				if !keep {
					p.State = "invalid"
				}
				return keep
			}}
			c := &cli{env: env}
			c.reportHook(ctx, parser, nil)
			if !called {
				t.Fatal("finisher was not called")
			}
			if !keep {
				if f.cliConns(t) != 0 {
					t.Fatal("discarded hook opened a terminal connection")
				}
				return
			}
			var p proto.SessionStatusParams
			if hookCallCount(f) != 1 || json.Unmarshal(f.lastCall(t).params, &p) != nil || p.State != proto.StateRunning {
				t.Fatal("finisher's amended status was not sent")
			}
		})
	}
}

func TestHookFinisherDeadline(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	env := hookEnv(f)
	env.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"s"}`)
	old := agentAdapters
	defer func() { agentAdapters = old }()
	release := make(chan struct{})
	finished := make(chan struct{})
	defer func() {
		close(release)
		// Join the reader before restoring the adapter registry.
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Error("finisher did not finish after releasing its I/O")
		}
	}()
	agentAdapters = []agentAdapter{testHookFinisher{finish: func(ctx context.Context, _ Env, _ *proto.SessionStatusParams) bool {
		defer close(finished)
		<-ctx.Done()
		// Model a filesystem call that does not return on cancellation: the
		// outer hook budget must still keep the CLI silent and under a second.
		<-release
		return false
	}}}
	elapsed := runHook(t, env, proto.AgentClaude)
	if elapsed < hookBudget || f.cliConns(t) != 0 {
		t.Fatalf("finisher deadline: elapsed=%v, connections=%d", elapsed, f.cliConns(t))
	}
}
