package app

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func appPaneLayout() *panes.Layout {
	l := panes.New([]string{"one", "two", "three", "four"}, "two")
	l.Split("three", "s1", panes.Right)
	l.Activate("s1", "two")
	return l
}

func TestReopenPaneLayouts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		layout *panes.Layout
		keep   []string
		split  bool
	}{
		{"prune", appPaneLayout(), []string{"two", "three"}, true},
		{"one stack", appPaneLayout(), []string{"one", "two"}, false},
		{"bad structure", &panes.Layout{Root: &panes.Node{Dir: panes.Row}}, []string{"two", "three"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			ctx, cancel := context.WithCancel(h.a.ctx)
			defer cancel()
			c := &connection{ctx: ctx, cancel: cancel}
			h.a.current = c
			// A pre-existing terminal avoids SSH and exercises the startup model path.
			h.a.terminals["two"] = &terminalTab{connection: c, id: "t_two"}
			running := map[string]bool{}
			for _, name := range tc.keep {
				running[name] = true
			}
			before := tc.layout.Clone()
			h.a.reopenTabs(c, localstate.Tabs{Sessions: []string{"one", "two", "three", "four"}, Shown: "two", Panes: tc.layout}, running)
			if !slices.Equal(h.a.m.Mounted, tc.keep) || (h.a.m.Layout != nil) != tc.split || h.a.m.Shown != "two" || !panes.Equal(before, tc.layout) {
				t.Fatalf("mounted %v shown %s layout %+v", h.a.m.Mounted, h.a.m.Shown, h.a.m.Layout)
			}
		})
	}
}

func TestPaneRestoreAddsWaitingTabsToFocus(t *testing.T) {
	h := newHarness(t)
	l := appPaneLayout()
	h.a.m.ShowTab("waiting")
	ctx, cancel := context.WithCancel(h.a.ctx)
	defer cancel()
	c := &connection{ctx: ctx, cancel: cancel}
	h.a.current = c
	h.a.terminals["two"] = &terminalTab{connection: c}
	h.a.reopenTabs(c, localstate.Tabs{Sessions: l.Members(), Shown: "two", Panes: l}, nil)
	if h.a.m.StackIDOf("waiting") != l.Focus || h.a.m.Shown != "two" {
		t.Fatal("waiting tab missed the restored focus stack")
	}
	h.a.o.SessionGiven, h.a.o.Session = true, "three"
	h.a.terminals["three"] = &terminalTab{connection: c}
	h.a.reopenTabs(c, localstate.Tabs{Sessions: l.Members(), Shown: "two", Panes: l}, nil)
	if h.a.m.Shown != "three" || h.a.m.Layout.Focus != h.a.m.StackIDOf("three") {
		t.Fatal("explicit session did not focus its stack")
	}
}

func TestPaneMemoryOwnsSnapshotAndFiltersEnded(t *testing.T) {
	h := newHarness(t)
	l := appPaneLayout()
	h.a.m.RestoreTabs(l, l.Members(), "two")
	h.a.tabsReady = true
	var saved []localstate.Tabs
	h.a.o.TabsChanged = func(tabs localstate.Tabs) { saved = append(saved, tabs) }
	h.a.syncTabMemory()
	h.a.syncTabMemory()
	if len(saved) != 1 || !panes.Equal(saved[0].Panes, l) {
		t.Fatal("layout not remembered exactly once")
	}
	h.a.m.Layout.Root.Ratio = .6
	h.a.syncTabMemory()
	if len(saved) != 2 || saved[0].Panes.Root.Ratio != .5 {
		t.Fatal("ratio change missed or mutated published snapshot")
	}
	h.a.m.NoSlot["three"] = true
	h.a.syncTabMemory()
	if len(saved) != 2 {
		t.Fatal("no slot changed persistence")
	}
	before := h.a.m.Layout.Clone()
	h.a.m.Ended["three"] = true
	h.a.syncTabMemory()
	last := saved[len(saved)-1]
	if last.Panes != nil || slices.Contains(last.Sessions, "three") || !panes.Equal(before, h.a.m.Layout) {
		t.Fatal("ended filter changed live layout or failed to collapse saved layout")
	}
}

