package chanb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

type fsFixture struct {
	c      *Client
	f      *fakeServe
	r      *recorder
	events chan FSEvent
}

func newFSFixture(t *testing.T, handler proto.Handler, configure ...func(*Options)) *fsFixture {
	t.Helper()
	x := &fsFixture{r: newRecorder(), events: make(chan FSEvent, 64)}
	x.f = newFake(handler)
	o := x.r.options()
	o.Dial = x.f.dial
	o.Backoff = func(int) time.Duration { return 0 }
	o.OnFS = func(e FSEvent) { x.r.record(event{kind: "fs"}); x.events <- e }
	for _, configure := range configure {
		configure(&o)
	}
	x.c = Start(testContext(t), nil, o)
	t.Cleanup(func() { x.c.Close(); x.f.stopped(t) })
	x.r.state(t, Ready)
	return x
}

func registeredWatches(c *Client) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.watches)
}

func TestFSWatchUnwatchAndNotifications(t *testing.T) {
	params := make(chan proto.FSWatchParams, 16)
	unwatched := make(chan string, 16)
	next := 0
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodFSWatch:
			var p proto.FSWatchParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			params <- p
			if p.Path == "/missing" {
				return nil, proto.Errorf(proto.CodeNotFound, "missing")
			}
			next++
			return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", next), Mode: "inotify"}, nil
		case proto.MethodFSUnwatch:
			var p proto.FSUnwatchParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			unwatched <- p.WatchID
			// This arrives while Unwatch is still waiting: local deletion must
			// already suppress it without holding callbacks over network I/O.
			req.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: p.WatchID, Paths: []string{"late"}})
			return nil, proto.Errorf(proto.CodeNotFound, "already gone")
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unexpected")
	})
	ctx := testContext(t)
	if _, _, err := x.c.Watch(ctx, proto.FSWatchParams{Path: "relative"}); !isCode(err, proto.CodeInvalidParams) {
		t.Fatal(err)
	}
	if len(params) != 0 || registeredWatches(x.c) != 0 {
		t.Fatal("invalid watch was sent or registered")
	}
	if _, _, err := x.c.Watch(ctx, proto.FSWatchParams{Path: "/missing"}); !isCode(err, proto.CodeNotFound) {
		t.Fatal(err)
	}
	receive(t, params)
	if registeredWatches(x.c) != 0 {
		t.Fatal("failed watch registered")
	}
	recursive := false
	p := proto.FSWatchParams{Path: "/repo", Ignore: []string{}, Recursive: &recursive}
	id, mode, err := x.c.Watch(ctx, p)
	if err != nil || id == "" || mode != "inotify" || !reflect.DeepEqual(receive(t, params), p) {
		t.Fatalf("watch=%s %s %v", id, mode, err)
	}
	s := receive(t, x.f.servers)
	s.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: "w_999", Paths: []string{"unknown"}})
	s.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: "w_1", Paths: []string{"../untrusted"}})
	if e := receive(t, x.events); e.Watch != id || !reflect.DeepEqual(e.Paths, []string{"../untrusted"}) || e.Overflow || e.Ended {
		t.Fatalf("event=%+v", e)
	}
	x.r.stateDrain()
	for _, bad := range []any{
		nil, map[string]any{},
		map[string]any{"watchId": "w_1", "paths": "sentinel-path"},
		map[string]any{"watchId": "w_1", "paths": []string{}, "overflow": "sentinel-path"},
		map[string]any{"watchId": "invalid", "paths": []string{}},
	} {
		if err := s.Notify(proto.NotifyFSChanged, bad); err != nil {
			t.Fatal(err)
		}
		if e := receive(t, x.r.events); e.kind != "log" || e.log != "channel B: invalid fs.changed params" || strings.Contains(e.log, "sentinel") {
			t.Fatalf("invalid params: %+v", e)
		}
	}
	if err := x.c.Unwatch(ctx, id); err != nil || receive(t, unwatched) != "w_1" {
		t.Fatalf("unwatch: %v", err)
	}
	if registeredWatches(x.c) != 0 || len(x.events) != 0 {
		t.Fatal("notification after local unwatch was delivered")
	}
	if err := x.c.Unwatch(ctx, id); err != nil || len(unwatched) != 0 {
		t.Fatal("unknown ID sent an RPC")
	}
	id, _, err = x.c.Watch(ctx, proto.FSWatchParams{Path: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, params)
	s.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: "w_2", Paths: []string{}, Overflow: true, Ended: true})
	if e := receive(t, x.events); e.Watch != id || !e.Ended || !e.Overflow {
		t.Fatalf("ended=%+v", e)
	}
	if registeredWatches(x.c) != 0 {
		t.Fatal("ended retained registration")
	}
	if err := x.c.Unwatch(ctx, id); err != nil || len(unwatched) != 0 {
		t.Fatal("ended ID was still valid")
	}
	x.c.Close()
	_, _, err = x.c.Watch(ctx, proto.FSWatchParams{Path: "/repo"})
	assertCode(t, err, proto.CodeNotReady)
	if err := x.c.Unwatch(ctx, id); err != nil {
		t.Fatal(err)
	}
	if x.r.overlap.Load() {
		t.Fatal("callbacks overlapped")
	}
}

