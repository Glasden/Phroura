package chanb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for channel")
		var zero T
		return zero
	}
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

type trackedStream struct {
	net.Conn
	once   sync.Once
	active *atomic.Int32
}

func (s *trackedStream) Close() error {
	err := s.Conn.Close()
	s.once.Do(func() { s.active.Add(-1) })
	return err
}

// fakeServe records resource ownership, so Done can be checked without relying
// on the test runner's unrelated goroutine count.
type fakeServe struct {
	handler proto.Handler
	servers chan *proto.Conn
	active  atomic.Int32
	dials   atomic.Int32
	wg      sync.WaitGroup
}

func newFake(handler proto.Handler) *fakeServe {
	return &fakeServe{handler: handler, servers: make(chan *proto.Conn, 32)}
}

func (f *fakeServe) dial(ctx context.Context) (io.ReadWriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.dials.Add(1)
	a, b := net.Pipe()
	f.active.Add(1)
	server := proto.NewConn(b, proto.ConnOptions{First: proto.MethodHello, Handler: f.handler})
	f.servers <- server
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		server.Run()
	}()
	return &trackedStream{Conn: a, active: &f.active}, nil
}

func (f *fakeServe) stopped(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() { f.wg.Wait(); close(done) }()
	receive(t, done)
	if active := f.active.Load(); active != 0 {
		t.Errorf("%d serve streams still open", active)
	}
}

type event struct {
	kind  string
	state State
	hello proto.ServeHelloResult
	tmux  proto.TmuxSnapshot
	log   string
}

type recorder struct {
	busy    atomic.Int32
	overlap atomic.Bool
	events  chan event
}

func newRecorder() *recorder { return &recorder{events: make(chan event, 512)} }

func (r *recorder) record(e event) {
	if r.busy.Add(1) != 1 {
		r.overlap.Store(true)
	}
	r.events <- e
	r.busy.Add(-1)
}

func (r *recorder) options() Options {
	return Options{
		OnState: func(s State) { r.record(event{kind: "state", state: s}) },
		OnHello: func(h proto.ServeHelloResult) { r.record(event{kind: "hello", hello: h}) },
		OnTmux:  func(s proto.TmuxSnapshot) { r.record(event{kind: "tmux", tmux: s}) },
		Logf: func(format string, args ...any) {
			r.record(event{kind: "log", log: fmt.Sprintf(format, args...)})
		},
	}
}

func (r *recorder) state(t *testing.T, want StateKind) []event {
	t.Helper()
	var events []event
	for {
		e := receive(t, r.events)
		events = append(events, e)
		if e.kind == "state" && e.state.Kind == want {
			return events
		}
	}
}

func helloResult(tmux bool) proto.ServeHelloResult {
	return proto.ServeHelloResult{
		Protocol: proto.Version, Helper: "test", Home: "/home/test", Hostname: "test-host",
		Tmux: proto.Tool{Available: tmux},
	}
}

func snapshot(name string) proto.TmuxSnapshot {
	return proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Name: name}}}
}

