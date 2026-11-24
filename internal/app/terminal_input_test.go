package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestTypedInput(t *testing.T) {
	now := int64(10 * time.Second)
	recent := now - int64(time.Second)
	old := recent - 1
	for _, tc := range []struct {
		name, written string
		keyAt         int64
		want          bool
	}{
		{"empty", "", recent, false},
		{"text without a key event", "x中文", 0, true},
		{"enter", "\r", 0, true},
		{"backspace", "\x7f", 0, true},
		{"ctrl letter", "\x03", 0, true},
		{"arrow with recent key", "\x1b[A", recent, true},
		{"arrow without key", "\x1b[A", 0, false},
		{"arrow with old key", "\x1b[A", old, false},
		{"arrow with a key from the future", "\x1b[A", now + int64(time.Millisecond), false},
		{"focus in", "\x1b[I", recent, false},
		{"focus out", "\x1b[O", recent, false},
		{"consecutive reports then text", "\x1b[I\x1b[O\x1b[<0;10;5M中文", 0, true},
		{"x10 mouse", "\x1b[MABC", recent, false},
		{"sgr mouse press", "\x1b[<0;10;5M", recent, false},
		{"sgr mouse release", "\x1b[<2;123;456m", recent, false},
		{"sgr then arrow with recent key", "\x1b[<0;10;5M\x1b[A", recent, true},
		{"incomplete sgr retained", "\x1b[<0;10;5", recent, true},
		{"incomplete sgr without key", "\x1b[<0;10;5", 0, false},
		{"incomplete x10 retained", "\x1b[MAB", recent, true},
		{"terminal device reply", "\x1b[?62;22c", 0, false},
		{"terminal position reply", "\x1b[12;1R", 0, false},
		{"terminal color reply", "\x1b]11;rgb:0000/0000/0000\x1b\\", 0, false},
		{"bracketed paste without key", "\x1b[200~text\x1b[201~", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := typedInput([]byte(tc.written), tc.keyAt, now); got != tc.want {
				t.Errorf("typedInput(%q) = %v, want %v", tc.written, got, tc.want)
			}
		})
	}
	var _ interface{ Resize(cols, rows int) error } = typedConn{}
}

func TestTerminalKeyOnlyTimestampsPassedInput(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	const session = "ph-app-1"
	tab := &terminalTab{connection: c}
	h.a.terminals[session] = tab
	pane := &view.ChatPane{On: true}
	h.a.m.Chats = map[string]*view.ChatPane{session: pane}
	h.a.chats = map[string]*chatState{session: {pane: pane}}
	if !h.a.terminalKey(tab, 0, ui.KeyDown) || tab.keyAt.Load() != 0 {
		t.Fatal("the Chat prompt should consume the key without updating keyAt")
	}
	pane.On = false
	h.a.m.Search.Session, h.a.m.Search.Open = session, true
	h.a.search = terminalSearch{mode: searchTmux, tab: tab}
	if !h.a.terminalKey(tab, 0, ui.KeyDown) || tab.keyAt.Load() != 0 {
		t.Fatal("terminal search should consume the key without updating keyAt")
	}
	h.a.m.Search.Open = false
	h.a.search = terminalSearch{}
	presence := h.a.o.desktopInput.Load()
	if presence == 0 {
		t.Fatal("a key Phroura took should still say the user is at the desktop")
	}
	for _, k := range terminal.DefaultKeybinds() {
		tab.keyAt.Store(0)
		h.a.terminalKey(tab, k.Mods, k.Key)
		// A performable binding passes its key on when it has nothing to do.
		if passed := tab.keyAt.Load() != 0; passed != k.Performable {
			t.Fatalf("the terminal's shortcut %+v updated keyAt: %v", k, passed)
		}
	}
	tab.keyAt.Store(0)
	if h.a.terminalKey(tab, ui.Shift, ui.KeyUnknown) || tab.keyAt.Load() != 0 {
		t.Fatal("a key the terminal cannot send should not update keyAt")
	}
	if h.a.terminalKey(tab, ui.Super, ui.KeyF6) || tab.keyAt.Load() != 0 {
		t.Fatal("a key with Super, which the terminal leaves to the app, should not update keyAt")
	}
	if h.a.terminalKey(tab, 0, ui.KeyDown) || tab.keyAt.Load() == 0 {
		t.Fatal("a key passed to the terminal should update keyAt")
	}
	if !(connectionSpawner{h.a, c}).LastInput(session).IsZero() {
		t.Fatal("OnKey alone counted as input")
	}
}

