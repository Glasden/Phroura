package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// ServerChoice is a server with a layer of the settings of its own
// (ADR-0086): its key in settings.json, and its name as the host list
// writes it.
type ServerChoice struct{ Key, Name string }

// KeepServerForms gives s own's state of "Copy from another server…", its
// menu and its confirmation (ADR-0086 §7), as the window's local settings
// go to another server's (ADR-0088 §5): each asks about its own layer.
func (s *Settings) KeepServerForms(own Settings) {
	s.serverMenu, s.serverAsk, s.serverCopy = own.serverMenu, own.serverAsk, own.serverCopy
}

// ServerCard asks which settings a server with no layer of its own takes
// (ADR-0086 §6): From's, the other server used last, or the defaults.
type ServerCard struct{ From ServerChoice }

// serverScope is where a section of the server's layer of the settings
// applies (ADR-0086 §7): the server it belongs to, or the first one to be
// connected while no server has a layer yet.
func serverScope(tx locales.Messages, s *Settings) string {
	if s.Server == "" {
		return tx.SettingsFirstServer()
	}
	return tx.SettingsThisServerNamed(textsafe.Line(s.Server, 64))
}

// serverCard heads the activity stream while the server has no settings of
// its own and others have (ADR-0086 §6): neutral, like the first setup card,
// for it is no agent's request. Until the user picks, the defaults hold.
func serverCard(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	from := m.ServerCard.From
	name := textsafe.Line(from.Name, 64)
	ui.Column(c.Key("server-card")).Padding(theme.Space(3)).Gap(theme.Space(2)).Radius(t.Card.Radius).
		Background(t.Card.Background).Border(1, t.Color.Hairline).Children(func() {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			icon(c, icons.Server, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.ServerCardTitle(), t.Type.BodyStrong, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
		})
		para(c, tx.ServerCardBody(name), t.Type.Small, t.Color.TextMuted)
		ui.Row(c).Gap(theme.Space(2)).Wrap().Children(func() {
			if widget.Button(c, widget.Secondary, tx.ServerCardCopy(name), widget.Compact()).Shrink(0).Clicked() {
				m.do(Action{Kind: DoServerSettingsCopy, Name: from.Key})
			}
			if widget.Button(c, widget.Ghost, tx.ServerCardDefaults(), widget.Compact()).Shrink(0).Clicked() {
				m.do(Action{Kind: DoServerSettingsDefault})
			}
		})
	})
}

// serverCopyButton is "Copy from another server…" (ADR-0086 §7): a menu of
// the servers with settings of their own, then a confirmation, for the copy
// replaces the whole of this server's layer. None before a server is chosen,
// or while no other has settings.
func serverCopyButton(c *ui.Context, m *Model) {
	s := &m.Settings
	if s.Server == "" || len(s.Servers) == 0 {
		return
	}
	tx := locales.In(c.Locale())
	b := widget.Button(c, widget.Ghost, tx.SettingsServerCopy(), widget.Compact(), widget.Icon(icons.Server)).Shrink(0)
	if b.Clicked() {
		s.serverMenu = !s.serverMenu
	}
	items := make([]widget.MenuItem, len(s.Servers))
	for i, sv := range s.Servers {
		items[i] = widget.MenuItem{Label: textsafe.Line(sv.Name, 64)}
	}
	if i := widget.Menu(c, b, &s.serverMenu, items); i >= 0 {
		s.serverCopy, s.serverAsk = s.Servers[i], true
	}
	if widget.ConfirmDialog(c.Key("server-copy"), &s.serverAsk, widget.Confirm{
		Title:  tx.SettingsServerCopyTitle(textsafe.Line(s.serverCopy.Name, 64), textsafe.Line(s.Server, 64)),
		Body:   tx.SettingsServerCopyBody(),
		Action: tx.SettingsServerCopyAction(),
		Danger: true,
	}) {
		m.do(Action{Kind: DoServerSettingsCopy, Name: s.serverCopy.Key})
	}
}
