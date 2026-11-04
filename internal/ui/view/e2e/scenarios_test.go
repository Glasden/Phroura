package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
	"phroura/internal/ui/view"
)

// TestDrawerFocus is view's TestDrawerFocus in the real window: the focus
// goes into the drawer the user expands and back to the terminal as it
// collapses, by Esc, by the scrim, and by Esc with the focus on nothing;
// with the terminal focused, Esc is the terminal's, where it interrupts the
// agent, and the drawer stays (DESIGN §8 rule 6).
func TestDrawerFocus(t *testing.T) {
	w := open(t, "main-bar", "-e2e.term")
	w.FocusOn("the terminal", isTerm)

	w.expand()
	w.FocusOn("the collapse button", isCollapse)
	mark := w.App.Mark()
	w.Key("Escape")
	w.WaitLog(mark, "expanded=false")
	w.FocusOn("the terminal", isTerm)
	w.NoLog(mark, "terminal key", "Esc with the collapse button focused reached the terminal")

	// The scrim, over the island above the drawer.
	w.expand()
	scrim := w.One(drive.ByKey("scrim"))
	mark = w.App.Mark()
	w.ClickAt(scrim.Bounds.X+scrim.Bounds.Width-40, scrim.Bounds.Y+40)
	w.WaitLog(mark, "expanded=false")
	w.FocusOn("the terminal", isTerm)

	// A click on the drawer's title, off its controls, leaves the focus on
	// nothing; Esc still collapses the drawer.
	w.expand()
	w.Click(drive.ByLabel(tx.DrawerTitle()))
	w.WaitFor("the focus on nothing", func(t *drive.Tree) bool { return t.Focus == "" })
	mark = w.App.Mark()
	w.Key("Escape")
	w.WaitLog(mark, "expanded=false")
	w.FocusOn("the terminal", isTerm)

	// The terminal clicked with the drawer expanded: Esc is the terminal's.
	w.expand()
	w.Click(drive.ByKey("term"))
	w.FocusOn("the terminal", isTerm)
	mark = w.App.Mark()
	w.Key("Escape")
	w.WaitLog(mark, "terminal key Escape")
	w.NoLog(mark, "expanded=false", "Esc in the terminal collapsed the drawer")
	w.FocusOn("the terminal", isTerm)
}

// TestCardFocus is view's TestCardFocus in the real window: allowing a
// request gives the focus back to where the user works, the terminal, or
// the collapse button of the expanded drawer.
func TestCardFocus(t *testing.T) {
	for _, tc := range []struct {
		name, screen, want string
		match              func(drive.Node) bool
	}{
		{"peek", "main-peek", "the terminal", isTerm},
		{"expanded", "main-expanded", "the collapse button", isCollapse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := open(t, tc.screen, "-e2e.term")
			w.FocusOn("the terminal", isTerm)
			w.Shown("the card", drive.ByLabel(tx.CardAllow()))
			time.Sleep(armDelay)
			mark := w.App.Mark()
			w.Click(drive.ByLabel(tx.CardAllow()))
			w.WaitLog(mark, fmt.Sprintf("action kind=%d ", view.DoAllow))
			w.Gone("the card", drive.ByLabel(tx.CardAllow()))
			w.FocusOn(tc.want, tc.match)
		})
	}
}

// TestLaterFocus is view's TestLaterFocus in the real window: putting a
// card off gives the focus back to the terminal.
func TestLaterFocus(t *testing.T) {
	w := open(t, "main-peek", "-e2e.term")
	w.FocusOn("the terminal", isTerm)
	w.Shown("the card", drive.ByLabel(tx.CardLater()))
	time.Sleep(armDelay)
	w.Click(drive.ByLabel(tx.CardLater()))
	w.Gone("the card", drive.ByLabel(tx.CardAllow()))
	w.FocusOn("the terminal", isTerm)
}

