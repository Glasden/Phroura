package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/conn"
	"phroura/internal/deploy"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

func deployApp(t *testing.T, fn func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error)) (*App, *fakePlatform, *connection) {
	t.Helper()
	p := &fakePlatform{}
	a := New(Options{Host: "test", Platform: p, Deploy: fn, SetupPath: idleSetupPath, SetupAgent: idleSetupAgent})
	ctx, cancel := context.WithCancel(a.ctx)
	c := &connection{ctx: ctx, cancel: cancel, tunnels: tunnel.New(nil, nil)}
	a.current = c
	a.connections = append(a.connections, c)
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); p.drain() })
	return a, p, c
}

func TestHelperProgressAndReady(t *testing.T) {
	progressGate, finish := make(chan struct{}), make(chan struct{})
	a, p, c := deployApp(t, func(ctx context.Context, _ *ssh.Client, progress func(deploy.Progress)) (deploy.Result, error) {
		select {
		case <-progressGate:
		case <-ctx.Done():
			return deploy.Result{}, ctx.Err()
		}
		progress(deploy.Progress{Arch: "arm64", Version: "test", Sent: 3, Total: 10})
		select {
		case <-finish:
		case <-ctx.Done():
			return deploy.Result{}, ctx.Err()
		}
		progress(deploy.Progress{Arch: "arm64", Version: "test", Sent: 10, Total: 10})
		return deploy.Result{Arch: "arm64", Version: "test"}, nil
	})
	a.deployHelper(c)
	if a.m.Helper.State != view.HelperPending {
		t.Fatal("not pending")
	}
	close(progressGate)
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperDeploying })
	if a.m.Helper.Version != "test" || a.m.Helper.Arch != "arm64" || a.m.Helper.Progress != 0.3 {
		t.Fatalf("progress %+v", a.m.Helper)
	}
	close(finish)
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperReady })
	if a.m.Helper.Version != "test" || c.deploying {
		t.Fatalf("result %+v", a.m.Helper)
	}
	a.onState(conn.State{Kind: conn.Disconnected})
	if a.m.Helper != (view.Helper{}) {
		t.Fatalf("disconnect %+v", a.m.Helper)
	}
}

func TestHelperUnsupportedAndRetry(t *testing.T) {
	for _, unsupported := range []bool{false, true} {
		t.Run(map[bool]string{false: "failed", true: "unsupported"}[unsupported], func(t *testing.T) {
			var calls atomic.Int32
			a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
				if calls.Add(1) == 1 {
					if unsupported {
						return deploy.Result{}, &deploy.UnsupportedError{System: "Darwin arm64"}
					}
					return deploy.Result{}, errors.New("private server diagnostic")
				}
				return deploy.Result{Version: "ok"}, nil
			})
			var logs strings.Builder
			a.o.Logf = func(format string, args ...any) {
				if strings.Contains(format, "%T") || format == "helper ready (%s, %s)" {
					logs.WriteString(format)
				} else {
					t.Errorf("unsafe log format %q", format)
				}
			}
			a.deployHelper(c)
			want := view.HelperFailed
			if unsupported {
				want = view.HelperUnsupported
			}
			until(t, p.drain, func() bool { return a.m.Helper.State == want })
			if unsupported && a.m.Helper.Arch != "Darwin arm64" {
				t.Fatalf("unsupported %+v", a.m.Helper)
			}
			a.do(view.Action{Kind: view.DoRedeployHelper})
			until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperReady })
			if calls.Load() != 2 || a.m.Helper.Version != "ok" {
				t.Fatalf("calls %d helper %+v", calls.Load(), a.m.Helper)
			}
		})
	}
}

func TestHelperBusyAndLateResult(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		calls.Add(1)
		close(entered)
		<-release
		return deploy.Result{Version: "late"}, nil
	})
	a.deployHelper(c)
	<-entered
	a.do(view.Action{Kind: view.DoRedeployHelper})
	if calls.Load() != 1 {
		t.Fatal("started concurrent deployment")
	}
	a.onState(conn.State{Kind: conn.Disconnected})
	close(release)
	a.workers.Wait()
	p.drain()
	if a.m.Helper != (view.Helper{}) || calls.Load() != 1 {
		t.Fatalf("late result %+v", a.m.Helper)
	}
	a.do(view.Action{Kind: view.DoRedeployHelper})
	if calls.Load() != 1 {
		t.Fatal("retry after disconnect")
	}
}

