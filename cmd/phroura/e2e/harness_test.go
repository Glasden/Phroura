package e2e

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
	"phroura/internal/drive/drivetest"
	"phroura/internal/ui/locales"
)

var (
	appPath   = flag.String("app", "", "the terminal built with -tags e2e, phroura.exe (default: next to this binary)")
	outDir    = flag.String("out", "", "where the windows' logs and what failed windows showed go (default: e2e-out next to this binary)")
	sshConfig = flag.String("config", "", "the ssh config file with the test host")
	testHost  = flag.String("host", "", "the test host's alias in -config; its account must hold the file ~/"+markerFile)
)

// tx is the language the windows show, by MYGO_LOCALE.
var tx = locales.In("zh-Hans")

const (
	// testBuildName ends the title of a window of a build with -tags e2e.
	testBuildName = "Phroura E2E"
	// session is the tmux session a scenario shows first.
	session = "ph-e2e-1"
	// waitLong bounds what a step waits for. Long enough for a connection,
	// the helper's upload, and a retry after the connection came back.
	waitLong = 30 * time.Second
	// armDelay outlasts the 500 ms in which a card takes no click (DESIGN
	// §8 rule 4).
	armDelay = 700 * time.Millisecond
)

// appExe returns phroura.exe's path, or skips the test without one.
func appExe(t *testing.T) string {
	t.Helper()
	p := *appPath
	if p == "" {
		self, err := os.Executable()
		if err != nil {
			t.Skipf("no -app, and no path of this binary: %v", err)
		}
		p = filepath.Join(filepath.Dir(self), "phroura.exe")
	}
	if _, err := os.Stat(p); err != nil {
		t.Skipf("no terminal at %s: build it with scripts/build-windows.sh -e2e and run the scenarios on the Windows desktop", p)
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

// rig is what a scenario runs against: the test host, clean, with a control
// connection, and a directory on this machine for the terminal's data.
type rig struct {
	t      *testing.T
	exe    string
	srv    *server
	dir    string // the scenario's own directory on this machine
	data   string // the terminal's -data, in dir
	config string // the ssh config the terminal reads
	starts int
}

// newRig prepares a scenario, or skips it when it has nothing to run on.
func newRig(t *testing.T) *rig {
	t.Helper()
	exe := appExe(t)
	if *sshConfig == "" || *testHost == "" {
		t.Skip("no test host: give -config and -host (see the package's documentation)")
	}
	dir, err := os.MkdirTemp("", "phroura-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	// After the scenario's windows closed: cleanups run last to first.
	t.Cleanup(func() { removeDir(t, dir) })
	r := &rig{t: t, exe: exe, dir: dir, data: filepath.Join(dir, "data"), config: *sshConfig}
	r.srv = dialServer(t)
	r.srv.reset()
	return r
}

// removeDir removes a directory the terminal used. WebView2's processes
// outlive the window by a moment and keep files open meanwhile; what stays
// is in the system's temporary directory and fails nothing.
func removeDir(t *testing.T, dir string) {
	var err error
	for range 40 {
		if err = os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Logf("leaving %s: %v", dir, err)
}

// terminal is a window of the terminal under test.
type terminal struct {
	*drivetest.Window
	r *rig
}

// start starts the terminal with args, on this scenario's data and ssh
// config, and in the language tx speaks.
func (r *rig) start(args ...string) *terminal {
	r.t.Helper()
	r.closesOnRequest()
	r.starts++
	name := strings.NewReplacer("/", "-", "\\", "-").Replace(r.t.Name()) + "-" + strconv.Itoa(r.starts)
	w := drivetest.Open(r.t, r.exe, drive.Options{
		Args:    append([]string{"-config", r.config, "-data", r.data}, args...),
		Env:     []string{"MYGO_LOCALE=zh-Hans"},
		LogPath: outPath(r.t, "logs", name+".log"),
	}, outPath(r.t, "failures", name+".png"), waitLong)
	windows, err := w.C.Windows()
	if err != nil {
		r.t.Fatal(err)
	}
	for _, win := range windows {
		if !strings.HasSuffix(win.Title, testBuildName) {
			r.t.Fatalf("the window is titled %q, not as a build with -tags e2e", win.Title)
		}
	}
	return &terminal{Window: w, r: r}
}

// closesOnRequest makes closing the terminal end it, which is how a scenario's
// cleanup ends it (internal/drive), unless the settings the scenario wrote say
// what closing does: by default it would ask, and be killed.
func (r *rig) closesOnRequest() {
	r.t.Helper()
	file := filepath.Join(r.data, "settings.json")
	settings := map[string]any{"version": 1}
	switch raw, err := os.ReadFile(file); {
	case err == nil:
		if err := json.Unmarshal(raw, &settings); err != nil {
			r.t.Fatal(err)
		}
	case !os.IsNotExist(err):
		r.t.Fatal(err)
	}
	general, _ := settings["general"].(map[string]any)
	if _, said := general["closeAction"]; said {
		return
	}
	if general == nil {
		general = map[string]any{}
	}
	general["closeAction"] = "quit"
	settings["general"] = general
	r.writeSettings(settings)
}

// writeSettings replaces the terminal's settings file.
func (r *rig) writeSettings(settings map[string]any) {
	r.t.Helper()
	raw, err := json.Marshal(settings)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.MkdirAll(r.data, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.data, "settings.json"), raw, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// connect starts the terminal on the test host showing session, and waits
// until it is all up.
func (r *rig) connect(session string) *terminal {
	r.t.Helper()
	w := r.start("-host", *testHost, "-session", session)
	w.ready(0, session)
	return w
}

// ready waits for the connection and what comes with it after the log's
// line mark: the helper, channel A, the session's row and its terminal.
func (w *terminal) ready(mark int, session string) {
	w.T.Helper()
	w.WaitLog(mark, "helper ready")
	w.WaitLog(mark, "channel A: listening")
	w.connected()
	w.Shown("the row of "+session, sessionRow(session))
	w.Shown("the terminal of "+session, drive.ByKey(termKey(session)))
}

// connected waits for the status bar to say the host is connected.
func (w *terminal) connected() {
	w.T.Helper()
	w.Shown("the connected status", drive.ByLabelPrefix(tx.StatusConnectedPlain(*testHost)))
}

// reconnecting waits for the status bar to say it is reconnecting: the
// sentence's words before the attempt's number.
func (w *terminal) reconnecting() {
	w.T.Helper()
	w.Shown("the reconnecting status", drive.ByLabelPrefix(commonPrefix(tx.ConnReconnecting(1, 0), tx.ConnReconnecting(2, 5))))
}

// typeLine types a line into the terminal, focused, and runs it.
func (w *terminal) typeLine(session, line string) {
	w.T.Helper()
	w.FocusOn("the terminal", isTerm(session))
	if err := w.C.Type(line); err != nil {
		w.T.Fatal(err)
	}
	w.Key("Enter")
}

// checkedTab returns the label of the chosen tab of the terminals.
func (w *terminal) checkedTab() string {
	w.T.Helper()
	tree, err := w.C.Tree()
	if err != nil {
		w.T.Fatal(err)
	}
	for _, n := range tree.Find(drive.ByLabelPrefix("ph-").Role("tab")) {
		if n.Has("checked") {
			return n.Label
		}
	}
	return ""
}

// sessionRow finds a session's row in the left column.
func sessionRow(name string) drive.Selector { return drive.ByLabel(name).Role("button") }

// tabOf finds the tab named name, in any column: tabs read as their name
// and their close button's.
func tabOf(name string) drive.Selector {
	return drive.ByLabelPrefix(name + " " + tx.TabClose()).Role("tab")
}

// termKey is the key of a session's terminal.
func termKey(session string) string { return "term-" + session }

// isTerm is the terminal of session, as the focus's target.
func isTerm(session string) func(drive.Node) bool {
	return func(n drive.Node) bool { return n.KeyText() == termKey(session) }
}

func commonPrefix(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	return a[:i]
}

// unique returns text no earlier run left anywhere, as lower case hex.
func unique() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
