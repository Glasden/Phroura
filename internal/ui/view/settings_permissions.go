package view

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// permissionGroups put the methods of protocol §5.5 under headings, in its
// order within each.
var permissionGroups = []struct {
	title   func(locales.Messages) string
	methods []string
}{
	{locales.Messages.SettingsPermView, []string{"preview.open", "preview.screenshot", "file.open", "diff.open"}},
	{locales.Messages.SettingsPermTunnels, []string{"tunnel.open", "tunnel.list", "tunnel.close"}},
	{locales.Messages.SettingsPermTransfer, []string{"secret.request", "file.pick", "file.download", "clipboard.write"}},
	{locales.Messages.SettingsPermStatus, []string{"notify", "session.status", "agent.model", "agent.context"}},
	{locales.Messages.SettingsPermBrowser, []string{"browser.attach", "browser.handoff"}},
	// Spawning's level sits with the others (ADR-0105).
	{locales.Messages.SettingsSubagents, []string{proto.MethodAgentSpawn}},
}

// permissionSettings is the Permissions group (§11.2, ADR-0105): a level for
// each method, spawning's too, those under its floor locked; browser control;
// this run's "Always allow in this session"; "Always allow in all sessions",
// every server's (ADR-0136); and the folders sub-agents start in without
// asking for them (ADR-0066).
func permissionSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	groupTitle(c, t, tx.SettingsPermissions())
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsPermLevels(), "", nil)
			para(c, tx.SettingsPermNote(), t.Type.Small, t.Color.TextMuted)
			settingsList(c, t, func() {
				for gi, g := range permissionGroups {
					rows := 0
					for _, method := range g.methods {
						for i := range s.Permissions {
							if s.Permissions[i].Method != method {
								continue
							}
							if rows == 0 {
								permissionHeading(c, t, g.title(tx), gi == 0)
							}
							rows++
							permissionRow(c.Key(method), t, &s.Permissions[i])
						}
					}
				}
			})
		})
		browserControlSettings(c, t, s)
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsGrants(), tx.SettingsGrantsScope(), nil)
			para(c, tx.SettingsGrantsNote(), t.Type.Small, t.Color.TextMuted)
			if len(s.Grants) == 0 {
				ui.Row(c).Padding(theme.Space(3.5), theme.Space(4)).Gap(theme.Space(2.5)).AlignItems(ui.Center).
					Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Children(func() {
					icon(c, icons.ShieldCheck, t.Icon.Small, t.Color.TextMuted)
					para(c, tx.SettingsGrantsEmpty(), t.Type.Small, t.Color.TextMuted)
				})
				return
			}
			settingsList(c, t, func() {
				for i, g := range s.Grants {
					grantRow(c.Key(g), t, g, i == 0, m)
				}
			})
		})
		alwaysAllowedSection(c, t, s)
		ui.Column(c).Gap(theme.Space(3)).Children(func() { placesSection(c, t, s) })
	})
}

// browserControlSettings is browser control's switch (ADR-0035, protocol
// §5.3): off by default, and on only after a restart, as WebView2 takes
// its debugging port as it starts.
func browserControlSettings(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(theme.Space(3)).Children(func() {
		sectionTitle(c, t, tx.SettingsBrowserControl(), "", nil)
		settingsList(c, t, func() {
			settingsItem(c, t, true, tx.SettingsBrowserControlSwitch(), tx.SettingsBrowserControlNote(), func() {
				widget.Switch(c, &s.BrowserControl, "").Label(tx.SettingsBrowserControlSwitch())
			})
		})
		if s.BrowserControl && !s.BrowserControlRunning {
			notice(c, t, icons.RotateCw, t.Color.Info, tx.SettingsBrowserControlRestart())
		}
	})
}

// permissionHeading heads a group of methods in the list.
func permissionHeading(c *ui.Context, t *theme.Tokens, title string, first bool) {
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	ui.Row(c).Padding(theme.Space(2.5), theme.Space(4)).Background(t.Card.Params).Children(func() {
		text(c, title, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2)
	})
}