func TestFSRestoreOrderAndNewIDs(t *testing.T) {
	var generation atomic.Int32
	calls := make(chan string, 32)
	watches := make(chan proto.FSWatchParams, 8)
	next := 0
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		calls <- req.Method
		switch req.Method {
		case proto.MethodHello:
			generation.Add(1)
			return helloResult(true), nil
		case proto.MethodTmuxSubscribe:
			return snapshot("initial"), nil
		case proto.MethodPortsSubscribe:
			return proto.PortsSnapshot{Ports: []proto.Port{}}, nil
		case proto.MethodFSWatch:
			var p proto.FSWatchParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			watches <- p
			next++
			return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", next), Mode: "poll"}, nil
		}
		return nil, nil
	})
	r := newRecorder()
	o := r.options()
	events := make(chan FSEvent, 16)
	o.OnFS = func(e FSEvent) { r.record(event{kind: "fs"}); events <- e }
	o.OnPorts = func(proto.PortsSnapshot) { r.record(event{kind: "ports"}) }
	o.Dial, o.Backoff = f.dial, func(int) time.Duration { return 0 }
	c := Start(testContext(t), nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	for range 3 {
		receive(t, calls)
	}
	recursive := false
	first := proto.FSWatchParams{Path: "/first", Ignore: []string{"skip"}, Recursive: &recursive}
	id1, _, err := c.Watch(testContext(t), first)
	if err != nil {
		t.Fatal(err)
	}
	id2, _, err := c.Watch(testContext(t), proto.FSWatchParams{Path: "/second", Ignore: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		receive(t, calls)
		receive(t, watches)
	}
	first.Ignore[0], recursive = "mutated", true
	old := receive(t, f.servers)
	old.Close()
	readyEvents := r.state(t, Ready)
	want := []string{proto.MethodHello, proto.MethodTmuxSubscribe, proto.MethodPortsSubscribe, proto.MethodFSWatch, proto.MethodFSWatch}
	for _, method := range want {
		if got := receive(t, calls); got != method {
			t.Fatalf("setup order: %s want %s", got, method)
		}
	}
	p1, p2 := receive(t, watches), receive(t, watches)
	if p1.Path != "/first" || p1.IsRecursive() || !reflect.DeepEqual(p1.Ignore, []string{"skip"}) || p2.Path != "/second" || p2.Ignore == nil {
		t.Fatalf("restored params=%+v %+v", p1, p2)
	}
	for _, id := range []string{id1, id2} {
		if e := receive(t, events); e.Watch != id || !e.Overflow || e.Ended {
			t.Fatalf("restored=%+v want=%s", e, id)
		}
	}
	if len(readyEvents) < 3 || readyEvents[len(readyEvents)-2].kind != "fs" || generation.Load() != 2 {
		t.Fatal("Ready preceded restoration")
	}
	server := receive(t, f.servers)
	server.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: "w_1", Paths: []string{"stale"}})
	server.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: "w_3", Paths: []string{"fresh"}})
	if e := receive(t, events); e.Watch != id1 || !reflect.DeepEqual(e.Paths, []string{"fresh"}) {
		t.Fatalf("new ID mapping=%+v", e)
	}
}