func TestTerminalInputReportThrottle(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	h.a.connections = []*connection{c}
	const session = "ph-app-1"
	const other = "ph-other-1"
	now := time.Now()
	h.a.now = func() time.Time { return now }

	h.a.noteTerminalInput(c, session)
	if len(c.inputReports) != 0 || (connectionSpawner{h.a, c}).LastInput(session).IsZero() {
		t.Fatal("input without serve should be recorded locally and leave the throttle empty")
	}
	type request struct {
		session string
		reply   func(any, error)
	}
	requests := make(chan request, 8)
	f := &fakeServe{snapshot: appSpawnSnapshot(), extra: func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method != proto.MethodTmuxNoteInput {
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}
		var p proto.TmuxNoteInputParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		requests <- request{p.Session, req.Defer()}
		return nil, nil
	}}
	h.a.o.ServeDial = f.dial
	h.a.startServe(c, "/helper")
	readyFileServe(t, h.p, c)

	next := func(want string) request {
		t.Helper()
		until(t, h.p.drain, func() bool { return len(requests) > 0 })
		r := <-requests
		if r.session != want {
			t.Fatalf("reported %q, want %q", r.session, want)
		}
		return r
	}
	report := func(name string) terminalInputReport {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.inputReports[name]
	}
	finish := func(r request, err error) {
		r.reply(proto.TmuxNoteInputResult{}, err)
		until(t, h.p.drain, func() bool { return !report(r.session).inFlight })
	}
	first := now
	h.a.noteTerminalInput(c, session)
	finish(next(session), nil)
	now = first.Add(9 * time.Second)
	h.a.noteTerminalInput(c, session)
	h.a.noteTerminalInput(c, session)
	if got := report(session); got.at != first || got.inFlight {
		t.Fatalf("inputs inside the interval changed its report: %+v", got)
	}

	// A paste in another session has its own interval.
	tab := &terminalTab{connection: c}
	h.a.terminals[other] = tab
	h.a.terminalPaste(tab, transfer.TextData("paste"))
	finish(next(other), nil)

	now = first.Add(10 * time.Second)
	h.a.noteTerminalInput(c, session)
	r := next(session)
	now = now.Add(10 * time.Second)
	h.a.noteTerminalInput(c, session)
	if got := report(session); got.at != first.Add(10*time.Second) || !got.inFlight {
		t.Fatalf("input replaced an in-flight report: %+v", got)
	}
	finish(r, proto.Errorf(proto.CodeInternalError, "could not record terminal input"))
	failed := now
	now = failed.Add(terminalInputRetry - time.Millisecond)
	h.a.noteTerminalInput(c, session)
	if got := report(session); got.inFlight || !got.at.Equal(failed.Add(terminalInputRetry-terminalInputInterval)) {
		t.Fatalf("a failed report was retried at once: %+v", got)
	}
	now = failed.Add(terminalInputRetry)
	h.a.noteTerminalInput(c, session)
	finish(next(session), nil)

	// Another serve's report, still in flight, neither holds this serve's
	// first input back nor lands on this serve's entry when it ends.
	now = now.Add(time.Minute)
	stale := terminalInputReport{at: now, inFlight: true, serve: &chanb.Client{}}
	c.mu.Lock()
	c.inputReports[session] = stale
	c.mu.Unlock()
	h.a.noteTerminalInput(c, session)
	finish(next(session), nil)
	if got := report(session); got.serve != c.serveClient() || got.inFlight {
		t.Fatalf("a previous serve's report held this one back: %+v", got)
	}

	now = now.Add(11 * time.Minute)
	h.a.noteTerminalInput(c, session)
	finish(next(session), nil)
	if got := report(other); !got.at.IsZero() {
		t.Fatalf("stale report remained: %+v", got)
	}
}