func TestHelloAndSubscription(t *testing.T) {
	for _, available := range []bool{true, false} {
		t.Run(fmt.Sprint(available), func(t *testing.T) {
			hellos := make(chan proto.ServeHelloParams, 1)
			intervals := make(chan proto.TmuxSubscribeParams, 1)
			f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
				switch req.Method {
				case proto.MethodHello:
					var p proto.ServeHelloParams
					if err := req.Decode(&p); err != nil {
						return nil, err
					}
					hellos <- p
					return helloResult(available), nil
				case proto.MethodTmuxSubscribe:
					var p proto.TmuxSubscribeParams
					if err := req.Decode(&p); err != nil {
						return nil, err
					}
					intervals <- p
					return snapshot("initial"), nil
				}
				return nil, proto.Errorf(proto.CodeUnsupported, "unsupported")
			})
			r := newRecorder()
			o := r.options()
			o.Dial, o.TmuxIntervalMs = f.dial, 750
			c := Start(testContext(t), nil, o)
			t.Cleanup(func() { c.Close(); f.stopped(t) })
			events := r.state(t, Ready)
			wantKinds := []string{"state", "hello", "state"}
			if available {
				wantKinds = []string{"state", "hello", "tmux", "state"}
				if p := receive(t, intervals); p.IntervalMs != 750 {
					t.Fatalf("interval = %d", p.IntervalMs)
				}
				if !reflect.DeepEqual(events[2].tmux, snapshot("initial")) {
					t.Fatal("initial snapshot was not delivered")
				}
			} else {
				select {
				case <-intervals:
					t.Fatal("subscribed without tmux")
				default:
				}
			}
			var kinds []string
			for _, e := range events {
				kinds = append(kinds, e.kind)
			}
			if !reflect.DeepEqual(kinds, wantKinds) || events[0].state.Kind != Starting {
				t.Fatalf("callback order = %v", kinds)
			}
			if p := receive(t, hellos); p.Protocol != proto.Version || p.Terminal != version.Version {
				t.Fatal("incorrect hello params")
			}
			if h, ok := c.Hello(); !ok || !reflect.DeepEqual(h, helloResult(available)) {
				t.Fatal("ready hello unavailable or incorrect")
			}
			if !reflect.DeepEqual(events[1].hello, helloResult(available)) || r.overlap.Load() {
				t.Fatal("incorrect hello callback or overlapping callbacks")
			}
			if available {
				server := receive(t, f.servers)
				if err := server.Notify(proto.NotifyTmuxChanged, snapshot("changed")); err != nil {
					t.Fatal(err)
				}
				if e := receive(t, r.events); e.kind != "tmux" || !reflect.DeepEqual(e.tmux, snapshot("changed")) {
					t.Fatal("subsequent snapshot not delivered")
				}
			}
		})
	}
}

func TestSnapshotOrdering(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			for range 40 {
				a, b := net.Pipe()
				serverDone := make(chan error, 1)
				go func() {
					defer b.Close()
					rd, wr := proto.NewReader(b), proto.NewWriter(b)
					reply := func(result any) error {
						m, err := rd.Read()
						if err != nil {
							return err
						}
						raw, err := json.Marshal(result)
						if err != nil {
							return err
						}
						return wr.Write(&proto.Message{ID: m.ID, Result: raw})
					}
					if err := reply(helloResult(true)); err != nil {
						serverDone <- err
						return
					}
					m, err := rd.Read()
					if err != nil {
						serverDone <- err
						return
					}
					old, _ := json.Marshal(snapshot("old"))
					newest, _ := json.Marshal(snapshot("new"))
					response := &proto.Message{ID: m.ID, Result: old}
					notification := &proto.Message{Method: proto.NotifyTmuxChanged, Params: newest}
					messages := []*proto.Message{response, notification}
					if before {
						messages = []*proto.Message{notification, response}
					}
					for _, msg := range messages {
						if err = wr.Write(msg); err != nil {
							serverDone <- err
							return
						}
					}
					io.Copy(io.Discard, b)
					serverDone <- nil
				}()
				r := newRecorder()
				o := r.options()
				o.Dial = func(context.Context) (io.ReadWriteCloser, error) { return a, nil }
				c := Start(testContext(t), nil, o)
				var names []string
				ready, latest := false, false
				for !ready || !latest {
					e := receive(t, r.events)
					if e.kind == "state" && e.state.Kind == Ready {
						ready = true
					}
					if e.kind == "tmux" {
						name := e.tmux.Sessions[0].Name
						names = append(names, name)
						latest = latest || name == "new"
					}
				}
				c.Close()
				if err := receive(t, serverDone); err != nil {
					t.Fatal(err)
				}
				for len(r.events) > 0 {
					if e := <-r.events; e.kind == "tmux" {
						names = append(names, e.tmux.Sessions[0].Name)
					}
				}
				if names[len(names)-1] != "new" || before && len(names) != 1 || r.overlap.Load() {
					t.Fatalf("snapshot delivery order = %v", names)
				}
			}
		})
	}
}