// permissionRow is a method's row: its name as agents call it, what it
// does, the case that always asks, and its level.
func permissionRow(c *ui.Context, t *theme.Tokens, p *Permission) {
	tx := locales.In(c.Locale())
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	ui.Row(c).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(6)).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(.5)).Children(func() {
			ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Baseline).Wrap().Children(func() {
				mono(c, t, p.Method, t.Type.Label, t.Color.Text)
				text(c, methodPurpose(tx, p.Method), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			})
			if note := methodCaveat(tx, p); note != "" {
				para(c, note, t.Type.Caption, t.Color.TextMuted)
			}
		})
		labels := []string{tx.SettingsLevelAuto(), tx.SettingsLevelConfirm(), tx.SettingsLevelDisabled()}
		var o []widget.Opt
		if p.Input {
			labels = []string{tx.SettingsLevelInput(), tx.SettingsLevelDisabled()}
		} else if p.AlwaysConfirm {
			o = append(o, widget.Locked(LevelAuto, tx.SettingsLevelLocked()))
		}
		widget.Segmented(c, &p.Level, labels, o...).Shrink(0).Label(p.Method)
	})
}

// methodPurpose says what a method asks of the terminal.
func methodPurpose(tx locales.Messages, method string) string {
	switch method {
	case "preview.open":
		return tx.SettingsPermPreviewOpen()
	case "preview.screenshot":
		return tx.SettingsPermScreenshot()
	case "file.open":
		return tx.SettingsPermFileOpen()
	case "diff.open":
		return tx.SettingsPermDiffOpen()
	case "tunnel.open":
		return tx.SettingsPermTunnelOpen()
	case "tunnel.list":
		return tx.SettingsPermTunnelList()
	case "tunnel.close":
		return tx.SettingsPermTunnelClose()
	case "secret.request":
		return tx.SettingsPermSecret()
	case "file.pick":
		return tx.SettingsPermFilePick()
	case "file.download":
		return tx.SettingsPermDownload()
	case "clipboard.write":
		return tx.SettingsPermClipboard()
	case "notify":
		return tx.SettingsPermNotify()
	case "session.status":
		return tx.SettingsPermStatusReport()
	case "agent.model":
		return tx.SettingsPermModelReport()
	case "agent.context":
		return tx.SettingsPermContextReport()
	case "browser.attach":
		return tx.SettingsPermBrowserAttach()
	case "browser.handoff":
		return tx.SettingsPermBrowserHandoff()
	case proto.MethodAgentSpawn:
		return tx.SettingsPermSpawn()
	}
	return ""
}

// methodCaveat is what holds whatever the level (protocol §5.3): the cases
// that always ask, and what input means.
func methodCaveat(tx locales.Messages, p *Permission) string {
	switch {
	case p.Input:
		return tx.SettingsPermInputNote()
	case p.Method == proto.MethodAgentSpawn:
		return tx.SettingsPermSpawnNote()
	case p.Method == "browser.attach":
		return tx.SettingsPermBrowserAttachNote()
	case p.AlwaysConfirm:
		return tx.SettingsPermAlwaysConfirm()
	case p.Method == "preview.screenshot":
		return tx.SettingsPermScreenshotNote()
	case p.ConfirmCase:
		return tx.SettingsPermLoopbackNote()
	case p.Method == "tunnel.close":
		return tx.SettingsPermTunnelCloseNote()
	}
	return ""
}