func TestHelperProgressThrottleAndFinalPost(t *testing.T) {
	a, p, c := deployApp(t, func(_ context.Context, _ *ssh.Client, progress func(deploy.Progress)) (deploy.Result, error) {
		for i := 0; i <= 10000; i++ {
			progress(deploy.Progress{Sent: int64(i), Total: 10000})
		}
		return deploy.Result{Version: "ok"}, nil
	})
	a.deployHelper(c)
	a.workers.Wait()
	p.mu.Lock()
	count := len(p.queue)
	p.mu.Unlock()
	if count != 3 {
		t.Fatalf("posts %d, want initial and final progress plus result", count)
	}
	p.mu.Lock()
	queue := append([]func(){}, p.queue...)
	p.queue = nil
	p.mu.Unlock()
	queue[0]()
	queue[1]()
	if a.m.Helper.State != view.HelperDeploying || a.m.Helper.Progress != 1 {
		t.Fatalf("final progress %+v", a.m.Helper)
	}
	queue[2]()
	if a.m.Helper.State != view.HelperReady {
		t.Fatal("not ready")
	}
}

func TestHelperLateQueuedResultAndReplacement(t *testing.T) {
	for _, action := range []string{"disconnect", "replace", "shutdown"} {
		t.Run(action, func(t *testing.T) {
			a, p, c := deployApp(t, func(_ context.Context, _ *ssh.Client, progress func(deploy.Progress)) (deploy.Result, error) {
				progress(deploy.Progress{Sent: 1, Total: 2})
				return deploy.Result{Version: "queued"}, nil
			})
			a.deployHelper(c)
			a.workers.Wait()
			switch action {
			case "disconnect":
				a.onState(conn.State{Kind: conn.Disconnected})
			case "replace":
				a.current = &connection{}
			case "shutdown":
				a.Shutdown()
			}
			before := a.m.Helper
			p.drain()
			if a.m.Helper != before {
				t.Fatalf("late posts changed model %+v", a.m.Helper)
			}
		})
	}
}

func TestHelperTeardownCancelsWorker(t *testing.T) {
	entered, finished := make(chan struct{}), make(chan struct{})
	a, p, c := deployApp(t, func(ctx context.Context, _ *ssh.Client, _ func(deploy.Progress)) (deploy.Result, error) {
		close(entered)
		<-ctx.Done()
		defer close(finished)
		return deploy.Result{}, ctx.Err()
	})
	a.deployHelper(c)
	<-entered
	a.Shutdown()
	a.Teardown(time.Second)
	select {
	case <-finished:
	default:
		t.Fatal("teardown did not wait for deployment")
	}
	select {
	case <-a.teardownDone:
	default:
		t.Fatal("teardown did not complete")
	}
	before := a.m.Helper
	p.drain()
	if a.m.Helper != before {
		t.Fatal("cancelled deployment changed model")
	}
}

func TestHelperTimeoutAllowsRetry(t *testing.T) {
	var calls atomic.Int32
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		if calls.Add(1) == 1 {
			return deploy.Result{}, &deploy.OpError{Op: "sftp upload", Err: context.DeadlineExceeded}
		}
		return deploy.Result{Version: "retried"}, nil
	})
	a.deployHelper(c)
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperFailed })
	if c.deploying {
		t.Fatal("timeout still blocks retry")
	}
	a.do(view.Action{Kind: view.DoRedeployHelper})
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperReady })
	if calls.Load() != 2 || a.m.Helper.Version != "retried" {
		t.Fatalf("retry %+v, calls %d", a.m.Helper, calls.Load())
	}
}

func TestHelperReadyLog(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		for _, uploaded := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", arch, uploaded), func(t *testing.T) {
				a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
					return deploy.Result{Arch: arch, Version: "untrusted-version-sentinel", Deployed: uploaded}, nil
				})
				var logs strings.Builder
				a.o.Logf = func(format string, args ...any) { fmt.Fprintf(&logs, format, args...); logs.WriteByte('\n') }
				a.deployHelper(c)
				until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperReady })
				state := "up to date"
				if uploaded {
					state = "uploaded"
				}
				if want := fmt.Sprintf("helper ready (%s, %s)\n", arch, state); logs.String() != want {
					t.Fatalf("log %q, want %q", logs.String(), want)
				}
			})
		}
	}
}
