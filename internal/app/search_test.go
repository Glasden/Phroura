package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestSearchEndingKey(t *testing.T) {
	for _, tc := range []struct {
		mods ui.Modifiers
		key  ui.Key
		want bool
	}{
		{0, ui.KeyUnknown, false}, {ui.Shift, ui.KeyUnknown, false}, {ui.Alt, ui.KeyUnknown, false}, {ui.Super, ui.KeyUnknown, false},
		{0, ui.KeyA, true}, {0, ui.KeyEscape, true}, {0, ui.KeyEnter, true}, {0, ui.KeyUp, true}, {ui.Shift, ui.KeyA, true}, {ui.Alt, ui.KeyA, true},
		{ui.Ctrl, ui.KeyC, false}, {ui.Ctrl, ui.KeyV, false}, {ui.Ctrl | ui.Shift, ui.KeyA, false}, {ui.Ctrl, ui.KeyEqual, false}, {ui.Ctrl, ui.KeyMinus, false}, {ui.Ctrl, ui.Key0, false}, {ui.Ctrl, ui.KeyB, false},
	} {
		t.Run(fmt.Sprintf("%d/%d", tc.mods, tc.key), func(t *testing.T) {
			if got := searchEndingKey(tc.mods, tc.key); got != tc.want {
				t.Fatalf("ending %v", got)
			}
		})
	}
}

type searchServer struct {
	mu     sync.Mutex
	calls  []proto.TmuxSearchParams
	handle func(context.Context, proto.TmuxSearchParams) (proto.TmuxSearchResult, error)
}

func (s *searchServer) sent() []proto.TmuxSearchParams {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]proto.TmuxSearchParams(nil), s.calls...)
}
func (s *searchServer) dial(context.Context) (io.ReadWriteCloser, error) {
	client, server := net.Pipe()
	conn := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello, Handler: func(ctx context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: true}}, nil
		case proto.MethodTmuxSubscribe:
			return proto.TmuxSnapshot{}, nil
		case proto.MethodTmuxSearch:
			var p proto.TmuxSearchParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			s.mu.Lock()
			s.calls = append(s.calls, p)
			s.mu.Unlock()
			if s.handle != nil {
				return s.handle(ctx, p)
			}
			return proto.TmuxSearchResult{Active: true, Found: true, Total: 12, Selected: 1}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	}})
	go conn.Run()
	return client, nil
}

type searchFixture struct {
	*harness
	c      *connection
	tab    *terminalTab
	server *searchServer
	plugin []string
}

func newSearchFixture(t *testing.T, server *searchServer) *searchFixture {
	t.Helper()
	h := newHarness(t)
	c := permissionConnection(t, h)
	tab := &terminalTab{connection: c, term: &terminal.Terminal{}, id: "t_search"}
	h.a.terminals["one"] = tab
	h.a.m.Shown = "one"
	h.a.m.Search = view.TermSearch{Open: true, Session: "one"}
	f := &searchFixture{harness: h, c: c, tab: tab, server: server}
	h.a.searchText = func(_ *terminal.Terminal, text string) { f.plugin = append(f.plugin, "find:"+text) }
	h.a.searchNext = func(*terminal.Terminal) { f.plugin = append(f.plugin, "next") }
	h.a.searchPrevious = func(*terminal.Terminal) { f.plugin = append(f.plugin, "previous") }
	h.a.searchEnd = func(*terminal.Terminal) { f.plugin = append(f.plugin, "end") }
	if server != nil {
		c.serve = chanb.Start(c.ctx, nil, chanb.Options{Dial: server.dial})
		t.Cleanup(func() { c.cancel(); _ = c.serve.Close() })
		until(t, h.p.drain, func() bool { _, ready := c.serve.Hello(); return ready })
	}
	return f
}
func (f *searchFixture) action(kind view.ActionKind, text string) {
	f.a.m.Search.Text = text
	f.a.do(view.Action{Kind: kind, Session: "one", Name: text})
}
func (f *searchFixture) fire() {
	for _, tm := range f.timers {
		if tm.d == 120*time.Millisecond && !tm.stopped {
			tm.stopped = true
			tm.fn()
		}
	}
}
func (f *searchFixture) idle(t *testing.T) {
	t.Helper()
	until(t, f.p.drain, func() bool { return !f.a.searchBusy && len(f.a.searchQueue) == 0 })
}
func searchOps(calls []proto.TmuxSearchParams) []string {
	var ops []string
	for _, c := range calls {
		ops = append(ops, c.Action)
	}
	return ops
}