func TestMalformedNotification(t *testing.T) {
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		return helloResult(false), nil
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	c := Start(testContext(t), nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	s := receive(t, f.servers)
	for _, bad := range []any{map[string]any{"sessions": "untrusted-value"}, nil} {
		if err := s.Notify(proto.NotifyTmuxChanged, bad); err != nil {
			t.Fatal(err)
		}
		e := receive(t, r.events)
		if e.kind != "log" || strings.Contains(e.log, "untrusted-value") {
			t.Fatal("malformed notification was delivered or echoed")
		}
	}
	s.Notify("unknown.changed", map[string]any{})
	s.Notify(proto.NotifyTmuxChanged, snapshot("valid"))
	if e := receive(t, r.events); e.kind != "tmux" || e.tmux.Sessions[0].Name != "valid" {
		t.Fatal("valid notification after malformed params was lost")
	}
}

func TestRestartRestoresSubscription(t *testing.T) {
	var hellos, subscriptions atomic.Int32
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			hellos.Add(1)
			return helloResult(true), nil
		}
		subscriptions.Add(1)
		return snapshot("initial"), nil
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	attempts := make(chan int, 4)
	o.Backoff = func(attempt int) time.Duration { attempts <- attempt; return 0 }
	c := Start(testContext(t), nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	receive(t, f.servers).Close()
	events := r.state(t, Ready)
	if len(events) != 4 || events[0].state.Kind != Restarting || events[0].state.Err == nil ||
		events[1].kind != "hello" || events[2].kind != "tmux" {
		t.Fatal("restart did not repeat hello and subscription in order")
	}
	if receive(t, attempts) != 0 || hellos.Load() != 2 || subscriptions.Load() != 2 || f.dials.Load() != 2 {
		t.Fatal("restart count or backoff is incorrect")
	}
}

func TestSetupFailureRestarts(t *testing.T) {
	for _, method := range []string{proto.MethodHello, proto.MethodTmuxSubscribe} {
		t.Run(method, func(t *testing.T) {
			var failed atomic.Bool
			f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
				if req.Method == method && !failed.Swap(true) {
					return nil, proto.Errorf(proto.CodeNotReady, "temporary setup failure")
				}
				if req.Method == proto.MethodHello {
					return helloResult(true), nil
				}
				return snapshot("initial"), nil
			})
			r := newRecorder()
			o := r.options()
			o.Dial = f.dial
			o.Backoff = func(int) time.Duration { return 0 }
			c := Start(testContext(t), nil, o)
			defer func() { c.Close(); f.stopped(t) }()
			events := r.state(t, Ready)
			restarts := 0
			for _, e := range events {
				if e.kind == "state" && e.state.Kind == Restarting {
					restarts++
					assertCode(t, e.state.Err, proto.CodeNotReady)
				}
			}
			if restarts != 1 || f.dials.Load() != 2 {
				t.Fatal("transient setup failure did not restart exactly once")
			}
		})
	}
}

func TestBackoff(t *testing.T) {
	for attempt, seconds := range []int{1, 2, 4, 8, 16, 30, 30, 30} {
		if got := defaultBackoff(attempt); got != time.Duration(seconds)*time.Second {
			t.Errorf("attempt %d: %v", attempt, got)
		}
	}
	if defaultBackoff(1000) != 30*time.Second {
		t.Fatal("large attempt exceeded cap")
	}
}

func TestBackoffReset(t *testing.T) {
	previous := stableAfter
	stableAfter = 20 * time.Millisecond
	defer func() { stableAfter = previous }()
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) { return helloResult(false), nil })
	r := newRecorder()
	o := r.options()
	var dials atomic.Int32
	o.Dial = func(ctx context.Context) (io.ReadWriteCloser, error) {
		switch dials.Add(1) {
		case 1, 2, 4:
			return nil, errors.New("temporary dial failure")
		case 3:
			return f.dial(ctx)
		default:
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	attempts := make(chan int, 8)
	o.Backoff = func(attempt int) time.Duration { attempts <- attempt; return 0 }
	c := Start(testContext(t), nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	if receive(t, attempts) != 0 || receive(t, attempts) != 1 {
		t.Fatal("failed startups did not increase backoff")
	}
	<-time.After(2 * stableAfter)
	receive(t, f.servers).Close()
	if receive(t, attempts) != 0 || receive(t, attempts) != 1 {
		t.Fatal("healthy serve did not reset backoff")
	}
}

func TestProtocolMismatch(t *testing.T) {
	for _, errorResponse := range []bool{true, false} {
		t.Run(fmt.Sprint(errorResponse), func(t *testing.T) {
			f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
				if errorResponse {
					req.CloseAfterReply()
					return nil, proto.Errorf(proto.CodeProtocolMismatch, "sentinel-remote-text").With("expected", float64(2)).With("reason", "sentinel-remote-reason")
				}
				h := helloResult(false)
				h.Protocol++
				return h, nil
			})
			r := newRecorder()
			o := r.options()
			o.Dial = f.dial
			o.Backoff = func(int) time.Duration { t.Error("mismatch retried"); return 0 }
			c := Start(testContext(t), nil, o)
			defer c.Close()
			events := r.state(t, Failed)
			receive(t, c.Done())
			f.stopped(t)
			e, ok := proto.AsError(events[len(events)-1].state.Err)
			if !ok || e.Code != proto.CodeProtocolMismatch || f.dials.Load() != 1 || len(events) != 2 {
				t.Fatal("protocol mismatch did not stop the client")
			}
			if _, ok := c.Hello(); ok {
				t.Fatal("failed client has a ready hello")
			}
			// What serve wrote stays out of OnState; the version it wants stays in.
			if errorResponse && (strings.Contains(e.Error(), "sentinel") || e.Data["expected"] != 2) {
				t.Fatalf("state error = %v %v", e, e.Data)
			}
		})
	}
}

