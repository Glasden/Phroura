package app

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func shellAction(p *view.ChatPane, key int, command string) view.Action {
	p.Shell.Jobs = append(p.Shell.Jobs, view.ShellJob{Key: key, Command: command, State: view.ShellStarting})
	return view.Action{Kind: view.DoShellRun, Session: "one", Item: key, Name: command}
}

func (f *chatServe) shellConnection() *proto.Conn {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.server
}

func notifyShellJob(t *testing.T, f *chatServe, event proto.ShellJob) {
	t.Helper()
	if err := f.shellConnection().Notify(proto.NotifyShellJob, event); err != nil {
		t.Fatal(err)
	}
}

func TestChatShellRun(t *testing.T) {
	const command = "printf 'hello'"
	for _, tc := range []struct {
		name   string
		result any
		code   int
		state  view.ShellState
		why    view.ShellRefusal
	}{
		{name: "accepted", result: proto.ShellRunResult{Job: "sj_1", CWD: "/project"}, state: view.ShellRunning},
		{name: "no agent", result: proto.ShellRunResult{Reason: proto.ChatReadyNoAgent}, state: view.ShellRefused, why: view.ShellRefusedNoAgent},
		{name: "busy", code: proto.CodeBusy, state: view.ShellRefused, why: view.ShellRefusedBusy},
		{name: "no directory", code: proto.CodeNotFound, state: view.ShellRefused, why: view.ShellRefusedNoDir},
		{name: "not ready", code: proto.CodeNotReady, state: view.ShellRefused, why: view.ShellRefusedOffline},
		{name: "internal error", code: proto.CodeInternalError, state: view.ShellRefused, why: view.ShellRefusedFailed},
		{name: "invalid result", result: proto.ShellRunResult{Job: "wrong", CWD: "/project"}, state: view.ShellRefused, why: view.ShellRefusedFailed},
		{name: "invalid wire type", result: map[string]any{"job": 1}, state: view.ShellRefused, why: view.ShellRefusedFailed},
		{name: "partly decoded reason", result: map[string]any{"job": 1, "reason": proto.ChatReadyNoAgent}, state: view.ShellRefused, why: view.ShellRefusedFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := make(chan proto.ShellRunParams, 1)
			h := chatAppWithServe(t, &chatServe{sessions: chatSessions(proto.AgentClaude), shell: func(_ context.Context, r *proto.Request) (any, error) {
				var p proto.ShellRunParams
				if err := r.Decode(&p); err != nil {
					return nil, err
				}
				calls <- p
				if tc.code != 0 {
					return nil, proto.Errorf(tc.code, "private data")
				}
				return tc.result, nil
			}})
			pane := h.shown(t)
			h.a.do(shellAction(pane, 1, command))
			until(t, h.p.drain, func() bool { return pane.ShellJob(1).State != view.ShellStarting })
			j := pane.ShellJob(1)
			if j.State != tc.state || j.Refused != tc.why || j.Command != command {
				t.Fatalf("job %+v, want state %v and refusal %v", j, tc.state, tc.why)
			}
			select {
			case got := <-calls:
				if got != (proto.ShellRunParams{Session: "one", Agent: proto.AgentClaude, Command: command}) {
					t.Fatalf("run params %+v", got)
				}
			default:
				t.Fatal("run did not reach serve")
			}
			if tc.state == view.ShellRunning && (j.ID != "sj_1" || j.Dir != "/project" || j.Started.IsZero() || pane.Shell.Dir != j.Dir) {
				t.Fatalf("run did not bind the job and directory: %+v, %q", j, pane.Shell.Dir)
			}
		})
	}
	t.Run("offline", func(t *testing.T) {
		a, _, _ := fileApp(t, &fileServer{})
		p := a.newChat("one", proto.AgentClaude, "").pane
		a.do(shellAction(p, 1, command))
		if j := p.ShellJob(1); j.State != view.ShellRefused || j.Refused != view.ShellRefusedOffline {
			t.Fatalf("job without serve %+v", j)
		}
		a.current = nil
		a.do(shellAction(p, 2, command))
		if j := p.ShellJob(2); j.State != view.ShellRefused || j.Refused != view.ShellRefusedOffline {
			t.Fatalf("job without connection %+v", j)
		}
	})
	t.Run("invalid command", func(t *testing.T) {
		h := chatApp(t)
		p := h.shown(t)
		h.a.do(shellAction(p, 1, "\x00"))
		until(t, h.p.drain, func() bool { return p.ShellJob(1).State != view.ShellStarting })
		if j := p.ShellJob(1); j.State != view.ShellRefused || j.Refused != view.ShellRefusedFailed {
			t.Fatalf("invalid job %+v", j)
		}
	})
}