func TestSearchDebounceAndResults(t *testing.T) {
	f := newSearchFixture(t, &searchServer{})
	f.action(view.DoSearchText, "e")
	f.action(view.DoSearchText, "er")
	f.action(view.DoSearchText, "error")
	if len(f.server.sent()) != 0 {
		t.Fatal("find before debounce")
	}
	// An already posted, canceled callback must also be harmless.
	f.timers[0].fn()
	f.fire()
	f.idle(t)
	if got := f.server.sent(); len(got) != 1 || got[0].Text != "error" {
		t.Fatal(got)
	}
	s := f.a.m.Search
	if s.Screen || s.Searched != "error" || s.Total != 12 || s.Selected != 1 {
		t.Fatalf("search %+v", s)
	}
	f.action(view.DoSearchPrevious, "error")
	f.idle(t)
	if !reflect.DeepEqual(searchOps(f.server.sent()), []string{"find", "previous"}) {
		t.Fatal(f.server.sent())
	}
}

func TestSearchNextFlushesDebounceAndSerializes(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	s := &searchServer{handle: func(ctx context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		if p.Action == proto.TmuxSearchFind {
			select {
			case <-release:
			case <-ctx.Done():
				return proto.TmuxSearchResult{}, ctx.Err()
			}
		}
		return proto.TmuxSearchResult{Active: true, Found: true, Total: 3, Selected: 2}, nil
	}}
	f := newSearchFixture(t, s)
	f.action(view.DoSearchText, "x")
	f.action(view.DoSearchNext, "x")
	until(t, f.p.drain, func() bool { return len(s.sent()) == 1 })
	f.action(view.DoSearchPrevious, "x")
	if got := searchOps(s.sent()); !reflect.DeepEqual(got, []string{"find"}) {
		t.Fatal(got)
	}
	release <- struct{}{}
	f.idle(t)
	if got := searchOps(s.sent()); !reflect.DeepEqual(got, []string{"find", "next", "previous"}) {
		t.Fatal(got)
	}
	if f.a.m.Search.Total != 3 || f.a.m.Search.Selected != 2 {
		t.Fatal(f.a.m.Search)
	}
}

func TestSearchEndClearsQueueAndStaleResults(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	s := &searchServer{handle: func(ctx context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		if p.Action == proto.TmuxSearchFind {
			select {
			case <-release:
			case <-ctx.Done():
				return proto.TmuxSearchResult{}, ctx.Err()
			}
		}
		return proto.TmuxSearchResult{Active: true, Found: true, Total: 99, Selected: 1}, nil
	}}
	f := newSearchFixture(t, s)
	f.action(view.DoSearchText, "old")
	f.fire()
	until(t, f.p.drain, func() bool { return len(s.sent()) == 1 })
	f.action(view.DoSearchNext, "old")
	f.action(view.DoSearchPrevious, "old")
	f.action(view.DoSearchEnd, "old")
	release <- struct{}{}
	f.idle(t)
	if got := searchOps(s.sent()); !reflect.DeepEqual(got, []string{"find", "end"}) {
		t.Fatal(got)
	}
	if f.a.m.Search.Searched != "" || f.a.m.Search.Total != 0 || f.a.search.mode != searchNone {
		t.Fatal(f.a.m.Search)
	}
}