func TestSessionCalls(t *testing.T) {
	newParams := make(chan proto.TmuxNewSessionParams, 4)
	killParams := make(chan proto.TmuxKillSessionParams, 4)
	remoteErr := proto.Errorf(proto.CodeNotFound, "session missing").With("detail", "test")
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodTmuxNewSession:
			var p proto.TmuxNewSessionParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			newParams <- p
			if p.Name == "missing" {
				return nil, remoteErr
			}
			return proto.TmuxNewSessionResult{Name: p.Name}, nil
		case proto.MethodTmuxKillSession:
			var p proto.TmuxKillSessionParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			killParams <- p
			if p.Name == "missing" {
				return nil, remoteErr
			}
			return nil, nil
		}
		return nil, proto.Errorf(proto.CodeUnsupported, "unsupported")
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	p := proto.TmuxNewSessionParams{
		Name: "ph-test-1", CWD: "/home/test/project", Input: "sentinel-input-value",
		Env: map[string]string{"TEST": "sentinel-env-value"}, Options: map[string]string{"status": "off"},
	}
	result, err := c.NewSession(ctx, p)
	if err != nil || result.Name != p.Name || !reflect.DeepEqual(receive(t, newParams), p) {
		t.Fatal("newSession did not preserve params or result")
	}
	p.Input, p.Command = "", []string{"htop", "--help"}
	if _, err := c.NewSession(ctx, p); err != nil || !reflect.DeepEqual(receive(t, newParams), p) {
		t.Fatal("newSession did not preserve command argv")
	}
	if err := c.KillSession(ctx, p.Name); err != nil || receive(t, killParams).Name != p.Name {
		t.Fatal("killSession did not preserve params")
	}
	_, err = c.NewSession(ctx, proto.TmuxNewSessionParams{Name: "missing"})
	if !reflect.DeepEqual(err, remoteErr) {
		t.Fatal("newSession changed the remote error")
	}
	if !reflect.DeepEqual(c.KillSession(ctx, "missing"), remoteErr) {
		t.Fatal("killSession changed the remote error")
	}
	c.Close()
	for len(r.events) > 0 {
		if e := <-r.events; strings.Contains(e.log, "sentinel-") {
			t.Fatal("request value entered logs")
		}
	}
	if _, ok := c.Hello(); ok {
		t.Fatal("closed client has a ready hello")
	}
	_, err = c.NewSession(ctx, p)
	assertCode(t, err, proto.CodeNotReady)
	assertCode(t, c.KillSession(ctx, p.Name), proto.CodeNotReady)
}

func assertCode(t *testing.T, err error, code int) {
	t.Helper()
	if e, ok := proto.AsError(err); !ok || e.Code != code {
		t.Fatalf("error code: got %v, want %d", err, code)
	}
}

