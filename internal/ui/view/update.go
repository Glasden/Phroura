package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// UpdateState is where the dev channel's update stands (ADR-0036).
type UpdateState int

const (
	// UpdateOff: this build has no dev channel, and nothing shows.
	UpdateOff UpdateState = iota
	// UpdateBlocked: a build of the dev channel installed where it cannot
	// replace itself; it never checks.
	UpdateBlocked
	// UpdateUnknown: not checked on this connection yet, or offline.
	UpdateUnknown
	UpdateChecking
	// UpdateCurrent: the server has no build newer than this one.
	UpdateCurrent
	// UpdateUnpublished: nothing was ever published on the server.
	UpdateUnpublished
	// UpdateCheckFailed: the last check failed; DoCheckUpdate tries again.
	UpdateCheckFailed
	// UpdateAvailable: Version is newer; DoInstallUpdate installs it.
	UpdateAvailable
	// UpdateInstalling: downloading and checking Version, Progress of 1.
	UpdateInstalling
	// UpdateInstallFailed: installing Version failed, and the running
	// build is as it was; DoInstallUpdate tries again.
	UpdateInstallFailed
	// UpdateRestarting: Version is installed; the terminal quits and
	// starts it.
	UpdateRestarting
)

// Update is the dev channel's state (ADR-0036).
type Update struct {
	State UpdateState
	// Version and Notes are the newer build's while one is offered
	// (Offered): what the server's manifest says, cleaned where shown.
	Version, Notes string
	Progress       float64
}

// Offered reports whether a newer build is known.
func (u Update) Offered() bool { return u.State >= UpdateAvailable }

// installable reports whether the user can install the offered build now:
// it downloads over the connection.
func (u Update) installable(m *Model) bool {
	return (u.State == UpdateAvailable || u.State == UpdateInstallFailed) && m.Host.State == ConnConnected
}

// statusUpdate is the dev channel's quiet entry at the right of the status
// bar (ADR-0036): a newer build, the install's progress. It never takes the
// keyboard or pops anything up; the button opens About, where the notes
// and the install button are.
func statusUpdate(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	u := m.Update
	version := textsafe.Line(u.Version, 40)
	switch u.State {
	case UpdateAvailable, UpdateInstallFailed:
		if widget.Button(c, widget.Ghost, tx.UpdateStatusAvailable(version), widget.Icon(icons.Download), widget.Compact()).
			Shrink(1).MinWidth(0).Clicked() {
			m.Page = PageSettings
			m.openGroup(setAbout)
		}
	case UpdateInstalling:
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			icon(c, icons.Download, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.UpdateStatusInstalling(version), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			widget.Progress(c, 64, u.Progress)
		})
	case UpdateRestarting:
		text(c, tx.UpdateStatusRestarting(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
	}
}

// updateItem is About's row of the dev channel (ADR-0036): where the
// update stands, and the button that checks or installs.
func updateItem(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	u := m.Update
	online := m.Host.State == ConnConnected
	version := textsafe.Line(u.Version, 40)
	var note string
	switch u.State {
	case UpdateBlocked:
		note = tx.UpdateBlocked()
	case UpdateUnknown:
		note = tx.UpdateUnknown()
		if online {
			note = tx.UpdateNotChecked()
		}
	case UpdateChecking:
		note = tx.UpdateChecking()
	case UpdateCurrent:
		note = tx.UpdateCurrent()
	case UpdateUnpublished:
		note = tx.UpdateUnpublished()
	case UpdateCheckFailed:
		note = tx.UpdateCheckFailed()
	case UpdateAvailable:
		note = tx.UpdateAvailable(version)
	case UpdateInstalling:
		note = tx.UpdateInstalling(version, int(u.Progress*100))
	case UpdateInstallFailed:
		note = tx.UpdateInstallFailed(version)
	case UpdateRestarting:
		note = tx.UpdateRestarting()
	}
	settingsItem(c, t, false, tx.UpdateTitle(), note, func() {
		switch {
		case u.State == UpdateInstalling:
			widget.Progress(c, 96, u.Progress)
		case u.State == UpdateRestarting || u.State == UpdateBlocked:
		case u.State == UpdateAvailable || u.State == UpdateInstallFailed:
			if widget.Button(c, widget.Primary, tx.UpdateInstall(), widget.Disabled(!u.installable(m))).Shrink(0).Clicked() {
				m.do(Action{Kind: DoInstallUpdate})
			}
		default:
			if widget.Button(c, widget.Secondary, tx.UpdateCheck(), widget.Icon(icons.RotateCw),
				widget.Disabled(!online || u.State == UpdateChecking)).Shrink(0).Clicked() {
				m.do(Action{Kind: DoCheckUpdate})
			}
		}
	})
	if u.Offered() && u.Notes != "" {
		ui.Column(c).Padding(0, theme.Space(4), theme.Space(4), theme.Space(4)).Children(func() {
			ui.Scroll(c.Key("update-notes")).MaxHeight(240).Radius(t.Radius.Md).Background(t.Card.Params).Children(func() {
				para(c, textsafe.Block(u.Notes, 4000), t.Type.Caption, t.Color.TextSecondary).Font(t.Font.Mono).Padding(theme.Space(3))
			})
		})
	}
}
