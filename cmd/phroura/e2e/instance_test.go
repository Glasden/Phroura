package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// instanceFile is the file an instance holds, in cmd/phroura/instance.go.
const instanceFile = "instance.lock"

// startAgain starts the terminal as the user does with one running, on the same
// data, and waits for that start to end by itself. It returns what it said.
func (r *rig) startAgain() string {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitLong)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.exe, "-config", r.config, "-data", r.data, "-host", *testHost, "-session", session)
	// Not the socket this run's own start was given (internal/drive).
	cmd.Env = append(os.Environ(), "MYGO_AUTOMATION=", "MYGO_LOCALE=zh-Hans")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("the second start: %v; output: %q", err, out)
	}
	return string(out)
}

// TestStartAgain checks starting the terminal while it runs: that start ends by
// itself, and the window comes back from the tray with its connection as it was.
// Another data directory is another instance.
func TestStartAgain(t *testing.T) {
	r := newRig(t)
	r.closeAsks()
	w := r.connect(session)
	w.requestClose()
	w.Shown("the close dialog", trayButton)
	w.Click(trayButton)
	w.inTray(true)
	mark := w.App.Mark()

	if out := r.startAgain(); !strings.Contains(out, "already running") {
		t.Errorf("the second start said %q", out)
	}
	w.inTray(false)
	w.connected()
	w.FocusOn("the terminal", isTerm(session))
	w.NoLog(mark, "helper ready", "the connection went on through the second start")

	// The window as a test leaves it open, with the scenarios beside it.
	data := r.data
	r.data = filepath.Join(r.dir, "other")
	other := r.start()
	r.data = data
	other.Close()
	w.connected()

	// It still asks, so the cleanup would wait on the dialog. The click waits
	// for the window afterwards, which is gone (TestCloseAsks).
	w.requestClose()
	w.Shown("the close dialog", closeButton)
	_ = w.C.Click(closeButton)
	w.exits()
}

// TestStartWaitsForTheLastOne checks a start while the last instance is still
// cleaning up, which holds its instance file then, with mygo's lock let go. The
// window waits for it, and then holds the file itself.
func TestStartWaitsForTheLastOne(t *testing.T) {
	r := newRig(t)
	if err := os.MkdirAll(r.data, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(r.data, instanceFile)
	release, err := drive.HoldFile(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	const cleanup = 3 * time.Second
	time.AfterFunc(cleanup, release)

	began := time.Now()
	w := r.connect(session)
	if took := time.Since(began); took < cleanup {
		t.Errorf("ready after %v, with the last instance cleaning up for %v", took, cleanup)
	}
	w.WaitLog(0, "waited for the last instance")
	if release, err := drive.HoldFile(file); err == nil {
		release()
		t.Error("the running instance does not hold its file")
	}
}