func TestShutdown(t *testing.T) {
	for _, phase := range []string{"dial", "hello-write", "hello-read", "subscribe", "ready", "backoff"} {
		for _, cancelContext := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/cancel=%v", phase, cancelContext), func(t *testing.T) {
				ctx, cancel := context.WithCancel(testContext(t))
				defer cancel()
				entered := make(chan struct{}, 1)
				handlerDone := make(chan struct{}, 1)
				f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
					if phase == "hello-read" && req.Method == proto.MethodHello ||
						phase == "subscribe" && req.Method == proto.MethodTmuxSubscribe {
						entered <- struct{}{}
						<-ctx.Done()
						handlerDone <- struct{}{}
						return nil, ctx.Err()
					}
					return helloResult(phase == "subscribe"), nil
				})
				r := newRecorder()
				o := r.options()
				o.Dial = f.dial
				var peer net.Conn
				switch phase {
				case "dial":
					o.Dial = func(ctx context.Context) (io.ReadWriteCloser, error) {
						entered <- struct{}{}
						<-ctx.Done()
						return nil, ctx.Err()
					}
				case "hello-write":
					a, b := net.Pipe()
					peer = b
					defer b.Close()
					o.Dial = func(context.Context) (io.ReadWriteCloser, error) {
						entered <- struct{}{}
						return a, nil
					}
				case "backoff":
					o.Dial = func(context.Context) (io.ReadWriteCloser, error) { return nil, io.EOF }
					o.Backoff = func(int) time.Duration { entered <- struct{}{}; return time.Hour }
				}
				c := Start(ctx, nil, o)
				if phase == "ready" {
					r.state(t, Ready)
				} else {
					receive(t, entered)
					if _, ok := c.Hello(); ok {
						t.Fatal("unready client exposes hello")
					}
					_, err := c.NewSession(ctx, proto.TmuxNewSessionParams{})
					assertCode(t, err, proto.CodeNotReady)
					assertCode(t, c.KillSession(ctx, "test"), proto.CodeNotReady)
				}
				if cancelContext {
					cancel()
				} else {
					go c.Close()
				}
				receive(t, c.Done())
				var wg sync.WaitGroup
				for range 8 {
					wg.Add(1)
					go func() { defer wg.Done(); c.Close() }()
				}
				wg.Wait()
				f.stopped(t)
				if phase == "hello-read" || phase == "subscribe" {
					receive(t, handlerDone)
				}
				if peer != nil {
					if _, err := peer.Write([]byte("x")); err == nil {
						t.Fatal("cancelled hello left stream open")
					}
				}
			})
		}
	}
}

func TestCloseDuringSessionCall(t *testing.T) {
	entered := make(chan struct{})
	handlerDone := make(chan struct{})
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodHello {
			return helloResult(false), nil
		}
		close(entered)
		<-ctx.Done()
		close(handlerDone)
		return nil, ctx.Err()
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	r.state(t, Ready)
	result := make(chan error, 1)
	go func() { result <- c.KillSession(ctx, "test") }()
	receive(t, entered)
	c.Close()
	if err := receive(t, result); !errors.Is(err, proto.ErrClosed) {
		t.Fatalf("in-flight call: %v", err)
	}
	receive(t, handlerDone)
	f.stopped(t)
}

func TestServeCommand(t *testing.T) {
	for _, tc := range []struct {
		o    Options
		want string
	}{
		{Options{HelperPath: "/home/u/phroura"}, "'/home/u/phroura' serve --stdio"},
		{Options{HelperPath: "/home/u's dir/phroura", TmuxSocket: "/tmp/tmux's $(ignored); socket"},
			"'/home/u'\\''s dir/phroura' serve --stdio --tmux-socket '/tmp/tmux'\\''s $(ignored); socket'"},
	} {
		if got := serveCommand(tc.o); got != tc.want {
			t.Fatalf("command = %q, want %q", got, tc.want)
		}
	}
}

// stuckPeer answers hello without tmux, then stops reading: a peer whose
// SSH window is full. Its stream's Close, like an SSH session's whose
// peer never answers the close, does not end a pending read.
func stuckPeer(t *testing.T) (dial func(context.Context) (io.ReadWriteCloser, error), server net.Conn) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	go func() {
		m, err := proto.NewReader(b).Read()
		if err != nil {
			return
		}
		result, _ := json.Marshal(helloResult(false))
		proto.NewWriter(b).Write(&proto.Message{ID: m.ID, Result: result})
	}()
	return func(context.Context) (io.ReadWriteCloser, error) { return stuckStream{a}, nil }, b
}

type stuckStream struct{ net.Conn }

func (stuckStream) Close() error { return nil }

func TestCallCancelledWhileWriteBlocks(t *testing.T) {
	r := newRecorder()
	o := r.options()
	o.Backoff = func(int) time.Duration { return time.Hour }
	var dials atomic.Int32
	dial, _ := stuckPeer(t)
	o.Dial = func(ctx context.Context) (io.ReadWriteCloser, error) {
		if dials.Add(1) > 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return dial(ctx)
	}
	c := Start(testContext(t), nil, o)
	defer c.Close()
	r.state(t, Ready)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- c.KillSession(ctx, strings.Repeat("x", 200)) }()
	if err := receive(t, result); err == nil {
		t.Fatal("blocked call succeeded")
	}
	// The stuck serve is given up, so the client restarts it.
	r.state(t, Restarting)
}