// TestRequestsDoNotTakeOver checks AGENTS.md invariant 4 in the real
// window: a request coming in leaves the focus where it was, the chosen
// tab as it was, and the keys going where they went: to the terminal, or
// with the drawer expanded, to its collapse button, the drawer staying.
func TestRequestsDoNotTakeOver(t *testing.T) {
	inject := filepath.Join(t.TempDir(), "inject")
	w := open(t, "main-bar", "-e2e.term", "-e2e.inject", inject)
	tree := w.WaitFor("the first frame", func(t *drive.Tree) bool { return len(t.Nodes) > 0 })
	tabs := selectedTabs(tree)
	w.FocusOn("the terminal", isTerm)

	request := func() {
		t.Helper()
		mark := w.App.Mark()
		if err := os.WriteFile(inject, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		w.WaitLog(mark, "injected request")
	}

	request()
	w.Shown("the card", drive.ByLabel(tx.CardAllow()))
	time.Sleep(settle)
	w.FocusOn("the terminal", isTerm)
	mark := w.App.Mark()
	w.Key("Escape")
	w.WaitLog(mark, "terminal key Escape")
	if now := selectedTabs(w.WaitFor("a frame", func(*drive.Tree) bool { return true })); now != tabs {
		t.Errorf("the chosen tabs went from %s to %s with the request", tabs, now)
	}

	w.expand()
	w.FocusOn("the collapse button", isCollapse)
	mark = w.App.Mark()
	request()
	w.WaitFor("both cards", func(t *drive.Tree) bool { return len(t.Find(drive.ByLabel(tx.CardAllow()))) >= 2 })
	w.NoLog(mark, "expanded=false", "a request collapsed the drawer")
	w.FocusOn("the collapse button", isCollapse)
}

// TestImageZoomKeys opens the full-window image view with the focus in a real
// terminal, as an image the user opens by a link in it does: the keys are the
// view's while it shows, Ctrl+C above all, an interrupt in the terminal, and
// the focus goes back to the terminal as it closes (DESIGN §9.11.4).
func TestImageZoomKeys(t *testing.T) {
	trigger := filepath.Join(t.TempDir(), "zoom")
	w := open(t, "image-tab", "-e2e.term", "-e2e.zoom", trigger)
	w.FocusOn("the terminal", isTerm)
	closeButton := func(n drive.Node) bool { return n.Label == tx.ImageZoomClose() }

	mark := w.App.Mark()
	if err := os.WriteFile(trigger, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w.WaitLog(mark, "enlarged the image")
	w.FocusOn("the view's close button", closeButton)

	mark = w.App.Mark()
	w.Key("Ctrl+C")
	w.WaitLog(mark, fmt.Sprintf("action kind=%d", view.DoImageCopy))
	w.Key("Ctrl+S")
	w.WaitLog(mark, fmt.Sprintf("action kind=%d", view.DoFileDownload))
	w.NoLog(mark, "terminal key", "the view's keys reached the terminal")

	w.Key("Escape")
	w.Gone("the view", drive.ByLabel(tx.ImageZoomClose()))
	w.FocusOn("the terminal", isTerm)
	w.NoLog(mark, "terminal key", "the view's Esc reached the terminal")
}

// TestScreens captures every reference screen, dark and light, in the
// window with the system's fonts and scaling, under -out's screens with
// the names of docs/screens, for a person to compare. It checks nothing
// itself: the reference images are for people (DESIGN §12 level 2).
func TestScreens(t *testing.T) {
	exe := appExe(t)
	list, err := exec.Command(exe, "-e2e.list").Output()
	if err != nil {
		t.Fatalf("listing the screens: %v", err)
	}
	names := strings.Fields(string(list))
	if len(names) == 0 {
		t.Fatal("view-e2e lists no screens")
	}
	for _, name := range names {
		for _, mode := range []string{"dark", "light"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				var args []string
				if mode == "light" {
					args = append(args, "-e2e.light")
				}
				w := open(t, name, args...)
				w.WaitFor("the first frame", func(t *drive.Tree) bool { return len(t.Nodes) > 0 })
				if _, _, err := w.C.CaptureFile(outPath(t, "screens", name+"-"+mode+"-zh-Hans.png")); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