func TestPaneRenameSwapAndGroupClose(t *testing.T) {
	h := newHarness(t)
	l := appPaneLayout()
	h.a.m.RestoreTabs(l, l.Members(), "two")
	h.a.renameView("two", "\x00rename:two")
	h.a.renameView("three", "two")
	h.a.renameView("\x00rename:two", "three")
	if h.a.m.Shown != "three" || !slices.Equal(h.a.m.VisibleSessions(), []string{"three", "two"}) || !slices.Equal(h.a.m.Mounted, []string{"one", "three", "four", "two"}) {
		t.Fatal("swap lost a member or active tab")
	}
	h.a.dropSession("three")
	if h.a.m.Shown != "four" {
		t.Fatal("drop picked a neighbour in another stack")
	}
	h.a.do(view.Action{Kind: view.DoDetach, Session: "two"})
	if h.a.m.Layout != nil || !slices.Equal(h.a.m.Mounted, []string{"one", "four"}) {
		t.Fatal("detach did not collapse the empty stack")
	}
}

// A session may be renamed, or a kept tab's name taken, before anything is opened
// for it: the tab that gives way goes with its terminal, and the one kept keeps
// its own.
func TestPaneRenameOntoEndedSession(t *testing.T) {
	h := newHarness(t)
	l := panes.New([]string{"a", "b"}, "a")
	l.Split("b", "s1", panes.Right)
	h.a.m.RestoreTabs(l, l.Members(), "a")
	h.a.m.Ended["b"] = true
	closed := make(chan struct{})
	live := &terminalTab{id: "t_a"}
	h.a.terminals["a"] = live
	h.a.terminals["b"] = &terminalTab{id: "t_b", close: func() { close(closed) }}
	h.a.tabsReady = true
	var saved []localstate.Tabs
	h.a.o.TabsChanged = func(tabs localstate.Tabs) { saved = append(saved, tabs) }
	h.a.renameView("a", "b")
	if !slices.Equal(h.a.m.Mounted, []string{"b"}) || h.a.m.Shown != "b" || h.a.m.Ended["b"] || h.a.terminals["b"] != live {
		t.Fatalf("mounted %v shown %q ended %v", h.a.m.Mounted, h.a.m.Shown, h.a.m.Ended)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal of the tab that gave way stayed open")
	}
	h.a.syncTabMemory()
	if n := len(saved); n == 0 || !slices.Equal(saved[n-1].Sessions, []string{"b"}) {
		t.Fatalf("remembered %+v", saved)
	}
}

// A job waits in the restore queue for what is before it, long enough for the
// session to be renamed: it attaches what the session is called as it runs, or it
// would make a new session of the old name.
func TestPaneQueuedTerminalAttachesTheNewName(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reconnect bool
		to        string
		want      string
	}{
		{"first connection", false, "new", " new-session -A -s " + shellQuote("new")},
		{"reconnection", true, "new", " attach-session -t " + shellQuote("=new")},
		// Between the two passes of a snapshot: the name it had, not the stop.
		{"first connection, on the way", false, renameStop + "old", " new-session -A -s " + shellQuote("old")},
		{"reconnection, on the way", true, renameStop + "old", " attach-session -t " + shellQuote("=old")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer := newReconnectSSH(t)
			peer.running = []string{"one", "old", "new"}
			h := newReconnectApp(t, peer.dial)
			h.a.Start()
			h.ready(t, nil, "one")
			job := h.a.prepareTerminal(h.a.current, "old", "t_old", tc.reconnect)
			h.a.renameView("old", tc.to)
			job()
			commands := peer.sent()
			last := commands[len(commands)-1]
			if !strings.Contains(last, tc.want) {
				t.Fatalf("ran %q, want %q in it", last, tc.want)
			}
		})
	}
}

// A rename that comes in a snapshot is nobody's doing here: the keyboard stays for
// the frame it shows in. The user's own, from the dialog, is theirs.
func TestPaneSnapshotRenameKeepsTheKeyboard(t *testing.T) {
	h := newHarness(t)
	one := tmuxSession("one", "/p", 1)
	h.a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{one}}
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{one}})
	if h.a.m.KeepKeyboard {
		t.Fatal("a snapshot with no rename held the keyboard")
	}
	two := one
	two.Name = "two"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{two}})
	if !h.a.m.KeepKeyboard {
		t.Fatal("a rename in a snapshot may move the keyboard")
	}
	h.a.m.KeepKeyboard = false
	h.a.renamed("two", "three")
	if h.a.m.KeepKeyboard {
		t.Fatal("the user's own rename held the keyboard")
	}
}

