// Package drivetest holds the steps of scenarios that drive a window
// through internal/drive from a Go test: what they wait for, click and
// press, failing the test when it does not come.
package drivetest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// Settle is how long NoLog lets the window go on before it checks that
// something did not happen.
const Settle = 500 * time.Millisecond

// Window is an application's window, started for one test.
type Window struct {
	T   *testing.T
	App *drive.App
	C   *drive.Client
	// Wait bounds what a step waits for: a log line, an element, the focus,
	// the process's exit. Generous, as the desktop may be busy; a passing
	// step waits only for a frame or two.
	Wait time.Duration
}

// Open starts exe in a process of its own and closes it when the test
// ends. When the test failed, it leaves what the window showed in failure,
// a capture, and next to it the element tree, with .txt for its extension.
func Open(t *testing.T, exe string, opt drive.Options, failure string, wait time.Duration) *Window {
	t.Helper()
	app, err := drive.Start(exe, opt)
	if err != nil {
		t.Fatal(err)
	}
	w := &Window{T: t, App: app, C: app.Client(), Wait: wait}
	t.Cleanup(func() {
		if t.Failed() {
			w.keepFailure(failure)
		}
		if err := w.App.Close(w.Wait); err != nil {
			t.Errorf("closing the window: %v", err)
		}
	})
	return w
}

// keepFailure leaves what a failed test's window shows, unless it closed.
func (w *Window) keepFailure(path string) {
	select {
	case <-w.App.Exited():
		return
	default:
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.T.Logf("keeping the failed window: %v", err)
		return
	}
	if _, _, err := w.C.CaptureFile(path); err != nil {
		w.T.Logf("capturing the failed window: %v", err)
	}
	tree, err := w.C.Tree()
	if err != nil {
		w.T.Logf("reading the failed window's elements: %v", err)
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "focus %s\n", tree.Focus)
	for _, n := range tree.Nodes {
		fmt.Fprintf(&b, "%s %s key=%s %q %v\n", n.ID, n.Role, n.KeyText(), n.Label, n.States)
	}
	name := strings.TrimSuffix(path, filepath.Ext(path)) + ".txt"
	if err := os.WriteFile(name, []byte(b.String()), 0o644); err != nil {
		w.T.Logf("keeping the failed window's elements: %v", err)
	}
}

// Close closes the window now, as the user does, and waits for the process
// to end.
func (w *Window) Close() {
	w.T.Helper()
	if err := w.App.Close(w.Wait); err != nil {
		w.T.Fatalf("closing the window: %v", err)
	}
}

// WaitLog waits for a line containing substr that the window logged after
// mark (App.Mark).
func (w *Window) WaitLog(mark int, substr string) string {
	w.T.Helper()
	line, err := w.App.WaitLog(mark, substr, w.Wait)
	if err != nil {
		w.T.Fatalf("waiting for %q in the window's log: %v", substr, err)
	}
	return line
}

// NoLog fails the test when the window logged a line containing substr
// after mark, once it had Settle to do so.
func (w *Window) NoLog(mark int, substr, why string) {
	w.T.Helper()
	time.Sleep(Settle)
	for _, line := range w.App.Lines()[mark:] {
		if strings.Contains(line, substr) {
			w.T.Errorf("%s: the window logged %q", why, line)
		}
	}
}

// WaitFor waits until cond holds of the window's element tree.
func (w *Window) WaitFor(desc string, cond func(*drive.Tree) bool) *drive.Tree {
	w.T.Helper()
	tree, err := w.C.WaitFor(desc, cond, w.Wait)
	if err != nil {
		w.T.Fatal(err)
	}
	return tree
}

// Shown waits for an element s finds.
func (w *Window) Shown(desc string, s drive.Selector) {
	w.T.Helper()
	w.WaitFor(desc, func(t *drive.Tree) bool { return len(t.Find(s)) > 0 })
}

// Gone waits until no element s finds shows.
func (w *Window) Gone(desc string, s drive.Selector) {
	w.T.Helper()
	w.WaitFor(desc, func(t *drive.Tree) bool { return len(t.Find(s)) == 0 })
}

// FocusOn waits for the focus to be on the element match accepts, desc.
// mygo tells the focus only while the window has the system's: on nothing,
// the window may have lost it, which spoils the run rather than failing
// the view, and the message says so.
func (w *Window) FocusOn(desc string, match func(drive.Node) bool) {
	w.T.Helper()
	tree, err := w.C.WaitFor("the focus on "+desc, func(t *drive.Tree) bool {
		n, ok := t.Focused()
		return ok && match(n)
	}, w.Wait)
	if err == nil {
		return
	}
	if tree == nil {
		tree, _ = w.C.Tree()
	}
	if tree != nil {
		if n, ok := tree.Focused(); ok {
			w.T.Fatalf("the focus is on %s %q (key %s), want it on %s", n.Role, n.Label, n.KeyText(), desc)
		}
	}
	w.T.Fatalf("the focus is on nothing, want it on %s; if anything clicked into the window or away from it during the run, the run is spoilt: run it again, hands off", desc)
}

// Click clicks the element s finds.
func (w *Window) Click(s drive.Selector) {
	w.T.Helper()
	if err := w.C.Click(s); err != nil {
		w.T.Fatal(err)
	}
}

// ClickAt clicks a point of the window's content.
func (w *Window) ClickAt(x, y float64) {
	w.T.Helper()
	if err := w.C.ClickAt(x, y); err != nil {
		w.T.Fatal(err)
	}
}

// Key presses and releases a key, as menu accelerators write it.
func (w *Window) Key(accel string) {
	w.T.Helper()
	if err := w.C.PressKey(accel); err != nil {
		w.T.Fatal(err)
	}
}

// One returns the only element s finds in the window's tree now.
func (w *Window) One(s drive.Selector) drive.Node {
	w.T.Helper()
	tree, err := w.C.Tree()
	if err != nil {
		w.T.Fatal(err)
	}
	n, err := tree.One(s)
	if err != nil {
		w.T.Fatal(err)
	}
	return n
}