func TestSearchQueuedFindCoalescesAndIgnoresOldText(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	s := &searchServer{handle: func(ctx context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		if p.Text == "old" {
			select {
			case <-release:
			case <-ctx.Done():
				return proto.TmuxSearchResult{}, ctx.Err()
			}
		}
		return proto.TmuxSearchResult{Active: true, Found: true, Total: 4, Selected: 1}, nil
	}}
	f := newSearchFixture(t, s)
	f.action(view.DoSearchText, "old")
	f.fire()
	until(t, f.p.drain, func() bool { return len(s.sent()) == 1 })
	f.action(view.DoSearchText, "new")
	f.fire()
	f.action(view.DoSearchText, "newest")
	f.fire()
	if len(f.a.searchQueue) != 1 || f.a.searchQueue[0].params.Text != "newest" {
		t.Fatal(f.a.searchQueue)
	}
	release <- struct{}{}
	f.idle(t)
	calls := s.sent()
	if len(calls) != 2 || calls[1].Text != "newest" || f.a.m.Search.Searched != "newest" {
		t.Fatal(calls, f.a.m.Search)
	}
}

func TestSearchFallbackAndPluginCallbacks(t *testing.T) {
	for _, mode := range []string{"unavailable", "plain", "unsupported", "failed"} {
		t.Run(mode, func(t *testing.T) {
			var server *searchServer
			if mode == "unsupported" || mode == "failed" {
				server = &searchServer{handle: func(context.Context, proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
					code := proto.CodeUnsupported
					if mode == "failed" {
						code = proto.CodeInternalError
					}
					return proto.TmuxSearchResult{}, proto.Errorf(code, "fixed failure")
				}}
			}
			f := newSearchFixture(t, server)
			f.a.plainShell = mode == "plain"
			f.action(view.DoSearchText, "needle")
			f.fire()
			f.idle(t)
			if !reflect.DeepEqual(f.plugin, []string{"find:needle"}) || f.a.search.mode != searchPlugin || f.a.m.Search.Screen != (mode != "plain") {
				t.Fatal(f.plugin, f.a.m.Search)
			}

			f.a.terminalSearchStatus(f.tab, terminal.SearchStatus{Text: "needle", Total: 8, Selected: 3})
			if f.a.m.Search.Searched != "needle" || f.a.m.Search.Total != 8 || f.a.m.Search.Selected != 3 {
				t.Fatal(f.a.m.Search)
			}
			if f.a.terminalSearchKey(f.tab, 0, ui.KeyA) {
				t.Fatal("plugin swallowed key")
			}
			f.action(view.DoSearchNext, "needle")
			f.action(view.DoSearchPrevious, "needle")
			f.action(view.DoSearchEnd, "needle")
			if !reflect.DeepEqual(f.plugin, []string{"find:needle", "next", "previous", "end"}) {
				t.Fatal(f.plugin)
			}
			f.a.terminalSearchStatus(f.tab, terminal.SearchStatus{Text: "late", Total: 9})
			if f.a.m.Search.Total != 0 {
				t.Fatal("late plugin result")
			}
		})
	}
}

// A tmux too old is asked once on a connection: the search does not go back
// to it at each key, and the placeholder says so as the bar opens again.
func TestSearchUnsupportedAskedOnce(t *testing.T) {
	s := &searchServer{handle: func(context.Context, proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		return proto.TmuxSearchResult{}, proto.Errorf(proto.CodeUnsupported, "fixed failure")
	}}
	f := newSearchFixture(t, s)
	f.action(view.DoSearchText, "a")
	f.fire()
	f.idle(t)
	f.action(view.DoSearchText, "ab")
	f.fire()
	f.idle(t)
	if got := s.sent(); len(got) != 1 {
		t.Fatal(got)
	}
	if !reflect.DeepEqual(f.plugin, []string{"find:a", "find:ab"}) || !f.a.m.Search.Screen {
		t.Fatal(f.plugin, f.a.m.Search)
	}
	f.action(view.DoSearchEnd, "ab")
	f.action(view.DoSearchText, "")
	if !f.a.m.Search.Screen {
		t.Fatal("reopened bar does not say it searches the screen")
	}
}