func TestPaneHelloVisibleSet(t *testing.T) {
	h := newHarness(t)
	l := appPaneLayout()
	h.a.m.RestoreTabs(l, l.Members(), "two")
	for _, name := range []string{"one", "two", "three"} {
		h.a.terminals[name] = &terminalTab{id: "t_" + name}
	}
	h.a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("one", "/p", 1), tmuxSession("two", "/p", 2), tmuxSession("three", "/p", 3)}}
	h.a.AfterFrame()
	for _, name := range []string{"one", "two", "three"} {
		if got := h.a.routes.infos[name].Visible; got != (name != "one") {
			t.Fatalf("%s visible=%v", name, got)
		}
	}
	delete(h.a.terminals, "three")
	h.a.AfterFrame()
	if h.a.routes.infos["three"].Visible {
		t.Fatal("unattached visible member advertised")
	}
	if h.a.snapshot.Name != "two" {
		t.Fatal("fallback stopped following focus")
	}
}

// The first rejected channel must not poison the queue. Record actual SSH
// arrivals, with serve held back, so goroutine launch order cannot pass this.
func TestPaneAttachOrderAndServePriority(t *testing.T) {
	peer := newReconnectSSH(t)
	opens := make(chan int, 8)
	next := 0
	peer.intercept = func(ch ssh.NewChannel) bool {
		next++
		opens <- next
		if next == 2 {
			_ = ch.Reject(ssh.ResourceShortage, "full")
			return true
		}
		return false
	}
	h := newHarness(t)
	client, err := peer.dial(h.a.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	ctx, cancel := context.WithCancel(h.a.ctx)
	defer cancel()
	c := &connection{ctx: ctx, cancel: cancel, client: client}
	h.a.current = c
	l := appPaneLayout()
	h.a.m.RestoreTabs(l, l.Members(), "two")
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	h.a.o.ServeDial = func(ctx context.Context) (io.ReadWriteCloser, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		a, b := net.Pipe()
		rpc := proto.NewConn(b, proto.ConnOptions{Handler: func(_ context.Context, req *proto.Request) (any, error) {
			switch req.Method {
			case proto.MethodHello:
				return proto.ServeHelloResult{Protocol: proto.Version, Tmux: proto.Tool{Available: true}}, nil
			case proto.MethodTmuxSubscribe:
				return proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}, nil
			case proto.MethodPortsSubscribe:
				return proto.PortsSnapshot{}, nil
			case proto.MethodSessionsList:
				return proto.SessionsListResult{}, nil
			}
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown")
		}})
		go rpc.Run()
		return a, nil
	}
	h.a.startServe(c, "/helper")
	defer c.closeServe()
	h.a.restoreTabs(c)
	select {
	case <-opens:
	case <-time.After(time.Second):
		t.Fatal("focus tab waited for serve")
	}
	select {
	case <-opens:
		t.Fatal("another tab raced serve")
	case <-time.After(30 * time.Millisecond):
	}
	release()
	until(t, h.p.drain, func() bool { tab := h.a.terminals["four"]; return tab != nil && tab.term != nil })
	if !h.a.m.NoSlot["three"] || h.a.m.Ended["three"] || !panes.Equal(l, h.a.m.Layout) {
		t.Fatal("rejected visible member ended or changed the layout")
	}
	want := []string{"two", "one", "four"} // three is rejected before exec.
	commands := peer.sent()
	if len(commands) != len(want) {
		t.Fatal(commands)
	}
	for i, name := range want {
		if !strings.Contains(commands[i], shellQuote(name)) {
			t.Fatalf("PTY %d: %s; want %s", i, commands[i], name)
		}
	}
	for _, name := range want {
		cols, rows := h.a.terminals[name].term.Size()
		wantCols, wantRows, ok := h.a.m.GridOf(name)
		if !ok || cols != wantCols || rows != wantRows {
			t.Fatalf("%s emulator %dx%d; grid %dx%d", name, cols, rows, wantCols, wantRows)
		}
	}
}

