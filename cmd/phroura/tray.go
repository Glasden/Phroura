package main

import (
	"encoding/binary"
	"errors"
	"log"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"

	"phroura/internal/app"
	"phroura/internal/ui/locales"
)

const (
	// trayID numbers the icon: the notification area keeps by this number,
	// across launches, whether the user shows it on the taskbar (mygo
	// docs/menus.md).
	trayID = "main"
	// trayBadgeDelay is how long after the window comes back from hiding the
	// badge goes on its taskbar button, which Explorer makes anew, a moment
	// after the window shows. It takes no badge before that, and mygo tells
	// no app of TaskbarButtonCreated.
	trayBadgeDelay = 500 * time.Millisecond
)

// HideToTray hides the window, leaving the icon in the notification area to
// bring it back (DESIGN §9.19). Without an icon the window could never come
// back, so then it only minimizes.
func (p *platform) HideToTray() {
	if err := p.addTray(); err != nil {
		log.Printf("tray unavailable (%T)", err)
		p.win.Minimize()
		return
	}
	p.win.Hide()
}

// addTray makes the icon, unless it is there: once the window is made, and
// again as the window goes to the tray, should that have failed. It stays
// until the window closes (ADR-0075). A click reaches OnClick and a right
// click opens the menu, on Windows, whether or not the icon has a menu.
func (p *platform) addTray() error {
	if p.tray != nil {
		return nil
	}
	icon, err := trayIcon(p.icon == app.IconLit)
	if err != nil {
		return err
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      trayID,
		Icon:    icon,
		ToolTip: trayTip(windowTitle(p.title), p.icon),
		Menu:    p.trayMenu(i18n.Locale()),
	})
	if err != nil {
		return err
	}
	tray.OnClick(p.showFromTray)
	p.tray = tray
	return nil
}

// trayMenu is the icon's menu, in locale's words.
func (p *platform) trayMenu(locale string) *mygo.Menu {
	tx := locales.In(locale)
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: tx.TrayShow(), Click: func(*mygo.MenuItem, *mygo.Window) { p.showFromTray() }},
		mygo.Separator(),
		{Label: tx.TrayQuit(), Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	})
}

// trayLocale says the menu in the language the app now shows: the icon stays
// while the user changes it in the window.
func (p *platform) trayLocale(locale string) {
	if p.tray != nil {
		p.tray.SetMenu(p.trayMenu(locale))
	}
}

// showFromTray brings the window to the front, from hiding too, once the
// menu's own loop is over.
func (p *platform) showFromTray() { p.Post(p.Activate) }

// cameBack puts the badge back on the taskbar button of a window that was
// hidden: the button went with it, and Explorer makes it anew.
func (p *platform) cameBack() {
	if p.icon == app.IconIdle {
		return
	}
	time.AfterFunc(trayBadgeDelay, func() {
		p.Post(func() {
			if p.icon != app.IconIdle && p.win.IsVisible() {
				p.setWindowIcon(p.icon)
			}
		})
	})
}

// removeTray removes the icon as the window closes: mygo leaves it to the
// notification area, which goes on showing the icon of an app that ended until
// the pointer passes over it.
func (p *platform) removeTray() {
	if p.tray != nil {
		p.tray.Destroy()
		p.tray = nil
	}
}

// SetIcon shows state (DESIGN §9.18, ADR-0070) on the window, its taskbar
// button and the tray's icon, which has no dot: it is lit while requests or
// agents wait, and its tooltip tells both states. It never activates the
// window.
func (p *platform) SetIcon(state app.IconState) {
	p.icon = state
	p.setWindowIcon(state)
	if p.tray == nil {
		return
	}
	p.tray.SetToolTip(trayTip(windowTitle(p.title), state))
	icon, err := trayIcon(state == app.IconLit)
	if err == nil {
		err = p.tray.SetIcon(icon, false)
	}
	if err != nil {
		log.Printf("tray icon failed (%T)", err)
	}
}

// trayTip is what the icon's tooltip says: what waits or came first, since
// a tooltip cuts what is too long, and a terminal's title may be.
func trayTip(title string, state app.IconState) string {
	switch state {
	case app.IconLit:
		return locales.AppIconWaiting() + "\n" + title
	case app.IconUpdated:
		return locales.AppIconUpdated() + "\n" + title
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
