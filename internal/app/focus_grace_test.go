package app

import (
	"testing"
	"time"
)

// focusGraceApp is an app whose sessions "one" and "two" have programs that asked
// for focus reports, on a clock and timers the test moves.
func focusGraceApp(t *testing.T) (*App, *fakePlatform, map[string]*focusWriter, *time.Time, *[]*fakeTimer) {
	t.Helper()
	p := &fakePlatform{focused: true}
	a := New(Options{Platform: p})
	t.Cleanup(a.Shutdown)
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	timers := &[]*fakeTimer{}
	a.after = func(d time.Duration, fn func()) func() {
		timer := &fakeTimer{d: d, fn: fn}
		*timers = append(*timers, timer)
		return func() { timer.stopped = true }
	}
	writers := map[string]*focusWriter{}
	for _, name := range []string{"one", "two"} {
		w := &focusWriter{}
		tab := &terminalTab{focus: &focusReport{}}
		tab.focus.attach(w)
		tab.focus.scan([]byte("\x1b[?1004h"))
		a.terminals[name], writers[name] = tab, w
	}
	return a, p, writers, &now, timers
}

// focusLast is the last report written to a session's program, "" for none.
func focusLast(a *App, w map[string]*focusWriter, name string) string {
	focusSettle(a.terminals[name].focus)
	got := w[name].got()
	if len(got) == 0 {
		return ""
	}
	return got[len(got)-1]
}

// focusFrame is a frame in which the named sessions' terminals were built.
func focusFrame(a *App, built ...string) {
	for _, name := range built {
		a.terminals[name].focusBuilt = true
	}
	a.syncFocusReports()
}

// fire ends a wait as its timer would.
func fire(t *fakeTimer) {
	t.stopped = true
	t.fn()
}

// liveTimers are the waits set and not stopped or ended.
func liveTimers(timers []*fakeTimer) []*fakeTimer {
	var out []*fakeTimer
	for _, t := range timers {
		if !t.stopped {
			out = append(out, t)
		}
	}
	return out
}

// TestFocusGraceKeepsALeftSessionInFocusForHalfAnHour: a session the user left,
// for another or for another window, keeps the focus for focusGrace from when it
// last showed; a timer says it went, with no frame; one never seen has none.
func TestFocusGraceKeepsALeftSessionInFocusForHalfAnHour(t *testing.T) {
	const in, out = "\x1b[I", "\x1b[O"
	a, p, w, now, timers := focusGraceApp(t)
	focusFrame(a, "one")
	if got := focusLast(a, w, "one"); got != in {
		t.Fatalf("one, shown: %q", got)
	}
	if got := focusLast(a, w, "two"); got != out {
		t.Fatalf("two, never seen: %q", got)
	}
	if n := len(*timers); n != 0 {
		t.Fatalf("%d waits with nothing left", n)
	}

	// The user goes to two: one keeps the focus, till half an hour after it went.
	*now = now.Add(time.Minute)
	focusFrame(a, "two")
	focusFrame(a, "two")
	if got := focusLast(a, w, "one"); got != in {
		t.Fatalf("one, just left: %q", got)
	}
	if got := focusLast(a, w, "two"); got != in {
		t.Fatalf("two, shown: %q", got)
	}
	live := liveTimers(*timers)
	if len(live) != 1 || len(*timers) != 1 || live[0].d != focusGrace {
		t.Fatalf("waits %+v, want one of %v set once", *timers, focusGrace)
	}

	// No frame for half an hour, as two shows with nothing new: the wait ends one,
	// two still showing keeps its focus.
	*now = now.Add(focusGrace)
	fire(live[0])
	if got := focusLast(a, w, "one"); got != out {
		t.Fatalf("one, half an hour after: %q", got)
	}
	if got := focusLast(a, w, "two"); got != in {
		t.Fatalf("two, still shown: %q", got)
	}
	if n := len(liveTimers(*timers)); n != 0 {
		t.Fatalf("%d waits with only a shown session", n)
	}

	// The window goes to the back with two in it: two keeps the focus as long.
	*now = now.Add(time.Minute)
	p.focused = false
	focusFrame(a, "two")
	if got := focusLast(a, w, "two"); got != in {
		t.Fatalf("two, the window just behind: %q", got)
	}
	live = liveTimers(*timers)
	if len(live) != 1 || live[0].d != focusGrace {
		t.Fatalf("waits %+v", live)
	}
	*now = now.Add(focusGrace)
	fire(live[0])
	if got := focusLast(a, w, "two"); got != out {
		t.Fatalf("two, half an hour behind: %q", got)
	}

	// Back to the window: what shows has the focus at once.
	p.focused = true
	focusFrame(a, "one")
	if got := focusLast(a, w, "one"); got != in {
		t.Fatalf("one, back: %q", got)
	}
}