// Closing the tab ends the search while the session can still be named: the
// session goes on running, its pane must not stay in copy-mode.
func TestSearchEndsAsItsTabCloses(t *testing.T) {
	f := newSearchFixture(t, &searchServer{})
	f.a.m.Mounted = []string{"one"}
	f.action(view.DoSearchText, "x")
	f.fire()
	f.idle(t)
	f.a.do(view.Action{Kind: view.DoDetach, Session: "one"})
	f.idle(t)
	got := f.server.sent()
	if len(got) != 2 || got[1].Action != proto.TmuxSearchEnd || got[1].Session != "one" {
		t.Fatal(got)
	}
	if f.a.m.Search.Open || f.a.search.mode != searchNone {
		t.Fatal(f.a.m.Search)
	}
	// The view's own end, a frame later, finds nothing left to do.
	f.a.do(view.Action{Kind: view.DoSearchEnd, Session: "one"})
	f.idle(t)
	if got := f.server.sent(); len(got) != 2 {
		t.Fatal(got)
	}
}

// The end comes from the view a frame after the session went: no tab to name
// it by, and nothing to send.
func TestSearchEndWithoutItsTab(t *testing.T) {
	f := newSearchFixture(t, &searchServer{})
	f.action(view.DoSearchText, "x")
	f.fire()
	f.idle(t)
	delete(f.a.terminals, "one")
	f.a.do(view.Action{Kind: view.DoSearchEnd, Session: "one"})
	f.idle(t)
	if got := f.server.sent(); len(got) != 1 {
		t.Fatal(got)
	}
	if f.a.search.mode != searchNone {
		t.Fatal("search kept")
	}
}

// A connection that drops leaves the pane in copy-mode on the server: the next
// one takes it out, on that host alone and once.
func TestSearchLeftByDisconnectEnds(t *testing.T) {
	f := newSearchFixture(t, &searchServer{})
	f.a.m.Host.Alias = "dev"
	f.action(view.DoSearchText, "x")
	f.fire()
	f.idle(t)
	f.a.disconnect()
	if len(f.server.sent()) != 1 || f.a.searchLeft.session != "one" {
		t.Fatal(f.server.sent(), f.a.searchLeft)
	}
	next := permissionConnection(t, f.harness)
	next.serve = chanb.Start(next.ctx, nil, chanb.Options{Dial: f.server.dial})
	t.Cleanup(func() { next.cancel(); _ = next.serve.Close() })
	until(t, f.p.drain, func() bool { _, ready := next.serve.Hello(); return ready })
	f.a.m.Host.Alias = "other"
	f.a.endLeftSearch(next)
	if f.a.searchLeft.session != "one" {
		t.Fatal("ended on another host")
	}
	f.a.m.Host.Alias = "dev"
	f.a.endLeftSearch(next)
	until(t, f.p.drain, func() bool { return len(f.server.sent()) == 2 })
	if got := f.server.sent()[1]; got.Action != proto.TmuxSearchEnd || got.Session != "one" {
		t.Fatal(got)
	}
	f.a.endLeftSearch(next)
	f.p.drain()
	if got := f.server.sent(); len(got) != 2 {
		t.Fatal(got)
	}
}

// Closing the bar just before the connection drops: the end that was queued
// behind a call in flight goes to the next connection.
func TestSearchEndQueuedAsTheConnectionGoes(t *testing.T) {
	release := make(chan struct{})
	server := &searchServer{handle: func(ctx context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return proto.TmuxSearchResult{Active: true, Found: true, Total: 1, Selected: 1}, nil
	}}
	f := newSearchFixture(t, server)
	defer close(release)
	f.a.m.Host.Alias = "dev"
	f.action(view.DoSearchText, "x")
	f.fire()
	until(t, f.p.drain, func() bool { return len(server.sent()) == 1 })
	f.a.do(view.Action{Kind: view.DoSearchEnd, Session: "one"})
	if len(f.a.searchQueue) != 1 || f.a.searchQueue[0].params.Action != proto.TmuxSearchEnd {
		t.Fatal(f.a.searchQueue)
	}
	f.a.disconnect()
	if f.a.searchLeft != (leftSearch{host: "dev", session: "one"}) {
		t.Fatal(f.a.searchLeft)
	}
}