// TestUnqueuedGitCallWithStuckWriteRestarts: an out-of-order git call that
// could not even be written by its deadline means serve stopped reading, so
// the client gives that serve up as for any other call.
func TestUnqueuedGitCallWithStuckWriteRestarts(t *testing.T) {
	for _, method := range []string{proto.MethodGitChanges, proto.MethodGitWorktrees} {
		t.Run(method, func(t *testing.T) {
			r := newRecorder()
			o := r.options()
			o.Backoff = func(int) time.Duration { return time.Hour }
			var dials atomic.Int32
			dial, _ := stuckPeer(t)
			o.Dial = func(ctx context.Context) (io.ReadWriteCloser, error) {
				if dials.Add(1) > 1 {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return dial(ctx)
			}
			c := Start(testContext(t), nil, o)
			defer c.Close()
			r.state(t, Ready)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			result := make(chan error, 1)
			go func() {
				var err error
				if method == proto.MethodGitChanges {
					_, err = c.GitChanges(ctx, proto.GitChangesParams{Repo: "/r"})
				} else {
					_, err = c.GitWorktrees(ctx, proto.GitWorktreesParams{Repo: "/r"})
				}
				result <- err
			}()
			if err := receive(t, result); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("unwritten %s: %v", method, err)
			}
			r.state(t, Restarting)
		})
	}
}

// TestUnqueuedGitCallUndecodableResult: a result that does not decode gives
// a closed-connection error and leaves the caller's result empty.
func TestUnqueuedGitCallUndecodableResult(t *testing.T) {
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodGitChanges:
			return map[string]any{"root": "/r", "files": 42}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	r.state(t, Ready)
	res, err := c.GitChanges(ctx, proto.GitChangesParams{Repo: "/r"})
	if !errors.Is(err, proto.ErrClosed) || res.Root != "" {
		t.Fatalf("undecodable result: %+v, %v", res, err)
	}
	c.Close()
	f.stopped(t)
}

func TestCloseWithUnresponsivePeer(t *testing.T) {
	r := newRecorder()
	o := r.options()
	dial, server := stuckPeer(t)
	o.Dial = dial
	c := Start(testContext(t), nil, o)
	r.state(t, Ready)
	closed := make(chan struct{})
	go func() { c.Close(); close(closed) }()
	receive(t, closed)
	// The retired reader still gets messages; none reaches a callback.
	w := proto.NewWriter(server)
	params, _ := json.Marshal(snapshot("late"))
	for range 2 {
		if err := w.Write(&proto.Message{Method: proto.NotifyTmuxChanged, Params: params}); err != nil {
			t.Fatal(err)
		}
	}
	for len(r.events) > 0 {
		if e := <-r.events; e.kind == "tmux" || e.kind == "log" {
			t.Fatalf("callback after Close: %+v", e)
		}
	}
}

func TestLingeringCap(t *testing.T) {
	r := newRecorder()
	o := r.options()
	o.Backoff = func(int) time.Duration { return 0 }
	servers := make(chan net.Conn, 8)
	var dials atomic.Int32
	o.Dial = func(ctx context.Context) (io.ReadWriteCloser, error) {
		dials.Add(1)
		dial, server := stuckPeer(t)
		servers <- server
		return dial(ctx)
	}
	c := Start(testContext(t), nil, o)
	defer c.Close()
	// Each serve is given up by a call without an answer; its reader
	// lingers, as with a peer that ignores the close.
	for range maxLingering {
		r.state(t, Ready)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		if err := c.KillSession(ctx, strings.Repeat("x", 200)); err == nil {
			t.Fatal("unanswered call succeeded")
		}
		cancel()
		r.state(t, Restarting)
	}
	time.Sleep(100 * time.Millisecond)
	if got := dials.Load(); got != maxLingering {
		t.Fatalf("restarted past the cap: %d dials", got)
	}
	// One lingering reader ends: the client starts serve again.
	(<-servers).Close()
	r.state(t, Ready)
	if got := dials.Load(); got != maxLingering+1 {
		t.Fatalf("dials = %d after a reader ended", got)
	}
}

