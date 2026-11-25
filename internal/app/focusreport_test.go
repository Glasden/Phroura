package app

import (
	"errors"
	"sync"
	"testing"
	"time"
)

// focusWriter records what a focusReport writes.
type focusWriter struct {
	mu     sync.Mutex
	writes []string
	fail   bool
}

func (w *focusWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fail {
		return 0, errors.New("closed")
	}
	w.writes = append(w.writes, string(b))
	return len(b), nil
}

func (w *focusWriter) got() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.writes...)
}

// focusSettle waits for the writes in flight.
func focusSettle(f *focusReport) {
	for range 200 {
		f.mu.Lock()
		busy := f.flushing
		f.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func TestFocusReportWritesOnlyWhatChangedOnceAsked(t *testing.T) {
	w := &focusWriter{}
	f := &focusReport{}
	f.attach(w)
	f.set(true)
	focusSettle(f)
	if got := w.got(); len(got) != 0 {
		t.Fatalf("reported %q before the program asked", got)
	}
	// tmux turns the reports on as it attaches: what the app said goes at once.
	f.scan([]byte("\x1b[?1049h\x1b[?1004h"))
	focusSettle(f)
	f.set(true)
	focusSettle(f)
	f.set(false)
	focusSettle(f)
	f.set(false)
	focusSettle(f)
	if got := w.got(); len(got) != 2 || got[0] != "\x1b[I" || got[1] != "\x1b[O" {
		t.Fatalf("writes %q", got)
	}
	// Off and on again: nothing was said since, so it says it again.
	f.scan([]byte("x\x1b[?1004lx"))
	f.set(true)
	focusSettle(f)
	if got := w.got(); len(got) != 2 {
		t.Fatalf("reported %q with the reports off", got)
	}
	f.scan([]byte("\x1b[?1000;1004;1006h"))
	focusSettle(f)
	if got := w.got(); len(got) != 3 || got[2] != "\x1b[I" {
		t.Fatalf("writes %q", got)
	}
	// A full reset turns them off.
	f.scan([]byte("\x1bc"))
	f.set(false)
	focusSettle(f)
	if got := w.got(); len(got) != 3 {
		t.Fatalf("reported %q after a reset", got)
	}
}

func TestFocusReportFollowsModesAcrossReads(t *testing.T) {
	for _, parts := range [][]string{
		{"ab\x1b", "[?1004h"},
		{"\x1b[", "?1004h"},
		{"\x1b[?10", "04h"},
		{"\x1b[?1004", "h"},
	} {
		w := &focusWriter{}
		f := &focusReport{}
		f.attach(w)
		f.set(false)
		for _, p := range parts {
			f.scan([]byte(p))
		}
		focusSettle(f)
		if got := w.got(); len(got) != 1 || got[0] != "\x1b[O" {
			t.Errorf("%q: writes %q", parts, got)
		}
	}
	for _, s := range []string{"\x1b[?10040h", "\x1b[?2004h", "\x1b[1004h", "\x1b]1004h\x07"} {
		w := &focusWriter{}
		f := &focusReport{}
		f.attach(w)
		f.set(true)
		f.scan([]byte(s))
		focusSettle(f)
		if got := w.got(); len(got) != 0 {
			t.Errorf("%q turned the reports on: %q", s, got)
		}
	}
}

func TestFocusReportStopsWithThePTY(t *testing.T) {
	w := &focusWriter{fail: true}
	f := &focusReport{}
	f.attach(w)
	f.scan([]byte("\x1b[?1004h"))
	f.set(true)
	focusSettle(f)
	f.set(false)
	focusSettle(f)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.w != nil || f.flushing {
		t.Error("kept writing to a PTY that went")
	}
	var none *focusReport
	none.set(true)
	none.scan([]byte("\x1b[?1004h"))
	none.attach(w)
}

func TestTypedConnDropsTheViewsFocusReports(t *testing.T) {
	for _, tc := range []struct {
		in   string
		drop bool
	}{
		{"\x1b[I", true}, {"\x1b[O", true}, {"\x1b[A", false}, {"\x1b[Ix", false}, {"I", false},
	} {
		if isFocusReport([]byte(tc.in)) != tc.drop {
			t.Errorf("%q: drop %v", tc.in, !tc.drop)
		}
	}
}
