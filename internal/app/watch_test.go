package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// fileServe exercises real channel B framing and callbacks, without SSH.
type fileServe struct {
	helloGate, watchGate, pathGate <-chan struct{}
	watchStarted, pathStarted      chan struct{}
	watches, unwatches, dials      atomic.Int32
	pathParams                     chan proto.PathResolveParams
	result                         proto.PathResolveResult
	watchError                     error
	mu                             sync.Mutex
	server                         *proto.Conn
	watchFailFirst                 bool
	watchFirstError                error
	watchGateAfter                 int32
	watchCapacity, activeWatches   atomic.Int32
}

func (f *fileServe) dial(context.Context) (io.ReadWriteCloser, error) {
	cc, peer := net.Pipe()
	f.dials.Add(1)
	srv := proto.NewConn(peer, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, r *proto.Request) (any, error) {
		switch r.Method {
		case proto.MethodHello:
			if f.helloGate != nil {
				<-f.helloGate
			}
			return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: true}, Git: proto.Tool{Available: true}}, nil
		case proto.MethodTmuxSubscribe:
			return proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}, nil
		case proto.MethodPortsSubscribe:
			return proto.PortsSnapshot{Ports: []proto.Port{}}, nil
		case proto.MethodSessionsList:
			return proto.SessionsListResult{Sessions: []proto.AgentSession{}}, nil
		case proto.MethodFSWatch:
			var p proto.FSWatchParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			if p.Recursive == nil || *p.Recursive {
				return nil, proto.Errorf(proto.CodeInvalidParams, "must be shallow")
			}
			n := f.watches.Add(1)
			if f.watchStarted != nil {
				f.watchStarted <- struct{}{}
			}
			if f.watchGate != nil && n > f.watchGateAfter {
				<-f.watchGate
			}
			if f.watchFailFirst && n == 1 {
				return nil, proto.Errorf(proto.CodeInternalError, "temporary failure")
			}
			if f.watchFirstError != nil && n == 1 {
				return nil, f.watchFirstError
			}
			if f.watchError != nil {
				return nil, f.watchError
			}
			if capacity := f.watchCapacity.Load(); capacity > 0 {
				if f.activeWatches.Load() >= capacity {
					return nil, proto.Errorf(proto.CodeTooLarge, "watch limit reached")
				}
				f.activeWatches.Add(1)
			}
			return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", n), Mode: "inotify"}, nil
		case proto.MethodFSUnwatch:
			f.unwatches.Add(1)
			if f.watchCapacity.Load() > 0 {
				f.activeWatches.Add(-1)
			}
			return struct{}{}, nil
		case proto.MethodPathResolve:
			var p proto.PathResolveParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			if f.pathParams != nil {
				f.pathParams <- p
			}
			if f.pathStarted != nil {
				f.pathStarted <- struct{}{}
			}
			if f.pathGate != nil {
				<-f.pathGate
			}
			return f.result, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
	}})
	f.mu.Lock()
	f.server = srv
	f.mu.Unlock()
	go srv.Run()
	return cc, nil
}
func (f *fileServe) notify(t *testing.T, e proto.FSChangedParams) {
	t.Helper()
	f.mu.Lock()
	s := f.server
	f.mu.Unlock()
	if err := s.Notify(proto.NotifyFSChanged, e); err != nil {
		t.Fatal(err)
	}
}
func startFileServe(a *App, c *connection, f *fileServe) {
	a.o.ServeDial = f.dial
	a.startServe(c, "/helper")
}
func readyFileServe(t *testing.T, p *fakePlatform, c *connection) {
	t.Helper()
	until(t, p.drain, func() bool { _, ok := c.serveClient().Hello(); return ok && c.watchEpoch > 0 })
	p.drain()
}