func TestChatShellEvents(t *testing.T) {
	f := &chatServe{sessions: chatSessions(proto.AgentClaude), shell: func(_ context.Context, r *proto.Request) (any, error) {
		// Make the early-event race deterministic by delivering this before the reply.
		err := r.Notify(proto.NotifyShellJob, proto.ShellJob{Job: "sj_1", State: proto.ShellJobRunning, Output: "\x1b[32mfirst"})
		return proto.ShellRunResult{Job: "sj_1", CWD: "/project"}, err
	}}
	h := chatAppWithServe(t, f)
	p := h.shown(t)
	h.a.do(shellAction(p, 1, "printf first"))
	until(t, h.p.drain, func() bool { return p.ShellJob(1).State == view.ShellRunning })
	j := p.ShellJob(1)
	if j.Head != "\x1b[32mfirst" {
		t.Fatalf("early head=%q", j.Head)
	}
	notifyShellJob(t, f, proto.ShellJob{Job: j.ID, State: proto.ShellJobRunning, Output: "\tsecond\n"})
	notifyShellJob(t, f, proto.ShellJob{Job: j.ID, State: proto.ShellJobRunning, OmittedBytes: new(int64(0)), Tail: "tail A"})
	until(t, h.p.drain, func() bool { return j.Tail == "tail A" })
	if j.Head != "\x1b[32mfirst\tsecond\n" || j.Omitted != 0 {
		t.Fatalf("running output %+v", j)
	}
	// A malformed terminal event must leave the job eligible for the real one.
	notifyShellJob(t, f, proto.ShellJob{Job: j.ID, State: proto.ShellJobDone})
	notifyShellJob(t, f, proto.ShellJob{
		Job: j.ID, State: proto.ShellJobDone, Exit: new(7), Env: proto.ShellEnvLogin,
		Output: "last head", Tail: "tail B", OmittedBytes: new(int64(23)), ElapsedMs: new(int64(320)), Bytes: new(int64(42)),
	})
	until(t, h.p.drain, func() bool { return j.State == view.ShellDone })
	if j.Head != "\x1b[32mfirst\tsecond\nlast head" || j.Tail != "tail B" || j.Omitted != 23 ||
		j.Exit != 7 || j.Env != proto.ShellEnvLogin || j.Took != 320*time.Millisecond || j.Bytes != 42 {
		t.Fatalf("final result %+v", j)
	}
	want := *j
	h.c.shell.update(proto.ShellJob{Job: j.ID, State: proto.ShellJobRunning, Output: "late", Tail: "late tail"})
	h.c.shell.update(proto.ShellJob{Job: j.ID, State: proto.ShellJobCanceled, Env: proto.ShellEnvServe})
	if *j != want {
		t.Fatalf("events changed a completed job: %+v", j)
	}
	for _, tc := range []struct {
		event proto.ShellJob
		state view.ShellState
	}{
		{proto.ShellJob{State: proto.ShellJobDone, Signal: "TERM"}, view.ShellDone},
		{proto.ShellJob{State: proto.ShellJobFailed, Reason: proto.ShellJobStart}, view.ShellStartFailed},
		{proto.ShellJob{State: proto.ShellJobFailed, Reason: proto.ShellJobTimeout}, view.ShellTimeout},
	} {
		j := view.ShellJob{State: view.ShellRunning}
		applyShellEvent(&j, tc.event)
		if j.State != tc.state || j.Signal != tc.event.Signal {
			t.Fatalf("event %+v gave %+v", tc.event, j)
		}
	}
}