func TestFSRestorePermanentErrorsEndOnlyWatch(t *testing.T) {
	for _, code := range []int{proto.CodeNotFound, proto.CodeTooLarge, proto.CodeInvalidParams, proto.CodeUnsupported, proto.CodeMethodNotFound} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			next := 0
			x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
				if req.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				var p proto.FSWatchParams
				req.Decode(&p)
				next++
				if next > 2 && p.Path == "/gone" {
					return nil, proto.Errorf(code, "sentinel-remote-path")
				}
				return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", next), Mode: "inotify"}, nil
			})
			id1, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/gone"})
			if err != nil {
				t.Fatal(err)
			}
			id2, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/keep"})
			if err != nil {
				t.Fatal(err)
			}
			receive(t, x.f.servers).Close()
			x.r.state(t, Ready)
			ended, restored := receive(t, x.events), receive(t, x.events)
			if ended.Watch != id1 || !ended.Ended || !ended.Overflow || restored.Watch != id2 || restored.Ended || !restored.Overflow {
				t.Fatalf("ended=%+v restored=%+v", ended, restored)
			}
			if registeredWatches(x.c) != 1 || x.f.dials.Load() != 2 {
				t.Fatal("permanent watch error restarted serve or retained registration")
			}
		})
	}
}

func TestFSRestoreTransientErrorRetries(t *testing.T) {
	next := 0
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		next++
		if next == 2 {
			return nil, proto.Errorf(proto.CodeNotReady, "transient")
		}
		return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", next), Mode: "inotify"}, nil
	})
	id, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, x.f.servers).Close()
	x.r.state(t, Ready)
	if e := receive(t, x.events); e.Watch != id || !e.Overflow || e.Ended || x.f.dials.Load() != 3 {
		t.Fatalf("retry=%+v dials=%d", e, x.f.dials.Load())
	}
}

func TestFSWatchInFlightRestart(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		calls.Add(1)
		close(entered)
		<-release
		return proto.FSWatchResult{WatchID: "w_1", Mode: "inotify"}, nil
	})
	result := make(chan error, 1)
	go func() { _, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"}); result <- err }()
	receive(t, entered)
	receive(t, x.f.servers).Close()
	x.r.state(t, Ready)
	close(release)
	if err := receive(t, result); !errors.Is(err, proto.ErrClosed) {
		t.Fatalf("in-flight=%v", err)
	}
	if registeredWatches(x.c) != 0 || calls.Load() != 1 {
		t.Fatal("in-flight watch became an unbacked registration")
	}
}

func TestFSWatchOldSuccessAfterDisconnect(t *testing.T) {
	entered, reply, replied := make(chan struct{}), make(chan struct{}), make(chan struct{})
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		close(entered)
		<-reply
		req.AfterReply(func() { close(replied) })
		return proto.FSWatchResult{WatchID: "w_1", Mode: "inotify"}, nil
	})
	result := make(chan error, 1)
	go func() { _, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"}); result <- err }()
	receive(t, entered)
	// Hold installation after the response has been consumed, then disconnect.
	x.c.callbacks.Lock()
	close(reply)
	receive(t, replied)
	x.c.mu.Lock()
	conn := x.c.conn
	x.c.mu.Unlock()
	receive(t, x.f.servers).Close()
	receive(t, conn.Done())
	x.c.callbacks.Unlock()
	if err := receive(t, result); !errors.Is(err, proto.ErrClosed) {
		t.Fatalf("old success=%v", err)
	}
	x.r.state(t, Ready)
	if registeredWatches(x.c) != 0 {
		t.Fatal("old serve result registered")
	}
}

func TestFSUnwatchDuringRestore(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	cleanup := make(chan string, 1)
	next := 0
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodFSWatch:
			next++
			if next == 2 {
				close(entered)
				<-release
			}
			return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", next), Mode: "inotify"}, nil
		case proto.MethodFSUnwatch:
			var p proto.FSUnwatchParams
			req.Decode(&p)
			cleanup <- p.WatchID
			return nil, nil
		}
		return nil, nil
	})
	id, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, x.f.servers).Close()
	receive(t, entered)
	if err := x.c.Unwatch(testContext(t), id); err != nil {
		t.Fatal(err)
	}
	if registeredWatches(x.c) != 0 {
		t.Fatal("unready Unwatch did not remove registration")
	}
	_, _, err = x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/other"})
	assertCode(t, err, proto.CodeNotReady)
	close(release)
	x.r.state(t, Ready)
	if got := receive(t, cleanup); got != "w_2" {
		t.Fatalf("remote cleanup=%s", got)
	}
	if len(x.events) != 0 || registeredWatches(x.c) != 0 {
		t.Fatal("unwatched subscription was restored")
	}
}