// An end that fails, serve starting again say, is tried again as it is ready.
func TestSearchEndThatFailedIsKept(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		kept bool
	}{
		{"not ready", proto.CodeNotReady, true},
		{"internal", proto.CodeInternalError, true},
		{"session gone", proto.CodeNotFound, false},
		{"no search in that tmux", proto.CodeUnsupported, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &searchServer{}
			server.handle = func(_ context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
				if p.Action == proto.TmuxSearchEnd {
					return proto.TmuxSearchResult{}, proto.Errorf(tc.code, "no")
				}
				return proto.TmuxSearchResult{Active: true, Found: true, Total: 1, Selected: 1}, nil
			}
			f := newSearchFixture(t, server)
			f.a.m.Host.Alias = "dev"
			f.action(view.DoSearchText, "x")
			f.fire()
			f.idle(t)
			f.a.do(view.Action{Kind: view.DoSearchEnd, Session: "one"})
			f.idle(t)
			if kept := f.a.searchLeft.session == "one"; kept != tc.kept {
				t.Fatalf("kept %v, want %v", kept, tc.kept)
			}
		})
	}
}

// Falling back to the plugin, the pane an earlier find put in copy-mode comes
// out of it: nothing would end that search later.
func TestSearchFallbackEndsCopyMode(t *testing.T) {
	server := &searchServer{}
	server.handle = func(_ context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		if p.Text == "bad" {
			return proto.TmuxSearchResult{}, proto.Errorf(proto.CodeInvalidParams, "no")
		}
		return proto.TmuxSearchResult{Active: true, Found: true, Total: 1, Selected: 1}, nil
	}
	f := newSearchFixture(t, server)
	f.action(view.DoSearchText, "good")
	f.fire()
	f.idle(t)
	f.action(view.DoSearchText, "bad")
	f.fire()
	f.idle(t)
	if got := searchOps(server.sent()); !reflect.DeepEqual(got, []string{proto.TmuxSearchFind, proto.TmuxSearchFind, proto.TmuxSearchEnd}) {
		t.Fatal(got)
	}
	if f.a.search.mode != searchPlugin || !f.a.m.Search.Screen {
		t.Fatal(f.a.search.mode, f.a.m.Search)
	}
}