func TestWatchSharedAndInFlightStop(t *testing.T) {
	for _, inFlight := range []bool{false, true} {
		t.Run(fmt.Sprint(inFlight), func(t *testing.T) {
			a, p, c := fileApp(t, &fileServer{})
			gate := make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(gate) }) }
			defer release()
			f := &fileServe{watchStarted: make(chan struct{}, 4)}
			if inFlight {
				f.watchGate = gate
			}
			startFileServe(a, c, f)
			readyFileServe(t, p, c)
			calls := 0
			stop1 := a.watchDir(c, "/dir", func(chanb.FSEvent) { calls++ })
			stop2 := a.watchDir(c, "/dir", func(chanb.FSEvent) { calls++ })
			until(t, p.drain, func() bool { return f.watches.Load() == 1 })
			stop1()
			stop1()
			if f.unwatches.Load() != 0 {
				t.Fatal("unwatched with a remaining subscriber")
			}
			if inFlight {
				stop2()
				release()
			}
			if !inFlight {
				until(t, p.drain, func() bool { return c.watches["/dir"].id != "" })
				f.notify(t, proto.FSChangedParams{WatchID: "w_1", Paths: []string{"a"}})
				until(t, p.drain, func() bool { return calls == 1 })
				stop2()
			}
			until(t, p.drain, func() bool { return f.unwatches.Load() == 1 })
			if len(c.watches) != 0 || f.watches.Load() != 1 || f.dials.Load() != 1 {
				t.Fatal("sharing or in-flight cleanup failed")
			}
			if _, ready := c.serveClient().Hello(); !ready {
				t.Fatal("stop canceled serve")
			}
		})
	}
}

func TestWatchReadyAndEarlyDelivery(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	var events []chanb.FSEvent
	stop := a.watchDir(c, "/dir", func(e chanb.FSEvent) { events = append(events, e) })
	defer stop()
	f := &fileServe{}
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	until(t, p.drain, func() bool { return c.watches["/dir"].id != "" })
	if f.watches.Load() != 1 {
		t.Fatal("Ready did not build deferred watch")
	}
	w := c.watches["/dir"]
	// Simulate OnFS overtaking the UI post that installs a Watch result.
	id := w.id
	w.id = ""
	w.pending = true
	a.dispatchFS(c, chanb.FSEvent{Watch: id, Paths: []string{"early"}, Ended: true})
	w.id = id
	w.pending = false
	e := c.watchEarly[id]
	delete(c.watchEarly, id)
	a.dispatchFS(c, e)
	if len(events) != 1 || !events[0].Overflow || !events[0].Ended || c.watches["/dir"] != nil {
		t.Fatal("early ended event was lost")
	}
}

func TestWatchPermanentFailure(t *testing.T) {
	for _, code := range []int{proto.CodeNotFound, proto.CodeInvalidParams, proto.CodeUnsupported, proto.CodeMethodNotFound} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			a, p, c := fileApp(t, &fileServer{})
			f := &fileServe{watchError: proto.Errorf(code, "UNTRUSTED REMOTE MESSAGE")}
			startFileServe(a, c, f)
			readyFileServe(t, p, c)
			stop := a.watchDir(c, "/dir", func(chanb.FSEvent) {})
			defer stop()
			w := c.watches["/dir"]
			until(t, p.drain, func() bool { return w.failed })
			a.startWatch(c, w)
			a.retryWaitingWatches(c)
			if f.watches.Load() != 1 {
				t.Fatal("permanent failure retried before Ready")
			}
			a.watchesReady(c)
			until(t, p.drain, func() bool { return f.watches.Load() == 2 && w.failed })
			if len(w.subscribers) != 1 {
				t.Fatal("failure removed subscriber")
			}
		})
	}
}

func TestFileWatchReconnect(t *testing.T) {
	for _, change := range []string{"unchanged", "mtime", "size"} {
		t.Run(change, func(t *testing.T) {
			server := &fileServer{data: map[string][]byte{"/a": []byte("ok")}}
			a, p, c := fileApp(t, server)
			f := &fileServe{}
			startFileServe(a, c, f)
			readyFileServe(t, p, c)
			a.openFile("one", "/a", 0, true)
			tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
			until(t, p.drain, func() bool { return tab.file.Code != nil && c.watches["/"].id != "" })
			if !tab.file.CanDiff {
				t.Fatal("hello git capability missing")
			}
			a.retire(c)
			switch change {
			case "mtime":
				server.mtimeDelta.Store(1)
			case "size":
				server.sizeDelta.Store(1)
			}
			ctx, cancel := context.WithCancel(a.ctx)
			replacement := &connection{ctx: ctx, cancel: cancel, files: fileClient(t, server)}
			a.current = replacement
			a.connections = append(a.connections, replacement)
			next := &fileServe{}
			startFileServe(a, replacement, next)
			readyFileServe(t, p, replacement)
			until(t, p.drain, func() bool { return tab.connection == replacement && replacement.watches["/"].id != "" })
			a.workers.Wait()
			p.drain()
			if len(c.watches) != 0 || next.watches.Load() != 1 {
				t.Fatal("connection watch state leaked or was not rebuilt")
			}
			want := view.FileUnchanged
			if change != "unchanged" {
				want = view.FileChanged
			}
			if tab.file.Change != want || (change == "unchanged" && !tab.file.ChangedAt.IsZero()) {
				t.Fatalf("reconnect change=%v, want %v", tab.file.Change, want)
			}
		})
	}
}