func TestFSCloseDuringCalls(t *testing.T) {
	for _, method := range []string{proto.MethodFSWatch, proto.MethodFSUnwatch} {
		t.Run(method, func(t *testing.T) {
			entered, exited := make(chan struct{}), make(chan struct{})
			x := newFSFixture(t, func(ctx context.Context, req *proto.Request) (any, error) {
				if req.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				if req.Method == method {
					close(entered)
					<-ctx.Done()
					close(exited)
					return nil, ctx.Err()
				}
				return proto.FSWatchResult{WatchID: "w_1", Mode: "inotify"}, nil
			})
			id := ""
			if method == proto.MethodFSUnwatch {
				var err error
				id, _, err = x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
				if err != nil {
					t.Fatal(err)
				}
			}
			result := make(chan error, 1)
			go func() {
				if method == proto.MethodFSUnwatch {
					result <- x.c.Unwatch(testContext(t), id)
					return
				}
				_, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
				result <- err
			}()
			receive(t, entered)
			x.c.Close()
			if err := receive(t, result); !errors.Is(err, proto.ErrClosed) {
				t.Fatalf("call during Close=%v", err)
			}
			receive(t, exited)
			if registeredWatches(x.c) != 0 || len(x.events) != 0 {
				t.Fatal("Close registered a watch or delivered an event")
			}
		})
	}
}

func TestFSEarlyNotifications(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprint(ended), func(t *testing.T) {
			x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
				if req.Method == proto.MethodHello {
					return helloResult(false), nil
				}
				// Deliberately precede the response to deterministically exercise
				// the same installation race as an immediately following event.
				req.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: "w_1", Paths: []string{"early"}, Ended: ended})
				return proto.FSWatchResult{WatchID: "w_1", Mode: "inotify"}, nil
			})
			id, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
			if err != nil {
				t.Fatal(err)
			}
			if e := receive(t, x.events); e.Watch != id || !e.Overflow || e.Ended != ended {
				t.Fatalf("early=%+v", e)
			}
			want := 1
			if ended {
				want = 0
			}
			if registeredWatches(x.c) != want {
				t.Fatal("early ended did not update registration")
			}
		})
	}
}

func TestFSUnwatchRestoredBeforeReady(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	cleanup := make(chan string, 2)
	next := 0
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodFSWatch:
			next++
			if next == 4 {
				close(entered)
				<-release
			}
			return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", next), Mode: "inotify"}, nil
		case proto.MethodFSUnwatch:
			var p proto.FSUnwatchParams
			req.Decode(&p)
			cleanup <- p.WatchID
			return nil, proto.Errorf(proto.CodeNotFound, "already ended")
		}
		return nil, nil
	})
	id1, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/first"})
	if err != nil {
		t.Fatal(err)
	}
	id2, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/second"})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, x.f.servers).Close()
	receive(t, entered)
	if e := receive(t, x.events); e.Watch != id1 || !e.Overflow {
		t.Fatalf("first restore=%+v", e)
	}
	if err := x.c.Unwatch(testContext(t), id1); err != nil {
		t.Fatal(err)
	}
	close(release)
	x.r.state(t, Ready)
	if got := receive(t, cleanup); got != "w_3" {
		t.Fatalf("restored watch orphaned: cleanup=%s", got)
	}
	if e := receive(t, x.events); e.Watch != id2 || !e.Overflow || e.Ended {
		t.Fatalf("second restore=%+v", e)
	}
	if registeredWatches(x.c) != 1 {
		t.Fatal("removed restored watch stayed registered")
	}
}

