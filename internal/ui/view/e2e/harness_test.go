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
	"phroura/internal/drive/drivetest"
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
	settle = drivetest.Settle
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
type window struct{ *drivetest.Window }

// open starts view-e2e showing screen in a process of its own, closes it
// when the test ends, and keeps what it logged, with what the window showed
// when the test failed.
func open(t *testing.T, screen string, args ...string) *window {
	t.Helper()
	name := strings.NewReplacer("/", "-", "\\", "-").Replace(t.Name())
	return &window{drivetest.Open(t, appExe(t), drive.Options{
		Args:    append([]string{"-e2e.screen", screen, "-e2e.locale", "zh-Hans"}, args...),
		LogPath: outPath(t, "logs", name+".log"),
	}, outPath(t, "failures", name+".png"), waitLong)}
}

// expand expands the drawer from its bar, as the user does.
func (w *window) expand() {
	w.T.Helper()
	mark := w.App.Mark()
	w.Click(drive.ByLabel(tx.DrawerExpand()))
	w.WaitLog(mark, "expanded=true")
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