func TestLaunchSet(t *testing.T) {
	params := make(chan proto.LaunchSetParams, 2)
	remoteErr := proto.Errorf(proto.CodeInternalError, "private server detail")
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodLaunchSet:
			var p proto.LaunchSetParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			params <- p
			if len(p.Agents) == 0 {
				return nil, remoteErr
			}
			return proto.LaunchSetResult{Changed: true}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown")
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	defer func() { c.Close(); f.stopped(t) }()
	r.state(t, Ready)
	launch, _ := proto.DefaultLaunch(proto.AgentClaude)
	launch.Command = "launch-command-sentinel"
	p := proto.LaunchSetParams{Agents: []proto.LaunchConfig{launch}, Order: []string{launch.Kind}}
	result, err := c.LaunchSet(ctx, p)
	if err != nil || !result.Changed || !reflect.DeepEqual(receive(t, params), p) {
		t.Fatal("launch.set changed params or result")
	}
	_, err = c.LaunchSet(ctx, proto.LaunchSetParams{Agents: []proto.LaunchConfig{}})
	receive(t, params)
	if !reflect.DeepEqual(err, remoteErr) {
		t.Fatal("launch.set changed remote error")
	}
	c.Close()
	_, err = c.LaunchSet(ctx, p)
	assertCode(t, err, proto.CodeNotReady)
	for len(r.events) > 0 {
		if e := <-r.events; strings.Contains(e.log, "sentinel") || strings.Contains(e.log, "private server detail") {
			t.Fatal("launch.set leaked command or error text")
		}
	}
}

func TestLaunchSetAfterHelloBeforeSubscriptionsReady(t *testing.T) {
	subscribed, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(true), nil
		case proto.MethodTmuxSubscribe:
			close(subscribed)
			<-release
			return snapshot("one"), nil
		case proto.MethodLaunchSet:
			return proto.LaunchSetResult{Changed: true}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown")
	})
	ctx := testContext(t)
	c := Start(ctx, nil, Options{Dial: f.dial})
	defer func() { unblock(); c.Close(); f.stopped(t) }()
	receive(t, subscribed)
	if _, ready := c.Hello(); ready {
		t.Fatal("subscriptions unexpectedly ready")
	}
	done := make(chan error, 1)
	go func() { _, err := c.LaunchSet(ctx, proto.LaunchSetParams{Agents: []proto.LaunchConfig{}}); done <- err }()
	// serve handles requests serially: a permitted launch waits behind subscribe.
	select {
	case err := <-done:
		t.Fatalf("launch before subscription returned early: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	unblock()
	if err := receive(t, done); err != nil {
		t.Fatalf("launch after hello: %v", err)
	}
}

func TestLaunchStart(t *testing.T) {
	type launchCall struct {
		method string
		params proto.LaunchStartParams
	}
	calls := make(chan launchCall, 2)
	subscribed, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	want := proto.LaunchStartResult{Name: "ph-repo-2"}
	f := newFake(func(_ context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(true), nil
		case proto.MethodTmuxSubscribe:
			close(subscribed)
			<-release
			return snapshot("one"), nil
		default:
			call := launchCall{method: req.Method}
			err := req.Decode(&call.params)
			calls <- call
			if err != nil {
				return nil, err
			}
			return want, nil
		}
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	defer func() { unblock(); c.Close(); f.stopped(t) }()
	receive(t, subscribed)

	p := proto.LaunchStartParams{Agent: proto.AgentClaude, CWD: "~/repo",
		Role: proto.RoleCoordinator, Resume: "conversation-id", Cols: 120, Rows: 36}
	_, err := c.LaunchStart(ctx, p)
	assertCode(t, err, proto.CodeNotReady)
	unblock()
	r.state(t, Ready)

	invalid := p
	invalid.Agent = proto.AgentCodex
	_, err = c.LaunchStart(ctx, invalid)
	assertCode(t, err, proto.CodeInvalidParams)
	select {
	case sent := <-calls:
		t.Fatalf("launch.start sent an unexpected request: %+v", sent)
	default:
	}

	result, err := c.LaunchStart(ctx, p)
	if err != nil || result != want {
		t.Fatalf("launch.start result = %+v, error = %v, want %+v", result, err, want)
	}
	if got, want := receive(t, calls), (launchCall{method: proto.MethodLaunchStart, params: p}); got != want {
		t.Fatalf("sent %+v, want %+v", got, want)
	}
}

// TestOutOfOrderGitTimeoutKeepsServe: serve answers git.changes and
// git.worktrees out of order (§6.8), so one that times out only gives its
// answer up: the connection stays open, calls after it go on, the late
// answer is dropped, and serve is not restarted.
func TestOutOfOrderGitTimeoutKeepsServe(t *testing.T) {
	for _, method := range []string{proto.MethodGitChanges, proto.MethodGitWorktrees} {
		t.Run(method, func(t *testing.T) {
			release := make(chan struct{})
			answered := make(chan struct{}, 2)
			f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
				switch req.Method {
				case proto.MethodHello:
					return helloResult(false), nil
				case proto.MethodTmuxKillSession:
					return struct{}{}, nil
				case method:
					reply := req.Defer()
					go func() {
						<-release
						if method == proto.MethodGitChanges {
							reply(proto.GitChangesResult{Root: "/r", Files: []proto.GitChange{}}, nil)
						} else {
							reply(proto.GitWorktreesResult{Current: "/r", Worktrees: []proto.GitWorktree{}}, nil)
						}
						answered <- struct{}{}
					}()
					return nil, nil
				}
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
			})
			r := newRecorder()
			o := r.options()
			o.Dial = f.dial
			ctx := testContext(t)
			c := Start(ctx, nil, o)
			r.state(t, Ready)
			ask := func(ctx context.Context) (string, error) {
				if method == proto.MethodGitChanges {
					res, err := c.GitChanges(ctx, proto.GitChangesParams{Repo: "/r"})
					return res.Root, err
				}
				res, err := c.GitWorktrees(ctx, proto.GitWorktreesParams{Repo: "/r"})
				return res.Current, err
			}
			short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()
			if _, err := ask(short); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("unanswered %s: %v", method, err)
			}
			if _, ready := c.Hello(); !ready {
				t.Fatalf("%s timing out closed the connection", method)
			}
			if err := c.KillSession(ctx, "ph-a-1"); err != nil {
				t.Fatalf("call after the given-up %s: %v", method, err)
			}
			close(release)
			receive(t, answered)
			if got, err := ask(ctx); err != nil || got != "/r" {
				t.Fatalf("%s after the late answer: %q, %v", method, got, err)
			}
			receive(t, answered)
			if dials := f.dials.Load(); dials != 1 {
				t.Fatalf("serve was restarted: %d dials", dials)
			}
			c.Close()
			f.stopped(t)
		})
	}
}

