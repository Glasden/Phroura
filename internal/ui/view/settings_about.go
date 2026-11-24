package view

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/appicon"
	"phroura/internal/ui/fonts"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// aboutState is which license About shows in full, and whether About
// showed at the end of the last frame.
type aboutState struct {
	open  int
	shown bool
}

const (
	licenseNone = iota
	licenseFonts
	licenseIcons
)

// aboutSettings is About (§11.2): this build, the version of the server's
// helper, whose card is in Environment (ADR-0105), and the licenses of what
// the terminal embeds.
func aboutSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		ui.Row(c).Gap(theme.Space(5)).AlignItems(ui.Center).Children(func() {
			ui.Image(c, appicon.Idle()).Size(72, 72).Shrink(0)
			ui.Column(c).Gap(theme.Space(1)).Children(func() {
				ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Baseline).Children(func() {
					text(c, "Phroura", t.Type.Display, t.Color.Text)
					mono(c, t, s.Version, t.Type.Label, t.Color.TextSecondary)
				})
				para(c, tx.AboutTagline(), t.Type.Small, t.Color.TextMuted)
			})
		})
		settingsList(c, t, func() {
			settingsItem(c, t, true, tx.AboutTerminal(), tx.AboutTerminalNote(), func() {
				mono(c, t, s.Version, t.Type.Label, t.Color.TextSecondary)
			})
			if m.Update.State != UpdateOff {
				updateItem(c, t, m)
			}
			settingsItem(c, t, false, tx.AboutProtocol(), tx.AboutProtocolNote(), func() {
				mono(c, t, strconv.Itoa(s.Protocol), t.Type.Label, t.Color.TextSecondary)
			})
			settingsItem(c, t, false, tx.AboutHelperRow(), currentServerName(tx, m), func() {
				ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
					if m.Host.State == ConnConnected && m.Helper.State == HelperReady {
						mono(c, t, textsafe.Line(m.Helper.Version, 64), t.Type.Label, t.Color.TextSecondary)
					}
					if widget.Button(c, widget.Ghost, tx.SettingsEnvironment(), widget.Compact()).Shrink(0).
						Label(tx.AboutHelperOpen()).Clicked() {
						m.openGroup(setEnvironment)
					}
				})
			})
		})
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.AboutLicenses(), "", nil)
			settingsList(c, t, func() {
				licenseRow(c, t, m, true, licenseFonts, tx.AboutLicenseFonts(), "SIL Open Font License 1.1", fonts.License)
				licenseRow(c, t, m, false, licenseIcons, tx.AboutLicenseIcons(), "ISC · MIT", icons.License)
			})
		})
	})
}

// aboutEntry is the helper's version at the right of the status bar, a
// quiet button opening About (§11.2): it shows the helper in full, and
// checks for a newer build as it opens. At rest it is the version alone;
// its face hangs out over the row's gap, so the text stays where it was.
func aboutEntry(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	version := "helper " + textsafe.Line(m.Helper.Version, 32)
	b := ui.ButtonBase(c.Key("about-entry")).Height(t.Height.Compact).Shrink(0).
		Margin(0, -theme.Space(1.5)).Padding(0, theme.Space(1.5)).AlignItems(ui.Center).
		Radius(t.Radius.Md).Label(version + " · " + tx.StatusAbout()).Tooltip(tx.StatusAbout())
	switch {
	case b.Pressed():
		b.Background(t.Color.StateActive)
	case b.Hovered():
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		m.Page = PageSettings
		m.openGroup(setAbout)
	}
	b.Children(func() {
		mono(c, t, version, t.Type.Caption, t.Color.TextMuted)
	})
}

// noteAbout asks for a newer build of the dev channel (ADR-0036) each time
// About opens, however it opened: from the status bar, the settings'
// navigation, the palette, or the settings opening again on it. Staying on
// it checks no more than the timer does. Call it once a frame, after all
// that can open About was built.
func (m *Model) noteAbout() {
	open := m.Page == PageSettings && m.Settings.Group == setAbout
	if open && !m.about.shown {
		switch m.Update.State {
		case UpdateOff, UpdateBlocked:
		default:
			m.do(Action{Kind: DoCheckUpdate})
		}
	}
	m.about.shown = open
}

