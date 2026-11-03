package e2e

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
	"phroura/internal/ui/locales"
)

var (
	appPath = flag.String("app", "", "the reference screens' window, view-e2e.exe (default: next to this binary)")
	outDir  = flag.String("out", "", "where the screenshots and the windows' logs go (default: e2e-out next to this binary)")
)

// tx is the language the windows show: zh-Hans, as docs/screens.
var tx = locales.In("zh-Hans")

const (
	// waitLong bounds what a step waits for: a log line, an element, the
	// focus. Generous, as the desktop may be busy; a passing step waits
	// only for a frame or two.
	waitLong = 10 * time.Second
	// armDelay outlasts the 500 ms in which a card takes no click (DESIGN
	// §8 rule 4).
	armDelay = 700 * time.Millisecond
	// settle is how long a scenario lets the window go on before it checks
	// that something did not happen.
	settle = 500 * time.Millisecond
)

// appExe returns view-e2e's path, or skips the test without one.
func appExe(t *testing.T) string {
	t.Helper()
	p := *appPath
	if p == "" {
		self, err := os.Executable()
		if err != nil {
			t.Skipf("no -app, and no path of this binary: %v", err)
		}
		p = filepath.Join(filepath.Dir(self), "view-e2e.exe")
	}
	if _, err := os.Stat(p); err != nil {
		t.Skipf("no reference window at %s: build it with scripts/build-view-e2e.sh and run the scenarios on the Windows desktop", p)
	}
	return p
}

// outPath returns the path of a file the run leaves, under -out, making
// its directory.
func outPath(t *testing.T, elem ...string) string {
	t.Helper()
	dir := *outDir
	if dir == "" {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		dir = filepath.Join(filepath.Dir(self), "e2e-out")
	}
	p := filepath.Join(append([]string{dir}, elem...)...)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// window is a reference screen's window, started for one test.
type window struct {
	t   *testing.T
	app *drive.App
	c   *drive.Client
}

// open starts view-e2e showing screen in a process of its own, closes it
// when the test ends, and keeps what it logged, with a capture of the
// window when the test failed.
func open(t *testing.T, screen string, args ...string) *window {
	t.Helper()
	exe := appExe(t)
	name := strings.NewReplacer("/", "-", "\\", "-").Replace(t.Name())
	app, err := drive.Start(exe, drive.Options{
		Args:    append([]string{"-e2e.screen", screen, "-e2e.locale", "zh-Hans"}, args...),
		LogPath: outPath(t, "logs", name+".log"),
	})
	if err != nil {
		t.Fatal(err)
	}
	w := &window{t: t, app: app, c: app.Client()}
	t.Cleanup(func() {
		if t.Failed() {
			if _, _, err := w.c.CaptureFile(outPath(t, "failures", name+".png")); err != nil {
				t.Logf("capturing the failed window: %v", err)
			}
		}
		if err := app.Close(waitLong); err != nil {
			t.Errorf("closing the window: %v", err)
		}
	})
	return w
}

// waitLog waits for a line containing substr that the window logged after
// mark (App.Mark).
func (w *window) waitLog(mark int, substr string) string {
	w.t.Helper()
	line, err := w.app.WaitLog(mark, substr, waitLong)
	if err != nil {
		w.t.Fatalf("waiting for %q in the window's log: %v", substr, err)
	}
	return line
}

// noLog fails the test when the window logged a line containing substr
// after mark, once it had settle to do so.
func (w *window) noLog(mark int, substr, why string) {
	w.t.Helper()
	time.Sleep(settle)
	for _, line := range w.app.Lines()[mark:] {
		if strings.Contains(line, substr) {
			w.t.Errorf("%s: the window logged %q", why, line)
		}
	}
}

// waitFor waits until cond holds of the window's element tree.
func (w *window) waitFor(desc string, cond func(*drive.Tree) bool) *drive.Tree {
	w.t.Helper()
	tree, err := w.c.WaitFor(desc, cond, waitLong)
	if err != nil {
		w.t.Fatal(err)
	}
	return tree
}

// shown waits for an element s finds.
func (w *window) shown(desc string, s drive.Selector) {
	w.t.Helper()
	w.waitFor(desc, func(t *drive.Tree) bool { return len(t.Find(s)) > 0 })
}

// gone waits until no element s finds shows.
func (w *window) gone(desc string, s drive.Selector) {
	w.t.Helper()
	w.waitFor(desc, func(t *drive.Tree) bool { return len(t.Find(s)) == 0 })
}

// focusOn waits for the focus to be on the element match accepts, desc.
// mygo tells the focus only while the window has the system's: on nothing,
// the window may have lost it, which spoils the run rather than failing
// the view, and the message says so.
func (w *window) focusOn(desc string, match func(drive.Node) bool) {
	w.t.Helper()
	tree, err := w.c.WaitFor("the focus on "+desc, func(t *drive.Tree) bool {
		n, ok := t.Focused()
		return ok && match(n)
	}, waitLong)
	if err == nil {
		return
	}
	if tree == nil {
		tree, _ = w.c.Tree()
	}
	if tree != nil {
		if n, ok := tree.Focused(); ok {
			w.t.Fatalf("the focus is on %s %q (key %s), want it on %s", n.Role, n.Label, n.KeyText(), desc)
		}
	}
	w.t.Fatalf("the focus is on nothing, want it on %s; if anything clicked into the window or away from it during the run, the run is spoilt: run it again, hands off", desc)
}

// click clicks the element s finds.
func (w *window) click(s drive.Selector) {
	w.t.Helper()
	if err := w.c.Click(s); err != nil {
		w.t.Fatal(err)
	}
}

// clickAt clicks a point of the window's content.
func (w *window) clickAt(x, y float64) {
	w.t.Helper()
	if err := w.c.ClickAt(x, y); err != nil {
		w.t.Fatal(err)
	}
}

// key presses and releases a key, as menu accelerators write it.
func (w *window) key(accel string) {
	w.t.Helper()
	if err := w.c.PressKey(accel); err != nil {
		w.t.Fatal(err)
	}
}

// one returns the only element s finds in the window's tree now.
func (w *window) one(s drive.Selector) drive.Node {
	w.t.Helper()
	tree, err := w.c.Tree()
	if err != nil {
		w.t.Fatal(err)
	}
	n, err := tree.One(s)
	if err != nil {
		w.t.Fatal(err)
	}
	return n
}

// expand expands the drawer from its bar, as the user does.
func (w *window) expand() {
	w.t.Helper()
	mark := w.app.Mark()
	w.click(drive.ByLabel(tx.DrawerExpand()))
	w.waitLog(mark, "expanded=true")
}

// isTerm is the real terminal, keyed "term" by view-e2e.
func isTerm(n drive.Node) bool { return n.KeyText() == "term" }

// isCollapse is the drawer's collapse button, not the scrim over the
// island, which says the same.
func isCollapse(n drive.Node) bool {
	return n.Role == "button" && n.Label == tx.DrawerCollapse() && n.KeyText() != "scrim"
}

// selectedTabs lists the labels of the tabs shown as chosen.
func selectedTabs(t *drive.Tree) string {
	var tabs []string
	for _, n := range t.Nodes {
		if n.Role == "tab" && n.Has("selected") {
			tabs = append(tabs, n.Label)
		}
	}
	return fmt.Sprintf("%q", tabs)
}
