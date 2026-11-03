package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"

	"phroura/internal/chanb"
	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// mismatchServe rejects the first failures hellos, then serves normally.
type mismatchServe struct {
	failures int32
	dials    atomic.Int32
	healthy  fakeServe
}

func (f *mismatchServe) dial(ctx context.Context) (io.ReadWriteCloser, error) {
	if f.dials.Add(1) > f.failures {
		return f.healthy.dial(ctx)
	}
	client, server := net.Pipe()
	peer := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello,
		Handler: func(context.Context, *proto.Request) (any, error) {
			return nil, proto.Errorf(proto.CodeProtocolMismatch, "private-mismatch-sentinel").
				With("expected", proto.Version+1).With("reason", "private-reason-sentinel")
		}})
	go peer.Run()
	return client, nil
}

func mismatchApp(t *testing.T, failures int32) (*App, *fakePlatform, *connection, *mismatchServe, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		calls.Add(1)
		return deploy.Result{Version: "fixture", Path: "/helper"}, nil
	})
	f := &mismatchServe{failures: failures, healthy: fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}}}
	a.o.ServeDial = f.dial
	return a, p, c, f, calls
}

func mismatchReady(a *App, c *connection) bool {
	serve := c.serveClient()
	if serve == nil {
		return false
	}
	_, ready := serve.Hello()
	return ready && c.routesReady.Load() && a.m.Helper.State == view.HelperReady
}

// Holding UI posts until the failed client exits lets tests replay the real
// Failed callback after a connection or serve has been replaced.
func mismatchPosts(t *testing.T, p *fakePlatform, c *connection) []func() {
	t.Helper()
	serve := c.serveClient()
	if serve == nil {
		t.Fatal("no serve to wait for")
	}
	until(t, func() {}, func() bool {
		select {
		case <-serve.Done():
			return true
		default:
			return false
		}
	})
	p.mu.Lock()
	posts := p.queue
	p.queue = nil
	p.mu.Unlock()
	if len(posts) != 2 { // Starting, then Failed; hello never succeeded.
		t.Fatalf("failed serve posted %d updates, want 2", len(posts))
	}
	return posts
}

func TestMismatchRedeployReady(t *testing.T) {
	a, p, c, f, calls := mismatchApp(t, 1)
	logs := make(chan string, 100)
	a.o.Logf = func(format string, args ...any) { logs <- fmt.Sprintf(format, args...) }
	a.deployHelper(c)
	a.workers.Wait()
	p.drain() // deployment result starts the first serve
	old := c.serveClient()
	posts := mismatchPosts(t, p, c)
	for _, fn := range posts {
		fn()
	}
	until(t, p.drain, func() bool { return mismatchReady(a, c) })
	if calls.Load() != 2 || f.dials.Load() != 2 || c.serveClient() == old || !c.helperRedeployed {
		t.Fatalf("deployments %d, serves %d, automatic attempt %v", calls.Load(), f.dials.Load(), c.helperRedeployed)
	}
	current := c.serveClient()
	generation := c.serveGeneration
	for _, fn := range posts {
		fn() // neither an old Starting nor an old Failed may affect the new serve
	}
	p.drain()
	if c.serveClient() != current || c.serveGeneration != generation || !c.routesReady.Load() || a.m.Helper.State != view.HelperReady || calls.Load() != 2 {
		t.Fatal("old serve callbacks changed the replacement")
	}
	var output []string
	for len(logs) > 0 {
		output = append(output, <-logs)
	}
	log := strings.Join(output, "\n")
	if strings.Contains(log, "private-") || !strings.Contains(log, fmt.Sprintf("*proto.Error, code=%d", proto.CodeProtocolMismatch)) {
		t.Fatalf("unsafe or missing mismatch log: %q", log)
	}
}

func TestMismatchLimitAndManualRedeploy(t *testing.T) {
	a, p, c, f, calls := mismatchApp(t, 3)
	a.deployHelper(c)
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperFailed })
	if calls.Load() != 2 || f.dials.Load() != 2 || c.serveClient() != nil || c.deploying || c.serveClosing {
		t.Fatal("repeated mismatch did not stop after one automatic deployment")
	}
	// A manual attempt can also fail, without granting another automatic one.
	a.do(view.Action{Kind: view.DoRedeployHelper})
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperFailed })
	if calls.Load() != 3 || f.dials.Load() != 3 || c.serveClient() != nil {
		t.Fatal("manual failure retried automatically or kept the failed client")
	}
	a.do(view.Action{Kind: view.DoRedeployHelper})
	until(t, p.drain, func() bool { return mismatchReady(a, c) })
	if calls.Load() != 4 || f.dials.Load() != 4 {
		t.Fatal("automatic limit blocked manual redeployment")
	}
}

