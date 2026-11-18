package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
)

// trayIconID is the tray icon's ID in cmd/phroura/tray.go.
const trayIconID = "main"

// closeAsks has the terminal ask what closing it does, as it does unless told.
func (r *rig) closeAsks() {
	r.t.Helper()
	r.writeSettings(map[string]any{"version": 1, "general": map[string]any{"closeAction": "ask"}})
}

// requestClose closes the window as its close button does.
func (w *terminal) requestClose() {
	w.T.Helper()
	if err := w.App.RequestClose(); err != nil {
		w.T.Fatal(err)
	}
}

// exits waits for the process to end, by itself.
func (w *terminal) exits() {
	w.T.Helper()
	select {
	case <-w.App.Exited():
	case <-time.After(w.Wait):
		w.T.Fatal("the terminal did not end")
	}
}

// inTray waits for the window to hide, or to show, with the icon there either
// way (ADR-0075). The element tree says nothing while it hides, as no frames
// come.
func (w *terminal) inTray(want bool) {
	w.T.Helper()
	w.r.srv.until("the window in the tray: "+map[bool]string{true: "yes", false: "no"}[want], func() bool {
		windows, err := w.C.Windows()
		if err != nil || len(windows) == 0 {
			return false
		}
		return windows[0].Visible != want && w.App.TrayIconShown(trayIconID)
	})
}

// clickTray brings the window back as a click on the icon does.
func (w *terminal) clickTray() {
	w.T.Helper()
	if err := w.App.ClickTrayIcon(trayIconID); err != nil {
		w.T.Fatal(err)
	}
	w.inTray(false)
}

// settingOnDisk waits for the settings file to say what closing does.
func (r *rig) settingOnDisk(action string) {
	r.t.Helper()
	want := `"closeAction":"` + action + `"`
	r.srv.until("the setting on disk: "+action, func() bool {
		raw, err := os.ReadFile(filepath.Join(r.data, "settings.json"))
		return err == nil && strings.Contains(strings.ReplaceAll(string(raw), " ", ""), want)
	})
}

var (
	closeButton = drive.ByLabel(tx.CloseWindowQuit()).Role("button")
	trayButton  = drive.ByLabel(tx.CloseWindowTray()).Role("button")
)

// TestCloseAsks checks the close dialog on the real window's close: it takes the
// keyboard and gives it back, closing ends the process, and "don't ask again"
// holds for the next run.
func TestCloseAsks(t *testing.T) {
	r := newRig(t)
	r.closeAsks()
	w := r.connect(session)
	w.FocusOn("the terminal", isTerm(session))

	w.requestClose()
	w.Shown("the close dialog", trayButton)
	w.FocusOn("the dialog's main action", func(n drive.Node) bool { return n.Label == tx.CloseWindowTray() })
	w.Key("Escape")
	w.Gone("the close dialog", trayButton)
	w.FocusOn("the terminal", isTerm(session))

	w.requestClose()
	w.Shown("the close dialog", closeButton)
	w.Click(drive.ByLabel(tx.CloseWindowRemember()))
	// The click waits for the window afterwards, which is gone: the process
	// ending says it worked, and is all that can.
	_ = w.C.Click(closeButton)
	w.exits()
	r.settingOnDisk("quit")

	w = r.connect(session)
	w.requestClose()
	w.exits()
}

// TestCloseToTray checks the window going to the tray and back: channel A and
// the connection stay as they were, the icon is there all along, and the
// setting, from the dialog or the settings page, decides the next close.
func TestCloseToTray(t *testing.T) {
	r := newRig(t)
	r.closeAsks()
	w := r.connect(session)
	mark := w.App.Mark()
	// The icon is there before the window ever hid (ADR-0075).
	w.inTray(false)

	// This once: closing the window that came back asks again.
	w.requestClose()
	w.Shown("the close dialog", trayButton)
	w.Click(trayButton)
	w.inTray(true)
	r.srv.must(helper + " ping")
	w.clickTray()
	w.connected()
	w.Shown("the terminal", drive.ByKey(termKey(session)))
	w.NoLog(mark, "helper ready", "the connection went on through the tray")

	// From now on: it goes there without asking.
	w.requestClose()
	w.Shown("the close dialog", trayButton)
	w.Click(drive.ByLabel(tx.CloseWindowRemember()))
	w.Click(trayButton)
	w.inTray(true)
	r.settingOnDisk("tray")
	w.clickTray()
	w.Gone("the close dialog", trayButton)
	w.requestClose()
	w.inTray(true)
	w.clickTray()
	w.Gone("the close dialog", trayButton)

	// The setting's other way: closing ends the process, without an icon left.
	w.Click(drive.ByLabel(tx.SidebarSettings()).Role("button"))
	w.Click(drive.ByLabel(tx.CloseWindowQuit()))
	r.settingOnDisk("quit")
	w.requestClose()
	w.exits()
}

// TestCloseHiddenEnds checks another program closing the window in the tray: it
// ends the process, as nothing shows to ask in, and hiding it again would keep
// the process for ever.
func TestCloseHiddenEnds(t *testing.T) {
	r := newRig(t)
	r.closeAsks()
	w := r.connect(session)
	w.requestClose()
	w.Shown("the close dialog", trayButton)
	w.Click(trayButton)
	w.inTray(true)
	if err := w.App.CloseHidden(); err != nil {
		t.Fatal(err)
	}
	w.exits()
}