func TestChatShellRunDeadlineBeforeRestart(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	shellAction(pane, 1, "echo hello")
	ref := shellJobRef{pane, 1}
	h.c.shell.pending = map[shellJobRef]bool{ref: true}
	cs := h.a.chats["one"]
	h.a.chatShellStarted(h.c, cs, ref, cs.nextShellDirRead(), proto.ShellRunResult{}, context.DeadlineExceeded)
	if j := ref.job(); j.State != view.ShellLost {
		t.Fatalf("deadline callback before restart gave %+v", j)
	}
}

func TestChatShellEarlyEventWithUnknownJobs(t *testing.T) {
	for _, order := range []string{"before", "after"} {
		for _, state := range []string{proto.ShellJobRunning, proto.ShellJobDone} {
			t.Run(order+" "+state, func(t *testing.T) {
				terminal := proto.ShellJob{
					Job: "sj_1", State: proto.ShellJobDone, Exit: new(7), Env: proto.ShellEnvServe,
					ElapsedMs: new(int64(1)), Bytes: new(int64(3)), Output: "end",
				}
				var events []proto.ShellJob
				if order == "before" {
					events = append(events, terminal)
				}
				for i := 2; i <= proto.MaxShellJobs+2; i++ {
					unknown := terminal
					unknown.Job, unknown.State, unknown.Output = fmt.Sprintf("sj_%d", i), state, "unmatched"
					events = append(events, unknown)
				}
				if order == "after" {
					events = append(events, terminal)
				}
				f := &chatServe{sessions: chatSessions(proto.AgentClaude), shell: func(_ context.Context, r *proto.Request) (any, error) {
					for _, event := range events {
						if err := r.Notify(proto.NotifyShellJob, event); err != nil {
							return nil, err
						}
					}
					return proto.ShellRunResult{Job: terminal.Job, CWD: "/project"}, nil
				}}
				h := chatAppWithServe(t, f)
				pane := h.shown(t)
				h.a.do(shellAction(pane, 1, "echo end"))
				until(t, h.p.drain, func() bool { return pane.ShellJob(1).State != view.ShellStarting })
				if j := pane.ShellJob(1); j.State != view.ShellDone || j.Exit != 7 || j.Head != "end" {
					t.Fatalf("terminal event lost around unmatched IDs: %+v", j)
				}
			})
		}
	}
}

func TestChatShellTrimsWhenJobsEnd(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.c.shell.byID = map[string]shellJobRef{}
	for key := 1; key <= view.ChatShellKept+1; key++ {
		shellAction(pane, key, "echo hello")
		id := fmt.Sprintf("sj_%d", key)
		pane.ShellJob(key).ID, pane.ShellJob(key).State = id, view.ShellRunning
		h.c.shell.byID[id] = shellJobRef{pane, key}
	}
	if len(pane.Shell.Jobs) != view.ChatShellKept+1 {
		t.Fatal("active jobs were trimmed")
	}
	for key := 2; key <= view.ChatShellKept+1; key++ {
		h.c.shell.update(proto.ShellJob{Job: fmt.Sprintf("sj_%d", key), State: proto.ShellJobDone, Exit: new(0)})
	}
	if len(pane.Shell.Jobs) != view.ChatShellKept || pane.ShellJob(1) == nil || pane.ShellJob(2) != nil || pane.ShellJob(view.ChatShellKept+1) == nil {
		t.Fatalf("kept jobs %+v", pane.Shell.Jobs)
	}
}

