package view

import (
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// tunnelPanel is the tunnel panel's own state (§9.11.6).
type tunnelPanel struct {
	open, was bool
	// form shows the New tunnel form; host and port are what is typed.
	form       bool
	host, port string
	// sent: the form asked the app for a tunnel and waits for its answer,
	// which closes the form when it succeeds. tried: the form has sent
	// once since it showed, so that the app's Error is about it.
	sent, tried bool
	// focus asks the port field for the focus once it is built.
	focus bool
}

// tunnelsButton is the status bar's tunnel button (§9.11.6): the cable and
// how many tunnels are open. It opens the tunnel panel; nothing else of
// the tunnels or the ports takes room in the bar (ADR-0094).
func tunnelsButton(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	p := &m.tunnels
	ch := t.Chip
	b := ui.ButtonBase(c.Key("tunnels")).Height(ch.Height).Shrink(0).Padding(0, theme.Space(1.5)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Radius(ch.Radius).Label(tx.TunnelsTitle()).Tooltip(tx.TunnelsCount(len(m.Tunnels)))
	fg := t.Color.TextMuted
	if b.Hovered() || p.open {
		b.Background(t.Color.StateHover)
		fg = t.Color.TextSecondary
	}
	if b.Clicked() {
		p.open = !p.open
	}
	b.Children(func() {
		icon(c, icons.Cable, t.Icon.Small, fg)
		if n := len(m.Tunnels); n > 0 {
			mono(c, t, strconv.Itoa(n), t.Type.Caption, fg)
		}
	})
	tunnelsPopover(c, t, m, b)
}

// tunnelsPopover is the tunnel panel (§9.11.6) above the button: each
// tunnel with its source, session, connections, preview and close buttons,
// then the ports without a tunnel, then "New tunnel…", which shows the
// form in its place. While the connection is down the rows are muted and
// do nothing. No taller than the window has room for: the ports scroll.
func tunnelsPopover(c *ui.Context, t *theme.Tokens, m *Model, anchor ui.Element) {
	tx := locales.In(c.Locale())
	p := &m.tunnels
	if p.sent && !m.TunnelForm.Pending {
		// The app answered: the form goes once the tunnel is open, and
		// stays to say what went wrong otherwise.
		p.sent = false
		if m.TunnelForm.Error == TunnelOK {
			p.form, p.host, p.port, p.tried = false, "", "", false
		}
	}
	live := m.Host.State == ConnConnected
	var portIn ui.Element
	widget.Popover(c, anchor, &p.open, func(panel ui.Element) {
		panel.Width(t.Layout.TunnelPanel).MaxHeight(popoverRoom(c, t, anchor)).Padding(theme.Space(1.5))
		ui.Column(c).Shrink(1).MinHeight(0).Children(func() {
			ui.Row(c).Padding(theme.Space(2), theme.Space(2.5)).Gap(theme.Space(2)).AlignItems(ui.Center).Shrink(0).Children(func() {
				text(c, tx.TunnelsTitle(), t.Type.BodyStrong, t.Color.Text)
				if n := len(m.Tunnels); n > 0 {
					mono(c, t, strconv.Itoa(n), t.Type.Caption, t.Color.TextMuted)
				}
			})
			if len(m.Tunnels) == 0 {
				ui.Column(c).Padding(0, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).Children(func() {
					para(c, tx.TunnelsEmpty(), t.Type.Small, t.Color.TextMuted)
				})
			}
			now := c.Now()
			ticking := false
			for _, tn := range m.Tunnels {
				tunnelRow(c.Key(tn.ID), t, m, tn, live, now)
				ticking = ticking || !tn.ClosesAt.IsZero()
			}
			if ticking && live {
				// The countdowns go down by the second while the panel shows.
				c.After(time.Second - time.Duration(now.Nanosecond()))
			}
			panelPorts(c, t, m)
			ui.Box(c).Height(1).Shrink(0).Margin(theme.Space(1.5), 0).Background(t.Color.Hairline)
			if !p.form {
				if tunnelNewButton(c, t, tx).Clicked() {
					p.form, p.tried, p.focus = true, false, true
					if p.host == "" {
						p.host = "localhost"
					}
				}
				return
			}
			portIn = tunnelForm(c.Key("form"), t, m, p)
		})
	})
	switch {
	case !p.open:
		if p.was {
			p.form, p.host, p.port, p.sent, p.tried, p.focus = false, "", "", false, false, false
		}
	case p.focus && portIn.Valid():
		portIn.Focus()
		p.focus = false
	}
	p.was = p.open
}

// tunnelRow is a tunnel of the panel: remote → local, a Warning mark when
// the local port differs; under it the source, the session, the
// connections and the countdown of an agent's tunnel about to close; at
// the right Preview, for a tunnel to the server's loopback, which puts the
// panel away, and Close.
func tunnelRow(c *ui.Context, t *theme.Tokens, m *Model, tn Tunnel, live bool, now time.Time) {
	tx := locales.In(c.Locale())
	fg := t.Color.Text
	if !live {
		fg = t.Color.TextMuted
	}
	ui.Row(c).Padding(theme.Space(1.5), theme.Space(1), theme.Space(1.5), theme.Space(2.5)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).Children(func() {
			ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
				mono(c, t, tunnelRemote(tn), t.Type.Label, fg).Shrink(1).MinWidth(0)
				icon(c, icons.ArrowRight, t.Icon.Small, t.Color.TextMuted)
				local := strconv.Itoa(tn.Local)
				if tn.Local != tn.Remote {
					ui.Row(c).Shrink(0).Gap(theme.Space(1)).AlignItems(ui.Center).
						Tooltip(tx.TunnelLocalDiffers(strconv.Itoa(tn.Remote), local)).Children(func() {
						mono(c, t, local, t.Type.Label, t.Color.Warning)
						icon(c, icons.TriangleAlert, t.Icon.Small, t.Color.Warning)
					})
				} else {
					mono(c, t, local, t.Type.Label, fg).Shrink(0)
				}
			})
			ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
				chipText(c, t, t.Chip.Port, tunnelSource(tx, tn.Source))
				text(c, tunnelMeta(tx, tn, live, now), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			})
		})
		if tn.Loopback && widget.IconButton(c.Key("preview"), icons.Globe, tx.PortPreview(), widget.Compact(), widget.Disabled(!live)).Shrink(0).Clicked() {
			m.tunnels.open = false
			m.do(Action{Kind: DoTunnelPreview, ID: tn.ID})
		}
		if widget.IconButton(c.Key("close"), icons.X, tx.TunnelClose(), widget.Compact(), widget.Disabled(!live)).Shrink(0).Clicked() {
			m.do(Action{Kind: DoTunnelClose, ID: tn.ID})
		}
	})
}