// TestNoteInputTimeoutKeepsServe: a report queued behind a long call gives up
// at its timeout without closing the connection, so the call ahead of it
// finishes and serve is not restarted (§6.31).
func TestNoteInputTimeoutKeepsServe(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	notes := make(chan string, 2)
	f := newFake(func(ctx context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return helloResult(false), nil
		case proto.MethodTmuxKillSession:
			entered <- struct{}{}
			<-release
			return struct{}{}, nil
		case proto.MethodTmuxNoteInput:
			var p proto.TmuxNoteInputParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			notes <- p.Session
			return proto.TmuxNoteInputResult{}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	})
	r := newRecorder()
	o := r.options()
	o.Dial = f.dial
	ctx := testContext(t)
	c := Start(ctx, nil, o)
	r.state(t, Ready)
	killed := make(chan error, 1)
	go func() { killed <- c.KillSession(ctx, "ph-a-1") }()
	receive(t, entered)
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := c.TmuxNoteInput(short, proto.TmuxNoteInputParams{Session: "ph-b-1"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("report queued behind a long call: %v", err)
	}
	close(release)
	if err := receive(t, killed); err != nil {
		t.Fatalf("the call ahead of the report failed: %v", err)
	}
	if got := receive(t, notes); got != "ph-b-1" {
		t.Fatalf("given-up report reached serve as %q", got)
	}
	if err := c.TmuxNoteInput(ctx, proto.TmuxNoteInputParams{Session: "ph-b-1"}); err != nil {
		t.Fatalf("report after the long call: %v", err)
	}
	receive(t, notes)
	if dials := f.dials.Load(); dials != 1 {
		t.Fatalf("serve was restarted: %d dials", dials)
	}
	c.Close()
	f.stopped(t)
}