// TestFocusGraceStartsAsTheSessionGoes: a session that showed for hours with nothing
// to draw, no frame since, has its half hour from when the user leaves it.
func TestFocusGraceStartsAsTheSessionGoes(t *testing.T) {
	a, _, w, now, timers := focusGraceApp(t)
	focusFrame(a, "one")
	*now = now.Add(2 * time.Hour)
	focusFrame(a, "two")
	if got := focusLast(a, w, "one"); got != "\x1b[I" {
		t.Fatalf("one, just left: %q", got)
	}
	live := liveTimers(*timers)
	if len(live) != 1 || live[0].d != focusGrace {
		t.Fatalf("waits %+v", live)
	}
}

// TestFocusGraceWaitReadsTheWindow: the window going behind with no frame to say so
// still ends the focus once the wait for another session comes.
func TestFocusGraceWaitReadsTheWindow(t *testing.T) {
	a, p, w, now, timers := focusGraceApp(t)
	focusFrame(a, "one")
	*now = now.Add(time.Minute)
	focusFrame(a, "two")
	p.focused = false
	*now = now.Add(focusGrace)
	fire(liveTimers(*timers)[0])
	if got := focusLast(a, w, "one"); got != "\x1b[O" {
		t.Fatalf("one: %q", got)
	}
	// two showed till the wait found the window behind: its half hour starts there.
	if got := focusLast(a, w, "two"); got != "\x1b[I" {
		t.Fatalf("two: %q", got)
	}
	live := liveTimers(*timers)
	if len(live) != 1 || live[0].d != focusGrace {
		t.Fatalf("waits %+v", live)
	}
}

// TestFocusGraceFollowsTheSessionsName: a rename keeps when the session showed; a
// session gone takes it along, a new one under its name not being one seen.
func TestFocusGraceFollowsTheSessionsName(t *testing.T) {
	a, _, _, now, _ := focusGraceApp(t)
	focusFrame(a, "one")
	seen := a.focusSeenAt["one"]
	a.focusRename("one", "uno")
	if _, ok := a.focusSeenAt["one"]; ok || !a.focusSeenAt["uno"].Equal(seen) {
		t.Fatalf("after the rename: %v", a.focusSeenAt)
	}
	*now = now.Add(time.Minute)
	a.dropSession("uno")
	if _, ok := a.focusSeenAt["uno"]; ok {
		t.Fatalf("kept a session gone: %v", a.focusSeenAt)
	}
}

// TestFocusGraceStaleWaitDoesNothing: a wait stopped as its call was on the way
// leaves the one set after it.
func TestFocusGraceStaleWaitDoesNothing(t *testing.T) {
	a, _, _, now, timers := focusGraceApp(t)
	focusFrame(a, "one")
	*now = now.Add(time.Minute)
	focusFrame(a, "two")
	first := liveTimers(*timers)[0]
	*now = now.Add(time.Minute)
	focusFrame(a, "one")
	if !first.stopped {
		t.Fatal("kept the wait for one, shown again")
	}
	second := liveTimers(*timers)
	if len(second) != 1 {
		t.Fatalf("waits %+v", second)
	}
	first.fn()
	if a.focusTimer == nil || a.focusDue.IsZero() || len(liveTimers(*timers)) != 1 {
		t.Fatalf("the stale call reset the wait: timer %v, due %v, live %d", a.focusTimer != nil, a.focusDue, len(liveTimers(*timers)))
	}
}

// TestFocusGraceStopsWithTheApp: shutting down stops the wait.
func TestFocusGraceStopsWithTheApp(t *testing.T) {
	a, _, _, now, timers := focusGraceApp(t)
	focusFrame(a, "one")
	*now = now.Add(time.Minute)
	focusFrame(a, "two")
	a.Shutdown()
	if n := len(liveTimers(*timers)); n != 0 {
		t.Fatalf("%d waits after shutdown", n)
	}
}