func TestMismatchLateFailed(t *testing.T) {
	for _, action := range []string{"replace", "cancel", "shutdown"} {
		t.Run(action, func(t *testing.T) {
			a, p, c, _, calls := mismatchApp(t, 1)
			a.startServe(c, "/helper")
			posts := mismatchPosts(t, p, c)
			switch action {
			case "replace":
				ctx, cancel := context.WithCancel(a.ctx)
				replacement := &connection{ctx: ctx, cancel: cancel}
				a.current = replacement
				a.connections = append(a.connections, replacement)
			case "cancel":
				c.cancel()
			case "shutdown":
				a.Shutdown()
			}
			before := a.m.Helper
			for _, fn := range posts {
				fn()
			}
			a.workers.Wait()
			p.drain()
			if calls.Load() != 0 || c.helperRedeployed || a.m.Helper != before {
				t.Fatal("retired connection's Failed triggered redeployment or changed the model")
			}
		})
	}
}

func TestMismatchNewConnectionBudget(t *testing.T) {
	a, p, old, f, calls := mismatchApp(t, 4)
	a.deployHelper(old)
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperFailed })
	old.cancel()
	ctx, cancel := context.WithCancel(a.ctx)
	c := &connection{ctx: ctx, cancel: cancel, tunnels: tunnel.New(nil, nil)}
	a.current = c
	a.connections = append(a.connections, c)
	a.deployHelper(c)
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperFailed })
	if calls.Load() != 4 || f.dials.Load() != 4 || !old.helperRedeployed || !c.helperRedeployed {
		t.Fatal("new connection did not get its own automatic redeployment")
	}
}

func TestMismatchBusyFallsBackToManual(t *testing.T) {
	for _, busy := range []string{"deploy", "setup"} {
		t.Run(busy, func(t *testing.T) {
			a, p, c, _, calls := mismatchApp(t, 1)
			if busy == "deploy" {
				c.deploying = true
			} else {
				a.setup = &setupConnection{c: c, busy: true}
			}
			a.startServe(c, "/helper")
			until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperFailed })
			if calls.Load() != 0 || c.serveClient() != nil {
				t.Fatal("busy automatic redeployment did not fail visibly")
			}
			c.deploying = false
			if a.setup != nil {
				a.setup.busy = false
			}
			a.do(view.Action{Kind: view.DoRedeployHelper})
			until(t, p.drain, func() bool { return mismatchReady(a, c) })
			if calls.Load() != 1 {
				t.Fatal("manual redeployment did not recover after the busy operation")
			}
		})
	}
}

func TestMismatchOtherFailureDoesNotRedeploy(t *testing.T) {
	a, p, c, _, calls := mismatchApp(t, 0)
	// chanb currently emits Failed only for mismatches. Keep any future
	// unrecoverable failure conservative, rather than uploading for all errors.
	a.serveFailed(c, proto.Errorf(proto.CodeInternalError, "private-error-sentinel"))
	until(t, p.drain, func() bool { return a.m.Helper.State == view.HelperFailed })
	if calls.Load() != 0 || c.helperRedeployed {
		t.Fatal("non-mismatch failure triggered automatic deployment")
	}
}

// A serve that ran with watches and then, restarted, found the helper
// changed: the redeployment's client knows none of the old client's watch
// IDs and numbers its own afresh, so the watches register with it again and
// its events reach them.
func TestMismatchRedeployRegistersWatchesAgain(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	deploys := &atomic.Int32{}
	a.o.Deploy = func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		deploys.Add(1)
		return deploy.Result{Version: "fixture", Path: "/helper"}, nil
	}
	a.o.SetupExec = idleSetupExec
	f := &fileServe{}
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	events := 0
	stop := a.watchDir(c, "/dir", func(chanb.FSEvent) { events++ })
	defer stop()
	until(t, p.drain, func() bool { w := c.watches["/dir"]; return w != nil && w.id != "" })
	old := c.serveClient()
	a.serveFailed(c, proto.Errorf(proto.CodeProtocolMismatch, "mismatch"))
	until(t, p.drain, func() bool {
		s := c.serveClient()
		if s == nil || s == old {
			return false
		}
		_, ready := s.Hello()
		w := c.watches["/dir"]
		return ready && f.watches.Load() == 2 && w != nil && w.id != ""
	})
	if deploys.Load() != 1 || f.dials.Load() != 2 {
		t.Fatalf("deployments %d, serves %d", deploys.Load(), f.dials.Load())
	}
	f.notify(t, proto.FSChangedParams{WatchID: "w_2", Paths: []string{"a"}})
	until(t, p.drain, func() bool { return events == 1 })
}