func TestFSConcurrentWatchInstallations(t *testing.T) {
	var next int
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		next++
		id := fmt.Sprintf("w_%d", next)
		req.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: id, Paths: []string{"early"}})
		return proto.FSWatchResult{WatchID: id, Mode: "inotify"}, nil
	})
	type result struct {
		id  string
		err error
	}
	results := make(chan result, 16)
	for range 16 {
		go func() {
			id, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
			results <- result{id, err}
		}()
	}
	ids := map[string]bool{}
	for range 16 {
		r := receive(t, results)
		if r.err != nil || r.id == "" || ids[r.id] {
			t.Fatalf("concurrent result=%+v", r)
		}
		ids[r.id] = true
	}
	for range 16 {
		e := receive(t, x.events)
		if !ids[e.Watch] || !e.Overflow || e.Ended {
			t.Fatalf("concurrent event=%+v", e)
		}
		delete(ids, e.Watch)
	}
	if len(ids) != 0 || registeredWatches(x.c) != 16 || x.r.overlap.Load() {
		t.Fatal("concurrent watches were lost or callbacks overlapped")
	}
}

func waitUnwatchCleanup(t *testing.T, c *Client) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		pending := c.fs != nil && len(c.fs.unwatch) != 0
		c.mu.Unlock()
		if !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("unwatch cleanup did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestFSUnwatchRejectionRetriesInBackground(t *testing.T) {
	for _, notFound := range []bool{false, true} {
		t.Run(fmt.Sprint(notFound), func(t *testing.T) {
			var calls atomic.Int32
			retried := make(chan string, 1)
			x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
				switch req.Method {
				case proto.MethodHello:
					return helloResult(false), nil
				case proto.MethodFSWatch:
					return proto.FSWatchResult{WatchID: "w_1", Mode: "inotify"}, nil
				case proto.MethodFSUnwatch:
					var p proto.FSUnwatchParams
					if err := req.Decode(&p); err != nil {
						return nil, err
					}
					if calls.Add(1) == 1 {
						return nil, proto.Errorf(proto.CodeRateLimited, "retry later")
					}
					req.Notify(proto.NotifyFSChanged, proto.FSChangedParams{WatchID: p.WatchID, Paths: []string{"discard"}, Ended: true})
					retried <- p.WatchID
					if notFound {
						return nil, proto.Errorf(proto.CodeNotFound, "already gone")
					}
					return nil, nil
				}
				return nil, nil
			})
			id, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/first"})
			if err != nil {
				t.Fatal(err)
			}
			assertCode(t, x.c.Unwatch(testContext(t), id), proto.CodeRateLimited)
			if registeredWatches(x.c) != 0 {
				t.Fatal("failed unwatch retained local registration")
			}
			if err := x.c.Unwatch(testContext(t), id); err != nil {
				t.Fatal(err)
			}
			if got := receive(t, retried); got != "w_1" {
				t.Fatalf("cleanup ID=%s", got)
			}
			waitUnwatchCleanup(t, x.c)
			if calls.Load() != 2 || x.f.dials.Load() != 1 || len(x.events) != 0 {
				t.Fatalf("calls=%d dials=%d events=%d", calls.Load(), x.f.dials.Load(), len(x.events))
			}
		})
	}
}

func TestFSChangedPendingCleanupNotBuffered(t *testing.T) {
	fs := &fsServe{pending: 1, unwatch: []string{"w_1"}}
	delivered := false
	c := &Client{fs: fs, opts: Options{OnFS: func(FSEvent) { delivered = true }}}
	c.callbacks.Lock()
	c.fsChanged(fs, []byte(`{"watchId":"w_1","paths":["discard"],"overflow":false,"ended":true}`))
	c.callbacks.Unlock()
	if len(fs.early) != 0 || delivered {
		t.Fatal("pending cleanup ID was buffered or delivered during watch setup")
	}
}

func TestFSUnwatchRetryExhaustionRestartsServe(t *testing.T) {
	var calls atomic.Int32
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodFSWatch:
			return proto.FSWatchResult{WatchID: "w_1", Mode: "inotify"}, nil
		case proto.MethodFSUnwatch:
			calls.Add(1)
			return nil, proto.Errorf(proto.CodeRateLimited, "still limited")
		}
		return nil, nil
	})
	id, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	assertCode(t, x.c.Unwatch(testContext(t), id), proto.CodeRateLimited)
	x.r.state(t, Ready)
	if calls.Load() != 4 || x.f.dials.Load() != 2 || registeredWatches(x.c) != 0 {
		t.Fatalf("calls=%d dials=%d registrations=%d", calls.Load(), x.f.dials.Load(), registeredWatches(x.c))
	}
	x.c.mu.Lock()
	pending := len(x.c.fs.unwatch)
	x.c.mu.Unlock()
	if pending != 0 || len(x.events) != 0 {
		t.Fatal("old cleanup queue survived restart")
	}
	// Reusing the same remote ID in a new serve must not trigger stale cleanup.
	if _, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"}); err != nil {
		t.Fatal(err)
	}
	x.c.Close()
	if calls.Load() != 4 {
		t.Fatal("old cleanup retried against new serve")
	}
}

