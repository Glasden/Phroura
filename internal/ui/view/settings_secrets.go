package view

import (
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// now is the clock secretsSettings tells expiry by; tests set it.
var now = time.Now

// secretsSettings is the Secrets group (§11.2): the secrets saved on this
// server, by their metadata only, each with a button deleting it. It
// first says who can read them.
func secretsSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings.Secrets
	groupTitle(c, t, tx.SettingsSecrets())
	ui.Column(c).MaxWidth(880).Gap(theme.Space(5)).Children(func() {
		ui.Row(c).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(3)).AlignItems(ui.Start).
			Radius(t.Radius.Lg).Background(t.Card.Params).Children(func() {
			ui.Box(c).Padding(theme.Space(.5), 0, 0, 0).Children(func() {
				icon(c, icons.KeyRound, t.Icon.Small, t.Color.TextSecondary)
			})
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).Children(func() {
				text(c, tx.SettingsSecretsWhere(), t.Type.BodyStrong, t.Color.Text)
				para(c, tx.SettingsSecretsWhereNote(), t.Type.Small, t.Color.TextSecondary)
			})
		})
		online := m.Host.State == ConnConnected
		sectionTitle(c, t, tx.SettingsThisServer(), serverLabel(m), func() {
			if online {
				if widget.Button(c, widget.Ghost, tx.SetupRecheck(), widget.Icon(icons.RotateCw), widget.Compact(),
					widget.Disabled(s.State == SecretsLoading)).Shrink(0).Clicked() {
					s.State = SecretsLoading
					m.do(Action{Kind: DoSecretsLoad})
				}
			}
		})
		switch {
		case !online:
			para(c, tx.SettingsSecretsOffline(), t.Type.Small, t.Color.TextMuted)
		case s.State == SecretsFailed:
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				dot(c, 7, t.Color.Danger)
				para(c, tx.SettingsSecretsFailed(), t.Type.Small, t.Color.TextSecondary)
			})
		case s.State != SecretsReady:
			para(c, tx.SettingsSecretsLoading(), t.Type.Small, t.Color.TextMuted)
		case len(s.List) == 0:
			ui.Column(c).Padding(theme.Space(6), theme.Space(4)).Gap(theme.Space(1.5)).AlignItems(ui.Center).
				Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Children(func() {
				icon(c, icons.KeyRound, t.Icon.Medium, t.Color.TextMuted)
				text(c, tx.SettingsSecretsEmpty(), t.Type.BodyStrong, t.Color.TextSecondary)
				para(c, tx.SettingsSecretsEmptyNote(), t.Type.Small, t.Color.TextMuted).TextAlign(ui.Center)
			})
		default:
			settingsList(c, t, func() {
				for i, sec := range s.List {
					secretRow(c.Key(sec.Scope+"/"+sec.Name), t, m, sec, i == 0)
				}
			})
		}
	})
}

// serverLabel is "dev-hk", the server the window is on, for a heading.
func serverLabel(m *Model) string {
	return textsafe.Line(m.Host.Alias, 64)
}

// secretRow is a secret: its name and scope, the agent's reason, when it
// was saved and when it expires, and a button deleting it.
func secretRow(c *ui.Context, t *theme.Tokens, m *Model, sec SavedSecret, first bool) {
	tx := locales.In(c.Locale())
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	id := sec.Scope + "/" + sec.Name
	ui.Row(c).Padding(theme.Space(3), theme.Space(4)).Gap(theme.Space(4)).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).Children(func() {
			ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
				mono(c, t, textsafe.Line(sec.Name, 120), t.Type.Label, t.Color.Text).Shrink(1).MinWidth(0)
				chipText(c, t, t.Chip.Builtin, textsafe.Line(sec.Scope, 64))
			})
			if why := textsafe.Line(sec.Why, 300); why != "" {
				para(c, why, t.Type.Small, t.Color.TextSecondary).MaxLines(2)
			}
			text(c, secretTimes(tx, c.Locale(), sec), t.Type.Caption, t.Color.TextMuted)
		})
		deleting := m.Settings.Secrets.Deleting == id
		if widget.Button(c, widget.Secondary, tx.SettingsSecretDelete(), widget.Compact(), widget.Icon(icons.Trash2),
			widget.Disabled(m.Settings.Secrets.Deleting != "")).Shrink(0).
			Label(tx.SettingsSecretDeleteFor(textsafe.Line(sec.Name, 120))).Clicked() && !deleting {
			m.Settings.Secrets.Deleting = id
			m.do(Action{Kind: DoSecretDelete, Session: sec.Scope, Name: sec.Name})
		}
	})
}

// secretTimes says when a secret was saved and when it expires.
func secretTimes(tx locales.Messages, locale string, sec SavedSecret) string {
	saved := day(locale, sec.Created) + " " + clock(locale, sec.Created)
	left := sec.Expires.Sub(now())
	switch {
	case left <= 0:
		return tx.SettingsSecretExpired(saved)
	case left < time.Hour:
		return tx.SettingsSecretMinutes(saved, max(1, int(left/time.Minute)))
	case left < 48*time.Hour:
		return tx.SettingsSecretHours(saved, int(left/time.Hour))
	}
	return tx.SettingsSecretDays(saved, int(left/(24*time.Hour)))
}
