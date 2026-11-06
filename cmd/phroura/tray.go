package main

import (
	"encoding/binary"
	"errors"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"

	"phroura/internal/ui/locales"
)

const (
	// trayID numbers the icon, which is made anew each time the window goes
	// to the tray: the notification area keeps by this number whether the
	// user shows it on the taskbar (mygo docs/menus.md).
	trayID = "main"
	// trayBadgeDelay is how long after the window comes back the badge goes
	// on its taskbar button, which Explorer makes anew, a moment after the
	// window shows. It takes no badge before that, and mygo tells no app of
	// TaskbarButtonCreated.
	trayBadgeDelay = 500 * time.Millisecond
)

// HideToTray hides the window behind an icon in the notification area, which
// exists only while the window is hidden (DESIGN §9.19). Without an icon the
// window could never come back, so then it only minimizes.
func (p *platform) HideToTray() {
	if err := p.addTray(); err != nil {
		log.Printf("tray unavailable (%T)", err)
		p.win.Minimize()
		return
	}
	p.win.Hide()
}

// addTray makes the icon, unless it is there. Its menu's words stay right: the
// language is chosen in the window, which is hidden as long as the icon shows.
// A click and the menu's first item leave the menu's own loop before showing
// the window, as that removes the icon. A click reaches OnClick and a right
// click opens the menu, on Windows, whether or not the icon has a menu.
func (p *platform) addTray() error {
	if p.tray != nil {
		return nil
	}
	icon, err := trayIcon(p.lit)
	if err != nil {
		return err
	}
	tx := locales.In(i18n.Locale())
	show := func() { p.Post(p.Activate) }
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      trayID,
		Icon:    icon,
		ToolTip: trayTip(windowTitle(p.title), p.lit),
		Menu: mygo.NewMenu([]*mygo.MenuItem{
			{Label: tx.TrayShow(), Click: func(*mygo.MenuItem, *mygo.Window) { show() }},
			mygo.Separator(),
			{Label: tx.TrayQuit(), Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		}),
	})
	if err != nil {
		return err
	}
	tray.OnClick(show)
	p.tray = tray
	return nil
}

// leaveTray removes the icon as the window came back.
func (p *platform) leaveTray() {
	if p.tray == nil {
		return
	}
	p.removeTray()
	if p.lit {
		time.AfterFunc(trayBadgeDelay, func() {
			p.Post(func() {
				if p.lit && p.tray == nil && p.win.IsVisible() {
					p.setWindowIconLit(true)
				}
			})
		})
	}
}

// removeTray removes the icon: mygo leaves it to the notification area, which
// goes on showing the icon of an app that ended until the pointer passes over it.
func (p *platform) removeTray() {
	if p.tray != nil {
		p.tray.Destroy()
		p.tray = nil
	}
}

// SetIconLit shows the lit app icon while requests wait for the user, or the
// idle one (DESIGN §9.18), on the window and on the tray's icon. It never
// activates the window.
func (p *platform) SetIconLit(lit bool) {
	p.lit = lit
	p.setWindowIconLit(lit)
	if p.tray == nil {
		return
	}
	p.tray.SetToolTip(trayTip(windowTitle(p.title), lit))
	icon, err := trayIcon(lit)
	if err == nil {
		err = p.tray.SetIcon(icon, false)
	}
	if err != nil {
		log.Printf("tray icon failed (%T)", err)
	}
}

// trayTip is what the icon's tooltip says: requests waiting first, since a
// tooltip cuts what is too long, and a terminal's title may be.
func trayTip(title string, lit bool) string {
	if lit {
		return locales.AppIconWaiting() + "\n" + title
	}
	return title
}

// groupIconID picks the image of an icon group, a GRPICONDIR as
// scripts/appicon/build.py writes one, to show at size: the smallest at least
// that big, which the shell scales down, or else the largest.
func groupIconID(group []byte, size int) (uint16, error) {
	const header, entry = 6, 14
	if len(group) < header {
		return 0, errors.New("short icon group")
	}
	n := int(binary.LittleEndian.Uint16(group[4:]))
	if n == 0 || len(group) < header+n*entry {
		return 0, errors.New("short icon group")
	}
	var id uint16
	best := 0
	for i := range n {
		e := group[header+entry*i:]
		dim := int(e[0])
		if dim == 0 {
			dim = 256
		}
		if best == 0 || best < size && dim > best || dim >= size && dim < best {
			best, id = dim, binary.LittleEndian.Uint16(e[12:])
		}
	}
	return id, nil
}