func TestOpenPTYTimeoutAndLateCleanup(t *testing.T) {
	peer := newReconnectSSH(t)
	incoming := make(chan ssh.NewChannel, 1)
	peer.intercept = func(ch ssh.NewChannel) bool { incoming <- ch; return true }
	client, err := peer.dial(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	if p, err := openPTY(ctx, client, "fixture", 100, 30); p != nil || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("unbounded open: %v %v", p, err)
	}
	// Let the abandoned open finish. Its newly accepted channel must close.
	ch, reqs, err := (<-incoming).Accept()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		for req := range reqs {
			_ = req.Reply(true, nil)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		ch.Close()
		t.Fatal("late PTY leaked its channel")
	}
}

func TestTerminalOpenTimeoutIsNotAnEndedSession(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(h.a.ctx)
	defer cancel()
	c := &connection{ctx: ctx, cancel: cancel}
	h.a.current = c
	tab := &terminalTab{id: "t_one", connection: c}
	h.a.terminals["one"] = tab
	h.a.terminalFailed(c, tab, context.DeadlineExceeded)
	h.p.drain()
	if h.a.m.Ended["one"] || !h.a.m.NoSlot["one"] {
		t.Fatalf("ended %v, no slot %v: a server slow to answer ended nothing", h.a.m.Ended["one"], h.a.m.NoSlot["one"])
	}
}

func TestPaneFirstConnectionAndReconnectOrder(t *testing.T) {
	peer := newReconnectSSH(t)
	l := appPaneLayout()
	peer.running = l.Members()
	h := newReconnectApp(t, peer.dial)
	h.a.o.LoadTabs = func(done func(localstate.Tabs)) { done(localstate.Tabs{Sessions: l.Members(), Shown: "two", Panes: l}) }
	h.a.Start()
	h.ready(t, nil, l.Members()...)
	// Remembered tabs attach by exact name on the first connection too, so a
	// session closed elsewhere is not made again (ADR-0068 L2).
	check := func(commands []string) {
		t.Helper()
		var attached []string
		for _, command := range commands {
			if strings.Contains(command, " list-sessions ") {
				continue
			}
			for _, name := range l.Members() {
				if strings.Contains(command, shellQuote("="+name)) {
					attached = append(attached, name)
					break
				}
			}
		}
		if !slices.Equal(attached, []string{"two", "three", "one", "four"}) {
			t.Fatalf("SSH arrival order %v; commands %v", attached, commands)
		}
	}
	check(peer.sent())
	if !panes.Equal(l, h.a.m.Layout) {
		t.Fatal("first connection changed the layout")
	}
	count, old := len(peer.sent()), h.a.current
	peer.drop()
	h.ready(t, old, l.Members()...)
	check(peer.sent()[count:])
	if !panes.Equal(l, h.a.m.Layout) {
		t.Fatal("disconnect or reconnect changed the layout")
	}
}

func TestPaneNewSessionUsesFocusedGrid(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("one", "/p", 1)}}}
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.o.ServeDial = f.dial
	h.a.startServe(c, "/helper")
	defer c.closeServe()
	readyFileServe(t, h.p, c)
	l := appPaneLayout()
	h.a.m.RestoreTabs(l, l.Members(), "two")
	cols, rows, ok := h.a.m.GridOf("new")
	if !ok {
		t.Fatal("no calculated focus grid")
	}
	h.a.makeSession(view.Action{Name: "new", Dir: "/p"}, "", false)
	until(t, h.p.drain, func() bool { return len(f.sent()) == 1 })
	got := f.sent()[0]
	if got.Cols != cols || got.Rows != rows {
		t.Fatalf("new session %dx%d, focus grid %dx%d", got.Cols, got.Rows, cols, rows)
	}
}

func TestPlainShellClearsPaneLayout(t *testing.T) {
	h := newHarness(t)
	l := appPaneLayout()
	h.a.m.RestoreTabs(l, l.Members(), "two")
	h.a.usePlainShell()
	if h.a.m.Layout != nil || !slices.Equal(h.a.m.Mounted, l.Members()) {
		t.Fatal("plain shell retained groups or lost flattened order")
	}
}