// grantRow is one "Always allow in this session": the session, the method
// and what it covers, the agent's text, with a button revoking it.
func grantRow(c *ui.Context, t *theme.Tokens, g Grant, first bool, m *Model) {
	tx := locales.In(c.Locale())
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	ui.Row(c).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(4)).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			mono(c, t, textsafe.Line(g.Session, 64), t.Type.Label, t.Color.Text).Shrink(0)
			text(c, "·", t.Type.Label, t.Color.TextMuted)
			mono(c, t, g.Method, t.Type.Label, t.Color.TextSecondary).Shrink(0)
			text(c, "·", t.Type.Label, t.Color.TextMuted)
			mono(c, t, textsafe.Line(g.Key, 120), t.Type.Label, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		})
		if widget.Button(c, widget.Secondary, tx.SettingsGrantRevoke(), widget.Compact()).Shrink(0).
			Label(tx.SettingsGrantRevokeFor(textsafe.Line(g.Key, 120), textsafe.Line(g.Session, 64))).Clicked() {
			m.revoke(g)
		}
	})
}

// alwaysAllowedSection lists "Always allow in all sessions" (ADR-0136): every
// server's, as the page is this computer's (ADR-0105), each with Remove.
func alwaysAllowedSection(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	ui.Column(c).Gap(theme.Space(3)).Children(func() {
		sectionTitle(c, t, tx.SettingsAlwaysAllowed(), tx.SettingsAlwaysAllowedScope(), nil)
		para(c, tx.SettingsAlwaysAllowedNote(), t.Type.Small, t.Color.TextMuted)
		if len(s.AlwaysAllowed) == 0 {
			ui.Row(c).Padding(theme.Space(3.5), theme.Space(4)).Gap(theme.Space(2.5)).AlignItems(ui.Center).
				Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Children(func() {
				icon(c, icons.ShieldCheck, t.Icon.Small, t.Color.TextMuted)
				para(c, tx.SettingsAlwaysAllowedEmpty(), t.Type.Small, t.Color.TextMuted)
			})
			return
		}
		settingsList(c, t, func() {
			for i, g := range s.AlwaysAllowed {
				alwaysAllowedRow(c.Key(g), t, s, g, i == 0)
			}
		})
	})
}

// alwaysAllowedRow is one "Always allow in all sessions": the server, the
// method and what it covers, with Remove. The server and the key are shown
// as untrusted text: the settings file is the user's to edit, and the key
// came from an agent.
func alwaysAllowedRow(c *ui.Context, t *theme.Tokens, s *Settings, g AlwaysAllowed, first bool) {
	tx := locales.In(c.Locale())
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	host, key := textsafe.Line(g.Host, 64), textsafe.Line(g.Key, 120)
	if g.Method == proto.MethodFileDownload {
		key = textsafe.MiddlePath(g.Key, 72)
	}
	ui.Row(c).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(4)).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			mono(c, t, host, t.Type.Label, t.Color.Text).Shrink(0)
			text(c, "·", t.Type.Label, t.Color.TextMuted)
			mono(c, t, textsafe.Line(g.Method, 32), t.Type.Label, t.Color.TextSecondary).Shrink(0)
			text(c, "·", t.Type.Label, t.Color.TextMuted)
			mono(c, t, key, t.Type.Label, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		})
		if widget.Button(c, widget.Secondary, tx.SettingsAlwaysAllowedRemove(), widget.Compact()).Shrink(0).
			Label(tx.SettingsAlwaysAllowedRemoveFor(key, host)).Clicked() {
			s.forgetAlwaysAllowed(g)
		}
	})
}

// forgetAlwaysAllowed takes g out of the list; the app sees the list change,
// stops honoring it and saves the settings (ADR-0136). None left is none.
func (s *Settings) forgetAlwaysAllowed(g AlwaysAllowed) {
	s.AlwaysAllowed = slices.DeleteFunc(slices.Clone(s.AlwaysAllowed), func(x AlwaysAllowed) bool { return x == g })
	if len(s.AlwaysAllowed) == 0 {
		s.AlwaysAllowed = nil
	}
}

// revoke takes g out of the list at once, and has the app forget it.
func (m *Model) revoke(g Grant) {
	s := &m.Settings
	for i, x := range s.Grants {
		if x == g {
			s.Grants = append(s.Grants[:i:i], s.Grants[i+1:]...)
			break
		}
	}
	m.do(Action{Kind: DoRevokeGrant, Session: g.Session, Method: g.Method, Name: g.Key})
}