func TestFSCloseDuringUnwatchRetry(t *testing.T) {
	var calls atomic.Int32
	entered, exited := make(chan struct{}), make(chan struct{})
	x := newFSFixture(t, func(ctx context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodFSWatch:
			return proto.FSWatchResult{WatchID: "w_1", Mode: "inotify"}, nil
		case proto.MethodFSUnwatch:
			if calls.Add(1) == 1 {
				return nil, proto.Errorf(proto.CodeRateLimited, "retry later")
			}
			close(entered)
			<-ctx.Done()
			close(exited)
			return nil, ctx.Err()
		}
		return nil, nil
	})
	id, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	assertCode(t, x.c.Unwatch(testContext(t), id), proto.CodeRateLimited)
	receive(t, entered)
	x.c.Close()
	receive(t, exited)
	if calls.Load() != 2 || x.f.dials.Load() != 1 {
		t.Fatal("Close did not stop background retries")
	}
}

// rejectWatchStream injects a local write error without sending any bytes.
type rejectWatchStream struct {
	io.ReadWriteCloser
	reject atomic.Bool
}

func (s *rejectWatchStream) Write(p []byte) (int, error) {
	if strings.Contains(string(p), `"method":"fs.watch"`) && s.reject.CompareAndSwap(true, false) {
		return 0, proto.ErrTooLarge
	}
	return s.ReadWriteCloser.Write(p)
}

func TestFSWatchLocalRejectionKeepsServe(t *testing.T) {
	var requests atomic.Int32
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		requests.Add(1)
		return proto.FSWatchResult{WatchID: "w_1", Mode: "inotify"}, nil
	}, func(o *Options) {
		dial := o.Dial
		o.Dial = func(ctx context.Context) (io.ReadWriteCloser, error) {
			stream, err := dial(ctx)
			if err != nil {
				return nil, err
			}
			s := &rejectWatchStream{ReadWriteCloser: stream}
			s.reject.Store(true)
			return s, nil
		}
	})
	_, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo", Ignore: []string{strings.Repeat("a", proto.MaxMessageSize)}})
	assertCode(t, err, proto.CodeInvalidParams)
	// Inject the pre-send Writer error independently of parameter limits.
	_, _, err = x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
	if !errors.Is(err, proto.ErrTooLarge) {
		t.Fatalf("oversized request=%v", err)
	}
	if requests.Load() != 0 || registeredWatches(x.c) != 0 {
		t.Fatal("local error sent a request or registered a watch")
	}
	if _, ready := x.c.Hello(); !ready {
		t.Fatal("local error closed serve")
	}
	if _, _, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"}); err != nil {
		t.Fatal(err)
	}
	if x.f.dials.Load() != 1 || requests.Load() != 1 {
		t.Fatal("local error restarted serve")
	}
}

// A watch restored after a restart carries the new serve's mode, which can
// differ from the first one's, on its overflow.
func TestFSRestoreReportsMode(t *testing.T) {
	next := 0
	x := newFSFixture(t, func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		next++
		mode := "inotify"
		if next > 1 {
			mode = "poll"
		}
		return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", next), Mode: mode}, nil
	})
	id, mode, err := x.c.Watch(testContext(t), proto.FSWatchParams{Path: "/repo"})
	if err != nil || mode != "inotify" {
		t.Fatalf("watch: %q %v", mode, err)
	}
	receive(t, x.f.servers).Close()
	x.r.state(t, Ready)
	if e := receive(t, x.events); e.Watch != id || !e.Overflow || e.Mode != "poll" {
		t.Fatalf("restored=%+v", e)
	}
}