// helperPath is where the helper is deployed on a server (protocol §3).
const helperPath = "~/.phroura/bin/phroura"

// helperBlock is the server's helper: where it is, its version, and the
// button deploying this build's again (protocol §3).
func helperBlock(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	h := m.Helper
	online := m.Host.State == ConnConnected
	state, status := SetupChecking, tx.AboutHelperPending()
	switch {
	case !online:
		state, status = SetupUnknown, tx.AboutHelperOffline()
	case h.State == HelperReady:
		state, status = SetupComplete, tx.AboutHelperReady()
	case h.State == HelperDeploying:
		status = tx.AboutHelperDeploying(int(h.Progress * 100))
	case h.State == HelperUnsupported:
		state, status = SetupConflict, tx.AboutHelperUnsupported(textsafe.Line(h.Arch, 40))
	case h.State == HelperFailed:
		state, status = SetupFailed, tx.AboutHelperFailed()
	}
	ui.Column(c).Padding(theme.Space(4)).Gap(theme.Space(3)).Radius(t.Radius.Lg).Background(t.Color.Stage).
		Border(1, t.Color.Hairline).Children(func() {
		ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			setupMark(c, t, state)
			mono(c, t, helperPath, t.Type.Label, t.Color.Text).Shrink(1).MinWidth(0)
			grow(c)
			text(c, status, t.Type.Caption, t.Color.TextMuted).Shrink(0)
		})
		if online && h.State == HelperReady {
			ui.Row(c).GapX(theme.Space(6)).GapY(theme.Space(2)).Wrap().Children(func() {
				aboutFact(c, t, tx.AboutHelperVersion(), textsafe.Line(h.Version, 64))
				if h.Arch != "" {
					aboutFact(c, t, tx.AboutHelperArch(), "linux/"+textsafe.Line(h.Arch, 32))
				}
			})
		}
		ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
			para(c, tx.AboutRedeployNote(), t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
			busy := h.State == HelperDeploying || h.State == HelperPending
			if widget.Button(c, widget.Secondary, tx.AboutRedeploy(), widget.Icon(icons.RotateCw),
				widget.Disabled(!online || busy)).Shrink(0).Clicked() {
				m.do(Action{Kind: DoRedeployHelper})
			}
		})
	})
}

// aboutFact is a named value, "Version 0.1.0-dev", in a row of them.
func aboutFact(c *ui.Context, t *theme.Tokens, name, value string) {
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Baseline).Children(func() {
		text(c, name, t.Type.Small, t.Color.TextMuted)
		mono(c, t, value, t.Type.Label, t.Color.TextSecondary)
	})
}

// licenseRow names what is embedded and under which license, with a
// button showing the license's text.
func licenseRow(c *ui.Context, t *theme.Tokens, m *Model, first bool, which int, name, license string, full func() string) {
	tx := locales.In(c.Locale())
	st := &m.about
	settingsItem(c, t, first, name, license, func() {
		label := tx.AboutLicenseShow()
		if st.open == which {
			label = tx.AboutLicenseHide()
		}
		if widget.Button(c, widget.Ghost, label, widget.Compact()).Shrink(0).Label(label + " · " + name).Clicked() {
			if st.open == which {
				st.open = licenseNone
			} else {
				st.open = which
			}
		}
	})
	if st.open == which {
		ui.Column(c).Padding(0, theme.Space(4), theme.Space(4), theme.Space(4)).Children(func() {
			ui.Scroll(c.Key(which)).MaxHeight(280).Radius(t.Radius.Md).Background(t.Card.Params).Children(func() {
				para(c, full(), t.Type.Caption, t.Color.TextSecondary).Font(t.Font.Mono).Padding(theme.Space(3))
			})
		})
	}
}