func TestChatShellServersAndReconnect(t *testing.T) {
	blocked := make(chan struct{}, 1)
	newServe := func(dir string) *chatServe {
		return &chatServe{sessions: chatSessions(proto.AgentClaude), shell: func(ctx context.Context, r *proto.Request) (any, error) {
			if r.Method != proto.MethodShellRun {
				t.Errorf("unexpected call on %s: %s", dir, r.Method)
				return nil, proto.Errorf(proto.CodeInternalError, "unexpected call")
			}
			var p proto.ShellRunParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			switch p.Command {
			case "wait":
				blocked <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			case "finish":
				return proto.ShellRunResult{Job: "sj_2", CWD: dir}, nil
			default:
				return proto.ShellRunResult{Job: "sj_1", CWD: dir}, nil
			}
		}}
	}
	left, right := chatAppWithServe(t, newServe("/left")), chatAppWithServe(t, newServe("/right"))
	lp, rp := left.shown(t), right.shown(t)
	window := Shell{app: left.a, hosted: map[*App]*hosted{left.a: {}, right.a: {}}}
	window.doFrom(left.a, shellAction(lp, 1, "echo left"))
	window.doFrom(right.a, shellAction(rp, 1, "echo right"))
	drain := func() { left.p.drain(); right.p.drain() }
	until(t, drain, func() bool {
		return lp.ShellJob(1).State == view.ShellRunning && rp.ShellJob(1).State == view.ShellRunning
	})
	notifyShellJob(t, right.f, proto.ShellJob{Job: "sj_1", State: proto.ShellJobRunning, Output: "right output"})
	until(t, drain, func() bool { return rp.ShellJob(1).Head == "right output" })
	if j := lp.ShellJob(1); j.ID != "sj_1" || j.Dir != "/left" || j.Head != "" {
		t.Fatalf("right server changed left job %+v", j)
	}
	window.doFrom(right.a, shellAction(rp, 2, "finish"))
	until(t, drain, func() bool { return rp.ShellJob(2).State == view.ShellRunning })
	notifyShellJob(t, right.f, proto.ShellJob{Job: "sj_2", State: proto.ShellJobDone, Exit: new(0),
		Env: proto.ShellEnvLogin, ElapsedMs: new(int64(0)), Bytes: new(int64(0))})
	until(t, drain, func() bool { return rp.ShellJob(2).State == view.ShellDone })
	oldQueue := right.c.chatQueue
	window.doFrom(right.a, shellAction(rp, 3, "wait"))
	until(t, drain, func() bool { return len(blocked) == 1 })
	if err := right.f.shellConnection().Close(); err != nil {
		t.Fatal(err)
	}
	until(t, drain, func() bool { return rp.ShellJob(1).State == view.ShellLost && rp.ShellJob(3).State == view.ShellLost })
	if lp.ShellJob(1).State != view.ShellRunning || rp.ShellJob(2).State != view.ShellDone {
		t.Fatalf("disconnect changed another job: left=%+v completed=%+v", lp.ShellJob(1), rp.ShellJob(2))
	}
	until(t, drain, func() bool { return right.c.chatQueue != nil && right.c.chatQueue != oldQueue })
	window.doFrom(right.a, shellAction(rp, 4, "echo after reconnect"))
	window.doFrom(right.a, shellAction(rp, 5, "finish"))
	until(t, drain, func() bool {
		return rp.ShellJob(4).State == view.ShellRunning && rp.ShellJob(5).State == view.ShellRunning
	})
	notifyShellJob(t, right.f, proto.ShellJob{Job: "sj_1", State: proto.ShellJobRunning, Output: "new output"})
	until(t, drain, func() bool { return rp.ShellJob(4).Head == "new output" })
	if j := rp.ShellJob(1); j.State != view.ShellLost || j.Head != "right output" {
		t.Fatalf("reused id changed old job %+v", j)
	}
	p := rp.ShellJob(2)
	p.Forward = view.ShellForwarding
	window.doFrom(right.a, view.Action{Kind: view.DoShellForward, Session: "one", Item: 2})
	if p.Forward != view.ShellForwardGone {
		t.Fatalf("old job still forwardable %+v", p)
	}
	right.a.disconnect()
	if rp.ShellJob(4).State != view.ShellLost || rp.Shell.Dir != "" || lp.ShellJob(1).State != view.ShellRunning {
		t.Fatalf("SSH disconnect: right=%+v dir=%q left=%+v", rp.ShellJob(4), rp.Shell.Dir, lp.ShellJob(1))
	}
}