func TestWatchBeforeHello(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	f := &fileServe{helloGate: gate}
	startFileServe(a, c, f)
	stop := a.watchDir(c, "/dir", func(chanb.FSEvent) {})
	defer stop()
	if c.watches["/dir"].pending || f.watches.Load() != 0 {
		t.Fatal("watch started before Ready")
	}
	release()
	readyFileServe(t, p, c)
	until(t, p.drain, func() bool { return c.watches["/dir"].id != "" })
	if f.watches.Load() != 1 {
		t.Fatal("Ready did not start deferred watch")
	}
}

func TestWatchInFlightResubscribe(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	f := &fileServe{watchGate: gate}
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	stop := a.watchDir(c, "/dir/.", func(chanb.FSEvent) {})
	until(t, p.drain, func() bool { return f.watches.Load() == 1 })
	stop()
	replacement := a.watchDir(c, "/dir", func(chanb.FSEvent) {})
	release()
	until(t, p.drain, func() bool { return c.watches["/dir"].id != "" })
	if f.watches.Load() != 1 || f.unwatches.Load() != 0 {
		t.Fatal("in-flight resubscribe duplicated a directory watch")
	}
	replacement()
	until(t, p.drain, func() bool { return f.unwatches.Load() == 1 })
}

func TestWatchReadyOvertakesFailure(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	f := &fileServe{watchGate: gate, watchFailFirst: true}
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	stop := a.watchDir(c, "/dir", func(chanb.FSEvent) {})
	defer stop()
	until(t, p.drain, func() bool { return f.watches.Load() == 1 })
	// The UI processes a new Ready while the old Watch's failure is pending.
	a.watchesReady(c)
	release()
	until(t, p.drain, func() bool { return c.watches["/dir"].id != "" })
	if f.watches.Load() != 2 {
		t.Fatal("Ready was lost behind an in-flight Watch failure")
	}
}

func TestWatchCapacityRetry(t *testing.T) {
	for _, release := range []string{"unwatch", "ended", "ready"} {
		t.Run(release, func(t *testing.T) {
			a, p, c := fileApp(t, &fileServer{})
			f := &fileServe{}
			f.watchCapacity.Store(1)
			startFileServe(a, c, f)
			readyFileServe(t, p, c)
			stop := a.watchDir(c, "/first", func(chanb.FSEvent) {})
			until(t, p.drain, func() bool { return c.watches["/first"].id != "" })
			firstID := c.watches["/first"].id
			a.watchDir(c, "/waiting", func(chanb.FSEvent) {})
			w := c.watches["/waiting"]
			until(t, p.drain, func() bool { return w.waiting })
			stopGone := a.watchDir(c, "/gone", func(chanb.FSEvent) {})
			until(t, p.drain, func() bool { return c.watches["/gone"].waiting })
			stopGone()
			if w.failed || f.watches.Load() != 3 {
				t.Fatal("capacity failure was permanent or retried without a release")
			}
			switch release {
			case "unwatch":
				stop()
			case "ended":
				f.activeWatches.Store(0)
				a.dispatchFS(c, chanb.FSEvent{Watch: firstID, Ended: true})
			case "ready":
				f.watchCapacity.Store(2)
				a.watchesReady(c)
			}
			until(t, p.drain, func() bool { return w.id != "" })
			if w.waiting || w.failed || f.watches.Load() != 4 || c.watches["/gone"] != nil {
				t.Fatal("capacity release did not retry only live subscribers")
			}
		})
	}
}