// A rename while a call waits behind another: the call goes to the new name.
func TestSearchQueuedCallFollowsRename(t *testing.T) {
	release := make(chan struct{})
	server := &searchServer{handle: func(ctx context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		if p.Action == proto.TmuxSearchFind {
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return proto.TmuxSearchResult{Active: true, Found: true, Total: 2, Selected: 1}, nil
	}}
	f := newSearchFixture(t, server)
	f.action(view.DoSearchText, "x")
	f.fire()
	until(t, f.p.drain, func() bool { return len(server.sent()) == 1 })
	f.a.do(view.Action{Kind: view.DoSearchNext, Session: "one"})
	f.a.renameView("one", "two")
	close(release)
	f.idle(t)
	got := server.sent()
	if len(got) != 2 || got[1].Action != proto.TmuxSearchNext || got[1].Session != "two" {
		t.Fatal(got)
	}
}

// Renaming the session under a search keeps the bar: it follows the name.
func TestSearchFollowsRename(t *testing.T) {
	f := newSearchFixture(t, &searchServer{})
	f.action(view.DoSearchText, "x")
	f.fire()
	f.idle(t)
	f.a.renameView("one", "two")
	if f.a.m.Search.Session != "two" || !f.a.m.Search.Open {
		t.Fatal(f.a.m.Search)
	}
	f.a.do(view.Action{Kind: view.DoSearchNext, Session: "two"})
	f.idle(t)
	got := f.server.sent()
	if len(got) != 2 || got[1].Session != "two" {
		t.Fatal(got)
	}
}

func TestSearchEmptyText(t *testing.T) {
	for _, tmux := range []bool{false, true} {
		t.Run(fmt.Sprint(tmux), func(t *testing.T) {
			var server *searchServer
			if tmux {
				server = &searchServer{}
			}
			f := newSearchFixture(t, server)
			f.action(view.DoSearchText, "pending")
			f.action(view.DoSearchText, "")
			f.fire()
			f.idle(t)
			if tmux && len(server.sent()) != 0 {
				t.Fatal(server.sent())
			}
			f.action(view.DoSearchNext, "")
			f.action(view.DoSearchPrevious, "")
			f.action(view.DoSearchText, "actual")
			f.fire()
			f.idle(t)
			f.action(view.DoSearchText, "")
			f.idle(t)
			if !f.a.m.Search.Open || f.a.m.Search.Searched != "" || f.a.m.Search.Total != 0 {
				t.Fatal(f.a.m.Search)
			}
			if tmux && !reflect.DeepEqual(searchOps(server.sent()), []string{"find", "end"}) {
				t.Fatal(server.sent())
			}
		})
	}
}

func TestSearchActiveFalseNotFoundAndNotFoundMatch(t *testing.T) {
	for _, mode := range []string{"inactive", "missing", "no match", "next error"} {
		t.Run(mode, func(t *testing.T) {
			s := &searchServer{handle: func(_ context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
				if mode == "missing" {
					return proto.TmuxSearchResult{}, proto.Errorf(proto.CodeNotFound, "session gone")
				}
				if p.Action == proto.TmuxSearchNext {
					if mode == "inactive" {
						return proto.TmuxSearchResult{}, nil
					}
					if mode == "next error" {
						return proto.TmuxSearchResult{}, proto.Errorf(proto.CodeInternalError, "fixed failure")
					}
				}
				return proto.TmuxSearchResult{Active: true, Found: mode != "no match", Total: 10, Selected: 2}, nil
			}}
			f := newSearchFixture(t, s)
			f.action(view.DoSearchText, "x")
			f.fire()
			f.idle(t)
			if mode == "missing" {
				if f.a.m.Search.Open || f.a.search.mode != searchNone {
					t.Fatal(f.a.m.Search)
				}
				return
			}
			if mode == "no match" {
				if f.a.m.Search.Total != 0 || f.a.m.Search.Selected != 0 {
					t.Fatal(f.a.m.Search)
				}
				return
			}
			f.action(view.DoSearchNext, "x")
			f.idle(t)
			if mode == "inactive" {
				if f.a.m.Search.Open || f.a.search.mode != searchNone {
					t.Fatal(f.a.m.Search)
				}
			} else if f.a.m.Search.Total != 10 || f.a.m.Search.Selected != 2 {
				t.Fatal(f.a.m.Search)
			}
			for _, c := range s.sent() {
				if c.Action == proto.TmuxSearchEnd {
					t.Fatal("unexpected end")
				}
			}
		})
	}
}

func TestSearchDisconnectAndTerminalKey(t *testing.T) {
	for _, disconnect := range []bool{false, true} {
		t.Run(fmt.Sprint(disconnect), func(t *testing.T) {
			f := newSearchFixture(t, &searchServer{})
			f.action(view.DoSearchText, "x")
			f.fire()
			f.idle(t)
			if f.a.terminalSearchKey(f.tab, ui.Ctrl, ui.KeyC) {
				t.Fatal("copy swallowed")
			}
			if disconnect {
				f.a.disconnect()
			} else if !f.a.terminalSearchKey(f.tab, 0, ui.KeyA) {
				t.Fatal("ending key passed to program")
			}
			f.idle(t)
			want := []string{"find"}
			if !disconnect {
				want = append(want, "end")
			}
			if got := searchOps(f.server.sent()); !reflect.DeepEqual(got, want) {
				t.Fatal(got)
			}
			if f.a.m.Search.Open || f.a.search.mode != searchNone {
				t.Fatal(f.a.m.Search)
			}
		})
	}
}

func TestSearchIgnoresWrongTargetAndLateGeneration(t *testing.T) {
	f := newSearchFixture(t, &searchServer{})
	f.a.do(view.Action{Kind: view.DoSearchText, Session: "missing", Name: "ignored"})
	if f.a.search.mode != searchNone {
		t.Fatal("missing target used")
	}
	f.action(view.DoSearchText, "old")
	f.fire()
	f.idle(t)
	call := searchCall{tab: f.tab, connection: f.c, generation: f.a.search.generation, params: proto.TmuxSearchParams{Action: proto.TmuxSearchFind, Text: "old"}}
	f.action(view.DoSearchText, "new")
	f.a.searchResult(call, proto.TmuxSearchResult{Active: true, Found: true, Total: 999}, nil)
	if f.a.m.Search.Total == 999 {
		t.Fatal("stale generation applied")
	}
	f.a.m.Search.Session = "other"
	call.generation = f.a.search.generation
	f.a.searchResult(call, proto.TmuxSearchResult{Active: true, Found: true, Total: 999}, nil)
	if f.a.m.Search.Total == 999 {
		t.Fatal("stale target applied")
	}
}

func TestSearchRepeatedClearPreservesEnd(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	s := &searchServer{handle: func(ctx context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		if p.Action == proto.TmuxSearchFind {
			select {
			case <-release:
			case <-ctx.Done():
				return proto.TmuxSearchResult{}, ctx.Err()
			}
		}
		return proto.TmuxSearchResult{Active: true, Found: true, Total: 1}, nil
	}}
	f := newSearchFixture(t, s)
	f.action(view.DoSearchText, "x")
	f.fire()
	until(t, f.p.drain, func() bool { return len(s.sent()) == 1 })
	f.action(view.DoSearchText, "")
	f.action(view.DoSearchText, "")
	f.action(view.DoSearchEnd, "")
	f.action(view.DoSearchEnd, "")
	release <- struct{}{}
	f.idle(t)
	if got := searchOps(s.sent()); !reflect.DeepEqual(got, []string{"find", "end"}) {
		t.Fatal(got)
	}
}

func TestSearchReevaluatesChannelOnText(t *testing.T) {
	f := newSearchFixture(t, &searchServer{})
	serve := f.c.serve
	f.c.mu.Lock()
	f.c.serve = nil
	f.c.mu.Unlock()
	f.action(view.DoSearchText, "screen")
	if f.a.search.mode != searchPlugin || !f.a.m.Search.Screen {
		t.Fatal(f.a.m.Search)
	}
	f.c.mu.Lock()
	f.c.serve = serve
	f.c.mu.Unlock()
	f.action(view.DoSearchText, "history")
	f.fire()
	f.idle(t)
	if f.a.search.mode != searchTmux || f.a.m.Search.Screen || f.a.m.Search.Searched != "history" {
		t.Fatal(f.a.m.Search)
	}
	if !reflect.DeepEqual(f.plugin, []string{"find:screen", "end"}) {
		t.Fatal(f.plugin)
	}
}

func TestSearchDoesNotLogText(t *testing.T) {
	const sentinel = "SEARCH_SENTINEL"
	f := newSearchFixture(t, &searchServer{handle: func(_ context.Context, p proto.TmuxSearchParams) (proto.TmuxSearchResult, error) {
		if p.Action == proto.TmuxSearchNext {
			return proto.TmuxSearchResult{}, proto.Errorf(proto.CodeInternalError, sentinel)
		}
		return proto.TmuxSearchResult{Active: true, Found: true, Total: 1}, nil
	}})
	var logs strings.Builder
	f.a.o.Logf = func(format string, args ...any) { fmt.Fprintf(&logs, format, args...) }
	f.action(view.DoSearchText, sentinel)
	f.fire()
	f.idle(t)
	f.action(view.DoSearchNext, sentinel)
	f.idle(t)
	if strings.Contains(logs.String(), sentinel) {
		t.Fatal("search text leaked into logs")
	}
	f.a.Shutdown()
	if f.a.m.Search.Open || f.a.search.mode != searchNone || f.a.m.Search.Searched != "" {
		t.Fatal(f.a.m.Search)
	}
}