func TestChatShellCancelAndForward(t *testing.T) {
	const text = "I ran this in `/project`.\n\nStopped."
	cancels, forwards := 0, 0
	cancelled := make(chan struct{}, 2)
	f := &chatServe{sessions: chatSessions(proto.AgentClaude), shell: func(_ context.Context, r *proto.Request) (any, error) {
		switch r.Method {
		case proto.MethodShellRun:
			return proto.ShellRunResult{Job: "sj_1", CWD: "/project"}, nil
		case proto.MethodShellCancel:
			var p proto.ShellCancelParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			if p.Job != "sj_1" {
				t.Errorf("stop params %+v", p)
			}
			cancels++
			cancelled <- struct{}{}
			if cancels == 1 {
				return nil, proto.Errorf(proto.CodeNotFound, "already finished")
			}
			return proto.ShellCancelResult{}, r.Notify(proto.NotifyShellJob, proto.ShellJob{
				Job: p.Job, State: proto.ShellJobCanceled, Env: proto.ShellEnvServe, ElapsedMs: new(int64(1)), Bytes: new(int64(0)),
			})
		case proto.MethodShellForward:
			var p proto.ShellForwardParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			if p.Job != "sj_1" {
				t.Errorf("forward params %+v", p)
			}
			forwards++
			switch forwards {
			case 1:
				return nil, proto.Errorf(proto.CodeNotFound, "no longer retained")
			case 2:
				return nil, proto.Errorf(proto.CodeInternalError, "forward failed")
			default:
				return proto.ShellForwardResult{Text: text}, nil
			}
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown shell call")
	}}
	h := chatAppWithServe(t, f)
	p := h.shown(t)
	h.a.do(shellAction(p, 1, "sleep 10"))
	until(t, h.p.drain, func() bool { return p.ShellJob(1).State == view.ShellRunning })
	j := p.ShellJob(1)
	stop := view.Action{Kind: view.DoShellCancel, Session: "one", Item: 1}
	h.a.do(stop)
	until(t, h.p.drain, func() bool { return len(cancelled) == 1 })
	h.p.drain()
	if j.State != view.ShellRunning {
		t.Fatalf("cancel not_found changed the state: %+v", j)
	}
	h.a.do(stop)
	until(t, h.p.drain, func() bool { return j.State == view.ShellCanceled })
	if j.Env != proto.ShellEnvServe || j.Took != time.Millisecond {
		t.Fatalf("cancel metadata %+v", j)
	}
	p.Draft = "Existing draft"
	for _, want := range []view.ShellForward{view.ShellForwardGone, view.ShellForwardFailed, view.ShellForwardNone} {
		j.Forward = view.ShellForwarding
		h.a.do(view.Action{Kind: view.DoShellForward, Session: "one", Item: 1})
		until(t, h.p.drain, func() bool { return j.Forward != view.ShellForwarding })
		if j.Forward != want {
			t.Fatalf("forward state %v, want %v", j.Forward, want)
		}
		wantDraft := "Existing draft"
		if want == view.ShellForwardNone {
			wantDraft += "\n\n" + text
		}
		if p.Draft != wantDraft {
			t.Fatalf("draft %q, want %q", p.Draft, wantDraft)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sends) != 0 {
		t.Fatalf("forward sent the draft")
	}
}

func TestChatShellCompleteLatest(t *testing.T) {
	calls := make(chan proto.ShellCompleteParams, 3)
	oldReply, newReply := make(chan struct{}), make(chan struct{})
	releaseOld := sync.OnceFunc(func() { close(oldReply) })
	releaseNew := sync.OnceFunc(func() { close(newReply) })
	defer releaseOld()
	defer releaseNew()
	f := &chatServe{sessions: chatSessions(proto.AgentClaude), files: func(p proto.ChatFilesParams) (proto.ChatFilesResult, error) {
		return proto.ChatFilesResult{Root: "/file-root", Complete: true}, nil
	}, shell: func(_ context.Context, r *proto.Request) (any, error) {
		var p proto.ShellCompleteParams
		if err := r.Decode(&p); err != nil {
			return nil, err
		}
		calls <- p
		switch p.Text {
		case "":
			<-oldReply
		case "gi":
			<-newReply
		default:
			return proto.ShellCompleteResult{Reason: proto.ChatReadyNoAgent}, nil
		}
		return proto.ShellCompleteResult{
			CWD: "/project" + p.Text, Env: proto.ShellEnvLogin,
			History: []proto.ShellHistoryMatch{{Command: "git status", Match: []int{0, 1}}}, Commands: []string{"git"},
		}, nil
	}}
	h := chatAppWithServe(t, f)
	p := h.shown(t)
	ask := func(s string) { h.a.do(view.Action{Kind: view.DoShellComplete, Session: "one", Name: s}) }
	ask("")
	until(t, h.p.drain, func() bool { return len(calls) == 1 })
	ask("gi")
	releaseOld()
	until(t, h.p.drain, func() bool { return len(calls) == 2 })
	h.p.drain()
	if !reflect.DeepEqual(p.Shell.Complete, view.ShellCompletion{Want: "gi", Loading: true}) || p.Shell.Dir != "" {
		t.Fatalf("old completion landed: %+v, dir=%q", p.Shell.Complete, p.Shell.Dir)
	}
	releaseNew()
	h.drainChatCompletion(t)
	want := view.ShellCompletion{Text: "gi", Read: true, Env: proto.ShellEnvLogin,
		History: []view.ShellHistory{{Command: "git status", Match: []int{0, 1}}}, Commands: []string{"git"}}
	if !reflect.DeepEqual(p.Shell.Complete, want) || p.Shell.Dir != "/projectgi" {
		t.Fatalf("completion %+v, dir=%q", p.Shell.Complete, p.Shell.Dir)
	}
	for _, text := range []string{"", "gi"} {
		if got := <-calls; got != (proto.ShellCompleteParams{Session: "one", Agent: proto.AgentClaude, Text: text}) {
			t.Fatalf("completion params %+v", got)
		}
	}
	ask("missing agent")
	h.drainChatCompletion(t)
	if !reflect.DeepEqual(p.Shell.Complete, view.ShellCompletion{Text: "missing agent", Read: true, Failed: true}) || p.Shell.Dir != "" {
		t.Fatalf("failed completion %+v, dir=%q", p.Shell.Complete, p.Shell.Dir)
	}
	h.a.do(view.Action{Kind: view.DoChatFiles, Session: "one", Name: "file"})
	h.drainChatCompletion(t)
	if p.Shell.Dir != "/file-root" {
		t.Fatalf("file completion did not set directory: %q", p.Shell.Dir)
	}
	h.a.chatAgentGone("one")
	if p.Shell.Dir != "" || p.Shell.Complete.Read {
		t.Fatalf("directory and completion survived the agent: %+v", p.Shell)
	}
}

func TestChatShellCompleteKeepsDirectoryAfterMalformedReply(t *testing.T) {
	f := &chatServe{sessions: chatSessions(proto.AgentClaude), shell: func(_ context.Context, r *proto.Request) (any, error) {
		var p proto.ShellCompleteParams
		if err := r.Decode(&p); err != nil {
			return nil, err
		}
		if p.Text == "bad" {
			return map[string]any{"cwd": "relative", "reason": proto.ChatReadyNoAgent, "history": 1}, nil
		}
		return proto.ShellCompleteResult{CWD: "/project", Env: proto.ShellEnvServe}, nil
	}}
	h := chatAppWithServe(t, f)
	p := h.shown(t)
	h.a.do(view.Action{Kind: view.DoShellComplete, Session: "one"})
	h.drainChatCompletion(t)
	h.a.do(view.Action{Kind: view.DoShellComplete, Session: "one", Name: "bad"})
	h.drainChatCompletion(t)
	if p.Shell.Dir != "/project" || !p.Shell.Complete.Read || !p.Shell.Complete.Failed {
		t.Fatalf("bad completion gave dir %q, state %+v", p.Shell.Dir, p.Shell.Complete)
	}
}

func TestChatShellCompletionAfterRunSeesNewHistory(t *testing.T) {
	var command string
	f := &chatServe{sessions: chatSessions(proto.AgentClaude), shell: func(_ context.Context, r *proto.Request) (any, error) {
		if r.Method == proto.MethodShellRun {
			var p proto.ShellRunParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			command = p.Command
			return proto.ShellRunResult{Job: "sj_1", CWD: "/project"}, nil
		}
		return proto.ShellCompleteResult{CWD: "/project", Env: proto.ShellEnvServe,
			History: []proto.ShellHistoryMatch{{Command: command}}}, nil
	}}
	h := chatAppWithServe(t, f)
	p := h.shown(t)
	h.a.do(shellAction(p, 1, "echo sample"))
	h.a.do(view.Action{Kind: view.DoShellComplete, Session: "one"})
	h.drainChatCompletion(t)
	if got := p.Shell.Complete.History; len(got) != 1 || got[0].Command != "echo sample" {
		t.Fatalf("completion history %+v", got)
	}
}

func TestChatShellQueuedRunKeepsItsSessionIdentity(t *testing.T) {
	for _, change := range []string{"name reused", "Chat removed", "renamed", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			completion := make(chan struct{}, 1)
			release := make(chan struct{})
			finish := sync.OnceFunc(func() { close(release) })
			defer finish()
			runs := make(chan proto.ShellRunParams, 1)
			f := &chatServe{sessions: chatSessions(proto.AgentClaude), shell: func(ctx context.Context, r *proto.Request) (any, error) {
				if r.Method == proto.MethodShellComplete {
					completion <- struct{}{}
					select {
					case <-release:
						return proto.ShellCompleteResult{CWD: "/project", Env: proto.ShellEnvServe}, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				var p proto.ShellRunParams
				if err := r.Decode(&p); err != nil {
					return nil, err
				}
				runs <- p
				return proto.ShellRunResult{Job: "sj_1", CWD: "/project"}, nil
			}}
			h := chatAppWithServe(t, f)
			pane := h.shown(t)
			h.a.do(view.Action{Kind: view.DoShellComplete, Session: "one"})
			until(t, h.p.drain, func() bool { return len(completion) != 0 })
			h.a.do(shellAction(pane, 1, "echo sample"))
			if pane.ShellJob(1).State != view.ShellStarting {
				t.Fatal("run should be queued behind completion")
			}
			want := "one"
			switch change {
			case "name reused":
				want = ""
				sessions := chatSessions(proto.AgentClaude)
				sessions[0].ID = "$101"
				if err := f.shellConnection().Notify(proto.NotifyTmuxChanged, proto.TmuxSnapshot{Sessions: sessions}); err != nil {
					t.Fatal(err)
				}
				until(t, h.p.drain, func() bool { return h.a.tmux.Sessions[0].ID == "$101" })
				h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
				if newChat := h.a.chats["one"]; newChat == nil || newChat.pane == pane || newChat.agent != proto.AgentClaude {
					t.Fatal("fixture did not replace the Chat with another Claude pane")
				}
			case "Chat removed":
				want = ""
				h.a.chatDrop("one")
			case "renamed":
				want = "renamed"
				sessions := chatSessions(proto.AgentClaude)
				sessions[0].Name = want
				if err := f.shellConnection().Notify(proto.NotifyTmuxChanged, proto.TmuxSnapshot{Sessions: sessions}); err != nil {
					t.Fatal(err)
				}
				until(t, h.p.drain, func() bool { return h.a.m.Chats[want] == pane })
			}
			finish()
			h.drainChatCompletion(t)
			if want == "" {
				if len(runs) != 0 || pane.ShellJob(1).State != view.ShellRefused || pane.ShellJob(1).Refused != view.ShellRefusedNoAgent {
					t.Fatalf("removed Chat had %d run calls and job %+v", len(runs), pane.ShellJob(1))
				}
				return
			}
			if len(runs) != 1 || pane.ShellJob(1).State != view.ShellRunning {
				t.Fatalf("live Chat had %d run calls and job %+v", len(runs), pane.ShellJob(1))
			}
			if got := <-runs; got.Session != want || got.Command != "echo sample" {
				t.Fatalf("run params %+v, session should be %q", got, want)
			}
		})
	}
}