// tunnelRemote is a tunnel's remote end: ":5173" for localhost, as the
// panel's ports write it, "10.0.0.5:8080" and "[::1]:8080" otherwise.
func tunnelRemote(tn Tunnel) string {
	port := strconv.Itoa(tn.Remote)
	host := textsafe.Line(tn.RemoteHost, 64)
	if host == "" || strings.EqualFold(host, "localhost") {
		return ":" + port
	}
	return net.JoinHostPort(host, port)
}

// tunnelSource is who opened a tunnel, as its chip says.
func tunnelSource(tx locales.Messages, s TunnelSource) string {
	if s == TunnelAgent {
		return tx.TunnelSourceAgent()
	}
	return tx.TunnelSourceUser()
}

// tunnelMeta is the line under a tunnel after its source: its session,
// its connections, and when an agent's tunnel closes.
func tunnelMeta(tx locales.Messages, tn Tunnel, live bool, now time.Time) string {
	var parts []string
	if s := textsafe.Line(tn.Session, 32); s != "" {
		parts = append(parts, s)
	}
	parts = append(parts, tx.TunnelConns(tn.Conns))
	if !tn.ClosesAt.IsZero() && live {
		parts = append(parts, tx.TunnelClosesIn(countdown(tn.ClosesAt.Sub(now))))
	}
	return strings.Join(parts, " · ")
}

// tunnelNewButton is the panel's "New tunnel…": a row as wide as the
// panel, the plus and the label.
func tunnelNewButton(c *ui.Context, t *theme.Tokens, tx locales.Messages) ui.Element {
	b := ui.ButtonBase(c.Key("new")).Height(t.Height.MenuRow).Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Justify(ui.Start).Radius(t.Radius.Md).Label(tx.TunnelNew())
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	b.Children(func() {
		icon(c, icons.Plus, t.Icon.Small, t.Color.TextSecondary)
		text(c, tx.TunnelNew(), t.Type.Body, t.Color.Text)
	})
	return b
}

// tunnelForm is the New tunnel form: the remote host, localhost to begin
// with, and the port; what went wrong; that the local end listens on
// loopback only (AGENTS.md invariant 5), with Cancel and Open. Enter in a
// field opens. It returns the port field, which takes the focus as the
// form shows.
func tunnelForm(c *ui.Context, t *theme.Tokens, m *Model, p *tunnelPanel) (portIn ui.Element) {
	tx := locales.In(c.Locale())
	pending := m.TunnelForm.Pending
	var hostIn ui.Element
	ui.Column(c).Padding(theme.Space(1.5), theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).Gap(theme.Space(3)).Children(func() {
		text(c, tx.TunnelNewTitle(), t.Type.BodyStrong, t.Color.Text)
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.End).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				formField(c, t, tx.TunnelHost(), func() {
					hostIn = textField(c, t, &p.host, tx.TunnelHost(), "localhost", true)
				})
			})
			ui.Column(c).Width(96).Shrink(0).Children(func() {
				formField(c, t, tx.TunnelPort(), func() {
					portIn = textField(c, t, &p.port, tx.TunnelPort(), "8080", true)
				})
			})
		})
		if p.tried && !pending {
			hint(c, t, tunnelErrorText(tx, m.TunnelForm.Error))
		}
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			icon(c, icons.Lock, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.TunnelLoopbackNote(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			grow(c)
			if widget.Button(c, widget.Ghost, tx.DialogCancel(), widget.Compact()).Clicked() {
				p.form, p.host, p.port, p.tried = false, "", "", false
			}
			label := tx.TunnelOpen()
			if pending {
				label = tx.TunnelOpening()
			}
			open := widget.Button(c, widget.Primary, label, widget.Compact(), widget.Disabled(pending || strings.TrimSpace(p.port) == ""))
			if !pending && strings.TrimSpace(p.port) != "" && (open.Clicked() || portIn.Submitted() || hostIn.Submitted()) {
				host := strings.TrimSpace(p.host)
				if host == "" {
					host = "localhost"
				}
				// Not a number is no port: the app says so.
				port, _ := strconv.Atoi(strings.TrimSpace(p.port))
				p.sent, p.tried = true, true
				m.do(Action{Kind: DoTunnelCreate, Host: host, Port: port})
			}
		})
	})
	return portIn
}

// tunnelErrorText is what the form says of the app's Error.
func tunnelErrorText(tx locales.Messages, e TunnelError) string {
	switch e {
	case TunnelInvalidHost:
		return tx.TunnelInvalidHost()
	case TunnelInvalidPort:
		return tx.TunnelInvalidPort()
	case TunnelUnavailable:
		return tx.TunnelUnavailable()
	case TunnelFailed:
		return tx.TunnelFailed()
	}
	return ""
}