func TestWatchReadyOvertakesPermanentFailure(t *testing.T) {
	for _, code := range []int{proto.CodeTooLarge, proto.CodeNotFound} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			a, p, c := fileApp(t, &fileServer{})
			gate := make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(gate) }) }
			defer release()
			f := &fileServe{watchGate: gate, watchFirstError: proto.Errorf(code, "first failure")}
			startFileServe(a, c, f)
			readyFileServe(t, p, c)
			a.watchDir(c, "/dir", func(chanb.FSEvent) {})
			until(t, p.drain, func() bool { return f.watches.Load() == 1 })
			a.watchesReady(c)
			release()
			until(t, p.drain, func() bool { return c.watches["/dir"].id != "" })
			if f.watches.Load() != 2 {
				t.Fatal("Ready was lost behind queued failure")
			}
		})
	}
}

func TestWatchRetiredEventsCannotFillEarlyCache(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	f := &fileServe{watchGate: gate, watchGateAfter: 40}
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	var retired []string
	for i := range 40 {
		dir := fmt.Sprintf("/old/%d", i)
		stop := a.watchDir(c, dir, func(e chanb.FSEvent) {
			if !e.Ended {
				t.Error("retired callback ran")
			}
		})
		until(t, p.drain, func() bool { return c.watches[dir].id != "" })
		retired = append(retired, c.watches[dir].id)
		if i%2 == 0 {
			stop()
		} else {
			a.dispatchFS(c, chanb.FSEvent{Watch: retired[i], Ended: true})
		}
	}
	var events []chanb.FSEvent
	a.watchDir(c, "/pending", func(e chanb.FSEvent) { events = append(events, e) })
	until(t, p.drain, func() bool { return f.watches.Load() == 41 })
	for _, id := range retired {
		a.dispatchFS(c, chanb.FSEvent{Watch: id, Paths: []string{"late"}})
	}
	a.dispatchFS(c, chanb.FSEvent{Watch: "orphan", Overflow: true})
	a.dispatchFS(c, chanb.FSEvent{Watch: "fs_41", Ended: true})
	release()
	until(t, p.drain, func() bool { return len(events) == 1 })
	if !events[0].Ended || !events[0].Overflow || c.watches["/pending"] != nil {
		t.Fatal("genuine early Ended was lost behind retired events")
	}
	for _, e := range c.watchEarly {
		if e.Watch != "" {
			t.Fatal("orphan event remained after the last pending Watch completed")
		}
	}
	a.retire(c)
	if c.watchEarly != nil {
		t.Fatal("retirement retained cached events or retired IDs")
	}
}

func TestWatchSlotReleaseOvertakesCapacityFailure(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	f := &fileServe{}
	f.watchCapacity.Store(1)
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	stop := a.watchDir(c, "/first", func(chanb.FSEvent) {})
	until(t, p.drain, func() bool { return c.watches["/first"].id != "" })
	a.watchDir(c, "/waiting", func(chanb.FSEvent) {})
	failure := holdBrowsePosts(a, p)
	stop()
	until(t, p.drain, func() bool { return f.unwatches.Load() == 1 })
	a.workers.Wait()
	p.drain()
	for _, post := range failure {
		post()
	}
	until(t, p.drain, func() bool { return c.watches["/waiting"].id != "" })
	if f.watches.Load() != 3 {
		t.Fatal("slot release was lost behind queued capacity failure")
	}
}

func TestWatchEndedExistingConsumersResubscribe(t *testing.T) {
	for _, kind := range []string{"file", "browse"} {
		t.Run(kind, func(t *testing.T) {
			server := &browseServer{dirs: map[string]fileTestList{"/project": {}}, fileServer: fileServer{data: map[string][]byte{"/project/a": []byte("ok")}}}
			a, p, c := browseApp(t, server)
			serve := &fileServe{}
			startFileServe(a, c, serve)
			readyFileServe(t, p, c)
			if kind == "file" {
				a.openFile("one", "/project/a", 0, true)
			} else {
				a.openBrowse("one", "/project", "")
			}
			until(t, p.drain, func() bool { return c.watches["/project"].id != "" })
			a.workers.Wait()
			p.drain()
			right := a.rightPane("one")
			chosen := right.Chosen
			right.Inbox, a.m.Panes.RightHidden = true, true
			serve.notify(t, proto.FSChangedParams{WatchID: "w_1", Paths: []string{}, Ended: true})
			until(t, p.drain, func() bool {
				return serve.watches.Load() == 2 && c.watches["/project"] != nil && c.watches["/project"].id != ""
			})
			if right.Chosen != chosen || !right.Inbox || !a.m.Panes.RightHidden || len(right.Tabs) != 1 {
				t.Fatal("automatic resubscribe changed tabs or layout")
			}
		})
	}
}
